package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func BenchmarkEventlogReadOnlyPoolConcurrent(b *testing.B) {
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	log, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer log.Close()

	const total = 200
	ids := make([]EventID, total)
	for i := 0; i < total; i++ {
		ev, err := log.AppendLocal(ctx, "stream-bench", "msg", []byte(fmt.Sprintf(`{"n":%d,"text":"bench"}`, i)))
		if err != nil {
			b.Fatal(err)
		}
		ids[i] = ev.ID
	}

	ro := log.reader()
	beforeClosed := ro.Stats().MaxIdleClosed
	var seq atomic.Int64

	b.SetParallelism(4)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := int(seq.Add(1)) % total
			var payload []byte
			if err := ro.QueryRow(`SELECT payload FROM events WHERE event_id = ? LIMIT 1`, ids[n][:]).Scan(&payload); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.StopTimer()
	afterClosed := ro.Stats().MaxIdleClosed
	b.ReportMetric(float64(afterClosed-beforeClosed), "idle_closed")
}

func BenchmarkEventlogReadOnlyPoolBursty(b *testing.B) {
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	log, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer log.Close()

	const total = 200
	ids := make([]EventID, total)
	for i := 0; i < total; i++ {
		ev, err := log.AppendLocal(ctx, "stream-bench", "msg", []byte(fmt.Sprintf(`{"n":%d,"text":"bench"}`, i)))
		if err != nil {
			b.Fatal(err)
		}
		ids[i] = ev.ID
	}

	ro := log.reader()
	beforeClosed := ro.Stats().MaxIdleClosed
	const wave = 4

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		wg.Add(wave)
		for w := 0; w < wave; w++ {
			id := ids[(i*wave+w)%total]
			go func() {
				defer wg.Done()
				var payload []byte
				if err := ro.QueryRow(`SELECT payload FROM events WHERE event_id = ? LIMIT 1`, id[:]).Scan(&payload); err != nil {
					b.Error(err)
				}
			}()
		}
		wg.Wait()
	}
	b.StopTimer()
	afterClosed := ro.Stats().MaxIdleClosed
	b.ReportMetric(float64(afterClosed-beforeClosed), "idle_closed")
}
