package browser

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const loopbackIP = "127.0.0.1"

type TargetInfo struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}
type VersionInfo struct {
	Browser              string `json:"Browser"`
	ProtocolVersion      string `json:"Protocol-Version"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}
type BrowserVersionInfo struct {
	ProtocolVersion string `json:"protocolVersion"`
	Product         string `json:"product"`
	Revision        string `json:"revision"`
	UserAgent       string `json:"userAgent"`
	JSVersion       string `json:"jsVersion"`
}
type cdpRequest struct {
	ID        int64  `json:"id"`
	SessionID string `json:"sessionId,omitempty"`
	Method    string `json:"method"`
	Params    any    `json:"params,omitempty"`
}
type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *cdpError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("cdp error %d: %s (%s)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("cdp error %d: %s", e.Code, e.Message)
}

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}
type CDPClient struct {
	conn             *websocket.Conn
	nextID           atomic.Int64
	eventSubCount    atomic.Int32
	mu               sync.Mutex
	defaultSessionID string
	pending          map[int64]chan cdpMessage
	eventSub         map[string][]chan json.RawMessage
	closed           bool
	closeErr         error
	dialogPolicy     string
	dialogGuardOn    bool
	dialogErr        error
}

// SetSessionID configures the default CDP flat-session ID sent on Call requests.
func (c *CDPClient) SetSessionID(sessionID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.defaultSessionID = strings.TrimSpace(sessionID)
	c.mu.Unlock()
}

// SessionID returns the active flat-session ID configured on the client.
func (c *CDPClient) SessionID() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	sid := c.defaultSessionID
	c.mu.Unlock()
	return sid
}

// JavaScriptDialogError is returned when a JS alert/confirm/prompt/beforeunload
// dialog interrupts a browser action under the default "error" dialog policy.
type JavaScriptDialogError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	URL     string `json:"url,omitempty"`
}

func (e *JavaScriptDialogError) Error() string {
	if e == nil {
		return "javascript dialog blocked action"
	}
	if e.Message != "" {
		return fmt.Sprintf("javascript %s dialog blocked action: %q", e.Type, e.Message)
	}
	return fmt.Sprintf("javascript %s dialog blocked action", e.Type)
}

func normalizeDialogPolicy(policy string) string {
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "accept":
		return "accept"
	case "dismiss":
		return "dismiss"
	default:
		return "error"
	}
}

// SetDialogPolicy configures how Page.javascriptDialogOpening events are handled:
// "error" (default: dismiss dialog to avoid hanging CDP and return JavaScriptDialogError),
// "accept", or "dismiss".
func (c *CDPClient) SetDialogPolicy(policy string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.dialogPolicy = normalizeDialogPolicy(policy)
	c.dialogGuardOn = true
	c.dialogErr = nil
	c.mu.Unlock()
}

// EnableDialogGuard turns on Page domain events and registers automatic handling
// for JavaScript dialogs so CDP calls never hang.
func (c *CDPClient) EnableDialogGuard(ctx context.Context, policy string) {
	if c == nil {
		return
	}
	c.SetDialogPolicy(policy)
	_ = c.Call(ctx, "Page.enable", nil, nil)
}

func (c *CDPClient) takeDialogError() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	err := c.dialogErr
	c.dialogErr = nil
	c.mu.Unlock()
	return err
}

func (c *CDPClient) handleJavaScriptDialogOpening(eventSessionID string, raw json.RawMessage) {
	var d struct {
		Type          string `json:"type"`
		Message       string `json:"message"`
		URL           string `json:"url"`
		DefaultPrompt string `json:"defaultPrompt"`
	}
	_ = json.Unmarshal(raw, &d)
	c.mu.Lock()
	defaultSID := c.defaultSessionID
	if eventSessionID != "" && defaultSID != "" && eventSessionID != defaultSID {
		c.mu.Unlock()
		return
	}
	guardOn := c.dialogGuardOn
	policy := c.dialogPolicy
	if guardOn && policy == "error" && c.dialogErr == nil {
		c.dialogErr = &JavaScriptDialogError{
			Type:    cmp.Or(d.Type, "alert"),
			Message: d.Message,
			URL:     d.URL,
		}
	}
	c.mu.Unlock()
	if !guardOn {
		return
	}
	accept := policy == "accept"
	targetSID := cmp.Or(eventSessionID, defaultSID)
	go func() {
		dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		params := map[string]any{"accept": accept}
		if accept && d.Type == "prompt" && d.DefaultPrompt != "" {
			params["promptText"] = d.DefaultPrompt
		}
		_ = c.callWithSession(dctx, targetSID, "Page.handleJavaScriptDialog", params, nil)
	}()
}

func DialCDP(ctx context.Context, wsURL string) (*CDPClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dial cdp %s: %w", wsURL, err)
	}
	conn.SetReadLimit(32 << 20)
	c := &CDPClient{conn: conn, pending: make(map[int64]chan cdpMessage), eventSub: make(map[string][]chan json.RawMessage)}
	go c.readLoop()
	return c, nil
}
func isSafeCDPJSONStringASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func skipCDPJSONSpace(data []byte, i int) int {
	for i < len(data) {
		c := data[i]
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			break
		}
		i++
	}
	return i
}

func scanCDPJSONStringEnd(data []byte, i int) (int, bool) {
	for i < len(data) {
		q := bytes.IndexByte(data[i:], '"')
		if q < 0 {
			return 0, false
		}
		seg := data[i : i+q]
		if bs := bytes.IndexByte(seg, '\\'); bs < 0 {
			for _, c := range seg {
				if c < 0x20 {
					return 0, false
				}
			}
			return i + q + 1, true
		} else {
			for _, c := range seg[:bs] {
				if c < 0x20 {
					return 0, false
				}
			}
			i += bs + 2
			if i > len(data) {
				return 0, false
			}
		}
	}
	return 0, false
}

func scanCDPJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		return scanCDPJSONStringEnd(data, i+1)
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				end, ok := scanCDPJSONStringEnd(data, i+1)
				if !ok {
					return 0, false
				}
				i = end
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return 0, false
	default:
		start := i
		for i < len(data) {
			c := data[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				break
			}
			i++
		}
		return i, i > start
	}
}

func unmarshalCDPMessage(data []byte) (cdpMessage, error) {
	i := skipCDPJSONSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		var msg cdpMessage
		return msg, json.Unmarshal(data, &msg)
	}
	i = skipCDPJSONSpace(data, i+1)
	var out cdpMessage
	if i < len(data) && data[i] == '}' {
		if skipCDPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var msg cdpMessage
		return msg, json.Unmarshal(data, &msg)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			var msg cdpMessage
			return msg, json.Unmarshal(data, &msg)
		}
		keyStart := i + 1
		i = keyStart
		for i < len(data) && data[i] != '"' {
			if data[i] == '\\' || data[i] < 0x20 {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			i++
		}
		if i >= len(data) {
			var msg cdpMessage
			return msg, json.Unmarshal(data, &msg)
		}
		key := data[keyStart:i]
		i = skipCDPJSONSpace(data, i+1)
		if i >= len(data) || data[i] != ':' {
			var msg cdpMessage
			return msg, json.Unmarshal(data, &msg)
		}
		i = skipCDPJSONSpace(data, i+1)
		switch string(key) {
		case "id":
			if i >= len(data) || data[i] < '0' || data[i] > '9' {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			var v int64
			for i < len(data) && data[i] >= '0' && data[i] <= '9' {
				v = v*10 + int64(data[i]-'0')
				i++
			}
			out.ID = v
		case "sessionId":
			if i >= len(data) || data[i] != '"' {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			valStart := i + 1
			i = valStart
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					var msg cdpMessage
					return msg, json.Unmarshal(data, &msg)
				}
				i++
			}
			if i >= len(data) {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			out.SessionID = string(data[valStart:i])
			i++
		case "method":
			if i >= len(data) || data[i] != '"' {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			valStart := i + 1
			i = valStart
			for i < len(data) && data[i] != '"' {
				if data[i] == '\\' || data[i] < 0x20 {
					var msg cdpMessage
					return msg, json.Unmarshal(data, &msg)
				}
				i++
			}
			if i >= len(data) {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			out.Method = internCDPEventMethod(data[valStart:i])
			i++
		case "result":
			valStart := i
			end, ok := scanCDPJSONValue(data, i)
			if !ok {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			out.Result = data[valStart:end]
			i = end
		case "params":
			valStart := i
			end, ok := scanCDPJSONValue(data, i)
			if !ok {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			out.Params = data[valStart:end]
			i = end
		case "error":
			var msg cdpMessage
			return msg, json.Unmarshal(data, &msg)
		default:
			end, ok := scanCDPJSONValue(data, i)
			if !ok {
				var msg cdpMessage
				return msg, json.Unmarshal(data, &msg)
			}
			i = end
		}
		i = skipCDPJSONSpace(data, i)
		if i >= len(data) {
			var msg cdpMessage
			return msg, json.Unmarshal(data, &msg)
		}
		if data[i] == ',' {
			i = skipCDPJSONSpace(data, i+1)
			continue
		}
		if data[i] == '}' && skipCDPJSONSpace(data, i+1) == len(data) {
			return out, nil
		}
		var msg cdpMessage
		return msg, json.Unmarshal(data, &msg)
	}
}

func internCDPEventMethod(b []byte) string {
	switch string(b) {
	case "Page.frameNavigated":
		return "Page.frameNavigated"
	case "Page.loadEventFired":
		return "Page.loadEventFired"
	case "Page.domContentEventFired":
		return "Page.domContentEventFired"
	case "Page.lifecycleEvent":
		return "Page.lifecycleEvent"
	case "Page.frameStartedLoading":
		return "Page.frameStartedLoading"
	case "Page.frameStoppedLoading":
		return "Page.frameStoppedLoading"
	case "Page.javascriptDialogOpening":
		return "Page.javascriptDialogOpening"
	case "Network.requestWillBeSent":
		return "Network.requestWillBeSent"
	case "Network.responseReceived":
		return "Network.responseReceived"
	case "Network.loadingFinished":
		return "Network.loadingFinished"
	case "Network.loadingFailed":
		return "Network.loadingFailed"
	case "Runtime.consoleAPICalled":
		return "Runtime.consoleAPICalled"
	case "Runtime.exceptionThrown":
		return "Runtime.exceptionThrown"
	case "Runtime.executionContextCreated":
		return "Runtime.executionContextCreated"
	case "Runtime.executionContextDestroyed":
		return "Runtime.executionContextDestroyed"
	case "Target.targetCreated":
		return "Target.targetCreated"
	case "Target.targetDestroyed":
		return "Target.targetDestroyed"
	case "Target.targetInfoChanged":
		return "Target.targetInfoChanged"
	case "DOM.documentUpdated":
		return "DOM.documentUpdated"
	default:
		return string(b)
	}
}

const cdpHexDigits = "0123456789abcdef"

func appendCDPJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c < 0x80 && c != '"' && c != '\\' && c != '<' && c != '>' && c != '&' {
			i++
			continue
		}
		if c >= 0x80 {
			if c == 0xe2 && i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9) {
				if start < i {
					dst = append(dst, s[start:i]...)
				}
				if s[i+2] == 0xa8 {
					dst = append(dst, `\u2028`...)
				} else {
					dst = append(dst, `\u2029`...)
				}
				i += 3
				start = i
				continue
			}
			i++
			continue
		}
		if start < i {
			dst = append(dst, s[start:i]...)
		}
		switch c {
		case '"', '\\':
			dst = append(dst, '\\', c)
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			dst = append(dst, '\\', 'u', '0', '0', cdpHexDigits[c>>4], cdpHexDigits[c&0x0f])
		}
		i++
		start = i
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func appendCDPJSONFloat(dst []byte, f float64) ([]byte, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return dst, false
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		n := len(dst)
		if n-start >= 4 && dst[n-4] == 'e' && (dst[n-3] == '+' || dst[n-3] == '-') && dst[n-2] == '0' {
			dst[n-2] = dst[n-1]
			dst = dst[:n-1]
		}
	}
	return dst, true
}

func appendCDPMapParams(dst []byte, m map[string]any) ([]byte, bool) {
	n := len(m)
	if n == 0 {
		return append(dst, "{}"...), true
	}
	if n > 8 {
		return dst, false
	}
	var keys [8]string
	idx := 0
	for k := range m {
		keys[idx] = k
		idx++
	}
	// Insertion sort on stack to preserve encoding/json lexicographical key order.
	for i := 1; i < n; i++ {
		k := keys[i]
		j := i - 1
		for j >= 0 && keys[j] > k {
			keys[j+1] = keys[j]
			j--
		}
		keys[j+1] = k
	}
	dst = append(dst, '{')
	for i := 0; i < n; i++ {
		if i > 0 {
			dst = append(dst, ',')
		}
		k := keys[i]
		dst = appendCDPJSONString(dst, k)
		dst = append(dst, ':')
		switch v := m[k].(type) {
		case nil:
			dst = append(dst, "null"...)
		case string:
			dst = appendCDPJSONString(dst, v)
		case bool:
			dst = strconv.AppendBool(dst, v)
		case int:
			dst = strconv.AppendInt(dst, int64(v), 10)
		case int64:
			dst = strconv.AppendInt(dst, v, 10)
		case float64:
			var ok bool
			dst, ok = appendCDPJSONFloat(dst, v)
			if !ok {
				return dst, false
			}
		default:
			return dst, false
		}
	}
	return append(dst, '}'), true
}

var cdpReqBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 256)
		return &b
	},
}

func marshalCDPRequestInto(dst []byte, id int64, sessionID, method string, params any) ([]byte, error) {
	if isSafeCDPJSONStringASCII(method) && (sessionID == "" || isSafeCDPJSONStringASCII(sessionID)) {
		if params == nil {
			need := 32 + len(method)
			if sessionID != "" {
				need += 16 + len(sessionID)
			}
			buf := dst[:0]
			if cap(buf) < need {
				buf = make([]byte, 0, need)
			}
			buf = append(buf, `{"id":`...)
			buf = strconv.AppendInt(buf, id, 10)
			if sessionID != "" {
				buf = append(buf, `,"sessionId":"`...)
				buf = append(buf, sessionID...)
				buf = append(buf, '"')
			}
			buf = append(buf, `,"method":"`...)
			buf = append(buf, method...)
			buf = append(buf, `"}`...)
			return buf, nil
		}
		if m, ok := params.(map[string]any); ok {
			if m == nil {
				// encoding/json emits "params":null when a typed nil map is wrapped in any with omitempty.
				return json.Marshal(cdpRequest{ID: id, SessionID: sessionID, Method: method, Params: params})
			}
			need := 64 + len(method) + len(m)*24
			if sessionID != "" {
				need += 16 + len(sessionID)
			}
			buf := dst[:0]
			if cap(buf) < need {
				buf = make([]byte, 0, need)
			}
			buf = append(buf, `{"id":`...)
			buf = strconv.AppendInt(buf, id, 10)
			if sessionID != "" {
				buf = append(buf, `,"sessionId":"`...)
				buf = append(buf, sessionID...)
				buf = append(buf, '"')
			}
			buf = append(buf, `,"method":"`...)
			buf = append(buf, method...)
			buf = append(buf, `","params":`...)
			if out, ok := appendCDPMapParams(buf, m); ok {
				return append(out, '}'), nil
			}
		}
	}
	return json.Marshal(cdpRequest{ID: id, SessionID: sessionID, Method: method, Params: params})
}

func marshalCDPRequest(id int64, method string, params any) ([]byte, error) {
	return marshalCDPRequestInto(nil, id, "", method, params)
}

var cdpRespChanPool = sync.Pool{
	New: func() any {
		return make(chan cdpMessage, 1)
	},
}

func (c *CDPClient) readLoop() {
	for {
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			c.failAll(err)
			return
		}
		msg, err := unmarshalCDPMessage(data)
		if err != nil {
			continue
		}
		if msg.ID > 0 {
			c.mu.Lock()
			ch := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
			continue
		}
		if msg.Method == "Page.javascriptDialogOpening" {
			c.handleJavaScriptDialogOpening(msg.SessionID, msg.Params)
		}
		if msg.Method != "" && c.eventSubCount.Load() > 0 {
			c.mu.Lock()
			defaultSID := c.defaultSessionID
			if msg.SessionID != "" && defaultSID != "" && msg.SessionID != defaultSID {
				c.mu.Unlock()
				continue
			}
			list := c.eventSub[msg.Method]
			switch len(list) {
			case 0:
				c.mu.Unlock()
			case 1:
				ch := list[0]
				c.mu.Unlock()
				select {
				case ch <- msg.Params:
				default:
				}
			default:
				subs := append([]chan json.RawMessage(nil), list...)
				c.mu.Unlock()
				for _, ch := range subs {
					select {
					case ch <- msg.Params:
					default:
					}
				}
			}
		}
	}
}
func (c *CDPClient) failAll(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed, c.closeErr = true, err
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.mu.Unlock()
}
func (c *CDPClient) Close() error {
	if c == nil {
		return nil
	}
	c.failAll(errors.New("cdp client closed"))
	return c.conn.Close(websocket.StatusNormalClosure, "")
}
func (c *CDPClient) Subscribe(method string) (<-chan json.RawMessage, func()) {
	ch := make(chan json.RawMessage, 8)
	c.mu.Lock()
	c.eventSub[method] = append(c.eventSub[method], ch)
	c.eventSubCount.Add(1)
	c.mu.Unlock()
	var unsubOnce sync.Once
	unsub := func() {
		unsubOnce.Do(func() {
			c.mu.Lock()
			subs := c.eventSub[method]
			for i, s := range subs {
				if s == ch {
					c.eventSub[method] = append(subs[:i], subs[i+1:]...)
					c.eventSubCount.Add(-1)
					break
				}
			}
			c.mu.Unlock()
		})
	}
	return ch, unsub
}
func (c *CDPClient) Call(ctx context.Context, method string, params any, out any) error {
	if c == nil {
		return errors.New("cdp client is nil")
	}
	return c.callWithSession(ctx, c.SessionID(), method, params, out)
}

// CallRoot sends a browser-level CDP command with an empty sessionId even when
// the client is attached to a flat page session.
func (c *CDPClient) CallRoot(ctx context.Context, method string, params any, out any) error {
	if c == nil {
		return errors.New("cdp client is nil")
	}
	return c.callWithSession(ctx, "", method, params, out)
}

func (c *CDPClient) callWithSession(ctx context.Context, sessionID, method string, params any, out any) error {
	if c == nil {
		return errors.New("cdp client is nil")
	}
	id := c.nextID.Add(1)
	ch := cdpRespChanPool.Get().(chan cdpMessage)
	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		cdpRespChanPool.Put(ch)
		if err != nil {
			return err
		}
		return errors.New("cdp connection closed")
	}
	c.pending[id] = ch
	c.mu.Unlock()
	bp := cdpReqBufPool.Get().(*[]byte)
	payload, err := marshalCDPRequestInto(*bp, id, sessionID, method, params)
	if err != nil {
		if cap(*bp) <= 16<<10 {
			*bp = (*bp)[:0]
			cdpReqBufPool.Put(bp)
		}
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	werr := c.conn.Write(ctx, websocket.MessageText, payload)
	if cap(payload) <= 16<<10 {
		*bp = payload[:0]
		cdpReqBufPool.Put(bp)
	}
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("cdp write %s: %w", method, werr)
	}
	if method != "Page.handleJavaScriptDialog" {
		if err := c.takeDialogError(); err != nil {
			return err
		}
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		if method != "Page.handleJavaScriptDialog" {
			if derr := c.takeDialogError(); derr != nil {
				return derr
			}
		}
		return fmt.Errorf("cdp %s: %w", method, ctx.Err())
	case msg, ok := <-ch:
		if !ok {
			c.mu.Lock()
			err := c.closeErr
			c.mu.Unlock()
			if err != nil {
				return fmt.Errorf("cdp %s: %w", method, err)
			}
			return fmt.Errorf("cdp %s: connection closed", method)
		}
		cdpRespChanPool.Put(ch)
		if method != "Page.handleJavaScriptDialog" {
			if derr := c.takeDialogError(); derr != nil {
				return derr
			}
		}
		if msg.Error != nil {
			return fmt.Errorf("cdp %s: %w", method, msg.Error)
		}
		if out != nil && len(msg.Result) > 0 {
			if err := json.Unmarshal(msg.Result, out); err != nil {
				return fmt.Errorf("cdp %s decode: %w", method, err)
			}
		}
		return nil
	}
}

var cdpHTTPClient = &http.Client{Timeout: 5 * time.Second}

func loopbackHTTPBase(port int) string {
	return "http://" + loopbackIP + ":" + strconv.Itoa(port)
}
func cdpHTTPBase(endpoint string) string {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return ""
	}
	if strings.Contains(ep, "://") {
		if u, err := url.Parse(ep); err == nil && u.Host != "" {
			scheme := "http"
			zzSet(u.Scheme == "https" || u.Scheme == "wss", &scheme, "https")
			return (&url.URL{Scheme: scheme, Host: u.Host}).String()
		}
		return strings.TrimRight(ep, "/")
	}
	host := ep
	if !strings.Contains(ep, ":") {
		host = net.JoinHostPort(loopbackIP, ep)
	}
	return (&url.URL{Scheme: "http", Host: host}).String()
}
func FetchCDPVersion(ctx context.Context, httpBase string) (*VersionInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(httpBase, "/")+"/json/version", nil)
	if err != nil {
		return nil, err
	}
	resp, err := cdpHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cdp /json/version returned %d", resp.StatusCode)
	}
	var info VersionInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return nil, err
	}
	return &info, nil
}
func ListCDPTargets(ctx context.Context, httpBase string) ([]TargetInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(httpBase, "/")+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	resp, err := cdpHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cdp /json/list returned %d", resp.StatusCode)
	}
	var targets []TargetInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&targets); err != nil {
		return nil, err
	}
	return targets, nil
}
func CreateCDPTab(ctx context.Context, httpBase, targetURL string) (*TargetInfo, error) {
	u := strings.TrimRight(httpBase, "/") + "/json/new"
	if strings.TrimSpace(targetURL) != "" {
		u += "?" + url.QueryEscape(strings.TrimSpace(targetURL))
	}
	for _, method := range []string{http.MethodPut, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := cdpHTTPClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var t TargetInfo
			if err := json.Unmarshal(body, &t); err == nil && t.ID != "" {
				return &t, nil
			}
		}
		if resp.StatusCode != http.StatusMethodNotAllowed {
			return nil, fmt.Errorf("cdp /json/new (%s) returned %d: %s", method, resp.StatusCode, strings.TrimSpace(string(body)))
		}
	}
	return nil, errors.New("cdp /json/new failed")
}
func CloseCDPTab(ctx context.Context, httpBase, targetID string) error {
	u := strings.TrimRight(httpBase, "/") + "/json/close/" + url.PathEscape(targetID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := cdpHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("cdp /json/close returned %d", resp.StatusCode)
	}
	return nil
}
func ActivateCDPTab(ctx context.Context, httpBase, targetID string) error {
	u := strings.TrimRight(httpBase, "/") + "/json/activate/" + url.PathEscape(targetID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := cdpHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("cdp /json/activate returned %d", resp.StatusCode)
	}
	return nil
}

// GetBrowserVersionOverWS queries Browser.getVersion on an open browser WebSocket client.
func GetBrowserVersionOverWS(ctx context.Context, cli *CDPClient) (*BrowserVersionInfo, error) {
	if cli == nil {
		return nil, errors.New("cdp client is nil")
	}
	var info BrowserVersionInfo
	if err := cli.CallRoot(ctx, "Browser.getVersion", nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// FetchBrowserVersionOverWS dials a browser WebSocket URL and verifies it via Browser.getVersion.
func FetchBrowserVersionOverWS(ctx context.Context, wsURL string) (*BrowserVersionInfo, error) {
	cli, err := DialCDP(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	return GetBrowserVersionOverWS(ctx, cli)
}

// ListTargetsOverWS lists targets using CDP Target.getTargets over the browser WebSocket.
func ListTargetsOverWS(ctx context.Context, cli *CDPClient) ([]TargetInfo, error) {
	if cli == nil {
		return nil, errors.New("cdp client is nil")
	}
	var resp struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
			Title    string `json:"title"`
			URL      string `json:"url"`
		} `json:"targetInfos"`
	}
	if err := cli.CallRoot(ctx, "Target.getTargets", nil, &resp); err != nil {
		return nil, err
	}
	targets := make([]TargetInfo, 0, len(resp.TargetInfos))
	for _, t := range resp.TargetInfos {
		targets = append(targets, TargetInfo{
			ID:    t.TargetID,
			Type:  t.Type,
			Title: t.Title,
			URL:   t.URL,
		})
	}
	return targets, nil
}

// CreateTargetOverWS opens a new page target via CDP Target.createTarget over the browser WebSocket.
func CreateTargetOverWS(ctx context.Context, cli *CDPClient, targetURL string) (*TargetInfo, error) {
	if cli == nil {
		return nil, errors.New("cdp client is nil")
	}
	u := cmp.Or(strings.TrimSpace(targetURL), "about:blank")
	var resp struct {
		TargetID string `json:"targetId"`
	}
	if err := cli.CallRoot(ctx, "Target.createTarget", map[string]any{"url": u}, &resp); err != nil {
		return nil, err
	}
	if strings.TrimSpace(resp.TargetID) == "" {
		return nil, errors.New("cdp Target.createTarget returned empty targetId")
	}
	return &TargetInfo{
		ID:   resp.TargetID,
		Type: "page",
		URL:  u,
	}, nil
}

// ActivateTargetOverWS activates a target via CDP Target.activateTarget over the browser WebSocket.
func ActivateTargetOverWS(ctx context.Context, cli *CDPClient, targetID string) error {
	if cli == nil {
		return errors.New("cdp client is nil")
	}
	return cli.CallRoot(ctx, "Target.activateTarget", map[string]any{"targetId": targetID}, nil)
}

// CloseTargetOverWS closes a target via CDP Target.closeTarget over the browser WebSocket.
func CloseTargetOverWS(ctx context.Context, cli *CDPClient, targetID string) error {
	if cli == nil {
		return errors.New("cdp client is nil")
	}
	var resp struct {
		Success *bool `json:"success"`
	}
	if err := cli.CallRoot(ctx, "Target.closeTarget", map[string]any{"targetId": targetID}, &resp); err != nil {
		return err
	}
	if resp.Success != nil && !*resp.Success {
		return fmt.Errorf("cdp Target.closeTarget returned success=false for %s", targetID)
	}
	return nil
}

// AttachPageTargetOverWS attaches to a page target in flat-session mode and binds
// the returned sessionId as the client's default session.
func AttachPageTargetOverWS(ctx context.Context, cli *CDPClient, targetID string) (string, error) {
	if cli == nil {
		return "", errors.New("cdp client is nil")
	}
	var resp struct {
		SessionID string `json:"sessionId"`
	}
	if err := cli.CallRoot(ctx, "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	}, &resp); err != nil {
		return "", err
	}
	sid := strings.TrimSpace(resp.SessionID)
	if sid == "" {
		return "", fmt.Errorf("cdp Target.attachToTarget returned empty sessionId for %s", targetID)
	}
	cli.SetSessionID(sid)
	return sid, nil
}
