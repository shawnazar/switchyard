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

	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

// AgentAccountReconciler publishes AgentAccount state for external schedulers. Slot and cooldown logic lands in #25 and #31.
type AgentAccountReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=switchyard.shawnazar.me,resources=agentaccounts/finalizers,verbs=update

// Reconcile is a no-op for now: the operator skeleton only registers the type.
// The controller never gets, lists or watches Secrets (ADR 0003).
func (r *AgentAccountReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	_ = logf.FromContext(ctx)

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *AgentAccountReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&switchyardv1alpha1.AgentAccount{}).
		Named("agentaccount").
		Complete(r)
}
