//go:build !linux

package bootstrapauth

import "context"

func exchange(context.Context, request) (response, error) { return response{}, ErrUnavailable }
