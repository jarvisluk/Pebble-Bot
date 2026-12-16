package desktop

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func locateOrBuildDesktopDaemon(t *testing.T) string {
	t.Helper()
	if envBin := os.Getenv("PEBBLE_DESKTOPD_BIN"); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin
		}
		t.Fatalf("PEBBLE_DESKTOPD_BIN=%q does not exist", envBin)
	}

	rustDir, err := filepath.Abs(filepath.Join("..", "..", "rust"))
	if err != nil {
		t.Fatalf("resolve rust dir: %v", err)
	}
	cargoBin := "cargo"
	if home, err := os.UserHomeDir(); err == nil {
		cand := filepath.Join(home, ".cargo", "bin", "cargo")
		if _, err := os.Stat(cand); err == nil {
			cargoBin = cand
		}
	}
	targetDir := "/tmp/pebble-target-desktop"
	cmd := exec.Command(cargoBin, "build", "-p", "pebble-desktop", "--release", "--bin", "pebble-desktopd")
	cmd.Dir = rustDir
	cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+targetDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cargo build pebble-desktopd failed: %v\n%s", err, string(out))
	}
	bin := filepath.Join(targetDir, "release", "pebble-desktopd")
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("built binary missing at %s: %v", bin, err)
	}
	return bin
}

func startDesktopDaemon(t *testing.T, ctx context.Context, bin, sockPath string) (*exec.Cmd, <-chan error, *lockedBuffer) {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, "--socket", sockPath)
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start pebble-desktopd: %v", err)
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-waitCh:
			t.Fatalf("pebble-desktopd exited prematurely before socket ready: err=%v stderr=%s", err, stderr.String())
		default:
		}
		conn, err := net.DialTimeout("unix", sockPath, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return cmd, waitCh, stderr
		}
		time.Sleep(15 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	<-waitCh
	t.Fatalf("timed out waiting for unix socket %s (stderr=%s)", sockPath, stderr.String())
	return nil, nil, nil
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "pebble-rb-*")
	if err != nil {
		t.Fatalf("create short temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestRustBridge(t *testing.T) {
	bin := locateOrBuildDesktopDaemon(t)
	tmpDir := shortTempDir(t)
	sockPath := filepath.Join(tmpDir, "run", "d.sock")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd, waitCh, stderr := startDesktopDaemon(t, ctx, bin, sockPath)
	cleanedUp := false
	defer func() {
		if !cleanedUp && cmd.Process != nil {
			_ = cmd.Process.Kill()
			<-waitCh
		}
	}()

	// Verify 0700 parent dir and 0600 socket permissions
	if st, err := os.Stat(filepath.Dir(sockPath)); err != nil {
		t.Fatalf("stat socket parent dir: %v", err)
	} else if perm := st.Mode().Perm(); perm != 0o700 {
		t.Fatalf("expected socket parent dir perm 0700, got %04o", perm)
	}
	if st, err := os.Stat(sockPath); err != nil {
		t.Fatalf("stat socket: %v", err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected socket perm 0600, got %04o", perm)
	}

	client, err := DialRustDesktop(ctx, sockPath)
	if err != nil {
		t.Fatalf("DialRustDesktop: %v (stderr=%s)", err, stderr.String())
	}
	defer client.Close()

	// 1. Ping
	pingRes, err := client.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if !pingRes.Pong {
		t.Fatalf("expected pong=true, got %+v", pingRes)
	}
	if runtime.GOOS == "darwin" && pingRes.Platform != "macos" {
		t.Fatalf("expected platform=macos on darwin, got %q", pingRes.Platform)
	}
	t.Logf("Ping ok: version=%s platform=%s", pingRes.Version, pingRes.Platform)

	// 2. ListDisplays
	displays, err := client.ListDisplays(ctx)
	if err != nil {
		t.Fatalf("ListDisplays: %v", err)
	}
	for _, d := range displays {
		if d.ID == 0 || d.PixelWidth == 0 || d.PixelHeight == 0 || d.LogicalWidth <= 0 || d.LogicalHeight <= 0 {
			t.Fatalf("invalid display entry: %+v", d)
		}
	}
	t.Logf("ListDisplays ok: count=%d", len(displays))

	// 3. IdleSeconds
	idleSecs, err := client.IdleSeconds(ctx)
	if err != nil {
		t.Fatalf("IdleSeconds: %v", err)
	}
	if math.IsNaN(idleSecs) || math.IsInf(idleSecs, 0) || idleSecs < 0 {
		t.Fatalf("invalid idle seconds: %v", idleSecs)
	}
	t.Logf("IdleSeconds ok: %.3fs", idleSecs)

	// 4. QoSStep (congestion backoff + PLI cooldown)
	writeSlow := 900.0
	q1, err := client.QoSStep(ctx, RustQoSStepRequest{
		Reset:           true,
		Transport:       "wan",
		RequestedPreset: "auto",
		MaxViewportDim:  1920,
		NowMs:           1_000,
		PLIRequested:    true,
	})
	if err != nil {
		t.Fatalf("QoSStep init: %v", err)
	}
	if !q1.RequestKeyframe || q1.BitrateKbps != 8000 {
		t.Fatalf("unexpected initial QoS state: %+v", q1)
	}
	q2, err := client.QoSStep(ctx, RustQoSStepRequest{
		NowMs:        2_600,
		WriteMs:      &writeSlow,
		PLIRequested: true,
	})
	if err != nil {
		t.Fatalf("QoSStep congestion: %v", err)
	}
	if !q2.BitrateChanged || q2.BitrateKbps != 4000 {
		t.Fatalf("expected severe backoff to 4000 kbps, got %+v", q2)
	}
	if q2.RequestKeyframe {
		t.Fatalf("expected PLI to be suppressed during cooldown, got %+v", q2)
	}

	// 5. InjectHID dry-run validation
	x, y := 240.0, 180.0
	hidRes, err := client.InjectHID(ctx, RustInjectHIDRequest{
		Kind:   "mouse_move",
		X:      &x,
		Y:      &y,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("InjectHID dry_run: %v", err)
	}
	if !hidRes.DryRun || !hidRes.Validated || hidRes.Injected {
		t.Fatalf("unexpected dry_run HID result: %+v", hidRes)
	}

	// 6. FragmentNALU + Byte-for-Byte Wire Parity against Go's v2_wire.go
	sps := []byte{0x67, 0x64, 0x00, 0x28, 0xAC}
	pps := []byte{0x68, 0xCE, 0x38, 0x80}
	idr := make([]byte, 120)
	idr[0] = 0x65
	for i := 1; i < len(idr); i++ {
		idr[i] = byte((i*7 + 3) & 0xFF)
	}
	nonIDR := make([]byte, 24)
	nonIDR[0] = 0x41
	for i := 1; i < len(nonIDR); i++ {
		nonIDR[i] = byte(0xA0 + i)
	}

	var annexB bytes.Buffer
	annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
	annexB.Write(sps)
	annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
	annexB.Write(pps)
	annexB.Write([]byte{0x00, 0x00, 0x00, 0x01})
	annexB.Write(idr)
	annexB.Write([]byte{0x00, 0x00, 0x01})
	annexB.Write(nonIDR)

	const (
		mtu      = 86
		epoch    = uint16(9)
		baseSeq  = uint32(42)
		ptsUs    = uint64(1734321000123456)
		width    = uint16(2560)
		height   = uint16(1440)
		logicalW = uint16(1280)
		logicalH = uint16(720)
		logicalX = int16(-120)
		logicalY = int16(45)
	)

	fragRes, err := client.FragmentNALU(ctx, RustFragmentNALURequest{
		AnnexB:     annexB.Bytes(),
		MTU:        mtu,
		Epoch:      epoch,
		Seq:        baseSeq,
		PTSUs:      ptsUs,
		Width:      width,
		Height:     height,
		LogicalW:   logicalW,
		LogicalH:   logicalH,
		LogicalX:   logicalX,
		LogicalY:   logicalY,
		EmitConfig: true,
	})
	if err != nil {
		t.Fatalf("FragmentNALU: %v", err)
	}

	if len(fragRes.Nalus) != 4 {
		t.Fatalf("expected 4 parsed NALUs, got %d", len(fragRes.Nalus))
	}
	if len(fragRes.Packets) != 5 {
		t.Fatalf("expected 5 wire packets, got %d", len(fragRes.Packets))
	}

	goAVCC, goCodecStr, err := BuildAVCCConfig(sps, pps)
	if err != nil {
		t.Fatalf("Go BuildAVCCConfig: %v", err)
	}
	if fragRes.CodecString != goCodecStr {
		t.Fatalf("codec string mismatch: rust=%q go=%q", fragRes.CodecString, goCodecStr)
	}
	goCfgPkt, err := EncodeVideoPacketV2Wire(VideoPacketV2{
		Kind:     PacketCodecConfig,
		MsgType:  V2MsgCodecConfig,
		Codec:    CodecWireH264,
		Flags:    FlagConfigIncluded,
		Epoch:    epoch,
		Seq:      baseSeq,
		PTSUs:    ptsUs,
		Width:    width,
		Height:   height,
		LogicalW: logicalW,
		LogicalH: logicalH,
		LogicalX: logicalX,
		LogicalY: logicalY,
		Config: &CodecConfigV2{
			Codec:       "h264",
			CodecString: goCodecStr,
			Description: goAVCC,
			ParamSets:   [][]byte{sps, pps},
		},
	}, epoch, H264Meta{})
	if err != nil {
		t.Fatalf("Go EncodeVideoPacketV2Wire(config): %v", err)
	}
	if !bytes.Equal(fragRes.Packets[0].WireBytes, goCfgPkt) {
		t.Fatalf("CodecConfig wire mismatch:\nrust=%x\ngo  =%x", fragRes.Packets[0].WireBytes, goCfgPkt)
	}

	var reassembledIDR []byte
	for i, pkt := range fragRes.Packets {
		decoded, err := DecodeVideoPacketV2Wire(pkt.WireBytes)
		if err != nil {
			t.Fatalf("DecodeVideoPacketV2Wire[%d]: %v", i, err)
		}
		goReencoded, err := EncodeVideoPacketV2Wire(decoded, decoded.Epoch, H264Meta{})
		if err != nil {
			t.Fatalf("EncodeVideoPacketV2Wire[%d]: %v", i, err)
		}
		if !bytes.Equal(pkt.WireBytes, goReencoded) {
			t.Fatalf("packet %d wire parity mismatch:\nrust=%x\ngo  =%x", i, pkt.WireBytes, goReencoded)
		}
		if decoded.Epoch != epoch || decoded.Seq != baseSeq+uint32(i) || decoded.PTSUs != ptsUs {
			t.Fatalf("packet %d header fields mismatch: %+v", i, decoded)
		}
		if decoded.Width != width || decoded.Height != height || decoded.LogicalW != logicalW || decoded.LogicalH != logicalH || decoded.LogicalX != logicalX || decoded.LogicalY != logicalY {
			t.Fatalf("packet %d geometry mismatch: %+v", i, decoded)
		}
		if i >= 1 && i <= 3 {
			if len(pkt.WireBytes) > mtu {
				t.Fatalf("IDR fragment %d exceeded MTU: %d > %d", i, len(pkt.WireBytes), mtu)
			}
			if decoded.Flags != FlagIDR {
				t.Fatalf("IDR fragment %d expected FlagIDR, got 0x%02x", i, decoded.Flags)
			}
			reassembledIDR = append(reassembledIDR, decoded.Payload...)
		}
	}
	if !bytes.Equal(reassembledIDR, idr) {
		t.Fatalf("reassembled IDR payload mismatch: got %d bytes, want %d bytes", len(reassembledIDR), len(idr))
	}
	nonIDRDecoded, err := DecodeVideoPacketV2Wire(fragRes.Packets[4].WireBytes)
	if err != nil {
		t.Fatalf("decode non-IDR packet: %v", err)
	}
	if !bytes.Equal(nonIDRDecoded.Payload, nonIDR) {
		t.Fatalf("non-IDR payload mismatch")
	}

	// 7. Clean Shutdown: verify RPC succeeds, daemon exits 0, and socket file is unlinked
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-waitCh:
		cleanedUp = true
		if err != nil {
			t.Fatalf("pebble-desktopd exited with error after shutdown: %v (stderr=%s)", err, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for pebble-desktopd to exit after Shutdown")
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket %s to be unlinked on shutdown, stat err=%v", sockPath, err)
	}
}

func TestRustBridgeConcurrentAndProtocolSafety(t *testing.T) {
	bin := locateOrBuildDesktopDaemon(t)
	tmpDir := shortTempDir(t)
	sockPath := filepath.Join(tmpDir, "c.sock")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd, waitCh, stderr := startDesktopDaemon(t, ctx, bin, sockPath)
	cleanedUp := false
	defer func() {
		if !cleanedUp && cmd.Process != nil {
			_ = cmd.Process.Kill()
			<-waitCh
		}
	}()

	client, err := DialRustDesktop(ctx, sockPath)
	if err != nil {
		t.Fatalf("DialRustDesktop: %v (stderr=%s)", err, stderr.String())
	}
	defer client.Close()

	// Concurrent RPCs across goroutines under -race
	var wg sync.WaitGroup
	errCh := make(chan error, 24)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 3; i++ {
				if _, err := client.Ping(ctx); err != nil {
					errCh <- err
					return
				}
				if _, err := client.IdleSeconds(ctx); err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent RPC error: %v", err)
	}

	// Verify ID-mismatch closes the client so a desynchronized stream is never reused
	c1, c2 := net.Pipe()
	badClient := &RustDesktopClient{
		conn:   c1,
		reader: bufio.NewReader(c1),
	}
	go func() {
		defer c2.Close()
		r := bufio.NewReader(c2)
		_, _ = r.ReadBytes('\n')
		// Reply with wrong ID (999 instead of 1)
		_, _ = c2.Write([]byte(`{"id":999,"ok":true,"result":{"pong":true}}` + "\n"))
	}()
	if _, err := badClient.Ping(ctx); err == nil {
		t.Fatalf("expected error on response ID mismatch")
	}
	if _, err := badClient.Ping(ctx); err == nil {
		t.Fatalf("expected closed client to reject subsequent calls after desync")
	}

	// Verify Close() unblocks an in-flight blocked RPC immediately
	b1, b2 := net.Pipe()
	defer b2.Close()
	blockedClient := &RustDesktopClient{
		conn:   b1,
		reader: bufio.NewReader(b1),
	}
	go func() {
		buf := make([]byte, 256)
		_, _ = b2.Read(buf) // read request, intentionally never reply
	}()
	doneCh := make(chan error, 1)
	go func() {
		_, err := blockedClient.Ping(ctx)
		doneCh <- err
	}()
	time.Sleep(30 * time.Millisecond)
	_ = blockedClient.Close()
	select {
	case err := <-doneCh:
		if err == nil {
			t.Fatalf("expected error when Close interrupts in-flight RPC")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Close() failed to unblock in-flight RPC")
	}

	// Clean shutdown of daemon
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-waitCh:
		cleanedUp = true
		if err != nil {
			t.Fatalf("daemon exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for daemon exit")
	}
}
