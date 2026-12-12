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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/rand"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/job"
	"github.com/shawnazar/switchyard/internal/runner"
	"github.com/shawnazar/switchyard/internal/slots"
)

const (
	cloneImage    = "registry.example.com/clone@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	uploaderImage = "registry.example.com/uploader@sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

// env is one test's operator namespace, task namespace, account and reconcilers.
type env struct {
	opNS, ns string
	account  *switchyardv1alpha1.AgentAccount
	tasks    *AgentTaskReconciler
	accounts *AgentAccountReconciler
}

func newEnv(ctx context.Context, owner string) *env {
	e := &env{opNS: "op-" + rand.String(6), ns: "team-" + rand.String(6)}
	for name, labels := range map[string]map[string]string{
		e.opNS: nil, e.ns: {ownerLabel: owner},
	} {
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}})).To(Succeed())
	}
	e.account = validAccount(owner)
	e.account.Namespace = e.opNS
	Expect(k8sClient.Create(ctx, e.account)).To(Succeed())
	s := &slots.Slots{Client: k8sClient, Reader: k8sClient, Namespace: e.opNS}
	e.tasks = &AgentTaskReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Slots: s, Job: job.Config{
		CloneImage: cloneImage, UploaderImage: uploaderImage,
		Sandbox: job.SandboxPolicy{Required: true, DefaultRuntimeClass: "gvisor"},
	}}
	e.accounts = &AgentAccountReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Slots: s}
	return e
}

func (e *env) task(name string, held bool) *switchyardv1alpha1.AgentTask {
	t := validTask(name)
	t.Namespace = e.ns
	t.Spec.AccountRef = e.account.Name
	t.Spec.Held = &held
	t.Spec.Output = switchyardv1alpha1.Output{S3: switchyardv1alpha1.S3Output{
		Endpoint: "https://s3.example.com", Bucket: "runs",
		Credentials: switchyardv1alpha1.S3Credentials{
			AccessKeyID:     &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "s3"}, Key: "id"},
			SecretAccessKey: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "s3"}, Key: "key"},
		},
	}}
	Expect(k8sClient.Create(ctx, t)).To(Succeed())
	return t
}

// reconcile runs the task reconciler n times and returns the task and the last result.
func (e *env) reconcile(t *switchyardv1alpha1.AgentTask, n int) (*switchyardv1alpha1.AgentTask, ctrl.Result) {
	var res ctrl.Result
	key := client.ObjectKeyFromObject(t)
	for range n {
		var err error
		res, err = e.tasks.Reconcile(ctx, ctrl.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	}
	got := &switchyardv1alpha1.AgentTask{}
	err := k8sClient.Get(ctx, key, got)
	if apierrors.IsNotFound(err) {
		return nil, res
	}
	Expect(err).NotTo(HaveOccurred())
	return got, res
}

func (e *env) getAccount() *switchyardv1alpha1.AgentAccount {
	a := &switchyardv1alpha1.AgentAccount{}
	Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(e.account), a)).To(Succeed())
	return a
}

func release(t *switchyardv1alpha1.AgentTask) {
	held := false
	base := t.DeepCopy()
	t.Spec.Held = &held
	Expect(k8sClient.Patch(ctx, t, client.MergeFrom(base))).To(Succeed())
}

func cond(t *switchyardv1alpha1.AgentTask, typ string) *metav1.Condition {
	return meta.FindStatusCondition(t.Status.Conditions, typ)
}

// finishJob marks the Job done as the Job controller would, and creates its pod
// with the given container states. envtest runs no Job controller or kubelet.
func finishJob(t *switchyardv1alpha1.AgentTask, jobName string, ok bool, cli, clone, uploader *corev1.ContainerStateTerminated) {
	j := &batchv1.Job{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: t.Namespace, Name: jobName}, j)).To(Succeed())
	now := metav1.Now()
	j.Status.StartTime = &now
	if ok {
		j.Status.Succeeded = 1
		j.Status.CompletionTime = &now
		j.Status.Conditions = []batchv1.JobCondition{
			{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue, LastTransitionTime: now},
			{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, LastTransitionTime: now},
		}
	} else {
		j.Status.Failed = 1
		j.Status.Conditions = []batchv1.JobCondition{
			{Type: batchv1.JobFailureTarget, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonBackoffLimitExceeded, LastTransitionTime: now},
			{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: batchv1.JobReasonBackoffLimitExceeded, LastTransitionTime: now},
		}
	}
	Expect(k8sClient.Status().Update(ctx, j)).To(Succeed())
	pod := makePod(t, jobName)
	pod.Status.Phase = corev1.PodFailed
	if ok {
		pod.Status.Phase = corev1.PodSucceeded
	}
	add := func(list *[]corev1.ContainerStatus, name string, st *corev1.ContainerStateTerminated) {
		if st != nil {
			*list = append(*list, corev1.ContainerStatus{Name: name, Image: testImage, State: corev1.ContainerState{Terminated: st}})
		}
	}
	add(&pod.Status.InitContainerStatuses, job.CloneContainer, clone)
	add(&pod.Status.InitContainerStatuses, job.UploaderContainer, uploader)
	add(&pod.Status.ContainerStatuses, job.CLIContainer, cli)
	Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
}

func makePod(t *switchyardv1alpha1.AgentTask, jobName string) *corev1.Pod {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: jobName + "-" + rand.String(5), Namespace: t.Namespace,
			Labels:      map[string]string{jobNameLabel: jobName, job.TaskUIDLabel: string(t.UID)},
			Annotations: map[string]string{job.TaskNameAnnotation: t.Name}},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: job.CLIContainer, Image: testImage}}},
	}
	Expect(k8sClient.Create(ctx, pod)).To(Succeed())
	return pod
}

func report(r runner.Report) string {
	b, err := r.Encode()
	Expect(err).NotTo(HaveOccurred())
	return string(b)
}

func uploadedMsg(t *switchyardv1alpha1.AgentTask, attempt int) string {
	p := "s3://runs/" + job.ArtifactPrefix(t, attempt)
	b, _ := json.Marshal(map[string]any{"artifacts": map[string]string{
		"result": p + runner.ResultFile, "stream": p + runner.StreamFile, "patch": "s3://elsewhere/x"}})
	return string(b)
}

func leaseExists(e *env, name string) bool {
	err := k8sClient.Get(ctx, types.NamespacedName{Namespace: e.opNS, Name: name}, &coordinationv1.Lease{})
	return err == nil
}

var _ = Describe("AgentTask reconciler", func() {
	It("refuses a task whose account is missing or whose namespace is not allowed", func() {
		e := newEnv(ctx, "ada")
		t := validTask("lost")
		t.Namespace, t.Spec.AccountRef, t.Spec.Held = e.ns, "nobody", new(false)
		Expect(k8sClient.Create(ctx, t)).To(Succeed())
		got, _ := e.reconcile(t, 2)
		Expect(got.Finalizers).To(ContainElement(Finalizer))
		Expect(cond(got, CondAdmitted).Reason).To(Equal(ReasonAccountNotFound))
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhasePending))

		other := newEnv(ctx, "bob")
		t2 := e.task("foreign", false)
		_ = other
		base := t2.DeepCopy()
		t2.Spec.AccountRef = other.account.Name
		Expect(k8sClient.Patch(ctx, t2, client.MergeFrom(base))).NotTo(Succeed(), "accountRef is immutable")
	})

	It("does not start a task in a namespace the account does not allow, until the namespace is labelled", func() {
		e := newEnv(ctx, "cy")
		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: e.ns}, ns)).To(Succeed())
		ns.Labels = map[string]string{ownerLabel: "someone-else"}
		Expect(k8sClient.Update(ctx, ns)).To(Succeed())
		t := e.task("t", false)
		got, _ := e.reconcile(t, 2)
		Expect(cond(got, CondAdmitted).Reason).To(Equal(ReasonAccountNotAllowed))
		Expect(got.Status.Attempts).To(BeEmpty())

		ns.Labels[ownerLabel] = "cy"
		Expect(k8sClient.Update(ctx, ns)).To(Succeed())
		got, _ = e.reconcile(t, 1)
		Expect(cond(got, CondAdmitted).Status).To(Equal(metav1.ConditionTrue))
		Expect(got.Status.Attempts).To(HaveLen(1))
	})

	It("refuses an image outside allowedImages and a task without a sandbox when one is required", func() {
		e := newEnv(ctx, "di")
		a := e.getAccount()
		a.Spec.AllowedImages = []string{"ghcr.io/example/"}
		Expect(k8sClient.Update(ctx, a)).To(Succeed())
		got, _ := e.reconcile(e.task("img", false), 2)
		Expect(cond(got, CondAdmitted).Reason).To(Equal(ReasonAccountNotAllowed))

		e2 := newEnv(ctx, "ed")
		e2.tasks.Job.Sandbox = job.SandboxPolicy{Required: true}
		got, _ = e2.reconcile(e2.task("nosandbox", false), 2)
		Expect(cond(got, CondAdmitted).Reason).To(Equal(job.ReasonSandboxRequired))
	})

	It("holds a task until released, then takes a slot and creates the Job", func() {
		e := newEnv(ctx, "fay")
		t := e.task("held", true)
		got, _ := e.reconcile(t, 3)
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseHeld))
		Expect(cond(got, CondScheduled).Reason).To(Equal(ReasonHeld))
		jobs := &batchv1.JobList{}
		Expect(k8sClient.List(ctx, jobs, client.InNamespace(e.ns))).To(Succeed())
		Expect(jobs.Items).To(BeEmpty())

		release(got)
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Attempts).To(HaveLen(1))
		a := got.Status.Attempts[0]
		Expect(a.JobName).To(Equal(job.Name(got, 0)))
		Expect(a.Account).To(Equal(e.account.Name))
		Expect(got.Status.LeaseName).To(Equal(slots.LeaseName(e.account.Name, 0)))
		Expect(leaseExists(e, got.Status.LeaseName)).To(BeTrue())
		Expect(cond(got, CondScheduled).Status).To(Equal(metav1.ConditionTrue))
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhasePending))
		Expect(cond(got, CondUnsandboxed)).To(BeNil())
		j := &batchv1.Job{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: e.ns, Name: a.JobName}, j)).To(Succeed())
		Expect(*j.Spec.Template.Spec.RuntimeClassName).To(Equal("gvisor"))

		// Setting held again does not stop an attempt that started.
		base := got.DeepCopy()
		h := true
		got.Spec.Held = &h
		Expect(k8sClient.Patch(ctx, got, client.MergeFrom(base))).To(Succeed())
		pod := makePod(got, a.JobName)
		pod.Status.Phase = corev1.PodRunning
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseRunning))
		Expect(cond(got, CondRunning).Status).To(Equal(metav1.ConditionTrue))
	})

	It("records a success with artifacts and usage, frees the slot and marks the account Ready", func() {
		e := newEnv(ctx, "gus")
		t := e.task("ok", false)
		got, _ := e.reconcile(t, 2)
		lease := got.Status.LeaseName
		finishJob(got, got.Status.JobName, true,
			&corev1.ContainerStateTerminated{ExitCode: 0, Message: report(runner.Report{
				Result: switchyardv1alpha1.RunResultSucceeded,
				Usage:  &switchyardv1alpha1.Usage{InputTokens: new(int64(10)), CostUSD: "0.0100"},
				Quota:  &switchyardv1alpha1.QuotaStatus{Meters: []switchyardv1alpha1.QuotaMeter{{Kind: "five_hour", Utilization: "0.5"}}},
			})},
			&corev1.ContainerStateTerminated{ExitCode: 0},
			&corev1.ContainerStateTerminated{ExitCode: 0, Message: uploadedMsg(got, 0)})
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseSucceeded))
		Expect(got.Status.Result).To(Equal(switchyardv1alpha1.RunResultSucceeded))
		Expect(got.Status.Attempts[0].Result).To(Equal(switchyardv1alpha1.RunResultSucceeded))
		Expect(got.Status.CompletionTime).NotTo(BeNil())
		Expect(got.Status.Usage.CostUSD).To(Equal("0.0100"))
		Expect(got.Status.Artifacts.Result).To(HaveSuffix(runner.ResultFile))
		Expect(got.Status.Artifacts.Patch).To(BeEmpty(), "a URI outside the attempt's prefix is dropped")
		Expect(got.Status.LeaseName).To(BeEmpty())
		Expect(leaseExists(e, lease)).To(BeFalse())
		acc := e.getAccount()
		Expect(meta.IsStatusConditionTrue(acc.Status.Conditions, CondReady)).To(BeTrue())
		Expect(acc.Status.Meters).To(HaveLen(1))
		Expect(acc.Status.CooldownUntil).To(BeNil())
	})

	It("cools the account down on a usage limit, capped, and holds later tasks until it resets", func() {
		e := newEnv(ctx, "hal")
		t := e.task("limit", false)
		got, _ := e.reconcile(t, 2)
		farFuture := metav1.NewTime(time.Now().Add(365 * 24 * time.Hour))
		finishJob(got, got.Status.JobName, false,
			&corev1.ContainerStateTerminated{ExitCode: runner.ExitQuotaExhausted, Message: report(runner.Report{
				Result: switchyardv1alpha1.RunResultQuotaExhausted,
				Quota:  &switchyardv1alpha1.QuotaStatus{Exhausted: new(true), ResetsAt: &farFuture},
			})}, &corev1.ContainerStateTerminated{ExitCode: 0}, nil)
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseFailed))
		Expect(cond(got, CondSucceeded).Reason).To(Equal(string(switchyardv1alpha1.RunResultQuotaExhausted)))
		acc := e.getAccount()
		Expect(acc.Status.CooldownUntil).NotTo(BeNil())
		Expect(acc.Status.CooldownUntil.Time).To(BeTemporally("~", time.Now().Add(8*24*time.Hour), time.Minute))
		Expect(acc.Status.LastQuotaEvent.Run).To(Equal(e.ns + "/limit"))

		_, err := e.accounts.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(acc)})
		Expect(err).NotTo(HaveOccurred())
		Expect(meta.IsStatusConditionTrue(e.getAccount().Status.Conditions, CondCoolingDown)).To(BeTrue())

		next, res := e.reconcile(e.task("after", false), 2)
		Expect(cond(next, CondScheduled).Reason).To(Equal(ReasonCoolingDown))
		Expect(next.Status.Attempts).To(BeEmpty())
		Expect(res.RequeueAfter).To(BeNumerically(">", time.Hour))
	})

	It("retries ordinary failures up to settings.retries, then fails with AttemptsExhausted", func() {
		e := newEnv(ctx, "ivy")
		t := validTask("flaky")
		t.Namespace, t.Spec.AccountRef, t.Spec.Held = e.ns, e.account.Name, new(false)
		t.Spec.Settings = &switchyardv1alpha1.RunSettings{Retries: new(int32(1))}
		Expect(k8sClient.Create(ctx, t)).To(Succeed())
		fail := func(got *switchyardv1alpha1.AgentTask) {
			finishJob(got, got.Status.JobName, false, &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error",
				Message: report(runner.Report{Result: switchyardv1alpha1.RunResultSucceeded, Message: "lies"})},
				&corev1.ContainerStateTerminated{ExitCode: 0}, nil)
		}
		got, _ := e.reconcile(t, 2)
		fail(got)
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Attempts[0].Result).To(Equal(switchyardv1alpha1.RunResultFailed),
			"exit 1 is Failed whatever the report claims")
		Expect(cond(got, CondScheduled).Reason).To(Equal(ReasonRetrying))
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhasePending))

		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Attempts).To(HaveLen(2))
		Expect(got.Status.JobName).To(Equal(job.Name(got, 1)))
		fail(got)
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseFailed))
		Expect(cond(got, CondSucceeded).Reason).To(Equal(ReasonAttemptsExhausted))
		Expect(got.Status.LeaseName).To(BeEmpty())
	})

	It("ends the attempt as LoginSecretMissing when the login Secret does not resolve", func() {
		e := newEnv(ctx, "jo")
		t := e.task("nosecret", false)
		got, _ := e.reconcile(t, 2)
		pod := makePod(got, got.Status.JobName)
		pod.Status.Phase = corev1.PodPending
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: job.CLIContainer, Image: testImage,
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CreateContainerConfigError",
				Message: "secret \"jo-claude-code\" not found"}}}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Result).To(Equal(switchyardv1alpha1.RunResultLoginSecretMissing))
		Expect(got.Status.Phase).To(Equal(switchyardv1alpha1.RunPhaseFailed))
		j := &batchv1.Job{}
		err := k8sClient.Get(ctx, types.NamespacedName{Namespace: e.ns, Name: got.Status.JobName}, j)
		Expect(apierrors.IsNotFound(err) || !j.DeletionTimestamp.IsZero()).To(BeTrue(), "the stuck Job is deleted")
		ready := meta.FindStatusCondition(e.getAccount().Status.Conditions, CondReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(string(switchyardv1alpha1.RunResultLoginSecretMissing)))
	})

	It("waits for a slot when every slot is in use", func() {
		e := newEnv(ctx, "kim")
		first, _ := e.reconcile(e.task("first", false), 2)
		Expect(first.Status.LeaseName).NotTo(BeEmpty())
		second, res := e.reconcile(e.task("second", false), 2)
		Expect(cond(second, CondScheduled).Reason).To(Equal(ReasonNoLoginAvailable))
		Expect(res.RequeueAfter).To(Equal(noSlotRetry))
	})

	It("marks a task Unsandboxed when the operator opts out", func() {
		e := newEnv(ctx, "lee")
		e.tasks.Job.Sandbox = job.SandboxPolicy{Required: false}
		got, _ := e.reconcile(e.task("kind", false), 2)
		Expect(cond(got, CondUnsandboxed).Status).To(Equal(metav1.ConditionTrue))
	})

	It("deletes the Job and frees the slot when the task is deleted", func() {
		e := newEnv(ctx, "max")
		t := e.task("gone", false)
		got, _ := e.reconcile(t, 2)
		lease, jobName := got.Status.LeaseName, got.Status.JobName
		Expect(k8sClient.Delete(ctx, got)).To(Succeed())
		gone, _ := e.reconcile(t, 1)
		Expect(gone).To(BeNil())
		Expect(leaseExists(e, lease)).To(BeFalse())
		j := &batchv1.Job{}
		err := k8sClient.Get(ctx, types.NamespacedName{Namespace: e.ns, Name: jobName}, j)
		Expect(apierrors.IsNotFound(err) || !j.DeletionTimestamp.IsZero()).To(BeTrue())
	})

	It("recreates a Job that was never created after the attempt was recorded", func() {
		e := newEnv(ctx, "ned")
		t := e.task("crash", false)
		got, _ := e.reconcile(t, 2)
		j := &batchv1.Job{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Namespace: e.ns, Name: got.Status.JobName}, j)).To(Succeed())
		Expect(k8sClient.Delete(ctx, j, client.PropagationPolicy(metav1.DeletePropagationBackground))).To(Succeed())
		Eventually(func() bool {
			return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(j), &batchv1.Job{}))
		}).Should(BeTrue())
		_, _ = e.reconcile(t, 1)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(j), &batchv1.Job{})).To(Succeed())

		// A Job that disappears later ends the attempt instead of running twice.
		e.tasks.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
		Expect(k8sClient.Delete(ctx, j, client.PropagationPolicy(metav1.DeletePropagationBackground))).To(Succeed())
		Eventually(func() bool {
			return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(j), &batchv1.Job{}))
		}).Should(BeTrue())
		got, _ = e.reconcile(t, 1)
		Expect(got.Status.Result).To(Equal(switchyardv1alpha1.RunResultFailed))
		Expect(got.Status.Attempts[0].Message).To(ContainSubstring("deleted"))
	})
})

var _ = DescribeTable("classify",
	func(cli, clone *corev1.ContainerStateTerminated, jobReason string, want switchyardv1alpha1.RunResult) {
		task := validTask("c")
		j := &batchv1.Job{Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{
			{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: jobReason}}}}
		pod := &corev1.Pod{}
		if clone != nil {
			pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: job.CloneContainer, State: corev1.ContainerState{Terminated: clone}}}
		}
		if cli != nil {
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: job.CLIContainer, State: corev1.ContainerState{Terminated: cli}}}
		}
		Expect(classify(j, pod, task, 0).result).To(Equal(want))
	},
	Entry("commit mismatch", nil, &corev1.ContainerStateTerminated{ExitCode: runner.ExitCommitMismatch}, "", switchyardv1alpha1.RunResultCommitMismatch),
	Entry("clone failure", nil, &corev1.ContainerStateTerminated{ExitCode: 1}, "", switchyardv1alpha1.RunResultFailed),
	Entry("timeout exit", &corev1.ContainerStateTerminated{ExitCode: runner.ExitTimeout}, nil, "", switchyardv1alpha1.RunResultTimeout),
	Entry("job deadline with no cli exit", nil, nil, batchv1.JobReasonDeadlineExceeded, switchyardv1alpha1.RunResultTimeout),
	Entry("patch too large", &corev1.ContainerStateTerminated{ExitCode: 1, Message: `{"result":"PatchTooLarge"}`}, nil, "", switchyardv1alpha1.RunResultPatchTooLarge),
	Entry("a report cannot claim a quota hit without exit 75", &corev1.ContainerStateTerminated{ExitCode: 1, Message: `{"result":"QuotaExhausted"}`}, nil, "", switchyardv1alpha1.RunResultFailed),
	Entry("garbage report", &corev1.ContainerStateTerminated{ExitCode: 2, Message: "not json"}, nil, "", switchyardv1alpha1.RunResultFailed),
)
