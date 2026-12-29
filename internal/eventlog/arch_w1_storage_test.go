package eventlog

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestArchW1Storage_ConcurrentAppendGroupCommit(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Open(filepath.Join(t.TempDir(), "eventlog.db"), priv)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	ctx := context.Background()
	const workers = 10
	const perWorker = 20
	var wg sync.WaitGroup
	idsCh := make(chan [32]byte, workers*perWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				ev, aErr := l.AppendLocal(ctx, fmt.Sprintf("msg:bot-%d", id), "msg.appended", []byte(fmt.Sprintf(`{"w":%d,"i":%d}`, id, i)))
				if aErr != nil {
					t.Errorf("AppendLocal w=%d i=%d: %v", id, i, aErr)
					return
				}
				idsCh <- ev.ID
			}
		}(w)
	}
	wg.Wait()
	close(idsCh)

	if err := l.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	cnt, err := l.CountEvents(ctx)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if cnt != workers*perWorker {
		t.Fatalf("expected %d events, got %d", workers*perWorker, cnt)
	}
	for id := range idsCh {
		_, ok, gErr := l.GetEvent(ctx, id)
		if gErr != nil || !ok {
			t.Fatalf("expected committed event %x to be readable: ok=%v err=%v", id[:4], ok, gErr)
		}
	}
}

func TestArchW1Storage_GroupCommitErrorIsolation(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	l, err := Open(filepath.Join(t.TempDir(), "eventlog.db"), priv, WithClockMaxDrift(5*time.Second), WithClockNowFunc(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	_, remotePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	remotePub := remotePriv.Public().(ed25519.PublicKey)
	var remotePeer [32]byte
	copy(remotePeer[:], remotePub)

	goodEv, err := signEventWithPeer(remotePriv, remotePeer, "s:good", HLC{PhysicalMs: now.UnixMilli(), Logical: 1, Peer: remotePeer}, "k", []byte("ok"))
	if err != nil {
		t.Fatal(err)
	}
	badEv, err := signEventWithPeer(remotePriv, remotePeer, "s:bad", HLC{PhysicalMs: now.Add(time.Hour).UnixMilli(), Logical: 1, Peer: remotePeer}, "k", []byte("future"))
	if err != nil {
		t.Fatal(err)
	}

	batch := []*appendGCItem{
		{ev: goodEv, observeClock: true, done: make(chan struct{})},
		{ev: badEv, observeClock: true, done: make(chan struct{})},
	}
	l.appendGC.runAsLeader(batch)

	if batch[0].err != nil || !batch[0].inserted {
		t.Fatalf("expected good event to succeed, got inserted=%v err=%v", batch[0].inserted, batch[0].err)
	}
	if batch[1].err == nil || batch[1].inserted {
		t.Fatalf("expected drifted event to fail, got inserted=%v err=%v", batch[1].inserted, batch[1].err)
	}
}

func BenchmarkArchW1_Storage_EventLogSingleTx(b *testing.B) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	l, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()
	ctx := context.Background()
	payload := []byte(`{"ok":true,"kind":"bench"}`)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			hlc := l.clock.Now()
			ev, err := signEventWithPeer(l.privKey, l.peerID, "sys:bench", hlc, "sys.bench", payload)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := l.insertEventDirect(ctx, ev, false); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkArchW1_Storage_EventLogGroupCommit(b *testing.B) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		b.Fatal(err)
	}
	l, err := Open(filepath.Join(b.TempDir(), "eventlog.db"), priv)
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()
	ctx := context.Background()
	payload := []byte(`{"ok":true,"kind":"bench"}`)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := l.AppendLocal(ctx, "sys:bench", "sys.bench", payload); err != nil {
				b.Fatal(err)
			}
		}
	})
}
