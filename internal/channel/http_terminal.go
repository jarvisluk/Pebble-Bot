package channel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"bot-hub/internal/hub"
	"bot-hub/internal/terminal"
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
	writeJSON(w, http.StatusOK, map[string]any{
		"terminal":  sess.Info(),
		"output":    text,
		"seq":       seq,
		"truncated": truncated,
	})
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

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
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
		if err := writeMsg(terminalWSServerMsg{
			Type: "output",
			Data: base64.StdEncoding.EncodeToString(replay),
		}); err != nil {
			return
		}
	}
	if !sess.IsRunning() {
		info := sess.Info()
		_ = writeMsg(terminalWSServerMsg{Type: "exit", ExitCode: info.ExitCode})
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
						info := sess.Info()
						_ = writeMsg(terminalWSServerMsg{Type: "exit", ExitCode: info.ExitCode})
					}
					return
				}
				if len(chunk) == 0 {
					continue
				}
				if err := writeMsg(terminalWSServerMsg{
					Type: "output",
					Data: base64.StdEncoding.EncodeToString(chunk),
				}); err != nil {
					wsCancel()
					return
				}
			case <-doneCh:
				if !exitSent {
					exitSent = true
					info := sess.Info()
					_ = writeMsg(terminalWSServerMsg{Type: "exit", ExitCode: info.ExitCode})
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
