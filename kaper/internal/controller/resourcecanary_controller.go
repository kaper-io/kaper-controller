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

package controller

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	kaperv1alpha1 "github.com/kaper-io/kaper/api/v1alpha1"
	"github.com/kaper-io/kaper/internal/recommendation"
	"github.com/kaper-io/kaper/internal/resize"
	"github.com/kaper-io/kaper/internal/revision"
	"github.com/kaper-io/kaper/internal/status"
	"github.com/kaper-io/kaper/internal/workload"
)

// ResourceCanaryReconciler reconciles a ResourceCanary object
type ResourceCanaryReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	RecommendationResolver recommendation.Resolver
	ResizeExecutor         resize.Executor
}

//+kubebuilder:rbac:groups=kaper.io,resources=resourcecanaries,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=kaper.io,resources=resourcecanaries/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=kaper.io,resources=resourcecanaries/finalizers,verbs=update
//+kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;update;patch
//+kubebuilder:rbac:groups="",resources=pods/resize,verbs=update;patch
//+kubebuilder:rbac:groups=apps,resources=deployments;statefulsets,verbs=get;list;watch
//+kubebuilder:rbac:groups=argoproj.io,resources=rollouts,verbs=get;list;watch
//+kubebuilder:rbac:groups=autoscaling.k8s.io,resources=verticalpodautoscalers,verbs=get;list;watch

func (r *ResourceCanaryReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	_ = log.FromContext(ctx)

	canary := &kaperv1alpha1.ResourceCanary{}
	if err := r.Get(ctx, req.NamespacedName, canary); err != nil {
		if errors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// 1. Resolve target workload
	targetGVK := schema.FromAPIVersionAndKind(canary.Spec.TargetRef.APIVersion, canary.Spec.TargetRef.Kind)
	wResolver, err := workload.GetResolver(targetGVK)
	if err != nil {
		status.SetCondition(canary, metav1.Condition{
			Type:    "TargetResolved",
			Status:  metav1.ConditionFalse,
			Reason:  "UnsupportedKind",
			Message: err.Error(),
		})
		return r.updateStatus(ctx, canary)
	}

	targetObj, err := wResolver.GetTargetObject(ctx, r.Client, canary.Namespace, canary.Spec.TargetRef.Name)
	if err != nil {
		status.SetCondition(canary, metav1.Condition{
			Type:    "TargetResolved",
			Status:  metav1.ConditionFalse,
			Reason:  "NotFound",
			Message: err.Error(),
		})
		return r.updateStatus(ctx, canary)
	}
	status.SetCondition(canary, metav1.Condition{
		Type:   "TargetResolved",
		Status: metav1.ConditionTrue,
		Reason: "Resolved",
	})

	// 2. Resolve recommendation
	capturedResources, err := r.RecommendationResolver.Resolve(ctx, canary)
	if err != nil {
		status.SetCondition(canary, metav1.Condition{
			Type:    "RecommendationCaptured",
			Status:  metav1.ConditionFalse,
			Reason:  "ResolutionFailed",
			Message: err.Error(),
		})
		return r.updateStatus(ctx, canary)
	}

	// 3. Compute revision
	targetIdentity := revision.TargetIdentity{
		APIVersion: canary.Spec.TargetRef.APIVersion,
		Kind:       canary.Spec.TargetRef.Kind,
		Name:       canary.Spec.TargetRef.Name,
		Namespace:  canary.Namespace,
	}
	candidateRevision := revision.ComputeRecommendationRevision(targetIdentity, capturedResources)

	// 4. Handle recommendation transitions
	if canary.Status.Recommendation.CurrentRevision != candidateRevision {
		if r.RecommendationResolver.ShouldRecapture(canary, capturedResources) {
			r.handleRecommendationChange(canary, candidateRevision, capturedResources)
			return r.updateStatus(ctx, canary)
		}
	}

	// 5. Validation flow
	switch canary.Status.Phase {
	case "ValidationPreparing":
		if err := r.prepareValidation(ctx, canary, targetObj, wResolver); err != nil {
			return ctrl.Result{}, err
		}
		canary.Status.Phase = "ValidationRunning"
		return r.updateStatus(ctx, canary)

	case "ValidationRunning":
		return r.reconcileValidation(ctx, canary)

	case "PausedAtStep":
		if time.Now().After(canary.Status.Validation.PauseUntil.Time) {
			canary.Status.Phase = "ValidationRunning"
			canary.Status.Validation.CurrentStepIndex++
			return r.updateStatus(ctx, canary)
		}
		return ctrl.Result{RequeueAfter: time.Until(canary.Status.Validation.PauseUntil.Time)}, nil

	case "ValidatedAwaitingPersistence":
		return r.reconcilePersistence(ctx, canary, targetObj, wResolver)
	}

	return ctrl.Result{}, nil
}

func (r *ResourceCanaryReconciler) handleRecommendationChange(canary *kaperv1alpha1.ResourceCanary, newRevision string, resources []kaperv1alpha1.ContainerRecommendationSnapshot) {
	reason := "RecommendationChanged"
	if canary.Status.Phase == "ValidatedAwaitingPersistence" {
		reason = "RecommendationChangedBeforePersistence"
	}

	if canary.Status.Recommendation.CurrentRevision != "" {
		// Supersede old revision
		history := kaperv1alpha1.RecommendationRevisionHistory{
			Revision:         canary.Status.Recommendation.CurrentRevision,
			State:            "Superseded",
			SupersededAt:     &metav1.Time{Time: time.Now()},
			SupersededReason: reason,
		}
		canary.Status.Recommendation.History = append(canary.Status.Recommendation.History, history)
	}

	// If we had a validated revision, it is now superseded
	if canary.Status.Recommendation.ValidatedRevision != "" {
		canary.Status.Recommendation.ValidatedRevision = ""
		canary.Status.Recommendation.ValidatedAt = nil
	}

	canary.Status.Recommendation.CurrentRevision = newRevision
	canary.Status.Recommendation.CapturedResources = resources
	canary.Status.Recommendation.CapturedAt = &metav1.Time{Time: time.Now()}
	canary.Status.Recommendation.State = "Captured"

	// Reset validation status for new revision
	canary.Status.Validation = kaperv1alpha1.ValidationStatus{
		CandidateRevision:  newRevision,
		CandidateResources: resources,
		CurrentStepIndex:   0, // Start at first step
	}
	canary.Status.Phase = "ValidationPreparing"

	status.SetCondition(canary, metav1.Condition{
		Type:   "RecommendationCaptured",
		Status: metav1.ConditionTrue,
		Reason: "Captured",
	})
	status.SetCondition(canary, metav1.Condition{
		Type:   "RecommendationValidated",
		Status: metav1.ConditionFalse,
		Reason: "Superseded",
	})
}

func (r *ResourceCanaryReconciler) prepareValidation(ctx context.Context, canary *kaperv1alpha1.ResourceCanary, targetObj client.Object, wResolver workload.Resolver) error {
	selector, err := wResolver.GetPodSelector(targetObj)
	if err != nil {
		return err
	}

	podList := &corev1.PodList{}
	if err := r.List(ctx, podList, client.InNamespace(canary.Namespace), client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return err
	}

	if len(podList.Items) == 0 {
		return fmt.Errorf("no pods found for workload")
	}

	// Determine baseline
	var baseline []kaperv1alpha1.ContainerRecommendationSnapshot
	// Special behavior: If we have an active or validated revision already live on pods, use it as baseline.
	// We'll just read from the first pod as a proxy for live state.
	firstPod := podList.Items[0]
	for _, c := range firstPod.Spec.Containers {
		baseline = append(baseline, kaperv1alpha1.ContainerRecommendationSnapshot{
			Name:      c.Name,
			Resources: c.Resources,
		})
	}

	// Check if all pods have same resources
	mixed := false
	for _, p := range podList.Items {
		for _, c := range p.Spec.Containers {
			for _, b := range baseline {
				if c.Name == b.Name {
					if !reflect.DeepEqual(c.Resources, b.Resources) {
						mixed = true
						break
					}
				}
			}
			if mixed { break }
		}
		if mixed { break }
	}

	if mixed {
		status.SetCondition(canary, metav1.Condition{
			Type:    "MixedLiveBaselineDetected",
			Status:  metav1.ConditionTrue,
			Reason:  "InconsistentPodResources",
			Message: "Live pods have different resource configurations",
		})
	}

	canary.Status.Validation.BaselineResources = baseline

	type podWithHash struct {
		pod  corev1.Pod
		hash string
	}
	var podsWithHash []podWithHash
	workloadUID := string(targetObj.GetUID())

	for _, pod := range podList.Items {
		hash := revision.ComputePodStableHash(workloadUID, string(pod.UID))
		podsWithHash = append(podsWithHash, podWithHash{pod: pod, hash: hash})
	}

	sort.Slice(podsWithHash, func(i, j int) bool {
		return podsWithHash[i].hash < podsWithHash[j].hash
	})

	var podStatuses []kaperv1alpha1.PodResizeStatus
	for _, p := range podsWithHash {
		podStatuses = append(podStatuses, kaperv1alpha1.PodResizeStatus{
			Name:  p.pod.Name,
			UID:   p.pod.UID,
			State: "Selected",
		})
	}
	canary.Status.Validation.Pods = podStatuses
	canary.Status.Validation.PodProgress.TotalEligiblePods = int32(len(podStatuses))

	return nil
}

func (r *ResourceCanaryReconciler) reconcileValidation(ctx context.Context, canary *kaperv1alpha1.ResourceCanary) (ctrl.Result, error) {
	if canary.Status.Validation.CurrentStepIndex >= int32(len(canary.Spec.Rollout.Steps)) {
		// All steps complete
		canary.Status.Phase = "ValidatedAwaitingPersistence"
		canary.Status.Recommendation.ValidatedRevision = canary.Status.Recommendation.CurrentRevision
		canary.Status.Recommendation.ValidatedAt = &metav1.Time{Time: time.Now()}
		canary.Status.Persistence.State = "WaitingForNextWorkloadUpdate"

		status.SetCondition(canary, metav1.Condition{
			Type:   "RecommendationValidated",
			Status: metav1.ConditionTrue,
			Reason: "AllStepsSucceeded",
		})
		return r.updateStatus(ctx, canary)
	}

	step := canary.Spec.Rollout.Steps[canary.Status.Validation.CurrentStepIndex]
	canary.Status.Validation.CurrentTargetPercent = step.Percent

	desiredCount := int32(math.Ceil(float64(canary.Status.Validation.PodProgress.TotalEligiblePods) * float64(step.Percent) / 100.0))
	canary.Status.Validation.PodProgress.DesiredResizedPods = desiredCount

	maxConcurrent := int32(100) // default
	if canary.Spec.Rollout.MaxConcurrentResizes != nil {
		maxConcurrent = *canary.Spec.Rollout.MaxConcurrentResizes
	}

	activeResizes := int32(0)
	for _, p := range canary.Status.Validation.Pods {
		if p.State == "ResizeRequested" || p.State == "InProgress" {
			activeResizes++
		}
	}

	// Progress pods for current step
	for i := 0; i < int(desiredCount); i++ {
		podStatus := &canary.Status.Validation.Pods[i]
		if podStatus.State == "Applied" {
			continue
		}

		pod := &corev1.Pod{}
		err := r.Get(ctx, client.ObjectKey{Namespace: canary.Namespace, Name: podStatus.Name}, pod)
		if err != nil {
			podStatus.LastError = err.Error()
			continue
		}

		// Check current state
		state := r.ResizeExecutor.GetResizeState(pod, canary.Status.Validation.CandidateResources)
		podStatus.State = string(state)

		if state != resize.StateApplied && state != resize.StateInProgress && state != resize.StateResizeRequested {
			if activeResizes < maxConcurrent {
				// Request resize
				if err := r.ResizeExecutor.RequestResize(ctx, pod, canary.Status.Validation.CandidateResources); err != nil {
					podStatus.LastError = err.Error()
					podStatus.State = "Failed"
				} else {
					podStatus.State = string(resize.StateResizeRequested)
					podStatus.ResizeRequestedAt = &metav1.Time{Time: time.Now()}
					activeResizes++
				}
			}
		}

		if state == resize.StateApplied {
			podStatus.ResizeCompletedAt = &metav1.Time{Time: time.Now()}
			podStatus.Step = canary.Status.Validation.CurrentStepIndex
		}
	}

	// Update Progress status
	var requested, applied, pending, failed int32
	for _, p := range canary.Status.Validation.Pods {
		switch p.State {
		case "Applied": applied++
		case "ResizeRequested": requested++
		case "InProgress": pending++
		case "Failed": failed++
		}
	}
	canary.Status.Validation.PodProgress.ResizeRequestedPods = requested
	canary.Status.Validation.PodProgress.ResizeAppliedPods = applied
	canary.Status.Validation.PodProgress.ResizePendingPods = pending
	canary.Status.Validation.PodProgress.ResizeFailedPods = failed

	if applied >= desiredCount {
		// Step finished, start pause
		canary.Status.Phase = "PausedAtStep"
		canary.Status.Validation.StepStartedAt = &metav1.Time{Time: time.Now()}
		canary.Status.Validation.PauseUntil = &metav1.Time{Time: time.Now().Add(step.Pause.Duration)}
		return r.updateStatus(ctx, canary)
	}

	res, err := r.updateStatus(ctx, canary)
	if err != nil {
		return res, err
	}
	return ctrl.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ResourceCanaryReconciler) reconcilePersistence(ctx context.Context, canary *kaperv1alpha1.ResourceCanary, targetObj client.Object, wResolver workload.Resolver) (ctrl.Result, error) {
	annotations := targetObj.GetAnnotations()
	if annotations == nil {
		return ctrl.Result{}, nil
	}

	appliedRev := annotations["kaper.io/recommendation-revision"]
	if appliedRev == canary.Status.Recommendation.ValidatedRevision {
		canary.Status.Phase = "Persisted"
		canary.Status.Persistence.State = "AppliedOnNextDeployment"
		canary.Status.Persistence.AppliedAt = &metav1.Time{Time: time.Now()}
		canary.Status.Persistence.RecommendationRevision = appliedRev

		gen := targetObj.GetGeneration()
		canary.Status.Persistence.AppliedWorkloadGeneration = &gen

		status.SetCondition(canary, metav1.Condition{
			Type:   "PersistenceApplied",
			Status: metav1.ConditionTrue,
			Reason: "WebhookPersistenceDetected",
		})
	}

	return r.updateStatus(ctx, canary)
}

func (r *ResourceCanaryReconciler) updateStatus(ctx context.Context, canary *kaperv1alpha1.ResourceCanary) (ctrl.Result, error) {
	err := r.Status().Update(ctx, canary)
	return ctrl.Result{}, err
}

// SetupWithManager sets up the controller with the Manager.
func (r *ResourceCanaryReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kaperv1alpha1.ResourceCanary{}).
		Complete(r)
}
