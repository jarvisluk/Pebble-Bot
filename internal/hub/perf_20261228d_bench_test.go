package hub

import (
	"bytes"
	"testing"
)

func TestPerf20261228d_EncodeLiveUsageSSEFrameParity(t *testing.T) {
	cases := []struct {
		name  string
		epoch string
		evt   Event
	}{
		{
			name:  "value_full",
			epoch: "ep-usage",
			evt: Event{
				Seq:   101,
				Type:  "live_usage",
				BotID: "bot-a",
				Payload: liveUsagePayload{
					BotID:               "bot-a",
					TurnID:              "turn-9",
					SessionID:           "sess-42",
					Turn:                3,
					ContextTokens:       18432,
					ContextWindowTokens: 200000,
				},
			},
		},
		{
			name:  "value_minimal_omitempty",
			epoch: "ep-usage",
			evt: Event{
				Seq:   102,
				Type:  "live_usage",
				BotID: "bot-b",
				Payload: liveUsagePayload{
					BotID:         "bot-b",
					ContextTokens: 512,
				},
			},
		},
		{
			name:  "pointer_full",
			epoch: "ep-usage",
			evt: Event{
				Seq:   103,
				Type:  "live_usage",
				BotID: "bot-a",
				Payload: &liveUsagePayload{
					BotID:               "bot-a",
					TurnID:              "turn-10",
					SessionID:           "sess-42",
					Turn:                4,
					ContextTokens:       20480,
					ContextWindowTokens: 200000,
				},
			},
		},
		{
			name:  "pointer_nil",
			epoch: "ep-usage",
			evt: Event{
				Seq:     104,
				Type:    "live_usage",
				BotID:   "bot-a",
				Payload: (*liveUsagePayload)(nil),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EncodeSSEFrameWithEpoch(tc.epoch, tc.evt)
			if err != nil {
				t.Fatalf("EncodeSSEFrameWithEpoch: %v", err)
			}
			want, err := encodeSSEFrameWithID(FormatSSEEventID(tc.epoch, tc.evt.Seq), tc.evt)
			if err != nil {
				t.Fatalf("encodeSSEFrameWithID: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("mismatch:\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

func TestPerf20261228d_ValidateCardTextReasonParity(t *testing.T) {
	cases := []struct {
		name       string
		val        string
		strictData bool
		wantErr    bool
	}{
		{"plain_clean", "Deployment finished at 12:30 UTC (latency=42ms).", false, false},
		{"safe_md_link", "See [docs](https://example.com/a=1&b=2) for details.", false, false},
		{"bad_md_link_js", "Click [here](javascript:alert(1)) now.", false, true},
		{"bad_md_link_js_ws", "Click [here]( \tJava\nScript:alert(1))", false, true},
		{"bad_md_link_vbs", "Click [here](vbscript:msgbox(1))", false, true},
		{"bad_md_link_data_mime", "Click [here](data:text/html,<script>x</script>)", false, true},
		{"bad_md_link_data_comma", "Click [here](data:,hello)", false, true},
		{"bad_md_link_data_semi", "Click [here](data:;base64,SGVsbG8=)", false, true},
		{"data_non_strict_ok", "data:notamime", false, false},
		{"data_strict_bad", "data:notamime", true, true},
		{"data_mime_non_strict_bad", "data:text/html;base64,SGVsbG8=", false, true},
		{"html_href_bad", `<a href="javascript:alert(1)">x</a>`, false, true},
		{"html_src_bad", `<img SRC = 'data:image/svg+xml,<svg/>'>`, false, true},
		{"html_href_unquoted_bad", `<a href=javascript:void(0)>x</a>`, false, true},
		{"html_href_safe", `<a href="https://example.com/ok">x</a>`, false, false},
		{"word_boundary_myhref_safe", `myhref="javascript:alert(1)"`, false, false},
		{"word_boundary_underscore_safe", `data_href=javascript:alert(1)`, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason := validateCardTextReason(tc.val, 0, tc.strictData)
			if gotErr := reason != ""; gotErr != tc.wantErr {
				t.Fatalf("validateCardTextReason(%q, strict=%v) = %q, wantErr=%v", tc.val, tc.strictData, reason, tc.wantErr)
			}
		})
	}
}

func BenchmarkPerf20261228d_EncodeLiveUsageSSEFrame(b *testing.B) {
	evt := Event{
		Seq:   420,
		Type:  "live_usage",
		BotID: "bot-alpha",
		Payload: liveUsagePayload{
			BotID:               "bot-alpha",
			TurnID:              "turn-12",
			SessionID:           "sess-99",
			Turn:                5,
			ContextTokens:       42100,
			ContextWindowTokens: 200000,
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := EncodeSSEFrameWithEpoch("epbench", evt); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf20261228d_ValidateCardText_WithLinksAndAttrs(b *testing.B) {
	val := `Deployment complete at 12:30 UTC (p95=42ms). See [runbook](https://example.com/docs?env=prod) and <a href="https://status.example.com/ok">status</a> for details.`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if r := validateCardTextReason(val, 2000, false); r != "" {
			b.Fatal(r)
		}
	}
}
