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

const (
	// CleanupReasonTTLExpired means the Environment's TTL ran out.
	CleanupReasonTTLExpired = "TTLExpired"
	// CleanupReasonDeletedByUser means the owner asked for deletion before expiry.
	CleanupReasonDeletedByUser = "DeletedByUser"
	// AuditOutcomeCleanedUp means the owned namespace was confirmed gone.
	AuditOutcomeCleanedUp = "CleanedUp"
	// AuditPolicyDecision states what the API server enforced around this Environment.
	// The controller cannot observe the admission caller, so this records the
	// policies that were in force rather than a per-request verdict.
	AuditPolicyDecision = "owner must match the authenticated caller at CREATE; ownership markers verified before deletion"
)

// AuditRecordSpec is the retained explanation of one Environment's cleanup.
// It lives outside the Environment namespace and survives Environment deletion.
// The whole spec is immutable: an audit record is written once and never edited.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="audit records are immutable"
type AuditRecordSpec struct {
	// environmentName is the Environment's metadata.name.
	EnvironmentName string `json:"environmentName"`

	// environmentUID is the Environment's metadata.uid.
	EnvironmentUID string `json:"environmentUID"`

	// owner is the Environment's spec.owner.
	Owner string `json:"owner"`

	// template is the versioned template name the Environment used.
	Template string `json:"template"`

	// createdAt is when the Environment was created.
	CreatedAt metav1.Time `json:"createdAt"`

	// expiresAt is when the Environment's TTL was due.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// policyDecision describes the admission and cleanup guard that applied.
	PolicyDecision string `json:"policyDecision"`

	// cleanupReason is why the Environment was removed (TTL expiry or user deletion).
	CleanupReason string `json:"cleanupReason"`

	// namespaceName is the derived namespace, if one was ever provisioned.
	// +optional
	NamespaceName string `json:"namespaceName,omitempty"`

	// actions lists what the controller did during cleanup.
	// +optional
	Actions []string `json:"actions,omitempty"`

	// outcome is the cleanup result (CleanedUp on success).
	Outcome string `json:"outcome"`

	// errors lists anything that went wrong before the terminal outcome.
	// +optional
	Errors []string `json:"errors,omitempty"`

	// recordedAt is when the terminal record was written.
	RecordedAt metav1.Time `json:"recordedAt"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Environment",type=string,JSONPath=`.spec.environmentName`
// +kubebuilder:printcolumn:name="Outcome",type=string,JSONPath=`.spec.outcome`
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.spec.cleanupReason`
// +kubebuilder:printcolumn:name="Recorded",type=date,JSONPath=`.spec.recordedAt`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// AuditRecord is the Schema for the auditrecords API.
type AuditRecord struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the immutable audit payload
	// +required
	Spec AuditRecordSpec `json:"spec"`
}

// +kubebuilder:object:root=true

// AuditRecordList contains a list of AuditRecord
type AuditRecordList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AuditRecord `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &AuditRecord{}, &AuditRecordList{})
		return nil
	})
}
