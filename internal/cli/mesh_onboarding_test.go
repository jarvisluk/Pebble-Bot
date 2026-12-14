package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestCLIInitCreatesMeshIdentityAndConfig(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := runInitMain(context.Background(), []string{"--dir", dir, "--name", "Test Box", "--tier", "primary", "--json"}, dir, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pebble init failed (%d): %s", code, stderr.String())
	}
	var out struct {
		OK           bool   `json:"ok"`
		PeerID       string `json:"peerId"`
		MeshID       string `json:"meshId"`
		DeviceName   string `json:"deviceName"`
		PriorityTier string `json:"priorityTier"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("decode init json: %v (%s)", err, stdout.String())
	}
	if !out.OK || out.PeerID == "" || out.MeshID == "" || out.DeviceName != "Test Box" || out.PriorityTier != "primary" {
		t.Fatalf("unexpected init output: %+v", out)
	}
}
