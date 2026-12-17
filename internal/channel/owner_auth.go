package channel

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
)

var (
	ErrOwnerAuthCancelled   = errors.New("host owner authentication was cancelled")
	ErrOwnerAuthUnavailable = errors.New("host owner authentication is unavailable")
	ErrOwnerAuthFailed      = errors.New("host owner authentication failed")
)

const ownerAuthPINHeader = "X-Pebble-Owner-PIN"

type OwnerAuthVerifier func(ctx context.Context, reason string) error

type ownerAuthPINCtxKey struct{}

func withOwnerAuthPIN(ctx context.Context, pin string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(pin)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, ownerAuthPINCtxKey{}, trimmed)
}

func ownerAuthPINFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(ownerAuthPINCtxKey{}).(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func verifyOwnerPIN(pin string) error {
	expectedHash := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(os.Getenv("PEBBLE_OWNER_PIN_HASH")), "sha256:"))
	expectedPlain := strings.TrimSpace(os.Getenv("PEBBLE_OWNER_PIN"))
	if expectedHash == "" && expectedPlain == "" {
		return ErrOwnerAuthUnavailable
	}
	provided := strings.TrimSpace(pin)
	if provided == "" {
		return fmt.Errorf("%w: host PIN required", ErrOwnerAuthFailed)
	}
	if expectedHash != "" {
		sum := sha256.Sum256([]byte(provided))
		gotHash := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(gotHash), []byte(expectedHash)) == 1 {
			return nil
		}
		return fmt.Errorf("%w: invalid host PIN", ErrOwnerAuthFailed)
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(expectedPlain)) == 1 {
		return nil
	}
	return fmt.Errorf("%w: invalid host PIN", ErrOwnerAuthFailed)
}

func (s *HTTPServer) SetOwnerAuthVerifier(fn OwnerAuthVerifier) {
	if s == nil {
		return
	}
	s.ownerAuthMu.Lock()
	s.ownerAuthVerifier = fn
	s.ownerAuthMu.Unlock()
}

func (s *HTTPServer) verifyHostOwnerAuth(ctx context.Context, reason string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "Authenticate to authorize sensitive Pebble host action"
	}
	if s != nil {
		s.ownerAuthMu.RLock()
		fn := s.ownerAuthVerifier
		s.ownerAuthMu.RUnlock()
		if fn != nil {
			return fn(ctx, cleanReason)
		}
	}
	return platformVerifyHostOwnerAuth(ctx, cleanReason)
}

func writeOwnerAuthError(w http.ResponseWriter, err error) {
	code := "owner_auth_failed"
	switch {
	case errors.Is(err, ErrOwnerAuthCancelled):
		code = "owner_auth_cancelled"
	case errors.Is(err, ErrOwnerAuthUnavailable):
		code = "owner_auth_unavailable"
	}
	msg := "host owner authentication failed"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		msg = err.Error()
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": msg, "code": code})
}
