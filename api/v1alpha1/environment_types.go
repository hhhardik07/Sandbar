/*
Copyright 2026 hardik.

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

// EnvironmentSpec defines the desired state of Environment
type EnvironmentSpec struct {
	// template is the name of an administrator-approved application template.
	// +kubebuilder:validation:MinLength=1
	// +required
	Template string `json:"template"`

	// owner is the canonical authenticated Kubernetes username that requested the
	// environment. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="owner is immutable"
	// +required
	Owner string `json:"owner"`

	// ttl is how long the environment may live before it expires.
	// +kubebuilder:validation:XValidation:rule="duration(self) >= duration('1m')",message="ttl must be at least 1m"
	// +kubebuilder:validation:XValidation:rule="duration(self) <= duration('24h')",message="ttl must be at most 24h"
	// +required
	TTL metav1.Duration `json:"ttl"`
}

// EnvironmentPhase is a lifecycle phase of an Environment.
// +kubebuilder:validation:Enum=Pending;Rejected;Provisioning;Configuring;Verifying;Ready;Drifted;Expiring;Cleaning;Failed
type EnvironmentPhase string

const (
	// PhasePending means the request is accepted and not yet acted on.
	PhasePending EnvironmentPhase = "Pending"
	// PhaseRejected means the request was refused.
	PhaseRejected EnvironmentPhase = "Rejected"
	// PhaseProvisioning means the namespace is being created.
	PhaseProvisioning EnvironmentPhase = "Provisioning"
	// PhaseConfiguring means guardrails and the template are being applied.
	PhaseConfiguring EnvironmentPhase = "Configuring"
	// PhaseVerifying means readiness and isolation are being checked.
	PhaseVerifying EnvironmentPhase = "Verifying"
	// PhaseReady means the environment is usable.
	PhaseReady EnvironmentPhase = "Ready"
	// PhaseDrifted means owned configuration changed unexpectedly.
	PhaseDrifted EnvironmentPhase = "Drifted"
	// PhaseExpiring means the TTL passed and the grace period is running.
	PhaseExpiring EnvironmentPhase = "Expiring"
	// PhaseCleaning means owned resources are being removed.
	PhaseCleaning EnvironmentPhase = "Cleaning"
	// PhaseFailed means the last operation failed and will be retried or needs attention.
	PhaseFailed EnvironmentPhase = "Failed"
)

// EnvironmentStatus defines the observed state of Environment.
type EnvironmentStatus struct {
	// phase is the current lifecycle phase.
	// +optional
	Phase EnvironmentPhase `json:"phase,omitempty"`

	// namespaceName is the namespace provisioned for this environment.
	// +optional
	NamespaceName string `json:"namespaceName,omitempty"`

	// expiresAt is when the environment will expire.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// conditions represent the current state of the Environment resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Namespace",type=string,JSONPath=`.status.namespaceName`
// +kubebuilder:printcolumn:name="TTL",type=string,JSONPath=`.spec.ttl`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Environment is the Schema for the environments API
type Environment struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Environment
	// +required
	Spec EnvironmentSpec `json:"spec"`

	// status defines the observed state of Environment
	// +optional
	Status EnvironmentStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// EnvironmentList contains a list of Environment
type EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Environment `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Environment{}, &EnvironmentList{})
		return nil
	})
}
