package admission

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/yaml"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

const (
	operatorNS = "switchyard-system"
	teamNS     = "team-a"
	ownerLabel = "switchyard.shawnazar.me/owner"
	cliLabel   = "switchyard.shawnazar.me/cli"
	secretName = "login"
)

var (
	c   client.Client
	ctx = context.Background()
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		if dirs, err := filepath.Glob(filepath.Join("..", "..", "bin", "k8s", "*")); err == nil && len(dirs) > 0 {
			env.BinaryAssetsDirectory = dirs[0]
		}
	}
	cfg, err := env.Start()
	if err != nil {
		panic(err)
	}
	defer func() { _ = env.Stop() }()

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{clientgoscheme.AddToScheme, switchyardv1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			panic(err)
		}
	}
	if c, err = client.New(cfg, client.Options{Scheme: scheme}); err != nil {
		panic(err)
	}
	for _, ns := range []string{operatorNS, teamNS} {
		if err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}); err != nil {
			panic(err)
		}
	}
	if err := applyPolicies(); err != nil {
		panic(err)
	}
	if err := waitForPolicies(); err != nil {
		panic(err)
	}
	return m.Run()
}

// applyPolicies creates every object in config/policy, as kustomize would
// without the name prefix.
func applyPolicies() error {
	files, err := filepath.Glob(filepath.Join("..", "..", "config", "policy", "*.yaml"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if filepath.Base(f) == "kustomization.yaml" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
		for {
			u := &unstructured.Unstructured{}
			if err := dec.Decode(&u.Object); err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return err
			}
			if len(u.Object) == 0 {
				continue
			}
			if err := c.Create(ctx, u); err != nil {
				return err
			}
		}
	}
	return nil
}

// waitForPolicies waits until the API server enforces the policies, which it
// loads asynchronously.
func waitForPolicies() error {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		a := account("probe-claude-code", teamNS)
		err := c.Create(ctx, a)
		if err == nil {
			_ = c.Delete(ctx, a)
		}
		j := goldenJob(nil, "full")
		j.Name = "probe"
		j.Spec.Template.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{
			ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "x"}},
		}}
		jerr := c.Create(ctx, j)
		if jerr == nil {
			_ = c.Delete(ctx, j)
		}
		tk := task("probe")
		tk.Spec.Workspace.Credentials = sel("probe")
		terr := c.Create(ctx, tk)
		if terr == nil {
			_ = c.Delete(ctx, tk)
		}
		if err != nil && strings.Contains(err.Error(), "operator namespace") &&
			jerr != nil && strings.Contains(jerr.Error(), "envFrom") &&
			terr != nil && strings.Contains(terr.Error(), "not listed") {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	tk := task("probe2")
	tk.Spec.Workspace.Credentials = sel("probe")
	return fmt.Errorf("admission policies were not enforced within 30s; task probe: %v", c.Create(ctx, tk))
}

func account(name, ns string) *switchyardv1alpha1.AgentAccount {
	owner, cli, _ := strings.Cut(name, "-")
	return &switchyardv1alpha1.AgentAccount{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: switchyardv1alpha1.AgentAccountSpec{
			CLI:       switchyardv1alpha1.CLIName(cli),
			Owner:     owner,
			SecretRef: switchyardv1alpha1.LoginSecretRef{Name: name, Key: "token"},
			AllowedNamespaces: &metav1.LabelSelector{
				MatchLabels: map[string]string{ownerLabel: owner},
			},
		},
	}
}

// goldenJob loads a Job the builder produced, so the policies are tested
// against the real pod shape.
func goldenJob(t *testing.T, name string) *batchv1.Job {
	data, err := os.ReadFile(filepath.Join("..", "job", "testdata", name+".golden.yaml"))
	if err == nil {
		j := &batchv1.Job{}
		if err = yaml.Unmarshal(data, j); err == nil {
			j.Namespace = teamNS
			j.Name = name
			j.OwnerReferences = nil
			return j
		}
	}
	if t != nil {
		t.Fatal(err)
	}
	panic(err)
}

func denied(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want denied with %q, got allowed", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("want error containing %q, got %v", want, err)
	}
}

func allowed(t *testing.T, obj client.Object) {
	t.Helper()
	if err := c.Create(ctx, obj); err != nil {
		t.Fatalf("want allowed, got %v", err)
	}
	t.Cleanup(func() { _ = c.Delete(ctx, obj) })
}

func TestAccountLabels(t *testing.T) {
	allowed(t, account("alice-claude-code", operatorNS))

	a := account("bob-claude-code", operatorNS)
	a.Labels = map[string]string{ownerLabel: "bob", cliLabel: "claude-code"}
	allowed(t, a)

	a = account("carol-claude-code", operatorNS)
	a.Labels = map[string]string{ownerLabel: "alice"}
	denied(t, c.Create(ctx, a), "must equal spec.owner")

	a = account("dave-claude-code", operatorNS)
	a.Labels = map[string]string{cliLabel: "codex"}
	denied(t, c.Create(ctx, a), "must equal spec.cli")

	// A label added later is checked too.
	a = account("erin-claude-code", operatorNS)
	allowed(t, a)
	a.Labels = map[string]string{ownerLabel: "mallory"}
	denied(t, c.Update(ctx, a), "must equal spec.owner")
}

func TestAccountNamespace(t *testing.T) {
	denied(t, c.Create(ctx, account("frank-claude-code", teamNS)), "operator namespace")
	allowed(t, account("frank-claude-code", operatorNS))
}

func TestJobsFromTheBuilderAreAllowed(t *testing.T) {
	for _, name := range []string{"minimal", "full", "prompt-configmap", "prompt-secret", "unsandboxed"} {
		allowed(t, goldenJob(t, name))
	}
}

type jobCase struct {
	name   string
	mutate func(*corev1.PodSpec)
	want   string
}

func TestJobCredentials(t *testing.T) {
	cases := make([]jobCase, 0, 16)
	cases = append(cases, []jobCase{
		{"envFrom secret", func(p *corev1.PodSpec) {
			p.Containers[0].EnvFrom = []corev1.EnvFromSource{{
				SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: secretName}},
			}}
		}, "may not use envFrom"},
		{"envFrom in an init container", func(p *corev1.PodSpec) {
			p.InitContainers[0].EnvFrom = []corev1.EnvFromSource{{
				ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "x"}},
			}}
		}, "may not use envFrom"},
		{"secret volume", func(p *corev1.PodSpec) {
			p.Volumes = append(p.Volumes, corev1.Volume{Name: secretName, VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: secretName},
			}})
		}, "may not mount Secrets"},
		{"projected secret", func(p *corev1.PodSpec) {
			p.Volumes = append(p.Volumes, corev1.Volume{Name: secretName, VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{
					Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: secretName}},
				}}},
			}})
		}, "may not mount Secrets"},
	}...)
	for _, v := range []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_PROFILE",
		"AWS_BEARER_TOKEN_BEDROCK", "ANTHROPIC_VERTEX_PROJECT_ID", "ANTHROPIC_FOUNDRY_RESOURCE",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
	} {
		cases = append(cases, jobCase{v, func(p *corev1.PodSpec) {
			last := len(p.InitContainers) - 1
			p.InitContainers[last].Env = append(p.InitContainers[last].Env, corev1.EnvVar{Name: v, Value: "REPLACE_ME"})
		}, "change the provider or billing"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			j := goldenJob(t, "full")
			tc.mutate(&j.Spec.Template.Spec)
			denied(t, c.Create(ctx, j), tc.want)
		})
	}

	// Jobs that switchyard did not create are not its business.
	j := goldenJob(t, "full")
	j.Name = "someone-elses-job"
	delete(j.Labels, "app.kubernetes.io/managed-by")
	j.Spec.Template.Spec.Containers[0].Env = append(j.Spec.Template.Spec.Containers[0].Env,
		corev1.EnvVar{Name: "ANTHROPIC_BASE_URL", Value: "https://example.com"})
	allowed(t, j)
}

const allowAnnotation = "switchyard.shawnazar.me/allowed-secrets"

func task(name string) *switchyardv1alpha1.AgentTask {
	held := true
	return &switchyardv1alpha1.AgentTask{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: teamNS},
		Spec: switchyardv1alpha1.AgentTaskSpec{
			CLI:        switchyardv1alpha1.CLIClaudeCode,
			Image:      "registry.example.com/cli@sha256:" + strings.Repeat("0", 64),
			AccountRef: "alice-claude-code",
			Held:       &held,
			Prompt:     "Summarize open TODOs.",
			Workspace: switchyardv1alpha1.Workspace{
				GitURL: "https://git.example.com/app.git",
				Commit: strings.Repeat("a", 40),
			},
		},
	}
}

func sel(name string) *corev1.SecretKeySelector {
	return &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: name}, Key: "k"}
}

func withS3(t *switchyardv1alpha1.AgentTask, ak, sk string) *switchyardv1alpha1.AgentTask {
	t.Spec.Output.S3 = switchyardv1alpha1.S3Output{
		Endpoint: "https://s3.example.com", Bucket: "runs",
		Credentials: switchyardv1alpha1.S3Credentials{AccessKeyID: sel(ak), SecretAccessKey: sel(sk)},
	}
	return t
}

func TestTaskSecrets(t *testing.T) {
	// Without the allowlist, a task that references no Secret is admitted and
	// one that references any Secret is refused.
	allowed(t, task("plain"))
	p := task("prompt-secret")
	p.Spec.Prompt = ""
	p.Spec.PromptFrom.SecretKeyRef = sel("prompts")
	denied(t, c.Create(ctx, p), "not listed")

	ns := &corev1.Namespace{}
	if err := c.Get(ctx, client.ObjectKey{Name: teamNS}, ns); err != nil {
		t.Fatal(err)
	}
	ns.Annotations = map[string]string{allowAnnotation: "prompts, s3-creds,git"}
	if err := c.Update(ctx, ns); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Get(ctx, client.ObjectKey{Name: teamNS}, ns)
		delete(ns.Annotations, allowAnnotation)
		_ = c.Update(ctx, ns)
	})

	// The policy sees the Namespace through an informer, which may lag.
	deadline := time.Now().Add(15 * time.Second)
	for {
		err := c.Create(ctx, p)
		if err == nil {
			t.Cleanup(func() { _ = c.Delete(ctx, p) })
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("listed prompt Secret still refused: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
		p.ResourceVersion = ""
	}

	allowed(t, withS3(task("s3-listed"), "s3-creds", "s3-creds"))
	denied(t, c.Create(ctx, withS3(task("s3-other"), "s3-creds", "controller-token")), "not listed: controller-token")

	w := task("git-listed")
	w.Spec.Workspace.Credentials = sel("git")
	allowed(t, w)
	w = task("git-other")
	w.Spec.Workspace.Credentials = sel("ssh-key")
	denied(t, c.Create(ctx, w), "not listed: ssh-key")

	// Changing a reference later is checked too.
	u := withS3(task("later"), "s3-creds", "s3-creds")
	allowed(t, u)
	u.Spec.Output.S3.Credentials.SecretAccessKey = sel("ssh-key")
	if err := c.Update(ctx, u); err == nil || !strings.Contains(err.Error(), "immutable") {
		denied(t, err, "not listed: ssh-key")
	}

	// The allowlist in one namespace does not cover another.
	o := task("elsewhere")
	o.Namespace = operatorNS
	o.Spec.Workspace.Credentials = sel("git")
	denied(t, c.Create(ctx, o), "not listed")
}
