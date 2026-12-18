package push

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"testing"
)

func TestR14EncodeAPNSPayloadParity(t *testing.T) {
	badge := 3
	cases := []struct {
		name    string
		payload APNSPayload
	}{
		{
			name: "alert",
			payload: APNSPayload{
				APS: APSBody{
					Alert: &APSAlert{
						Title:    "Pebble <Bot>",
						Subtitle: "Build & Test",
						Body:     "Line 1\n\"Quoted\"\tOK\u2028sep",
					},
					Badge:             &badge,
					Sound:             "default",
					InterruptionLevel: "active",
					MutableContent:    1,
					ThreadID:          "bot-alpha",
				},
				DeepLink:  "pebble://chat/bot-alpha",
				BotID:     "bot-alpha",
				BotName:   "Alpha",
				BotAvatar: "sparkles",
				BotColor:  "#2563EB",
				Target:    "chat",
				Kind:      "reply",
			},
		},
		{
			name: "live_activity",
			payload: APNSPayload{
				APS: APSBody{
					Event:          "update",
					Timestamp:      1730000000,
					DismissalDate:  1730003600,
					AttributesType: "PebbleTaskAttributes",
					Attributes: &LiveActivityAttributes{
						Kind:   "task",
						BotID:  "bot-alpha",
						Target: "chat",
					},
					ContentState: &LiveActivityContentState{
						Phase:           "running",
						StatusText:      "Running tests...",
						StepCount:       4,
						StartedAt:       1730000000.5,
						Summary:         "Auditing hot paths",
						ActiveTaskCount: 2,
						QueuedCount:     1,
						RecentTools:     []string{"read_file", "run_checks"},
						BotID:           "bot-alpha",
						BotName:         "Alpha",
						Bots: []LiveActivityBotItem{
							{
								BotID:       "bot-alpha",
								BotName:     "Alpha",
								Phase:       "running",
								StatusText:  "Running tests...",
								StartedAt:   1730000000.5,
								RecentTools: []string{"run_checks"},
							},
						},
						TotalActiveBots: 1,
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc, got, err := encodePushJSONPooled(tc.payload)
			if err != nil {
				t.Fatalf("encodePushJSONPooled error: %v", err)
			}
			gotCopy := append([]byte(nil), got...)
			releasePushJSONEncoder(enc)

			want, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatalf("json.Marshal error: %v", err)
			}
			if !bytes.Equal(gotCopy, want) {
				t.Fatalf("wire mismatch:\ngot:  %s\nwant: %s", gotCopy, want)
			}
		})
	}
}

func BenchmarkR14EncodeAPNSPayloadAlert(b *testing.B) {
	badge := 3
	payload := APNSPayload{
		APS: APSBody{
			Alert: &APSAlert{
				Title:    "Pebble Bot",
				Subtitle: "Build Finished",
				Body:     "All 42 unit tests passed on main.",
			},
			Badge:             &badge,
			Sound:             "default",
			InterruptionLevel: "active",
			MutableContent:    1,
			ThreadID:          "bot-alpha",
		},
		DeepLink:  "pebble://chat/bot-alpha",
		BotID:     "bot-alpha",
		BotName:   "Alpha",
		BotAvatar: "sparkles",
		BotColor:  "#2563EB",
		Target:    "chat",
		Kind:      "reply",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		enc, body, err := encodePushJSONPooled(payload)
		if err != nil || len(body) == 0 {
			b.Fatal(err)
		}
		releasePushJSONEncoder(enc)
	}
}

func BenchmarkR14EncodeAPNSPayloadLiveActivity(b *testing.B) {
	payload := APNSPayload{
		APS: APSBody{
			Event:          "update",
			Timestamp:      1730000000,
			AttributesType: "PebbleTaskAttributes",
			ContentState: &LiveActivityContentState{
				Phase:           "running",
				StatusText:      "Running tests...",
				StepCount:       4,
				StartedAt:       1730000000.5,
				Summary:         "Auditing hot paths",
				ActiveTaskCount: 2,
				QueuedCount:     1,
				RecentTools:     []string{"read_file", "run_checks"},
				BotID:           "bot-alpha",
				BotName:         "Alpha",
				Bots: []LiveActivityBotItem{
					{
						BotID:       "bot-alpha",
						BotName:     "Alpha",
						Phase:       "running",
						StatusText:  "Running tests...",
						StartedAt:   1730000000.5,
						RecentTools: []string{"run_checks"},
					},
				},
				TotalActiveBots: 1,
			},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		enc, body, err := encodePushJSONPooled(payload)
		if err != nil || len(body) == 0 {
			b.Fatal(err)
		}
		releasePushJSONEncoder(enc)
	}
}

func BenchmarkR14SignES256JWT(b *testing.B) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tok, err := signES256JWT(key, "KEY1234567", "TEAM123456", 1730000000)
		if err != nil || len(tok) == 0 {
			b.Fatal(err)
		}
	}
}
