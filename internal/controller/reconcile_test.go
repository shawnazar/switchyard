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
)

var _ = Describe("Reconcilers", func() {
	ctx := context.Background()

	It("reconcile a CLIRun without error", func() {
		run := validRun("reconcile-run")
		Expect(k8sClient.Create(ctx, run)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, run)).To(Succeed()) })

		r := &CLIRunReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: run.Name, Namespace: run.Namespace}})
		Expect(err).NotTo(HaveOccurred())
	})

	It("reconcile a CLILogin without error", func() {
		login := validLogin("grace")
		Expect(k8sClient.Create(ctx, login)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, login)).To(Succeed()) })

		r := &CLILoginReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: login.Name, Namespace: login.Namespace}})
		Expect(err).NotTo(HaveOccurred())
	})
})
