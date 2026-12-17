package pebbleapi

import (
	"bot-hub/internal/config"
	"bytes"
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
)

const defaultCRUDHTTPTimeout, defaultDialTimeout, defaultDialKeepAlive, defaultTLSHandshakeTimeout, defaultExpectContinue, defaultIdleConnTimeout, defaultCRUDHeaderTimeout = 2 * time.Minute, 30 * time.Second, 30 * time.Second, 10 * time.Second, 1 * time.Second, 90 * time.Second, 60 * time.Second

var dialRetryBackoffs = []time.Duration{150 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond, 1000 * time.Millisecond, 1500 * time.Millisecond, 2000 * time.Millisecond}

func isDialConnectError(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}
func (c *Client) shouldRetryDialOnRestart() bool {
	if c == nil {
		return false
	}
	return strings.TrimSpace(c.selfBotID) != "" || strings.TrimSpace(c.taskID) != "" || c.policy.ScopedToken
}

type cachedAuthEntry struct {
	token      string
	authHeader string
}

type Client struct {
	hubURL, selfBotID, configPath                                string
	httpClient, longHTTPClient                                   *http.Client
	policy                                                       Policy
	explicitCoordApprove                                         bool
	hop                                                          int
	taskID, taskKind, projectID, deviceID, rippleID, rippleAlias string
	mu                                                           sync.Mutex
	cachedAuth                                                   atomic.Pointer[cachedAuthEntry]
}

func NewClient(opts Options) *Client {
	return newClientResolved(ResolveOptions(opts, ""), opts.CoordinatorCanApprove != nil)
}
func NewClientFromWorkspace(explicit Options, cwd string) *Client {
	return newClientResolved(ResolveOptions(explicit, cwd), explicit.CoordinatorCanApprove != nil)
}
func newBaseTransport(responseHeaderTimeout time.Duration) *http.Transport {
	return &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: defaultDialTimeout, KeepAlive: defaultDialKeepAlive}).DialContext, ForceAttemptHTTP2: true, MaxIdleConns: 100, MaxIdleConnsPerHost: 32, IdleConnTimeout: defaultIdleConnTimeout, TLSHandshakeTimeout: defaultTLSHandshakeTimeout, ExpectContinueTimeout: defaultExpectContinue, ResponseHeaderTimeout: responseHeaderTimeout}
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
	authHdr := ""
	if resolved.Token != "" {
		authHdr = "Bearer " + resolved.Token
	}
	cli := &Client{hubURL: resolved.HubURL, selfBotID: resolved.BotID, configPath: resolved.ConfigPath, httpClient: &http.Client{Timeout: defaultCRUDHTTPTimeout, Transport: newBaseTransport(defaultCRUDHeaderTimeout)}, longHTTPClient: &http.Client{Timeout: 0, Transport: newBaseTransport(0)}, policy: Policy{Role: resolved.Role, CoordinatorCanApprove: canApprove, SelfBotID: resolved.BotID, ScopedToken: strings.HasPrefix(strings.TrimSpace(resolved.Token), ScopedTokenPrefix) || strings.TrimSpace(resolved.TaskID) != ""}, explicitCoordApprove: explicitCoordApprove, hop: hop, taskID: resolved.TaskID, taskKind: resolved.TaskKind, projectID: resolved.ProjectID, deviceID: resolved.DeviceID, rippleID: resolved.RippleID, rippleAlias: resolved.RippleAlias}
	if resolved.Token != "" {
		cli.cachedAuth.Store(&cachedAuthEntry{token: resolved.Token, authHeader: authHdr})
	}
	return cli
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
func (c *Client) IsSubBotSession() bool {
	if c.taskID == "" {
		return false
	}
	return !strings.EqualFold(c.taskKind, "routine")
}
func (c *Client) Check(cap Capability, actionLabel string) error {
	return c.Policy().Check(cap, actionLabel)
}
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
func (c *Client) CheckLive(ctx context.Context, cap Capability, actionLabel string) error {
	p := c.Policy()
	if cap == CapTaskApprove && !p.IsComputerUse() && (p.ScopedToken || strings.TrimSpace(p.SelfBotID) != "") {
		p.CoordinatorCanApprove = c.LiveCoordinatorCanApprove(ctx)
	}
	return p.Check(cap, actionLabel)
}
func (c *Client) ResolveBotID(explicit string) string {
	if id := strings.TrimSpace(explicit); id != "" {
		return id
	}
	return c.selfBotID
}

type APIError = HTTPStatusError
type HTTPStatusError struct {
	StatusCode       int
	Message, Code    string
	Conflicts, Files []string
	Branch           string
	RawBody          []byte
}

func (e *HTTPStatusError) Error() string {
	base := e.Message
	zzSet(base == "", &base, fmt.Sprintf("HTTP %d", e.StatusCode))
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
func isExternalAgentTokenEndpoint(method, reqPath string) bool {
	cleanPath, _, _ := strings.Cut(reqPath, "?")
	cleanPath = strings.TrimRight(cleanPath, "/")
	switch cleanPath {
	case "/api/vault/items", "/api/health", "/api/status":
		return method == http.MethodGet
	case "/api/vault/checkout", "/api/vault/passkey/assert", "/api/vault/otp":
		return method == http.MethodPost
	}
	if strings.HasPrefix(cleanPath, "/api/secrets/") && method == http.MethodDelete {
		seg := strings.TrimPrefix(cleanPath, "/api/secrets/")
		return seg != "" && !strings.Contains(seg, "/") && seg != "." && seg != ".."
	}
	return false
}
func (c *Client) tokenAndAuthHeaderForRequest(method, reqPath string) (string, string) {
	if ent := c.cachedAuth.Load(); ent != nil && ent.token != "" {
		return ent.token, ent.authHeader
	}
	if c.configPath != "" && c.selfBotID == "" && !c.policy.ScopedToken && !c.policy.IsComputerUse() {
		c.mu.Lock()
		ent := c.cachedAuth.Load()
		if ent == nil || ent.token == "" {
			if tok := config.ReadAPIToken(c.configPath); tok != "" {
				ent = &cachedAuthEntry{token: tok, authHeader: "Bearer " + tok}
				c.cachedAuth.Store(ent)
			}
		}
		c.mu.Unlock()
		if ent != nil && ent.token != "" {
			return ent.token, ent.authHeader
		}
	}
	if c.selfBotID == "" && !c.policy.ScopedToken && !c.policy.IsComputerUse() && isExternalAgentTokenEndpoint(method, reqPath) {
		ext := readLocalExternalAgentToken()
		if ext != "" {
			return ext, "Bearer " + ext
		}
		return "", ""
	}
	return "", ""
}

func (c *Client) tokenForRequest(method, reqPath string) string {
	tok, _ := c.tokenAndAuthHeaderForRequest(method, reqPath)
	return tok
}

func queryParamRaw(rawQuery, key string) string {
	for rawQuery != "" {
		var part string
		part, rawQuery, _ = strings.Cut(rawQuery, "&")
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		if k != key {
			if strings.ContainsAny(k, "%+") {
				if uk, err := url.QueryUnescape(k); err == nil && uk == key {
					k = key
				} else {
					continue
				}
			} else {
				continue
			}
		}
		if !hasEq || v == "" {
			return ""
		}
		if strings.ContainsAny(v, "%+") {
			if uv, err := url.QueryUnescape(v); err == nil {
				return uv
			}
		}
		return v
	}
	return ""
}

func isLongRunningEndpoint(method, path string) bool {
	cleanPath, rawQuery, _ := strings.Cut(path, "?")
	if cleanPath = strings.TrimRight(cleanPath, "/"); rawQuery != "" && strings.Contains(rawQuery, "wait") {
		if w := strings.TrimSpace(queryParamRaw(rawQuery, "wait")); w != "" && w != "0" && !strings.EqualFold(w, "false") {
			return true
		}
	}
	switch {
	case cleanPath == "/api/desktop/task", cleanPath == "/api/desktop/takeover/request", cleanPath == "/api/desktop/setup", cleanPath == "/api/memory/dream", cleanPath == "/api/memory/reindex", cleanPath == "/api/memory/import/magpie", cleanPath == "/api/memory/local-embed/install", cleanPath == "/api/update/apply", cleanPath == "/api/vault/checkout":
		return true
	case strings.HasSuffix(cleanPath, "/wait"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/bots/") && (strings.HasSuffix(cleanPath, "/message") || strings.HasSuffix(cleanPath, "/secrets") || strings.HasSuffix(cleanPath, "/tasks") || strings.HasSuffix(cleanPath, "/ripples")):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/bots/") && strings.Contains(cleanPath, "/routines/") && strings.HasSuffix(cleanPath, "/run"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/tasks/") && strings.HasSuffix(cleanPath, "/land"):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/ripples/") && (strings.HasSuffix(cleanPath, "/members") || strings.HasSuffix(cleanPath, "/land")):
		return true
	case method == http.MethodPost && strings.HasPrefix(cleanPath, "/api/nodes/") && strings.HasSuffix(cleanPath, "/call"):
		return true
	case method == http.MethodPost && (cleanPath == "/api/projects" || (strings.HasPrefix(cleanPath, "/api/projects/") && (strings.HasSuffix(cleanPath, "/sync") || strings.HasSuffix(cleanPath, "/attach") || strings.HasSuffix(cleanPath, "/checkout")))):
		return true
	default:
		return false
	}
}
func isCrossBotApprovalEndpoint(method, path, selfBotID string) bool {
	selfBotID = strings.TrimSpace(selfBotID)
	if selfBotID == "" {
		return false
	}
	switch method {
	case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
	default:
		return false
	}
	cleanPath, _, _ := strings.Cut(path, "?")
	cleanPath = strings.TrimRight(cleanPath, "/")
	if cleanPath == "/api/memory" || strings.HasPrefix(cleanPath, "/api/memory/") {
		return true
	}
	if strings.HasPrefix(cleanPath, "/api/bots/trash/") && strings.HasSuffix(cleanPath, "/restore") && method == http.MethodPost {
		return true
	}
	if strings.HasPrefix(cleanPath, "/api/bots/") {
		rest := strings.TrimPrefix(cleanPath, "/api/bots/")
		targetBotID, tail, _ := strings.Cut(rest, "/")
		if targetBotID == "" || targetBotID == selfBotID || strings.EqualFold(targetBotID, "trash") {
			return false
		}
		if tail == "" && (method == http.MethodPatch || method == http.MethodDelete) {
			return true
		}
		if tail == "bootstrap" || tail == "routines" || strings.HasPrefix(tail, "routines/") || (strings.HasPrefix(tail, "attachments/") && strings.HasSuffix(tail, "/materialize")) {
			return true
		}
	}
	return false
}
func (c *Client) clientForRequest(method, path string) *http.Client {
	if (isLongRunningEndpoint(method, path) || isCrossBotApprovalEndpoint(method, path, c.selfBotID)) && c.longHTTPClient != nil {
		return c.longHTTPClient
	}
	return c.httpClient
}
type pooledJSONReqEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var apiReqBufPool = sync.Pool{
	New: func() any {
		p := &pooledJSONReqEncoder{}
		p.buf.Grow(1024)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

var apiRespBufPool = sync.Pool{
	New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
}

func readResponseBodySized(r io.Reader, contentLength int64) ([]byte, error) {
	if contentLength == 0 {
		return []byte{}, nil
	}
	if contentLength > 0 && contentLength <= 16<<20 {
		buf := make([]byte, contentLength)
		n, err := io.ReadFull(r, buf)
		if err == nil {
			return buf, nil
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return buf[:n], nil
		}
		return buf[:n], err
	}
	buf := apiRespBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	_, err := buf.ReadFrom(r)
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	if buf.Cap() <= 256<<10 {
		buf.Reset()
		apiRespBufPool.Put(buf)
	}
	return out, err
}

func (c *Client) DoJSON(ctx context.Context, method, path string, payload any) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var rawBody []byte
	var reqEnc *pooledJSONReqEncoder
	if payload != nil {
		reqEnc = apiReqBufPool.Get().(*pooledJSONReqEncoder)
		reqEnc.buf.Reset()
		if err := reqEnc.enc.Encode(payload); err != nil {
			// json.Encoder retains sticky error state; do not return it to the pool.
			return nil, err
		}
		rawBody = reqEnc.buf.Bytes()
		if len(rawBody) > 0 && rawBody[len(rawBody)-1] == '\n' {
			rawBody = rawBody[:len(rawBody)-1]
		}
		defer func() {
			if reqEnc.buf.Cap() <= 256<<10 {
				reqEnc.buf.Reset()
				apiReqBufPool.Put(reqEnc)
			}
		}()
	}
	hc := c.clientForRequest(method, path)
	fullURL := c.hubURL + path
	doOnce := func(authHdr string) (int, []byte, error) {
		var bodyReader io.Reader
		if rawBody != nil {
			bodyReader = bytes.NewReader(rawBody)
		}
		req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
		if err != nil {
			return 0, nil, err
		}
		if rawBody != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if authHdr != "" {
			req.Header.Set("Authorization", authHdr)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("pebble API unreachable at %s (is `pebble serve` running?): %w", c.hubURL, err)
		}
		defer resp.Body.Close()
		b, err := readResponseBodySized(resp.Body, resp.ContentLength)
		return resp.StatusCode, b, err
	}
	tok, authHdr := c.tokenAndAuthHeaderForRequest(method, path)
	code, b, err := doOnce(authHdr)
	if err != nil && c.shouldRetryDialOnRestart() && isDialConnectError(err) {
		for _, delay := range dialRetryBackoffs {
			if ctx.Err() != nil {
				break
			}
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
			case <-t.C:
			}
			if ctx.Err() != nil {
				break
			}
			if code, b, err = doOnce(authHdr); err == nil || !isDialConnectError(err) {
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if code == http.StatusUnauthorized && c.configPath != "" && tok != "" && !strings.HasPrefix(strings.TrimSpace(tok), ScopedTokenPrefix) && !c.policy.IsComputerUse() {
		if fresh := config.ReadAPIToken(c.configPath); fresh != "" && fresh != tok {
			freshHdr := "Bearer " + fresh
			c.mu.Lock()
			c.cachedAuth.Store(&cachedAuthEntry{token: fresh, authHeader: freshHdr})
			c.mu.Unlock()
			if code, b, err = doOnce(freshHdr); err != nil {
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
			zzSet(msg == "", &msg, fmt.Sprintf("HTTP %d", code))
			return nil, &HTTPStatusError{StatusCode: code, Message: msg, Code: strings.TrimSpace(errObj.Code), Conflicts: errObj.Conflicts, Files: errObj.Files, Branch: strings.TrimSpace(errObj.Branch), RawBody: rawCopy}
		}
		return nil, &HTTPStatusError{StatusCode: code, Message: fmt.Sprintf("HTTP %d: %s", code, strings.TrimSpace(string(b))), RawBody: rawCopy}
	}
	return b, nil
}
func AppendValidateDryRunQuery(path string, validate, dryRun bool) string {
	switch {
	case validate && dryRun:
		return path + "?dryRun=1&validate=1"
	case validate:
		return path + "?validate=1"
	case dryRun:
		return path + "?dryRun=1"
	default:
		return path
	}
}
func PrettyJSON(raw []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return string(raw)
	}
	return buf.String()
}
