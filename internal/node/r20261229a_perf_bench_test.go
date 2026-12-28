package node

import (
	"bot-hub/internal/harness"
	"bytes"
	"encoding/json"
	"testing"
)

func TestR20261229aProjectSyncNotifyMarshalParity(t *testing.T) {
	autoPush := true
	autoFetch := false
	shadowWIP := true
	shadowUntracked := false
	p := ProjectSyncNotifyPayload{
		ProjectID:          "proj-pebble-bot",
		SourceNodeID:       "node-macbook-pro",
		Source:             "push",
		RefNamespace:       "refs/pebble/nodes",
		RelayMode:          "hub",
		RelayURL:           "https://relay.pebble.example/git?a=1&b=2",
		CredEnvVar:         "PEBBLE_GIT_TOKEN",
		AutoPush:           &autoPush,
		AutoFetch:          &autoFetch,
		IntervalSec:        30,
		ShadowWIP:          &shadowWIP,
		ShadowWIPUntracked: &shadowUntracked,
		AutoFastForward:    "ff-only",
		ExpectedRoot:       "0123456789abcdef0123456789abcdef01234567",
		UpdatedRefs:        []string{"refs/heads/main", "refs/heads/perf/20261229a-network"},
		Timestamp:          1798470427,
	}
	want, err := json.Marshal(wsWireFrame{Type: FrameProjectSyncNotify, Payload: p})
	if err != nil {
		t.Fatal(err)
	}
	dirty := []byte("DIRTY-PREFIX-SHOULD-NOT-LEAK")
	got, err := marshalWSFrameTo(dirty, FrameProjectSyncNotify, p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("ProjectSyncNotifyPayload mismatch:\ngot:  %s\nwant: %s", got, want)
	}
	gotPtr, err := marshalWSFrameTo(dirty, FrameProjectSyncNotify, &p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPtr, want) {
		t.Fatalf("*ProjectSyncNotifyPayload mismatch:\ngot:  %s\nwant: %s", gotPtr, want)
	}
}

func BenchmarkR20261229aMarshalProjectSyncNotify(b *testing.B) {
	autoPush := true
	autoFetch := true
	p := ProjectSyncNotifyPayload{
		ProjectID:       "proj-pebble-bot",
		SourceNodeID:    "node-macbook-pro",
		Source:          "push",
		RefNamespace:    "refs/pebble/nodes",
		RelayMode:       "hub",
		RelayURL:        "https://relay.pebble.example/git",
		CredEnvVar:      "PEBBLE_GIT_TOKEN",
		AutoPush:        &autoPush,
		AutoFetch:       &autoFetch,
		IntervalSec:     30,
		AutoFastForward: "ff-only",
		ExpectedRoot:    "0123456789abcdef0123456789abcdef01234567",
		UpdatedRefs:     []string{"refs/heads/main", "refs/heads/perf/20261229a-network"},
		Timestamp:       1798470427,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := marshalWSFrame(FrameProjectSyncNotify, p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR20261229aMarshalProjectSyncNotifyPooled(b *testing.B) {
	autoPush := true
	autoFetch := true
	p := ProjectSyncNotifyPayload{
		ProjectID:       "proj-pebble-bot",
		SourceNodeID:    "node-macbook-pro",
		Source:          "push",
		RefNamespace:    "refs/pebble/nodes",
		RelayMode:       "hub",
		RelayURL:        "https://relay.pebble.example/git",
		CredEnvVar:      "PEBBLE_GIT_TOKEN",
		AutoPush:        &autoPush,
		AutoFetch:       &autoFetch,
		IntervalSec:     30,
		AutoFastForward: "ff-only",
		ExpectedRoot:    "0123456789abcdef0123456789abcdef01234567",
		UpdatedRefs:     []string{"refs/heads/main", "refs/heads/perf/20261229a-network"},
		Timestamp:       1798470427,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bp := wsFrameBufPool.Get().(*[]byte)
		raw, err := marshalWSFrameTo(*bp, FrameProjectSyncNotify, p)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
		if cap(raw) <= wsFrameBufMaxCap {
			*bp = raw[:0]
			wsFrameBufPool.Put(bp)
		}
	}
}

func BenchmarkR20261229aEncodeAndWrapPromptResp(b *testing.B) {
	resp := AgentApprovalResponse{
		RequestID: "req-approval-42",
		TaskID:    "task-agent-99",
		Response: harness.PermissionResponse{
			Decision: "allow",
			Reason:   "approved by user",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		raw, err := encodeWSFrame(FrameAgentApprovalResp, resp)
		if err != nil {
			b.Fatal(err)
		}
		wire, err := marshalRawWSFrame(raw)
		if err != nil || len(wire) == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkR20261229aEncodeOncePromptResp(b *testing.B) {
	resp := AgentApprovalResponse{
		RequestID: "req-approval-42",
		TaskID:    "task-agent-99",
		Response: harness.PermissionResponse{
			Decision: "allow",
			Reason:   "approved by user",
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		wire, err := marshalWSFrame(FrameAgentApprovalResp, resp)
		if err != nil || len(wire) == 0 {
			b.Fatal(err)
		}
	}
}
