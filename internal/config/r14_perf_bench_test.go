package config

import (
	"testing"
)

func BenchmarkR14_ExpandEnv_NoRefs(b *testing.B) {
	inputs := []string{
		"https://api.example.com/v1/chat/completions",
		"gpt-5-codex",
		"/Users/zippy/workspaces/assistant",
		"127.0.0.1:3789",
		"",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := inputs[i%len(inputs)]
		if ExpandEnv(s) != s {
			b.Fatalf("unexpected change for %q", s)
		}
	}
}

func BenchmarkR14_ExpandEnv_WithRefs(b *testing.B) {
	b.Setenv("R14_HOST", "api.pebble.local")
	b.Setenv("R14_PORT", "8443")
	const in = "https://${R14_HOST}:${R14_PORT}/v1"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ExpandEnv(in); got != "https://api.pebble.local:8443/v1" {
			b.Fatalf("unexpected %q", got)
		}
	}
}

func BenchmarkR14_NormalizeCustomHarnesses(b *testing.B) {
	input := []CustomHarnessConfig{
		{
			ID:      "my-custom-1",
			Label:   "Custom 1",
			Command: "/usr/local/bin/my-agent",
			Args:    []string{"--mode", "acp"},
			Env: map[string]string{
				"API_KEY":      "${MY_KEY}",
				"CUSTOM_MODEL": "gpt-5",
				"EXTRA_HEADER": "x-test",
			},
		},
		{
			ID:      "my-custom-2",
			Label:   "Custom 2",
			Command: "/usr/local/bin/my-agent-2",
			Args:    []string{"serve"},
			Env: map[string]string{
				"ANTHROPIC_API_KEY": "${ANT_KEY}",
			},
		},
	}
	reserved := map[string]bool{"opencode": true, "claude": true, "codex": true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := NormalizeCustomHarnesses(input, reserved)
		if err != nil || len(out) != 2 {
			b.Fatalf("err=%v len=%d", err, len(out))
		}
	}
}

func TestR14_ExpandEnv_ExactParity(t *testing.T) {
	t.Setenv("FOO", "bar")
	t.Setenv("NUM_1", "42")
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"plain string without dollar", "plain string without dollar"},
		{"$FOO ${foo} ${} ${FOO-bar} ${FOO", "$FOO ${foo} ${} ${FOO-bar} ${FOO"},
		{"${FOO}", "bar"},
		{"pre-${FOO}-mid-${NUM_1}-post", "pre-bar-mid-42-post"},
		{"${FOO}${NUM_1}", "bar42"},
		{"${UNSET_VAR_XYZ}", ""},
		{"${bad${FOO}}", "${badbar}"},
		{"$${FOO}", "$bar"},
		{"${A_B_C_9}", ""},
	}
	for _, tc := range cases {
		if got := ExpandEnv(tc.in); got != tc.want {
			t.Errorf("ExpandEnv(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
