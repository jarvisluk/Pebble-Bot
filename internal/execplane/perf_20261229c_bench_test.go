package execplane

import (
	"fmt"
	"testing"
)

func BenchmarkPerf20261229c_RemotePushExternalEventParallel(b *testing.B) {
	exec := NewRemoteNodeExecutor("peer-bench", nil)
	const numStreams = 8
	taskIDs := make([]string, numStreams)
	for i := 0; i < numStreams; i++ {
		tid := fmt.Sprintf("task-stream-%d", i)
		taskIDs[i] = tid
		exec.streams[tid] = newRemoteTurnStream(1, nil, nil)
	}
	evt := RemoteTurnEvent{
		DispatchSeq: 1,
		Type:        RemoteEventChunk,
		Chunk:       "hello world",
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			tid := taskIDs[i&(numStreams-1)]
			exec.PushExternalEvent(tid, evt)
			if i&63 == 0 {
				exec.streams[tid].popAll()
			}
			i++
		}
	})
}
