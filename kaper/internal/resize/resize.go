package resize

import (
	"context"
	"reflect"

	"github.com/kaper-io/kaper/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type ResizeState string

const (
	StatePending         ResizeState = "Pending"
	StateInProgress      ResizeState = "InProgress"
	StateDeferred        ResizeState = "Deferred"
	StateInfeasible      ResizeState = "Infeasible"
	StateApplied         ResizeState = "Applied"
	StateFailed          ResizeState = "Failed"
	StateResizeRequested ResizeState = "ResizeRequested"
)

type Executor interface {
	RequestResize(ctx context.Context, pod *corev1.Pod, targets []v1alpha1.ContainerRecommendationSnapshot) error
	GetResizeState(pod *corev1.Pod, targets []v1alpha1.ContainerRecommendationSnapshot) ResizeState
}

type resizeExecutor struct {
	client client.Client
}

func NewExecutor(c client.Client) Executor {
	return &resizeExecutor{client: c}
}

func (e *resizeExecutor) RequestResize(ctx context.Context, pod *corev1.Pod, targets []v1alpha1.ContainerRecommendationSnapshot) error {
	for _, target := range targets {
		for i := range pod.Spec.Containers {
			if pod.Spec.Containers[i].Name == target.Name {
				pod.Spec.Containers[i].Resources = target.Resources
			}
		}
	}

	// Use the pod/resize subresource
	return e.client.SubResource("resize").Update(ctx, pod)
}

func (e *resizeExecutor) GetResizeState(pod *corev1.Pod, targets []v1alpha1.ContainerRecommendationSnapshot) ResizeState {
	allMatched := true
	anyInProgress := false

	for _, target := range targets {
		found := false
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.Name == target.Name {
				found = true

				// In-place resize KEP mentions Resources field in Status.
				if cs.Resources != nil {
					if !reflect.DeepEqual(cs.Resources.Requests, target.Resources.Requests) ||
						!reflect.DeepEqual(cs.Resources.Limits, target.Resources.Limits) {
						allMatched = false
						anyInProgress = true
					}
				} else if cs.AllocatedResources != nil {
					// Fallback to AllocatedResources if Resources field is not present
					if !reflect.DeepEqual(cs.AllocatedResources, target.Resources.Requests) {
						allMatched = false
						anyInProgress = true
					}
				} else {
					allMatched = false
				}
			}
		}
		if !found {
			allMatched = false
		}
	}

	if allMatched {
		return StateApplied
	}

	// Inspect Pod conditions for resize
	for _, cond := range pod.Status.Conditions {
		if cond.Type == "PodResizePending" && cond.Status == corev1.ConditionTrue {
			return StatePending
		}
	}

	if anyInProgress {
		return StateInProgress
	}

	return StatePending
}
