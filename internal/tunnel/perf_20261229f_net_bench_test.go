package tunnel

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func perf20261229fSampleMeshLink(t testing.TB) string {
	t.Helper()
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return FormatMeshLinkWithOptions(id.PeerID, "192.168.1.20:4433", mesh.PeerLinkOptions{ExtraAddrs: []string{"10.0.0.20:4433"}})
}

func BenchmarkPerf20261229f_RecordDirectSuccess(b *testing.B) {
	link := perf20261229fSampleMeshLink(b)
	tr := NewAdaptiveTransport(func(context.Context) (net.Conn, error) {
		return nil, errors.New("unused")
	}, AdaptiveTransportOptions{AllowDirectMeshUpgrade: true})
	defer tr.Close()
	tr.directLink = link
	tr.directDial = func(context.Context) (net.Conn, error) { return nil, nil }
	tr.directState.Store(&adaptiveDirectState{dial: tr.directDial, link: link})
	tr.directUpgraded.Store(true)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.recordDirectSuccess(link)
	}
}

func BenchmarkPerf20261229f_MaybeUpgradeDirectMeshCooldown(b *testing.B) {
	rawLink := perf20261229fSampleMeshLink(b)
	sanitized := sanitizeDirectMeshLink(rawLink)
	now := time.Now()
	tr := NewAdaptiveTransport(func(context.Context) (net.Conn, error) {
		return nil, errors.New("unused")
	}, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
		Now:                    func() time.Time { return now },
	})
	defer tr.Close()
	tr.lastDirectRawHeader = rawLink
	tr.lastFailLink = sanitized
	tr.lastFailUntil = now.Add(time.Minute)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.maybeUpgradeDirectMesh(rawLink)
	}
}

func TestPerf20261229f_PostCloseProbeDoesNotRecordBackoff(t *testing.T) {
	rawLink := perf20261229fSampleMeshLink(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var connectCalls atomic.Int32
	tr := NewAdaptiveTransport(func(context.Context) (net.Conn, error) {
		return nil, errors.New("unused")
	}, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
		DirectMeshConnect: func(ctx context.Context, _ string) (func(context.Context) (net.Conn, error), func() error, error) {
			if connectCalls.Add(1) == 1 {
				close(started)
			}
			<-release
			return nil, nil, context.Canceled
		},
	})
	tr.maybeUpgradeDirectMesh(rawLink)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for probe start")
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr.mu.Lock()
		probing := tr.probingLink
		tr.mu.Unlock()
		if probing == "" {
			break
		}
		time.Sleep(5 * time.Millisecond) // archcheck:allow
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.directBackoffLevel != 0 || tr.lastFailLink != "" {
		t.Fatalf("expected no backoff recorded after close, got level=%d failLink=%q", tr.directBackoffLevel, tr.lastFailLink)
	}
}

func TestPerf20261229f_RecordDirectSuccessClearsFailureFlag(t *testing.T) {
	link := perf20261229fSampleMeshLink(t)
	tr := NewAdaptiveTransport(func(context.Context) (net.Conn, error) {
		return nil, errors.New("unused")
	}, AdaptiveTransportOptions{
		AllowDirectMeshUpgrade: true,
		DirectFailureThreshold: 3,
	})
	defer tr.Close()
	tr.directLink = link
	tr.directDial = func(context.Context) (net.Conn, error) { return nil, nil }
	tr.directState.Store(&adaptiveDirectState{dial: tr.directDial, link: link})
	tr.directUpgraded.Store(true)

	if demoted := tr.recordDirectFailure(link, errors.New("timeout")); demoted {
		t.Fatal("did not expect demotion on first failure")
	}
	tr.recordDirectSuccess(link)
	tr.mu.Lock()
	fails, backoff := tr.directFailCount, tr.directBackoffLevel
	tr.mu.Unlock()
	if fails != 0 || backoff != 0 {
		t.Fatalf("expected failure state cleared, got fails=%d backoff=%d", fails, backoff)
	}
}
