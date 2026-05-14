package recommendation

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/kaper-io/kaper/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Resolver interface {
	Resolve(ctx context.Context, canary *v1alpha1.ResourceCanary) ([]v1alpha1.ContainerRecommendationSnapshot, error)
	ShouldRecapture(canary *v1alpha1.ResourceCanary, newRec []v1alpha1.ContainerRecommendationSnapshot) bool
}

type recommendationResolver struct {
	client client.Client
}

func NewResolver(c client.Client) Resolver {
	return &recommendationResolver{client: c}
}

func (r *recommendationResolver) Resolve(ctx context.Context, canary *v1alpha1.ResourceCanary) ([]v1alpha1.ContainerRecommendationSnapshot, error) {
	switch canary.Spec.Recommendation.Source {
	case v1alpha1.RecommendationSourceManual:
		return r.resolveManual(canary)
	case v1alpha1.RecommendationSourceVPA:
		return r.resolveVPA(ctx, canary)
	default:
		return nil, fmt.Errorf("unsupported recommendation source: %s", canary.Spec.Recommendation.Source)
	}
}

func (r *recommendationResolver) resolveManual(canary *v1alpha1.ResourceCanary) ([]v1alpha1.ContainerRecommendationSnapshot, error) {
	if canary.Spec.Recommendation.Manual == nil {
		return nil, fmt.Errorf("manual recommendation spec is missing")
	}
	var snapshots []v1alpha1.ContainerRecommendationSnapshot
	for _, cr := range canary.Spec.Recommendation.Manual.Containers {
		snapshots = append(snapshots, v1alpha1.ContainerRecommendationSnapshot{
			Name:      cr.Name,
			Resources: cr.Resources,
		})
	}
	return snapshots, nil
}

func (r *recommendationResolver) resolveVPA(ctx context.Context, canary *v1alpha1.ResourceCanary) ([]v1alpha1.ContainerRecommendationSnapshot, error) {
	if canary.Spec.Recommendation.VPA == nil {
		return nil, fmt.Errorf("vpa recommendation spec is missing")
	}

	vpaName := canary.Spec.Recommendation.VPA.Name
	vpa := &unstructured.Unstructured{}
	vpa.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "autoscaling.k8s.io",
		Version: "v1",
		Kind:    "VerticalPodAutoscaler",
	})

	err := r.client.Get(ctx, client.ObjectKey{Namespace: canary.Namespace, Name: vpaName}, vpa)
	if err != nil {
		return nil, fmt.Errorf("failed to get VPA %s: %w", vpaName, err)
	}

	recommendations, found, err := unstructured.NestedSlice(vpa.Object, "status", "recommendation", "containerRecommendations")
	if err != nil || !found {
		return nil, fmt.Errorf("vpa %s has no recommendations", vpaName)
	}

	selection := canary.Spec.Recommendation.VPA.Selection
	// VPA uses lowercase for fields
	vpaKey := "target"
	switch selection {
	case "Target": vpaKey = "target"
	case "LowerBound": vpaKey = "lowerBound"
	case "UpperBound": vpaKey = "upperBound"
	}

	var snapshots []v1alpha1.ContainerRecommendationSnapshot
	for _, recRaw := range recommendations {
		rec, ok := recRaw.(map[string]interface{})
		if !ok {
			continue
		}
		containerName, _, _ := unstructured.NestedString(rec, "containerName")

		resMap, found, _ := unstructured.NestedMap(rec, vpaKey)
		if !found {
			continue
		}

		resources := corev1.ResourceList{}
		for k, v := range resMap {
			valStr, ok := v.(string)
			if !ok {
				continue
			}
			q, err := resource.ParseQuantity(valStr)
			if err != nil {
				continue
			}
			resources[corev1.ResourceName(k)] = q
		}

		snapshot := v1alpha1.ContainerRecommendationSnapshot{
			Name: containerName,
			Resources: corev1.ResourceRequirements{
				Requests: resources,
			},
		}

		snapshots = append(snapshots, snapshot)
	}

	return snapshots, nil
}

func (r *recommendationResolver) ShouldRecapture(canary *v1alpha1.ResourceCanary, newRec []v1alpha1.ContainerRecommendationSnapshot) bool {
	if canary.Status.Recommendation.CurrentRevision == "" {
		return true
	}

	policy := canary.Spec.Recommendation.RefreshPolicy
	if policy == nil || policy.Mode == v1alpha1.RefreshPolicyModeManualCapture {
		// If manual capture, we only recapture if explicitly triggered or initially empty.
		// For phase 1, we'll say if there's no current revision, it's always recapture.
		return canary.Status.Recommendation.CurrentRevision == ""
	}

	if policy.Mode == v1alpha1.RefreshPolicyModeThresholdBased {
		// 1. Check time threshold
		if policy.MinimumTimeSinceLastValidation != nil && canary.Status.Recommendation.ValidatedAt != nil {
			if time.Since(canary.Status.Recommendation.ValidatedAt.Time) < policy.MinimumTimeSinceLastValidation.Duration {
				return false
			}
		}

		// 2. Check resource delta thresholds
		return r.exceedsThreshold(canary.Status.Recommendation.CapturedResources, newRec, policy)
	}

	return true
}

func (r *recommendationResolver) exceedsThreshold(oldRec, newRec []v1alpha1.ContainerRecommendationSnapshot, policy *v1alpha1.RefreshPolicy) bool {
	for _, nr := range newRec {
		for _, or := range oldRec {
			if nr.Name == or.Name {
				if r.resourceExceeds(or.Resources.Requests, nr.Resources.Requests, policy) {
					return true
				}
			}
		}
	}
	return false
}

func (r *recommendationResolver) resourceExceeds(old, new corev1.ResourceList, policy *v1alpha1.RefreshPolicy) bool {
	if policy.MinimumCpuDeltaPercent != nil {
		oldCPU := old.Cpu().MilliValue()
		newCPU := new.Cpu().MilliValue()
		if oldCPU > 0 {
			delta := math.Abs(float64(newCPU-oldCPU)) / float64(oldCPU) * 100
			if delta >= float64(*policy.MinimumCpuDeltaPercent) {
				return true
			}
		} else if newCPU > 0 {
			return true
		}
	}
	if policy.MinimumMemoryDeltaPercent != nil {
		oldMem := old.Memory().Value()
		newMem := new.Memory().Value()
		if oldMem > 0 {
			delta := math.Abs(float64(newMem-oldMem)) / float64(oldMem) * 100
			if delta >= float64(*policy.MinimumMemoryDeltaPercent) {
				return true
			}
		} else if newMem > 0 {
			return true
		}
	}
	return false
}
