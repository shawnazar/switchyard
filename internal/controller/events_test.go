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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

var _ = Describe("Events", func() {
	It("sends an attempt's finish Event once, even when the status write conflicts", func() {
		e := newEnv(ctx, "una")
		rec := &notes{}
		e.tasks.Recorder = rec
		t := e.task("once", false)
		got, _ := e.reconcile(t, 2)
		finishJob(got, got.Status.JobName, true,
			&corev1.ContainerStateTerminated{ExitCode: 0, Message: report(runner.Report{Result: switchyardv1alpha1.RunResultSucceeded})},
			&corev1.ContainerStateTerminated{ExitCode: 0}, nil)

		// The first status write after the attempt finishes fails with a conflict.
		ww, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		conflicted := false
		e.tasks.Client = interceptor.NewClient(ww, interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				if !conflicted {
					if task, ok := obj.(*switchyardv1alpha1.AgentTask); ok && task.Status.Phase == switchyardv1alpha1.RunPhaseSucceeded {
						conflicted = true
						return apierrors.NewConflict(schema.GroupResource{Group: "switchyard.shawnazar.me", Resource: "agenttasks"}, obj.GetName(), nil)
					}
				}
				return c.SubResource(sub).Update(ctx, obj, opts...)
			},
		})
		key := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(t)}
		_, err = e.tasks.Reconcile(ctx, key)
		Expect(apierrors.IsConflict(err)).To(BeTrue())
		Expect(conflicted).To(BeTrue())
		for range 2 {
			_, err = e.tasks.Reconcile(ctx, key)
			Expect(err).NotTo(HaveOccurred())
		}

		finished := 0
		for _, n := range rec.all {
			if strings.Contains(n, "AttemptSucceeded") {
				finished++
			}
		}
		Expect(finished).To(Equal(1), "events: %v", rec.all)
	})
})
