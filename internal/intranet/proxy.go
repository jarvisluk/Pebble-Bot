package intranet

import (
	"bot-hub/internal/config"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type DialTargetFunc func(ctx context.Context, target string, port int) (net.Conn, error)

const sessionCookieName, sessionTicketParam, hubAuthCookieName, sessionIdleTTL = "__pebble_intranet_tok", "__pebble_ticket", "bot_hub_token", 20 * time.Minute

type proxyBufPool struct{ pool sync.Pool }

func (p *proxyBufPool) Get() []byte {
	if v := p.pool.Get(); v != nil {
		return *(v.(*[]byte))
	}
	return make([]byte, 32*1024)
}

func (p *proxyBufPool) Put(b []byte) {
	if cap(b) >= 32*1024 && cap(b) <= 64*1024 {
		b = b[:cap(b)]
		p.pool.Put(&b)
	}
}

var sharedProxyBufferPool = &proxyBufPool{}

type BrowserSession struct {
	ID         string `json:"id"`
	Target     string `json:"target"`
	DeviceName string `json:"deviceName,omitempty"`
	RemotePort int    `json:"remotePort"`
	LocalPort  int    `json:"localPort"`
	URL        string `json:"url"`
}
type activeBrowserSession struct {
	id, key, target string
	deviceName      atomic.Pointer[string]
	remotePort      int
	bindHost        string
	localPort       int
	token           string
	ln              net.Listener
	srv             *http.Server
	tr              *http.Transport
	lastUsedNS      atomic.Int64
}

func (s *activeBrowserSession) getDeviceName() string {
	if p := s.deviceName.Load(); p != nil {
		return *p
	}
	return ""
}

func (s *activeBrowserSession) setDeviceName(name string) {
	if name == "" {
		return
	}
	if cur := s.deviceName.Load(); cur != nil && *cur == name {
		return
	}
	s.deviceName.Store(&name)
}

func (s *activeBrowserSession) touch() { s.lastUsedNS.Store(time.Now().UnixNano()) }
func (s *activeBrowserSession) close() {
	if s.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = s.srv.Shutdown(ctx)
		cancel()
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
	if s.tr != nil {
		s.tr.CloseIdleConnections()
	}
}

type SessionManager struct {
	dial        DialTargetFunc
	mu          sync.Mutex
	closed      bool
	byKey, byID map[string]*activeBrowserSession
	stopGCCh    chan struct{}
}

func NewSessionManager(dial DialTargetFunc) *SessionManager {
	m := &SessionManager{dial: dial, byKey: make(map[string]*activeBrowserSession), byID: make(map[string]*activeBrowserSession), stopGCCh: make(chan struct{})}
	go m.gcLoop()
	return m
}
func (m *SessionManager) gcLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopGCCh:
			return
		case <-ticker.C:
			m.evictIdle(sessionIdleTTL)
		}
	}
}
func (m *SessionManager) evictIdle(ttl time.Duration) {
	cutoff := time.Now().Add(-ttl).UnixNano()
	var stale []*activeBrowserSession
	m.mu.Lock()
	for _, sess := range m.byID {
		if sess.lastUsedNS.Load() < cutoff {
			delete(m.byID, sess.id)
			delete(m.byKey, sess.key)
			stale = append(stale, sess)
		}
	}
	m.mu.Unlock()
	for _, sess := range stale {
		sess.close()
	}
}
func (m *SessionManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopGCCh)
	all := make([]*activeBrowserSession, 0, len(m.byID))
	for id, sess := range m.byID {
		all = append(all, sess)
		delete(m.byID, id)
	}
	m.byKey = make(map[string]*activeBrowserSession)
	m.mu.Unlock()
	for _, sess := range all {
		sess.close()
	}
}
func (m *SessionManager) OpenOrReuse(target, deviceName string, remotePort int, bindHost, publicHost, reqPath string) (*BrowserSession, error) {
	if m == nil {
		return nil, errors.New("session manager unavailable")
	}
	if !IsValidPort(remotePort) {
		return nil, &IntranetError{Code: ErrCodeInvalidPort, Message: "invalid port number"}
	}
	cleanTarget := cmp.Or(strings.TrimSpace(target), "local")
	zzSet(strings.TrimSpace(bindHost) == "", &bindHost, "127.0.0.1")
	zzSet(strings.TrimSpace(publicHost) == "", &publicHost, "127.0.0.1")
	cleanPath, key := normalizeBrowserPath(reqPath), fmt.Sprintf("%s|%d|%s", cleanTarget, remotePort, bindHost)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("session manager closed")
	}
	if existing, ok := m.byKey[key]; ok {
		existing.touch()
		if deviceName != "" {
			existing.setDeviceName(deviceName)
		}
		out := buildBrowserSessionView(existing, publicHost, cleanPath)
		m.mu.Unlock()
		return out, nil
	}
	m.mu.Unlock()
	ln, err := net.Listen("tcp", net.JoinHostPort(bindHost, "0"))
	if err != nil {
		return nil, err
	}
	localPort, tok, sessID := ln.Addr().(*net.TCPAddr).Port, randomHex(16), "ibs_"+randomHex(8)
	sess := &activeBrowserSession{id: sessID, key: key, target: cleanTarget, remotePort: remotePort, bindHost: bindHost, localPort: localPort, token: tok, ln: ln}
	sess.setDeviceName(strings.TrimSpace(deviceName))
	sess.touch()
	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return m.dial(dctx, sess.target, sess.remotePort)
		},
		MaxIdleConns: 32, MaxIdleConnsPerHost: 16, IdleConnTimeout: 60 * time.Second,
	}
	upstreamHost := fmt.Sprintf("localhost:%d", remotePort)
	upstreamOrigin := "http://" + upstreamHost
	localPortStr := strconv.Itoa(localPort)
	remotePortStr := strconv.Itoa(remotePort)
	tokenBytes := []byte(sess.token)
	rp := &httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1, BufferPool: sharedProxyBufferPool,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", upstreamHost, upstreamHost
			stripInternalCookies(pr.Out)
			if orig := strings.TrimSpace(pr.In.Header.Get("Origin")); orig != "" {
				if u, perr := url.Parse(orig); perr == nil && u.Port() == localPortStr {
					pr.Out.Header.Set("Origin", upstreamOrigin)
				}
			}
			if ref := strings.TrimSpace(pr.In.Header.Get("Referer")); ref != "" {
				if u, perr := url.Parse(ref); perr == nil && u.Port() == localPortStr {
					u.Scheme, u.Host = "http", upstreamHost
					pr.Out.Header.Set("Referer", u.String())
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp == nil {
				return nil
			}
			resp.Header.Del("X-Frame-Options")
			if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
				if u, perr := url.Parse(loc); perr == nil {
					h, p := strings.ToLower(u.Hostname()), u.Port()
					if (h == "localhost" || h == "127.0.0.1" || h == "::1") && (p == remotePortStr || p == "") {
						rel := u.RequestURI()
						if u.Fragment != "" {
							rel += "#" + u.Fragment
						}
						resp.Header.Set("Location", rel)
					}
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
			renderWaitingPage(w, r, sess.getDeviceName(), sess.target, sess.remotePort, proxyErr)
		},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess.touch()
		if r.URL.RawQuery != "" && strings.Contains(r.URL.RawQuery, sessionTicketParam) {
			if ticket := strings.TrimSpace(r.URL.Query().Get(sessionTicketParam)); ticket != "" {
				if subtle.ConstantTimeCompare([]byte(ticket), tokenBytes) != 1 {
					http.Error(w, "invalid session ticket", http.StatusForbidden)
					return
				}
				http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: sess.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
				q := r.URL.Query()
				q.Del(sessionTicketParam)
				cleanURL := r.URL.Path
				cleanURL = cmp.Or(cleanURL, "/")
				if enc := q.Encode(); enc != "" {
					cleanURL += "?" + enc
				}
				http.Redirect(w, r, cleanURL, http.StatusFound)
				return
			}
		}
		if !hasValidSessionCookie(r, sessionCookieName, tokenBytes) {
			http.Error(w, "unauthorized intranet preview session", http.StatusForbidden)
			return
		}
		rp.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 15 * time.Second}
	sess.srv, sess.tr = srv, tr
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		sess.close()
		return nil, errors.New("session manager closed")
	}
	if raced, ok := m.byKey[key]; ok {
		m.mu.Unlock()
		sess.close()
		raced.touch()
		return buildBrowserSessionView(raced, publicHost, cleanPath), nil
	}
	m.byKey[key], m.byID[sess.id] = sess, sess
	m.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return buildBrowserSessionView(sess, publicHost, cleanPath), nil
}
func buildBrowserSessionView(sess *activeBrowserSession, publicHost, cleanPath string) *BrowserSession {
	u, rawPath := url.URL{Scheme: "http", Host: net.JoinHostPort(publicHost, strconv.Itoa(sess.localPort)), Path: cleanPath}, cleanPath
	var rawQuery, fragment string
	if hashIdx := strings.Index(rawPath, "#"); hashIdx >= 0 {
		fragment, rawPath = rawPath[hashIdx+1:], rawPath[:hashIdx]
	}
	if qIdx := strings.Index(rawPath, "?"); qIdx >= 0 {
		rawQuery, rawPath = rawPath[qIdx+1:], rawPath[:qIdx]
	}
	u.Path = rawPath
	q, _ := url.ParseQuery(rawQuery)
	q.Set(sessionTicketParam, sess.token)
	u.RawQuery = q.Encode()
	u.Fragment = fragment
	return &BrowserSession{ID: sess.id, Target: sess.target, DeviceName: sess.getDeviceName(), RemotePort: sess.remotePort, LocalPort: sess.localPort, URL: u.String()}
}
func normalizeBrowserPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "/"
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		if u, err := url.Parse(p); err == nil {
			out := u.EscapedPath()
			if out = cmp.Or(out, "/"); u.RawQuery != "" {
				out += "?" + u.RawQuery
			}
			if u.Fragment != "" {
				out += "#" + u.Fragment
			}
			return out
		}
	}
	zzSet(!strings.HasPrefix(p, "/"), &p, "/"+p)
	return p
}
func hasValidSessionCookie(r *http.Request, name string, tokenBytes []byte) bool {
	if r == nil || len(tokenBytes) == 0 {
		return false
	}
	lines := r.Header["Cookie"]
	if len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		for rem := line; len(rem) > 0; {
			var part string
			if idx := strings.IndexByte(rem, ';'); idx >= 0 {
				part, rem = rem[:idx], rem[idx+1:]
			} else {
				part, rem = rem, ""
			}
			part = strings.TrimSpace(part)
			if len(part) <= len(name) {
				continue
			}
			eq := strings.IndexByte(part, '=')
			if eq < 0 {
				continue
			}
			k := strings.TrimSpace(part[:eq])
			if k != name {
				continue
			}
			val := strings.TrimSpace(part[eq+1:])
			if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			// Match net/http's Request.Cookie semantics: returns the first matching cookie.
			return len(val) == len(tokenBytes) && subtle.ConstantTimeCompare([]byte(val), tokenBytes) == 1
		}
	}
	return false
}
func stripInternalCookies(r *http.Request) {
	rawCookies := r.Header["Cookie"]
	if len(rawCookies) == 0 {
		return
	}
	hasInternal := false
	for _, line := range rawCookies {
		if strings.Contains(line, sessionCookieName) || strings.Contains(line, hubAuthCookieName) {
			hasInternal = true
			break
		}
	}
	if !hasInternal {
		return
	}
	var stackBuf [128]byte
	out := stackBuf[:0]
	for _, line := range rawCookies {
		for rem := line; len(rem) > 0; {
			var part string
			if idx := strings.IndexByte(rem, ';'); idx >= 0 {
				part, rem = rem[:idx], rem[idx+1:]
			} else {
				part, rem = rem, ""
			}
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			name := trimmed
			if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
				name = strings.TrimSpace(trimmed[:eq])
			}
			if name == sessionCookieName || name == hubAuthCookieName {
				continue
			}
			if len(out) > 0 {
				out = append(out, ';', ' ')
			}
			out = append(out, trimmed...)
		}
	}
	if len(out) == 0 {
		r.Header.Del("Cookie")
	} else {
		r.Header["Cookie"] = []string{string(out)}
	}
}
func renderWaitingPage(w http.ResponseWriter, r *http.Request, deviceName, target string, port int, proxyErr error) {
	if accept := strings.ToLower(r.Header.Get("Accept")); !strings.Contains(accept, "text/html") && r.Method != http.MethodGet {
		code := ErrCodePortUnreachable
		var ie *IntranetError
		if errors.As(proxyErr, &ie) && ie.Code != "" {
			code = ie.Code
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(w, `{"error":%q,"code":%q}`, proxyErr.Error(), code)
		return
	}
	label, code := cmp.Or(strings.TrimSpace(deviceName), target), ErrCodePortUnreachable
	var ie *IntranetError
	if errors.As(proxyErr, &ie) && ie.Code != "" {
		code = ie.Code
	}
	title, detail, autoReload := "Waiting for local web service", fmt.Sprintf("%s · port %d is not responding right now. This tab will automatically reload once the service starts.", label, port), true
	if code == ErrCodeIntranetDisabled {
		title, detail, autoReload = "Web service access is turned off", fmt.Sprintf("%s has turned off peer access to local web services in Settings.", label), false
	} else if code == ErrCodePortBlocked {
		title, detail, autoReload = "Port is restricted", fmt.Sprintf("Port %d on %s is protected by Pebble security rules.", port, label), false
	}
	reloadScript := ""
	zzSet(autoReload, &reloadScript, `<script>setTimeout(function(){window.location.reload();},1800);</script>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#f6f5f3;color:#1d1c1a;padding:24px;box-sizing:border-box}@media(prefers-color-scheme:dark){body{background:#121214;color:#eceae6}.card{background:#1c1c1e!important}.sub{color:#9a9893!important}}.card{max-width:420px;width:100%%;background:#ffffff;border-radius:20px;padding:24px}.hd{font-size:17px;font-weight:600;margin:0 0 8px}.sub{font-size:14px;line-height:1.5;color:#6b6863;margin:0}</style>%s</head><body><div class="card"><h1 class="hd">%s</h1><p class="sub">%s</p></div></body></html>`, html.EscapeString(title), reloadScript, html.EscapeString(title), html.EscapeString(detail))
}

type ForwardStatus string

const ForwardStatusListening, ForwardStatusDisabled, ForwardStatusPortInUse, ForwardStatusError ForwardStatus = "listening", "disabled", "port_in_use", "error"

type ForwardView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name,omitempty"`
	Target      string        `json:"target"`
	DeviceName  string        `json:"deviceName,omitempty"`
	RemotePort  int           `json:"remotePort"`
	LocalPort   int           `json:"localPort"`
	Enabled     bool          `json:"enabled"`
	Status      ForwardStatus `json:"status"`
	Code        string        `json:"code,omitempty"`
	Error       string        `json:"error,omitempty"`
	LocalURL    string        `json:"localUrl,omitempty"`
	ActiveConns int64         `json:"activeConns,omitempty"`
}
type activeForward struct {
	cfg             config.PortForwardConfig
	ln              net.Listener
	cancel          context.CancelFunc
	done            chan struct{}
	status          ForwardStatus
	errCode, errMsg string
	activeConns     atomic.Int64
}

func (f *activeForward) stop() {
	if f.cancel != nil {
		f.cancel()
	}
	if f.ln != nil {
		_ = f.ln.Close()
	}
	if f.done != nil {
		select {
		case <-f.done:
		case <-time.After(time.Second):
		}
	}
}

type ForwardManager struct {
	dial         DialTargetFunc
	isPortDenied func(int) bool
	mu           sync.Mutex
	closed       bool
	order        []string
	byID         map[string]*activeForward
}

func NewForwardManager(dial DialTargetFunc, isPortDenied func(int) bool) *ForwardManager {
	return &ForwardManager{dial: dial, isPortDenied: isPortDenied, byID: make(map[string]*activeForward)}
}
func (m *ForwardManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	old := make([]*activeForward, 0, len(m.byID))
	for id, af := range m.byID {
		old = append(old, af)
		delete(m.byID, id)
	}
	m.order = nil
	m.mu.Unlock()
	for _, af := range old {
		af.stop()
	}
}
func (m *ForwardManager) ActiveLocalPorts() map[int]bool {
	out := make(map[int]bool)
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, af := range m.byID {
		if af.status == ForwardStatusListening && af.cfg.LocalPort > 0 {
			out[af.cfg.LocalPort] = true
		}
	}
	return out
}
func (m *ForwardManager) SyncRules(rules []config.PortForwardConfig) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	nextIDs, nextOrder := make(map[string]config.PortForwardConfig, len(rules)), make([]string, 0, len(rules))
	for _, r := range rules {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			continue
		}
		r.ID = id
		nextIDs[id], nextOrder = r, append(nextOrder, id)
	}
	var toStop []*activeForward
	for id, existing := range m.byID {
		if nr, keep := nextIDs[id]; !keep || !sameForwardSpec(existing.cfg, nr) || (nr.IsEnabled() && existing.status != ForwardStatusListening) {
			toStop = append(toStop, existing)
			delete(m.byID, id)
		} else {
			existing.cfg.Name = nr.Name
		}
	}
	m.mu.Unlock()
	for _, st := range toStop {
		st.stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.order = nextOrder
	for _, id := range nextOrder {
		if _, already := m.byID[id]; already {
			continue
		}
		rule := nextIDs[id]
		m.byID[id] = m.startOneLocked(rule)
	}
}
func sameForwardSpec(a, b config.PortForwardConfig) bool {
	return a.IsEnabled() == b.IsEnabled() && strings.TrimSpace(a.Target) == strings.TrimSpace(b.Target) && a.RemotePort == b.RemotePort && a.LocalPort == b.LocalPort
}
func (m *ForwardManager) startOneLocked(rule config.PortForwardConfig) *activeForward {
	af := &activeForward{cfg: rule}
	if !rule.IsEnabled() {
		af.status = ForwardStatusDisabled
		return af
	}
	if !IsValidPort(rule.LocalPort) || !IsValidPort(rule.RemotePort) {
		af.status, af.errCode, af.errMsg = ForwardStatusError, ErrCodeInvalidPort, "invalid port number"
		return af
	}
	if m.isPortDenied != nil && m.isPortDenied(rule.LocalPort) {
		af.status, af.errCode, af.errMsg = ForwardStatusPortInUse, ErrCodePortBlocked, "local port is reserved by Pebble"
		return af
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", rule.LocalPort))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "address already in use") {
			af.status, af.errCode, af.errMsg = ForwardStatusPortInUse, ErrCodePortInUse, fmt.Sprintf("local port %d is already in use", rule.LocalPort)
		} else {
			af.status, af.errCode, af.errMsg = ForwardStatusError, "listen_failed", err.Error()
		}
		return af
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	af.ln, af.cancel, af.done, af.status = ln, cancel, done, ForwardStatusListening
	go func() {
		defer close(done)
		for {
			clientConn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			af.activeConns.Add(1)
			go func(cc net.Conn) {
				defer af.activeConns.Add(-1)
				defer func() { _ = cc.Close() }()
				if tc, ok := cc.(*net.TCPConn); ok {
					_ = tc.SetNoDelay(true)
				}
				dctx, dcancel := context.WithTimeout(ctx, 8*time.Second)
				upstream, derr := m.dial(dctx, rule.Target, rule.RemotePort)
				dcancel()
				if derr != nil {
					return
				}
				SpliceConns(cc, upstream)
			}(clientConn)
		}
	}()
	return af
}
func (m *ForwardManager) Snapshot(resolveDeviceName func(target string) string) []ForwardView {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	out := make([]ForwardView, 0, len(m.order))
	for _, id := range m.order {
		if af, ok := m.byID[id]; ok {
			localURL := ""
			if af.cfg.LocalPort > 0 && af.status == ForwardStatusListening {
				localURL = "http://localhost:" + strconv.Itoa(af.cfg.LocalPort)
			}
			out = append(out, ForwardView{
				ID:          af.cfg.ID,
				Name:        af.cfg.Name,
				Target:      af.cfg.Target,
				RemotePort:  af.cfg.RemotePort,
				LocalPort:   af.cfg.LocalPort,
				Enabled:     af.cfg.IsEnabled(),
				Status:      af.status,
				Code:        af.errCode,
				Error:       af.errMsg,
				LocalURL:    localURL,
				ActiveConns: af.activeConns.Load(),
			})
		}
	}
	m.mu.Unlock()
	if resolveDeviceName != nil {
		for i := range out {
			out[i].DeviceName = resolveDeviceName(out[i].Target)
		}
	}
	return out
}
func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
