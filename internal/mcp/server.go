package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"bot-hub/internal/config"
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/protocol"
)

const (
	ToolsetCore = "core"
	ToolsetFull = "full"

	defaultMaxRPCFrameBytes = 8 * 1024 * 1024
	defaultMaxConcurrentRPC = 32
)

var errRPCFrameTooLarge = errors.New("JSON-RPC frame exceeds maximum size")

type ServerOptions struct {
	HubURL     string
	SelfBotID  string
	ConfigPath string
	Token      string
	Cwd        string
	Toolset    string
}

type Server struct {
	client        *pebbleapi.Client
	toolset       string
	maxFrameBytes int
	maxConcurrent int
	toolHandler   func(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool)
}

func NewServer(hubURL, selfBotID string) *Server {
	return NewServerWithOptions(ServerOptions{
		HubURL:    hubURL,
		SelfBotID: selfBotID,
	})
}

func NewServerWithConfig(hubURL, selfBotID, configPath string) *Server {
	return NewServerWithOptions(ServerOptions{
		HubURL:     hubURL,
		SelfBotID:  selfBotID,
		ConfigPath: configPath,
	})
}

func NewServerWithOptions(opts ServerOptions) *Server {
	client := pebbleapi.NewClientFromWorkspace(pebbleapi.Options{
		HubURL:     opts.HubURL,
		BotID:      opts.SelfBotID,
		ConfigPath: opts.ConfigPath,
		Token:      opts.Token,
	}, opts.Cwd)
	return &Server{
		client:  client,
		toolset: resolveToolset(opts.Toolset),
	}
}

func resolveToolset(explicit string) string {
	v := strings.ToLower(strings.TrimSpace(explicit))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(config.LookupEnv("PEBBLE_MCP_TOOLSET", "BOT_HUB_MCP_TOOLSET")))
	}
	if v == ToolsetFull {
		return ToolsetFull
	}
	return ToolsetCore
}

func CoreToolNames() []string {
	return []string{
		"send_message",
		"message_bot",
		"recall_memory",
		"read_memory",
		"save_memory",
		"search_history",
		"recall_session",
		"open_stage",
		"send_card",
		"desktop_task",
		"request_takeover",
		"request_secret",
	}
}

func FullToolNames() []string {
	return []string{
		"send_message",
		"message_bot",
		"recall_memory",
		"read_memory",
		"save_memory",
		"forget_memory",
		"search_history",
		"recall_session",
		"open_stage",
		"send_card",
		"desktop_task",
		"request_takeover",
		"request_secret",
		"node_exec",
		"node_file",
		"task_spawn",
		"task_status",
		"task_read",
		"task_send",
		"task_cancel",
		"task_diff",
		"task_land",
		"task_rollback",
		"task_update",
		"ripple_start",
		"ripple_status",
		"ripple_add",
		"ripple_post",
		"ripple_read",
		"ripple_model",
		"ripple_land",
		"ripple_retire",
		"ripple_close",
	}
}

func ComputerUseToolNames() []string {
	return []string{
		"node_exec",
		"node_file",
		"request_takeover",
		"request_secret",
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func readRPCFrame(br *bufio.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxRPCFrameBytes
	}
	var buf []byte
	overflow := false
	for {
		chunk, err := br.ReadSlice('\n')
		part := chunk
		if !errors.Is(err, bufio.ErrBufferFull) {
			part = bytes.TrimRight(chunk, "\r\n")
		}
		if !overflow {
			if len(buf)+len(part) > maxBytes {
				overflow = true
				buf = nil
			} else if len(part) > 0 {
				buf = append(buf, part...)
			}
		}
		if err == nil {
			if overflow {
				return nil, errRPCFrameTooLarge
			}
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if overflow {
				return nil, errRPCFrameTooLarge
			}
			if len(buf) > 0 {
				return buf, nil
			}
			return nil, io.EOF
		}
		return nil, err
	}
}

func canonicalRPCID(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return "s:" + s, true
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return "r:" + buf.String(), true
	}
	return "r:" + string(trimmed), true
}

func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	maxBytes := s.maxFrameBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxRPCFrameBytes
	}
	maxConc := s.maxConcurrent
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrentRPC
	}

	serveCtx, serveCancel := context.WithCancel(ctx)
	defer serveCancel()

	br := bufio.NewReaderSize(r, 64*1024)
	sem := make(chan struct{}, maxConc)

	var (
		writeMu    sync.Mutex
		writeErrMu sync.Mutex
		writeErr   error
	)
	recordWriteErr := func(err error) {
		if err == nil {
			return
		}
		writeErrMu.Lock()
		if writeErr == nil {
			writeErr = err
		}
		writeErrMu.Unlock()
		serveCancel()
	}
	writeResp := func(resp rpcResponse) error {
		b, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		writeMu.Lock()
		_, err = w.Write(b)
		writeMu.Unlock()
		return err
	}

	type inFlightReq struct {
		cancel context.CancelFunc
	}
	var inFlightMu sync.Mutex
	inFlight := make(map[string][]*inFlightReq)
	registerInFlight := func(idKey string, entry *inFlightReq) {
		inFlightMu.Lock()
		inFlight[idKey] = append(inFlight[idKey], entry)
		inFlightMu.Unlock()
	}
	unregisterInFlight := func(idKey string, entry *inFlightReq) {
		inFlightMu.Lock()
		list := inFlight[idKey]
		for i, cur := range list {
			if cur == entry {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(inFlight, idKey)
		} else {
			inFlight[idKey] = list
		}
		inFlightMu.Unlock()
	}
	cancelInFlight := func(rawParams json.RawMessage) {
		var params struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(rawParams, &params) != nil {
			return
		}
		idKey, ok := canonicalRPCID(params.RequestID)
		if !ok {
			return
		}
		inFlightMu.Lock()
		entries := append([]*inFlightReq(nil), inFlight[idKey]...)
		inFlightMu.Unlock()
		for _, entry := range entries {
			entry.cancel()
		}
	}

	type frameResult struct {
		raw []byte
		err error
	}
	frameCh := make(chan frameResult)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			raw, err := readRPCFrame(br, maxBytes)
			select {
			case frameCh <- frameResult{raw: raw, err: err}:
			case <-done:
				return
			}
			if err != nil && !errors.Is(err, errRPCFrameTooLarge) {
				return
			}
		}
	}()

	var (
		wg      sync.WaitGroup
		readErr error
	)

readLoop:
	for {
		if serveCtx.Err() != nil {
			break
		}
		var res frameResult
		select {
		case <-serveCtx.Done():
			break readLoop
		case res = <-frameCh:
		}
		rawLine, err := res.raw, res.err
		if errors.Is(err, io.EOF) {
			break
		}
		if serveCtx.Err() != nil {
			break
		}
		if errors.Is(err, errRPCFrameTooLarge) {
			if encErr := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32600, Message: fmt.Sprintf("request exceeds maximum frame size (%d bytes)", maxBytes)},
			}); encErr != nil {
				recordWriteErr(encErr)
				break
			}
			continue
		}
		if err != nil {
			readErr = err
			serveCancel()
			break
		}
		line := strings.TrimSpace(string(rawLine))
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if encErr := writeResp(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			}); encErr != nil {
				recordWriteErr(encErr)
				break
			}
			continue
		}

		idKey, hasID := canonicalRPCID(req.ID)
		if !hasID {
			if req.Method == "notifications/cancelled" {
				cancelInFlight(req.Params)
			}
			continue
		}

		reqCtx, reqCancel := context.WithCancel(serveCtx)
		entry := &inFlightReq{cancel: reqCancel}
		registerInFlight(idKey, entry)

		wg.Add(1)
		go func(req rpcRequest, idKey string, entry *inFlightReq, reqCtx context.Context, reqCancel context.CancelFunc) {
			defer wg.Done()
			defer reqCancel()
			defer unregisterInFlight(idKey, entry)

			if req.Method != "ping" {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-reqCtx.Done():
					return
				}
			}

			resp := s.handle(reqCtx, req)
			if reqCtx.Err() != nil {
				return
			}
			if werr := writeResp(resp); werr != nil {
				recordWriteErr(werr)
			}
		}(req, idKey, entry, reqCtx, reqCancel)
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	writeErrMu.Lock()
	werr := writeErr
	writeErrMu.Unlock()
	if werr != nil {
		return werr
	}
	return readErr
}

func (s *Server) handle(ctx context.Context, req rpcRequest) (resp rpcResponse) {
	defer func() {
		if r := recover(); r != nil {
			id := req.ID
			if len(id) == 0 {
				id = json.RawMessage("null")
			}
			resp = rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error: &rpcError{
					Code:    -32603,
					Message: fmt.Sprintf("internal error: %v", r),
				},
			}
		}
	}()

	switch req.Method {
	case "initialize":
		ver := strings.TrimSpace(protocol.AppVersion)
		if ver == "" {
			ver = "0.1.0"
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    config.MCPServerName,
					"version": ver,
				},
			},
		}

	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": s.visibleTools(ctx)},
		}

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
			}
		}
		text, isErr := s.callTool(ctx, params.Name, params.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": text},
				},
				"isError": isErr,
			},
		}

	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)},
		}
	}
}

func toolDefinitions() []map[string]any {
	defs := []map[string]any{
		{
			"name":        "send_message",
			"description": "Optionally send an explicit visible message (text, local images, and/or files) to the user in Pebble. In direct user chat, your final post-tool text reply is already shown automatically; call send_message when attaching local images/files, posting a mid-turn update before finishing, or notifying the user from a background routine/webhook.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{
						"type":        "string",
						"description": "Markdown text to show to the user (supports headings, tables, code blocks, lists, task lists, blockquotes, inline formatting, math, footnotes, and links; send local images via the images parameter rather than Markdown image syntax). Optional if images or files are provided.",
					},
					"images": map[string]any{
						"type":        "array",
						"description": "Optional list of images to attach (either local file paths relative to workspace or absolute, or objects with path and alt).",
						"items": map[string]any{
							"anyOf": []map[string]any{
								{"type": "string"},
								{
									"type": "object",
									"properties": map[string]any{
										"path": map[string]any{
											"type":        "string",
											"description": "Local image file path (png/jpg/gif/webp).",
										},
										"alt": map[string]any{
											"type":        "string",
											"description": "Optional alt description.",
										},
									},
									"required": []string{"path"},
								},
							},
						},
					},
					"files": map[string]any{
						"type":        "array",
						"description": "Optional list of files to attach (either local file paths relative to workspace or absolute, or objects with path and optional name).",
						"items": map[string]any{
							"anyOf": []map[string]any{
								{"type": "string"},
								{
									"type": "object",
									"properties": map[string]any{
										"path": map[string]any{
											"type":        "string",
											"description": "Local file path.",
										},
										"name": map[string]any{
											"type":        "string",
											"description": "Optional display filename.",
										},
									},
									"required": []string{"path"},
								},
							},
						},
					},
				},
			},
		},
		{
			"name":        "message_bot",
			"description": "Send a message to another bot in Pebble and return its reply (or dispatch asynchronously when async=true). Both bots' chat timelines will record the collaboration.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Target bot ID to send the message to.",
					},
					"message": map[string]any{
						"type":        "string",
						"description": "The message or task to send to the target bot.",
					},
					"async": map[string]any{
						"type":        "boolean",
						"description": "Optional. When true, dispatch asynchronously as a background task and return immediately with taskId.",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"queue", "steer"},
						"description": "Optional delivery mode when the target bot is busy. Default is 'queue'. Use 'steer' to inject urgent guidance at the next tool boundary (or front of queue if steering is unsupported).",
					},
				},
				"required": []string{"botId", "message"},
			},
		},
		{
			"name":        "node_exec",
			"description": "Execute a shell command on a connected remote computer node (requires the node's 'exec' permission).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target node ID. Omit when only one remote node is connected.",
					},
					"command": map[string]any{
						"type":        "string",
						"description": "Shell command to run on the remote computer.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional working directory on the remote computer (supports ~/).",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds (default 60, max 300).",
					},
				},
				"required": []string{"command"},
			},
		},
		{
			"name":        "node_file",
			"description": "Read, write, or list files on a connected remote computer node (requires the node's 'files' permission).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target node ID. Omit when only one remote node is connected.",
					},
					"op": map[string]any{
						"type":        "string",
						"enum":        []string{"read", "write", "list"},
						"description": "Operation: read, write, or list.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "File or directory path on the remote computer (supports ~/).",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "File content to write (for op='write').",
					},
					"append": map[string]any{
						"type":        "boolean",
						"description": "Append instead of overwriting (for op='write').",
					},
				},
				"required": []string{"op", "path"},
			},
		},
		{
			"name":        "desktop_task",
			"description": "Delegate a multi-step desktop GUI or web/browser task to an isolated lightweight computer-use worker (runs on the configured low-cost desktopModel; returns desktop_model_not_configured if unset—inspect models with `pebble settings models`, explain your recommendation briefly in chat, and call `send_card` with `kind: 'settings'` and `settings: [{key: 'desktop.harness', value: ...}, {key: 'desktop.model', value: ...}]` so the user sees all real Settings options with your pick pre-selected and can apply in one click). Use mode='desktop' (default) for visible desktop GUI or takeover-ready visible browser tasks, or mode='browser' for background/headless web browsing and scraping without locking the visible screen. Prefer async=true for mode='desktop' or multi-step UI tasks that may require human takeover (login/QR/2FA/CAPTCHA/payment), so the parent turn does not hold an MCP tool call open while waiting on the user; reserve sync (async=false) for quick checks that must return immediately inline.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"goal": map[string]any{
						"type":        "string",
						"description": "Clear description of the desktop GUI or web/browser goal to accomplish.",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"desktop", "browser"},
						"description": "Execution mode: 'desktop' (default, locks visible screen for GUI or takeover-ready visible browser) or 'browser' (background/headless or tab-attached web task without locking the screen).",
					},
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Target desktop ('local', 'virtual:<slot>', remote node ID, or '<nodeId>:virtual:<slot>'). Omit to use this bot's bound screen or the active desktop target.",
					},
					"app": map[string]any{
						"type":        "string",
						"description": "Optional application name involved.",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds.",
					},
					"async": map[string]any{
						"type":        "boolean",
						"description": "Optional (default false; recommended true for visible mode='desktop' or login/takeover-prone UI flows). When true, launch the worker in the background and return {taskId, status, target, mode, message} immediately without blocking this turn or hitting outer MCP tool-call timeouts.",
					},
				},
				"required": []string{"goal"},
			},
		},
		{
			"name":        "request_takeover",
			"description": "Pause automation and request a human to handle an interactive step (such as QR login, 2FA/OTP code, CAPTCHA, or payment confirmation) via the live Remote Desktop view. Registers the takeover request immediately and resumes execution automatically once the user clicks 'Done & Resume AI' — stop calling further tools and end your turn right after calling this.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"reason": map[string]any{
						"type":        "string",
						"description": "Clear explanation shown to the user describing what to do on the screen.",
					},
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target desktop ('local', 'virtual:<slot>', or remote node ID). Omit to use this bot's bound screen.",
					},
					"app": map[string]any{
						"type":        "string",
						"description": "Optional application name involved in the takeover.",
					},
				},
				"required": []string{"reason"},
			},
		},
		{
			"name":        "request_secret",
			"description": "Ask the user for sensitive credentials (website login, 2FA/OTP code, sudo password, SSH key, API token, pairing code) via a private secret card that never enters chat history or LLM context. Writes to a 0600 file on the local Hub or target remote node (delivery='file', default) or returns a one-time secretRef for Pebble settings. For sudo: use delivery='file' and run `sudo -S -p '' <cmd> < \"$file\"`. For website login: pass preset='website_login', url, and fields=[email/username, password]; if the user prefers logging in via browser/desktop, status='takeover_requested' is returned so you can call request_takeover. Always run `pebble secret revoke <secretId>` when finished.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"label": map[string]any{
						"type":        "string",
						"description": "Short title shown on the secret card (required unless passing value/values directly).",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "One-sentence explanation of why this credential is needed.",
					},
					"preset": map[string]any{
						"type":        "string",
						"enum":        []string{"website_login", "terminal_secret", "otp", "api_token"},
						"description": "Optional card preset controlling autofill and UI hints.",
					},
					"delivery": map[string]any{
						"type":        "string",
						"enum":        []string{"file", "secretRef"},
						"description": "Delivery mode: 'file' (default; writes 0600 temp file on target node) or 'secretRef' (one-time reference for Pebble settings). Always 'file' when fields or value are used or inside computer_use workers.",
					},
					"nodeId": map[string]any{
						"type":        "string",
						"description": "Optional target node ID where the 0600 file should be written (omit or 'local' for Hub host).",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Optional http/https login URL for website_login cards (displayed with host chip and optional 1Password matching).",
					},
					"placeholder": map[string]any{
						"type":        "string",
						"description": "Optional input placeholder for single-field prompts.",
					},
					"multiline": map[string]any{
						"type":        "boolean",
						"description": "Optional (single-field only): render multiline monospace input with local file import (for SSH keys/certificates).",
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "Optional list of 1-8 fields for multi-field prompts (e.g. username + password).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"name":        map[string]any{"type": "string"},
								"label":       map[string]any{"type": "string"},
								"kind":        map[string]any{"type": "string", "enum": []string{"username", "email", "password", "otp", "token", "text"}},
								"secret":      map[string]any{"type": "boolean"},
								"placeholder": map[string]any{"type": "string"},
								"required":    map[string]any{"type": "boolean"},
							},
							"required": []string{"name"},
						},
					},
					"ttlSec": map[string]any{
						"type":        "integer",
						"description": "Optional temp file/ref lifetime in seconds (default 1800 = 30 min, max 86400 = 24h).",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Optional timeout waiting for user submission in seconds (default 600, max 3600).",
					},
					"value": map[string]any{
						"type":        "string",
						"description": "Optional escape hatch: if the user already pasted a secret in chat, store it directly into a 0600 file without prompting.",
					},
					"clientRequestId": map[string]any{
						"type":        "string",
						"description": "Optional idempotency key to avoid duplicate cards on retry.",
					},
					"allowTakeover": map[string]any{
						"type":        "boolean",
						"description": "Optional override for showing the 'Switch to remote desktop' button.",
					},
				},
			},
		},
		{
			"name":        "recall_session",
			"description": "Read sliced messages from a prior or active session (yours or another accessible bot's). Defaults to the most recent archived session ('previous') and last 20 messages with length protection.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"sessionId": map[string]any{
						"type":        "string",
						"description": "Target session ID (Hub ses_... ID or runtimeSessionId). Omit or pass 'previous' for the latest archived session, or 'active' for the current main session.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot when sessionId is 'previous' or omitted).",
					},
					"tail": map[string]any{
						"type":        "integer",
						"description": "Return the last N messages (default 20, max 100).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Zero-based start offset for forward pagination.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Page size when paginating with offset (default 20, max 100).",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional keyword filter inside the session (returns matched messages with surrounding context).",
					},
					"maxChars": map[string]any{
						"type":        "integer",
						"description": "Per-message character limit before truncation (default 2000).",
					},
					"messageId": map[string]any{
						"type":        "string",
						"description": "Fetch the complete untruncated text of a single clipped message ID.",
					},
				},
			},
		},
		{
			"name":        "search_history",
			"description": "Full-text search across historical and active conversation sessions (yours or another accessible bot's). Use this to find older discussions, then call recall_session(sessionId) if you need the full surrounding context.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query text (substring or keyword phrase).",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Optional target bot ID (defaults to this bot; pass '*' to search all accessible bots).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of matching snippets to return (default 10, max 100).",
					},
					"before": map[string]any{
						"type":        "string",
						"description": "Optional ISO-8601 timestamp upper bound (exclusive).",
					},
					"after": map[string]any{
						"type":        "string",
						"description": "Optional ISO-8601 timestamp lower bound (inclusive).",
					},
					"sessionId": map[string]any{
						"type":        "string",
						"description": "Optional session ID filter.",
					},
					"maxChars": map[string]any{
						"type":        "integer",
						"description": "Optional max characters per snippet excerpt (default 320).",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "open_stage",
			"description": "Submit a side-tab item to the user's Single-Bot Stage UI and post a clickable jump card in chat. By default autoOpen is false (the user clicks the jump card or topbar Stage button to jump to fullscreen; set autoOpen=true only when explicitly asked to jump immediately). Use kind='file' (or 'files' with path) to submit a file preview tab, kind='files' without path for the workspace browser, kind='task' with taskId for a child task detail tab, kind='ripple' with rippleId for a Ripple board tab, or kind='desktop' for Remote Desktop.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"file", "files", "desktop", "task", "ripple", "browser", "artifact", "mcp-app"},
						"description": "Stage tab kind to submit.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Workspace-relative file path (for kind='file' or 'files').",
					},
					"taskId": map[string]any{
						"type":        "string",
						"description": "Child BotTask ID (for kind='task').",
					},
					"rippleId": map[string]any{
						"type":        "string",
						"description": "Ripple ID (for kind='ripple').",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional custom tab title.",
					},
					"subtitle": map[string]any{
						"type":        "string",
						"description": "Optional short subtitle shown on the chat jump card.",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Optional URL (for browser/artifact).",
					},
					"target": map[string]any{
						"type":        "string",
						"description": "Optional desktop target ID (for kind='desktop', defaults to 'local').",
					},
					"autoOpen": map[string]any{
						"type":        "boolean",
						"description": "If true, immediately switch the client into fullscreen Stage if not already open. Defaults to false (posts jump card and updates latest tab indicator).",
					},
				},
				"required": []string{"kind"},
			},
		},
		{
			"name":        "send_card",
			"description": "Post a compact persistent interactive card into chat. For helping the user change ANY Pebble setting (desktop.*, defaults.*, bot.*, sessionContext.*, bot.sessionContext.*, memory.*, node.*, general.sharedUserMd, update.*), prefer kind='settings' with `settings: [{key, value, target?}]` — the client embeds real native Settings controls showing ALL available options pre-selected with your recommended value, and auto-adds Dismiss/Apply buttons. Keep explanations concise in normal chat text rather than stuffing prose or redundant fields into the card.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"settings", "confirm", "choice", "config", "info"},
						"description": "Card kind (auto-defaults to 'settings' when settings[] is provided, otherwise 'confirm').",
					},
					"badge": map[string]any{
						"type":        "string",
						"description": "Optional short eyebrow label (omit for settings cards).",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Required concise card headline (keep short, e.g. 'Browser sub-model').",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional brief note (avoid duplicating your chat reply; leave empty on settings cards).",
					},
					"settings": map[string]any{
						"type":        "array",
						"description": "Real Pebble setting rows rendered with native Settings controls exposing all available options, pre-filled with your recommended value. Supported keys: desktop.harness, desktop.model, defaults.harness, defaults.model, defaults.models.<harness>, defaults.permissionMode, bot.harness, bot.model, bot.permissionMode, bot.browserMode, bot.desktopTarget, bot.projectTarget, bot.workspaceSandbox, bot.privateSessions, bot.coordinatorCanApprove, bot.name, bot.description, bot.allowedProjects, sessionContext.* / bot.sessionContext.* (autoRotate, showContextStats, recentMessages, minRotateTokens, seedMaxChars, fallbackTtlSec, contextWindowTokens, autoCompact, autoCompactThresholdPct, autoCompactHarnesses), memory.* (enabled, coexistence, snapshotMaxChars, disableClaudeAutoMemory, dream.enabled, dream.dailyAt, dream.model, dream.minNewMessages, embedding.enabled, embedding.provider, embedding.localModel, embedding.idleTimeoutSec, embedding.mirrorUrl, embedding.baseUrl, embedding.model), node.priorityTier, node.priorityWeight, general.sharedUserMd, update.* (autoCheck, autoFollowPeers, interval, channel, proxy).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"key":     map[string]any{"type": "string", "description": "Canonical Pebble setting key (e.g. desktop.model, bot.permissionMode)."},
								"value":   map[string]any{"description": "Recommended value pre-selected in the native control (string, boolean, integer, or string[])."},
								"target":  map[string]any{"type": "string", "description": "Optional target bot ID for bot.* keys (defaults to current bot)."},
								"label":   map[string]any{"type": "string", "description": "Optional custom row label override."},
								"harness": map[string]any{"type": "string", "description": "Optional fixed harness ID for model pickers."},
							},
							"required": []string{"key", "value"},
						},
					},
					"fields": map[string]any{
						"type":        "array",
						"description": "Optional read-only key-value metadata rows (for non-settings cards).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"label": map[string]any{"type": "string"},
								"value": map[string]any{"type": "string"},
								"mono":  map[string]any{"type": "boolean"},
							},
							"required": []string{"label", "value"},
						},
					},
					"options": map[string]any{
						"type":        "array",
						"description": "Optional selectable choices for non-settings confirm/choice cards.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":          map[string]any{"type": "string"},
								"label":       map[string]any{"type": "string"},
								"description": map[string]any{"type": "string"},
								"badge":       map[string]any{"type": "string"},
								"payload":     map[string]any{"type": "object"},
							},
							"required": []string{"id", "label"},
						},
					},
					"selectedOption": map[string]any{
						"type":        "string",
						"description": "Optional pre-selected option ID (defaults to the first option when omitted).",
					},
					"actions": map[string]any{
						"type":        "array",
						"description": "Optional card action buttons (omit on settings cards to get default Dismiss + Apply).",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":    map[string]any{"type": "string"},
								"label": map[string]any{"type": "string"},
								"style": map[string]any{"type": "string", "enum": []string{"primary", "secondary", "danger"}},
								"kind":  map[string]any{"type": "string", "enum": []string{"apply_settings", "confirm", "dismiss", "set_desktop_worker", "update_bot_model", "set_default_models"}},
								"payload": map[string]any{
									"type": "object",
								},
							},
							"required": []string{"id", "label"},
						},
					},
					"wakeOnResolve": map[string]any{
						"type":        "boolean",
						"description": "Whether to wake the bot as an internal turn when the user confirms (default: true).",
					},
					"continuePrompt": map[string]any{
						"type":        "string",
						"description": "Optional instruction appended to the wakeup turn after the user confirms.",
					},
				},
				"required": []string{"title"},
			},
		},
		{
			"name":        "task_spawn",
			"description": "Spawn a concurrent background BotTask (worker or desktop) under a bot without blocking the bot's main conversation lane.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId": map[string]any{
						"type":        "string",
						"description": "Target bot ID (defaults to this bot).",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional short task title.",
					},
					"prompt": map[string]any{
						"type":        "string",
						"description": "Prompt/instructions for the worker task.",
					},
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"worker", "desktop"},
						"description": "Task kind (default: worker).",
					},
					"deviceId": map[string]any{
						"type":        "string",
						"description": "Optional target device/desktop ID (default: local).",
					},
					"workspaceId": map[string]any{
						"type":        "string",
						"description": "Optional authorized workspace ID on a remote device node.",
					},
					"projectId": map[string]any{
						"type":        "string",
						"description": "Optional synced project ID.",
					},
					"fromRef": map[string]any{
						"type":        "string",
						"description": "Optional starting Git ref for worktree handoff (e.g. refs/nodes/<node>/heads/<branch>).",
					},
					"branch": map[string]any{
						"type":        "string",
						"description": "Optional custom Git branch name for isolated worktree (defaults to pebble/<slug>-<id>).",
					},
					"isolation": map[string]any{
						"type":        "string",
						"enum":        []string{"current", "worktree", "temp_dir"},
						"description": "Optional code isolation mode for local or remote worker tasks (current, worktree, or temp_dir; external Git repos default to worktree).",
					},
					"includeDirty": map[string]any{
						"type":        "boolean",
						"description": "Optional. Copy uncommitted main workspace changes into a fresh worktree (default false: starts from clean HEAD).",
					},
					"setupCmd": map[string]any{
						"type":        "string",
						"description": "Optional shell command run inside a newly created worktree to bootstrap dependencies.",
					},
					"harness": map[string]any{
						"type":        "string",
						"description": "Optional harness override.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "Optional model override.",
					},
					"permissionMode": map[string]any{
						"type":        "string",
						"enum":        []string{"auto", "ask", "plan"},
						"description": "Optional permission mode override.",
					},
					"workdir": map[string]any{
						"type":        "string",
						"description": "Optional working directory.",
					},
					"delivery": map[string]any{
						"type":        "string",
						"enum":        []string{"wake", "receipt", "silent"},
						"description": "Completion delivery mode: wake (notify and trigger main turn), receipt (timeline card, default), or silent.",
					},
					"dependsOn": map[string]any{
						"type":        "array",
						"description": "Optional list of parent task IDs that must complete before this task runs.",
						"items":       map[string]any{"type": "string"},
					},
					"parentTaskId": map[string]any{
						"type":        "string",
						"description": "Optional parent task ID.",
					},
					"timeoutSec": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds.",
					},
				},
				"required": []string{"prompt"},
			},
		},
		{
			"name":        "task_status",
			"description": "Get the status of a specific BotTask by taskId, or list tasks for a bot.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID to inspect. If omitted, lists tasks for botId.",
					},
					"botId": map[string]any{
						"type":        "string",
						"description": "Bot ID when listing tasks (defaults to this bot).",
					},
					"kind": map[string]any{
						"type":        "string",
						"description": "Optional kind filter when listing (worker|routine|desktop).",
					},
					"status": map[string]any{
						"type":        "string",
						"description": "Optional status filter when listing.",
					},
					"rippleId": map[string]any{
						"type":        "string",
						"description": "Optional Ripple ID filter when listing tasks.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of tasks to return (default 50).",
					},
				},
			},
		},
		{
			"name":        "task_read",
			"description": "Read a BotTask's details, output, and sequenced event log.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID to read.",
					},
					"afterSeq": map[string]any{
						"type":        "integer",
						"description": "Return events with seq > afterSeq.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of events to return (default 200).",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_send",
			"description": "Send a follow-up message to an existing BotTask, preserving its runtime session.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Target task ID.",
					},
					"message": map[string]any{
						"type":        "string",
						"description": "Follow-up message for the task.",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"queue", "steer"},
						"description": "Optional delivery mode when the task is running. Default is 'queue'. Use 'steer' to inject at the next tool boundary (or front of queue if steering is unsupported).",
					},
				},
				"required": []string{"taskId", "message"},
			},
		},
		{
			"name":        "task_cancel",
			"description": "Cancel an active or queued BotTask.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID to cancel.",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_diff",
			"description": "Inspect the git diff and changed files produced by a BotTask.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID to inspect.",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_land",
			"description": "Land a BotTask's isolated worktree changes (by default commits onto the task's preserved branch or Ripple integration branch without dirtying the project root; set landToMain=true to apply onto the main checkout).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID whose worktree changes should be landed.",
					},
					"removeWorktree": map[string]any{
						"type":        "boolean",
						"description": "Remove the temporary worktree directory after landing cleanly (default false; preserves the delivered branch on standalone tasks).",
					},
					"landToMain": map[string]any{
						"type":        "boolean",
						"description": "Apply standalone task changes onto the main project checkout instead of committing on the task's preserved branch (default false).",
					},
					"commitMessage": map[string]any{
						"type":        "string",
						"description": "Optional commit message when committing changes onto the task or target branch.",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_rollback",
			"description": "Roll back a BotTask's changes and optionally remove its isolated worktree.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Task ID to roll back.",
					},
					"removeWorktree": map[string]any{
						"type":        "boolean",
						"description": "Remove the isolated worktree and branch.",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_update",
			"description": "Update an existing BotTask's harness, model, or permissionMode override.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]any{
						"type":        "string",
						"description": "Target task ID.",
					},
					"harness": map[string]any{
						"type":        "string",
						"description": "Optional new harness override.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "Optional new model override.",
					},
					"permissionMode": map[string]any{
						"type":        "string",
						"enum":        []string{"auto", "ask", "plan"},
						"description": "Optional new permission mode.",
					},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "task_approve",
			"description": "Approve or reject a pending tool permission request for one of your child BotTasks (when CoordinatorCanApprove is enabled).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"approvalId": map[string]any{
						"type":        "string",
						"description": "Pending approval ID.",
					},
					"decision": map[string]any{
						"type":        "string",
						"enum":        []string{"allow_once", "allow_always", "reject"},
						"description": "Approval decision.",
					},
					"optionId": map[string]any{
						"type":        "string",
						"description": "Optional protocol option ID.",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "Optional reason (especially for reject).",
					},
				},
				"required": []string{"approvalId", "decision"},
			},
		},
		{
			"name":        "ripple_start",
			"description": "Proactively start a new Ripple collaborative orchestration group for this bot and open its shared board Stage tab. Provide goal and/or title.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"botId":           map[string]any{"type": "string", "description": "Optional bot ID (defaults to current bot)."},
					"title":           map[string]any{"type": "string", "description": "Short descriptive title for the Ripple (required if goal is omitted)."},
					"goal":            map[string]any{"type": "string", "description": "Overall goal and acceptance criteria (required if title is omitted)."},
					"workdir":         map[string]any{"type": "string", "description": "Optional project working directory inherited by members."},
					"deviceId":        map[string]any{"type": "string", "description": "Optional execution device ID inherited by members (default local, or inherited from bot projectTarget)."},
					"projectId":       map[string]any{"type": "string", "description": "Optional synced project ID inherited by members."},
					"workspaceId":     map[string]any{"type": "string", "description": "Optional workspace ID on the target device inherited by members."},
					"targetBranch":    map[string]any{"type": "string", "description": "Optional integration git branch for landing member worktrees (auto-created as pebble/<slug>-<id> on local and remote git repos unless landToMain=true)."},
					"landToMain":      map[string]any{"type": "boolean", "description": "Land verified worker edits directly onto the main checkout instead of auto-creating an integration branch (default false)."},
					"setupCmd":        map[string]any{"type": "string", "description": "Optional shell command to bootstrap newly created member worktrees."},
					"maxTurns":        map[string]any{"type": "integer", "description": "Optional total turn budget across members (default 80)."},
					"stallTimeoutSec": map[string]any{"type": "integer", "description": "Optional stall watchdog threshold in seconds (default 60)."},
					"openStage":       map[string]any{"type": "boolean", "description": "Submit Ripple Stage jump card to chat (default true)."},
				},
			},
		},
		{
			"name":        "ripple_post",
			"description": "Post a public update, question, review, or decision onto the active Ripple's shared message board. Mention teammates with @alias (or @coordinator) to wake sleeping members.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string", "description": "Ripple ID (defaults to PEBBLE_RIPPLE_ID)."},
					"body":     map[string]any{"type": "string", "description": "Markdown post body; include @alias or @coordinator mentions to wake recipients."},
					"kind":     map[string]any{"type": "string", "enum": []string{"brief", "update", "question", "review", "decision"}, "description": "Optional post kind."},
					"mentions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional explicit list of @aliases to wake."},
				},
				"required": []string{"body"},
			},
		},
		{
			"name":        "ripple_read",
			"description": "Read the Ripple overview, members, and shared board posts.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string", "description": "Ripple ID (defaults to PEBBLE_RIPPLE_ID)."},
					"afterSeq": map[string]any{"type": "integer", "description": "Return posts with seq > afterSeq."},
					"limit":    map[string]any{"type": "integer", "description": "Maximum number of posts to return (default 200)."},
					"member":   map[string]any{"type": "string", "description": "Optional alias filter."},
				},
			},
		},
		{
			"name":        "ripple_status",
			"description": "Get one Ripple by rippleId or list Ripples for a bot.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string"},
					"botId":    map[string]any{"type": "string"},
					"status":   map[string]any{"type": "string"},
					"limit":    map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "ripple_add",
			"description": "Add a named worker, verifier, or numbered shard group to a Ripple and post their public brief on the board. Provide brief and/or tasks slices.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId":       map[string]any{"type": "string"},
					"alias":          map[string]any{"type": "string"},
					"role":           map[string]any{"type": "string", "enum": []string{"worker", "verifier", "reviewer"}},
					"brief":          map[string]any{"type": "string", "description": "Public assignment brief (optional when tasks slices are provided)."},
					"count":          map[string]any{"type": "integer"},
					"tasks":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"harness":        map[string]any{"type": "string"},
					"model":          map[string]any{"type": "string"},
					"isolation":      map[string]any{"type": "string", "enum": []string{"current", "worktree", "temp_dir"}},
					"includeDirty":   map[string]any{"type": "boolean", "description": "Copy uncommitted main workspace changes into worker worktree (default false: starts from clean HEAD)."},
					"workdir":        map[string]any{"type": "string"},
					"setupCmd":       map[string]any{"type": "string", "description": "Optional shell command to bootstrap fresh worktrees (defaults to Ripple setupCmd)."},
					"deviceId":       map[string]any{"type": "string"},
					"workspaceId":    map[string]any{"type": "string"},
					"projectId":      map[string]any{"type": "string", "description": "Optional synced project ID."},
					"fromRef":        map[string]any{"type": "string", "description": "Optional starting Git ref for worktree handoff."},
					"branch":         map[string]any{"type": "string", "description": "Optional custom Git branch name for a single worker worktree."},
					"permissionMode": map[string]any{"type": "string", "enum": []string{"auto", "ask", "plan"}},
					"forkFrom":       map[string]any{"type": "string"},
					"timeoutSec":     map[string]any{"type": "integer"},
				},
				"required": []string{"alias"},
			},
		},
		{
			"name":        "ripple_model",
			"description": "Switch a waiting or quota-paused Ripple member to a different model or harness while preserving context.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string"},
					"alias":    map[string]any{"type": "string"},
					"harness":  map[string]any{"type": "string"},
					"model":    map[string]any{"type": "string"},
					"reason":   map[string]any{"type": "string"},
					"resume":   map[string]any{"type": "boolean"},
				},
				"required": []string{"alias"},
			},
		},
		{
			"name":        "ripple_land",
			"description": "Apply a Ripple member's isolated worktree changes into the Ripple's target branch (when configured) or main workspace with dry-run conflict safety.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string"},
					"alias":    map[string]any{"type": "string"},
					"removeWorktree": map[string]any{
						"type":        "boolean",
						"description": "Remove the member's worktree and branch after landing cleanly and mark idle member completed (default false; set true when no follow-up turns are needed).",
					},
				},
				"required": []string{"alias"},
			},
		},
		{
			"name":        "ripple_retire",
			"description": "Permanently retire a Ripple member and clean up its worktree (blocks if unlanded edits exist unless force=true).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string"},
					"alias":    map[string]any{"type": "string"},
					"force":    map[string]any{"type": "boolean"},
				},
				"required": []string{"alias"},
			},
		},
		{
			"name":        "ripple_close",
			"description": "Close (complete or cancel) a Ripple and retire its idle members. Safely cleans clean/landed member worktrees and hidden git refs by default while preserving dirty unlanded worktrees unless forceCleanupWorktrees=true.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"rippleId": map[string]any{"type": "string"},
					"status":   map[string]any{"type": "string", "enum": []string{"completed", "cancelled", "paused", "active"}},
					"summary":  map[string]any{"type": "string"},
					"cleanupWorktrees": map[string]any{
						"type":        "boolean",
						"description": "Clean up clean/landed member worktrees, temp_dirs, and hidden git refs on close (default true when closing; preserves dirty unlanded worktrees unless forceCleanupWorktrees=true).",
					},
					"forceCleanupWorktrees": map[string]any{
						"type":        "boolean",
						"description": "Also remove dirty member worktrees that still have unlanded changes when cleaning up (default false).",
					},
				},
			},
		},
	}
	return append(defs, memoryToolDefinitions()...)
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	if s.toolHandler != nil {
		return s.toolHandler(ctx, name, rawArgs)
	}
	if s.client.Policy().IsComputerUse() && !isComputerUseTool(name) {
		return name + " cannot be called from inside a computer-use worker", true
	}
	if s.client.TaskID() != "" && isCoordinatorOnlyTool(name) {
		return name + " requires coordinator scope and cannot be called from inside a sub-bot task", true
	}
	if text, isErr, handled := s.callMemoryTool(ctx, name, rawArgs); handled {
		return text, isErr
	}
	switch name {
	case "send_message":
		if s.client.IsSubBotSession() {
			return "send_message is unavailable in sub-bot sessions; reply directly in ordinary text or post updates via ripple_post", true
		}
		var args struct {
			Text   string            `json:"text"`
			Images []json.RawMessage `json:"images"`
			Files  []json.RawMessage `json:"files"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		var images []pebbleapi.OutboundImage
		for _, rawImg := range args.Images {
			var strPath string
			if err := json.Unmarshal(rawImg, &strPath); err == nil {
				if strings.TrimSpace(strPath) != "" {
					images = append(images, pebbleapi.OutboundImage{Path: strings.TrimSpace(strPath)})
				}
				continue
			}
			var obj pebbleapi.OutboundImage
			if err := json.Unmarshal(rawImg, &obj); err == nil && strings.TrimSpace(obj.Path) != "" {
				obj.Path = strings.TrimSpace(obj.Path)
				images = append(images, obj)
				continue
			}
			return "each image must be a file path string or {path, alt} object", true
		}
		var files []pebbleapi.OutboundFile
		for _, rawFile := range args.Files {
			var strPath string
			if err := json.Unmarshal(rawFile, &strPath); err == nil {
				if strings.TrimSpace(strPath) != "" {
					files = append(files, pebbleapi.OutboundFile{Path: strings.TrimSpace(strPath)})
				}
				continue
			}
			var obj pebbleapi.OutboundFile
			if err := json.Unmarshal(rawFile, &obj); err == nil && strings.TrimSpace(obj.Path) != "" {
				obj.Path = strings.TrimSpace(obj.Path)
				files = append(files, obj)
				continue
			}
			return "each file must be a file path string or {path, name} object", true
		}
		body, err := s.client.SendMessage(ctx, pebbleapi.SendMessageRequest{
			Text:   args.Text,
			Images: images,
			Files:  files,
		})
		if err != nil {
			return err.Error(), true
		}
		var resp struct {
			ID    string `json:"id"`
			Media []any  `json:"media"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.ID != "" {
			return fmt.Sprintf("Message sent to user (id=%s, attachments=%d).", resp.ID, len(resp.Media)), false
		}
		return pebbleapi.PrettyJSON(body), false

	case "message_bot":
		var args struct {
			BotID   string `json:"botId"`
			Message string `json:"message"`
			Async   bool   `json:"async"`
			Mode    string `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "botId and message are required", true
		}
		body, err := s.client.MessageBot(ctx, pebbleapi.BotMessageRequest{
			BotID:   args.BotID,
			Message: args.Message,
			Async:   args.Async,
			Mode:    args.Mode,
		})
		if err != nil {
			return err.Error(), true
		}
		if args.Async || strings.EqualFold(strings.TrimSpace(args.Mode), "steer") {
			return pebbleapi.PrettyJSON(body), false
		}
		var resp struct {
			Text      string `json:"text"`
			SessionID string `json:"sessionId"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err == nil && resp.Text != "" {
			return fmt.Sprintf("[Reply from bot:%s (session=%s)]\n%s", args.BotID, resp.SessionID, resp.Text), false
		}
		return pebbleapi.PrettyJSON(body), false

	case "node_exec":
		var args struct {
			NodeID     string `json:"nodeId"`
			Command    string `json:"command"`
			Cwd        string `json:"cwd"`
			TimeoutSec int    `json:"timeoutSec"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "command is required", true
		}
		return s.client.NodeExec(ctx, pebbleapi.NodeExecRequest{
			NodeID:     args.NodeID,
			Command:    args.Command,
			Cwd:        args.Cwd,
			TimeoutSec: args.TimeoutSec,
		})

	case "node_file":
		var args struct {
			NodeID  string `json:"nodeId"`
			Op      string `json:"op"`
			Path    string `json:"path"`
			Content string `json:"content"`
			Append  bool   `json:"append"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "op and path are required", true
		}
		return s.client.NodeFile(ctx, pebbleapi.NodeFileRequest{
			NodeID:  args.NodeID,
			Op:      args.Op,
			Path:    args.Path,
			Content: args.Content,
			Append:  args.Append,
		})

	case "desktop_task":
		var args struct {
			Goal       string `json:"goal"`
			Mode       string `json:"mode"`
			NodeID     string `json:"nodeId"`
			App        string `json:"app"`
			TimeoutSec int    `json:"timeoutSec"`
			Async      bool   `json:"async"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "goal is required", true
		}
		var (
			body []byte
			err  error
		)
		if args.Async {
			if err := s.client.Check(pebbleapi.CapDesktopTask, "desktop_task"); err != nil {
				return err.Error(), true
			}
			if s.client.SelfBotID() == "" {
				return "caller bot ID is unknown", true
			}
			if strings.TrimSpace(args.Goal) == "" {
				return "goal is required", true
			}
			payload := map[string]any{
				"botId":      s.client.SelfBotID(),
				"nodeId":     args.NodeID,
				"goal":       args.Goal,
				"app":        args.App,
				"timeoutSec": args.TimeoutSec,
				"async":      true,
			}
			if mode := strings.TrimSpace(args.Mode); mode != "" {
				payload["mode"] = mode
			}
			body, err = s.client.DoJSON(ctx, http.MethodPost, "/api/desktop/task", payload)
		} else {
			body, err = s.client.DesktopTask(ctx, pebbleapi.DesktopTaskRequest{
				Goal:       args.Goal,
				Mode:       args.Mode,
				NodeID:     args.NodeID,
				App:        args.App,
				TimeoutSec: args.TimeoutSec,
			})
		}
		if err != nil {
			return err.Error(), true
		}
		if args.Async {
			var asyncResp struct {
				TaskID  string `json:"taskId"`
				Status  string `json:"status"`
				Target  string `json:"target"`
				Mode    string `json:"mode"`
				Message string `json:"message"`
			}
			if json.Unmarshal(body, &asyncResp) == nil && asyncResp.TaskID != "" {
				out, merr := json.MarshalIndent(map[string]any{
					"taskId":  asyncResp.TaskID,
					"status":  asyncResp.Status,
					"target":  asyncResp.Target,
					"mode":    asyncResp.Mode,
					"message": asyncResp.Message,
				}, "", "  ")
				if merr == nil {
					return string(out), false
				}
			}
			return pebbleapi.PrettyJSON(body), false
		}
		var resp struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Text != "" {
			return resp.Text, false
		}
		return pebbleapi.PrettyJSON(body), false

	case "request_takeover":
		var args struct {
			Reason string `json:"reason"`
			NodeID string `json:"nodeId"`
			App    string `json:"app"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "reason is required", true
		}
		body, err := s.client.DesktopTakeover(ctx, pebbleapi.DesktopTakeoverRequest{
			Reason: args.Reason,
			NodeID: args.NodeID,
			App:    args.App,
			Async:  true,
		})
		if err != nil {
			return err.Error(), true
		}
		var resp struct {
			Note string `json:"note"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Note != "" {
			return resp.Note, false
		}
		return "Manual takeover completed; you may continue.", false

	case "request_secret":
		var args pebbleapi.SecretRequest
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid request_secret arguments: " + err.Error(), true
		}
		if args.TaskID == "" {
			args.TaskID = strings.TrimSpace(config.LookupEnv("PEBBLE_TASK_ID", ""))
		}
		body, err := s.client.RequestSecret(ctx, args)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "recall_session":
		var args struct {
			SessionID string `json:"sessionId"`
			BotID     string `json:"botId"`
			Tail      int    `json:"tail"`
			Offset    int    `json:"offset"`
			Limit     int    `json:"limit"`
			Query     string `json:"query"`
			MaxChars  int    `json:"maxChars"`
			MessageID string `json:"messageId"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		body, err := s.client.RecallSession(ctx, pebbleapi.SessionRecallRequest{
			SessionID: args.SessionID,
			BotID:     args.BotID,
			Tail:      args.Tail,
			Offset:    args.Offset,
			Limit:     args.Limit,
			Query:     args.Query,
			MaxChars:  args.MaxChars,
			MessageID: args.MessageID,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "search_history":
		var args struct {
			Query     string `json:"query"`
			BotID     string `json:"botId"`
			Limit     int    `json:"limit"`
			Before    string `json:"before"`
			After     string `json:"after"`
			SessionID string `json:"sessionId"`
			MaxChars  int    `json:"maxChars"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "query is required", true
		}
		body, err := s.client.SearchHistory(ctx, pebbleapi.HistorySearchRequest{
			Query:     args.Query,
			BotID:     args.BotID,
			Limit:     args.Limit,
			Before:    args.Before,
			After:     args.After,
			SessionID: args.SessionID,
			MaxChars:  args.MaxChars,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "open_stage":
		var args struct {
			Kind     string `json:"kind"`
			Path     string `json:"path"`
			TaskID   string `json:"taskId"`
			RippleID string `json:"rippleId"`
			Title    string `json:"title"`
			Subtitle string `json:"subtitle"`
			URL      string `json:"url"`
			Target   string `json:"target"`
			AutoOpen bool   `json:"autoOpen"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "kind is required", true
		}
		body, err := s.client.OpenStage(ctx, pebbleapi.StageOpenRequest{
			Kind:     args.Kind,
			Path:     args.Path,
			TaskID:   args.TaskID,
			RippleID: args.RippleID,
			Title:    args.Title,
			Subtitle: args.Subtitle,
			URL:      args.URL,
			Target:   args.Target,
			AutoOpen: args.AutoOpen,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "send_card":
		var args pebbleapi.SendCardRequest
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid send_card arguments", true
		}
		body, err := s.client.SendCard(ctx, args)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_spawn":
		var args struct {
			BotID          string   `json:"botId"`
			Title          string   `json:"title"`
			Prompt         string   `json:"prompt"`
			Kind           string   `json:"kind"`
			DeviceID       string   `json:"deviceId"`
			WorkspaceID    string   `json:"workspaceId"`
			ProjectID      string   `json:"projectId"`
			FromRef        string   `json:"fromRef"`
			Branch         string   `json:"branch"`
			Isolation      string   `json:"isolation"`
			IncludeDirty   *bool    `json:"includeDirty"`
			SetupCmd       string   `json:"setupCmd"`
			Harness        string   `json:"harness"`
			Model          string   `json:"model"`
			PermissionMode string   `json:"permissionMode"`
			Workdir        string   `json:"workdir"`
			Delivery       string   `json:"delivery"`
			DependsOn      []string `json:"dependsOn"`
			ParentTaskID   string   `json:"parentTaskId"`
			TimeoutSec     int      `json:"timeoutSec"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "prompt is required", true
		}
		body, err := s.client.SpawnTask(ctx, pebbleapi.TaskSpawnRequest{
			BotID:          args.BotID,
			Title:          args.Title,
			Prompt:         args.Prompt,
			Kind:           args.Kind,
			DeviceID:       args.DeviceID,
			WorkspaceID:    args.WorkspaceID,
			ProjectID:      args.ProjectID,
			FromRef:        args.FromRef,
			Branch:         args.Branch,
			Isolation:      args.Isolation,
			IncludeDirty:   args.IncludeDirty,
			SetupCmd:       args.SetupCmd,
			Harness:        args.Harness,
			Model:          args.Model,
			PermissionMode: args.PermissionMode,
			Workdir:        args.Workdir,
			Delivery:       args.Delivery,
			DependsOn:      args.DependsOn,
			ParentTaskID:   args.ParentTaskID,
			TimeoutSec:     args.TimeoutSec,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_status":
		var args struct {
			TaskID   string `json:"taskId"`
			BotID    string `json:"botId"`
			Kind     string `json:"kind"`
			Status   string `json:"status"`
			RippleID string `json:"rippleId"`
			Limit    int    `json:"limit"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return "invalid arguments", true
			}
		}
		if tid := strings.TrimSpace(args.TaskID); tid != "" {
			body, err := s.client.GetTask(ctx, tid)
			if err != nil {
				return formatToolError(err), true
			}
			return pebbleapi.PrettyJSON(body), false
		}
		body, err := s.client.ListTasks(ctx, pebbleapi.TaskListRequest{
			BotID:    args.BotID,
			Kind:     args.Kind,
			Status:   args.Status,
			RippleID: args.RippleID,
			Limit:    args.Limit,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_read":
		var args struct {
			TaskID   string `json:"taskId"`
			AfterSeq int64  `json:"afterSeq"`
			Limit    int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.ReadTask(ctx, pebbleapi.TaskReadRequest{
			TaskID:   args.TaskID,
			AfterSeq: args.AfterSeq,
			Limit:    args.Limit,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_send":
		var args struct {
			TaskID  string `json:"taskId"`
			Message string `json:"message"`
			Mode    string `json:"mode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId and message are required", true
		}
		mode := strings.ToLower(strings.TrimSpace(args.Mode))
		if mode == "" {
			mode = "queue"
		}
		body, err := s.client.SendTaskWithMode(ctx, args.TaskID, args.Message, mode)
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_cancel":
		var args struct {
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.CancelTask(ctx, args.TaskID)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_diff":
		var args struct {
			TaskID string `json:"taskId"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskDiff(ctx, args.TaskID)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_land":
		var args struct {
			TaskID         string `json:"taskId"`
			RemoveWorktree bool   `json:"removeWorktree"`
			LandToMain     bool   `json:"landToMain"`
			CommitMessage  string `json:"commitMessage"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskLandWithOptions(ctx, args.TaskID, pebbleapi.TaskLandOptions{
			RemoveWorktree: args.RemoveWorktree,
			LandToMain:     args.LandToMain,
			CommitMessage:  args.CommitMessage,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_rollback":
		var args struct {
			TaskID         string `json:"taskId"`
			RemoveWorktree bool   `json:"removeWorktree"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "taskId is required", true
		}
		body, err := s.client.TaskRollback(ctx, args.TaskID, args.RemoveWorktree)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_update":
		var args struct {
			TaskID         string  `json:"taskId"`
			Harness        *string `json:"harness"`
			Model          *string `json:"model"`
			PermissionMode *string `json:"permissionMode"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		body, err := s.client.TaskUpdate(ctx, pebbleapi.TaskUpdateRequest{
			TaskID:         args.TaskID,
			Harness:        args.Harness,
			Model:          args.Model,
			PermissionMode: args.PermissionMode,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "task_approve":
		if err := s.client.CheckLive(ctx, pebbleapi.CapTaskApprove, "task_approve"); err != nil {
			return err.Error(), true
		}
		if s.client.SelfBotID() == "" {
			return "caller bot ID is unknown", true
		}
		var args struct {
			ApprovalID string `json:"approvalId"`
			Decision   string `json:"decision"`
			OptionID   string `json:"optionId"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "approvalId and decision are required", true
		}
		body, err := s.client.ApproveTask(ctx, pebbleapi.TaskApproveRequest{
			ApprovalID: args.ApprovalID,
			Decision:   args.Decision,
			OptionID:   args.OptionID,
			Reason:     args.Reason,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_start":
		var args struct {
			BotID           string `json:"botId"`
			Title           string `json:"title"`
			Goal            string `json:"goal"`
			Workdir         string `json:"workdir"`
			DeviceID        string `json:"deviceId"`
			ProjectID       string `json:"projectId"`
			WorkspaceID     string `json:"workspaceId"`
			TargetBranch    string `json:"targetBranch"`
			LandToMain      bool   `json:"landToMain"`
			SetupCmd        string `json:"setupCmd"`
			MaxTurns        int    `json:"maxTurns"`
			StallTimeoutSec int    `json:"stallTimeoutSec"`
			OpenStage       *bool  `json:"openStage"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if strings.TrimSpace(args.Goal) == "" && strings.TrimSpace(args.Title) == "" {
			return "goal or title is required", true
		}
		body, err := s.client.CreateRipple(ctx, pebbleapi.RippleCreateRequest{
			BotID:           args.BotID,
			Title:           args.Title,
			Goal:            args.Goal,
			Workdir:         args.Workdir,
			DeviceID:        args.DeviceID,
			ProjectID:       args.ProjectID,
			WorkspaceID:     args.WorkspaceID,
			TargetBranch:    args.TargetBranch,
			LandToMain:      args.LandToMain,
			SetupCmd:        args.SetupCmd,
			MaxTurns:        args.MaxTurns,
			StallTimeoutSec: args.StallTimeoutSec,
			OpenStage:       args.OpenStage,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_post":
		var args struct {
			RippleID string   `json:"rippleId"`
			Body     string   `json:"body"`
			Kind     string   `json:"kind"`
			Mentions []string `json:"mentions"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "body is required", true
		}
		body, err := s.client.PostRippleBoard(ctx, pebbleapi.RipplePostRequest{
			RippleID: args.RippleID,
			Body:     args.Body,
			Kind:     args.Kind,
			Mentions: args.Mentions,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_read":
		var args struct {
			RippleID string `json:"rippleId"`
			AfterSeq int64  `json:"afterSeq"`
			Limit    int    `json:"limit"`
			Member   string `json:"member"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		body, err := s.client.ReadRipple(ctx, pebbleapi.RippleReadRequest{
			RippleID: args.RippleID,
			AfterSeq: args.AfterSeq,
			Limit:    args.Limit,
			Member:   args.Member,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_status":
		var args struct {
			RippleID string `json:"rippleId"`
			BotID    string `json:"botId"`
			Status   string `json:"status"`
			Limit    int    `json:"limit"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		if rid := s.client.ResolveRippleID(args.RippleID); rid != "" && strings.TrimSpace(args.BotID) == "" && strings.TrimSpace(args.Status) == "" {
			body, err := s.client.GetRipple(ctx, rid)
			if err != nil {
				return err.Error(), true
			}
			return pebbleapi.PrettyJSON(body), false
		}
		body, err := s.client.ListRipples(ctx, pebbleapi.RippleListRequest{
			BotID:  args.BotID,
			Status: args.Status,
			Limit:  args.Limit,
		})
		if err != nil {
			return err.Error(), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_add":
		var args struct {
			RippleID       string   `json:"rippleId"`
			Alias          string   `json:"alias"`
			Role           string   `json:"role"`
			Brief          string   `json:"brief"`
			Count          int      `json:"count"`
			Tasks          []string `json:"tasks"`
			Harness        string   `json:"harness"`
			Model          string   `json:"model"`
			Isolation      string   `json:"isolation"`
			IncludeDirty   *bool    `json:"includeDirty"`
			Workdir        string   `json:"workdir"`
			SetupCmd       string   `json:"setupCmd"`
			DeviceID       string   `json:"deviceId"`
			WorkspaceID    string   `json:"workspaceId"`
			ProjectID      string   `json:"projectId"`
			FromRef        string   `json:"fromRef"`
			Branch         string   `json:"branch"`
			PermissionMode string   `json:"permissionMode"`
			ForkFrom       string   `json:"forkFrom"`
			TimeoutSec     int      `json:"timeoutSec"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.AddRippleMembers(ctx, pebbleapi.RippleAddMembersRequest{
			RippleID:       args.RippleID,
			Alias:          args.Alias,
			Role:           args.Role,
			Brief:          args.Brief,
			Count:          args.Count,
			Tasks:          args.Tasks,
			Harness:        args.Harness,
			Model:          args.Model,
			Isolation:      args.Isolation,
			IncludeDirty:   args.IncludeDirty,
			Workdir:        args.Workdir,
			SetupCmd:       args.SetupCmd,
			DeviceID:       args.DeviceID,
			WorkspaceID:    args.WorkspaceID,
			ProjectID:      args.ProjectID,
			FromRef:        args.FromRef,
			Branch:         args.Branch,
			PermissionMode: args.PermissionMode,
			ForkFrom:       args.ForkFrom,
			TimeoutSec:     args.TimeoutSec,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_model":
		var args struct {
			RippleID string `json:"rippleId"`
			Alias    string `json:"alias"`
			Harness  string `json:"harness"`
			Model    string `json:"model"`
			Reason   string `json:"reason"`
			Resume   *bool  `json:"resume"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.SwitchRippleMemberModel(ctx, pebbleapi.RippleModelSwitchRequest{
			RippleID: args.RippleID,
			Alias:    args.Alias,
			Harness:  args.Harness,
			Model:    args.Model,
			Reason:   args.Reason,
			Resume:   args.Resume,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_land":
		var args struct {
			RippleID       string `json:"rippleId"`
			Alias          string `json:"alias"`
			RemoveWorktree bool   `json:"removeWorktree"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.LandRippleMember(ctx, args.RippleID, args.Alias, args.RemoveWorktree)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_retire":
		var args struct {
			RippleID string `json:"rippleId"`
			Alias    string `json:"alias"`
			Force    bool   `json:"force"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "alias is required", true
		}
		body, err := s.client.RetireRippleMember(ctx, args.RippleID, args.Alias, args.Force)
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	case "ripple_close":
		var args struct {
			RippleID              string `json:"rippleId"`
			Status                string `json:"status"`
			Summary               string `json:"summary"`
			CleanupWorktrees      *bool  `json:"cleanupWorktrees"`
			ForceCleanupWorktrees bool   `json:"forceCleanupWorktrees"`
		}
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			_ = json.Unmarshal(rawArgs, &args)
		}
		st := strings.TrimSpace(args.Status)
		if st == "" {
			st = "completed"
		}
		cleanup := st == "completed" || st == "cancelled"
		if args.CleanupWorktrees != nil {
			cleanup = *args.CleanupWorktrees
		}
		if args.ForceCleanupWorktrees {
			cleanup = true
		}
		body, err := s.client.UpdateRipple(ctx, pebbleapi.RippleUpdateRequest{
			RippleID:              args.RippleID,
			Status:                &st,
			Summary:               args.Summary,
			CleanupWorktrees:      cleanup,
			ForceCleanupWorktrees: args.ForceCleanupWorktrees,
		})
		if err != nil {
			return formatToolError(err), true
		}
		return pebbleapi.PrettyJSON(body), false

	default:
		return fmt.Sprintf("unknown tool %q", name), true
	}
}

func formatToolError(err error) string {
	var httpErr *pebbleapi.HTTPStatusError
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusConflict && len(httpErr.RawBody) > 0 {
		return pebbleapi.PrettyJSON(httpErr.RawBody)
	}
	return err.Error()
}

func isCoordinatorOnlyTool(name string) bool {
	switch name {
	case "ripple_start", "ripple_add", "ripple_model", "ripple_land", "ripple_retire", "ripple_close",
		"task_land", "task_rollback", "task_cancel", "task_update":
		return true
	default:
		return false
	}
}

func isComputerUseTool(name string) bool {
	for _, allowed := range ComputerUseToolNames() {
		if name == allowed {
			return true
		}
	}
	return false
}

func (s *Server) visibleTools(ctx context.Context) []map[string]any {
	all := toolDefinitions()
	byName := make(map[string]map[string]any, len(all))
	for _, t := range all {
		if n, ok := t["name"].(string); ok {
			byName[n] = t
		}
	}

	if s.client.Policy().IsComputerUse() {
		names := ComputerUseToolNames()
		out := make([]map[string]any, 0, len(names))
		for _, n := range names {
			if def, ok := byName[n]; ok {
				out = append(out, def)
			}
		}
		return out
	}

	isSubBot := s.client.IsSubBotSession()
	hasTaskScope := s.client.TaskID() != ""

	if s.toolset == ToolsetFull {
		names := FullToolNames()
		out := make([]map[string]any, 0, len(names)+1)
		for _, n := range names {
			if isSubBot && n == "send_message" {
				continue
			}
			if hasTaskScope && isCoordinatorOnlyTool(n) {
				continue
			}
			if def, ok := byName[n]; ok {
				out = append(out, def)
			}
		}
		if !hasTaskScope && s.client.LiveCoordinatorCanApprove(ctx) {
			if def, ok := byName["task_approve"]; ok {
				out = append(out, def)
			}
		}
		return out
	}

	names := CoreToolNames()
	out := make([]map[string]any, 0, len(names)+2)
	for _, n := range names {
		if isSubBot && n == "send_message" {
			continue
		}
		if def, ok := byName[n]; ok {
			out = append(out, def)
		}
	}
	if s.client.RippleID() != "" {
		for _, n := range []string{"ripple_post", "ripple_read"} {
			if def, ok := byName[n]; ok {
				out = append(out, def)
			}
		}
	}
	return out
}
