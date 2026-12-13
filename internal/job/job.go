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

// Package job builds the Job for one attempt of an AgentTask. Build is a pure
// function: the same task, account, attempt and config always give the same Job,
// so golden files catch any change to the pod's security settings in review.
//
// The pod follows ADR 0005, 0006 and 0008:
//   - it runs in the task's namespace and reads the login Secret there, only
//     through an env secretKeyRef, never a Secret volume;
//   - a clone init container holds only the Git credentials, the cli container
//     only the login token, and an uploader sidecar only the S3 credentials;
//   - restricted pod security, no service account token, no service links,
//     emptyDir scratch space, a sandbox RuntimeClass unless the operator opts out.
package job

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
	"github.com/shawnazar/switchyard/internal/upload"
)

// Container names.
const (
	CloneContainer    = "clone"
	CLIContainer      = "cli"
	UploaderContainer = "uploader"
)

// Labels and annotations on the Job and its pod.
const (
	TaskUIDLabel       = "switchyard.shawnazar.me/task-uid"
	AttemptLabel       = "switchyard.shawnazar.me/attempt"
	TaskNameAnnotation = "switchyard.shawnazar.me/task-name"
)

// Mount paths inside the pod.
const (
	workspaceMount  = "/workspace"
	workspaceVolume = "workspace"
	// workspaceDir is where the repository lives: a directory the clone container
	// creates, so it is owned by the pod's user. The emptyDir root is owned by root,
	// and git refuses a repository there ("dubious ownership").
	workspaceDir = workspaceMount + "/repo"
	homeDir      = "/home/agent"
	tmpDir       = "/tmp"
	promptDir    = "/switchyard/prompt"
	promptFile   = "prompt"
	envHome      = "HOME"
)

const (
	uid int64 = 65532 // distroless nonroot

	defaultTimeoutSeconds int32 = 3600
	defaultDeadlineSlack  int32 = 120
	defaultTTLSeconds     int32 = 3600
	defaultUploadGrace    int64 = 120
	maxJobNameLength            = 63 // the job-name pod label is limited to 63 characters
	nameHashLength              = 8
)

var digestRef = regexp.MustCompile(`^[^@\s]+@sha256:[0-9a-f]{64}$`)

// Reasons an AgentTask cannot get a Job. The controller copies them into the
// Admitted condition.
const (
	ReasonSandboxRequired        = "SandboxRequired"
	ReasonRuntimeClassNotAllowed = "RuntimeClassNotAllowed"
	ReasonImageNotPinned         = "ImageNotPinned"
	ReasonUnsupportedCLI         = "UnsupportedCLI"
)

// RefusedError means the task cannot run as configured. Reason is a condition reason.
type RefusedError struct {
	Reason  string
	Message string
}

func (e *RefusedError) Error() string { return e.Reason + ": " + e.Message }

func refused(reason, format string, args ...any) *RefusedError {
	return &RefusedError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// SandboxPolicy is the operator's sandbox setting (ADR 0005).
type SandboxPolicy struct {
	// Required refuses tasks that would run without a RuntimeClass. Default true
	// in the Helm chart; false only on clusters without a sandbox runtime, such as kind.
	Required bool
	// DefaultRuntimeClass applies when a task names none, such as gvisor.
	DefaultRuntimeClass string
	// AllowedRuntimeClasses limits what tasks may request. Empty allows only the default.
	AllowedRuntimeClasses []string
}

// Config is operator-wide input to Build.
type Config struct {
	// CloneImage and UploaderImage must be pinned by digest.
	CloneImage    string
	UploaderImage string
	Sandbox       SandboxPolicy
	// DefaultTimeoutSeconds applies when a task sets no timeout. Default 3600.
	DefaultTimeoutSeconds int32
	// DeadlineSlackSeconds is added to the timeout for activeDeadlineSeconds, so the
	// entrypoint's own timeout fires first and reports Timeout. Default 120.
	DeadlineSlackSeconds int32
	// TTLSecondsAfterFinished removes finished Jobs. Default 3600.
	TTLSecondsAfterFinished int32
	// UploadGraceSeconds is how long the uploader has to finish after the cli
	// container exits. Default 120.
	UploadGraceSeconds int64
	// Proxy, when HTTPSProxy is set, is passed to every container of the pod.
	Proxy Proxy
}

// Proxy is an outbound HTTP CONNECT proxy for job pods. TLS stays end to end
// between the CLI and the vendor; the proxy only sees the destination host.
type Proxy struct {
	// HTTPSProxy is the proxy URL, such as http://egress-proxy.egress:3128.
	HTTPSProxy string
	// NoProxy lists hosts reached directly, comma separated.
	NoProxy string
}

// env sets the proxy in the upper- and lowercase forms that git, Go and Node read.
func (p Proxy) env() []corev1.EnvVar {
	if p.HTTPSProxy == "" {
		return nil
	}
	env := []corev1.EnvVar{
		{Name: "HTTPS_PROXY", Value: p.HTTPSProxy},
		{Name: "https_proxy", Value: p.HTTPSProxy},
		{Name: "HTTP_PROXY", Value: p.HTTPSProxy},
		{Name: "http_proxy", Value: p.HTTPSProxy},
	}
	if p.NoProxy != "" {
		env = append(env,
			corev1.EnvVar{Name: "NO_PROXY", Value: p.NoProxy},
			corev1.EnvVar{Name: "no_proxy", Value: p.NoProxy})
	}
	return env
}

// Result is a built Job and what the controller must report about it.
type Result struct {
	Job *batchv1.Job
	// Unsandboxed is true when the pod has no RuntimeClass because the operator
	// opted out. The controller sets the Unsandboxed condition and an Event.
	Unsandboxed bool
}

// cliSpec is what differs per CLI.
type cliSpec struct {
	tokenEnv string
	extraEnv []corev1.EnvVar
}

var clis = map[switchyardv1alpha1.CLIName]cliSpec{
	switchyardv1alpha1.CLIClaudeCode: {
		tokenEnv: "CLAUDE_CODE_OAUTH_TOKEN",
		// Keeps the login token out of the CLI's subprocesses. The entrypoint also
		// sets it; setting it here makes it visible in the pod spec and golden files.
		extraEnv: []corev1.EnvVar{{Name: "CLAUDE_CODE_SUBPROCESS_ENV_SCRUB", Value: "1"}},
	},
}

// Name returns the deterministic Job name for an attempt: <task>-<attempt>, or a
// shortened task name plus a hash when that would exceed 63 characters.
func Name(task *switchyardv1alpha1.AgentTask, attempt int) string {
	suffix := "-" + strconv.Itoa(attempt)
	name := task.Name + suffix
	if len(name) <= maxJobNameLength {
		return name
	}
	sum := sha256.Sum256([]byte(task.Name))
	hash := hex.EncodeToString(sum[:])[:nameHashLength]
	keep := maxJobNameLength - len(suffix) - nameHashLength - 1
	return strings.TrimRight(task.Name[:keep], "-.") + "-" + hash + suffix
}

// ArtifactPrefix is where an attempt's artifacts go in the bucket:
// <prefix>/<namespace>/<task>-<uid>/<attempt>/.
func ArtifactPrefix(task *switchyardv1alpha1.AgentTask, attempt int) string {
	p := path.Join(task.Spec.Output.S3.Prefix, task.Namespace,
		task.Name+"-"+string(task.UID), strconv.Itoa(attempt))
	return strings.TrimPrefix(p, "/") + "/"
}

// Build returns the Job for an attempt, or a *RefusedError when the task cannot run.
func Build(
	cfg Config, task *switchyardv1alpha1.AgentTask, account *switchyardv1alpha1.AgentAccount, attempt int,
) (*Result, error) {
	cfg = withDefaults(cfg)
	cli, ok := clis[task.Spec.CLI]
	if !ok {
		return nil, refused(ReasonUnsupportedCLI, "CLI %q is not supported", task.Spec.CLI)
	}
	for _, img := range []string{task.Spec.Image, cfg.CloneImage, cfg.UploaderImage} {
		if !digestRef.MatchString(img) {
			return nil, refused(ReasonImageNotPinned, "image %q is not pinned by digest", img)
		}
	}
	runtimeClass, unsandboxed, err := sandbox(cfg.Sandbox, task.Spec.Sandbox.RuntimeClassName)
	if err != nil {
		return nil, err
	}

	timeout := cfg.DefaultTimeoutSeconds
	if s := task.Spec.Settings; s != nil && s.TimeoutSeconds > 0 {
		timeout = s.TimeoutSeconds
	}
	labels := map[string]string{
		TaskUIDLabel:                   string(task.UID),
		AttemptLabel:                   strconv.Itoa(attempt),
		"app.kubernetes.io/managed-by": "switchyard",
	}
	annotations := map[string]string{TaskNameAnnotation: task.Name}

	pod := corev1.PodSpec{
		RestartPolicy:                 corev1.RestartPolicyNever,
		AutomountServiceAccountToken:  new(false),
		EnableServiceLinks:            new(false),
		TerminationGracePeriodSeconds: new(cfg.UploadGraceSeconds),
		SecurityContext: &corev1.PodSecurityContext{
			RunAsNonRoot:   new(true),
			RunAsUser:      new(uid),
			RunAsGroup:     new(uid),
			FSGroup:        new(uid),
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		InitContainers: []corev1.Container{cloneContainer(cfg, task)},
		Containers:     []corev1.Container{cliContainer(cli, task, account, timeout)},
		Volumes:        volumes(task),
	}
	if runtimeClass != "" {
		pod.RuntimeClassName = new(runtimeClass)
	}
	if task.Spec.Output.S3.Bucket != "" {
		pod.InitContainers = append(pod.InitContainers, uploaderContainer(cfg, task, attempt))
	}
	if proxy := cfg.Proxy.env(); proxy != nil {
		for i := range pod.InitContainers {
			pod.InitContainers[i].Env = append(pod.InitContainers[i].Env, proxy...)
		}
		for i := range pod.Containers {
			pod.Containers[i].Env = append(pod.Containers[i].Env, proxy...)
		}
	}

	job := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name:        Name(task, attempt),
			Namespace:   task.Namespace,
			Labels:      labels,
			Annotations: annotations,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion:         switchyardv1alpha1.GroupVersion.String(),
				Kind:               "AgentTask",
				Name:               task.Name,
				UID:                task.UID,
				Controller:         new(true),
				BlockOwnerDeletion: new(true),
			}},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            ptr.To[int32](0),
			ActiveDeadlineSeconds:   new(int64(timeout + cfg.DeadlineSlackSeconds)),
			TTLSecondsAfterFinished: new(cfg.TTLSecondsAfterFinished),
			PodFailurePolicy: &batchv1.PodFailurePolicy{Rules: []batchv1.PodFailurePolicyRule{{
				Action: batchv1.PodFailurePolicyActionFailJob,
				OnExitCodes: &batchv1.PodFailurePolicyOnExitCodesRequirement{
					ContainerName: new(CLIContainer),
					Operator:      batchv1.PodFailurePolicyOnExitCodesOpIn,
					Values:        []int32{runner.ExitQuotaExhausted},
				},
			}}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: annotations},
				Spec:       pod,
			},
		},
	}
	return &Result{Job: job, Unsandboxed: unsandboxed}, nil
}

func withDefaults(cfg Config) Config {
	if cfg.DefaultTimeoutSeconds <= 0 {
		cfg.DefaultTimeoutSeconds = defaultTimeoutSeconds
	}
	if cfg.DeadlineSlackSeconds <= 0 {
		cfg.DeadlineSlackSeconds = defaultDeadlineSlack
	}
	if cfg.TTLSecondsAfterFinished <= 0 {
		cfg.TTLSecondsAfterFinished = defaultTTLSeconds
	}
	if cfg.UploadGraceSeconds <= 0 {
		cfg.UploadGraceSeconds = defaultUploadGrace
	}
	return cfg
}

func sandbox(p SandboxPolicy, requested string) (string, bool, error) {
	class := requested
	if class == "" {
		class = p.DefaultRuntimeClass
	}
	if class == "" {
		if p.Required {
			return "", false, refused(ReasonSandboxRequired,
				"no RuntimeClass is set and the operator requires a sandbox")
		}
		return "", true, nil
	}
	if class != p.DefaultRuntimeClass && !slices.Contains(p.AllowedRuntimeClasses, class) {
		return "", false, refused(ReasonRuntimeClassNotAllowed, "RuntimeClass %q is not allowed", class)
	}
	return class, false, nil
}

func securityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		RunAsNonRoot:             new(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
}

func smallResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("50m"),
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		},
		Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
	}
}

func cloneContainer(cfg Config, task *switchyardv1alpha1.AgentTask) corev1.Container {
	env := []corev1.EnvVar{
		{Name: "SWITCHYARD_GIT_URL", Value: task.Spec.Workspace.GitURL},
		{Name: runner.EnvCommit, Value: task.Spec.Workspace.Commit},
		{Name: runner.EnvWorkspace, Value: workspaceDir},
		{Name: envHome, Value: tmpDir},
	}
	if c := task.Spec.Workspace.Credentials; c != nil {
		env = append(env, secretEnv("SWITCHYARD_GIT_TOKEN", c.Name, c.Key))
	}
	return corev1.Container{
		Name:            CloneContainer,
		Image:           cfg.CloneImage,
		Env:             env,
		SecurityContext: securityContext(),
		Resources:       smallResources(),
		VolumeMounts:    []corev1.VolumeMount{mount(workspaceVolume, workspaceMount), mount("tmp-clone", tmpDir)},
	}
}

func cliContainer(
	cli cliSpec, task *switchyardv1alpha1.AgentTask, account *switchyardv1alpha1.AgentAccount, timeout int32,
) corev1.Container {
	env := []corev1.EnvVar{
		secretEnv(cli.tokenEnv, account.Spec.SecretRef.Name, account.Spec.SecretRef.Key),
	}
	env = append(env, cli.extraEnv...)
	env = append(env,
		corev1.EnvVar{Name: envHome, Value: homeDir},
		corev1.EnvVar{Name: "TMPDIR", Value: tmpDir},
		corev1.EnvVar{Name: runner.EnvOutputDir, Value: runner.DefaultOutputDir},
		corev1.EnvVar{Name: runner.EnvWorkspace, Value: workspaceDir},
		corev1.EnvVar{Name: runner.EnvCommit, Value: task.Spec.Workspace.Commit},
		corev1.EnvVar{Name: runner.EnvTimeoutSeconds, Value: strconv.Itoa(int(timeout))},
	)
	mounts := []corev1.VolumeMount{
		mount(workspaceVolume, workspaceMount), mount("home", homeDir), mount("tmp-cli", tmpDir),
		mount("out", runner.DefaultOutputDir),
	}
	switch from := task.Spec.PromptFrom; {
	case from.ConfigMapKeyRef != nil:
		env = append(env, corev1.EnvVar{Name: runner.EnvPromptFile, Value: path.Join(promptDir, promptFile)})
		mounts = append(mounts, corev1.VolumeMount{Name: "prompt", MountPath: promptDir, ReadOnly: true})
	case from.SecretKeyRef != nil:
		env = append(env, secretEnv(runner.EnvPrompt, from.SecretKeyRef.Name, from.SecretKeyRef.Key))
	default:
		env = append(env, corev1.EnvVar{Name: runner.EnvPrompt, Value: task.Spec.Prompt})
	}
	mode := switchyardv1alpha1.PermissionModeBypassPermissions
	if s := task.Spec.Settings; s != nil && s.PermissionMode != "" {
		mode = s.PermissionMode
	}
	env = append(env, corev1.EnvVar{Name: runner.EnvPermissionMode, Value: string(mode)})
	if s := task.Spec.Settings; s != nil {
		env = appendIf(env, runner.EnvModel, s.Model)
		env = appendIf(env, runner.EnvEffort, s.Effort)
		if s.MaxTurns > 0 {
			env = append(env, corev1.EnvVar{Name: runner.EnvMaxTurns, Value: strconv.Itoa(int(s.MaxTurns))})
		}
		env = appendIf(env, runner.EnvMaxBudgetUSD, s.MaxBudgetUSD)
		env = appendIf(env, runner.EnvAllowedTools, strings.Join(s.AllowedTools, "\n"))
		env = appendIf(env, runner.EnvDisallowedTools, strings.Join(s.DisallowedTools, "\n"))
	}
	res := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("500m"),
			corev1.ResourceMemory: resource.MustParse("1Gi"),
		},
		Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("4Gi")},
	}
	if task.Spec.Resources != nil {
		res = *task.Spec.Resources.DeepCopy()
	}
	return corev1.Container{
		Name:                     CLIContainer,
		Image:                    task.Spec.Image,
		Env:                      env,
		SecurityContext:          securityContext(),
		Resources:                res,
		VolumeMounts:             mounts,
		TerminationMessagePath:   corev1.TerminationMessagePathDefault,
		TerminationMessagePolicy: corev1.TerminationMessageReadFile,
	}
}

// uploaderContainer is a native sidecar: it starts before the cli container and
// gets SIGTERM only after the cli container exits, then uploads whatever is in
// the output directory within the grace period. Its exit code does not decide
// the pod's outcome, so a quota hit or crash still uploads the stream.
func uploaderContainer(cfg Config, task *switchyardv1alpha1.AgentTask, attempt int) corev1.Container {
	s3 := task.Spec.Output.S3
	addressing := s3.Addressing
	if addressing == "" {
		addressing = "Path"
	}
	env := []corev1.EnvVar{
		{Name: upload.EnvEndpoint, Value: s3.Endpoint},
		{Name: upload.EnvBucket, Value: s3.Bucket},
		{Name: upload.EnvPrefix, Value: ArtifactPrefix(task, attempt)},
		{Name: upload.EnvAddressing, Value: addressing},
		// Leaves time to write the report before the grace period ends.
		{Name: upload.EnvTimeoutSeconds, Value: strconv.FormatInt(max(cfg.UploadGraceSeconds-20, 10), 10)},
		{Name: runner.EnvOutputDir, Value: runner.DefaultOutputDir},
		{Name: envHome, Value: tmpDir},
	}
	env = appendIf(env, upload.EnvRegion, s3.Region)
	if c := s3.Credentials.AccessKeyID; c != nil {
		env = append(env, secretEnv(upload.EnvAccessKeyID, c.Name, c.Key))
	}
	if c := s3.Credentials.SecretAccessKey; c != nil {
		env = append(env, secretEnv(upload.EnvSecretKey, c.Name, c.Key))
	}
	return corev1.Container{
		Name:            UploaderContainer,
		Image:           cfg.UploaderImage,
		RestartPolicy:   new(corev1.ContainerRestartPolicyAlways),
		Env:             env,
		SecurityContext: securityContext(),
		Resources:       smallResources(),
		VolumeMounts: []corev1.VolumeMount{
			{Name: "out", MountPath: runner.DefaultOutputDir, ReadOnly: true}, mount("tmp-uploader", tmpDir),
		},
	}
}

func volumes(task *switchyardv1alpha1.AgentTask) []corev1.Volume {
	empty := func(name string, limit string) corev1.Volume {
		return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
			EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: new(resource.MustParse(limit))},
		}}
	}
	// Each container gets its own tmp, so files the clone container leaves there
	// (such as Git credential state under HOME) never reach the cli container.
	v := []corev1.Volume{
		empty(workspaceVolume, "8Gi"), empty("home", "1Gi"), empty("out", "1Gi"),
		empty("tmp-clone", "256Mi"), empty("tmp-cli", "1Gi"),
	}
	if task.Spec.Output.S3.Bucket != "" {
		v = append(v, empty("tmp-uploader", "256Mi"))
	}
	if ref := task.Spec.PromptFrom.ConfigMapKeyRef; ref != nil {
		v = append(v, corev1.Volume{Name: "prompt", VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: ref.LocalObjectReference,
				Items:                []corev1.KeyToPath{{Key: ref.Key, Path: promptFile}},
				DefaultMode:          ptr.To[int32](0o440),
				Optional:             ref.Optional,
			},
		}})
	}
	return v
}

func mount(name, at string) corev1.VolumeMount { return corev1.VolumeMount{Name: name, MountPath: at} }

func secretEnv(name, secret, key string) corev1.EnvVar {
	return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: key,
	}}}
}

func appendIf(env []corev1.EnvVar, name, value string) []corev1.EnvVar {
	if value == "" {
		return env
	}
	return append(env, corev1.EnvVar{Name: name, Value: value})
}
