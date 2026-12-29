package push

import (
	"testing"
	"time"
)

type benchTypedToolUse struct {
	BotID string `json:"botId"`
	Tool  string `json:"tool"`
}

func (p benchTypedToolUse) PushToolUse() (string, string) { return p.BotID, p.Tool }

type benchTypedBotStatus struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Color  string `json:"color"`
	Busy   bool   `json:"busy"`
	Queued int    `json:"queued"`
}

func (s benchTypedBotStatus) PushBotStatus() (string, string, string, string, string, bool, bool, bool, int) {
	return s.ID, s.Name, s.Avatar, s.Color, "", s.Busy, false, false, s.Queued
}

func BenchmarkArchW1_TypedEvent_PushToolUse_Map(b *testing.B) {
	mgr := &Manager{
		botNames:           map[string]string{"alpha": "Alpha"},
		botRuns:            map[string]*botRunState{"alpha": {BotID: "alpha", BotName: "Alpha", Busy: true, MainBusy: true, LastPushAt: time.Now()}},
		activeApprovalBots: map[string]bool{"alpha": true},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.handleToolUse("alpha", map[string]any{"botId": "alpha", "tool": "read_file"})
	}
}

func BenchmarkArchW1_TypedEvent_PushToolUse_Typed(b *testing.B) {
	mgr := &Manager{
		botNames:           map[string]string{"alpha": "Alpha"},
		botRuns:            map[string]*botRunState{"alpha": {BotID: "alpha", BotName: "Alpha", Busy: true, MainBusy: true, LastPushAt: time.Now()}},
		activeApprovalBots: map[string]bool{"alpha": true},
	}
	ev := benchTypedToolUse{BotID: "alpha", Tool: "read_file"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.handleToolUse("alpha", ev)
	}
}

func BenchmarkArchW1_TypedEvent_PushBotStatus_Map(b *testing.B) {
	mgr := &Manager{
		botNames:    map[string]string{"alpha": "Alpha"},
		botProfiles: map[string]BotProfile{},
		botRuns:     map[string]*botRunState{"alpha": {BotID: "alpha", BotName: "Alpha", Busy: true, MainBusy: true, LastPushAt: time.Now()}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.handleBotStatus("alpha", map[string]any{"id": "alpha", "name": "Alpha", "avatar": "pebble-1", "color": "#d9774b", "busy": true, "queued": 0})
	}
}

func BenchmarkArchW1_TypedEvent_PushBotStatus_Typed(b *testing.B) {
	mgr := &Manager{
		botNames:    map[string]string{"alpha": "Alpha"},
		botProfiles: map[string]BotProfile{},
		botRuns:     map[string]*botRunState{"alpha": {BotID: "alpha", BotName: "Alpha", Busy: true, MainBusy: true, LastPushAt: time.Now()}},
	}
	ev := benchTypedBotStatus{ID: "alpha", Name: "Alpha", Avatar: "pebble-1", Color: "#d9774b", Busy: true, Queued: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mgr.handleBotStatus("alpha", ev)
	}
}
