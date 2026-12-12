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

	coordinationv1 "k8s.io/api/coordination/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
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
// for now status.activeRuns, the number of held slots. Cooldowns land in #31.
type AgentAccountReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Slots  *slots.Slots
}

// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/finalizers,verbs=update
// +kubebuilder:rbac:groups=coordination.k8s.io,namespace=system,resources=leases,verbs=get;list;watch;create;update;delete

// Reconcile sets status.activeRuns from the account's slot Leases.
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
	if ptr.Deref(account.Status.ActiveRuns, -1) == active &&
		ptr.Deref(account.Status.ObservedGeneration, -1) == account.Generation {
		return ctrl.Result{}, nil
	}
	base := account.DeepCopy()
	account.Status.ActiveRuns = &active
	account.Status.ObservedGeneration = &account.Generation
	return ctrl.Result{}, r.Status().Patch(ctx, account, client.MergeFrom(base))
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
