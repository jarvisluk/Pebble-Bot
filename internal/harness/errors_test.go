package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestClassifyErrorTransientAndRetryabilityMatrix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name               string
		err                error
		stderr             string
		wantKind           ErrorKind
		wantRetryable      bool
		wantTransientRetry bool
	}{
		// Usage limit / rate limit / 429 / 529 / overloaded
		{
			name:               "http_429_too_many_requests",
			err:                errors.New("HTTP 429 Too Many Requests"),
			wantKind:           ErrorKindUsageLimit,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "http_529_overloaded",
			err:                errors.New("HTTP/2 529"),
			wantKind:           ErrorKindUsageLimit,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "status_529_json",
			err:                errors.New(`{"status":529,"message":"Overloaded"}`),
			wantKind:           ErrorKindUsageLimit,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "model_is_overloaded",
			err:                errors.New("upstream error"),
			stderr:             "The model is overloaded. Please try again later.",
			wantKind:           ErrorKindUsageLimit,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "overloaded_error_type",
			err:                errors.New(`{"type":"overloaded_error"}`),
			wantKind:           ErrorKindUsageLimit,
			wantRetryable:      true,
			wantTransientRetry: true,
		},

		// Transient 502 / 503 / 504 / network transport errors
		{
			name:               "http_502_bad_gateway",
			err:                errors.New("upstream returned HTTP 502 Bad Gateway"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "http_503_service_unavailable",
			err:                errors.New("status_code=503"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "http_504_gateway_timeout",
			err:                errors.New("504 Gateway Timeout"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "json_status_503",
			err:                errors.New(`{"error":{"status":503,"message":"upstream unavailable"}}`),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "bad_gateway_phrase",
			err:                errors.New("proxy error: bad gateway"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "service_unavailable_phrase",
			err:                errors.New("backend service unavailable"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "connection_reset_by_peer",
			err:                errors.New("read tcp 10.0.0.1:443: connection reset by peer"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "connection_refused",
			err:                errors.New("dial tcp 127.0.0.1:8080: connect: connection refused"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "unexpected_eof_wrapped",
			err:                fmt.Errorf("stream read: %w", io.ErrUnexpectedEOF),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "unexpected_eof_stderr",
			err:                errors.New("exit status 1"),
			stderr:             "error reading SSE body: unexpected EOF",
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},
		{
			name:               "broken_pipe",
			err:                errors.New("write tcp: broken pipe"),
			wantKind:           ErrorKindTransient,
			wantRetryable:      true,
			wantTransientRetry: true,
		},

		// Timeouts MUST remain ErrorKindTimeout and NOT IsTransientRetryable()
		{
			name:               "context_deadline_exceeded",
			err:                context.DeadlineExceeded,
			wantKind:           ErrorKindTimeout,
			wantRetryable:      true,
			wantTransientRetry: false,
		},
		{
			name:               "turn_timed_out_text",
			err:                errors.New("bot timed out after 300s"),
			wantKind:           ErrorKindTimeout,
			wantRetryable:      true,
			wantTransientRetry: false,
		},

		// Auth, cancelled, and non-retryable runtime errors
		{
			name:               "auth_401",
			err:                errors.New("HTTP 401 Unauthorized"),
			wantKind:           ErrorKindAuthRequired,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
		{
			name:               "context_canceled",
			err:                context.Canceled,
			wantKind:           ErrorKindCancelled,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
		{
			name:               "non_retryable_runtime",
			err:                errors.New("nil pointer dereference"),
			wantKind:           ErrorKindRuntime,
			wantRetryable:      false,
			wantTransientRetry: false,
		},

		// Boundary false-positive checks for 502/503/504/529
		{
			name:               "boundary_line_502",
			err:                errors.New("syntax error on line 502 of main.go"),
			wantKind:           ErrorKindRuntime,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
		{
			name:               "boundary_503_items",
			err:                errors.New("processed 503 items before failure"),
			wantKind:           ErrorKindRuntime,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
		{
			name:               "boundary_port_5040",
			err:                errors.New("listen tcp :5040: address already in use"),
			wantKind:           ErrorKindRuntime,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
		{
			name:               "boundary_529_bytes",
			err:                errors.New("invalid payload length 529 bytes"),
			wantKind:           ErrorKindRuntime,
			wantRetryable:      false,
			wantTransientRetry: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.err, tc.stderr)
			if got.Kind != tc.wantKind {
				t.Fatalf("ClassifyError(%v, %q).Kind = %q, want %q", tc.err, tc.stderr, got.Kind, tc.wantKind)
			}
			if got.Retryable != tc.wantRetryable {
				t.Fatalf("ClassifyError(%v, %q).Retryable = %v, want %v", tc.err, tc.stderr, got.Retryable, tc.wantRetryable)
			}
			if got.IsTransientRetryable() != tc.wantTransientRetry {
				t.Fatalf("ClassifyError(%v, %q).IsTransientRetryable() = %v, want %v", tc.err, tc.stderr, got.IsTransientRetryable(), tc.wantTransientRetry)
			}
		})
	}
}
