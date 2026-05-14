package webhook

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"time"

	"github.com/kaper-io/kaper/api/v1alpha1"
	"github.com/kaper-io/kaper/internal/workload"
	admissionv1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// +kubebuilder:webhook:path=/mutate-workloads,mutating=true,failurePolicy=fail,sideEffects=None,groups=apps,resources=deployments;statefulsets,verbs=update,versions=v1,name=mworkload.kaper.io,admissionReviewVersions=v1
// +kubebuilder:webhook:path=/mutate-workloads,mutating=true,failurePolicy=fail,sideEffects=None,groups=argoproj.io,resources=rollouts,verbs=update,versions=v1alpha1,name=mrollout.kaper.io,admissionReviewVersions=v1

type WorkloadMutationHandler struct {
	Client  client.Client
	decoder *admission.Decoder
}

func (h *WorkloadMutationHandler) Handle(ctx context.Context, req admission.Request) admission.Response {
	// 1. Determine workload kind
	gvk := schema.GroupVersionKind{
		Group:   req.Kind.Group,
		Version: req.Kind.Version,
		Kind:    req.Kind.Kind,
	}

	wResolver, err := workload.GetResolver(gvk)
	if err != nil {
		return admission.Allowed("unsupported kind")
	}

	// 2. Parse old and new objects
	if req.Operation != admissionv1.Update {
		return admission.Allowed("not an update")
	}

	newObj, err := h.decodeObject(req.Object.Raw, gvk)
	if err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	oldObj, err := h.decodeObject(req.OldObject.Raw, gvk)
	if err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	// 3. Check if Pod template changed
	newTemplate, err := wResolver.GetPodTemplate(newObj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	oldTemplate, err := wResolver.GetPodTemplate(oldObj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	if reflect.DeepEqual(newTemplate.Spec, oldTemplate.Spec) {
		return admission.Allowed("pod template unchanged")
	}

	// 4. Find matching ResourceCanary
	canaryList := &v1alpha1.ResourceCanaryList{}
	if err := h.Client.List(ctx, canaryList, client.InNamespace(req.Namespace)); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	var targetCanary *v1alpha1.ResourceCanary
	for i := range canaryList.Items {
		c := &canaryList.Items[i]
		if c.Spec.TargetRef.Kind == gvk.Kind &&
			c.Spec.TargetRef.Name == newObj.GetName() {
			targetCanary = c
			break
		}
	}

	if targetCanary == nil {
		return admission.Allowed("no matching canary found")
	}

	// 5. Validate persistence eligibility
	if targetCanary.Status.Phase != "ValidatedAwaitingPersistence" ||
		targetCanary.Status.Recommendation.ValidatedRevision == "" ||
		targetCanary.Status.Recommendation.ValidatedRevision != targetCanary.Status.Recommendation.CurrentRevision {
		return admission.Allowed("canary not ready for persistence or revision mismatch")
	}

	// 6. Inject resources
	if err := wResolver.SetContainerResources(newObj, targetCanary.Status.Recommendation.CapturedResources); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	// 7. Add annotations
	annotations := newObj.GetAnnotations()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations["kaper.io/applied-recommendation"] = targetCanary.Name
	annotations["kaper.io/recommendation-revision"] = targetCanary.Status.Recommendation.ValidatedRevision
	annotations["kaper.io/applied-at"] = time.Now().Format(time.RFC3339)
	newObj.SetAnnotations(annotations)

	marshaled, err := json.Marshal(newObj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}

	return admission.PatchResponseFromRaw(req.Object.Raw, marshaled)
}

func (h *WorkloadMutationHandler) decodeObject(raw []byte, gvk schema.GroupVersionKind) (*unstructured.Unstructured, error) {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	if err := json.Unmarshal(raw, u); err != nil {
		return nil, err
	}
	return u, nil
}

func (h *WorkloadMutationHandler) InjectDecoder(d *admission.Decoder) error {
	h.decoder = d
	return nil
}
