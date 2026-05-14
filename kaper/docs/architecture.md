# Kaper Architecture

## Component Overview

- **Kaper Controller**: Reconciles `ResourceCanary` objects, manages the progressive rollout, and monitors pod health during in-place resize.
- **Mutating Admission Webhook**: Intercepts workload updates and injects validated resources into the Pod template.
- **Workload Resolvers**: Abstract the differences between Deployments, StatefulSets, and Rollouts.
- **Resize Executor**: Interacts with the Kubernetes API to perform in-place pod resizing via the `resize` subresource.

## Validation Lifecycle

1. **Pending**: Canary created, waiting for reconciliation.
2. **ValidationPreparing**: Capturing baseline resources and selecting pods using StableHash.
3. **ValidationRunning**: Progressively applying resize to the selected set of pods.
4. **PausedAtStep**: Waiting for the configured duration after a step's pods have been resized.
5. **ValidatedAwaitingPersistence**: 100% of pods successfully resized. Webhook is now active for this workload.
6. **Persisted**: Resources have been successfully injected into the parent workload template.

## Recommendation Revisioning

Every recommendation is hashed based on:
- Target workload identity
- Container names
- Resource requests/limits

If a recommendation changes:
- Any current or validated-but-not-persisted revision is superseded.
- A new validation cycle begins.
- If a validated revision was already live on 100% of pods, it serves as the baseline for the next revision.

## Webhook Persistence Flow

The webhook only mutates `UPDATE` requests where the `.spec.template` is already changing. This ensures Kaper itself never triggers a rollout just to persist resources.

## GitOps Integration (Phase 1)

Kaper provides extension points for GitOps writeback. When persistence is detected, an asynchronous process can be triggered to update the source of truth (e.g., a Git repository) via a Pull Request or Direct Commit.
