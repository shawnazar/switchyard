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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/slots"
)

var _ = Describe("Reconcilers", func() {
	ctx := context.Background()

	It("reconcile an AgentTask without error", func() {
		run := validTask("reconcile-run")
		Expect(k8sClient.Create(ctx, run)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, run)).To(Succeed()) })

		r := &AgentTaskReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: run.Name, Namespace: run.Namespace}})
		Expect(err).NotTo(HaveOccurred())
	})

	It("publishes activeRuns on an AgentAccount", func() {
		account := validAccount("grace")
		account.Spec.MaxConcurrent = 2
		Expect(k8sClient.Create(ctx, account)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, account)).To(Succeed()) })

		s := &slots.Slots{Client: k8sClient, Reader: k8sClient, Namespace: account.Namespace}
		r := &AgentAccountReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Slots: s}
		key := types.NamespacedName{Name: account.Name, Namespace: account.Namespace}
		activeRuns := func() int32 {
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
			Expect(err).NotTo(HaveOccurred())
			got := &switchyardv1alpha1.AgentAccount{}
			Expect(k8sClient.Get(ctx, key, got)).To(Succeed())
			Expect(got.Status.ObservedGeneration).To(HaveValue(Equal(got.Generation)))
			return *got.Status.ActiveRuns
		}
		Expect(activeRuns()).To(BeEquivalentTo(0))

		task := validTask("grace-task")
		Expect(k8sClient.Create(ctx, task)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, task)).To(Succeed()) })
		lease, err := s.Acquire(ctx, account, task)
		Expect(err).NotTo(HaveOccurred())
		Expect(activeRuns()).To(BeEquivalentTo(1))

		Expect(s.Release(ctx, lease, task.UID)).To(Succeed())
		Expect(activeRuns()).To(BeEquivalentTo(0))
	})
})
