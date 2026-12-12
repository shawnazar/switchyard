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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

const (
	ownerLabel = "switchyard.shawnazar.me/owner"
	testCommit = "3f2a9c1e5b7d4a6f8e0c2b4d6a8f0e2c4b6d8a0f"
	testImage  = "registry.example.com/cli@sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

func validTask(name string) *switchyardv1alpha1.AgentTask {
	held := true
	return &switchyardv1alpha1.AgentTask{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: switchyardv1alpha1.AgentTaskSpec{
			CLI:        switchyardv1alpha1.CLIClaudeCode,
			Image:      testImage,
			AccountRef: "alice-claude-code",
			Held:       &held,
			Prompt:     "Summarize open TODOs.",
			Workspace: switchyardv1alpha1.Workspace{
				GitURL: "https://git.example.com/app.git",
				Commit: testCommit,
			},
		},
	}
}

func validAccount(owner string) *switchyardv1alpha1.AgentAccount {
	return &switchyardv1alpha1.AgentAccount{
		ObjectMeta: metav1.ObjectMeta{Name: owner + "-claude-code", Namespace: "default"},
		Spec: switchyardv1alpha1.AgentAccountSpec{
			CLI:   switchyardv1alpha1.CLIClaudeCode,
			Owner: owner,
			SecretRef: switchyardv1alpha1.LoginSecretRef{
				Name: owner + "-claude-code",
				Key:  "token",
			},
			AllowedNamespaces: &metav1.LabelSelector{
				MatchLabels: map[string]string{ownerLabel: owner},
			},
		},
	}
}
