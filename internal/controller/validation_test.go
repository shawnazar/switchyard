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
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

var _ = Describe("AgentTask validation", func() {
	ctx := context.Background()

	It("accepts a valid pinned run", func() {
		run := validTask("valid-run")
		Expect(k8sClient.Create(ctx, run)).To(Succeed())
		Expect(k8sClient.Delete(ctx, run)).To(Succeed())
	})

	DescribeTable("rejects invalid runs on create",
		func(mutate func(*switchyardv1alpha1.AgentTask), message string) {
			run := validTask("invalid-run")
			mutate(run)
			err := k8sClient.Create(ctx, run)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(message))
		},
		Entry("short commit", func(r *switchyardv1alpha1.AgentTask) { r.Spec.Workspace.Commit = "3f2a9c1" },
			"commit"),
		Entry("uppercase commit", func(r *switchyardv1alpha1.AgentTask) {
			r.Spec.Workspace.Commit = "3F2A9C1E5B7D4A6F8E0C2B4D6A8F0E2C4B6D8A0F"
		}, "40-character lowercase hex"),
		Entry("image by tag", func(r *switchyardv1alpha1.AgentTask) { r.Spec.Image = "registry.example.com/cli:latest" },
			"pinned by digest"),
		Entry("unknown CLI", func(r *switchyardv1alpha1.AgentTask) { r.Spec.CLI = "other-cli" },
			"Unsupported value"),
		Entry("no prompt", func(r *switchyardv1alpha1.AgentTask) { r.Spec.Prompt = "" },
			"exactly one of prompt or promptFrom"),
		Entry("prompt and promptFrom", func(r *switchyardv1alpha1.AgentTask) {
			r.Spec.PromptFrom = switchyardv1alpha1.PromptSource{
				ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: "prompts"}, Key: "task",
				},
			}
		}, "exactly one of prompt or promptFrom"),
		Entry("file URL", func(r *switchyardv1alpha1.AgentTask) { r.Spec.Workspace.GitURL = "file:///etc" },
			"gitURL"),
		Entry("unknown permission mode", func(r *switchyardv1alpha1.AgentTask) {
			r.Spec.Settings = &switchyardv1alpha1.RunSettings{PermissionMode: "skip"}
		}, "permissionMode"),
		Entry("bad budget", func(r *switchyardv1alpha1.AgentTask) {
			r.Spec.Settings = &switchyardv1alpha1.RunSettings{MaxBudgetUSD: "lots"}
		}, "maxBudgetUSD"),
	)

	It("allows releasing a held run but nothing else to change", func() {
		run := validTask("immutable-run")
		Expect(k8sClient.Create(ctx, run)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, run)).To(Succeed()) })

		By("releasing the run")
		released := false
		run.Spec.Held = &released
		Expect(k8sClient.Update(ctx, run)).To(Succeed())

		By("changing the commit")
		run.Spec.Workspace.Commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		err := k8sClient.Update(ctx, run)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("workspace is immutable"))
	})

	It("rejects adding settings after creation", func() {
		run := validTask("add-settings-run")
		Expect(k8sClient.Create(ctx, run)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, run)).To(Succeed()) })

		run.Spec.Settings = &switchyardv1alpha1.RunSettings{Model: "some-model"}
		err := k8sClient.Update(ctx, run)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("immutable"))
	})
})

var _ = Describe("AgentAccount validation", func() {
	ctx := context.Background()

	It("accepts a login named <owner>-<cli>", func() {
		login := validAccount("alice")
		Expect(k8sClient.Create(ctx, login)).To(Succeed())
		Expect(k8sClient.Delete(ctx, login)).To(Succeed())
	})

	It("rejects a login with any other name", func() {
		login := validAccount("bob")
		login.Name = "bob-claude-max"
		err := k8sClient.Create(ctx, login)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("<owner>-<cli>"))
	})

	It("refuses a second login for the same owner and CLI", func() {
		first := validAccount("carol")
		Expect(k8sClient.Create(ctx, first)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, first)).To(Succeed()) })

		second := validAccount("carol")
		second.Spec.SecretRef.Name = "another-account"
		err := k8sClient.Create(ctx, second)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("already exists"))
	})

	It("rejects changing the owner", func() {
		login := validAccount("dave")
		Expect(k8sClient.Create(ctx, login)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, login)).To(Succeed()) })

		login.Spec.Owner = "erin"
		err := k8sClient.Update(ctx, login)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("owner is immutable"))
	})

	It("rejects an owner that is not a DNS label", func() {
		login := validAccount("Frank_Smith")
		err := k8sClient.Create(ctx, login)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Samples", func() {
	ctx := context.Background()

	DescribeTable("are valid against the CRDs",
		func(file string, obj client.Object) {
			data, err := os.ReadFile(filepath.Join("..", "..", "config", "samples", file))
			Expect(err).NotTo(HaveOccurred())
			Expect(yaml.Unmarshal(data, obj)).To(Succeed())
			obj.SetNamespace("default")
			Expect(k8sClient.Create(ctx, obj)).To(Succeed())
			Expect(k8sClient.Delete(ctx, obj)).To(Succeed())
		},
		Entry("AgentAccount", "switchyard_v1alpha1_agentaccount.yaml", &switchyardv1alpha1.AgentAccount{}),
		Entry("AgentTask", "switchyard_v1alpha1_agenttask.yaml", &switchyardv1alpha1.AgentTask{}),
	)
})
