/*
Copyright 2026.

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
	"k8s.io/apimachinery/pkg/types"
)

// ResourceCanarySpec defines the desired state of ResourceCanary
type ResourceCanarySpec struct {
	TargetRef      TargetReference    `json:"targetRef"`
	Recommendation RecommendationSpec `json:"recommendation"`
	Rollout        RolloutSpec        `json:"rollout"`
	Safety         SafetySpec         `json:"safety,omitempty"`
	Analysis       AnalysisSpec       `json:"analysis,omitempty"`
	Persistence    PersistenceSpec    `json:"persistence,omitempty"`
	Lifecycle      LifecycleSpec      `json:"lifecycle,omitempty"`
}

type TargetReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
}

type RecommendationSource string

const (
	RecommendationSourceManual RecommendationSource = "Manual"
	RecommendationSourceVPA    RecommendationSource = "VPA"
)

type RecommendationSpec struct {
	Source        RecommendationSource  `json:"source"`
	Manual        *ManualRecommendation `json:"manual,omitempty"`
	VPA           *VPARecommendation    `json:"vpa,omitempty"`
	RefreshPolicy *RefreshPolicy        `json:"refreshPolicy,omitempty"`
}

type ManualRecommendation struct {
	Containers []ContainerRecommendation `json:"containers"`
}

type ContainerRecommendation struct {
	Name      string                      `json:"name"`
	Resources corev1.ResourceRequirements `json:"resources"`
}

type VPARecommendation struct {
	Name      string `json:"name"`
	Selection string `json:"selection"` // Target | LowerBound | UpperBound
}

type RefreshPolicyMode string

const (
	RefreshPolicyModeManualCapture   RefreshPolicyMode = "ManualCapture"
	RefreshPolicyModeThresholdBased RefreshPolicyMode = "ThresholdBased"
)

type RefreshPolicy struct {
	Mode                           RefreshPolicyMode `json:"mode,omitempty"`
	MinimumCpuDeltaPercent         *int32            `json:"minimumCpuDeltaPercent,omitempty"`
	MinimumMemoryDeltaPercent      *int32            `json:"minimumMemoryDeltaPercent,omitempty"`
	MinimumTimeSinceLastValidation *metav1.Duration  `json:"minimumTimeSinceLastValidation,omitempty"`
}

type RolloutSpec struct {
	Steps                []RolloutStep    `json:"steps"`
	MaxConcurrentResizes *int32           `json:"maxConcurrentResizes,omitempty"`
	PodSelection         PodSelectionSpec `json:"podSelection,omitempty"`
}

type RolloutStep struct {
	Percent int32           `json:"percent"`
	Pause   metav1.Duration `json:"pause"`
}

type PodSelectionStrategy string

const (
	PodSelectionStrategyStableHash PodSelectionStrategy = "StableHash"
)

type PodSelectionSpec struct {
	Strategy PodSelectionStrategy `json:"strategy,omitempty"`
}

type SafetySpec struct {
	MinReadyPods                             *int32 `json:"minReadyPods,omitempty"`
	RequireAllTargetPodsReadyBeforeStarting bool   `json:"requireAllTargetPodsReadyBeforeStarting,omitempty"`
	StopIfTargetWorkloadUpdating            bool   `json:"stopIfTargetWorkloadUpdating,omitempty"`
	AllowSingleReplicaWorkload              bool   `json:"allowSingleReplicaWorkload,omitempty"`
}

type AnalysisSpec struct {
	Enabled bool `json:"enabled,omitempty"`
}

type PersistenceMode string

const (
	PersistenceModeAdmissionOnNextPodTemplateChange PersistenceMode = "AdmissionOnNextPodTemplateChange"
	PersistenceModeDisabled                         PersistenceMode = "Disabled"
)

type PersistenceSpec struct {
	Mode   PersistenceMode `json:"mode,omitempty"`
	GitOps *GitOpsSpec     `json:"gitOps,omitempty"`
}

type GitOpsSpec struct {
	Enabled  bool   `json:"enabled,omitempty"`
	Provider string `json:"provider,omitempty"` // GitHub | GitLab | GenericWebhook
	Mode     string `json:"mode,omitempty"`     // PullRequest | DirectCommit
}

type LifecycleSpec struct {
	OnRecommendationChange string `json:"onRecommendationChange,omitempty"` // Revalidate
}

// ResourceCanaryStatus defines the observed state of ResourceCanary
type ResourceCanaryStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	Phase string `json:"phase,omitempty"`

	Recommendation RecommendationStatus `json:"recommendation,omitempty"`
	Validation     ValidationStatus     `json:"validation,omitempty"`
	Persistence    PersistenceStatus    `json:"persistence,omitempty"`

	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

type RecommendationStatus struct {
	CurrentRevision   string `json:"currentRevision,omitempty"`
	ValidatedRevision string `json:"validatedRevision,omitempty"`
	State             string `json:"state,omitempty"`

	CapturedAt  *metav1.Time `json:"capturedAt,omitempty"`
	ValidatedAt *metav1.Time `json:"validatedAt,omitempty"`

	CapturedResources []ContainerRecommendationSnapshot `json:"capturedResources,omitempty"`

	History []RecommendationRevisionHistory `json:"history,omitempty"`
}

type ContainerRecommendationSnapshot struct {
	Name      string                      `json:"name,omitempty"`
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
}

type RecommendationRevisionHistory struct {
	Revision         string       `json:"revision,omitempty"`
	State            string       `json:"state,omitempty"`
	SupersededAt     *metav1.Time `json:"supersededAt,omitempty"`
	SupersededReason string       `json:"supersededReason,omitempty"`
}

type ValidationStatus struct {
	BaselineRevision  string `json:"baselineRevision,omitempty"`
	CandidateRevision string `json:"candidateRevision,omitempty"`

	BaselineResources  []ContainerRecommendationSnapshot `json:"baselineResources,omitempty"`
	CandidateResources []ContainerRecommendationSnapshot `json:"candidateResources,omitempty"`

	CurrentStepIndex     int32 `json:"currentStepIndex"`
	CurrentTargetPercent int32 `json:"currentTargetPercent"`

	StepStartedAt *metav1.Time `json:"stepStartedAt,omitempty"`
	PauseUntil    *metav1.Time `json:"pauseUntil,omitempty"`

	PodProgress PodProgressStatus `json:"podProgress,omitempty"`
	Pods        []PodResizeStatus `json:"pods,omitempty"`
}

type PodProgressStatus struct {
	TotalEligiblePods   int32 `json:"totalEligiblePods"`
	DesiredResizedPods  int32 `json:"desiredResizedPods"`
	ResizeRequestedPods int32 `json:"resizeRequestedPods"`
	ResizeAppliedPods   int32 `json:"resizeAppliedPods"`
	ResizePendingPods   int32 `json:"resizePendingPods"`
	ResizeFailedPods    int32 `json:"resizeFailedPods"`
}

type PodResizeStatus struct {
	Name              string       `json:"name,omitempty"`
	UID               types.UID    `json:"uid,omitempty"`
	Step              int32        `json:"step"`
	State             string       `json:"state,omitempty"`
	ResizeRequestedAt *metav1.Time `json:"resizeRequestedAt,omitempty"`
	ResizeCompletedAt *metav1.Time `json:"resizeCompletedAt,omitempty"`
	LastError         string       `json:"lastError,omitempty"`
}

type PersistenceStatus struct {
	State                        string       `json:"state,omitempty"`
	AppliedAt                    *metav1.Time `json:"appliedAt,omitempty"`
	AppliedWorkloadGeneration    *int64       `json:"appliedWorkloadGeneration,omitempty"`
	RecommendationRevision       string       `json:"recommendationRevision,omitempty"`

	GitOps *GitOpsPersistenceStatus `json:"gitOps,omitempty"`
}

type GitOpsPersistenceStatus struct {
	State        string `json:"state,omitempty"`
	WritebackRef string `json:"writebackRef,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status

// ResourceCanary is the Schema for the resourcecanaries API
type ResourceCanary struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ResourceCanarySpec   `json:"spec,omitempty"`
	Status ResourceCanaryStatus `json:"status,omitempty"`
}

//+kubebuilder:object:root=true

// ResourceCanaryList contains a list of ResourceCanary
type ResourceCanaryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ResourceCanary `json:"items"`
}

func init() {
	SchemeBuilder.Register(&ResourceCanary{}, &ResourceCanaryList{})
}
