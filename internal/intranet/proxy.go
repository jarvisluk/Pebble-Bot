package intranet

import (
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

	"bot-hub/internal/config"
)

type DialTargetFunc func(ctx context.Context, target string, port int) (net.Conn, error)

const (
	sessionCookieName = "__pebble_intranet_tok"
	sessionTicketParam = "__pebble_ticket"
	hubAuthCookieName = "bot_hub_token"
	sessionIdleTTL    = 20 * time.Minute
)

type BrowserSession struct {
	ID         string `json:"id"`
	Target     string `json:"target"`
	DeviceName string `json:"deviceName,omitempty"`
	RemotePort int    `json:"remotePort"`
	LocalPort  int    `json:"localPort"`
	URL        string `json:"url"`
}

type activeBrowserSession struct {
	id         string
	key        string
	target     string
	deviceName string
	remotePort int
	bindHost   string
	localPort  int
	token      string
	ln         net.Listener
	srv        *http.Server
	tr         *http.Transport
	lastUsedNS atomic.Int64
}

func (s *activeBrowserSession) touch() {
	s.lastUsedNS.Store(time.Now().UnixNano())
}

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
	dial DialTargetFunc

	mu       sync.Mutex
	closed   bool
	byKey    map[string]*activeBrowserSession
	byID     map[string]*activeBrowserSession
	stopGCCh chan struct{}
}

func NewSessionManager(dial DialTargetFunc) *SessionManager {
	m := &SessionManager{
		dial:     dial,
		byKey:    make(map[string]*activeBrowserSession),
		byID:     make(map[string]*activeBrowserSession),
		stopGCCh: make(chan struct{}),
	}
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
	cleanTarget := strings.TrimSpace(target)
	if cleanTarget == "" {
		cleanTarget = "local"
	}
	if strings.TrimSpace(bindHost) == "" {
		bindHost = "127.0.0.1"
	}
	if strings.TrimSpace(publicHost) == "" {
		publicHost = "127.0.0.1"
	}
	cleanPath := normalizeBrowserPath(reqPath)
	key := fmt.Sprintf("%s|%d|%s", cleanTarget, remotePort, bindHost)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errors.New("session manager closed")
	}
	if existing, ok := m.byKey[key]; ok {
		existing.touch()
		if deviceName != "" {
			existing.deviceName = deviceName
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
	localPort := ln.Addr().(*net.TCPAddr).Port
	tok := randomHex(16)
	sessID := "ibs_" + randomHex(8)

	sess := &activeBrowserSession{
		id:         sessID,
		key:        key,
		target:     cleanTarget,
		deviceName: strings.TrimSpace(deviceName),
		remotePort: remotePort,
		bindHost:   bindHost,
		localPort:  localPort,
		token:      tok,
		ln:         ln,
	}
	sess.touch()

	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return m.dial(dctx, sess.target, sess.remotePort)
		},
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
	}
	upstreamHost := fmt.Sprintf("localhost:%d", remotePort)
	rp := &httputil.ReverseProxy{
		Transport:     tr,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = upstreamHost
			pr.Out.Host = upstreamHost
			stripInternalCookies(pr.Out)
			if orig := strings.TrimSpace(pr.In.Header.Get("Origin")); orig != "" {
				if u, perr := url.Parse(orig); perr == nil && u.Port() == strconv.Itoa(localPort) {
					pr.Out.Header.Set("Origin", "http://"+upstreamHost)
				}
			}
			if ref := strings.TrimSpace(pr.In.Header.Get("Referer")); ref != "" {
				if u, perr := url.Parse(ref); perr == nil && u.Port() == strconv.Itoa(localPort) {
					u.Scheme = "http"
					u.Host = upstreamHost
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
					h := strings.ToLower(u.Hostname())
					p := u.Port()
					if (h == "localhost" || h == "127.0.0.1" || h == "::1") && (p == strconv.Itoa(remotePort) || p == "") {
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
			renderWaitingPage(w, r, sess.deviceName, sess.target, sess.remotePort, proxyErr)
		},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess.touch()
		if ticket := strings.TrimSpace(r.URL.Query().Get(sessionTicketParam)); ticket != "" {
			if subtle.ConstantTimeCompare([]byte(ticket), []byte(sess.token)) != 1 {
				http.Error(w, "invalid session ticket", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     sessionCookieName,
				Value:    sess.token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			q := r.URL.Query()
			q.Del(sessionTicketParam)
			cleanURL := r.URL.Path
			if cleanURL == "" {
				cleanURL = "/"
			}
			if enc := q.Encode(); enc != "" {
				cleanURL += "?" + enc
			}
			http.Redirect(w, r, cleanURL, http.StatusFound)
			return
		}
		c, cerr := r.Cookie(sessionCookieName)
		if cerr != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(sess.token)) != 1 {
			http.Error(w, "unauthorized intranet preview session", http.StatusForbidden)
			return
		}
		rp.ServeHTTP(w, r)
	})

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}
	sess.srv = srv
	sess.tr = tr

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
	m.byKey[key] = sess
	m.byID[sess.id] = sess
	m.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()

	return buildBrowserSessionView(sess, publicHost, cleanPath), nil
}

func buildBrowserSessionView(sess *activeBrowserSession, publicHost, cleanPath string) *BrowserSession {
	u := url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(publicHost, strconv.Itoa(sess.localPort)),
		Path:   cleanPath,
	}
	rawPath := cleanPath
	var rawQuery, fragment string
	if hashIdx := strings.Index(rawPath, "#"); hashIdx >= 0 {
		fragment = rawPath[hashIdx+1:]
		rawPath = rawPath[:hashIdx]
	}
	if qIdx := strings.Index(rawPath, "?"); qIdx >= 0 {
		rawQuery = rawPath[qIdx+1:]
		rawPath = rawPath[:qIdx]
	}
	u.Path = rawPath
	q, _ := url.ParseQuery(rawQuery)
	q.Set(sessionTicketParam, sess.token)
	u.RawQuery = q.Encode()
	u.Fragment = fragment

	return &BrowserSession{
		ID:         sess.id,
		Target:     sess.target,
		DeviceName: sess.deviceName,
		RemotePort: sess.remotePort,
		LocalPort:  sess.localPort,
		URL:        u.String(),
	}
}

func normalizeBrowserPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "/"
	}
	if strings.HasPrefix(strings.ToLower(p), "http://") || strings.HasPrefix(strings.ToLower(p), "https://") {
		if u, err := url.Parse(p); err == nil {
			out := u.EscapedPath()
			if out == "" {
				out = "/"
			}
			if u.RawQuery != "" {
				out += "?" + u.RawQuery
			}
			if u.Fragment != "" {
				out += "#" + u.Fragment
			}
			return out
		}
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func stripInternalCookies(r *http.Request) {
	rawCookies := r.Header.Values("Cookie")
	if len(rawCookies) == 0 {
		return
	}
	var kept []string
	for _, line := range rawCookies {
		for _, part := range strings.Split(line, ";") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			eq := strings.IndexByte(trimmed, '=')
			name := trimmed
			if eq >= 0 {
				name = strings.TrimSpace(trimmed[:eq])
			}
			if name == sessionCookieName || name == hubAuthCookieName {
				continue
			}
			kept = append(kept, trimmed)
		}
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

func renderWaitingPage(w http.ResponseWriter, r *http.Request, deviceName, target string, port int, proxyErr error) {
	accept := strings.ToLower(r.Header.Get("Accept"))
	if !strings.Contains(accept, "text/html") && r.Method != http.MethodGet {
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

	label := strings.TrimSpace(deviceName)
	if label == "" {
		label = target
	}
	code := ErrCodePortUnreachable
	var ie *IntranetError
	if errors.As(proxyErr, &ie) && ie.Code != "" {
		code = ie.Code
	}

	title := "Waiting for local web service"
	detail := fmt.Sprintf("%s · port %d is not responding right now. This tab will automatically reload once the service starts.", label, port)
	autoReload := true
	if code == ErrCodeIntranetDisabled {
		title = "Web service access is turned off"
		detail = fmt.Sprintf("%s has turned off peer access to local web services in Settings.", label)
		autoReload = false
	} else if code == ErrCodePortBlocked {
		title = "Port is restricted"
		detail = fmt.Sprintf("Port %d on %s is protected by Pebble security rules.", port, label)
		autoReload = false
	}

	reloadScript := ""
	if autoReload {
		reloadScript = `<script>setTimeout(function(){window.location.reload();},1800);</script>`
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>:root{color-scheme:light dark}body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#f6f5f3;color:#1d1c1a;padding:24px;box-sizing:border-box}@media(prefers-color-scheme:dark){body{background:#121214;color:#eceae6}.card{background:#1c1c1e!important}.sub{color:#9a9893!important}}.card{max-width:420px;width:100%%;background:#ffffff;border-radius:20px;padding:24px}.hd{font-size:17px;font-weight:600;margin:0 0 8px}.sub{font-size:14px;line-height:1.5;color:#6b6863;margin:0}</style>%s</head><body><div class="card"><h1 class="hd">%s</h1><p class="sub">%s</p></div></body></html>`,
		html.EscapeString(title),
		reloadScript,
		html.EscapeString(title),
		html.EscapeString(detail),
	)
}

type ForwardStatus string

const (
	ForwardStatusListening ForwardStatus = "listening"
	ForwardStatusDisabled  ForwardStatus = "disabled"
	ForwardStatusPortInUse ForwardStatus = "port_in_use"
	ForwardStatusError     ForwardStatus = "error"
)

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
	cfg         config.PortForwardConfig
	ln          net.Listener
	cancel      context.CancelFunc
	done        chan struct{}
	status      ForwardStatus
	errCode     string
	errMsg      string
	activeConns atomic.Int64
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

	mu     sync.Mutex
	closed bool
	order  []string
	byID   map[string]*activeForward
}

func NewForwardManager(dial DialTargetFunc, isPortDenied func(int) bool) *ForwardManager {
	return &ForwardManager{
		dial:         dial,
		isPortDenied: isPortDenied,
		byID:         make(map[string]*activeForward),
	}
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

	nextIDs := make(map[string]config.PortForwardConfig, len(rules))
	nextOrder := make([]string, 0, len(rules))
	for _, r := range rules {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			continue
		}
		r.ID = id
		nextIDs[id] = r
		nextOrder = append(nextOrder, id)
	}

	var toStop []*activeForward
	for id, existing := range m.byID {
		nr, keep := nextIDs[id]
		if !keep || !sameForwardSpec(existing.cfg, nr) || (nr.IsEnabled() && existing.status != ForwardStatusListening) {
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
	return a.IsEnabled() == b.IsEnabled() &&
		strings.TrimSpace(a.Target) == strings.TrimSpace(b.Target) &&
		a.RemotePort == b.RemotePort &&
		a.LocalPort == b.LocalPort
}

func (m *ForwardManager) startOneLocked(rule config.PortForwardConfig) *activeForward {
	af := &activeForward{cfg: rule}
	if !rule.IsEnabled() {
		af.status = ForwardStatusDisabled
		return af
	}
	if !IsValidPort(rule.LocalPort) || !IsValidPort(rule.RemotePort) {
		af.status = ForwardStatusError
		af.errCode = ErrCodeInvalidPort
		af.errMsg = "invalid port number"
		return af
	}
	if m.isPortDenied != nil && m.isPortDenied(rule.LocalPort) {
		af.status = ForwardStatusPortInUse
		af.errCode = ErrCodePortBlocked
		af.errMsg = "local port is reserved by Pebble"
		return af
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", rule.LocalPort))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "address already in use") {
			af.status = ForwardStatusPortInUse
			af.errCode = ErrCodePortInUse
			af.errMsg = fmt.Sprintf("local port %d is already in use", rule.LocalPort)
		} else {
			af.status = ForwardStatusError
			af.errCode = "listen_failed"
			af.errMsg = err.Error()
		}
		return af
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	af.ln = ln
	af.cancel = cancel
	af.done = done
	af.status = ForwardStatusListening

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
	items := make([]*activeForward, 0, len(m.order))
	for _, id := range m.order {
		if af, ok := m.byID[id]; ok {
			items = append(items, af)
		}
	}
	m.mu.Unlock()

	out := make([]ForwardView, 0, len(items))
	for _, af := range items {
		devName := ""
		if resolveDeviceName != nil {
			devName = resolveDeviceName(af.cfg.Target)
		}
		localURL := ""
		if af.cfg.LocalPort > 0 && af.status == ForwardStatusListening {
			localURL = fmt.Sprintf("http://localhost:%d", af.cfg.LocalPort)
		}
		out = append(out, ForwardView{
			ID:          af.cfg.ID,
			Name:        af.cfg.Name,
			Target:      af.cfg.Target,
			DeviceName:  devName,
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
	return out
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
