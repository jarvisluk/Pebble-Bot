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
		name                              string
		err                               error
		stderr                            string
		wantKind                          ErrorKind
		wantRetryable, wantTransientRetry bool
	}{
		{name: "http_429_too_many_requests", err: errors.New("HTTP 429 Too Many Requests"), wantKind: ErrorKindUsageLimit, wantRetryable: true, wantTransientRetry: true}, {name: "http_529_overloaded", err: errors.New("HTTP/2 529"), wantKind: ErrorKindUsageLimit, wantRetryable: true, wantTransientRetry: true}, {name: "status_529_json", err: errors.New(`{"status":529,"message":"Overloaded"}`), wantKind: ErrorKindUsageLimit, wantRetryable: true, wantTransientRetry: true},
		{name: "model_is_overloaded", err: errors.New("upstream error"), stderr: "The model is overloaded. Please try again later.", wantKind: ErrorKindUsageLimit, wantRetryable: true, wantTransientRetry: true}, {name: "overloaded_error_type", err: errors.New(`{"type":"overloaded_error"}`), wantKind: ErrorKindUsageLimit, wantRetryable: true, wantTransientRetry: true}, {name: "http_502_bad_gateway", err: errors.New("upstream returned HTTP 502 Bad Gateway"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true},
		{name: "http_503_service_unavailable", err: errors.New("status_code=503"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "http_504_gateway_timeout", err: errors.New("504 Gateway Timeout"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "json_status_503", err: errors.New(`{"error":{"status":503,"message":"upstream unavailable"}}`), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "bad_gateway_phrase", err: errors.New("proxy error: bad gateway"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true},
		{name: "service_unavailable_phrase", err: errors.New("backend service unavailable"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "connection_reset_by_peer", err: errors.New("read tcp 10.0.0.1:443: connection reset by peer"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "connection_refused", err: errors.New("dial tcp 127.0.0.1:8080: connect: connection refused"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true},
		{name: "unexpected_eof_wrapped", err: fmt.Errorf("stream read: %w", io.ErrUnexpectedEOF), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "unexpected_eof_stderr", err: errors.New("exit status 1"), stderr: "error reading SSE body: unexpected EOF", wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true}, {name: "broken_pipe", err: errors.New("write tcp: broken pipe"), wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true},
		{name: "context_deadline_exceeded", err: context.DeadlineExceeded, wantKind: ErrorKindTimeout, wantRetryable: true, wantTransientRetry: false}, {name: "turn_timed_out_text", err: errors.New("bot timed out after 300s"), wantKind: ErrorKindTimeout, wantRetryable: true, wantTransientRetry: false}, {name: "auth_401", err: errors.New("HTTP 401 Unauthorized"), wantKind: ErrorKindAuthRequired, wantRetryable: false, wantTransientRetry: false}, {name: "context_canceled", err: context.Canceled, wantKind: ErrorKindCancelled, wantRetryable: false, wantTransientRetry: false},
		{name: "acp_rpc_32800_request_cancelled", err: &acpRPCError{prefix: "acp", method: "session/prompt", code: -32800, message: "Request cancelled"}, wantKind: ErrorKindCancelled, wantRetryable: false, wantTransientRetry: false},
		{name: "acp_rpc_32800_code_only", err: &acpRPCError{prefix: "acp", method: "session/prompt", code: -32800, message: "aborted"}, wantKind: ErrorKindCancelled, wantRetryable: false, wantTransientRetry: false},
		{name: "acp_transient_catalog_error", err: &acpTransientCatalogError{prefix: "agy acp", modelID: "gemini-4-neon-medium", clue: "net/http: TLS handshake timeout"}, wantKind: ErrorKindTransient, wantRetryable: true, wantTransientRetry: true},
		{name: "plain_32800_error_text", err: errors.New("acp session/prompt error (-32800): Request cancelled"), wantKind: ErrorKindCancelled, wantRetryable: false, wantTransientRetry: false},
		{name: "non_retryable_runtime", err: errors.New("nil pointer dereference"), wantKind: ErrorKindRuntime, wantRetryable: false, wantTransientRetry: false}, {name: "boundary_line_502", err: errors.New("syntax error on line 502 of main.go"), wantKind: ErrorKindRuntime, wantRetryable: false, wantTransientRetry: false}, {name: "boundary_503_items", err: errors.New("processed 503 items before failure"), wantKind: ErrorKindRuntime, wantRetryable: false, wantTransientRetry: false},
		{name: "boundary_port_5040", err: errors.New("listen tcp :5040: address already in use"), wantKind: ErrorKindRuntime, wantRetryable: false, wantTransientRetry: false}, {name: "boundary_529_bytes", err: errors.New("invalid payload length 529 bytes"), wantKind: ErrorKindRuntime, wantRetryable: false, wantTransientRetry: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.err, tc.stderr)
			tbFailIf(t, got.Kind != tc.wantKind, "ClassifyError(%v, %q).Kind = %q, want %q", tc.err, tc.stderr, got.Kind, tc.wantKind)
			tbFailIf(t, got.Retryable != tc.wantRetryable, "ClassifyError(%v, %q).Retryable = %v, want %v", tc.err, tc.stderr, got.Retryable, tc.wantRetryable)
			tbLazyF(t, got.IsTransientRetryable() != tc.wantTransientRetry, "ClassifyError(%v, %q).IsTransientRetryable() = %v, want %v", func() []any { return []any{tc.err, tc.stderr, got.IsTransientRetryable(), tc.wantTransientRetry} })
		})
	}
}

func TestIsModelUnavailableErrorMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		stderr string
		want   bool
	}{
		// Positive: ACP / AGY / CodeBuddy / Qoder / Grok / Trae / Copilot / Kimi / Qwen / Minimax / Custom ACP
		{name: "acp_rpc_32602_unknown_model_id", err: &acpRPCError{prefix: "agy", method: "session/set_model", code: -32602, message: "Unknown model ID: gemini-2.5-old"}, want: true},
		{name: "acp_plain_unknown_model_id", err: errors.New("agy session/set_model error (-32602): Unknown model ID: totally-bogus-model"), want: true},
		{name: "acp_switch_model_failed", err: errors.New(`switch model to "old-v1" failed: model not found`), want: true},
		// Positive: Pi / Dsh / OpenCode
		{name: "pi_set_model_not_found", err: errors.New(`pi set_model "openai/gpt-4-old": Model not found`), want: true},
		{name: "pi_set_model_provider_not_found", err: errors.New(`pi set_model "deadprov/model-x": provider not found`), want: true},
		{name: "dsh_unknown_model", err: errors.New(`dsh model "deepseek-v1": Unknown model`), want: true},
		{name: "opencode_provider_model_not_found", err: errors.New(`create opencode session: ProviderModelNotFoundError: model "old/m1"`), want: true},
		{name: "opencode_switch_model_invalid", err: errors.New(`switch model: invalid model id`), want: true},
		// Positive: Claude (Anthropic API & CLI)
		{name: "claude_not_found_error_json", err: errors.New(`{"type":"error","error":{"type":"not_found_error","message":"model: claude-3-5-sonnet-20240620"}}`), want: true},
		{name: "claude_cli_selected_model_issue", err: errors.New("There's an issue with the selected model (claude-old). It may not exist or you may not have access to it."), want: true},
		// Positive: Codex (OpenAI API & CLI)
		{name: "openai_model_not_found_code", err: errors.New(`{"error":{"code":"model_not_found","message":"The model 'gpt-4-0314' does not exist"}}`), want: true},
		{name: "openai_model_does_not_exist", err: errors.New("The model `gpt-4-0314` does not exist or you do not have access to it."), want: true},
		{name: "model_deprecated", err: errors.New("The model `text-davinci-003` has been deprecated and is no longer available."), want: true},
		{name: "model_retired", err: errors.New("model 'claude-2.1' is retired"), want: true},
		// Positive: Hub preflight / config validation
		{name: "hub_catalog_mismatch", err: errors.New(`model "old-model" is not in agy's available model list [gemini-4-neon-medium]`), want: true},
		{name: "config_invalid_model_id", err: errors.New(`invalid model ID "bad model" (cannot contain whitespace or control characters)`), want: true},
		{name: "stderr_only_unknown_model", err: errors.New("exit status 1"), stderr: "Error: Unknown model ID: legacy-fast", want: true},

		// Negative: must NOT match transient / quota / auth / timeout / cancelled / unrelated runtime errors
		{name: "nil_error", err: nil, want: false},
		{name: "model_overloaded_usage_limit", err: errors.New("The model is overloaded. Please try again later."), want: false},
		{name: "http_429_rate_limit", err: errors.New("HTTP 429 Too Many Requests for model gpt-5.4"), want: false},
		{name: "http_529_overloaded", err: errors.New("HTTP 529 overloaded_error"), want: false},
		{name: "auth_401_unauthorized", err: errors.New("HTTP 401 Unauthorized: invalid api key for model claude-opus"), want: false},
		{name: "transient_503", err: errors.New("HTTP 503 Service Unavailable: model backend temporarily down"), want: false},
		{name: "acp_transient_catalog_error", err: &acpTransientCatalogError{prefix: "agy acp", modelID: "gemini-4-neon-medium", clue: "TLS handshake timeout"}, want: false},
		{name: "timeout", err: context.DeadlineExceeded, want: false},
		{name: "cancelled", err: context.Canceled, want: false},
		{name: "acp_rpc_32602_invalid_session", err: &acpRPCError{prefix: "acp", method: "session/resume", code: -32602, message: "invalid sessionId"}, want: false},
		{name: "acp_rpc_32602_auto_mode_unavailable", err: &acpRPCError{prefix: "agy", method: "session/set_mode", code: -32602, message: "Auto mode is not available: it needs the OS terminal sandbox"}, want: false},
		{name: "unrelated_file_not_found", err: errors.New("open model.json: no such file or directory"), want: false},
		{name: "unrelated_runtime_panic", err: errors.New("nil pointer dereference"), want: false},
		{name: "unrelated_syntax_error", err: errors.New("syntax error in model.go:42"), want: false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsModelUnavailableError(tc.err, tc.stderr); got != tc.want {
				t.Errorf("IsModelUnavailableError(%v, %q) = %v, want %v", tc.err, tc.stderr, got, tc.want)
			}
		})
	}
}
