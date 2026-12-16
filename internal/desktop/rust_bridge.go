package desktop

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const maxRustRPCResponseBytes = 32 * 1024 * 1024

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
	WireB64       string `json:"wire_b64"`
	WireBytes     []byte `json:"-"`
}

type RustFragmentNALUResult struct {
	Nalus       []RustNaluSummary    `json:"nalus"`
	CodecString string               `json:"codec_string,omitempty"`
	Packets     []RustFragmentPacket `json:"packets"`
}

type RustQoSStepRequest struct {
	Reset            bool     `json:"reset,omitempty"`
	Transport        string   `json:"transport,omitempty"`
	RequestedPreset  string   `json:"requested_preset,omitempty"`
	MaxViewportDim   uint32   `json:"max_viewport_dim,omitempty"`
	NowMs            uint64   `json:"now_ms"`
	WriteMs          *float64 `json:"write_ms,omitempty"`
	FrameBytes       *uint32  `json:"frame_bytes,omitempty"`
	IsKeyframe       bool     `json:"is_keyframe,omitempty"`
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
	Kind       string   `json:"kind"`
	X          *float64 `json:"x,omitempty"`
	Y          *float64 `json:"y,omitempty"`
	Button     string   `json:"button,omitempty"`
	ClickCount uint32   `json:"click_count,omitempty"`
	KeyCode    *uint16  `json:"key_code,omitempty"`
	Flags      uint64   `json:"flags,omitempty"`
	DryRun     bool     `json:"dry_run"`
}

type RustInjectHIDResult struct {
	Injected  bool   `json:"injected"`
	DryRun    bool   `json:"dry_run"`
	Validated bool   `json:"validated"`
	Kind      string `json:"kind"`
	Platform  string `json:"platform"`
}

type rustRPCRequest struct {
	ID     uint64 `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type rustRPCResponse struct {
	ID     uint64          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// RustDesktopClient communicates with the pebble-desktopd sidecar over a Unix domain socket
// using newline-delimited JSON-RPC.
type RustDesktopClient struct {
	callMu sync.Mutex
	connMu sync.Mutex
	conn   net.Conn
	reader *bufio.Reader
	nextID atomic.Uint64
	closed atomic.Bool
}

func DialRustDesktop(ctx context.Context, socketPath string) (*RustDesktopClient, error) {
	if socketPath == "" {
		return nil, errors.New("pebble-desktopd socket path is empty")
	}
	var d net.Dialer
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		d.Timeout = 5 * time.Second
	}
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("dial pebble-desktopd unix socket %q: %w", socketPath, err)
	}
	return &RustDesktopClient{
		conn:   conn,
		reader: bufio.NewReaderSize(conn, 64*1024),
	}, nil
}

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out)+len(frag) > maxBytes {
			return nil, fmt.Errorf("rpc response exceeds maximum size (%d bytes)", maxBytes)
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

func (c *RustDesktopClient) interruptIO() {
	c.connMu.Lock()
	conn := c.conn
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

	c.callMu.Lock()
	defer c.callMu.Unlock()

	if c.closed.Load() {
		return errors.New("rust desktop client is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	c.connMu.Lock()
	conn := c.conn
	c.connMu.Unlock()
	if conn == nil {
		return errors.New("rust desktop client is closed")
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	stopCancel := context.AfterFunc(ctx, func() {
		c.interruptIO()
	})
	defer func() {
		stopCancel()
		if !c.closed.Load() {
			_ = conn.SetDeadline(time.Time{})
		}
	}()

	reqID := c.nextID.Add(1)
	wireReq, err := json.Marshal(rustRPCRequest{
		ID:     reqID,
		Method: method,
		Params: params,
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

	line, err := readBoundedLine(c.reader, maxRustRPCResponseBytes)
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

func (c *RustDesktopClient) FragmentNALU(ctx context.Context, req RustFragmentNALURequest) (*RustFragmentNALUResult, error) {
	params := map[string]any{
		"annex_b_b64": base64.StdEncoding.EncodeToString(req.AnnexB),
		"mtu":         req.MTU,
		"epoch":       req.Epoch,
		"seq":         req.Seq,
		"pts_us":      req.PTSUs,
		"width":       req.Width,
		"height":      req.Height,
		"logical_w":   req.LogicalW,
		"logical_h":   req.LogicalH,
		"logical_x":   req.LogicalX,
		"logical_y":   req.LogicalY,
		"emit_config": req.EmitConfig,
	}
	var res RustFragmentNALUResult
	if err := c.call(ctx, "fragment_nalu", params, &res); err != nil {
		return nil, err
	}
	for i := range res.Packets {
		raw, err := base64.StdEncoding.DecodeString(res.Packets[i].WireB64)
		if err != nil {
			return nil, fmt.Errorf("decode wire_b64 for packet %d: %w", i, err)
		}
		res.Packets[i].WireBytes = raw
	}
	return &res, nil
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

// Close closes the underlying Unix socket immediately without blocking on in-flight calls.
func (c *RustDesktopClient) Close() error {
	if !c.closed.CompareAndSwap(false, true) {
		return nil
	}
	c.connMu.Lock()
	conn := c.conn
	c.conn = nil
	c.connMu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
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
