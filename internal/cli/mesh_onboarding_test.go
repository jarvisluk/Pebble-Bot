package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestCLIInitCreatesMeshIdentityAndConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := runInitMain(context.Background(), []string{"--dir", dir, "--name", "Test Box", "--tier", "primary", "--json"}, dir, &stdout, &stderr); code != 0 {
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
	tbFailIf(t, !out.OK || out.PeerID == "" || out.MeshID == "" || out.DeviceName != "Test Box" || out.PriorityTier != "primary", "unexpected init output: %+v", out)
}
