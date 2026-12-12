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
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/job"
)

var _ = Describe("Built Jobs", func() {
	ctx := context.Background()

	It("are accepted by the API server", func() {
		task := validTask("job-shape")
		task.UID = "6f0d3c1a-1111-4222-8333-944455556666"
		task.Spec.Workspace.Credentials = &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: "git-creds"}, Key: "token",
		}
		task.Spec.Output.S3 = switchyardv1alpha1.S3Output{
			Endpoint: "https://s3.example.com", Bucket: "runs",
			Credentials: switchyardv1alpha1.S3Credentials{
				AccessKeyID:     &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "s3"}, Key: "id"},
				SecretAccessKey: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "s3"}, Key: "secret"},
			},
		}
		cfg := job.Config{
			CloneImage:    testImage,
			UploaderImage: testImage,
			Sandbox:       job.SandboxPolicy{Required: true, DefaultRuntimeClass: "gvisor"},
		}
		res, err := job.Build(cfg, task, validAccount("ida"), 1)
		Expect(err).NotTo(HaveOccurred())
		res.Job.OwnerReferences = nil // the task is not stored in this test
		Expect(k8sClient.Create(ctx, res.Job, client.DryRunAll)).To(Succeed())
	})
})
