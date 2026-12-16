//go:build darwin && cgo

package channel

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework LocalAuthentication -framework Foundation
#include <stdlib.h>

extern int pebble_verify_device_owner_auth(const char *reason, char *err_buf, size_t err_buf_len);
*/
import "C"

import (
	"context"
	"fmt"
	"strings"
	"unsafe"
)

func platformVerifyHostOwnerAuth(ctx context.Context, reason string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	type authResult struct {
		code int
		msg  string
	}
	resCh := make(chan authResult, 1)
	go func() {
		cReason := C.CString(reason)
		defer C.free(unsafe.Pointer(cReason))
		var errBuf [256]C.char
		rc := int(C.pebble_verify_device_owner_auth(cReason, &errBuf[0], C.size_t(len(errBuf))))
		msg := strings.TrimSpace(C.GoString(&errBuf[0]))
		resCh <- authResult{code: rc, msg: msg}
	}()
	var res authResult
	if ctx != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case res = <-resCh:
		}
	} else {
		res = <-resCh
	}
	switch res.code {
	case 0:
		return nil
	case 1:
		if res.msg != "" {
			return fmt.Errorf("%w: %s", ErrOwnerAuthCancelled, res.msg)
		}
		return ErrOwnerAuthCancelled
	case 2:
		if pin := ownerAuthPINFromContext(ctx); pin != "" {
			if pinErr := verifyOwnerPIN(pin); pinErr == nil {
				return nil
			}
		}
		if res.msg != "" {
			return fmt.Errorf("%w: %s", ErrOwnerAuthUnavailable, res.msg)
		}
		return ErrOwnerAuthUnavailable
	default:
		if res.msg != "" {
			return fmt.Errorf("%w: %s", ErrOwnerAuthFailed, res.msg)
		}
		return ErrOwnerAuthFailed
	}
}
