package desktop

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxRustRPCResponseBytes = 32 * 1024 * 1024
	pbv1Magic               = "PBV1"
	pbv1StatusOK            = 0x00
	pbv1StatusErr           = 0x01
	pbv1MetaLen             = 29
	pbv1FlagEmitConfig      = 0x01
	pbv1FlagIsHEVC          = 0x02
	pbv1FlagAVCCMode        = 0x04
	desktopAuthTokenEnv     = "PEBBLE_DESKTOPD_AUTH_TOKEN"
)

// GenerateDesktopAuthToken generates a cryptographically random 32-byte hex IPC auth token.
func GenerateDesktopAuthToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate pebble-desktopd auth token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// DesktopDaemonArgs returns hardened CLI arguments for launching pebble-desktopd,
// binding the Unix socket strictly to the current parent process PID by default.
func DesktopDaemonArgs(socketPath string) []string {
	return []string{
		"--socket", socketPath,
		"--allowed-peer-pid", strconv.Itoa(os.Getpid()),
	}
}

type RustPingResult struct {
	Pong     bool   `json:"pong"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
}

type RustDisplayInfo struct {
	ID            uint32  `json:"id"`
	IsMain        bool    `json:"is_main"`
	IsAsleep      bool    `json:"is_asleep"`
	PixelWidth    uint32  `json:"pixel_width"`
	PixelHeight   uint32  `json:"pixel_height"`
	LogicalX      float64 `json:"logical_x"`
	LogicalY      float64 `json:"logical_y"`
	LogicalWidth  float64 `json:"logical_width"`
	LogicalHeight float64 `json:"logical_height"`
}

type RustDisplayBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type RustNaluSummary struct {
	NalType      any   `json:"nal_type"`
	RawType      uint8 `json:"raw_type"`
	StartCodeLen int   `json:"start_code_len"`
	Size         int   `json:"size"`
}

type RustFragmentNALURequest struct {
	AnnexB     []byte
	MTU        int
	Epoch      uint16
	Seq        uint32
	PTSUs      uint64
	Width      uint16
	Height     uint16
	LogicalW   uint16
	LogicalH   uint16
	LogicalX   int16
	LogicalY   int16
	EmitConfig bool
	IsHEVC     bool
	AVCCMode   bool
}

type RustFragmentPacket struct {
	Seq           uint32 `json:"seq"`
	MsgType       uint8  `json:"msg_type"`
	Codec         uint8  `json:"codec"`
	Flags         uint8  `json:"flags"`
	NalType       uint8  `json:"nal_type"`
	IsKeyframe    bool   `json:"is_keyframe"`
	FragmentIndex int    `json:"fragment_index"`
	FragmentCount int    `json:"fragment_count"`
	PayloadLen    int    `json:"payload_len"`
	WireB64       string `json:"wire_b64,omitempty"`
	WireBytes     []byte `json:"-"`
}

type RustFragmentNALUResult struct {
	Nalus       []RustNaluSummary    `json:"nalus,omitempty"`
	CodecString string               `json:"codec_string,omitempty"`
	Packets     []RustFragmentPacket `json:"packets"`
}

type RustQoSStepRequest struct {
	SessionID        string   `json:"session_id,omitempty"`
	Reset            bool     `json:"reset,omitempty"`
	Transport        string   `json:"transport,omitempty"`
	RequestedPreset  string   `json:"requested_preset,omitempty"`
	MaxViewportDim   uint32   `json:"max_viewport_dim,omitempty"`
	SourceMaxDim     uint32   `json:"source_max_dim,omitempty"`
	NowMs            uint64   `json:"now_ms"`
	WriteMs          *float64 `json:"write_ms,omitempty"`
	FrameBytes       *uint32  `json:"frame_bytes,omitempty"`
	IsKeyframe       bool     `json:"is_keyframe,omitempty"`
	IdleHeartbeat    bool     `json:"idle_heartbeat,omitempty"`
	RTTMs            *float64 `json:"rtt_ms,omitempty"`
	DecodedFPS       *float64 `json:"decoded_fps,omitempty"`
	DroppedFrames    *uint32  `json:"dropped_frames,omitempty"`
	QueueDepth       *uint32  `json:"queue_depth,omitempty"`
	CongestionSignal bool     `json:"congestion_signal,omitempty"`
	PLIRequested     bool     `json:"pli_requested,omitempty"`
}

type RustQoSStepResult struct {
	Preset            string  `json:"preset"`
	BitrateKbps       uint32  `json:"bitrate_kbps"`
	TargetFPS         uint32  `json:"target_fps"`
	FrameBudgetMs     float64 `json:"frame_budget_ms"`
	BitrateChanged    bool    `json:"bitrate_changed"`
	PresetChanged     bool    `json:"preset_changed"`
	RequestKeyframe   bool    `json:"request_keyframe"`
	EWMAWriteMs       float64 `json:"ewma_write_ms"`
	BudgetUtilization float64 `json:"budget_utilization"`
	FramesTracked     uint64  `json:"frames_tracked"`
}

type RustInjectHIDRequest struct {
	Kind       string             `json:"kind"`
	X          *float64           `json:"x,omitempty"`
	Y          *float64           `json:"y,omitempty"`
	NX         *float64           `json:"nx,omitempty"`
	NY         *float64           `json:"ny,omitempty"`
	Bounds     *RustDisplayBounds `json:"bounds,omitempty"`
	DX         *int32             `json:"dx,omitempty"`
	DY         *int32             `json:"dy,omitempty"`
	Text       string             `json:"text,omitempty"`
	Button     string             `json:"button,omitempty"`
	ClickCount uint32             `json:"click_count,omitempty"`
	KeyCode    *uint16            `json:"key_code,omitempty"`
	Flags      uint64             `json:"flags,omitempty"`
	DryRun     bool               `json:"dry_run"`
}

type RustInjectHIDResult struct {
	Injected  bool   `json:"injected"`
	DryRun    bool   `json:"dry_run"`
	Validated bool   `json:"validated"`
	Kind      string `json:"kind"`
	Platform  string `json:"platform"`
}

type rustRPCRequest struct {
	ID        uint64 `json:"id"`
	AuthToken string `json:"auth_token,omitempty"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
}

type rustRPCResponse struct {
	ID     uint64          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// RustDesktopClient communicates with the pebble-desktopd sidecar over dedicated
// Unix domain socket channels: a control channel for low-latency JSON-RPC
// (InjectHID/QoSStep/ListDisplays/Ping/Shutdown) and a separate binary PBV1
// video channel for zero-Base64 FragmentNALU calls.
type RustDesktopClient struct {
	authToken      string
	authTokenBytes []byte

	controlMu sync.Mutex
	videoMu   sync.Mutex

	// Protected by videoMu: caches the most recent codec string returned by PBV1
	// so steady-state frames avoid allocating a fresh string on every frame.
	lastCodecBytes []byte
	lastCodecStr   string

	connMu        sync.Mutex
	controlConn   net.Conn
	controlReader *bufio.Reader
	videoConn     net.Conn
	videoReader   *bufio.Reader

	nextID atomic.Uint64
	closed atomic.Bool
}

// DialRustDesktop connects to pebble-desktopd using PEBBLE_DESKTOPD_AUTH_TOKEN from the environment.
func DialRustDesktop(ctx context.Context, socketPath string) (*RustDesktopClient, error) {
	return DialRustDesktopWithToken(ctx, socketPath, os.Getenv(desktopAuthTokenEnv))
}

// DialRustDesktopWithToken connects both control and binary video Unix channels to pebble-desktopd.
func DialRustDesktopWithToken(ctx context.Context, socketPath, authToken string) (*RustDesktopClient, error) {
	if socketPath == "" {
		return nil, errors.New("pebble-desktopd socket path is empty")
	}
	var d net.Dialer
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		d.Timeout = 5 * time.Second
	}
	ctrlConn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("dial pebble-desktopd control unix socket %q: %w", socketPath, err)
	}
	vidConn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		_ = ctrlConn.Close()
		return nil, fmt.Errorf("dial pebble-desktopd video unix socket %q: %w", socketPath, err)
	}
	return &RustDesktopClient{
		authToken:      authToken,
		authTokenBytes: []byte(authToken),
		controlConn:    ctrlConn,
		controlReader:  bufio.NewReaderSize(ctrlConn, 64*1024),
		videoConn:      vidConn,
		videoReader:    bufio.NewReaderSize(vidConn, 128*1024),
	}, nil
}

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out)+len(frag) > maxBytes {
			return nil, fmt.Errorf("rpc response exceeds maximum size (%d bytes)", maxBytes)
		}
		if err == nil && len(out) == 0 {
			return frag, nil
		}
		out = append(out, frag...)
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err
	}
}

func (c *RustDesktopClient) interruptControlIO() {
	c.connMu.Lock()
	conn := c.controlConn
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.SetDeadline(time.Now())
	}
}

func (c *RustDesktopClient) interruptVideoIO() {
	c.connMu.Lock()
	conn := c.videoConn
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.SetDeadline(time.Now())
	}
}

func (c *RustDesktopClient) call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed.Load() {
		return errors.New("rust desktop client is closed")
	}

	c.controlMu.Lock()
	defer c.controlMu.Unlock()

	if c.closed.Load() {
		return errors.New("rust desktop client is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	c.connMu.Lock()
	conn := c.controlConn
	reader := c.controlReader
	c.connMu.Unlock()
	if conn == nil || reader == nil {
		return errors.New("rust desktop client is closed")
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	stopCancel := context.AfterFunc(ctx, func() {
		c.interruptControlIO()
	})
	defer func() {
		stopCancel()
		if !c.closed.Load() {
			_ = conn.SetDeadline(time.Time{})
		}
	}()

	reqID := c.nextID.Add(1)
	wireReq, err := json.Marshal(rustRPCRequest{
		ID:        reqID,
		AuthToken: c.authToken,
		Method:    method,
		Params:    params,
	})
	if err != nil {
		return fmt.Errorf("marshal rpc request %s: %w", method, err)
	}
	wireReq = append(wireReq, '\n')
	if _, err := conn.Write(wireReq); err != nil {
		_ = c.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("write rpc request %s: %w", method, err)
	}

	line, err := readBoundedLine(reader, maxRustRPCResponseBytes)
	if err != nil {
		_ = c.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("read rpc response %s: %w", method, err)
	}

	var resp rustRPCResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		_ = c.Close()
		return fmt.Errorf("decode rpc response %s: %w", method, err)
	}
	if resp.ID != reqID {
		_ = c.Close()
		return fmt.Errorf("rpc response id mismatch for %s: got %d, want %d", method, resp.ID, reqID)
	}
	if !resp.OK {
		if resp.Error == "" {
			return fmt.Errorf("pebble-desktopd %s failed", method)
		}
		return fmt.Errorf("pebble-desktopd %s: %s", method, resp.Error)
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			_ = c.Close()
			return fmt.Errorf("decode rpc result %s: %w", method, err)
		}
	}
	return nil
}

func (c *RustDesktopClient) Ping(ctx context.Context) (*RustPingResult, error) {
	var res RustPingResult
	if err := c.call(ctx, "ping", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *RustDesktopClient) ListDisplays(ctx context.Context) ([]RustDisplayInfo, error) {
	var res struct {
		Displays []RustDisplayInfo `json:"displays"`
	}
	if err := c.call(ctx, "list_displays", nil, &res); err != nil {
		return nil, err
	}
	return res.Displays, nil
}

func (c *RustDesktopClient) IdleSeconds(ctx context.Context) (float64, error) {
	var res struct {
		IdleSeconds float64 `json:"idle_seconds"`
	}
	if err := c.call(ctx, "idle_seconds", nil, &res); err != nil {
		return 0, err
	}
	return res.IdleSeconds, nil
}

// FragmentNALU sends raw Annex-B bytes over the dedicated binary PBV1 video connection
// (zero Base64, zero JSON serialization) without blocking control-plane HID or QoS calls.
func (c *RustDesktopClient) FragmentNALU(ctx context.Context, req RustFragmentNALURequest) (*RustFragmentNALUResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.closed.Load() {
		return nil, errors.New("rust desktop client is closed")
	}

	c.videoMu.Lock()
	defer c.videoMu.Unlock()

	if c.closed.Load() {
		return nil, errors.New("rust desktop client is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.connMu.Lock()
	conn := c.videoConn
	reader := c.videoReader
	c.connMu.Unlock()
	if conn == nil || reader == nil {
		return nil, errors.New("rust desktop video channel is closed")
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	stopCancel := context.AfterFunc(ctx, func() {
		c.interruptVideoIO()
	})
	defer func() {
		stopCancel()
		if !c.closed.Load() {
			_ = conn.SetDeadline(time.Time{})
		}
	}()

	tokBytes := c.authTokenBytes
	if tokBytes == nil && c.authToken != "" {
		tokBytes = []byte(c.authToken)
		c.authTokenBytes = tokBytes
	}
	if len(tokBytes) > 0xFFFF {
		return nil, errors.New("auth token exceeds maximum length")
	}
	mtu := req.MTU
	if mtu < 0 {
		mtu = 0
	}
	if mtu > 0xFFFF {
		mtu = 0xFFFF
	}

	var flags byte
	if req.EmitConfig {
		flags |= pbv1FlagEmitConfig
	}
	if req.IsHEVC {
		flags |= pbv1FlagIsHEVC
	}
	if req.AVCCMode {
		flags |= pbv1FlagAVCCMode
	}

	hdrLen := 10 + len(tokBytes) + pbv1MetaLen
	bodyLen := 2 + len(tokBytes) + pbv1MetaLen + len(req.AnnexB)
	var hdrStack [256]byte
	var hdrBuf []byte
	if hdrLen <= len(hdrStack) {
		hdrBuf = hdrStack[:hdrLen]
	} else {
		hdrBuf = make([]byte, hdrLen)
	}
	copy(hdrBuf[0:4], pbv1Magic)
	binary.BigEndian.PutUint32(hdrBuf[4:8], uint32(bodyLen))
	binary.BigEndian.PutUint16(hdrBuf[8:10], uint16(len(tokBytes)))
	copy(hdrBuf[10:10+len(tokBytes)], tokBytes)

	m := hdrBuf[10+len(tokBytes) : hdrLen]
	binary.BigEndian.PutUint32(m[0:4], req.Seq)
	binary.BigEndian.PutUint64(m[4:12], req.PTSUs)
	binary.BigEndian.PutUint16(m[12:14], req.Width)
	binary.BigEndian.PutUint16(m[14:16], req.Height)
	binary.BigEndian.PutUint16(m[16:18], uint16(req.LogicalX))
	binary.BigEndian.PutUint16(m[18:20], uint16(req.LogicalY))
	binary.BigEndian.PutUint16(m[20:22], req.LogicalW)
	binary.BigEndian.PutUint16(m[22:24], req.LogicalH)
	binary.BigEndian.PutUint16(m[24:26], uint16(mtu))
	binary.BigEndian.PutUint16(m[26:28], req.Epoch)
	m[28] = flags

	var writeErr error
	if len(req.AnnexB) == 0 {
		_, writeErr = conn.Write(hdrBuf)
	} else {
		bufs := net.Buffers{hdrBuf, req.AnnexB}
		_, writeErr = bufs.WriteTo(conn)
	}
	if writeErr != nil {
		_ = c.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("write PBV1 request: %w", writeErr)
	}

	var hdr [5]byte
	if _, err := io.ReadFull(reader, hdr[:]); err != nil {
		_ = c.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("read PBV1 response header: %w", err)
	}
	if string(hdr[0:4]) != pbv1Magic {
		_ = c.Close()
		return nil, fmt.Errorf("invalid PBV1 response magic: %q", string(hdr[0:4]))
	}
	if hdr[4] != pbv1StatusOK {
		var errLenBuf [4]byte
		if _, err := io.ReadFull(reader, errLenBuf[:]); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("read PBV1 error length: %w", err)
		}
		errLen := binary.BigEndian.Uint32(errLenBuf[:])
		if errLen > 64*1024 {
			_ = c.Close()
			return nil, fmt.Errorf("PBV1 error message too large: %d", errLen)
		}
		errMsg := make([]byte, errLen)
		if _, err := io.ReadFull(reader, errMsg); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("read PBV1 error message: %w", err)
		}
		return nil, fmt.Errorf("pebble-desktopd fragment_nalu: %s", string(errMsg))
	}

	var csLenBuf [2]byte
	if _, err := io.ReadFull(reader, csLenBuf[:]); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("read PBV1 codec string length: %w", err)
	}
	csLen := int(binary.BigEndian.Uint16(csLenBuf[:]))
	var codecStr string
	if csLen > 0 {
		var csStack [64]byte
		var csBuf []byte
		if csLen <= len(csStack) {
			csBuf = csStack[:csLen]
		} else {
			csBuf = make([]byte, csLen)
		}
		if _, err := io.ReadFull(reader, csBuf); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("read PBV1 codec string: %w", err)
		}
		if len(c.lastCodecBytes) == csLen && bytes.Equal(c.lastCodecBytes, csBuf) {
			codecStr = c.lastCodecStr
		} else {
			codecStr = string(csBuf)
			c.lastCodecBytes = append(c.lastCodecBytes[:0], csBuf...)
			c.lastCodecStr = codecStr
		}
	}

	var countBuf [4]byte
	if _, err := io.ReadFull(reader, countBuf[:]); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("read PBV1 packet count: %w", err)
	}
	pktCount := binary.BigEndian.Uint32(countBuf[:])
	if pktCount > 65535 {
		_ = c.Close()
		return nil, fmt.Errorf("PBV1 packet count exceeds limit: %d", pktCount)
	}

	packets := make([]RustFragmentPacket, 0, pktCount)
	totalRead := 0
	for i := uint32(0); i < pktCount; i++ {
		var lenBuf [4]byte
		if _, err := io.ReadFull(reader, lenBuf[:]); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("read PBV1 packet[%d] length: %w", i, err)
		}
		pktLen := int(binary.BigEndian.Uint32(lenBuf[:]))
		totalRead += pktLen
		if pktLen < V2FrameHeaderLen || totalRead > maxRustRPCResponseBytes {
			_ = c.Close()
			return nil, fmt.Errorf("invalid PBV1 packet[%d] length: %d", i, pktLen)
		}
		raw := make([]byte, pktLen)
		if _, err := io.ReadFull(reader, raw); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("read PBV1 packet[%d] payload: %w", i, err)
		}
		pkt := RustFragmentPacket{
			Seq:        binary.BigEndian.Uint32(raw[16:20]),
			MsgType:    raw[1],
			Codec:      raw[2],
			Flags:      raw[3],
			IsKeyframe: (raw[3] & FlagIDR) != 0,
			PayloadLen: int(binary.BigEndian.Uint32(raw[20:24])),
			WireBytes:  raw,
		}
		packets = append(packets, pkt)
	}

	return &RustFragmentNALUResult{
		CodecString: codecStr,
		Packets:     packets,
	}, nil
}

func (c *RustDesktopClient) QoSStep(ctx context.Context, req RustQoSStepRequest) (*RustQoSStepResult, error) {
	var res RustQoSStepResult
	if err := c.call(ctx, "qos_step", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *RustDesktopClient) InjectHID(ctx context.Context, req RustInjectHIDRequest) (*RustInjectHIDResult, error) {
	var res RustInjectHIDResult
	if err := c.call(ctx, "inject_hid", req, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *RustDesktopClient) Shutdown(ctx context.Context) error {
	return c.call(ctx, "shutdown", nil, nil)
}

// Close closes both underlying Unix sockets immediately without blocking on in-flight calls.
func (c *RustDesktopClient) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	c.connMu.Lock()
	ctrl := c.controlConn
	vid := c.videoConn
	c.controlConn = nil
	c.videoConn = nil
	c.connMu.Unlock()

	var firstErr error
	if ctrl != nil {
		if err := ctrl.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if vid != nil {
		if err := vid.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DecodeVideoPacketV2Wire parses a raw Desktop v2 wire packet encoded according to v2_wire.go.
func DecodeVideoPacketV2Wire(raw []byte) (VideoPacketV2, error) {
	if len(raw) < V2FrameHeaderLen {
		return VideoPacketV2{}, fmt.Errorf("v2 wire packet too short: %d < %d", len(raw), V2FrameHeaderLen)
	}
	if raw[0] != V2WireVersion {
		return VideoPacketV2{}, fmt.Errorf("unexpected v2 wire version: 0x%02x", raw[0])
	}
	payloadLen := binary.BigEndian.Uint32(raw[20:24])
	if uint64(len(raw)-V2FrameHeaderLen) != uint64(payloadLen) {
		return VideoPacketV2{}, fmt.Errorf("v2 wire payload length mismatch: header=%d actual=%d", payloadLen, len(raw)-V2FrameHeaderLen)
	}
	msgType := raw[1]
	payload := append([]byte(nil), raw[V2FrameHeaderLen:]...)
	return VideoPacketV2{
		Kind:     PacketKind(msgType),
		MsgType:  msgType,
		Codec:    raw[2],
		Flags:    raw[3],
		Epoch:    binary.BigEndian.Uint16(raw[4:6]),
		PTSUs:    binary.BigEndian.Uint64(raw[8:16]),
		Seq:      binary.BigEndian.Uint32(raw[16:20]),
		Width:    binary.BigEndian.Uint16(raw[24:26]),
		Height:   binary.BigEndian.Uint16(raw[26:28]),
		LogicalW: binary.BigEndian.Uint16(raw[28:30]),
		LogicalH: binary.BigEndian.Uint16(raw[30:32]),
		LogicalX: int16(binary.BigEndian.Uint16(raw[32:34])),
		LogicalY: int16(binary.BigEndian.Uint16(raw[34:36])),
		Payload:  payload,
	}, nil
}
