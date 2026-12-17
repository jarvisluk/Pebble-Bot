package channel

import (
	"context"
	"net/http"
	"strings"

	"github.com/jarvisluk/pebble-kit/pairing"
)

var (
	ErrOwnerAuthCancelled   = pairing.ErrOwnerAuthCancelled
	ErrOwnerAuthUnavailable = pairing.ErrOwnerAuthUnavailable
	ErrOwnerAuthFailed      = pairing.ErrOwnerAuthFailed
)

type OwnerAuthVerifier func(ctx context.Context, reason string) error

func verifyOwnerPIN(pin string) error {
	return pairing.VerifyEnvPIN(pin, pairing.EnvPINConfig{})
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
	_, err := pairing.VerifyOwnerWithEnvPINFallback(
		ctx,
		nil,
		pairing.OwnerAuthRequest{Reason: cleanReason},
		pairing.EnvPINConfig{},
	)
	return err
}

func writeOwnerAuthError(w http.ResponseWriter, err error) {
	code := pairing.OwnerAuthErrorCode(err)
	msg := "host owner authentication failed"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		msg = err.Error()
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": msg, "code": code})
}
