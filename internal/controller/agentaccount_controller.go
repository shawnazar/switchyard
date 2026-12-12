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
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/slots"
)

// AgentAccountReconciler publishes AgentAccount state for external schedulers:
// status.activeRuns (held slots) and the CoolingDown condition. The task
// reconciler writes cooldownUntil, lastQuotaEvent, meters and Ready.
type AgentAccountReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Slots  *slots.Slots
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/finalizers,verbs=update
// +kubebuilder:rbac:groups=coordination.k8s.io,namespace=system,resources=leases,verbs=get;list;watch;create;update;delete

// Reconcile sets status.activeRuns from the account's slot Leases and the
// CoolingDown condition from cooldownUntil, and requeues for the cooldown's end.
// The controller never gets, lists or watches Secrets (ADR 0003).
func (r *AgentAccountReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	account := &switchyardv1alpha1.AgentAccount{}
	if err := r.Get(ctx, req.NamespacedName, account); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	active, err := r.Slots.Active(ctx, account.Name)
	if err != nil {
		return ctrl.Result{}, err
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	var res ctrl.Result
	cooling := metav1.Condition{Type: CondCoolingDown, Status: metav1.ConditionFalse, Reason: ReasonNoCooldown,
		ObservedGeneration: account.Generation}
	if until := account.Status.CooldownUntil; until != nil && until.After(now) {
		cooling.Status, cooling.Reason = metav1.ConditionTrue, ReasonUsageLimit
		cooling.Message = "usage limit reached; resets at " + until.UTC().Format(time.RFC3339)
		res.RequeueAfter = until.Sub(now) + time.Second
	}
	before := account.Status.DeepCopy()
	account.Status.ActiveRuns = &active
	account.Status.ObservedGeneration = &account.Generation
	meta.SetStatusCondition(&account.Status.Conditions, cooling)
	if equality.Semantic.DeepEqual(before, &account.Status) {
		return res, nil
	}
	// Update, not a merge patch: the task reconciler writes other status fields,
	// and the resourceVersion check keeps either from overwriting the other.
	return res, r.Status().Update(ctx, account)
}

// SetupWithManager sets up the controller with the Manager.
func (r *AgentAccountReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&switchyardv1alpha1.AgentAccount{}).
		Watches(&coordinationv1.Lease{},
			handler.EnqueueRequestsFromMapFunc(r.accountForLease),
			builder.WithPredicates(predicate.NewPredicateFuncs(isSlot))).
		Named("agentaccount").
		Complete(r)
}

func isSlot(obj client.Object) bool {
	_, ok := obj.GetLabels()[slots.SlotLabel]
	return ok
}

func (r *AgentAccountReconciler) accountForLease(_ context.Context, obj client.Object) []reconcile.Request {
	name := obj.GetAnnotations()[slots.AccountAnnotation]
	if name == "" || obj.GetNamespace() != r.Slots.Namespace {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: r.Slots.Namespace, Name: name}}}
}
