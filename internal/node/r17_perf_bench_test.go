package node

import (
	"testing"
)

func BenchmarkR17BroadcastProjectSyncNotifyEncode_Before(b *testing.B) {
	payload := ProjectSyncNotifyPayload{
		ProjectID:   "pebble",
		Source:      "node",
		SourceNodeID: "mac-mini",
		UpdatedRefs: []string{"refs/pebble/mac-mini/main", "refs/pebble/mac-mini/feat/perf"},
		Timestamp:   1797600000,
	}
	const numNodes = 8
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Legacy path marshaled the WS frame separately for each target node.
		for n := 0; n < numNodes; n++ {
			raw, err := marshalWSFrame(FrameProjectSyncNotify, payload)
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkR17BroadcastProjectSyncNotifyEncode_After(b *testing.B) {
	payload := ProjectSyncNotifyPayload{
		ProjectID:   "pebble",
		Source:      "node",
		SourceNodeID: "mac-mini",
		UpdatedRefs: []string{"refs/pebble/mac-mini/main", "refs/pebble/mac-mini/feat/perf"},
		Timestamp:   1797600000,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Optimized path marshals once and fans out the same pre-encoded bytes to all 8 nodes.
		raw, err := marshalWSFrame(FrameProjectSyncNotify, payload)
		if err != nil || len(raw) == 0 {
			b.Fatal(err)
		}
	}
}
