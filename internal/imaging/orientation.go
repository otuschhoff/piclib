package imaging

import "context"

type orientationKey struct{}

func WithOrientation(ctx context.Context, orientation int) context.Context {
	return context.WithValue(ctx, orientationKey{}, orientation)
}
