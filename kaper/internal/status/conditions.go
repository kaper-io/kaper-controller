package status

import (
	"github.com/kaper-io/kaper/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func SetCondition(canary *v1alpha1.ResourceCanary, condition metav1.Condition) {
	condition.ObservedGeneration = canary.Generation
	condition.LastTransitionTime = metav1.Now()

	for i, c := range canary.Status.Conditions {
		if c.Type == condition.Type {
			if c.Status == condition.Status && c.Reason == condition.Reason {
				return
			}
			canary.Status.Conditions[i] = condition
			return
		}
	}
	canary.Status.Conditions = append(canary.Status.Conditions, condition)
}

func GetCondition(canary *v1alpha1.ResourceCanary, conditionType string) *metav1.Condition {
	for i := range canary.Status.Conditions {
		if canary.Status.Conditions[i].Type == conditionType {
			return &canary.Status.Conditions[i]
		}
	}
	return nil
}
