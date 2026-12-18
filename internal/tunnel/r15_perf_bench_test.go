package tunnel

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type r15DiscardConn struct{}

func (r15DiscardConn) Read([]byte) (int, error)         { return 0, net.ErrClosed }
func (r15DiscardConn) Write(b []byte) (int, error)      { return len(b), nil }
func (r15DiscardConn) Close() error                     { return nil }
func (r15DiscardConn) LocalAddr() net.Addr              { return &net.UDPAddr{} }
func (r15DiscardConn) RemoteAddr() net.Addr             { return &net.UDPAddr{} }
func (r15DiscardConn) SetDeadline(time.Time) error      { return nil }
func (r15DiscardConn) SetReadDeadline(time.Time) error  { return nil }
func (r15DiscardConn) SetWriteDeadline(time.Time) error { return nil }

func r15ObserveResponseBefore(t *AdaptiveTransport, resp *http.Response) {
	if resp == nil {
		return
	}
	if strings.TrimSpace(resp.Header.Get(HeaderPebbleH2C)) == "1" {
		t.h2cState.CompareAndSwap(h2cStateUnknown, h2cStateEnabled)
	}
	if t.allowDirect {
		if link := strings.TrimSpace(resp.Header.Get(HeaderPebbleDirectMesh)); link != "" {
			t.maybeUpgradeDirectMesh(link)
		}
	}
}

func BenchmarkR15_ObserveResponse_Before(b *testing.B) {
	tr := NewAdaptiveTransport(nil, AdaptiveTransportOptions{AllowDirectMeshUpgrade: true})
	defer tr.Close()
	tr.h2cState.Store(h2cStateEnabled)
	hdr := "mesh://peer/127.0.0.1:4433"
	tr.directUpgraded.Store(true)
	tr.directRawHeader.Store(&hdr)
	resp := &http.Response{Header: make(http.Header)}
	resp.Header.Set(HeaderPebbleH2C, "1")
	resp.Header.Set(HeaderPebbleDirectMesh, hdr)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r15ObserveResponseBefore(tr, resp)
	}
}

func BenchmarkR15_ObserveResponse_After(b *testing.B) {
	tr := NewAdaptiveTransport(nil, AdaptiveTransportOptions{AllowDirectMeshUpgrade: true})
	defer tr.Close()
	tr.h2cState.Store(h2cStateEnabled)
	hdr := "mesh://peer/127.0.0.1:4433"
	tr.directUpgraded.Store(true)
	tr.directRawHeader.Store(&hdr)
	resp := &http.Response{Header: make(http.Header)}
	resp.Header.Set(HeaderPebbleH2C, "1")
	resp.Header.Set(HeaderPebbleDirectMesh, hdr)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr.observeResponse(resp)
	}
}

func BenchmarkR15_TailcatServerSend_Before(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &tailcatServerUnderlay{
		ctx:    ctx,
		cancel: cancel,
		flows:  map[string]*tailcatServerFlow{"in-1": {conn: r15DiscardConn{}}},
	}
	addr := mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-1"}
	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if u.ctx.Err() != nil {
				b.Fatal("closed")
			}
			u.mu.RLock()
			flow := u.flows[addr.Key]
			u.mu.RUnlock()
			flow.writeMu.Lock()
			_, _ = flow.conn.Write(payload)
			flow.writeMu.Unlock()
		}
	})
}

func BenchmarkR15_TailcatServerSend_After(b *testing.B) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &tailcatServerUnderlay{
		ctx:    ctx,
		cancel: cancel,
		flows:  map[string]*tailcatServerFlow{"in-1": {conn: r15DiscardConn{}}},
	}
	u.publishFlowsLocked()
	addr := mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-1"}
	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := u.Send(nil, addr, payload); err != nil {
				b.Fatal(err)
			}
		}
	})
}
