package protocol

import "context"

type bodyReadKey struct{}

// WithBodyRead is a projection hint, never an authorization grant.
func WithBodyRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, bodyReadKey{}, true)
}

func IsBodyRead(ctx context.Context) bool {
	return ctx.Value(bodyReadKey{}) == true
}
