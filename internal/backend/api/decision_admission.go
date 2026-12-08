package api

import "context"

type decisionAdmissionKey struct{}

// WithDecisionAdmissionRelease carries the local admission release through
// original-owner routing to the adapter that dispatches the decision.
func WithDecisionAdmissionRelease(ctx context.Context, release func()) context.Context {
	return context.WithValue(ctx, decisionAdmissionKey{}, release)
}

// ReleaseDecisionAdmission lets a dispatched decision wait for its original
// receipt without holding up changes to the active Runtime route.
func ReleaseDecisionAdmission(ctx context.Context) {
	if release, ok := ctx.Value(decisionAdmissionKey{}).(func()); ok {
		release()
	}
}
