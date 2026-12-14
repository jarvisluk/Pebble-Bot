package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const loopbackIP = "127.0.0.1"

// TargetInfo represents a single Chrome DevTools Protocol target from /json/list.
type TargetInfo struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// VersionInfo represents /json/version from a CDP endpoint.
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

// CDPClient is a lightweight JSON-RPC client over Chrome DevTools Protocol WebSocket.
type CDPClient struct {
	conn *websocket.Conn

	nextID atomic.Int64

	mu       sync.Mutex
	pending  map[int64]chan cdpMessage
	eventSub map[string][]chan json.RawMessage
	closed   bool
	closeErr error
}

// DialCDP connects to a CDP WebSocket debugger URL.
func DialCDP(ctx context.Context, wsURL string) (*CDPClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dial cdp %s: %w", wsURL, err)
	}
	conn.SetReadLimit(32 << 20)
	c := &CDPClient{
		conn:     conn,
		pending:  make(map[int64]chan cdpMessage),
		eventSub: make(map[string][]chan json.RawMessage),
	}
	go c.readLoop()
	return c, nil
}

func (c *CDPClient) readLoop() {
	for {
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			c.failAll(err)
			return
		}
		var msg cdpMessage
		if err := json.Unmarshal(data, &msg); err != nil {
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
			subs := append([]chan json.RawMessage(nil), c.eventSub[msg.Method]...)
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

func (c *CDPClient) failAll(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.closeErr = err
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.mu.Unlock()
}

// Close closes the underlying WebSocket connection.
func (c *CDPClient) Close() error {
	if c == nil {
		return nil
	}
	c.failAll(errors.New("cdp client closed"))
	return c.conn.Close(websocket.StatusNormalClosure, "")
}

// Subscribe registers a buffered channel for a specific CDP event method.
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

// Call invokes a CDP method and optionally unmarshals the JSON result into out.
func (c *CDPClient) Call(ctx context.Context, method string, params any, out any) error {
	if c == nil {
		return errors.New("cdp client is nil")
	}
	id := c.nextID.Add(1)
	ch := make(chan cdpMessage, 1)

	c.mu.Lock()
	if c.closed {
		err := c.closeErr
		c.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("cdp connection closed")
	}
	c.pending[id] = ch
	c.mu.Unlock()

	payload, err := json.Marshal(cdpRequest{
		ID:     id,
		Method: method,
		Params: params,
	})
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
	return (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(loopbackIP, fmt.Sprintf("%d", port)),
	}).String()
}

func cdpHTTPBase(endpoint string) string {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return ""
	}
	if strings.Contains(ep, "://") {
		u, err := url.Parse(ep)
		if err == nil && u.Host != "" {
			scheme := "http"
			if u.Scheme == "https" || u.Scheme == "wss" {
				scheme = "https"
			}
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

// FetchCDPVersion queries /json/version on a CDP HTTP endpoint.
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

// ListCDPTargets queries /json/list on a CDP HTTP endpoint.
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

// CreateCDPTab opens a new tab via CDP HTTP endpoint (/json/new).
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

// CloseCDPTab closes a tab by target ID via CDP HTTP endpoint.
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

// ActivateCDPTab activates (focuses) a tab by target ID via CDP HTTP endpoint.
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
