package workload

import (
	"context"
	"fmt"

	"github.com/kaper-io/kaper/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Resolver interface {
	Supports(gvk schema.GroupVersionKind) bool
	GetTargetObject(ctx context.Context, c client.Client, namespace, name string) (client.Object, error)
	GetPodSelector(obj client.Object) (labels.Selector, error)
	IsWorkloadUpdating(obj client.Object) bool
	GetPodTemplate(obj client.Object) (*corev1.PodTemplateSpec, error)
	SetContainerResources(obj client.Object, resources []v1alpha1.ContainerRecommendationSnapshot) error
}

type deploymentResolver struct{}

func (r *deploymentResolver) Supports(gvk schema.GroupVersionKind) bool {
	return gvk.Group == "apps" && gvk.Kind == "Deployment"
}

func (r *deploymentResolver) GetTargetObject(ctx context.Context, c client.Client, namespace, name string) (client.Object, error) {
	deploy := &appsv1.Deployment{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, deploy)
	return deploy, err
}

func (r *deploymentResolver) GetPodSelector(obj client.Object) (labels.Selector, error) {
	deploy := obj.(*appsv1.Deployment)
	return labels.Parse(labels.Set(deploy.Spec.Selector.MatchLabels).String())
}

func (r *deploymentResolver) IsWorkloadUpdating(obj client.Object) bool {
	deploy := obj.(*appsv1.Deployment)
	return deploy.Status.ObservedGeneration < deploy.Generation || deploy.Status.Replicas != deploy.Status.UpdatedReplicas
}

func (r *deploymentResolver) GetPodTemplate(obj client.Object) (*corev1.PodTemplateSpec, error) {
	deploy := obj.(*appsv1.Deployment)
	return &deploy.Spec.Template, nil
}

func (r *deploymentResolver) SetContainerResources(obj client.Object, resources []v1alpha1.ContainerRecommendationSnapshot) error {
	deploy := obj.(*appsv1.Deployment)
	for _, res := range resources {
		for i := range deploy.Spec.Template.Spec.Containers {
			if deploy.Spec.Template.Spec.Containers[i].Name == res.Name {
				deploy.Spec.Template.Spec.Containers[i].Resources = res.Resources
			}
		}
	}
	return nil
}

type statefulSetResolver struct{}

func (r *statefulSetResolver) Supports(gvk schema.GroupVersionKind) bool {
	return gvk.Group == "apps" && gvk.Kind == "StatefulSet"
}

func (r *statefulSetResolver) GetTargetObject(ctx context.Context, c client.Client, namespace, name string) (client.Object, error) {
	sts := &appsv1.StatefulSet{}
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, sts)
	return sts, err
}

func (r *statefulSetResolver) GetPodSelector(obj client.Object) (labels.Selector, error) {
	sts := obj.(*appsv1.StatefulSet)
	return labels.Parse(labels.Set(sts.Spec.Selector.MatchLabels).String())
}

func (r *statefulSetResolver) IsWorkloadUpdating(obj client.Object) bool {
	sts := obj.(*appsv1.StatefulSet)
	return sts.Status.ObservedGeneration < sts.Generation || sts.Status.UpdateRevision != sts.Status.CurrentRevision
}

func (r *statefulSetResolver) GetPodTemplate(obj client.Object) (*corev1.PodTemplateSpec, error) {
	sts := obj.(*appsv1.StatefulSet)
	return &sts.Spec.Template, nil
}

func (r *statefulSetResolver) SetContainerResources(obj client.Object, resources []v1alpha1.ContainerRecommendationSnapshot) error {
	sts := obj.(*appsv1.StatefulSet)
	for _, res := range resources {
		for i := range sts.Spec.Template.Spec.Containers {
			if sts.Spec.Template.Spec.Containers[i].Name == res.Name {
				sts.Spec.Template.Spec.Containers[i].Resources = res.Resources
			}
		}
	}
	return nil
}

type rolloutResolver struct{}

func (r *rolloutResolver) Supports(gvk schema.GroupVersionKind) bool {
	return gvk.Group == "argoproj.io" && gvk.Kind == "Rollout"
}

func (r *rolloutResolver) GetTargetObject(ctx context.Context, c client.Client, namespace, name string) (client.Object, error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "argoproj.io",
		Version: "v1alpha1",
		Kind:    "Rollout",
	})
	err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, obj)
	return obj, err
}

func (r *rolloutResolver) GetPodSelector(obj client.Object) (labels.Selector, error) {
	u := obj.(*unstructured.Unstructured)
	selectorMap, found, err := unstructured.NestedStringMap(u.Object, "spec", "selector", "matchLabels")
	if err != nil || !found {
		return nil, fmt.Errorf("rollout selector not found")
	}
	return labels.Parse(labels.Set(selectorMap).String())
}

func (r *rolloutResolver) IsWorkloadUpdating(obj client.Object) bool {
	u := obj.(*unstructured.Unstructured)
	gen, _, _ := unstructured.NestedInt64(u.Object, "metadata", "generation")
	obsGen, _, _ := unstructured.NestedInt64(u.Object, "status", "observedGeneration")
	if obsGen < gen {
		return true
	}
	phase, _, _ := unstructured.NestedString(u.Object, "status", "phase")
	return phase == "Progressing"
}

func (r *rolloutResolver) GetPodTemplate(obj client.Object) (*corev1.PodTemplateSpec, error) {
	u := obj.(*unstructured.Unstructured)
	templateMap, found, err := unstructured.NestedMap(u.Object, "spec", "template")
	if err != nil || !found {
		return nil, fmt.Errorf("rollout template not found")
	}

	var template corev1.PodTemplateSpec
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(templateMap, &template)
	if err != nil {
		return nil, err
	}
	return &template, nil
}

func (r *rolloutResolver) SetContainerResources(obj client.Object, resources []v1alpha1.ContainerRecommendationSnapshot) error {
	u := obj.(*unstructured.Unstructured)

	containers, found, err := unstructured.NestedSlice(u.Object, "spec", "template", "spec", "containers")
	if err != nil || !found {
		return fmt.Errorf("containers not found in rollout")
	}

	for _, res := range resources {
		for i := range containers {
			c, ok := containers[i].(map[string]interface{})
			if !ok {
				continue
			}
			if c["name"] == res.Name {
				// We need to convert ResourceRequirements to map[string]interface{}
				resMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&res.Resources)
				if err != nil {
					return err
				}
				c["resources"] = resMap
			}
		}
	}

	return unstructured.SetNestedSlice(u.Object, containers, "spec", "template", "spec", "containers")
}

func NewMultiResolver() []Resolver {
	return []Resolver{
		&deploymentResolver{},
		&statefulSetResolver{},
		&rolloutResolver{},
	}
}

func GetResolver(gvk schema.GroupVersionKind) (Resolver, error) {
	resolvers := NewMultiResolver()
	for _, r := range resolvers {
		if r.Supports(gvk) {
			return r, nil
		}
	}
	return nil, fmt.Errorf("unsupported workload kind: %v", gvk)
}
