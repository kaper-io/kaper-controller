package revision

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func ComputePodStableHash(workloadUID, podUID string) string {
	h := sha256.New()
	h.Write([]byte(fmt.Sprintf("%s-%s", workloadUID, podUID)))
	return hex.EncodeToString(h.Sum(nil))
}
