package main

import (
	"errors"
	"fmt"

	"github.com/otuschhoff/piclib/internal/driveprovider"
)

func stepError(step string, err error) error {
	var provider *driveprovider.Error
	if errors.As(err, &provider) {
		return &stepFailure{step: step, cause: provider}
	}
	return fmt.Errorf("%s: failed (details suppressed)", step)
}

type stepFailure struct {
	step  string
	cause *driveprovider.Error
}

func (e *stepFailure) Error() string {
	return fmt.Sprintf("%s: kind=%s http=%d operation=%s retryAfter=%s", e.step, e.cause.Kind, e.cause.Status, e.cause.Operation, e.cause.RetryAfter)
}

func (e *stepFailure) Unwrap() error { return e.cause }
