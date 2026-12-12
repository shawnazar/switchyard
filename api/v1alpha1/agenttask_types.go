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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// CLIName names a supported coding CLI. v0.1 supports only claude-code.
// +kubebuilder:validation:Enum=claude-code
type CLIName string

const (
	// CLIClaudeCode is Claude Code.
	CLIClaudeCode CLIName = "claude-code"
)

// AgentTaskSpec describes one coding task. The spec is immutable after creation, except held.
//
// +kubebuilder:validation:XValidation:rule="has(self.prompt) != has(self.promptFrom)",message="exactly one of prompt or promptFrom must be set"
// +kubebuilder:validation:XValidation:rule="has(self.prompt) == has(oldSelf.prompt) && has(self.promptFrom) == has(oldSelf.promptFrom)",message="prompt and promptFrom are immutable"
// +kubebuilder:validation:XValidation:rule="has(self.settings) == has(oldSelf.settings) && has(self.output) == has(oldSelf.output) && has(self.resources) == has(oldSelf.resources) && has(self.sandbox) == has(oldSelf.sandbox)",message="spec fields other than held are immutable"
type AgentTaskSpec struct {
	// cli is the CLI to run.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="cli is immutable"
	CLI CLIName `json:"cli,omitempty"`

	// image is the CLI image, pinned by digest (for example registry.example.com/cli@sha256:...).
	// It must match one of the login's allowedImages.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:XValidation:rule="self.matches('^[^@\\\\s]+@sha256:[0-9a-f]{64}$')",message="image must be pinned by digest (name@sha256:<64 hex>)"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="image is immutable"
	Image string `json:"image,omitempty"`

	// accountRef names the AgentAccount to use, in the operator namespace.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!format.dns1123Subdomain().validate(self).hasValue()",message="accountRef must be a valid object name"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="accountRef is immutable"
	AccountRef string `json:"accountRef,omitempty"`

	// held keeps the run from starting. An external scheduler sets it to false to release the run.
	// It is the only spec field that can change after creation.
	// +optional
	Held *bool `json:"held,omitempty"`

	// prompt is the task, inline, at most 64 KiB. It reaches the CLI container as an
	// environment variable, and Linux limits one variable to 128 KiB. Use
	// promptFrom.configMapKeyRef for longer prompts. Exactly one of prompt or
	// promptFrom is required.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=65536
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="prompt is immutable"
	Prompt string `json:"prompt,omitempty"`

	// promptFrom reads the task from a ConfigMap or Secret key in the run's namespace.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="promptFrom is immutable"
	PromptFrom PromptSource `json:"promptFrom,omitzero"`

	// workspace is the Git commit the CLI works on.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="workspace is immutable"
	Workspace Workspace `json:"workspace,omitzero"`

	// settings are per-run CLI settings.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="settings are immutable"
	Settings *RunSettings `json:"settings,omitempty"`

	// output is where artifacts are uploaded.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="output is immutable"
	Output Output `json:"output,omitzero"`

	// resources for the CLI container.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="resources are immutable"
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// sandbox overrides the sandbox runtime for this run.
	// +optional
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="sandbox is immutable"
	Sandbox RunSandbox `json:"sandbox,omitzero"`
}

// PromptSource selects a ConfigMap or Secret key. Exactly one must be set.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:MaxProperties=1
type PromptSource struct {
	// configMapKeyRef selects a key of a ConfigMap in the run's namespace.
	// +optional
	ConfigMapKeyRef *corev1.ConfigMapKeySelector `json:"configMapKeyRef,omitempty"`

	// secretKeyRef selects a key of a Secret in the run's namespace. Only the job pod reads it.
	// +optional
	SecretKeyRef *corev1.SecretKeySelector `json:"secretKeyRef,omitempty"`
}

// Workspace is a Git repository at a full commit SHA.
type Workspace struct {
	// gitURL is the repository to clone.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="self.matches('^(https?|ssh|git)://') || self.matches('^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:')",message="gitURL must be an http(s), ssh or git URL, or scp-style user@host:path"
	GitURL string `json:"gitURL,omitempty"`

	// commit is the full 40-character commit SHA. The clone fails the run if HEAD differs.
	// +required
	// +kubebuilder:validation:MinLength=40
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:XValidation:rule="self.matches('^[0-9a-f]{40}$')",message="commit must be a full 40-character lowercase hex SHA"
	Commit string `json:"commit,omitempty"`

	// credentials for private repositories, used only by the clone init container.
	// +optional
	Credentials *corev1.SecretKeySelector `json:"credentials,omitempty"`
}

// RunSettings are passed to the CLI. Empty fields use the CLI's defaults.
type RunSettings struct {
	// model is the model name. Empty means the CLI's default.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Model string `json:"model,omitempty"`

	// effort is the reasoning effort, passed through when the CLI supports it.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32
	Effort string `json:"effort,omitempty"`

	// maxTurns caps the number of agent turns.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=10000
	MaxTurns int32 `json:"maxTurns,omitempty"`

	// timeoutSeconds is enforced by the entrypoint, and by the Job deadline set slightly higher.
	// +optional
	// +kubebuilder:validation:Minimum=60
	// +kubebuilder:validation:Maximum=86400
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`

	// maxBudgetUSD is a usage cap passed to the CLI when supported, as a decimal string.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=16
	// +kubebuilder:validation:XValidation:rule="self.matches('^[0-9]+(\\\\.[0-9]{1,2})?$')",message="maxBudgetUSD must be a decimal such as 5 or 2.50"
	MaxBudgetUSD string `json:"maxBudgetUSD,omitempty"`

	// permissionMode is how the CLI treats tool calls that would ask for approval,
	// since no one is there to answer. BypassPermissions (the default) runs every
	// call: the task is contained by its single-use, sandboxed pod, which holds only
	// its own workspace and login. AcceptEdits allows file edits and denies other
	// calls that would ask. DontAsk denies every call that would ask, so the task can
	// do only what the CLI allows by default plus allowedTools.
	// +optional
	// +kubebuilder:validation:Enum=BypassPermissions;AcceptEdits;DontAsk
	PermissionMode PermissionMode `json:"permissionMode,omitempty"`

	// retries is how many times an ordinary failure is retried. Quota and setup failures never retry.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=3
	Retries *int32 `json:"retries,omitempty"`

	// allowedTools are tool names the CLI may use.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	AllowedTools []string `json:"allowedTools,omitempty"`

	// disallowedTools are tool names the CLI may not use.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	DisallowedTools []string `json:"disallowedTools,omitempty"`
}

// Output describes where artifacts go.
type Output struct {
	// s3 is an S3-compatible bucket.
	// +required
	S3 S3Output `json:"s3,omitzero"`
}

// S3Output is an S3-compatible bucket. Credentials reach only the upload container.
type S3Output struct {
	// endpoint is the S3 endpoint URL.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && self.matches('^https?://')",message="endpoint must be an http(s) URL"
	Endpoint string `json:"endpoint,omitempty"`

	// bucket is the bucket name.
	// +required
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=63
	Bucket string `json:"bucket,omitempty"`

	// prefix is prepended to every object key.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Prefix string `json:"prefix,omitempty"`

	// region is the bucket region, if the store needs one.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Region string `json:"region,omitempty"`

	// addressing selects path-style or virtual-hosted-style URLs.
	// +optional
	// +kubebuilder:validation:Enum=Path;VirtualHosted
	Addressing string `json:"addressing,omitempty"`

	// credentials for the bucket.
	// +required
	Credentials S3Credentials `json:"credentials,omitzero"`
}

// S3Credentials reference Secret keys in the run's namespace.
type S3Credentials struct {
	// accessKeyID selects the access key ID.
	// +required
	AccessKeyID *corev1.SecretKeySelector `json:"accessKeyID,omitempty"`

	// secretAccessKey selects the secret access key.
	// +required
	SecretAccessKey *corev1.SecretKeySelector `json:"secretAccessKey,omitempty"`
}

// RunSandbox overrides the sandbox runtime.
type RunSandbox struct {
	// runtimeClassName must be on the operator's list of allowed sandbox runtimes.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
}

// RunPhase summarizes the run's conditions.
// +kubebuilder:validation:Enum=Pending;Held;Running;Succeeded;Failed
type RunPhase string

// Run phases.
const (
	RunPhasePending   RunPhase = "Pending"
	RunPhaseHeld      RunPhase = "Held"
	RunPhaseRunning   RunPhase = "Running"
	RunPhaseSucceeded RunPhase = "Succeeded"
	RunPhaseFailed    RunPhase = "Failed"
)

// PermissionMode is how the CLI treats tool calls that would ask for approval.
type PermissionMode string

// Permission modes.
const (
	PermissionModeBypassPermissions PermissionMode = "BypassPermissions"
	PermissionModeAcceptEdits       PermissionMode = "AcceptEdits"
	PermissionModeDontAsk           PermissionMode = "DontAsk"
)

// RunResult is how the last attempt ended.
// +kubebuilder:validation:Enum=Succeeded;QuotaExhausted;Failed;Timeout;LoginSecretMissing;CommitMismatch;PatchTooLarge
type RunResult string

// Run results.
const (
	RunResultSucceeded          RunResult = "Succeeded"
	RunResultQuotaExhausted     RunResult = "QuotaExhausted"
	RunResultFailed             RunResult = "Failed"
	RunResultTimeout            RunResult = "Timeout"
	RunResultLoginSecretMissing RunResult = "LoginSecretMissing"
	RunResultCommitMismatch     RunResult = "CommitMismatch"
	RunResultPatchTooLarge      RunResult = "PatchTooLarge"
)

// AgentTaskStatus is the observed state of an AgentTask.
// +kubebuilder:validation:MinProperties=1
type AgentTaskStatus struct {
	// conditions are Admitted, Scheduled, Running, Succeeded and Unsandboxed.
	// +optional
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +kubebuilder:validation:MaxItems=16
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	// observedGeneration is the generation the status reflects.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ObservedGeneration *int64 `json:"observedGeneration,omitempty"`

	// phase summarizes the conditions for tools that wait on a single field,
	// such as an Argo Workflows successCondition. Conditions are authoritative.
	// +optional
	Phase RunPhase `json:"phase,omitempty"` //nolint:kubeapilinter // kept for Argo successCondition and kubectl columns; conditions are authoritative

	// result is how the last attempt ended.
	// +optional
	Result RunResult `json:"result,omitempty"`

	// leaseName is the login slot held by the current attempt.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	LeaseName string `json:"leaseName,omitempty"`

	// jobName is the Job of the current or last attempt.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	JobName string `json:"jobName,omitempty"`

	// attempts records each try, oldest first. The last one is current while it has no result.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=4
	Attempts []Attempt `json:"attempts,omitempty"`

	// startTime is when the first attempt started.
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// completionTime is when the run finished.
	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`

	// artifacts are the uploaded results of the last attempt.
	// +optional
	Artifacts Artifacts `json:"artifacts,omitzero"`

	// quota is the CLI's last reported quota state.
	// +optional
	Quota QuotaStatus `json:"quota,omitzero"`

	// usage is as the CLI reported it.
	// +optional
	Usage Usage `json:"usage,omitzero"`
}

// Attempt is one try of a task: one slot, one Job.
type Attempt struct {
	// number counts attempts from 0. It is part of the Job name and the artifact prefix.
	// +required
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=3
	Number *int32 `json:"number,omitempty"`

	// account is the AgentAccount the attempt used.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Account string `json:"account,omitempty"`

	// jobName is the attempt's Job.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	JobName string `json:"jobName,omitempty"`

	// result is how the attempt ended. Empty while it runs.
	// +optional
	Result RunResult `json:"result,omitempty"`

	// message explains the result.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Message string `json:"message,omitempty"`

	// startTime is when the attempt's Job was created.
	// +optional
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// completionTime is when the attempt's result was recorded.
	// +optional
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`
}

// Artifacts are S3 URIs.
// +kubebuilder:validation:MinProperties=1
type Artifacts struct {
	// result is the CLI's final result.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Result string `json:"result,omitempty"`

	// stream is the raw output stream.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Stream string `json:"stream,omitempty"`

	// patch is the workspace diff against the commit.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	Patch string `json:"patch,omitempty"`
}

// QuotaStatus is quota as the CLI last reported it.
// +kubebuilder:validation:MinProperties=1
type QuotaStatus struct {
	// exhausted is true when the last attempt hit a usage limit.
	// +optional
	Exhausted *bool `json:"exhausted,omitempty"`

	// resetsAt is when the exhausted limit resets, if known.
	// +optional
	ResetsAt *metav1.Time `json:"resetsAt,omitempty"`

	// meters are the CLI's usage meters, by kind.
	// +optional
	// +listType=map
	// +listMapKey=kind
	// +kubebuilder:validation:MaxItems=16
	Meters []QuotaMeter `json:"meters,omitempty"`
}

// QuotaMeter is one usage meter as reported by the CLI. Kinds are not fixed; plans differ.
type QuotaMeter struct {
	// kind is the meter's name as the CLI reports it.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	Kind string `json:"kind,omitempty"`

	// utilization is the used fraction as a decimal string from 0 to 1.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=16
	Utilization string `json:"utilization,omitempty"`

	// resetsAt is when the meter resets.
	// +optional
	ResetsAt *metav1.Time `json:"resetsAt,omitempty"`
}

// Usage is as reported by the CLI. costUSD is an estimate, not money spent on a subscription.
// +kubebuilder:validation:MinProperties=1
type Usage struct {
	// inputTokens used.
	// +optional
	// +kubebuilder:validation:Minimum=0
	InputTokens *int64 `json:"inputTokens,omitempty"`

	// outputTokens used.
	// +optional
	// +kubebuilder:validation:Minimum=0
	OutputTokens *int64 `json:"outputTokens,omitempty"`

	// cacheReadTokens used.
	// +optional
	// +kubebuilder:validation:Minimum=0
	CacheReadTokens *int64 `json:"cacheReadTokens,omitempty"`

	// turns taken.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Turns *int32 `json:"turns,omitempty"`

	// durationMs is the CLI's reported duration.
	// +optional
	// +kubebuilder:validation:Minimum=0
	DurationMs *int64 `json:"durationMs,omitempty"`

	// costUSD is an estimate as a decimal string. On a subscription it is not money spent.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32
	CostUSD string `json:"costUSD,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="CLI",type=string,JSONPath=`.spec.cli`
// +kubebuilder:printcolumn:name="Login",type=string,JSONPath=`.spec.accountRef`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Result",type=string,JSONPath=`.status.result`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// AgentTask is one coding task run by an official CLI as a hardened Job.
type AgentTask struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the desired run.
	// +required
	Spec AgentTaskSpec `json:"spec,omitzero"`

	// status is the observed state.
	// +optional
	Status AgentTaskStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AgentTaskList contains a list of AgentTask.
type AgentTaskList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AgentTask `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AgentTask{}, &AgentTaskList{})
		return nil
	})
}
