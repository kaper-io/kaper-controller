# Kaper

Kaper is a Kubernetes controller for **safe, progressive, in-place workload rightsizing**.

## What is Kaper?

Kaper takes a proposed resource recommendation for a workload, applies that resource change progressively to already-running Pods using Kubernetes **in-place Pod resource resize**, validates the result step-by-step, and only after the change is proven safe marks that recommendation as **Validated**.

Kaper intentionally avoids immediately patching the parent Deployment/Rollout/StatefulSet after validation, because that would trigger an unnecessary rollout.

Instead, Kaper waits for the **next natural workload deployment/update** and injects the validated resources using a **mutating admission webhook**.

## Key Features

- **Progressive In-Place Validation**: Resize a configurable percentage of Pods, wait, and evaluate health before moving to the next step.
- **No Unnecessary Rollouts**: Validated recommendations are persisted only during natural workload updates (e.g., image changes).
- **Recommendation Revisions**: Deterministic hashing of recommendations to ensure safety and allow for easy supersession.
- **Manual & VPA Sources**: Support for manually specified resources or importing recommendations from a Vertical Pod Autoscaler (VPA).
- **Supports Multiple Workload Kinds**: Deployment, StatefulSet, and Argo Rollout.

## Quick Start

### Example ResourceCanary (Manual)

```yaml
apiVersion: kaper.io/v1alpha1
kind: ResourceCanary
metadata:
  name: checkout-api-rightsize
spec:
  targetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: checkout-api
  recommendation:
    source: Manual
    manual:
      containers:
        - name: app
          resources:
            requests:
              cpu: "500m"
              memory: "768Mi"
  rollout:
    steps:
      - percent: 10
        pause: 10m
      - percent: 50
        pause: 30m
      - percent: 100
        pause: 1h
```

## How it works

1. **Capture**: Kaper captures a recommendation and computes a revision hash.
2. **Validate**: Kaper progressively resizes live Pods via the `resize` subresource.
3. **Awaiting Persistence**: Once 100% of Pods are resized and healthy, the status becomes `ValidatedAwaitingPersistence`.
4. **Admission**: On the next Deployment update that changes the Pod template, the Kaper Mutating Webhook injects the validated resources.
5. **Persisted**: Kaper detects the applied resources and marks the canary as `Persisted`.
