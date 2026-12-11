// Package pebbleapi provides the shared typed HTTP client, context discovery,
// and unified policy guard used by both Pebble's MCP server and CLI commands.
package pebbleapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bot-hub/internal/config"
)

const (
	defaultCRUDHTTPTimeout     = 2 * time.Minute
	defaultDialTimeout         = 30 * time.Second
	defaultDialKeepAlive       = 30 * time.Second
	defaultTLSHandshakeTimeout = 10 * time.Second
	defaultExpectContinue      = 1 * time.Second
	defaultIdleConnTimeout     = 90 * time.Second
	defaultCRUDHeaderTimeout   = 60 * time.Second
)

// Client talks to a running Pebble HTTP server on behalf of a bot or operator.
type Client struct {
	hubURL               string
	selfBotID            string
	configPath           string
	httpClient           *http.Client
	longHTTPClient       *http.Client
	policy               Policy
	explicitCoordApprove bool
	hop                  int
	taskID               string
	taskKind             string
	deviceID             string
	rippleID             string
	rippleAlias          string

	mu          sync.Mutex
	cachedToken string
}

// NewClient constructs a Pebble Hub API client, resolving unset fields from
// environment variables and defaults (without scanning workspace files).
func NewClient(opts Options) *Client {
	return newClientResolved(ResolveOptions(opts, ""), opts.CoordinatorCanApprove != nil)
}

// NewClientFromWorkspace constructs a Pebble Hub API client using full
// precedence: flags > PEBBLE_* env > .pebble/context.json > legacy MCP configs.
func NewClientFromWorkspace(explicit Options, cwd string) *Client {
	return newClientResolved(ResolveOptions(explicit, cwd), explicit.CoordinatorCanApprove != nil)
}

func newBaseTransport(responseHeaderTimeout time.Duration) *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   defaultDialTimeout,
			KeepAlive: defaultDialKeepAlive,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       defaultIdleConnTimeout,
		TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
		ExpectContinueTimeout: defaultExpectContinue,
		ResponseHeaderTimeout: responseHeaderTimeout,
	}
}

func newClientResolved(resolved Options, explicitCoordApprove bool) *Client {
	canApprove := false
	if resolved.CoordinatorCanApprove != nil {
		canApprove = *resolved.CoordinatorCanApprove
	}
	hop := 0
	if resolved.Hop != nil {
		hop = *resolved.Hop
	}
	return &Client{
		hubURL:         resolved.HubURL,
		selfBotID:      resolved.BotID,
		configPath:     resolved.ConfigPath,
		httpClient:     &http.Client{Timeout: defaultCRUDHTTPTimeout, Transport: newBaseTransport(defaultCRUDHeaderTimeout)},
		longHTTPClient: &http.Client{Timeout: 0, Transport: newBaseTransport(0)},
		policy: Policy{
			Role:                  resolved.Role,
			CoordinatorCanApprove: canApprove,
			SelfBotID:             resolved.BotID,
			ScopedToken:           strings.HasPrefix(strings.TrimSpace(resolved.Token), ScopedTokenPrefix) || strings.TrimSpace(resolved.TaskID) != "",
		},
		explicitCoordApprove: explicitCoordApprove,
		hop:                  hop,
		taskID:               resolved.TaskID,
		taskKind:             resolved.TaskKind,
		deviceID:             resolved.DeviceID,
		rippleID:             resolved.RippleID,
		rippleAlias:          resolved.RippleAlias,
		cachedToken:          resolved.Token,
	}
}

func (c *Client) HubURL() string     { return c.hubURL }
func (c *Client) SelfBotID() string  { return c.selfBotID }
func (c *Client) ConfigPath() string { return c.configPath }
func (c *Client) Policy() Policy {
	p := c.policy
	if !c.explicitCoordApprove {
		p.CoordinatorCanApprove = config.LookupEnv("PEBBLE_COORDINATOR_CAN_APPROVE", "") == "1"
	}
	return p
}
func (c *Client) Hop() int            { return c.hop }
func (c *Client) TaskID() string      { return c.taskID }
func (c *Client) TaskKind() string    { return c.taskKind }
func (c *Client) DeviceID() string    { return c.deviceID }
func (c *Client) RippleID() string    { return c.rippleID }
func (c *Client) RippleAlias() string { return c.rippleAlias }

// IsSubBotSession reports whether this client is executing inside an interactive
// sub-bot session (worker, Ripple member, or desktop task) rather than a parent
// main bot or scheduled routine.
func (c *Client) IsSubBotSession() bool {
	if c.taskID == "" {
		return false
	}
	return !strings.EqualFold(c.taskKind, "routine")
}

// Check enforces the client's unified Policy for cap.
func (c *Client) Check(cap Capability, actionLabel string) error {
	return c.Policy().Check(cap, actionLabel)
}

// LiveCoordinatorCanApprove returns the current coordinator approval setting
// for this client. When connected to a Hub as a bot (and not pinned by an
// explicit Options.CoordinatorCanApprove), it queries GET /api/bots/{id} so
// runtime toggles take effect without restarting long-lived MCP servers,
// falling back to Policy().CoordinatorCanApprove when unreachable or unset.
func (c *Client) LiveCoordinatorCanApprove(ctx context.Context) bool {
	p := c.Policy()
	if p.IsComputerUse() {
		return false
	}
	fallback := p.CoordinatorCanApprove
	if c.explicitCoordApprove || c.selfBotID == "" || c.hubURL == "" {
		return fallback
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	body, err := c.DoJSON(qctx, http.MethodGet, "/api/bots/"+url.PathEscape(c.selfBotID), nil)
	if err != nil {
		return fallback
	}
	var doc struct {
		CoordinatorCanApprove *bool `json:"coordinatorCanApprove"`
	}
	if json.Unmarshal(body, &doc) == nil && doc.CoordinatorCanApprove != nil {
		return *doc.CoordinatorCanApprove
	}
	return fallback
}

// CheckLive enforces the client's unified Policy for cap, consulting the Hub's
// live coordinator approval flag for CapTaskApprove so runtime toggles work
// without restarting long-lived processes.
func (c *Client) CheckLive(ctx context.Context, cap Capability, actionLabel string) error {
	p := c.Policy()
	if cap == CapTaskApprove && !p.IsComputerUse() && (p.ScopedToken || strings.TrimSpace(p.SelfBotID) != "") {
		p.CoordinatorCanApprove = c.LiveCoordinatorCanApprove(ctx)
	}
	return p.Check(cap, actionLabel)
}

// ResolveBotID returns explicit when non-empty, otherwise the client's SelfBotID.
func (c *Client) ResolveBotID(explicit string) string {
	if id := strings.TrimSpace(explicit); id != "" {
		return id
	}
	return c.selfBotID
}

// APIError is an alias for HTTPStatusError carrying structured Hub error details.
type APIError = HTTPStatusError

// HTTPStatusError represents a non-2xx HTTP status returned by a reachable Hub.
type HTTPStatusError struct {
	StatusCode int
	Message    string
	Code       string
	Conflicts  []string
	Files      []string
	Branch     string
	RawBody    []byte
}

func (e *HTTPStatusError) Error() string {
	base := e.Message
	if base == "" {
		base = fmt.Sprintf("HTTP %d", e.StatusCode)
	}
	var details []string
	if e.Code != "" && (len(e.Conflicts) > 0 || len(e.Files) > 0 || e.Branch != "") {
		details = append(details, "code="+e.Code)
	}
	if e.Branch != "" {
		details = append(details, "branch="+e.Branch)
	}
	if len(e.Conflicts) > 0 {
		details = append(details, "conflicts="+strings.Join(e.Conflicts, ", "))
	}
	if len(e.Files) > 0 {
		details = append(details, "files="+strings.Join(e.Files, ", "))
	}
	if len(details) > 0 {
		return base + " (" + strings.Join(details, "; ") + ")"
	}
	return base
}

func (c *Client) token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Only operator/admin CLI invocations (no bot/task/role scope) may fall back
	// to reading the master http.apiToken from configPath when no token was supplied.
	if c.cachedToken == "" && c.configPath != "" &&
		c.selfBotID == "" && !c.policy.ScopedToken && !c.policy.IsComputerUse() {
		c.cachedToken = config.ReadAPIToken(c.configPath)
	}
	return c.cachedToken
}

func isLongRunningEndpoint(method, path string) bool {
	cleanPath, rawQuery, _ := strings.Cut(path, "?")
	cleanPath = strings.TrimRight(cleanPath, "/")
	if rawQuery != "" {
		if q, err := url.ParseQuery(rawQuery); err == nil {
			if w := strings.TrimSpace(q.Get("wait")); w != "" && w != "0" && !strings.EqualFold(w, "false") {
				return true
			}
		}
	}
	switch {
	case cleanPath == "/api/desktop/task",
		cleanPath == "/api/desktop/takeover/request",
		cleanPath == "/api/desktop/setup",
		cleanPath == "/api/memory/dream",
		cleanPath == "/api/memory/reindex",
		cleanPath == "/api/memory/import/magpie",
		cleanPath == "/api/memory/local-embed/install",
		cleanPath == "/api/update/apply":
		return true
	case strings.HasSuffix(cleanPath, "/wait"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/bots/") && strings.HasSuffix(cleanPath, "/message"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/bots/") && strings.Contains(cleanPath, "/routines/") && strings.HasSuffix(cleanPath, "/run"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/nodes/") && strings.HasSuffix(cleanPath, "/call"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/projects/") &&
		(strings.HasSuffix(cleanPath, "/sync") || strings.HasSuffix(cleanPath, "/attach") || strings.HasSuffix(cleanPath, "/checkout")):
		return true
	default:
		return false
	}
}

func (c *Client) clientForRequest(method, path string) *http.Client {
	if isLongRunningEndpoint(method, path) && c.longHTTPClient != nil {
		return c.longHTTPClient
	}
	return c.httpClient
}

// DoJSON sends a JSON HTTP request to path on the configured Hub, retrying
// once with a refreshed config apiToken on HTTP 401.
func (c *Client) DoJSON(ctx context.Context, method, path string, payload any) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var rawBody []byte
	if payload != nil {
		var err error
		rawBody, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}

	hc := c.clientForRequest(method, path)
	doOnce := func(tok string) (int, []byte, error) {
		var bodyReader io.Reader
		if rawBody != nil {
			bodyReader = bytes.NewReader(rawBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.hubURL+path, bodyReader)
		if err != nil {
			return 0, nil, err
		}
		if rawBody != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("pebble API unreachable at %s (is `pebble serve` running?): %w", c.hubURL, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, b, err
	}

	tok := c.token()
	code, b, err := doOnce(tok)
	if err != nil {
		return nil, err
	}
	if code == http.StatusUnauthorized && c.configPath != "" &&
		tok != "" && !strings.HasPrefix(strings.TrimSpace(tok), ScopedTokenPrefix) &&
		!c.policy.IsComputerUse() {
		if fresh := config.ReadAPIToken(c.configPath); fresh != "" && fresh != tok {
			c.mu.Lock()
			c.cachedToken = fresh
			c.mu.Unlock()
			code, b, err = doOnce(fresh)
			if err != nil {
				return nil, err
			}
		}
	}
	if code >= 300 {
		rawCopy := append([]byte(nil), b...)
		var errObj struct {
			Error     string   `json:"error"`
			Code      string   `json:"code"`
			Conflicts []string `json:"conflicts"`
			Files     []string `json:"files"`
			Branch    string   `json:"branch"`
		}
		if json.Unmarshal(b, &errObj) == nil && (errObj.Error != "" || errObj.Code != "" || len(errObj.Conflicts) > 0 || len(errObj.Files) > 0) {
			msg := strings.TrimSpace(errObj.Error)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", code)
			}
			return nil, &HTTPStatusError{
				StatusCode: code,
				Message:    msg,
				Code:       strings.TrimSpace(errObj.Code),
				Conflicts:  errObj.Conflicts,
				Files:      errObj.Files,
				Branch:     strings.TrimSpace(errObj.Branch),
				RawBody:    rawCopy,
			}
		}
		return nil, &HTTPStatusError{
			StatusCode: code,
			Message:    fmt.Sprintf("HTTP %d: %s", code, strings.TrimSpace(string(b))),
			RawBody:    rawCopy,
		}
	}
	return b, nil
}

// AppendValidateDryRunQuery appends validate=1 and/or dryRun=1 query parameters.
func AppendValidateDryRunQuery(path string, validate, dryRun bool) string {
	q := url.Values{}
	if validate {
		q.Set("validate", "1")
	}
	if dryRun {
		q.Set("dryRun", "1")
	}
	if enc := q.Encode(); enc != "" {
		return path + "?" + enc
	}
	return path
}

// PrettyJSON indents raw JSON bytes, returning raw as a string if invalid JSON.
func PrettyJSON(raw []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return string(raw)
	}
	return buf.String()
}
