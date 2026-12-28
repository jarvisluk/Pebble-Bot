package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"net"
	"net/http"
	"testing"
)

type benchNoopConn struct {
	net.Conn
}

func (benchNoopConn) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkR20261229aTailcatServerSend(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &tailcatServerUnderlay{
		ctx:    ctx,
		cancel: cancel,
		flows:  make(map[string]*tailcatServerFlow),
	}
	flow := &tailcatServerFlow{conn: benchNoopConn{}}
	u.flows["in-1"] = flow
	u.publishFlowsLocked()
	addr := mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-1"}
	payload := make([]byte, 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := u.Send(ctx, addr, payload); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR20261229aAdaptiveTransportIsUpgrade(b *testing.B) {
	req, _ := http.NewRequest(http.MethodGet, "http://pebble.local/api/sync/manifest", nil)
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Accept", "application/json")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if isUpgradeHTTPRequest(req) {
			b.Fatal("unexpected upgrade")
		}
	}
}
