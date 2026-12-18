package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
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
type cdpRequest struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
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
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *cdpError       `json:"error,omitempty"`
}
type CDPClient struct {
	conn     *websocket.Conn
	nextID   atomic.Int64
	mu       sync.Mutex
	pending  map[int64]chan cdpMessage
	eventSub map[string][]chan json.RawMessage
	closed   bool
	closeErr error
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

func scanCDPJSONValue(data []byte, i int) (int, bool) {
	if i >= len(data) {
		return 0, false
	}
	switch data[i] {
	case '"':
		i++
		for i < len(data) {
			c := data[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				i += 2
				continue
			}
			if c < 0x20 {
				return 0, false
			}
			i++
		}
		return 0, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(data) {
			c := data[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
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
			out.Method = string(data[valStart:i])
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

func marshalCDPRequest(id int64, method string, params any) ([]byte, error) {
	if params == nil && isSafeCDPJSONStringASCII(method) {
		buf := make([]byte, 0, 32+len(method))
		buf = append(buf, `{"id":`...)
		buf = strconv.AppendInt(buf, id, 10)
		buf = append(buf, `,"method":"`...)
		buf = append(buf, method...)
		buf = append(buf, `"}`...)
		return buf, nil
	}
	return json.Marshal(cdpRequest{ID: id, Method: method, Params: params})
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
		if msg.Method != "" {
			c.mu.Lock()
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
	c.mu.Unlock()
	unsub := func() {
		c.mu.Lock()
		subs := c.eventSub[method]
		for i, s := range subs {
			if s == ch {
				c.eventSub[method] = append(subs[:i], subs[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
	}
	return ch, unsub
}
func (c *CDPClient) Call(ctx context.Context, method string, params any, out any) error {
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
	payload, err := marshalCDPRequest(id, method, params)
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("cdp write %s: %w", method, err)
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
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
