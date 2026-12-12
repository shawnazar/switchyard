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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// AgentAccountSpec is one login of one person.
type AgentAccountSpec struct {
	// cli is the CLI this login is for.
	// +required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="cli is immutable"
	CLI CLIName `json:"cli,omitempty"`

	// owner is the single person this login belongs to, as a DNS label. Never a shared account.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="!format.dns1123Label().validate(self).hasValue()",message="owner must be a DNS label"
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="owner is immutable"
	Owner string `json:"owner,omitempty"`

	// secretRef names the Secret key holding the login. It is resolved in the namespace of
	// each run that uses the login, where a secret manager places it. The controller never reads it.
	// +required
	SecretRef LoginSecretRef `json:"secretRef,omitzero"`

	// allowedNamespaces selects the namespaces whose runs may use this login.
	// It must be set explicitly; an empty selector ({}) matches every namespace.
	// +required
	AllowedNamespaces *metav1.LabelSelector `json:"allowedNamespaces,omitempty"`

	// allowedImages are image name prefixes (for example ghcr.io/example/) or full digests
	// the login may be injected into. Empty allows any digest-pinned image.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=512
	AllowedImages []string `json:"allowedImages,omitempty"`

	// maxConcurrent is how many runs may use this login at once. Defaults to 1.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=16
	MaxConcurrent int32 `json:"maxConcurrent,omitempty"`
}

// LoginSecretRef is a Secret name and key, resolved in the run's namespace.
type LoginSecretRef struct {
	// name of the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!format.dns1123Subdomain().validate(self).hasValue()",message="name must be a valid Secret name"
	Name string `json:"name,omitempty"`

	// key within the Secret.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[-._a-zA-Z0-9]+$')",message="key must be a valid Secret key"
	Key string `json:"key,omitempty"`
}

// QuotaEvent is the last time a run reported this login's usage limit.
type QuotaEvent struct {
	// time the limit was reported.
	// +required
	Time *metav1.Time `json:"time,omitempty"`

	// run is the namespace/name of the run that hit the limit.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=317
	Run string `json:"run,omitempty"`

	// resetsAt is when the limit resets, if known.
	// +optional
	ResetsAt *metav1.Time `json:"resetsAt,omitempty"`
}

// AgentAccountStatus is published for external schedulers.
// +kubebuilder:validation:MinProperties=1
type AgentAccountStatus struct {
	// conditions are Ready and CoolingDown.
	// +optional
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +kubebuilder:validation:MaxItems=8
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	// observedGeneration is the generation the status reflects.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ObservedGeneration *int64 `json:"observedGeneration,omitempty"`

	// activeRuns is how many slots are held.
	// +optional
	// +kubebuilder:validation:Minimum=0
	ActiveRuns *int32 `json:"activeRuns,omitempty"`

	// cooldownUntil is when the login's usage limit resets. Runs do not start before it.
	// +optional
	CooldownUntil *metav1.Time `json:"cooldownUntil,omitempty"`

	// lastQuotaEvent is the last reported usage limit.
	// +optional
	LastQuotaEvent QuotaEvent `json:"lastQuotaEvent,omitzero"`

	// meters are the last known usage meters, by kind.
	// +optional
	// +listType=map
	// +listMapKey=kind
	// +kubebuilder:validation:MaxItems=16
	Meters []QuotaMeter `json:"meters,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name == self.spec.owner + '-' + self.spec.cli",message="an AgentAccount must be named <owner>-<cli>, so a person has at most one login per CLI"
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.spec.owner`
// +kubebuilder:printcolumn:name="CLI",type=string,JSONPath=`.spec.cli`
// +kubebuilder:printcolumn:name="Active",type=integer,JSONPath=`.status.activeRuns`
// +kubebuilder:printcolumn:name="Cooldown until",type=date,JSONPath=`.status.cooldownUntil`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// AgentAccount is one login of one person for one CLI. It lives in the operator namespace.
type AgentAccount struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the login.
	// +required
	Spec AgentAccountSpec `json:"spec,omitzero"`

	// status is published for external schedulers.
	// +optional
	Status AgentAccountStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AgentAccountList contains a list of AgentAccount.
type AgentAccountList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AgentAccount `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AgentAccount{}, &AgentAccountList{})
		return nil
	})
}
