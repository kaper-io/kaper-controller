package persistence

import (
	"context"

	"github.com/kaper-io/kaper/api/v1alpha1"
)

type GitOpsProvider interface {
	CreatePullRequest(ctx context.Context, canary *v1alpha1.ResourceCanary, patch []v1alpha1.ContainerRecommendationSnapshot) (string, error)
	Commit(ctx context.Context, canary *v1alpha1.ResourceCanary, patch []v1alpha1.ContainerRecommendationSnapshot) (string, error)
}

type StubGitOpsProvider struct{}

func (s *StubGitOpsProvider) CreatePullRequest(ctx context.Context, canary *v1alpha1.ResourceCanary, patch []v1alpha1.ContainerRecommendationSnapshot) (string, error) {
	return "https://github.com/stub/pull/1", nil
}

func (s *StubGitOpsProvider) Commit(ctx context.Context, canary *v1alpha1.ResourceCanary, patch []v1alpha1.ContainerRecommendationSnapshot) (string, error) {
	return "abcdef123456", nil
}
