package channel

import (
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/pairing"
)

var (
	ErrOwnerAuthCancelled                  = pairing.ErrOwnerAuthCancelled
	ErrOwnerAuthTimeout                    = pairing.ErrOwnerAuthTimeout
	ErrOwnerAuthUnavailable                = pairing.ErrOwnerAuthUnavailable
	ErrOwnerAuthFailed                     = pairing.ErrOwnerAuthFailed
	ErrOwnerAuthLocked                     = pairing.ErrOwnerAuthLocked
	ErrOwnerAuthPINRequired                = pairing.ErrOwnerAuthPINRequired
	ErrOwnerAuthInvalidPIN                 = pairing.ErrOwnerAuthInvalidPIN
	ErrOwnerAuthDeviceVerificationRequired = pairing.ErrOwnerAuthDeviceVerificationRequired
	ErrOwnerAuthUntrustedCaller            = pairing.ErrOwnerAuthUntrustedCaller
)

const (
	ownerAuthActionMeshJoinApprove    = "mesh_join_approve"
	ownerAuthActionMeshDeviceRevoke   = "mesh_device_revoke"
	ownerAuthActionClusterHostRemove  = "cluster_host_remove"
	ownerAuthActionVaultConfig        = "vault_config"
	ownerAuthActionVaultExport        = "vault_export"
	ownerAuthActionVaultBrowserImport = "vault_browser_import"

	defaultOwnerPINLockoutDuration = 15 * time.Minute
)

type OwnerAuthVerifier func(ctx context.Context, reason string) error

type ownerPINLockoutState struct {
	mu              sync.Mutex
	attempts        int
	lockedUntil     time.Time
	maxAttempts     int
	lockoutDuration time.Duration
}

func (l *ownerPINLockoutState) effectiveMaxAttemptsLocked() int {
	if l.maxAttempts > 0 {
		return l.maxAttempts
	}
	return pairing.DefaultPINMaxAttempts
}

func (l *ownerPINLockoutState) effectiveLockoutDurationLocked() time.Duration {
	if l.lockoutDuration > 0 {
		return l.lockoutDuration
	}
	return defaultOwnerPINLockoutDuration
}

func (l *ownerPINLockoutState) remainingLockedLocked(now time.Time) (bool, time.Duration) {
	if l.lockedUntil.IsZero() {
		return false, 0
	}
	if now.Before(l.lockedUntil) {
		return true, l.lockedUntil.Sub(now)
	}
	l.lockedUntil = time.Time{}
	l.attempts = 0
	return false, 0
}

type ownerAuthLockedError struct {
	retryAfterSec int
}

func (e *ownerAuthLockedError) Error() string {
	return pairing.ErrOwnerAuthLocked.Error()
}

func (e *ownerAuthLockedError) Unwrap() error {
	return pairing.ErrOwnerAuthLocked
}

func newOwnerAuthLockedError(rem time.Duration) error {
	sec := int(math.Ceil(rem.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return &ownerAuthLockedError{retryAfterSec: sec}
}

func (l *ownerPINLockoutState) checkAndRunPIN(now time.Time, fn func() (pairing.OwnerAuthResult, error)) (pairing.OwnerAuthResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if locked, rem := l.remainingLockedLocked(now); locked {
		return pairing.OwnerAuthResult{}, newOwnerAuthLockedError(rem)
	}
	res, err := fn()
	if err == nil {
		l.attempts = 0
		l.lockedUntil = time.Time{}
		return res, nil
	}
	if errors.Is(err, pairing.ErrOwnerAuthInvalidPIN) {
		l.attempts++
		if l.attempts >= l.effectiveMaxAttemptsLocked() {
			dur := l.effectiveLockoutDurationLocked()
			l.lockedUntil = now.Add(dur)
			return pairing.OwnerAuthResult{}, newOwnerAuthLockedError(dur)
		}
	}
	return pairing.OwnerAuthResult{}, err
}

func (l *ownerPINLockoutState) configure(maxAttempts int, lockoutDuration time.Duration) {
	l.mu.Lock()
	l.maxAttempts = maxAttempts
	l.lockoutDuration = lockoutDuration
	l.attempts = 0
	l.lockedUntil = time.Time{}
	l.mu.Unlock()
}

func (l *ownerPINLockoutState) reset() {
	l.mu.Lock()
	l.attempts = 0
	l.lockedUntil = time.Time{}
	l.mu.Unlock()
}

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

func (s *HTTPServer) SetOwnerAuthTimeout(timeout time.Duration) {
	if s == nil {
		return
	}
	s.ownerAuthMu.Lock()
	s.ownerAuthTimeout = timeout
	s.ownerAuthMu.Unlock()
}

func (s *HTTPServer) setOwnerAuthClock(clock func() time.Time) {
	if s == nil {
		return
	}
	s.ownerAuthMu.Lock()
	s.ownerAuthClock = clock
	s.ownerAuthMu.Unlock()
}

func (s *HTTPServer) ownerAuthNowFunc() func() time.Time {
	if s != nil {
		s.ownerAuthMu.RLock()
		clock := s.ownerAuthClock
		s.ownerAuthMu.RUnlock()
		if clock != nil {
			return clock
		}
	}
	return time.Now
}

func (s *HTTPServer) effectiveOwnerAuthTimeout() time.Duration {
	if s != nil {
		s.ownerAuthMu.RLock()
		d := s.ownerAuthTimeout
		s.ownerAuthMu.RUnlock()
		if d > 0 {
			return d
		}
	}
	return pairing.DefaultLocalOwnerAuthTimeout
}

type funcOwnerAuthVerifier struct {
	fn      OwnerAuthVerifier
	timeout time.Duration
	clock   func() time.Time
}

func (v funcOwnerAuthVerifier) VerifyOwner(ctx context.Context, req pairing.OwnerAuthRequest) (pairing.OwnerAuthResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthTimeout
		}
		return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthCancelled
	}
	timeout := v.timeout
	if timeout <= 0 {
		timeout = pairing.DefaultLocalOwnerAuthTimeout
	}
	parentCtx := ctx
	authCtx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	err := v.fn(authCtx, pairing.FormatOwnerAuthReason(req))
	if err == nil {
		nowFn := v.clock
		if nowFn == nil {
			nowFn = time.Now
		}
		return pairing.OwnerAuthResult{
			Verified:   true,
			Method:     "local_os",
			VerifiedAt: nowFn().UTC(),
		}, nil
	}
	if parentCtx.Err() != nil {
		if errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
			return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthTimeout
		}
		return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthCancelled
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(authCtx.Err(), context.DeadlineExceeded) {
		return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthTimeout
	}
	if errors.Is(err, context.Canceled) {
		return pairing.OwnerAuthResult{}, pairing.ErrOwnerAuthCancelled
	}
	return pairing.OwnerAuthResult{}, err
}

func (s *HTTPServer) localOwnerAuthVerifier(nowFn func() time.Time) pairing.OwnerAuthVerifier {
	if s == nil {
		return nil
	}
	s.ownerAuthMu.RLock()
	fn := s.ownerAuthVerifier
	timeout := s.ownerAuthTimeout
	s.ownerAuthMu.RUnlock()
	if fn == nil {
		return nil
	}
	return funcOwnerAuthVerifier{
		fn:      fn,
		timeout: timeout,
		clock:   nowFn,
	}
}

func isLocalHostOwnerAuthRequest(r *http.Request) bool {
	if r == nil || viaTailcat(r) || viaTailscale(r) || tunnel.ViaTunnel(r) || isPeerForwardedRequest(r) {
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" ||
		strings.TrimSpace(r.Header.Get("Forwarded")) != "" ||
		strings.TrimSpace(r.Header.Get("X-Real-IP")) != "" {
		return false
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *HTTPServer) classifyOwnerAuthCaller(r *http.Request) pairing.OwnerAuthCaller {
	if r == nil {
		return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
	}
	p, ok := r.Context().Value(authPrincipalKey).(authPrincipal)
	if !ok {
		return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
	}
	switch p.Kind {
	case principalDevice:
		if p.isRestrictedDeviceToken() || !scopesAllowAll(p.Scopes) || strings.TrimSpace(p.TokenID) == "" {
			return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
		}
		caller := pairing.ClassifyOwnerAuthCaller(true, true, p.TokenID, isLocalHostOwnerAuthRequest(r), false)
		if caller.Kind == pairing.OwnerAuthCallerTrustedDevice {
			if tok := extractBearerOrCookieToken(r); tok != "" {
				caller.ProofKey = tok
			}
			if s != nil && s.hub != nil {
				for _, dt := range s.hub.DeviceTokensSnapshot() {
					if strings.TrimSpace(dt.ID) == caller.DeviceID {
						if dt.Revoked {
							return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
						}
						caller.DeviceName = cmp.Or(strings.TrimSpace(dt.DeviceName), strings.TrimSpace(dt.Name))
						caller.Platform = strings.TrimSpace(dt.Platform)
						break
					}
				}
			}
		}
		return caller
	case principalAdmin:
		if p.IsChief {
			return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
		}
		return pairing.ClassifyOwnerAuthCaller(true, false, "", isLocalHostOwnerAuthRequest(r), true)
	default:
		return pairing.OwnerAuthCaller{Kind: pairing.OwnerAuthCallerUntrusted}
	}
}

func (s *HTTPServer) verifyOwnerAuth(r *http.Request, req pairing.OwnerAuthRequest) error {
	baseCtx := context.Background()
	if r != nil && r.Context() != nil {
		baseCtx = r.Context()
	}
	if strings.TrimSpace(req.Reason) == "" {
		req.Reason = "Authenticate to authorize sensitive Pebble host action"
	}

	caller := s.classifyOwnerAuthCaller(r)
	authCtx := pairing.WithOwnerAuthRequest(baseCtx, r, caller)
	nowFn := s.ownerAuthNowFunc()
	policy := pairing.OwnerAuthPolicy{
		LocalVerifier: s.localOwnerAuthVerifier(nowFn),
		EnvPIN:        pairing.EnvPINConfig{},
		Clock:         nowFn,
	}

	var lockout *ownerPINLockoutState
	if s != nil {
		lockout = &s.ownerPINLockout
	} else {
		lockout = &ownerPINLockoutState{}
	}

	switch caller.Kind {
	case pairing.OwnerAuthCallerLocalHost:
		localCtx := authCtx
		var cancel context.CancelFunc
		if s != nil {
			s.ownerAuthMu.RLock()
			hasCustom := s.ownerAuthVerifier != nil
			customTimeout := s.ownerAuthTimeout
			s.ownerAuthMu.RUnlock()
			if !hasCustom && customTimeout > 0 {
				localCtx, cancel = context.WithTimeout(authCtx, customTimeout)
				defer cancel()
			}
		}
		localPolicy := policy
		localPolicy.EnvPIN = pairing.EnvPINConfig{LookupEnv: func(string) string { return "" }}
		_, err := pairing.VerifyOwnerWithPolicy(localCtx, req, localPolicy)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pairing.ErrOwnerAuthUnavailable) {
			return err
		}
		pin := pairing.OwnerPINFromContext(authCtx)
		_, pinErr := lockout.checkAndRunPIN(nowFn(), func() (pairing.OwnerAuthResult, error) {
			if verr := pairing.VerifyEnvPIN(pin, policy.EnvPIN); verr != nil {
				return pairing.OwnerAuthResult{}, verr
			}
			return pairing.OwnerAuthResult{
				Verified:   true,
				Method:     "env_pin",
				VerifiedAt: nowFn().UTC(),
			}, nil
		})
		if pinErr == nil {
			return nil
		}
		if errors.Is(pinErr, pairing.ErrOwnerAuthUnavailable) {
			return err
		}
		return pinErr

	case pairing.OwnerAuthCallerTrustedDevice:
		if _, present, _ := pairing.OnDeviceOwnerAuthFromRequest(r); present {
			_, err := pairing.VerifyOwnerWithPolicy(authCtx, req, policy)
			return err
		}
		if pairing.OwnerPINFromContext(authCtx) != "" {
			_, err := lockout.checkAndRunPIN(nowFn(), func() (pairing.OwnerAuthResult, error) {
				return pairing.VerifyOwnerWithPolicy(authCtx, req, policy)
			})
			return err
		}
		_, err := pairing.VerifyOwnerWithPolicy(authCtx, req, policy)
		return err

	case pairing.OwnerAuthCallerRemoteWeb:
		_, err := lockout.checkAndRunPIN(nowFn(), func() (pairing.OwnerAuthResult, error) {
			return pairing.VerifyOwnerWithPolicy(authCtx, req, policy)
		})
		return err

	default:
		_, err := pairing.VerifyOwnerWithPolicy(authCtx, req, policy)
		return err
	}
}

func writeOwnerAuthError(w http.ResponseWriter, err error) {
	code := pairing.OwnerAuthErrorCode(err)
	msg := "host owner authentication failed"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		msg = err.Error()
	}
	if code != "" {
		w.Header().Set(HeaderPebbleErrorCode, code)
	}
	payload := map[string]any{"error": msg, "code": code}
	var lockedErr *ownerAuthLockedError
	if errors.As(err, &lockedErr) && lockedErr.retryAfterSec > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(lockedErr.retryAfterSec))
		payload["retryAfterSec"] = lockedErr.retryAfterSec
	}
	writeJSON(w, http.StatusForbidden, payload)
}
