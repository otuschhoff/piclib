package imaging

import (
	"context"
	"errors"
)

var ErrBackgroundBusy = errors.New("background rendering resource busy")

type backgroundRenderingKey struct{}

// WithBackgroundRendering makes resource acquisition nonblocking so speculative
// work cannot build a decoder or pixel-memory queue ahead of viewer requests.
func WithBackgroundRendering(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundRenderingKey{}, true)
}

func backgroundRendering(ctx context.Context) bool {
	background, _ := ctx.Value(backgroundRenderingKey{}).(bool)
	return background
}
