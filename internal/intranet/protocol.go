package intranet

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

const ActionDial, ActionDiscover, ErrCodeIntranetDisabled, ErrCodePortBlocked, ErrCodePortUnreachable, ErrCodePortInUse, ErrCodeInvalidPort, ErrCodePeerRevoked, ErrCodePeerUntrusted, ErrCodePeerOffline, streamHandshakeTimeout, localDialTimeout = "dial", "discover", "peer_intranet_disabled", "intranet_port_blocked", "intranet_port_unreachable", "port_in_use", "invalid_port", "device_revoked", "peer_untrusted", "peer_offline", 5 * time.Second, 2500 * time.Millisecond

type pooledHandshakeReader struct {
	br *bufio.Reader
	lr io.LimitedReader
}

func (p *pooledHandshakeReader) reset(r io.Reader) {
	p.lr.R = nil
	p.lr.N = 0
	p.br.Reset(r)
}

func (p *pooledHandshakeReader) resetLimited(r io.Reader, n int64) {
	p.lr.R = r
	p.lr.N = n
	p.br.Reset(&p.lr)
}

func (p *pooledHandshakeReader) release() {
	p.lr.R = nil
	p.lr.N = 0
	p.br.Reset(nil)
	handshakeReaderPool.Put(p)
}

func readHandshakeLine(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		head := make([]byte, len(line))
		copy(head, line)
		var rest []byte
		rest, err = br.ReadBytes('\n')
		if err == nil {
			line = append(head, rest...)
		}
	}
	return line, err
}

var (
	handshakeReaderPool = sync.Pool{New: func() any {
		return &pooledHandshakeReader{br: bufio.NewReaderSize(nil, 4096)}
	}}
	streamRespEncPool   = sync.Pool{New: func() any {
		var s streamRespEncoder
		s.buf.Grow(256)
		s.enc = json.NewEncoder(&s.buf)
		return &s
	}}
	discoverReqLine     = []byte("{\"action\":\"discover\"}\n")
	streamRespOKLine    = []byte("{\"ok\":true}\n")
)

type streamRespEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

type IntranetError struct {
	Code, Message string
}

func (e *IntranetError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

type StreamRequest struct {
	Action string `json:"action"`
	Port   int    `json:"port,omitempty"`
}
type StreamResponse struct {
	OK       bool                `json:"ok"`
	Code     string              `json:"code,omitempty"`
	Error    string              `json:"error,omitempty"`
	Services []DiscoveredService `json:"services,omitempty"`
}

func IsValidPort(port int) bool { return port >= 1 && port <= 65535 }
func DialLocalLoopback(ctx context.Context, port int) (net.Conn, error) {
	if !IsValidPort(port) {
		return nil, &IntranetError{Code: ErrCodeInvalidPort, Message: "invalid port number"}
	}
	d, portStr := net.Dialer{Timeout: localDialTimeout}, strconv.Itoa(port)
	var firstErr error
	for _, host := range []string{"127.0.0.1", "::1"} {
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, portStr))
		if err != nil {
			zzSet(firstErr == nil, &firstErr, err)
			continue
		}
		if ta, ok := c.RemoteAddr().(*net.TCPAddr); !ok || !ta.IP.IsLoopback() {
			_ = c.Close()
			return nil, &IntranetError{Code: ErrCodePortBlocked, Message: "non-loopback target rejected"}
		}
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
		return c, nil
	}
	zzSet(firstErr == nil, &firstErr, errors.New("connection refused"))
	return nil, &IntranetError{Code: ErrCodePortUnreachable, Message: fmt.Sprintf("local port %d is unreachable: %v", port, firstErr)}
}

type MeshServerOptions struct {
	AllowAccess   func() bool
	IsRevoked     func(mesh.PeerID) bool
	IsPeerTrusted func(mesh.PeerID) bool
	IsPortDenied  func(port int) bool
	Discover      func(ctx context.Context) []DiscoveredService
}
type MeshServer struct {
	opts    MeshServerOptions
	mu      sync.Mutex
	node    *mesh.Node
	active  map[uint64]io.Closer
	nextSeq uint64
}

func NewMeshServer(opts MeshServerOptions) *MeshServer {
	return &MeshServer{opts: opts, active: make(map[uint64]io.Closer)}
}
func (s *MeshServer) Attach(node *mesh.Node) {
	if s == nil || node == nil {
		return
	}
	s.mu.Lock()
	prev := s.node
	s.node = node
	s.mu.Unlock()
	if prev != nil && prev != node {
		prev.HandleStream(mesh.StreamPortProxy, nil)
	}
	node.HandleStream(mesh.StreamPortProxy, s.HandleStream)
}
func (s *MeshServer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	n := s.node
	s.node = nil
	closers := make([]io.Closer, 0, len(s.active))
	for id, c := range s.active {
		closers = append(closers, c)
		delete(s.active, id)
	}
	s.mu.Unlock()
	if n != nil {
		n.HandleStream(mesh.StreamPortProxy, nil)
	}
	for _, c := range closers {
		_ = c.Close()
	}
}
func (s *MeshServer) DisconnectAllPeers() {
	if s == nil {
		return
	}
	s.mu.Lock()
	closers := make([]io.Closer, 0, len(s.active))
	for id, c := range s.active {
		closers = append(closers, c)
		delete(s.active, id)
	}
	s.mu.Unlock()
	for _, c := range closers {
		_ = c.Close()
	}
}
func (s *MeshServer) HandleStream(ctx context.Context, peer mesh.PeerID, stream io.ReadWriteCloser) {
	defer func() { _ = stream.Close() }()
	if s.opts.IsRevoked != nil && s.opts.IsRevoked(peer) {
		_ = writeStreamResp(stream, StreamResponse{OK: false, Code: ErrCodePeerRevoked, Error: "mesh peer is revoked"})
		return
	}
	if s.opts.IsPeerTrusted != nil && !s.opts.IsPeerTrusted(peer) {
		_ = writeStreamResp(stream, StreamResponse{OK: false, Code: ErrCodePeerUntrusted, Error: "mesh peer is not paired or trusted"})
		return
	}
	if s.opts.AllowAccess != nil && !s.opts.AllowAccess() {
		_ = writeStreamResp(stream, StreamResponse{OK: false, Code: ErrCodeIntranetDisabled, Error: "peer web service access is disabled on this device"})
		return
	}
	if d, ok := stream.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = d.SetReadDeadline(time.Now().Add(streamHandshakeTimeout))
	}
	pr := handshakeReaderPool.Get().(*pooledHandshakeReader)
	pr.resetLimited(stream, 4096)
	br := pr.br
	brReturned := false
	releaseBR := func() {
		if !brReturned {
			brReturned = true
			pr.release()
		}
	}
	defer releaseBR()
	line, err := readHandshakeLine(br)
	if err != nil {
		return
	}
	if d, ok := stream.(interface{ SetReadDeadline(time.Time) error }); ok {
		_ = d.SetReadDeadline(time.Time{})
	}
	var req StreamRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeStreamResp(stream, StreamResponse{OK: false, Code: "invalid_request", Error: "malformed stream request"})
		return
	}
	switch req.Action {
	case ActionDiscover:
		var list []DiscoveredService
		if s.opts.Discover != nil {
			dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			list = s.opts.Discover(dctx)
			cancel()
		}
		_ = writeStreamResp(stream, StreamResponse{OK: true, Services: list})
		return
	case ActionDial:
		if !IsValidPort(req.Port) {
			_ = writeStreamResp(stream, StreamResponse{OK: false, Code: ErrCodeInvalidPort, Error: "invalid port number"})
			return
		}
		if s.opts.IsPortDenied != nil && s.opts.IsPortDenied(req.Port) {
			_ = writeStreamResp(stream, StreamResponse{OK: false, Code: ErrCodePortBlocked, Error: "requested port is blocked by host policy"})
			return
		}
		dctx, cancel := context.WithTimeout(ctx, localDialTimeout)
		upstream, derr := DialLocalLoopback(dctx, req.Port)
		cancel()
		if derr != nil {
			code := ErrCodePortUnreachable
			var ie *IntranetError
			if errors.As(derr, &ie) && ie.Code != "" {
				code = ie.Code
			}
			_ = writeStreamResp(stream, StreamResponse{OK: false, Code: code, Error: derr.Error()})
			return
		}
		defer func() { _ = upstream.Close() }()
		if err := writeStreamResp(stream, StreamResponse{OK: true}); err != nil {
			return
		}
		s.mu.Lock()
		if s.opts.AllowAccess != nil && !s.opts.AllowAccess() {
			s.mu.Unlock()
			return
		}
		s.nextSeq++
		seq := s.nextSeq
		s.active[seq] = stream
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.active, seq)
			s.mu.Unlock()
		}()
		if buffered := br.Buffered(); buffered > 0 {
			if rest, _ := br.Peek(buffered); len(rest) > 0 {
				_, werr := upstream.Write(rest)
				releaseBR()
				if werr != nil {
					return
				}
			}
		}
		releaseBR()
		SpliceConns(stream, upstream)
	default:
		_ = writeStreamResp(stream, StreamResponse{OK: false, Code: "invalid_action", Error: "unsupported action"})
	}
}
func writeStreamResp(w io.Writer, resp StreamResponse) error {
	if resp.OK && resp.Code == "" && resp.Error == "" && len(resp.Services) == 0 {
		_, err := w.Write(streamRespOKLine)
		return err
	}
	se := streamRespEncPool.Get().(*streamRespEncoder)
	se.buf.Reset()
	err := se.enc.Encode(resp)
	if err == nil {
		_, err = w.Write(se.buf.Bytes())
	}
	if se.buf.Cap() <= 64*1024 {
		streamRespEncPool.Put(se)
	}
	return err
}
func DiscoverPeerServices(ctx context.Context, node *mesh.Node, peer mesh.PeerID) ([]DiscoveredService, error) {
	if node == nil || peer.IsZero() {
		return nil, &IntranetError{Code: ErrCodePeerOffline, Message: "mesh peer unavailable"}
	}
	st, err := node.OpenStream(ctx, peer, mesh.StreamPortProxy)
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()
	_, writeErr := st.Write(discoverReqLine)
	pr := handshakeReaderPool.Get().(*pooledHandshakeReader)
	pr.resetLimited(st, 256*1024)
	line, readErr := readHandshakeLine(pr.br)
	if readErr != nil {
		pr.release()
		if writeErr != nil {
			return nil, writeErr
		}
		return nil, readErr
	}
	var resp StreamResponse
	err = json.Unmarshal(line, &resp)
	pr.release()
	if err != nil {
		if writeErr != nil {
			return nil, writeErr
		}
		return nil, err
	}
	if !resp.OK {
		code := resp.Code
		code = cmp.Or(code, ErrCodePortUnreachable)
		return nil, &IntranetError{Code: code, Message: resp.Error}
	}
	if writeErr != nil {
		return nil, writeErr
	}
	return resp.Services, nil
}
func DialPeerPort(ctx context.Context, node *mesh.Node, peer mesh.PeerID, port int) (net.Conn, error) {
	if node == nil || peer.IsZero() {
		return nil, &IntranetError{Code: ErrCodePeerOffline, Message: "mesh peer unavailable"}
	}
	if !IsValidPort(port) {
		return nil, &IntranetError{Code: ErrCodeInvalidPort, Message: "invalid port number"}
	}
	st, err := node.OpenStream(ctx, peer, mesh.StreamPortProxy)
	if err != nil {
		return nil, err
	}
	var reqBuf [48]byte
	reqBytes := append(reqBuf[:0], `{"action":"dial","port":`...)
	reqBytes = strconv.AppendInt(reqBytes, int64(port), 10)
	reqBytes = append(reqBytes, "}\n"...)
	_, writeErr := st.Write(reqBytes)
	pr := handshakeReaderPool.Get().(*pooledHandshakeReader)
	pr.reset(st)
	br := pr.br
	releaseBR := pr.release
	line, readErr := readHandshakeLine(br)
	if readErr != nil {
		releaseBR()
		_ = st.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		return nil, readErr
	}
	var resp StreamResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		releaseBR()
		_ = st.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		return nil, err
	}
	if !resp.OK {
		releaseBR()
		_ = st.Close()
		code := resp.Code
		code = cmp.Or(code, ErrCodePortUnreachable)
		return nil, &IntranetError{Code: code, Message: resp.Error}
	}
	if writeErr != nil {
		releaseBR()
		_ = st.Close()
		return nil, writeErr
	}
	var reader io.Reader = st
	if buffered := br.Buffered(); buffered > 0 {
		prefix := make([]byte, buffered)
		if n, _ := br.Read(prefix); n > 0 {
			reader = io.MultiReader(bytesReader(prefix[:n]), st)
		}
	}
	releaseBR()
	return &streamNetConn{reader: reader, rwc: st, peer: peer, port: port}, nil
}

type sliceReader struct {
	b []byte
}

func bytesReader(b []byte) io.Reader { return &sliceReader{b: b} }
func (r *sliceReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

type streamAddr string

func (a streamAddr) Network() string { return "pebble-port-proxy" }
func (a streamAddr) String() string  { return string(a) }

type streamNetConn struct {
	reader io.Reader
	rwc    io.ReadWriteCloser
	peer   mesh.PeerID
	port   int
}

func (c *streamNetConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c *streamNetConn) Write(p []byte) (int, error) { return c.rwc.Write(p) }
func (c *streamNetConn) Close() error                { return c.rwc.Close() }
func (c *streamNetConn) LocalAddr() net.Addr         { return streamAddr("local") }
func (c *streamNetConn) RemoteAddr() net.Addr {
	return streamAddr(c.peer.ShortString() + ":" + strconv.Itoa(c.port))
}
func (c *streamNetConn) SetDeadline(t time.Time) error {
	if d, ok := c.rwc.(interface{ SetDeadline(time.Time) error }); ok {
		return d.SetDeadline(t)
	}
	return nil
}
func (c *streamNetConn) SetReadDeadline(t time.Time) error {
	if d, ok := c.rwc.(interface{ SetReadDeadline(time.Time) error }); ok {
		return d.SetReadDeadline(t)
	}
	return nil
}
func (c *streamNetConn) SetWriteDeadline(t time.Time) error {
	if d, ok := c.rwc.(interface{ SetWriteDeadline(time.Time) error }); ok {
		return d.SetWriteDeadline(t)
	}
	return nil
}
var spliceCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 128*1024)
		return &b
	},
}

func SpliceConns(a, b io.ReadWriteCloser) {
	halfClose := func(dst io.ReadWriteCloser) {
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	pipe := func(dst, src io.ReadWriteCloser) {
		bp := spliceCopyBufPool.Get().(*[]byte)
		_, _ = io.CopyBuffer(dst, src, *bp)
		spliceCopyBufPool.Put(bp)
		halfClose(dst)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pipe(a, b)
	}()
	pipe(b, a)
	<-done
	_ = a.Close()
	_ = b.Close()
}
