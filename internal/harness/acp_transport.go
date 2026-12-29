package harness

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	acpControlRPCTimeout      = 30 * time.Second
	acpSessionOpenTimeout     = 60 * time.Second
	acpCloseRPCTimeout        = 3 * time.Second
	acpCancelAckTimeout       = 1500 * time.Millisecond
	acpMaxInlineAudioSize     = 10 << 20
	acpMaxFSReadBytes         = 4 << 20
	acpStopReasonSilentSettle = "silent_settle_fallback"
)

var (
	acpSilentSettleGrace = 30 * time.Second
)

func formatACPTimeoutError(prefix, method string, timeout time.Duration, stderr string, err error) error {
	prefix = cmp.Or(prefix, "acp")
	detail := strings.TrimSpace(stderr)
	if len(detail) > 240 {
		detail = strings.TrimSpace(detail[len(detail)-240:])
	}
	if detail != "" {
		return fmt.Errorf("%s %s timed out after %s (%s): %w", prefix, method, timeout, detail, err)
	}
	return fmt.Errorf("%s %s timed out after %s: %w", prefix, method, timeout, err)
}

type acpRPCError struct {
	prefix, method string
	code           int
	message        string
	data           json.RawMessage
}

func acpRPCErrorDataDetail(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, acpJSONNullBytes) || bytes.Equal(trimmed, []byte("{}")) || bytes.Equal(trimmed, []byte("[]")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return redactACPLogText(strings.TrimSpace(s), 240)
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) == nil && len(obj) > 0 {
		for _, key := range []string{"details", "detail", "reason", "message", "error"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				return redactACPLogText(strings.TrimSpace(v), 240)
			}
		}
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return redactACPLogText(buf.String(), 240)
	}
	return redactACPLogText(string(trimmed), 240)
}

func (e *acpRPCError) Error() string {
	detail := acpRPCErrorDataDetail(e.data)
	if detail != "" && strings.Contains(e.message, detail) {
		detail = ""
	}
	if e.prefix != "" && e.method != "" {
		if detail != "" {
			return fmt.Sprintf("%s %s error (%d): %s (%s)", e.prefix, e.method, e.code, e.message, detail)
		}
		return fmt.Sprintf("%s %s error (%d): %s", e.prefix, e.method, e.code, e.message)
	}
	if e.message != "" {
		if detail != "" {
			return fmt.Sprintf("%s (%s)", e.message, detail)
		}
		return e.message
	}
	if detail != "" {
		return fmt.Sprintf("acp rpc error (%d): %s", e.code, detail)
	}
	return fmt.Sprintf("acp rpc error (%d)", e.code)
}
var acpMethodUnsupportedPatterns = [...]string{
	"method not found", "method not supported", "unknown method", "unsupported method",
	"not implemented", "resume not supported", "resume is not supported", "resume unsupported",
	"does not support resume", "does not support session/resume", "session/resume is not supported",
	"session/resume not supported", "session/resume unsupported", "load not supported",
	"load is not supported", "load unsupported", "does not support load",
	"does not support session/load", "session/load is not supported",
	"session/load not supported", "session/load unsupported",
}

func isACPMethodUnsupported(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	if rpcErr.code == -32601 {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
	if msg == "" {
		return false
	}
	for _, pat := range acpMethodUnsupportedPatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}
func classifyACPResumeError(sessionID string, err error) (fallbackToNew bool, retErr error) {
	return classifyACPResumeErrorFor("acp", sessionID, err)
}
func classifyACPResumeErrorFor(harnessKind, sessionID string, err error) (fallbackToNew bool, retErr error) {
	if err == nil {
		return false, nil
	}
	if isACPMethodUnsupported(err) {
		return false, WrapSessionResumeUnavailable(harnessKind, sessionID, "method_unsupported", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false, fmt.Errorf("session/resume %q timed out: %w", sessionID, err)
	}
	if errors.Is(err, context.Canceled) {
		return false, err
	}
	var rpcErr *acpRPCError
	if !errors.As(err, &rpcErr) {
		return false, err
	}
	switch ClassifyError(err, "").Kind {
	case ErrorKindAuthRequired, ErrorKindUsageLimit, ErrorKindTransient, ErrorKindTimeout, ErrorKindCancelled:
		return false, err
	}
	return false, WrapSessionResumeUnavailable(harnessKind, sessionID, "rpc_resume_failed", err)
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

var acpJSONNullBytes = []byte("null")

type rpcOutRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcOutResult struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type rpcOutErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcOutError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcOutErrorBody `json:"error"`
}

type rpcOutCancelParams struct {
	SessionID string `json:"sessionId"`
}

type rpcOutCancel struct {
	JSONRPC string             `json:"jsonrpc"`
	Method  string             `json:"method"`
	Params  rpcOutCancelParams `json:"params"`
}

type rpcOutPermissionResult struct {
	Outcome map[string]any `json:"outcome"`
}

func buildACPRPCRequest(id any, method string, params any) rpcOutRequest {
	return rpcOutRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
}

func (m rpcMessage) isRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && !bytes.Equal(bytes.TrimSpace(m.ID), acpJSONNullBytes)
}
func sendRPCRequest(p *lineProc, id any, method string, params any) error {
	return p.send(buildACPRPCRequest(id, method, params))
}
func sendRPCResult(p *lineProc, rawID json.RawMessage, result any) {
	if !p.alive() {
		return
	}
	_ = p.send(rpcOutResult{JSONRPC: "2.0", ID: rawID, Result: result})
}
func sendRPCError(p *lineProc, rawID json.RawMessage, code int, message string) {
	if !p.alive() {
		return
	}
	_ = p.send(rpcOutError{JSONRPC: "2.0", ID: rawID, Error: rpcOutErrorBody{Code: code, Message: message}})
}
func sendRPCMethodNotSupported(p *lineProc, rawID json.RawMessage) {
	sendRPCError(p, rawID, -32601, "method not supported")
}
func sendACPCancel(p *lineProc, sessionID string) error {
	if sessionID == "" || !p.alive() {
		return errors.New("acp cancel unavailable")
	}
	return p.send(rpcOutCancel{JSONRPC: "2.0", Method: "session/cancel", Params: rpcOutCancelParams{SessionID: sessionID}})
}
func sendACPPermissionResult(p *lineProc, rawID json.RawMessage, outcome map[string]any) {
	sendRPCResult(p, rawID, rpcOutPermissionResult{Outcome: outcome})
}

// rpcResponse carries the matched JSON-RPC response for an in-flight request.
type rpcResponse struct {
	ID     int64
	Result json.RawMessage
	Err    error
}

// rpcMuxFastDelta holds a zero-unmarshal streaming text/thought delta parsed
// by decodeACPStreamDelta.
type rpcMuxFastDelta struct {
	Kind      string
	IsThought bool
	MessageID string
	Text      string
}

// rpcMuxEvent is a queued streaming event delivered to a turn loop in strict
// FIFO order relative to incoming JSON-RPC lines.
type rpcMuxEvent struct {
	Fast   *rpcMuxFastDelta
	Msg    *rpcMessage
	Update *acpSessionUpdate
}

// rpcMuxEventQueue is a lock-protected unbounded FIFO queue with coalesced
// wakeup signaling for turn loops consuming events from rpcMux.
type rpcMuxEventQueue struct {
	mu     sync.Mutex
	items  []rpcMuxEvent
	notify chan struct{}
}

func newRPCMuxEventQueue() *rpcMuxEventQueue {
	return &rpcMuxEventQueue{notify: make(chan struct{}, 1)}
}

func (q *rpcMuxEventQueue) signal() {
	if q == nil {
		return
	}
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *rpcMuxEventQueue) push(ev rpcMuxEvent) {
	q.mu.Lock()
	q.items = append(q.items, ev)
	q.mu.Unlock()
	q.signal()
}

func (q *rpcMuxEventQueue) drain() []rpcMuxEvent {
	q.mu.Lock()
	items := q.items
	q.items = nil
	q.mu.Unlock()
	return items
}

type rpcPendingWaiter struct {
	ch     chan rpcResponse
	method string
}

// rpcMux multiplexes JSON-RPC 2.0 requests, responses, notifications, and
// server-initiated requests over a single *lineProc. It is shared by both
// single-session acpClient (acp, agy) and multi-session dshConn.
type rpcMux struct {
	proc           *lineProc
	logPrefix      string
	onRequest      func(rpcMessage)
	onNotification func(rpcMessage)
	onExit         func(error)

	startOnce sync.Once
	done      chan struct{}

	mu          sync.Mutex
	seq         int64
	pending     map[int64]rpcPendingWaiter
	closed      bool
	exitErr     error
	initProbe   atomic.Pointer[func([]byte) error]
	onFastDelta atomic.Pointer[func(kind string, isThought bool, messageID, text string) bool]
}

func newRPCMux(proc *lineProc, logPrefix string, onRequest func(rpcMessage), onNotification func(rpcMessage), onExit func(error)) *rpcMux {
	return &rpcMux{
		proc:           proc,
		logPrefix:      cmp.Or(logPrefix, "acp"),
		onRequest:      onRequest,
		onNotification: onNotification,
		onExit:         onExit,
		done:           make(chan struct{}),
		pending:        make(map[int64]rpcPendingWaiter),
	}
}

// SetInitProbe installs (or clears when fn == nil) a line-level probe invoked
// synchronously in readLoop before JSON-RPC parsing. Call before Start() to
// guarantee race-free first-line detection (e.g. agy legacy stream-json).
func (m *rpcMux) SetInitProbe(fn func([]byte) error) {
	if fn == nil {
		m.initProbe.Store(nil)
		return
	}
	f := fn
	m.initProbe.Store(&f)
}

// SetFastDelta installs (or clears when fn == nil) a fast-path streaming delta
// handler invoked via decodeACPStreamDelta before full json.Unmarshal.
func (m *rpcMux) SetFastDelta(fn func(kind string, isThought bool, messageID, text string) bool) {
	if fn == nil {
		m.onFastDelta.Store(nil)
		return
	}
	f := fn
	m.onFastDelta.Store(&f)
}

// Start launches the background readLoop goroutine at most once.
func (m *rpcMux) Start() {
	m.startOnce.Do(func() {
		go m.readLoop()
	})
}

func (m *rpcMux) exitErrLocked() error {
	if m.exitErr != nil {
		return m.exitErr
	}
	if m.proc != nil {
		return fmt.Errorf("%s process exited: %s", m.logPrefix, m.proc.exitDetail())
	}
	return fmt.Errorf("%s process exited", m.logPrefix)
}

func (m *rpcMux) Closed() bool {
	m.mu.Lock()
	c := m.closed
	m.mu.Unlock()
	return c
}

// Done returns a channel that is closed when the underlying process exits and
// readLoop terminates.
func (m *rpcMux) Done() <-chan struct{} {
	return m.done
}

// ExitErr returns the terminal exit error recorded when the mux closed.
func (m *rpcMux) ExitErr() error {
	m.mu.Lock()
	err := m.exitErrLocked()
	m.mu.Unlock()
	return err
}

func (m *rpcMux) HasPending() bool {
	m.mu.Lock()
	has := len(m.pending) > 0
	m.mu.Unlock()
	return has
}

func (m *rpcMux) AllocRequest(method string) (int64, chan rpcResponse, error) {
	ch := make(chan rpcResponse, 1)
	id, err := m.AllocRequestWithChan(ch, method)
	if err != nil {
		return 0, nil, err
	}
	return id, ch, nil
}

func (m *rpcMux) AllocRequestWithChan(ch chan rpcResponse, method string) (int64, error) {
	m.Start()
	m.mu.Lock()
	if m.closed {
		err := m.exitErrLocked()
		m.mu.Unlock()
		return 0, err
	}
	m.seq++
	id := m.seq
	m.pending[id] = rpcPendingWaiter{ch: ch, method: method}
	m.mu.Unlock()
	return id, nil
}

func (m *rpcMux) CancelRequest(id int64) {
	m.mu.Lock()
	delete(m.pending, id)
	m.mu.Unlock()
}

func (m *rpcMux) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id, ch, err := m.AllocRequest(method)
	if err != nil {
		return nil, err
	}
	if err := sendRPCRequest(m.proc, id, method, params); err != nil {
		m.CancelRequest(id)
		return nil, err
	}
	select {
	case res := <-ch:
		return res.Result, res.Err
	case <-ctx.Done():
		m.CancelRequest(id)
		return nil, ctx.Err()
	}
}

func (m *rpcMux) failAll(err error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.exitErr = err
	pending := m.pending
	m.pending = make(map[int64]rpcPendingWaiter)
	close(m.done)
	m.mu.Unlock()
	for id, w := range pending {
		if w.ch != nil {
			select {
			case w.ch <- rpcResponse{ID: id, Err: err}:
			default:
			}
		}
	}
	if m.onExit != nil {
		m.onExit(err)
	}
}

func parseFastRPCID(raw json.RawMessage) (int64, bool) {
	b := bytes.TrimSpace(raw)
	n := len(b)
	if n == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if b[0] == '-' {
		if n == 1 {
			return 0, false
		}
		neg = true
		i = 1
	}
	// Fast path for non-overflowing decimal int64 values (up to 18 digits).
	if n-i <= 18 {
		var val int64
		for j := i; j < n; j++ {
			c := b[j]
			if c < '0' || c > '9' {
				v, err := strconv.ParseInt(string(b), 10, 64)
				if err != nil {
					return 0, false
				}
				return v, true
			}
			val = val*10 + int64(c-'0')
		}
		if neg {
			return -val, true
		}
		return val, true
	}
	v, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (m *rpcMux) readLoop() {
	for line := range m.proc.lines {
		if p := m.initProbe.Load(); p != nil {
			if err := (*p)(line); err != nil {
				m.failAll(err)
				return
			}
		}
		if p := m.onFastDelta.Load(); p != nil {
			if kind, isThought, msgID, chunk, fastOK := decodeACPStreamDelta(line); fastOK {
				if (*p)(kind, isThought, msgID, chunk) {
					continue
				}
			}
		}
		var msg rpcMessage
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if msg.isRequest() {
			if m.onRequest != nil {
				go m.onRequest(msg)
			} else {
				sendRPCMethodNotSupported(m.proc, msg.ID)
			}
			continue
		}
		if msg.Method != "" {
			if m.onNotification != nil {
				m.onNotification(msg)
			}
			continue
		}
		id, ok := parseFastRPCID(msg.ID)
		if !ok {
			continue
		}
		m.mu.Lock()
		w, ok := m.pending[id]
		if ok {
			delete(m.pending, id)
		}
		m.mu.Unlock()
		if !ok || w.ch == nil {
			continue
		}
		res := rpcResponse{ID: id, Result: msg.Result}
		if msg.Error != nil {
			res.Err = &acpRPCError{
				prefix:  m.logPrefix,
				method:  w.method,
				code:    msg.Error.Code,
				message: msg.Error.Message,
				data:    msg.Error.Data,
			}
		}
		w.ch <- res
	}
	m.failAll(fmt.Errorf("%s process exited: %s", m.logPrefix, m.proc.exitDetail()))
}

