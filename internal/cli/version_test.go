package cli

import (
	"bot-hub/internal/protocol"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestWriteVersion(t *testing.T) {
	var buf bytes.Buffer
	tbMustf(t, writeVersionInfo(&buf, false, "0.2.0-rc.1", "", "", protocol.CurrentProtocol), "writeVersion plain: %v")
	if got := strings.TrimSpace(buf.String()); got != "pebble 0.2.0-rc.1" {
		t.Fatalf("plain without metadata = %q, want %q", got, "pebble 0.2.0-rc.1")
	}
	buf.Reset()
	tbMustf(t, writeVersionInfo(&buf, false, "0.2.0-rc.1", "abc1234", "2026-11-26T00:00:00Z", protocol.CurrentProtocol), "writeVersion plain with metadata: %v")
	wantPlain := "pebble 0.2.0-rc.1 (abc1234, built 2026-11-26T00:00:00Z)"
	if got := strings.TrimSpace(buf.String()); got != wantPlain {
		t.Fatalf("plain with metadata = %q, want %q", got, wantPlain)
	}
	buf.Reset()
	tbMustf(t, writeVersionInfo(&buf, true, "0.2.0-rc.1", "abc1234", "2026-11-26T00:00:00Z", protocol.CurrentProtocol), "writeVersion json: %v")
	var payload struct {
		Version         string `json:"version"`
		Commit          string `json:"commit"`
		BuildDate       string `json:"buildDate"`
		ProtocolVersion int    `json:"protocolVersion"`
	}
	tbMustf(t, json.Unmarshal(buf.Bytes(), &payload), "unmarshal json: %v")
	tbFailIf(t, payload.Version != "0.2.0-rc.1" || payload.Commit != "abc1234" || payload.BuildDate != "2026-11-26T00:00:00Z" || payload.ProtocolVersion != protocol.CurrentProtocol, "unexpected json payload: %+v", payload)
}
