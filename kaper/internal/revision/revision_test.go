package revision

import (
	"testing"
	"github.com/kaper-io/kaper/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestComputeRecommendationRevision(t *testing.T) {
	target := TargetIdentity{
		APIVersion: "apps/v1",
		Kind:       "Deployment",
		Name:       "test-deploy",
		Namespace:  "default",
	}
	resources := []v1alpha1.ContainerRecommendationSnapshot{
		{
			Name: "app",
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("500m"),
				},
			},
		},
	}

	h1 := ComputeRecommendationRevision(target, resources)
	h2 := ComputeRecommendationRevision(target, resources)

	if h1 != h2 {
		t.Errorf("Expected same hash for same input, got %s and %s", h1, h2)
	}

	resources2 := []v1alpha1.ContainerRecommendationSnapshot{
		{
			Name: "app",
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("600m"),
				},
			},
		},
	}
	h3 := ComputeRecommendationRevision(target, resources2)
	if h1 == h3 {
		t.Errorf("Expected different hash for different resources")
	}
}
