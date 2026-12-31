package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/node"
	"bot-hub/internal/protocol"
	"bot-hub/internal/terminal"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type terminalWSClientMsg struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}
type terminalWSServerMsg struct {
	Type     string `json:"type"`
	Data     string `json:"data,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Reason   string `json:"reason,omitempty"`
}
type TerminalTarget struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Local  bool   `json:"local,omitempty"`
	HostID string `json:"hostId,omitempty"`
	OS     string `json:"os,omitempty"`
	Arch   string `json:"arch,omitempty"`
	Online bool   `json:"online"`
	Kind   string `json:"kind,omitempty"`
}

func (s *HTTPServer) handleTerminalTargets(w http.ResponseWriter, r *http.Request) {
	selfHostID := strings.TrimSpace(s.selfHostID())
	localHostName := cmp.Or(s.localDeviceDisplayName(), selfHostID)
	selfTargetID, selfKind := "local", "local"
	if selfHostID != "" {
		selfTargetID, selfKind = "host:"+selfHostID, "host"
	}
	targets, seen := []TerminalTarget{{ID: selfTargetID, Name: localHostName, Local: true, HostID: selfHostID, OS: runtime.GOOS, Arch: runtime.GOARCH, Online: true, Kind: selfKind}}, map[string]bool{"local": true, strings.ToLower(selfTargetID): true}
	if selfHostID != "" {
		seen[strings.ToLower(selfHostID)], seen["host:"+strings.ToLower(selfHostID)] = true, true
	}
	peerHostIDs := make(map[string]bool)
	for _, peer := range s.configuredPeerHosts() {
		if peer.ID == "" || strings.EqualFold(peer.ID, selfHostID) {
			continue
		}
		peerHostIDs[strings.ToLower(peer.ID)] = true
		peerTarget := "host:" + peer.ID
		if seen[strings.ToLower(peerTarget)] {
			continue
		}
		seen[strings.ToLower(peerTarget)], seen[strings.ToLower(peer.ID)] = true, true
		peerName := cmp.Or(strings.TrimSpace(peer.Label), peer.ID)
		peerOnline := s.hub == nil || s.hub.IsPeerHostOnline(peer.ID)
		targets = append(targets, TerminalTarget{ID: peerTarget, Name: peerName, Local: false, HostID: peer.ID, Online: peerOnline, Kind: "peer"})
	}
	if s.nodes() != nil {
		for _, n := range s.nodes().List() {
			if !n.Connected {
				continue
			}
			lowerID := strings.ToLower(strings.TrimSpace(n.ID))
			if lowerID == "" || peerHostIDs[lowerID] || seen[lowerID] {
				continue
			}
			if protocol.EffectivePriorityTier(n.PriorityTier) == protocol.PeerPriorityClientOnly {
				continue
			}
			if !slices.Contains(n.Permissions, node.PermExec) {
				continue
			}
			if s.hub == nil || !s.hub.HasRemoteMeshPeer(n.ID) {
				continue
			}
			seen[lowerID] = true
			name := cmp.Or(strings.TrimSpace(n.Name), n.ID)
			targets = append(targets, TerminalTarget{ID: n.ID, Name: name, Local: false, HostID: n.ID, OS: n.OS, Arch: n.Arch, Online: true, Kind: "node"})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": targets})
}

type peerWSTerminalBackend struct {
	conn         *websocket.Conn
	release      func()
	peer         config.SyncPeerConfig
	remoteTermID string
	server       *HTTPServer
	pr           *io.PipeReader
	pw           *io.PipeWriter
	writeMu      sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	waitCh        chan struct{}
	gotRemoteExit bool
	exitCode      int
	exitErr       error
	closeOnce     sync.Once
}

func newPeerWSTerminalBackend(s *HTTPServer, peer config.SyncPeerConfig, remoteTermID string, conn *websocket.Conn, release func()) *peerWSTerminalBackend {
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	b := &peerWSTerminalBackend{conn: conn, release: release, peer: peer, remoteTermID: remoteTermID, server: s, pr: pr, pw: pw, ctx: ctx, cancel: cancel, waitCh: make(chan struct{})}
	go b.readPump()
	return b
}
func (b *peerWSTerminalBackend) readPump() {
	defer close(b.waitCh)
	defer func() { _ = b.pw.Close() }()
	for {
		_, data, err := b.conn.Read(b.ctx)
		if err != nil {
			b.exitErr = err
			return
		}
		var msg terminalWSServerMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "output":
			if msg.Data == "" {
				continue
			}
			decoded, derr := base64.StdEncoding.DecodeString(msg.Data)
			if derr != nil || len(decoded) == 0 {
				continue
			}
			if _, werr := b.pw.Write(decoded); werr != nil {
				return
			}
		case "exit":
			b.gotRemoteExit = true
			if msg.ExitCode != nil {
				b.exitCode = *msg.ExitCode
			}
			return
		case "disconnected":
			b.exitErr = terminal.NewDisconnectError(cmp.Or(strings.TrimSpace(msg.Reason), "host_offline"), nil)
			return
		}
	}
}
func (b *peerWSTerminalBackend) Read(p []byte) (int, error) { return b.pr.Read(p) }
func (b *peerWSTerminalBackend) writeFrame(msg terminalWSClientMsg) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(b.ctx, 5*time.Second)
	defer cancel()
	return b.conn.Write(wctx, websocket.MessageText, raw)
}
func (b *peerWSTerminalBackend) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := b.writeFrame(terminalWSClientMsg{Type: "input", Data: string(p)}); err != nil {
		return 0, err
	}
	return len(p), nil
}
func (b *peerWSTerminalBackend) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return nil
	}
	return b.writeFrame(terminalWSClientMsg{Type: "resize", Cols: cols, Rows: rows})
}
func (b *peerWSTerminalBackend) Wait() (int, error) {
	<-b.waitCh
	if !b.gotRemoteExit {
		var discErr *terminal.DisconnectError
		if errors.As(b.exitErr, &discErr) {
			return 0, b.exitErr
		}
		return 0, terminal.NewDisconnectError("host_offline", b.exitErr)
	}
	return b.exitCode, b.exitErr
}
func (b *peerWSTerminalBackend) Close() error {
	var err error
	b.closeOnce.Do(func() {
		b.cancel()
		_ = b.pw.Close()
		if _ = b.pr.Close(); b.conn != nil {
			err = b.conn.Close(websocket.StatusNormalClosure, "")
		}
		if b.release != nil {
			b.release()
		}
		if b.server != nil && b.remoteTermID != "" {
			go func(srv *HTTPServer, peer config.SyncPeerConfig, remoteID string) {
				dctx, dcancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer dcancel()
				cli, baseURL, token, cleanup, derr := srv.dialPeerHTTP(dctx, peer, 4*time.Second)
				if derr != nil {
					return
				}
				defer cleanup()
				req, rerr := http.NewRequestWithContext(dctx, http.MethodDelete, baseURL+"/api/terminals/"+url.PathEscape(remoteID), nil)
				if rerr != nil {
					return
				}
				req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				if resp, rerr := cli.Do(req); rerr == nil && resp != nil {
					_ = resp.Body.Close()
				}
			}(b.server, b.peer, b.remoteTermID)
		}
	})
	return err
}
func (s *HTTPServer) openPeerTerminal(ctx context.Context, botID string, req hub.CreateTerminalRequest) (*terminal.OpenResult, error) {
	rawTarget := strings.TrimSpace(req.Target)
	if rawTarget == "" {
		return nil, nil
	}
	hostID := rawTarget
	if strings.HasPrefix(strings.ToLower(hostID), "host:") {
		hostID = strings.TrimSpace(hostID[len("host:"):])
	}
	peer, ok := s.findPeerHost(hostID)
	if !ok {
		return nil, nil
	}
	cli, baseURL, token, cleanup, err := s.dialPeerHTTP(ctx, peer, 12*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to peer %s: %w", peer.ID, err)
	}
	defer cleanup()
	forwardBody := map[string]any{"target": "host:" + peer.ID}
	if tid := strings.TrimSpace(req.TaskID); tid != "" {
		forwardBody["taskId"] = tid
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		forwardBody["title"] = title
	}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		forwardBody["cwd"] = cwd
	}
	if req.Cols > 0 {
		forwardBody["cols"] = req.Cols
	}
	if req.Rows > 0 {
		forwardBody["rows"] = req.Rows
	}
	payload, err := json.Marshal(forwardBody)
	if err != nil {
		return nil, err
	}
	endpoint := baseURL + "/api/bots/" + url.PathEscape(botID) + "/terminals"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	if token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := cli.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("create terminal on peer %s: %w", peer.ID, err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errObj struct {
			Error string `json:"error"`
		}
		if _ = json.Unmarshal(bodyBytes, &errObj); strings.TrimSpace(errObj.Error) != "" {
			return nil, fmt.Errorf("peer %s: %s", peer.ID, errObj.Error)
		}
		return nil, fmt.Errorf("peer %s returned HTTP %d", peer.ID, resp.StatusCode)
	}
	var created struct {
		Terminal terminal.SessionInfo `json:"terminal"`
	}
	if err := json.Unmarshal(bodyBytes, &created); err != nil || strings.TrimSpace(created.Terminal.ID) == "" {
		return nil, fmt.Errorf("invalid terminal response from peer %s", peer.ID)
	}
	wsPath := fmt.Sprintf("/api/terminals/%s/ws?proto=%d", url.PathEscape(created.Terminal.ID), protocol.CurrentProtocol)
	wsConn, _, releaseWS, err := s.dialPeerWebSocketConfig(ctx, peer, wsPath, nil)
	if err != nil {
		return nil, fmt.Errorf("attach terminal stream on peer %s: %w", peer.ID, err)
	}
	wsConn.SetReadLimit(1 << 20)
	peerName := cmp.Or(strings.TrimSpace(peer.Label), peer.ID)
	backend, title := newPeerWSTerminalBackend(s, peer, created.Terminal.ID, wsConn, releaseWS), strings.TrimSpace(req.Title)
	title = cmp.Or(title, peerName)
	return &terminal.OpenResult{Backend: backend, Target: "host:" + peer.ID, TargetName: peerName, Cwd: created.Terminal.Cwd, Shell: created.Terminal.Shell, Title: title}, nil
}
func (s *HTTPServer) handleListBotTerminals(w http.ResponseWriter, r *http.Request) {
	botID := strings.TrimSpace(r.PathValue("id"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if p.BotID != "" && p.BotID != botID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot list terminals for another bot"})
			return
		}
	}
	if _, ok := s.hub.GetBot(botID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "bot not found"})
		return
	}
	items := s.hub.Terminals().List(botID)
	writeJSON(w, http.StatusOK, map[string]any{"terminals": items})
}
func (s *HTTPServer) handleCreateBotTerminal(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot create interactive terminals"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	var req hub.CreateTerminalRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	info, err := s.hub.CreateTerminal(botID, req)
	if err != nil {
		writeTerminalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminal": info})
}
func (s *HTTPServer) handleRunBotTerminal(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot execute in interactive terminals"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	var req hub.RunInTerminalRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	info, err := s.hub.RunCommandInTerminal(botID, req)
	if err != nil {
		writeTerminalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminal": info})
}
func (s *HTTPServer) handleTerminalExec(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot write to interactive terminals"})
		return
	}
	termID := strings.TrimSpace(r.PathValue("termId"))
	var req struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	sess, ok := s.hub.Terminals().Get(termID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "terminal session not found"})
		return
	}
	if err := sess.ExecCommand(req.Command); err != nil {
		writeTerminalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terminal": sess.Info()})
}
func (s *HTTPServer) handleTerminalHandback(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot hand back interactive terminals"})
		return
	}
	termID := strings.TrimSpace(r.PathValue("termId"))
	var req hub.HandbackTerminalRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	res, err := s.hub.HandbackTerminal(r.Context(), termID, req)
	if err != nil {
		writeTerminalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleTerminalOutput(w http.ResponseWriter, r *http.Request) {
	termID := strings.TrimSpace(r.PathValue("termId"))
	sess, ok := s.hub.Terminals().Get(termID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "terminal session not found"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if p.BotID != "" && p.BotID != sess.BotID() {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot token cannot read another bot's terminal"})
			return
		}
	}
	tailLines := 120
	if raw := strings.TrimSpace(r.URL.Query().Get("tail")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 1000 {
			tailLines = n
		}
	}
	text, seq, truncated := sess.ReadOutput(tailLines, 32*1024)
	writeJSON(w, http.StatusOK, map[string]any{"terminal": sess.Info(), "output": text, "seq": seq, "truncated": truncated})
}
func (s *HTTPServer) handleDeleteTerminal(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot delete interactive terminals"})
		return
	}
	termID := strings.TrimSpace(r.PathValue("termId"))
	if err := s.hub.Terminals().Delete(termID); err != nil {
		writeTerminalErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "scoped bot tokens cannot attach to interactive terminals"})
		return
	}
	termID := strings.TrimSpace(r.PathValue("termId"))
	sess, ok := s.hub.Terminals().Get(termID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "terminal session not found"})
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.Close(websocket.StatusNormalClosure, "")
	wsCtx, wsCancel := context.WithCancel(r.Context())
	defer wsCancel()
	resetCh := s.sseResetChan()
	go func() {
		select {
		case <-resetCh:
			wsCancel()
			_ = conn.Close(websocket.StatusPolicyViolation, "token rotated")
		case <-wsCtx.Done():
		}
	}()
	replay, outCh, doneCh, unsub := sess.Subscribe()
	defer unsub()
	writeMsg := func(msg terminalWSServerMsg) error {
		b, merr := json.Marshal(msg)
		if merr != nil {
			return merr
		}
		wctx, cancel := context.WithTimeout(wsCtx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	if len(replay) > 0 {
		if err := writeMsg(terminalWSServerMsg{Type: "output", Data: base64.StdEncoding.EncodeToString(replay)}); err != nil {
			return
		}
	}
	writeTerminalEnd := func(info terminal.SessionInfo) error {
		if info.Status == terminal.StatusDisconnected {
			return writeMsg(terminalWSServerMsg{
				Type:   "disconnected",
				Reason: cmp.Or(strings.TrimSpace(info.DisconnectReason), "host_offline"),
			})
		}
		return writeMsg(terminalWSServerMsg{Type: "exit", ExitCode: info.ExitCode})
	}
	if !sess.IsRunning() {
		_ = writeTerminalEnd(sess.Info())
	}
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		pingTicker := time.NewTicker(25 * time.Second)
		defer pingTicker.Stop()
		exitSent := !sess.IsRunning()
		for {
			select {
			case <-wsCtx.Done():
				return
			case chunk, open := <-outCh:
				if !open {
					if !exitSent {
						_ = writeTerminalEnd(sess.Info())
					}
					return
				}
				if len(chunk) == 0 {
					continue
				}
				if err := writeMsg(terminalWSServerMsg{Type: "output", Data: base64.StdEncoding.EncodeToString(chunk)}); err != nil {
					wsCancel()
					return
				}
			case <-doneCh:
				if !exitSent {
					exitSent = true
					_ = writeTerminalEnd(sess.Info())
				}
				doneCh = nil
			case <-pingTicker.C:
				pctx, cancel := context.WithTimeout(wsCtx, 5*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil {
					wsCancel()
					return
				}
			}
		}
	}()
	for {
		_, data, err := conn.Read(wsCtx)
		if err != nil {
			wsCancel()
			break
		}
		var msg terminalWSClientMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "input":
			if msg.Data != "" {
				_ = sess.WriteInput([]byte(msg.Data))
			}
		case "resize":
			if msg.Cols > 0 && msg.Rows > 0 {
				_ = sess.Resize(msg.Cols, msg.Rows)
			}
		case "clear":
			sess.ClearDisplay()
		}
	}
	<-writeDone
}
func writeTerminalErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, terminal.ErrSessionNotFound):
		status = http.StatusNotFound
	case errors.Is(err, terminal.ErrSessionClosed), errors.Is(err, terminal.ErrManagerClosed):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
