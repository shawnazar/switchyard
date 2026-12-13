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
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/recorder"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/job"
	"github.com/shawnazar/switchyard/internal/redact"
	"github.com/shawnazar/switchyard/internal/slots"
)

// Finalizer lets the controller delete a task's Job and free its slot Lease,
// which lives in another namespace and so cannot be garbage collected.
const Finalizer = "switchyard.shawnazar.me/cleanup"

// Condition types and reasons on AgentTask.
const (
	CondAdmitted    = "Admitted"
	CondScheduled   = "Scheduled"
	CondRunning     = "Running"
	CondSucceeded   = "Succeeded"
	CondUnsandboxed = "Unsandboxed"

	ReasonAdmitted          = "Admitted"
	ReasonAccountNotFound   = "AccountNotFound"
	ReasonAccountNotAllowed = "AccountNotAllowed"
	ReasonHeld              = "Held"
	ReasonCoolingDown       = "CoolingDown"
	ReasonNoLoginAvailable  = "NoLoginAvailable"
	ReasonScheduled         = "Scheduled"
	ReasonRetrying          = "Retrying"
	ReasonPodRunning        = "PodRunning"
	ReasonPodNotRunning     = "PodNotRunning"
	ReasonFinished          = "Finished"
	ReasonAttemptsExhausted = "AttemptsExhausted"
	ReasonSandboxOptOut     = "SandboxOptOut"
)

const (
	accountRefIndex = "spec.accountRef"
	jobNameLabel    = "batch.kubernetes.io/job-name"
	// noSlotRetry is how often a task waiting for a slot checks again, in case a
	// Lease change was missed.
	noSlotRetry = 30 * time.Second
	// maxMessage caps messages copied into status.
	maxMessage = 1024
)

// AgentTaskReconciler runs each AgentTask as one or more attempts, each a slot
// Lease plus a hardened Job in the task's namespace. It never gets, lists or
// watches Secrets (ADR 0003).
type AgentTaskReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Slots    *slots.Slots
	Job      job.Config
	Recorder recorder.EventRecorder
	// DefaultCooldown applies when a usage limit has no reset time. Default 1h.
	DefaultCooldown time.Duration
	// MaxCooldown caps a reported reset time, so a bad report cannot lock an
	// account for long. Default 8 days (one weekly window plus a day).
	MaxCooldown time.Duration
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// WatchNamespaces are the namespaces whose tasks this controller runs. Empty means all.
	WatchNamespaces []string
}

// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agenttasks,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agenttasks/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agenttasks/finalizers,verbs=update
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// Reconcile moves a task one step: admit, wait while held or cooling down, take
// a slot, create the attempt's Job, observe it, record the result, and retry
// ordinary failures.
func (r *AgentTaskReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	task := &switchyardv1alpha1.AgentTask{}
	if err := r.Get(ctx, req.NamespacedName, task); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !task.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.finalize(ctx, task)
	}
	if controllerutil.AddFinalizer(task, Finalizer) {
		// The update triggers the next reconcile.
		return ctrl.Result{}, r.Update(ctx, task)
	}
	before := task.Status.DeepCopy()
	var events []func()
	res, err := r.step(context.WithValue(ctx, deferredEventsKey{}, &events), task)
	if err != nil {
		return ctrl.Result{}, err
	}
	task.Status.ObservedGeneration = &task.Generation
	task.Status.Phase = phase(task)
	if !equality.Semantic.DeepEqual(before, &task.Status) {
		if err := r.Status().Update(ctx, task); err != nil {
			return ctrl.Result{}, err
		}
	}
	for _, send := range events {
		send()
	}
	return res, nil
}

type deferredEventsKey struct{}

// deferEvent queues send until Reconcile has written the task's status, or
// runs it now when there is no queue.
func deferEvent(ctx context.Context, send func()) {
	if q, ok := ctx.Value(deferredEventsKey{}).(*[]func()); ok {
		*q = append(*q, send)
		return
	}
	send()
}

func (r *AgentTaskReconciler) step(ctx context.Context, task *switchyardv1alpha1.AgentTask) (ctrl.Result, error) {
	if finished(task) {
		// A crash after recording the result may have left the slot held.
		return ctrl.Result{}, r.releaseSlot(ctx, task)
	}
	if cur := current(task); cur != nil {
		return r.observe(ctx, task, cur)
	}
	account, built, ok, err := r.admit(ctx, task, len(task.Status.Attempts))
	if err != nil || !ok {
		return ctrl.Result{}, err
	}
	if ptrDeref(task.Spec.Held) {
		r.setCond(task, CondScheduled, metav1.ConditionFalse, ReasonHeld, "held: an external scheduler releases the task")
		return ctrl.Result{}, nil
	}
	if until := account.Status.CooldownUntil; until != nil && until.After(r.now()) {
		r.setCond(task, CondScheduled, metav1.ConditionFalse, ReasonCoolingDown,
			fmt.Sprintf("account %s is cooling down until %s", account.Name, until.UTC().Format(time.RFC3339)))
		return ctrl.Result{RequeueAfter: until.Sub(r.now()) + time.Second}, nil
	}
	return r.start(ctx, task, account, built)
}

// admit checks that the task may run on its account, and builds the Job.
func (r *AgentTaskReconciler) admit(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, attempt int,
) (*switchyardv1alpha1.AgentAccount, *job.Result, bool, error) {
	deny := func(reason, msg string) (*switchyardv1alpha1.AgentAccount, *job.Result, bool, error) {
		r.setCond(task, CondAdmitted, metav1.ConditionFalse, reason, msg)
		return nil, nil, false, nil
	}
	account := &switchyardv1alpha1.AgentAccount{}
	err := r.Get(ctx, types.NamespacedName{Namespace: r.Slots.Namespace, Name: task.Spec.AccountRef}, account)
	if apierrors.IsNotFound(err) {
		return deny(ReasonAccountNotFound, "AgentAccount "+task.Spec.AccountRef+" not found")
	}
	if err != nil {
		return nil, nil, false, err
	}
	if account.Spec.CLI != task.Spec.CLI {
		return deny(ReasonAccountNotAllowed, fmt.Sprintf("account is for %s, task is for %s", account.Spec.CLI, task.Spec.CLI))
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: task.Namespace}, ns); err != nil {
		return nil, nil, false, err
	}
	sel, err := metav1.LabelSelectorAsSelector(account.Spec.AllowedNamespaces)
	if err != nil || account.Spec.AllowedNamespaces == nil || !sel.Matches(labelSet(ns.Labels)) {
		return deny(ReasonAccountNotAllowed, "namespace "+task.Namespace+" is not allowed to use the account")
	}
	if !imageAllowed(account.Spec.AllowedImages, task.Spec.Image) {
		return deny(ReasonAccountNotAllowed, "image is not on the account's allowedImages")
	}
	built, err := job.Build(r.Job, task, account, attempt)
	if refused, ok := errors.AsType[*job.RefusedError](err); ok {
		return deny(refused.Reason, refused.Message)
	}
	if err != nil {
		return nil, nil, false, err
	}
	r.setCond(task, CondAdmitted, metav1.ConditionTrue, ReasonAdmitted, "")
	return account, built, true, nil
}

// start takes a slot and creates the attempt's Job. The slot and the attempt are
// written to status before the Job exists, so a crash in between leaves a
// record the next reconcile resumes from.
func (r *AgentTaskReconciler) start(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, account *switchyardv1alpha1.AgentAccount, built *job.Result,
) (ctrl.Result, error) {
	lease, err := r.Slots.Acquire(ctx, account, task)
	if errors.Is(err, slots.ErrNoSlot) {
		r.setCond(task, CondScheduled, metav1.ConditionFalse, ReasonNoLoginAvailable,
			fmt.Sprintf("all %d slots of account %s are in use", slots.MaxConcurrent(account), account.Name))
		return ctrl.Result{RequeueAfter: noSlotRetry}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	now := metav1.NewTime(r.now())
	n := int32(len(task.Status.Attempts))
	task.Status.Attempts = append(task.Status.Attempts, switchyardv1alpha1.Attempt{
		Number: &n, Account: account.Name, JobName: built.Job.Name, StartTime: &now,
	})
	task.Status.LeaseName = lease
	task.Status.JobName = built.Job.Name
	task.Status.Result = ""
	if task.Status.StartTime == nil {
		task.Status.StartTime = &now
	}
	r.setCond(task, CondScheduled, metav1.ConditionTrue, ReasonScheduled,
		fmt.Sprintf("attempt %d on account %s, slot %s", n, account.Name, lease))
	r.setCond(task, CondRunning, metav1.ConditionFalse, ReasonPodNotRunning, "")
	if built.Unsandboxed {
		r.setCond(task, CondUnsandboxed, metav1.ConditionTrue, ReasonSandboxOptOut,
			"the operator allows tasks without a sandbox runtime (sandbox.required: false)")
	}
	task.Status.ObservedGeneration = &task.Generation
	task.Status.Phase = phase(task)
	if err := r.Status().Update(ctx, task); err != nil {
		// The slot stays with this task; the next reconcile finds it via Acquire.
		return ctrl.Result{}, err
	}
	if err := r.Create(ctx, built.Job); err != nil && !apierrors.IsAlreadyExists(err) {
		return ctrl.Result{}, err
	}
	r.event(task, corev1.EventTypeNormal, "AttemptStarted", "Start",
		"attempt %d started as Job %s on account %s", n, built.Job.Name, account.Name)
	if built.Unsandboxed {
		r.event(task, corev1.EventTypeWarning, CondUnsandboxed, "Start",
			"attempt %d runs without a sandbox runtime", n)
	}
	return ctrl.Result{}, nil
}

// observe follows the current attempt's Job and pod.
func (r *AgentTaskReconciler) observe(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, cur *switchyardv1alpha1.Attempt,
) (ctrl.Result, error) {
	j := &batchv1.Job{}
	err := r.Get(ctx, types.NamespacedName{Namespace: task.Namespace, Name: cur.JobName}, j)
	if apierrors.IsNotFound(err) {
		return r.recreate(ctx, task, cur)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	pod, err := r.podOf(ctx, task.Namespace, cur.JobName)
	if err != nil {
		return ctrl.Result{}, err
	}
	if done, failed := jobFinished(j); done || failed {
		return ctrl.Result{}, r.finish(ctx, task, cur, classify(j, pod, task, int(ptrDeref32(cur.Number))))
	}
	if pod != nil {
		if o, stuck := stuckOnConfig(pod); stuck {
			// The kubelet cannot resolve a secretKeyRef: the pod would wait until
			// the deadline. End the attempt now.
			if err := r.Delete(ctx, j, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{}, r.finish(ctx, task, cur, o)
		}
		if pod.Status.Phase == corev1.PodRunning {
			r.setCond(task, CondRunning, metav1.ConditionTrue, ReasonPodRunning, "pod "+pod.Name+" is running")
		}
	}
	return ctrl.Result{}, nil
}

// recreate handles a recorded attempt whose Job is missing: the controller
// stopped between writing status and creating the Job, or someone deleted it.
func (r *AgentTaskReconciler) recreate(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, cur *switchyardv1alpha1.Attempt,
) (ctrl.Result, error) {
	n := int(ptrDeref32(cur.Number))
	account := &switchyardv1alpha1.AgentAccount{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Slots.Namespace, Name: cur.Account}, account); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.finish(ctx, task, cur, outcome{result: switchyardv1alpha1.RunResultFailed,
				message: "the attempt's Job and account are gone"})
		}
		return ctrl.Result{}, err
	}
	// Only a Job that was never created is created again; one that existed and
	// is gone (deleted by hand, or removed by its TTL while the controller was
	// down) ends the attempt, so work never runs twice by surprise.
	if cur.StartTime != nil && r.now().Sub(cur.StartTime.Time) > time.Minute {
		return ctrl.Result{}, r.finish(ctx, task, cur, outcome{result: switchyardv1alpha1.RunResultFailed,
			message: "the attempt's Job was deleted"})
	}
	built, err := job.Build(r.Job, task, account, n)
	if err != nil {
		return ctrl.Result{}, r.finish(ctx, task, cur, outcome{result: switchyardv1alpha1.RunResultFailed, message: err.Error()})
	}
	if err := r.Create(ctx, built.Job); err != nil && !apierrors.IsAlreadyExists(err) {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// finish records an attempt's outcome, frees its slot, updates the account and
// either ends the task or leaves it to start the next attempt.
func (r *AgentTaskReconciler) finish(
	ctx context.Context, task *switchyardv1alpha1.AgentTask, cur *switchyardv1alpha1.Attempt, o outcome,
) error {
	now := metav1.NewTime(r.now())
	cur.Result = o.result
	// A report comes from a container the agent controls: redact again before the
	// message reaches status, conditions, Events or logs.
	cur.Message = truncate(redact.String(o.message), maxMessage)
	cur.CompletionTime = &now
	task.Status.Result = o.result
	task.Status.Artifacts = o.artifacts
	task.Status.Quota = deref(o.quota)
	task.Status.Usage = deref(o.usage)
	r.setCond(task, CondRunning, metav1.ConditionFalse, ReasonFinished, "")

	if err := r.updateAccount(ctx, task, cur, o); err != nil {
		return err
	}
	if err := r.releaseSlot(ctx, task); err != nil {
		return err
	}
	eventType := corev1.EventTypeNormal
	if o.result != switchyardv1alpha1.RunResultSucceeded {
		eventType = corev1.EventTypeWarning
	}
	// Sent only after the status write succeeds: if it conflicts, the next
	// reconcile finishes the attempt again and would repeat the Event.
	deferEvent(ctx, func() {
		r.event(task, eventType, "Attempt"+string(o.result), "Finish", "attempt %d: %s",
			ptrDeref32(cur.Number), oneLine(cur.Message, string(o.result)))
	})

	retries := 0
	if s := task.Spec.Settings; s != nil && s.Retries != nil {
		retries = int(*s.Retries)
	}
	retryable := o.result == switchyardv1alpha1.RunResultFailed || o.result == switchyardv1alpha1.RunResultTimeout
	if retryable && len(task.Status.Attempts) <= retries {
		r.setCond(task, CondScheduled, metav1.ConditionFalse, ReasonRetrying,
			fmt.Sprintf("attempt %d ended %s; %d of %d retries left", ptrDeref32(cur.Number), o.result,
				retries-len(task.Status.Attempts)+1, retries))
		return nil
	}
	task.Status.CompletionTime = &now
	if o.result == switchyardv1alpha1.RunResultSucceeded {
		r.setCond(task, CondSucceeded, metav1.ConditionTrue, string(o.result), "")
		return nil
	}
	reason := string(o.result)
	if retryable && retries > 0 {
		reason = ReasonAttemptsExhausted
	}
	r.setCond(task, CondSucceeded, metav1.ConditionFalse, reason, truncate(cur.Message, maxMessage))
	return nil
}

func (r *AgentTaskReconciler) releaseSlot(ctx context.Context, task *switchyardv1alpha1.AgentTask) error {
	if task.Status.LeaseName == "" {
		return nil
	}
	if err := r.Slots.Release(ctx, task.Status.LeaseName, task.UID); err != nil {
		return err
	}
	task.Status.LeaseName = ""
	return nil
}

// finalize stops the task's Jobs and frees its slot, then lets the task go.
func (r *AgentTaskReconciler) finalize(ctx context.Context, task *switchyardv1alpha1.AgentTask) error {
	if !controllerutil.ContainsFinalizer(task, Finalizer) {
		return nil
	}
	jobs := &batchv1.JobList{}
	if err := r.List(ctx, jobs, client.InNamespace(task.Namespace),
		client.MatchingLabels{job.TaskUIDLabel: string(task.UID)}); err != nil {
		return err
	}
	for i := range jobs.Items {
		err := r.Delete(ctx, &jobs.Items[i], client.PropagationPolicy(metav1.DeletePropagationBackground))
		if client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	if task.Status.LeaseName != "" {
		if err := r.Slots.Release(ctx, task.Status.LeaseName, task.UID); err != nil {
			return err
		}
	}
	controllerutil.RemoveFinalizer(task, Finalizer)
	return r.Update(ctx, task)
}

func (r *AgentTaskReconciler) podOf(ctx context.Context, namespace, jobName string) (*corev1.Pod, error) {
	pods := &corev1.PodList{}
	if err := r.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{jobNameLabel: jobName}); err != nil {
		return nil, err
	}
	var newest *corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		if newest == nil || p.CreationTimestamp.After(newest.CreationTimestamp.Time) {
			newest = p
		}
	}
	return newest, nil
}

func (r *AgentTaskReconciler) setCond(task *switchyardv1alpha1.AgentTask, t string, s metav1.ConditionStatus, reason, msg string) {
	meta.SetStatusCondition(&task.Status.Conditions, metav1.Condition{
		Type: t, Status: s, Reason: reason, Message: truncate(msg, maxMessage), ObservedGeneration: task.Generation,
	})
}

func (r *AgentTaskReconciler) event(task *switchyardv1alpha1.AgentTask, eventType, reason, action, note string, args ...any) {
	if r.Recorder != nil {
		r.Recorder.Eventf(task, nil, eventType, reason, action, note, args...)
	}
}

func (r *AgentTaskReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// SetupWithManager watches tasks, their Jobs and pods, their accounts, slot
// Leases and namespace labels, which can each unblock or end a task.
func (r *AgentTaskReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &switchyardv1alpha1.AgentTask{}, accountRefIndex,
		func(o client.Object) []string {
			return []string{o.(*switchyardv1alpha1.AgentTask).Spec.AccountRef}
		}); err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&switchyardv1alpha1.AgentTask{}).
		Owns(&batchv1.Job{}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(taskForPod),
			builder.WithPredicates(predicate.NewPredicateFuncs(managed))).
		Watches(&switchyardv1alpha1.AgentAccount{}, handler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, o client.Object) []reconcile.Request {
				return r.tasksForAccount(ctx, o.GetName())
			})).
		Watches(&coordinationv1.Lease{}, handler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, o client.Object) []reconcile.Request {
				return r.tasksForAccount(ctx, o.GetAnnotations()[slots.AccountAnnotation])
			}), builder.WithPredicates(predicate.NewPredicateFuncs(isSlot))).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(r.tasksInNamespace),
			builder.WithPredicates(predicate.LabelChangedPredicate{})).
		Named("agenttask").
		Complete(r)
}

func managed(o client.Object) bool { return o.GetLabels()[job.TaskUIDLabel] != "" }

func taskForPod(_ context.Context, o client.Object) []reconcile.Request {
	name := o.GetAnnotations()[job.TaskNameAnnotation]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: o.GetNamespace(), Name: name}}}
}

func (r *AgentTaskReconciler) tasksForAccount(ctx context.Context, account string) []reconcile.Request {
	if account == "" {
		return nil
	}
	tasks := &switchyardv1alpha1.AgentTaskList{}
	if err := r.List(ctx, tasks, client.MatchingFields{accountRefIndex: account}); err != nil {
		logf.FromContext(ctx).Error(err, "Listing tasks for account", "account", account)
		return nil
	}
	return requests(tasks)
}

func (r *AgentTaskReconciler) tasksInNamespace(ctx context.Context, o client.Object) []reconcile.Request {
	// Namespaces are watched cluster-wide; tasks only in WatchNamespaces.
	if len(r.WatchNamespaces) > 0 && !slices.Contains(r.WatchNamespaces, o.GetName()) {
		return nil
	}
	tasks := &switchyardv1alpha1.AgentTaskList{}
	if err := r.List(ctx, tasks, client.InNamespace(o.GetName())); err != nil {
		logf.FromContext(ctx).Error(err, "Listing tasks in namespace", "namespace", o.GetName())
		return nil
	}
	return requests(tasks)
}

func requests(tasks *switchyardv1alpha1.AgentTaskList) []reconcile.Request {
	var out []reconcile.Request
	for i := range tasks.Items {
		if !finished(&tasks.Items[i]) {
			out = append(out, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&tasks.Items[i])})
		}
	}
	return out
}

// current returns the attempt in progress, if any.
func current(task *switchyardv1alpha1.AgentTask) *switchyardv1alpha1.Attempt {
	if n := len(task.Status.Attempts); n > 0 && task.Status.Attempts[n-1].Result == "" {
		return &task.Status.Attempts[n-1]
	}
	return nil
}

func finished(task *switchyardv1alpha1.AgentTask) bool {
	c := meta.FindStatusCondition(task.Status.Conditions, CondSucceeded)
	return c != nil && c.Status != metav1.ConditionUnknown
}

// phase summarizes the conditions.
func phase(task *switchyardv1alpha1.AgentTask) switchyardv1alpha1.RunPhase {
	if c := meta.FindStatusCondition(task.Status.Conditions, CondSucceeded); c != nil {
		switch c.Status {
		case metav1.ConditionTrue:
			return switchyardv1alpha1.RunPhaseSucceeded
		case metav1.ConditionFalse:
			return switchyardv1alpha1.RunPhaseFailed
		}
	}
	if meta.IsStatusConditionTrue(task.Status.Conditions, CondRunning) {
		return switchyardv1alpha1.RunPhaseRunning
	}
	if c := meta.FindStatusCondition(task.Status.Conditions, CondScheduled); c != nil && c.Reason == ReasonHeld &&
		current(task) == nil {
		return switchyardv1alpha1.RunPhaseHeld
	}
	return switchyardv1alpha1.RunPhasePending
}

func imageAllowed(allowed []string, image string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if image == a || (strings.HasSuffix(a, "/") && strings.HasPrefix(image, a)) {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func oneLine(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func ptrDeref(b *bool) bool { return b != nil && *b }

func ptrDeref32(i *int32) int32 {
	if i == nil {
		return 0
	}
	return *i
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
