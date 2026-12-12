package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
)

func makeValidTestTailcatLink(t *testing.T) string {
	t.Helper()
	pk := tailcat.NewPrivateKey()
	pk.Public.RegionID = 1
	return fmt.Sprintf("tailcat://connect/%s?port=%d", pk.Public.Addr(), Port)
}

func TestParseLinkRejectsAndAccepts(t *testing.T) {
	for _, in := range []string{"", "http://connect/tcx?port=1", "tailcat://connect/tcbad?port=3789", "tailcat://connect/x?port=0", "tailcat://other/x?port=1"} {
		if _, _, err := ParseLink(in); err == nil {
			t.Errorf("ParseLink(%q) accepted", in)
		}
	}

	valid := makeValidTestTailcatLink(t)
	addr, port, err := ParseLink(valid)
	if err != nil || addr == "" || port != Port {
		t.Fatalf("ParseLink(%q) = (%q, %d, %v), want valid port %d", valid, addr, port, err, Port)
	}
}

func TestExtractTokenFromLink(t *testing.T) {
	clean, tok := ExtractTokenFromLink("  tailcat://connect/tc123?port=3789#token=abc%2B123  ")
	if clean != "tailcat://connect/tc123?port=3789" || tok != "abc+123" {
		t.Fatalf("got clean=%q tok=%q", clean, tok)
	}
	clean2, tok2 := ExtractTokenFromLink("tailcat://connect/tc123?port=3789")
	if clean2 != "tailcat://connect/tc123?port=3789" || tok2 != "" {
		t.Fatalf("without fragment got clean=%q tok=%q", clean2, tok2)
	}
}

func TestWaitForPingBackoffAndCancel(t *testing.T) {
	var calls atomic.Int32
	wantErr := errors.New("derp unreachable")
	err := waitForPing(context.Background(), 120*time.Millisecond, 40*time.Millisecond, func(context.Context) error {
		calls.Add(1)
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err=%v, want %v", err, wantErr)
	}
	if got := calls.Load(); got < 2 || got > 6 {
		t.Fatalf("expected bounded retry count (2..6) with timer backoff, got %d", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	pinged := make(chan struct{}, 1)
	start := time.Now()
	go func() {
		<-pinged
		cancel()
	}()
	err = waitForPing(ctx, 10*time.Second, 5*time.Second, func(context.Context) error {
		select {
		case pinged <- struct{}{}:
		default:
		}
		return wantErr
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got err=%v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waitForPing took %v to cancel during backoff", elapsed)
	}

	var attempts atomic.Int32
	err = waitForPing(context.Background(), 2*time.Second, 10*time.Millisecond, func(context.Context) error {
		if attempts.Add(1) < 2 {
			return wantErr
		}
		return nil
	})
	if err != nil || attempts.Load() != 2 {
		t.Fatalf("retry success: err=%v attempts=%d", err, attempts.Load())
	}
}

func TestConnectInvalidAndCancelled(t *testing.T) {
	if _, _, err := Connect(context.Background(), "not-a-tailcat-link"); err == nil {
		t.Fatal("expected Connect to reject invalid link")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Connect(ctx, makeValidTestTailcatLink(t)); err == nil {
		t.Fatal("expected Connect with cancelled ctx to fail immediately")
	}
}

func TestServeForwardAndIdentityPersistence(t *testing.T) {
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen backend: %v", err)
	}
	defer backendLn.Close()
	go func() {
		for {
			c, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	frontLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen front: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-ctx.Done()
		_ = frontLn.Close()
	}()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- ServeForward(ctx, frontLn, func(dctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dctx, "tcp", backendLn.Addr().String())
		})
	}()

	conn, err := net.DialTimeout("tcp", frontLn.Addr().String(), 2*time.Second)
	if err != nil {
		cancel()
		t.Fatalf("dial front: %v", err)
	}
	if _, err := conn.Write([]byte("ping-pebble")); err != nil {
		conn.Close()
		cancel()
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("ping-pebble"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		conn.Close()
		cancel()
		t.Fatalf("read: %v", err)
	}
	conn.Close()
	if string(buf) != "ping-pebble" {
		t.Fatalf("echo = %q, want ping-pebble", string(buf))
	}

	cancel()
	select {
	case err := <-serveDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ServeForward returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeForward did not stop after cancel")
	}

	dir := t.TempDir()
	idPath := filepath.Join(dir, "sub", "identity.json")
	id1, err := loadIdentity(idPath)
	if err != nil || id1 == nil || id1.Private.IsZero() {
		t.Fatalf("loadIdentity(new) = (%v, %v)", id1, err)
	}
	if err := saveIdentity(idPath, id1); err != nil {
		t.Fatalf("saveIdentity: %v", err)
	}
	info, err := os.Stat(idPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("identity file perm = %v err = %v, want 0600", info.Mode().Perm(), err)
	}
	id2, err := loadIdentity(idPath)
	if err != nil || !id2.Private.Equal(id1.Private) {
		t.Fatalf("reload mismatch: err=%v", err)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"not":"valid"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadIdentity(badPath); err == nil {
		t.Fatal("expected loadIdentity to reject corrupt identity")
	}
}

func TestTunnelLookupEnv(t *testing.T) {
	t.Setenv("PEBBLE_TEST_PRIMARY", "")
	t.Setenv("PEBBLE_TEST_FALLBACK", " fallback-val ")
	if got := tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"); got != "fallback-val" {
		t.Fatalf("got %q, want fallback-val", got)
	}
	t.Setenv("PEBBLE_TEST_PRIMARY", " primary-val ")
	if got := tunnelLookupEnv("PEBBLE_TEST_PRIMARY", "PEBBLE_TEST_FALLBACK"); got != "primary-val" {
		t.Fatalf("got %q, want primary-val", got)
	}
}
