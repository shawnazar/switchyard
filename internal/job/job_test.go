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

package job

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	accountName = "alice-claude-code"
	cliImage    = "registry.example.com/agents/claude-code@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	cloneImage  = "registry.example.com/switchyard/clone@sha256:2222222222222222222222222222222222222222222222222222222222222222"
	upImage     = "registry.example.com/switchyard/uploader@sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

func config() Config {
	return Config{
		CloneImage: cloneImage, UploaderImage: upImage,
		Sandbox: SandboxPolicy{Required: true, DefaultRuntimeClass: "gvisor", AllowedRuntimeClasses: []string{"kata"}},
	}
}

func account() *switchyardv1alpha1.AgentAccount {
	return &switchyardv1alpha1.AgentAccount{
		ObjectMeta: metav1.ObjectMeta{Name: accountName, Namespace: "switchyard-system"},
		Spec: switchyardv1alpha1.AgentAccountSpec{
			CLI: switchyardv1alpha1.CLIClaudeCode, Owner: "alice",
			SecretRef: switchyardv1alpha1.LoginSecretRef{Name: accountName, Key: "token"},
		},
	}
}

func minimalTask() *switchyardv1alpha1.AgentTask {
	return &switchyardv1alpha1.AgentTask{
		ObjectMeta: metav1.ObjectMeta{Name: "summarize-todos", Namespace: "team-a", UID: "6f0d3c1a-1111-4222-8333-944455556666"},
		Spec: switchyardv1alpha1.AgentTaskSpec{
			CLI: switchyardv1alpha1.CLIClaudeCode, Image: cliImage, AccountRef: accountName,
			Prompt: "Summarize open TODOs.",
			Workspace: switchyardv1alpha1.Workspace{
				GitURL: "https://git.example.com/app.git", Commit: "3f2a9c1e5b7d4a6f8e0c2b4d6a8f0e2c4b6d8a0f",
			},
		},
	}
}

func fullTask() *switchyardv1alpha1.AgentTask {
	t := minimalTask()
	t.Spec.Workspace.Credentials = &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "git-creds"}, Key: "token",
	}
	t.Spec.Settings = &switchyardv1alpha1.RunSettings{
		Model: "some-model", Effort: "high", PermissionMode: switchyardv1alpha1.PermissionModeDontAsk, MaxTurns: 40, TimeoutSeconds: 1800, MaxBudgetUSD: "2.50",
		AllowedTools: []string{"Read", "Bash(git log:*)"}, DisallowedTools: []string{"WebFetch"},
	}
	t.Spec.Output.S3 = switchyardv1alpha1.S3Output{
		Endpoint: "https://s3.example.com", Bucket: "switchyard-runs", Prefix: "team-a", Region: "us-east-1",
		Credentials: switchyardv1alpha1.S3Credentials{
			AccessKeyID: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "s3-creds"}, Key: "access-key-id",
			},
			SecretAccessKey: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "s3-creds"}, Key: "secret-access-key",
			},
		},
	}
	t.Spec.Resources = &corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("8Gi")},
	}
	t.Spec.Sandbox.RuntimeClassName = "kata"
	return t
}

func TestGolden(t *testing.T) {
	unsandboxed := config()
	unsandboxed.Sandbox = SandboxPolicy{}
	promptCM := minimalTask()
	promptCM.Spec.Prompt = ""
	promptCM.Spec.PromptFrom.ConfigMapKeyRef = &corev1.ConfigMapKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "prompts"}, Key: "task",
	}
	promptSecret := minimalTask()
	promptSecret.Spec.Prompt = ""
	promptSecret.Spec.PromptFrom.SecretKeyRef = &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "prompts"}, Key: "task",
	}

	proxied := config()
	proxied.Proxy = Proxy{HTTPSProxy: "http://proxy.example.com:3128", NoProxy: "s3.example.internal,.svc"}

	for _, tc := range []struct {
		name        string
		cfg         Config
		task        *switchyardv1alpha1.AgentTask
		attempt     int
		unsandboxed bool
	}{
		{name: "minimal", cfg: config(), task: minimalTask(), attempt: 1},
		{name: "full", cfg: config(), task: fullTask(), attempt: 2},
		{name: "unsandboxed", cfg: unsandboxed, task: minimalTask(), attempt: 1, unsandboxed: true},
		{name: "prompt-configmap", cfg: config(), task: promptCM, attempt: 1},
		{name: "prompt-secret", cfg: config(), task: promptSecret, attempt: 1},
		{name: "proxy", cfg: proxied, task: fullTask(), attempt: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Build(tc.cfg, tc.task, account(), tc.attempt)
			if err != nil {
				t.Fatal(err)
			}
			if res.Unsandboxed != tc.unsandboxed {
				t.Errorf("Unsandboxed = %v, want %v", res.Unsandboxed, tc.unsandboxed)
			}
			checkInvariants(t, res)
			got, err := yaml.Marshal(res.Job)
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join("testdata", tc.name+".golden.yaml")
			if *update {
				if err := os.WriteFile(file, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/job -update to create it)", err)
			}
			if string(got) != string(want) {
				t.Errorf("%s differs from the built Job; review the change and run go test ./internal/job -update\n%s",
					file, got)
			}
		})
	}
}

// checkInvariants holds for every Job, whatever the golden files say.
func checkInvariants(t *testing.T, res *Result) {
	t.Helper()
	checkPod(t, res)
	checkVolumes(t, res.Job.Spec.Template.Spec)
	for _, c := range allContainers(res.Job.Spec.Template.Spec) {
		checkContainer(t, c)
		checkWorkspaceBelowMount(t, c)
	}
}

// The repository must be a directory below the volume, which the pod's user
// creates: git refuses a repository at the root-owned emptyDir root.
func checkWorkspaceBelowMount(t *testing.T, c corev1.Container) {
	t.Helper()
	for _, e := range c.Env {
		if e.Name != "SWITCHYARD_WORKSPACE" {
			continue
		}
		for _, m := range c.VolumeMounts {
			if m.Name == workspaceVolume && !strings.HasPrefix(e.Value, m.MountPath+"/") {
				t.Errorf("%s: workspace %s is not below its mount %s", c.Name, e.Value, m.MountPath)
			}
		}
	}
}

func allContainers(spec corev1.PodSpec) []corev1.Container {
	return append(append([]corev1.Container{}, spec.InitContainers...), spec.Containers...)
}

func checkPod(t *testing.T, res *Result) {
	t.Helper()
	spec := res.Job.Spec.Template.Spec
	if *spec.AutomountServiceAccountToken || *spec.EnableServiceLinks {
		t.Error("service account token or service links enabled")
	}
	if spec.HostNetwork || spec.HostPID || spec.HostIPC || spec.ShareProcessNamespace != nil {
		t.Error("host namespaces or a shared process namespace")
	}
	if *res.Job.Spec.BackoffLimit != 0 {
		t.Error("backoffLimit is not 0")
	}
}

func checkVolumes(t *testing.T, spec corev1.PodSpec) {
	t.Helper()
	// Only workspace (clone to cli) and out (cli to uploader) are shared, each by one pair.
	users := map[string][]string{}
	for _, c := range allContainers(spec) {
		for _, m := range c.VolumeMounts {
			users[m.Name] = append(users[m.Name], c.Name)
		}
	}
	for vol, cs := range users {
		if len(cs) > 1 && vol != workspaceVolume && vol != "out" {
			t.Errorf("volume %s is shared by %v", vol, cs)
		}
	}
	for _, c := range spec.InitContainers {
		if c.Name == UploaderContainer {
			for _, m := range c.VolumeMounts {
				if m.Name == workspaceVolume || (m.Name == "out" && !m.ReadOnly) {
					t.Errorf("uploader mounts %s writable or sees the workspace", m.Name)
				}
			}
		}
	}
	for _, v := range spec.Volumes {
		if v.Secret != nil || v.HostPath != nil || v.Projected != nil {
			t.Errorf("volume %s is a Secret, hostPath or projected volume", v.Name)
		}
	}
}

// allowedSecrets is which Secret values each container may see (ADR 0008).
var allowedSecrets = map[string][]string{
	CloneContainer:    {"SWITCHYARD_GIT_TOKEN"},
	CLIContainer:      {"CLAUDE_CODE_OAUTH_TOKEN", "SWITCHYARD_PROMPT"},
	UploaderContainer: {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"},
}

func checkContainer(t *testing.T, c corev1.Container) {
	t.Helper()
	{
		sc := c.SecurityContext
		if sc == nil || !*sc.ReadOnlyRootFilesystem || *sc.AllowPrivilegeEscalation || !*sc.RunAsNonRoot ||
			len(sc.Capabilities.Drop) != 1 || sc.Capabilities.Drop[0] != "ALL" || len(sc.Capabilities.Add) != 0 ||
			sc.Privileged != nil {
			t.Errorf("container %s is not hardened", c.Name)
		}
		if len(c.EnvFrom) > 0 {
			t.Errorf("container %s uses envFrom", c.Name)
		}
		if !strings.Contains(c.Image, "@sha256:") {
			t.Errorf("container %s image is not pinned", c.Name)
		}
		for _, e := range c.Env {
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				continue
			}
			if !slices.Contains(allowedSecrets[c.Name], e.Name) {
				t.Errorf("container %s gets Secret value %s", c.Name, e.Name)
			}
		}
	}
}

func TestRefused(t *testing.T) {
	noSandbox := config()
	noSandbox.Sandbox.DefaultRuntimeClass = ""
	tag := minimalTask()
	tag.Spec.Image = "registry.example.com/agents/claude-code:latest"
	tagClone := config()
	tagClone.CloneImage = "registry.example.com/switchyard/clone:v1"
	otherClass := minimalTask()
	otherClass.Spec.Sandbox.RuntimeClassName = "runc"
	otherCLI := minimalTask()
	otherCLI.Spec.CLI = "other"

	for _, tc := range []struct {
		name   string
		cfg    Config
		task   *switchyardv1alpha1.AgentTask
		reason string
	}{
		{"sandbox required", noSandbox, minimalTask(), ReasonSandboxRequired},
		{"runtime class not allowed", config(), otherClass, ReasonRuntimeClassNotAllowed},
		{"task image by tag", config(), tag, ReasonImageNotPinned},
		{"clone image by tag", tagClone, minimalTask(), ReasonImageNotPinned},
		{"unsupported CLI", config(), otherCLI, ReasonUnsupportedCLI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build(tc.cfg, tc.task, account(), 1)
			var r *RefusedError
			if !errors.As(err, &r) || r.Reason != tc.reason {
				t.Fatalf("want %s, got %v", tc.reason, err)
			}
		})
	}
}

func TestName(t *testing.T) {
	task := minimalTask()
	if got := Name(task, 3); got != "summarize-todos-3" {
		t.Errorf("short name %q", got)
	}
	task.Name = strings.Repeat("a", 60) + "-" + strings.Repeat("b", 100)
	long := Name(task, 12)
	if len(long) > maxJobNameLength || !strings.HasSuffix(long, "-12") || long != Name(task, 12) {
		t.Errorf("long name %q (%d chars) is not short, suffixed and stable", long, len(long))
	}
	task2 := task.DeepCopy()
	task2.Name = strings.Repeat("a", 60) + "-" + strings.Repeat("c", 100)
	if Name(task2, 12) == long {
		t.Error("different task names gave the same Job name")
	}
}

func TestArtifactPrefix(t *testing.T) {
	task := fullTask()
	want := "team-a/team-a/summarize-todos-6f0d3c1a-1111-4222-8333-944455556666/2/"
	if got := ArtifactPrefix(task, 2); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	task.Spec.Output.S3.Prefix = ""
	if got := ArtifactPrefix(task, 1); !strings.HasPrefix(got, "team-a/summarize-todos-") {
		t.Errorf("no prefix: %q", got)
	}
}
