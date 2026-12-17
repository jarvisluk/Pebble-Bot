package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var ErrSessionResumeUnavailable = errors.New("session resume unavailable")

type SessionResumeError struct {
	Harness   string
	SessionID string
	Reason    string
	Cause     error
}

func (e *SessionResumeError) Error() string {
	if e == nil {
		return ErrSessionResumeUnavailable.Error()
	}
	var b strings.Builder
	if e.SessionID != "" {
		fmt.Fprintf(&b, "failed to resume session %q", e.SessionID)
	} else {
		b.WriteString(ErrSessionResumeUnavailable.Error())
	}
	if e.Harness != "" || e.Reason != "" {
		b.WriteString(" (")
		if e.Harness != "" {
			b.WriteString("harness=")
			b.WriteString(e.Harness)
			if e.Reason != "" {
				b.WriteString(", ")
			}
		}
		if e.Reason != "" {
			b.WriteString("reason=")
			b.WriteString(e.Reason)
		}
		b.WriteString(")")
	}
	if e.Cause != nil {
		b.WriteString(": ")
		b.WriteString(e.Cause.Error())
	}
	return b.String()
}

func (e *SessionResumeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func (e *SessionResumeError) Is(target error) bool {
	return target == ErrSessionResumeUnavailable
}

func WrapSessionResumeUnavailable(harnessKind, sessionID, reason string, cause error) error {
	return &SessionResumeError{
		Harness:   strings.TrimSpace(harnessKind),
		SessionID: strings.TrimSpace(sessionID),
		Reason:    strings.TrimSpace(reason),
		Cause:     cause,
	}
}

var http429Regex = regexp.MustCompile(`(?:\b(?:http(?:/[0-9.]+)?|status(?:[_ ]?code)?|code|error)\s*[:=]?\s*429\b|"(?:status(?:_?code)?|code)"\s*:\s*429\b|\b429\s+(?:too many|rate|quota|resource_exhausted|overloaded)\b|[([]429[)\]])`)
var http529Regex = regexp.MustCompile(`(?:\b(?:http(?:/[0-9.]+)?|status(?:[_ ]?code)?|code|error)\s*[:=]?\s*529\b|"(?:status(?:_?code)?|code)"\s*:\s*529\b|\b529\s+(?:overloaded|service|too many)\b|[([]529[)\]])`)
var httpTransient5xxRegex = regexp.MustCompile(`(?:\b(?:http(?:/[0-9.]+)?|status(?:[_ ]?code)?|code|error)\s*[:=]?\s*(?:502|503|504)\b|"(?:status(?:_?code)?|code)"\s*:\s*(?:502|503|504)\b|\b(?:502\s+bad\s+gateway|503\s+service\s+unavailable|504\s+gateway\s+time[- ]?out)\b|[([]50[234][)\]])`)

type ErrorKind string

const ErrorKindNone, ErrorKindUsageLimit, ErrorKindTransient, ErrorKindAuthRequired, ErrorKindTimeout, ErrorKindCancelled, ErrorKindRuntime ErrorKind = "", "usage_limit", "transient", "auth_required", "timeout", "cancelled", "runtime_error"

type ClassifiedError struct {
	Kind      ErrorKind `json:"kind"`
	Message   string    `json:"message,omitempty"`
	Retryable bool      `json:"retryable,omitempty"`
	Err       error     `json:"-"`
}

func (e ClassifiedError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return string(e.Kind)
}
func (e ClassifiedError) Unwrap() error { return e.Err }
func (e ClassifiedError) IsTransientRetryable() bool {
	return e.Retryable && (e.Kind == ErrorKindUsageLimit || e.Kind == ErrorKindTransient)
}

type InterruptedAfterError struct {
	Cause string
}

func (e *InterruptedAfterError) Error() string { return e.Cause }
func ClassifyError(err error, stderr string) ClassifiedError {
	errMsg := ""
	if err != nil {
		errMsg = strings.TrimSpace(err.Error())
	}
	stderrTrim := strings.TrimSpace(stderr)
	if err == nil && stderrTrim == "" {
		return ClassifiedError{Kind: ErrorKindNone}
	}
	msg := errMsg
	if msg == "" {
		msg = stderrTrim
	} else if stderrTrim != "" && !strings.Contains(msg, stderrTrim) {
		msg = msg + ": " + stderrTrim
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ClassifiedError{Kind: ErrorKindTimeout, Message: msg, Retryable: true, Err: err}
	}
	if errors.Is(err, context.Canceled) {
		return ClassifiedError{Kind: ErrorKindCancelled, Message: msg, Retryable: false, Err: err}
	}
	var combined string
	switch {
	case errMsg == "":
		combined = strings.ToLower(stderrTrim)
	case stderrTrim == "":
		combined = strings.ToLower(errMsg)
	default:
		combined = strings.ToLower(errMsg + "\n" + stderrTrim)
	}
	if containsAny(combined, "rate limit", "rate_limit", "ratelimit", "too many requests", "http 429", "status 429", "status: 429", "code 429", "usage limit", "usage_limit", "hit your limit", "quota exceeded", "exceeded your current quota", "insufficient_quota", "credit balance is too low", "resource_exhausted", "overloaded_error", "is overloaded", "server overloaded", "api overloaded", "service overloaded", "temporarily overloaded", "http 529", "status 529", "status: 529", "code 529") ||
		(strings.Contains(combined, "429") && http429Regex.MatchString(combined)) ||
		(strings.Contains(combined, "529") && http529Regex.MatchString(combined)) {
		return ClassifiedError{Kind: ErrorKindUsageLimit, Message: msg, Retryable: true, Err: err}
	}
	if containsAny(combined, "unauthorized", "authentication failed", "authentication required", "authentication_error", "invalid api key", "invalid_api_key", "missing api key", "api key is required", "not logged in", "login required", "please login", "please run login", "auth required", "reauthenticate", "http 401", "status 401", "status: 401", "401 unauthorized", "token expired", "expired token") {
		return ClassifiedError{Kind: ErrorKindAuthRequired, Message: msg, Retryable: false, Err: err}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) ||
		containsAny(combined, "bad gateway", "service unavailable", "gateway timeout", "gateway time-out", "connection reset", "econnreset", "connection refused", "econnrefused", "unexpected eof", "broken pipe", "epipe") ||
		((strings.Contains(combined, "502") || strings.Contains(combined, "503") || strings.Contains(combined, "504")) && httpTransient5xxRegex.MatchString(combined)) {
		return ClassifiedError{Kind: ErrorKindTransient, Message: msg, Retryable: true, Err: err}
	}
	if containsAny(combined, "timed out", "timeout", "deadline exceeded") {
		return ClassifiedError{Kind: ErrorKindTimeout, Message: msg, Retryable: true, Err: err}
	}
	if containsAny(combined, "interrupted", "context canceled", "cancelled", "canceled") {
		return ClassifiedError{Kind: ErrorKindCancelled, Message: msg, Retryable: false, Err: err}
	}
	return ClassifiedError{Kind: ErrorKindRuntime, Message: msg, Retryable: false, Err: err}
}
func containsAny(haystack string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

type HarnessCapabilities struct {
	Streaming       bool     `json:"streaming"`
	Interrupt       bool     `json:"interrupt"`
	SessionResume   bool     `json:"sessionResume"`
	PermissionModes []string `json:"permissionModes,omitempty"`
	UsageLimitAware bool     `json:"usageLimitAware"`
}
type HarnessCapabilityProvider interface {
	HarnessCapabilities() HarnessCapabilities
}

func HarnessCapabilitiesOf(h Harness) HarnessCapabilities {
	if h == nil {
		return HarnessCapabilities{}
	}
	if cp, ok := h.(HarnessCapabilityProvider); ok {
		caps := cp.HarnessCapabilities()
		if len(caps.PermissionModes) == 0 {
			caps.PermissionModes = CapabilitiesOf(h).Modes
		}
		return caps
	}
	permCaps := CapabilitiesOf(h)
	caps := HarnessCapabilities{Streaming: true, Interrupt: true, SessionResume: true, PermissionModes: permCaps.Modes, UsageLimitAware: true}
	switch h.(type) {
	case *ClaudeHarness, *OpenCodeHarness, *CodexHarness, *ACPHarness, *AgyHarness, *DshHarness, *PiHarness:
		return caps
	default:
		caps.UsageLimitAware = false
		return caps
	}
}
