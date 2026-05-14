package revision

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/kaper-io/kaper/api/v1alpha1"
)

type TargetIdentity struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
}

func ComputeRecommendationRevision(
	target TargetIdentity,
	resources []v1alpha1.ContainerRecommendationSnapshot,
) string {
	h := sha256.New()

	// We want to fingerprint:
	// - target workload identity
	// - container names
	// - target resource requests and limits

	payload := struct {
		Target    TargetIdentity                               `json:"target"`
		Resources []v1alpha1.ContainerRecommendationSnapshot `json:"resources"`
	}{
		Target:    target,
		Resources: resources,
	}

	data, _ := json.Marshal(payload)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
