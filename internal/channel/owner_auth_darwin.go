//go:build darwin && cgo

package channel

import (
	"context"
	"errors"
	"fmt"

	"github.com/jarvisluk/pebble-kit/pairing"
)

func platformVerifyHostOwnerAuth(ctx context.Context, reason string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	_, err := pairing.DefaultOwnerAuthVerifier().VerifyOwner(ctx, pairing.OwnerAuthRequest{
		Reason: reason,
	})
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, pairing.ErrOwnerAuthCancelled):
		return fmt.Errorf("%w: %v", ErrOwnerAuthCancelled, err)
	case errors.Is(err, pairing.ErrOwnerAuthUnavailable):
		if pin := ownerAuthPINFromContext(ctx); pin != "" {
			if pinErr := verifyOwnerPIN(pin); pinErr == nil {
				return nil
			}
		}
		return fmt.Errorf("%w: %v", ErrOwnerAuthUnavailable, err)
	default:
		return fmt.Errorf("%w: %v", ErrOwnerAuthFailed, err)
	}
}
