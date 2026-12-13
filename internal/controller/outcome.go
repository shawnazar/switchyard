/*
Copyright 2026 The switchyard Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/job"
	"github.com/shawnazar/switchyard/internal/redact"
	"github.com/shawnazar/switchyard/internal/runner"
)

// Account condition types and reasons.
const (
	CondReady       = "Ready"
	CondCoolingDown = "CoolingDown"

	ReasonLastAttemptOK = "LastAttemptOK"
	ReasonUsageLimit    = "UsageLimit"
	ReasonNoCooldown    = "NoCooldown"
)

// outcome is how an attempt ended, as read from its Job and pod.
type outcome struct {
	result    switchyardv1alpha1.RunResult
	message   string
	artifacts switchyardv1alpha1.Artifacts
	quota     *switchyardv1alpha1.QuotaStatus
	usage     *switchyardv1alpha1.Usage
}

func jobFinished(j *batchv1.Job) (complete, failed bool) {
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			complete = true
		case batchv1.JobFailed:
			failed = true
		}
	}
	return complete, failed
}

// classify reads a finished attempt. The exit codes are authoritative: the
// entrypoint sets them after the agent's processes are gone. The CLI's report
// only adds detail, and is checked, because the agent ran in that container.
func classify(j *batchv1.Job, pod *corev1.Pod, task *switchyardv1alpha1.AgentTask, attempt int) outcome {
	var o outcome
	if pod != nil {
		o.artifacts = uploaded(pod, task, attempt)
		if t := terminated(pod.Status.InitContainerStatuses, job.CloneContainer); t != nil && t.ExitCode != 0 {
			o.result = switchyardv1alpha1.RunResultFailed
			o.message = fmt.Sprintf("clone exited %d", t.ExitCode)
			if t.ExitCode == runner.ExitCommitMismatch {
				o.result = switchyardv1alpha1.RunResultCommitMismatch
				o.message = "the repository's HEAD is not the requested commit"
			}
			return o
		}
		if t := terminated(pod.Status.ContainerStatuses, job.CLIContainer); t != nil {
			rep, err := runner.ParseReport([]byte(t.Message))
			if err == nil {
				o.quota, o.usage, o.message = rep.Quota, rep.Usage, rep.Message
				// A meter's kind is free text from the report; a credential-shaped one is dropped.
				if o.quota != nil {
					for i := range o.quota.Meters {
						if k := o.quota.Meters[i].Kind; redact.String(k) != k {
							o.quota.Meters[i].Kind = "unknown"
						}
					}
				}
			}
			switch t.ExitCode {
			case 0:
				o.result = switchyardv1alpha1.RunResultSucceeded
			case runner.ExitQuotaExhausted:
				o.result = switchyardv1alpha1.RunResultQuotaExhausted
			case runner.ExitTimeout:
				o.result = switchyardv1alpha1.RunResultTimeout
			default:
				o.result = switchyardv1alpha1.RunResultFailed
				// Detail only for results that exit 1; never Succeeded or QuotaExhausted.
				if err == nil && rep.Result == switchyardv1alpha1.RunResultPatchTooLarge {
					o.result = rep.Result
				}
				if o.message == "" {
					o.message = fmt.Sprintf("cli exited %d (%s)", t.ExitCode, t.Reason)
				}
			}
			return o
		}
	}
	o.result = switchyardv1alpha1.RunResultFailed
	for _, c := range j.Status.Conditions {
		if c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue {
			o.message = c.Reason + ": " + c.Message
			if c.Reason == batchv1.JobReasonDeadlineExceeded {
				o.result = switchyardv1alpha1.RunResultTimeout
			}
		}
	}
	return o
}

func terminated(statuses []corev1.ContainerStatus, name string) *corev1.ContainerStateTerminated {
	for _, s := range statuses {
		if s.Name != name {
			continue
		}
		if s.State.Terminated != nil {
			return s.State.Terminated
		}
		return s.LastTerminationState.Terminated
	}
	return nil
}

// uploaded reads the uploader's termination message and keeps only URIs under
// the attempt's own prefix.
func uploaded(pod *corev1.Pod, task *switchyardv1alpha1.AgentTask, attempt int) switchyardv1alpha1.Artifacts {
	t := terminated(pod.Status.InitContainerStatuses, job.UploaderContainer)
	if t == nil || t.Message == "" {
		return switchyardv1alpha1.Artifacts{}
	}
	var rep struct {
		Artifacts switchyardv1alpha1.Artifacts `json:"artifacts"`
	}
	if json.Unmarshal([]byte(t.Message), &rep) != nil {
		return switchyardv1alpha1.Artifacts{}
	}
	prefix := "s3://" + task.Spec.Output.S3.Bucket + "/" + job.ArtifactPrefix(task, attempt)
	keep := func(u string) string {
		if strings.HasPrefix(u, prefix) && len(u) <= 2048 {
			return u
		}
		return ""
	}
	return switchyardv1alpha1.Artifacts{
		Result: keep(rep.Artifacts.Result), Stream: keep(rep.Artifacts.Stream), Patch: keep(rep.Artifacts.Patch),
	}
}

// stuckOnConfig reports a pod that cannot start a container because a
// secretKeyRef does not resolve. On the cli container that is the login.
func stuckOnConfig(pod *corev1.Pod) (outcome, bool) {
	all := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, s := range all {
		w := s.State.Waiting
		if w == nil || w.Reason != "CreateContainerConfigError" {
			continue
		}
		if s.Name == job.CLIContainer {
			return outcome{result: switchyardv1alpha1.RunResultLoginSecretMissing,
				message: "the login Secret or key is missing in the task's namespace: " + w.Message}, true
		}
		return outcome{result: switchyardv1alpha1.RunResultFailed,
			message: s.Name + " container cannot start: " + w.Message}, true
	}
	return outcome{}, false
}

// updateAccount publishes what an attempt learned about its account: a usage
// limit sets cooldownUntil, meters are kept by kind, and Ready reflects whether
// the login works.
func (r *AgentTaskReconciler) updateAccount(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, cur *switchyardv1alpha1.Attempt, o outcome,
) error {
	limit := o.result == switchyardv1alpha1.RunResultQuotaExhausted
	meters := o.quota != nil && len(o.quota.Meters) > 0
	ready := o.result == switchyardv1alpha1.RunResultSucceeded || o.result == switchyardv1alpha1.RunResultLoginSecretMissing
	if !limit && !meters && !ready {
		return nil
	}
	key := types.NamespacedName{Namespace: r.Slots.Namespace, Name: cur.Account}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		account := &switchyardv1alpha1.AgentAccount{}
		if err := r.Get(ctx, key, account); err != nil {
			return err
		}
		before := account.Status.DeepCopy()
		now := metav1.NewTime(r.now())
		if limit {
			until := r.cooldownUntil(o.quota)
			if c := account.Status.CooldownUntil; c == nil || until.After(c.Time) {
				account.Status.CooldownUntil = &until
			}
			account.Status.LastQuotaEvent = switchyardv1alpha1.QuotaEvent{
				Time: &now, Run: task.Namespace + "/" + task.Name, ResetsAt: resetsAt(o.quota),
			}
		}
		if meters {
			for _, m := range o.quota.Meters {
				account.Status.Meters = upsertMeter(account.Status.Meters, m)
			}
		}
		switch o.result {
		case switchyardv1alpha1.RunResultSucceeded:
			meta.SetStatusCondition(&account.Status.Conditions, metav1.Condition{Type: CondReady,
				Status: metav1.ConditionTrue, Reason: ReasonLastAttemptOK, ObservedGeneration: account.Generation})
		case switchyardv1alpha1.RunResultLoginSecretMissing:
			meta.SetStatusCondition(&account.Status.Conditions, metav1.Condition{Type: CondReady,
				Status: metav1.ConditionFalse, Reason: string(o.result), ObservedGeneration: account.Generation,
				Message: "task " + task.Namespace + "/" + task.Name + " could not resolve the login Secret"})
		}
		if equality.Semantic.DeepEqual(before, &account.Status) {
			return nil
		}
		return r.Status().Update(ctx, account)
	})
}

// cooldownUntil is the reported reset time, capped at MaxCooldown, or
// DefaultCooldown when the CLI did not say.
func (r *AgentTaskReconciler) cooldownUntil(q *switchyardv1alpha1.QuotaStatus) metav1.Time {
	now := r.now()
	def, maxCD := r.DefaultCooldown, r.MaxCooldown
	if def <= 0 {
		def = time.Hour
	}
	if maxCD <= 0 {
		maxCD = 8 * 24 * time.Hour
	}
	until := now.Add(def)
	if t := resetsAt(q); t != nil && t.After(now) {
		until = t.Time
	}
	if until.After(now.Add(maxCD)) {
		until = now.Add(maxCD)
	}
	return metav1.NewTime(until)
}

func resetsAt(q *switchyardv1alpha1.QuotaStatus) *metav1.Time {
	if q == nil {
		return nil
	}
	return q.ResetsAt
}

func upsertMeter(ms []switchyardv1alpha1.QuotaMeter, m switchyardv1alpha1.QuotaMeter) []switchyardv1alpha1.QuotaMeter {
	for i := range ms {
		if ms[i].Kind == m.Kind {
			ms[i] = m
			return ms
		}
	}
	if len(ms) >= 16 {
		return ms
	}
	return append(ms, m)
}

func labelSet(m map[string]string) labels.Set { return labels.Set(m) }
