package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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

const (
	clsUsageLimit uint8 = 1 << iota
	clsAuthRequired
	clsTransient
	clsTimeout
	clsCancelled
)

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isRegexSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func hasWordEndingAt(b []byte, end int, word string) bool {
	n := len(word)
	if end < n {
		return false
	}
	start := end - n
	if start > 0 && isWordByte(b[start-1]) {
		return false
	}
	return string(b[start:end]) == word
}

func hasWordPrefixAt(b []byte, start int, word string) bool {
	end := start + len(word)
	if end > len(b) {
		return false
	}
	if string(b[start:end]) != word {
		return false
	}
	return end == len(b) || !isWordByte(b[end])
}

func matchHTTPCodeCommon(b []byte, idx int) bool {
	end := idx + 3
	// [([]<code>[)\]]
	if idx > 0 && end < len(b) && (b[idx-1] == '(' || b[idx-1] == '[') && (b[end] == ')' || b[end] == ']') {
		return true
	}
	// Remaining branches require word boundary after <code>.
	if end < len(b) && isWordByte(b[end]) {
		return false
	}
	// JSON form: "(?:status(?:_?code)?|code)"\s*:\s*<code>\b
	p := idx
	for p > 0 && isRegexSpace(b[p-1]) {
		p--
	}
	if p > 0 && b[p-1] == ':' {
		q := p - 1
		for q > 0 && isRegexSpace(b[q-1]) {
			q--
		}
		if q > 0 && b[q-1] == '"' {
			if (q >= 8 && string(b[q-8:q]) == `"status"`) ||
				(q >= 13 && string(b[q-13:q]) == `"status_code"`) ||
				(q >= 12 && string(b[q-12:q]) == `"statuscode"`) ||
				(q >= 6 && string(b[q-6:q]) == `"code"`) {
				return true
			}
		}
	}
	// Prefix form: \b(?:http(?:/[0-9.]+)?|status(?:[_ ]?code)?|code|error)\s*[:=]?\s*<code>\b
	if p > 0 && (b[p-1] == ':' || b[p-1] == '=') {
		p--
		for p > 0 && isRegexSpace(b[p-1]) {
			p--
		}
	}
	if hasWordEndingAt(b, p, "error") ||
		hasWordEndingAt(b, p, "code") ||
		hasWordEndingAt(b, p, "status") ||
		hasWordEndingAt(b, p, "status_code") ||
		hasWordEndingAt(b, p, "status code") ||
		hasWordEndingAt(b, p, "statuscode") ||
		hasWordEndingAt(b, p, "http") {
		return true
	}
	// http/[0-9.]+
	q := p
	for q > 0 && ((b[q-1] >= '0' && b[q-1] <= '9') || b[q-1] == '.') {
		q--
	}
	if q < p && q > 0 && b[q-1] == '/' && hasWordEndingAt(b, q-1, "http") {
		return true
	}
	return false
}

func matchHTTP429At(b []byte, idx int) bool {
	if matchHTTPCodeCommon(b, idx) {
		return true
	}
	if idx > 0 && isWordByte(b[idx-1]) {
		return false
	}
	q := idx + 3
	if q >= len(b) || !isRegexSpace(b[q]) {
		return false
	}
	for q < len(b) && isRegexSpace(b[q]) {
		q++
	}
	return hasWordPrefixAt(b, q, "too many") ||
		hasWordPrefixAt(b, q, "rate") ||
		hasWordPrefixAt(b, q, "quota") ||
		hasWordPrefixAt(b, q, "resource_exhausted") ||
		hasWordPrefixAt(b, q, "overloaded")
}

func matchHTTP529At(b []byte, idx int) bool {
	if matchHTTPCodeCommon(b, idx) {
		return true
	}
	if idx > 0 && isWordByte(b[idx-1]) {
		return false
	}
	q := idx + 3
	if q >= len(b) || !isRegexSpace(b[q]) {
		return false
	}
	for q < len(b) && isRegexSpace(b[q]) {
		q++
	}
	return hasWordPrefixAt(b, q, "overloaded") ||
		hasWordPrefixAt(b, q, "service") ||
		hasWordPrefixAt(b, q, "too many")
}

func matchHTTPTransient5xxAt(b []byte, idx int) bool {
	if matchHTTPCodeCommon(b, idx) {
		return true
	}
	if idx > 0 && isWordByte(b[idx-1]) {
		return false
	}
	q := idx + 3
	if q >= len(b) || !isRegexSpace(b[q]) {
		return false
	}
	for q < len(b) && isRegexSpace(b[q]) {
		q++
	}
	switch b[idx+2] {
	case '2':
		if q+3 <= len(b) && string(b[q:q+3]) == "bad" {
			r := q + 3
			if r < len(b) && isRegexSpace(b[r]) {
				for r < len(b) && isRegexSpace(b[r]) {
					r++
				}
				return hasWordPrefixAt(b, r, "gateway")
			}
		}
	case '3':
		if q+7 <= len(b) && string(b[q:q+7]) == "service" {
			r := q + 7
			if r < len(b) && isRegexSpace(b[r]) {
				for r < len(b) && isRegexSpace(b[r]) {
					r++
				}
				return hasWordPrefixAt(b, r, "unavailable")
			}
		}
	case '4':
		if q+7 <= len(b) && string(b[q:q+7]) == "gateway" {
			r := q + 7
			if r < len(b) && isRegexSpace(b[r]) {
				for r < len(b) && isRegexSpace(b[r]) {
					r++
				}
				return hasWordPrefixAt(b, r, "timeout") ||
					hasWordPrefixAt(b, r, "time-out") ||
					hasWordPrefixAt(b, r, "time out")
			}
		}
	}
	return false
}

func appendLowerASCII(dst []byte, s string) ([]byte, bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return nil, false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst, true
}

func classifyLowerBytes(b []byte) uint8 {
	var mask uint8
	n := len(b)
	for i := 0; i < n; i++ {
		rest := b[i:]
		switch b[i] {
		case '4':
			if len(rest) >= 3 && rest[1] == '2' && rest[2] == '9' && matchHTTP429At(b, i) {
				return clsUsageLimit
			}
			if len(rest) >= 16 && string(rest[:16]) == "401 unauthorized" {
				mask |= clsAuthRequired
			}
		case '5':
			if len(rest) >= 3 {
				if rest[1] == '2' && rest[2] == '9' && matchHTTP529At(b, i) {
					return clsUsageLimit
				}
				if rest[1] == '0' && (rest[2] == '2' || rest[2] == '3' || rest[2] == '4') && matchHTTPTransient5xxAt(b, i) {
					mask |= clsTransient
				}
			}
		case 'a':
			if len(rest) >= 14 && string(rest[:14]) == "api overloaded" {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("authentication failed")) ||
				bytes.HasPrefix(rest, []byte("authentication required")) ||
				bytes.HasPrefix(rest, []byte("authentication_error")) ||
				bytes.HasPrefix(rest, []byte("api key is required")) ||
				bytes.HasPrefix(rest, []byte("auth required")) {
				mask |= clsAuthRequired
			}
		case 'b':
			if bytes.HasPrefix(rest, []byte("bad gateway")) || bytes.HasPrefix(rest, []byte("broken pipe")) {
				mask |= clsTransient
			}
		case 'c':
			if bytes.HasPrefix(rest, []byte("code 429")) ||
				bytes.HasPrefix(rest, []byte("code 529")) ||
				bytes.HasPrefix(rest, []byte("credit balance is too low")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("connection reset")) || bytes.HasPrefix(rest, []byte("connection refused")) {
				mask |= clsTransient
			}
			if bytes.HasPrefix(rest, []byte("context canceled")) ||
				bytes.HasPrefix(rest, []byte("cancelled")) ||
				bytes.HasPrefix(rest, []byte("canceled")) {
				mask |= clsCancelled
			}
		case 'd':
			if bytes.HasPrefix(rest, []byte("deadline exceeded")) {
				mask |= clsTimeout
			}
		case 'e':
			if bytes.HasPrefix(rest, []byte("exceeded your current quota")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("expired token")) {
				mask |= clsAuthRequired
			}
			if bytes.HasPrefix(rest, []byte("econnreset")) ||
				bytes.HasPrefix(rest, []byte("econnrefused")) ||
				bytes.HasPrefix(rest, []byte("epipe")) {
				mask |= clsTransient
			}
		case 'g':
			if bytes.HasPrefix(rest, []byte("gateway timeout")) || bytes.HasPrefix(rest, []byte("gateway time-out")) {
				mask |= clsTransient
			}
		case 'h':
			if bytes.HasPrefix(rest, []byte("http 429")) ||
				bytes.HasPrefix(rest, []byte("http 529")) ||
				bytes.HasPrefix(rest, []byte("hit your limit")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("http 401")) {
				mask |= clsAuthRequired
			}
		case 'i':
			if bytes.HasPrefix(rest, []byte("insufficient_quota")) || bytes.HasPrefix(rest, []byte("is overloaded")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("invalid api key")) || bytes.HasPrefix(rest, []byte("invalid_api_key")) {
				mask |= clsAuthRequired
			}
			if bytes.HasPrefix(rest, []byte("interrupted")) {
				mask |= clsCancelled
			}
		case 'l':
			if bytes.HasPrefix(rest, []byte("login required")) {
				mask |= clsAuthRequired
			}
		case 'm':
			if bytes.HasPrefix(rest, []byte("missing api key")) {
				mask |= clsAuthRequired
			}
		case 'n':
			if bytes.HasPrefix(rest, []byte("not logged in")) {
				mask |= clsAuthRequired
			}
		case 'o':
			if bytes.HasPrefix(rest, []byte("overloaded_error")) {
				return clsUsageLimit
			}
		case 'p':
			if bytes.HasPrefix(rest, []byte("please login")) || bytes.HasPrefix(rest, []byte("please run login")) {
				mask |= clsAuthRequired
			}
		case 'q':
			if bytes.HasPrefix(rest, []byte("quota exceeded")) {
				return clsUsageLimit
			}
		case 'r':
			if bytes.HasPrefix(rest, []byte("rate limit")) ||
				bytes.HasPrefix(rest, []byte("rate_limit")) ||
				bytes.HasPrefix(rest, []byte("ratelimit")) ||
				bytes.HasPrefix(rest, []byte("resource_exhausted")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("reauthenticate")) {
				mask |= clsAuthRequired
			}
		case 's':
			if bytes.HasPrefix(rest, []byte("status 429")) ||
				bytes.HasPrefix(rest, []byte("status: 429")) ||
				bytes.HasPrefix(rest, []byte("status 529")) ||
				bytes.HasPrefix(rest, []byte("status: 529")) ||
				bytes.HasPrefix(rest, []byte("server overloaded")) ||
				bytes.HasPrefix(rest, []byte("service overloaded")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("status 401")) || bytes.HasPrefix(rest, []byte("status: 401")) {
				mask |= clsAuthRequired
			}
			if bytes.HasPrefix(rest, []byte("service unavailable")) {
				mask |= clsTransient
			}
		case 't':
			if bytes.HasPrefix(rest, []byte("too many requests")) || bytes.HasPrefix(rest, []byte("temporarily overloaded")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("token expired")) {
				mask |= clsAuthRequired
			}
			if bytes.HasPrefix(rest, []byte("timed out")) || bytes.HasPrefix(rest, []byte("timeout")) {
				mask |= clsTimeout
			}
		case 'u':
			if bytes.HasPrefix(rest, []byte("usage limit")) || bytes.HasPrefix(rest, []byte("usage_limit")) {
				return clsUsageLimit
			}
			if bytes.HasPrefix(rest, []byte("unauthorized")) {
				mask |= clsAuthRequired
			}
			if bytes.HasPrefix(rest, []byte("unexpected eof")) {
				mask |= clsTransient
			}
		}
	}
	return mask
}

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

type acpNetworkAuthError struct {
	prefix string
	clue   string
	cause  error
}

func (e *acpNetworkAuthError) Error() string {
	if e == nil {
		return "network error during auth/token refresh"
	}
	prefix := strings.TrimSpace(e.prefix)
	if prefix == "" {
		prefix = "acp"
	}
	if clue := strings.TrimSpace(e.clue); clue != "" {
		return fmt.Sprintf("%s session/new failed due to network error during auth/token refresh (check network/proxy; credentials may still be valid): %s", prefix, clue)
	}
	return fmt.Sprintf("%s session/new failed due to network error during auth/token refresh (check network/proxy; credentials may still be valid)", prefix)
}

type acpTransientCatalogError struct {
	prefix  string
	modelID string
	clue    string
	cause   error
}

func (e *acpTransientCatalogError) Error() string {
	if e == nil {
		return "failed to load model catalog due to transient upstream/network error"
	}
	prefix := strings.TrimSpace(e.prefix)
	if prefix == "" {
		prefix = "acp"
	}
	modelID := strings.TrimSpace(e.modelID)
	clue := strings.TrimSpace(e.clue)
	switch {
	case modelID != "" && clue != "":
		return fmt.Sprintf("%s failed to load model catalog due to transient upstream/network error (model %q could not be verified; check network/proxy): %s", prefix, modelID, clue)
	case clue != "":
		return fmt.Sprintf("%s failed to load model catalog due to transient upstream/network error (check network/proxy): %s", prefix, clue)
	case modelID != "":
		return fmt.Sprintf("%s returned an empty model catalog; model %q could not be verified (transient upstream/network error)", prefix, modelID)
	default:
		return fmt.Sprintf("%s failed to load model catalog due to transient upstream/network error (check network/proxy)", prefix)
	}
}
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
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) && rpcErr.code == -32800 {
		return ClassifiedError{Kind: ErrorKindCancelled, Message: msg, Retryable: false, Err: err}
	}
	var netAuthErr *acpNetworkAuthError
	if errors.As(err, &netAuthErr) {
		return ClassifiedError{Kind: ErrorKindTransient, Message: msg, Retryable: true, Err: err}
	}
	var catErr *acpTransientCatalogError
	if errors.As(err, &catErr) {
		return ClassifiedError{Kind: ErrorKindTransient, Message: msg, Retryable: true, Err: err}
	}
	var stackBuf [512]byte
	var combined []byte
	totalLen := len(errMsg) + len(stderrTrim)
	if errMsg != "" && stderrTrim != "" {
		totalLen++
	}
	if totalLen <= len(stackBuf) {
		combined = stackBuf[:0]
	} else {
		combined = make([]byte, 0, totalLen)
	}
	var asciiOK bool
	switch {
	case errMsg == "":
		combined, asciiOK = appendLowerASCII(combined, stderrTrim)
		if !asciiOK {
			combined = []byte(strings.ToLower(stderrTrim))
		}
	case stderrTrim == "":
		combined, asciiOK = appendLowerASCII(combined, errMsg)
		if !asciiOK {
			combined = []byte(strings.ToLower(errMsg))
		}
	default:
		if combined, asciiOK = appendLowerASCII(combined, errMsg); asciiOK {
			combined = append(combined, '\n')
			combined, asciiOK = appendLowerASCII(combined, stderrTrim)
		}
		if !asciiOK {
			combined = []byte(strings.ToLower(errMsg + "\n" + stderrTrim))
		}
	}
	mask := classifyLowerBytes(combined)
	if mask&clsUsageLimit != 0 {
		return ClassifiedError{Kind: ErrorKindUsageLimit, Message: msg, Retryable: true, Err: err}
	}
	if mask&clsAuthRequired != 0 {
		return ClassifiedError{Kind: ErrorKindAuthRequired, Message: msg, Retryable: false, Err: err}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || mask&clsTransient != 0 {
		return ClassifiedError{Kind: ErrorKindTransient, Message: msg, Retryable: true, Err: err}
	}
	if mask&clsTimeout != 0 {
		return ClassifiedError{Kind: ErrorKindTimeout, Message: msg, Retryable: true, Err: err}
	}
	if mask&clsCancelled != 0 || strings.Contains(string(combined), "-32800") {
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

var (
	modelUnavailableExactPhrases = []string{
		"model_not_found",
		"providermodelnotfounderror",
		"unknown model",
		"invalid model",
		"model not found",
		"model is not found",
		"model does not exist",
		"model is unavailable",
		"model unavailable",
		"model is not available",
		"model not available",
		"model is not supported",
		"model not supported",
		"unsupported model",
		"model is deprecated",
		"model has been deprecated",
		"deprecated model",
		"model is retired",
		"model has been retired",
		"retired model",
		"model is decommissioned",
		"model has been decommissioned",
		"decommissioned model",
		"no such model",
		"unrecognized model",
		"issue with the selected model",
		"model id too long",
	}
	modelUnavailableReasonTokens = []string{
		"does not exist",
		"not found",
		"is not available",
		"not available",
		"is unavailable",
		"unavailable",
		"is not supported",
		"not supported",
		"unsupported",
		"is invalid",
		"invalid",
		"is deprecated",
		"has been deprecated",
		"deprecated",
		"is retired",
		"has been retired",
		"retired",
		"is decommissioned",
		"has been decommissioned",
		"decommissioned",
		"cannot be used",
		"do not have access",
		"not accessible",
		"unknown",
	}
	modelUnavailableSubjectPrefixes = []string{
		"the model ",
		"selected model",
		"requested model",
		"configured model",
		`model "`,
		"model '",
		"model `",
	}
	modelSwitchWrapperPrefixes = []string{
		"pi set_model ",
		"dsh model ",
		"switch model to ",
		"switch model:",
		"session/set_model",
	}
)

// IsModelUnavailableError reports whether err/stderr indicates that the
// requested model ID is invalid, unknown, deprecated/retired, or unavailable
// on the target harness/provider. Transient network/catalog errors, auth
// failures, usage-limit/overloaded errors, timeouts, and cancellations always
// return false.
func IsModelUnavailableError(err error, stderr string) bool {
	if err == nil && strings.TrimSpace(stderr) == "" {
		return false
	}
	if ClassifyError(err, stderr).Kind != ErrorKindRuntime {
		return false
	}
	var rpcErr *acpRPCError
	if errors.As(err, &rpcErr) && rpcErr.code == -32602 {
		msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
		if strings.Contains(msg, "model") && containsAny(msg, modelUnavailableReasonTokens...) {
			return true
		}
	}
	var parts []string
	if err != nil {
		if s := strings.TrimSpace(err.Error()); s != "" {
			parts = append(parts, s)
		}
	}
	if s := strings.TrimSpace(stderr); s != "" {
		parts = append(parts, s)
	}
	lower := strings.ToLower(strings.Join(parts, "\n"))
	if lower == "" {
		return false
	}
	if containsAny(lower, modelUnavailableExactPhrases...) {
		return true
	}
	if strings.Contains(lower, "model ") && strings.Contains(lower, "not in ") && strings.Contains(lower, "available model") {
		return true
	}
	if strings.Contains(lower, "not_found_error") && strings.Contains(lower, "model") {
		return true
	}
	if containsAny(lower, modelUnavailableSubjectPrefixes...) && containsAny(lower, modelUnavailableReasonTokens...) {
		return true
	}
	if containsAny(lower, modelSwitchWrapperPrefixes...) && (containsAny(lower, modelUnavailableReasonTokens...) || strings.Contains(lower, "provider not found")) {
		return true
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
