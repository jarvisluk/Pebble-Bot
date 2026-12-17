//go:build !darwin || !cgo

package channel

import "context"

func platformVerifyHostOwnerAuth(ctx context.Context, _ string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return verifyOwnerPIN(ownerAuthPINFromContext(ctx))
}
