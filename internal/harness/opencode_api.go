package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (h *OpenCodeHarness) fetchServerModels(ctx context.Context, srv *ocServer) ([]string, error) {
	if srv == nil || srv.baseURL == "" {
		return nil, nil
	}
	var out struct {
		Data []struct {
			ID            string `json:"id"`
			ProviderID    string `json:"providerID"`
			ContextWindow int    `json:"contextWindow"`
			Limit         *struct {
				Context int `json:"context"`
			} `json:"limit"`
		} `json:"data"`
	}
	if _, err := h.apiClient(srv.baseURL, srv.password).do(ctx, http.MethodGet, "/api/model", nil, &out); err != nil {
		return nil, err
	}
	list := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		fullID := m.ProviderID + "/" + m.ID
		list = append(list, fullID)
		cw := m.ContextWindow
		zzIf(cw == 0 && m.Limit != nil, func() { cw = m.Limit.Context })
		if cw > 0 {
			h.modelWindows.Store(fullID, cw)
			zzIf(m.ID != "", func() { h.modelWindows.Store(m.ID, cw) })
		}
	}
	return list, nil
}
func (h *OpenCodeHarness) Models(ctx context.Context) ([]string, error) {
	var fetchErr error
	ids := h.modelsCache.get(func() ([]string, bool) {
		h.mu.Lock()
		serverActive := h.external != "" || h.server != nil
		h.mu.Unlock()
		if !serverActive {
			bin, ok := h.resolveBinary()
			if !ok {
				return nil, false
			}
			if list := h.runModelsCLI(ctx, bin, "models", "--standalone"); len(list) > 0 {
				return list, true
			}
			if ctx.Err() == nil {
				if list := h.runModelsCLI(ctx, bin, "models"); len(list) > 0 {
					return list, true
				}
			}
		}
		srv, err := h.ensure(ctx)
		if err != nil {
			zzIf(serverActive, func() { fetchErr = err })
			return nil, false
		}
		list, err := h.fetchServerModels(ctx, srv)
		if err != nil {
			zzIf(serverActive, func() { fetchErr = err })
			return nil, false
		}
		if len(list) == 0 {
			delay := h.modelRetryDelay
			if delay <= 0 {
				delay = 150 * time.Millisecond
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, false
			case <-timer.C:
			}
			if retryList, retryErr := h.fetchServerModels(ctx, srv); retryErr == nil && len(retryList) > 0 {
				list = retryList
			}
		}
		if len(list) == 0 {
			return nil, false
		}
		return list, true
	})
	if len(ids) == 0 && fetchErr != nil {
		return nil, fetchErr
	}
	return append([]string(nil), ids...), nil
}
func (h *OpenCodeHarness) runModelsCLI(ctx context.Context, bin string, args ...string) []string {
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(fctx, bin, args...)
	cmd.Env = h.opencodeEnv(nil)
	configureContextCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseSlashModelLines(string(out))
}
func decodeOpenCodeDataList[T any](raw json.RawMessage) ([]T, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var wrapped struct {
		Data []T `json:"data"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Data != nil {
		return wrapped.Data, true
	}
	var arr []T
	if json.Unmarshal(raw, &arr) == nil {
		return arr, true
	}
	return nil, false
}
func (h *OpenCodeHarness) ListCommands(ctx context.Context, bot config.BotConfig) ([]SlashCommand, error) {
	builtins := []SlashCommand{{Name: "compact", Description: "Compact current session context", Source: "harness"}, {Name: "init", Description: "Initialize project AGENTS.md", Source: "harness"}, {Name: "review", Description: "Review current code changes", Source: "harness"}, {Name: "undo", Description: "Undo last turn changes", Source: "harness"}, {Name: "redo", Description: "Redo undone changes", Source: "harness"}, {Name: "new", Description: "Start a new session", Source: "harness"}, {Name: "models", Description: "View or switch model", Source: "harness"}, {Name: "agents", Description: "View or switch agent", Source: "harness"}, {Name: "mcp", Description: "Show MCP server status", Source: "harness"}, {Name: "sessions", Description: "List previous sessions", Source: "harness"}, {Name: "export", Description: "Export current session", Source: "harness"}, {Name: "help", Description: "Show available commands", Source: "harness"}}
	h.mu.Lock()
	ready := h.server != nil || h.external != ""
	h.mu.Unlock()
	var remoteCmds, remoteSkills []SlashCommand
	if ready {
		if srv, err := h.ensure(ctx); err == nil {
			api, q := h.apiClient(srv.baseURL, srv.password), ""
			zzIf(bot.Workspace != "", func() { q = "?location[directory]=" + url.QueryEscape(bot.Workspace) })
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				var raw json.RawMessage
				type ocCmd struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				}
				if _, err := api.do(ctx, http.MethodGet, "/api/command"+q, nil, &raw); err == nil {
					if items, ok := decodeOpenCodeDataList[ocCmd](raw); ok {
						for _, c := range items {
							remoteCmds = append(remoteCmds, SlashCommand{Name: c.Name, Description: c.Description, Source: "harness"})
						}
					}
				}
			}()
			go func() {
				defer wg.Done()
				var raw json.RawMessage
				type ocSkill struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				}
				if _, err := api.do(ctx, http.MethodGet, "/api/skill"+q, nil, &raw); err == nil {
					if items, ok := decodeOpenCodeDataList[ocSkill](raw); ok {
						for _, s := range items {
							remoteSkills = append(remoteSkills, SlashCommand{Name: s.Name, Description: s.Description, Source: "skill"})
						}
					}
				}
			}()
			wg.Wait()
		}
	}
	inheritHost := contextInheritsHostConfig(ctx)
	var localCmds, localSkills []SlashCommand
	if bot.Workspace != "" {
		localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(bot.Workspace, ".opencode", "commands"), "harness")...)
		localSkills = append(localSkills, scanSkillDirs(filepath.Join(bot.Workspace, ".opencode", "skills"))...)
		localSkills = append(localSkills, scanSkillDirs(filepath.Join(bot.Workspace, ".claude", "skills"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			localCmds = append(localCmds, scanMarkdownCommands(filepath.Join(home, ".config", "opencode", "commands"), "harness")...)
			localSkills = append(localSkills, scanSkillDirs(filepath.Join(home, ".config", "opencode", "skills"))...)
			localSkills = append(localSkills, scanSkillDirs(filepath.Join(home, ".claude", "skills"))...)
		}
	}
	localSkills = append(localSkills, scanSharedSkills(bot.Workspace, inheritHost)...)
	return mergeSlashCommands(builtins, remoteCmds, remoteSkills, localCmds, localSkills), nil
}
func (h *OpenCodeHarness) ListAgents(ctx context.Context, bot config.BotConfig) ([]AgentInfo, error) {
	h.mu.Lock()
	ready := h.server != nil || h.external != ""
	h.mu.Unlock()
	var remote []AgentInfo
	if ready {
		if srv, err := h.ensure(ctx); err == nil {
			q := ""
			zzIf(bot.Workspace != "", func() { q = "?location[directory]=" + url.QueryEscape(bot.Workspace) })
			var raw json.RawMessage
			type ocAgent struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Hidden      bool   `json:"hidden"`
			}
			if _, err := h.apiClient(srv.baseURL, srv.password).do(ctx, http.MethodGet, "/api/agent"+q, nil, &raw); err == nil {
				if items, ok := decodeOpenCodeDataList[ocAgent](raw); ok {
					for _, a := range items {
						if a.Hidden || a.Name == "" {
							continue
						}
						remote = append(remote, AgentInfo{Name: a.Name, Description: a.Description})
					}
				}
			}
		}
	}
	inheritHost := contextInheritsHostConfig(ctx)
	var local []AgentInfo
	if bot.Workspace != "" {
		local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".opencode", "agents"))...)
		local = append(local, scanAgentsDir(filepath.Join(bot.Workspace, ".claude", "agents"))...)
	}
	if inheritHost {
		if home, err := os.UserHomeDir(); err == nil {
			local = append(local, scanAgentsDir(filepath.Join(home, ".config", "opencode", "agents"))...)
			local = append(local, scanAgentsDir(filepath.Join(home, ".claude", "agents"))...)
		}
	}
	return mergeAgents(remote, local), nil
}

type ocAPI struct {
	base, pw string
	client   *http.Client
}

func (a *ocAPI) doRaw(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.SetBasicAuth(serverUser(), a.pw)
	zzIf(body != nil, func() { req.Header.Set("Content-Type", "application/json") })
	client := a.client
	zzIf(client == nil, func() { client = &http.Client{Timeout: 60 * time.Second} })
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Message != "" {
			return resp.StatusCode, raw, errors.New(e.Message)
		}
		return resp.StatusCode, raw, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp.StatusCode, raw, nil
}
func (a *ocAPI) do(ctx context.Context, method, path string, body, out any) (int, error) {
	code, raw, err := a.doRaw(ctx, method, path, body)
	if err != nil {
		return code, err
	}
	if out != nil && len(raw) > 0 {
		return code, json.Unmarshal(raw, out)
	}
	return code, nil
}
func waitHealthy(ctx context.Context, base, pw string) error {
	api, deadline, wait := &ocAPI{base: base, pw: pw, client: &http.Client{Timeout: 5 * time.Second}}, time.Now().Add(30*time.Second), 50*time.Millisecond
	for {
		if code, err := api.do(ctx, http.MethodGet, "/api/info", nil, nil); err == nil && code == http.StatusOK {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("opencode server at %s not reachable", base)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		if wait < 200*time.Millisecond {
			wait *= 2
			zzIf(wait > 200*time.Millisecond, func() { wait = 200 * time.Millisecond })
		}
	}
}
func serverUser() string {
	if u := os.Getenv("OPENCODE_SERVER_USERNAME"); u != "" {
		return u
	}
	return "opencode"
}
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}
func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type ttlCache[T any] struct {
	mu      sync.Mutex
	val     T
	fetched time.Time
	ttl     time.Duration
}

func (c *ttlCache[T]) get(load func() (T, bool)) T {
	c.mu.Lock()
	if !c.fetched.IsZero() && time.Since(c.fetched) < c.ttl {
		v := c.val
		c.mu.Unlock()
		return v
	}
	c.mu.Unlock()
	fresh, ok := load()
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok {
		c.val, c.fetched = fresh, time.Now()
		return fresh
	}
	if !c.fetched.IsZero() {
		return c.val
	}
	return fresh
}
func (c *ttlCache[T]) peek() (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fetched.IsZero() {
		var zero T
		return zero, false
	}
	return c.val, true
}
func (c *ttlCache[T]) set(v T) {
	c.mu.Lock()
	c.val, c.fetched = v, time.Now()
	c.mu.Unlock()
}
func (c *ttlCache[T]) invalidate() {
	c.mu.Lock()
	c.fetched = time.Time{}
	c.mu.Unlock()
}
func firstField(s string) string {
	i := 0
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			if f := strings.Fields(s[i:]); len(f) > 0 {
				return f[0]
			}
			return ""
		}
		if b != ' ' && b != '\t' && b != '\n' && b != '\v' && b != '\f' && b != '\r' {
			break
		}
		i++
	}
	if i >= len(s) {
		return ""
	}
	start := i
	for i < len(s) {
		b := s[i]
		if b >= 0x80 {
			if f := strings.Fields(s[start:]); len(f) > 0 {
				return f[0]
			}
			return ""
		}
		if b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r' {
			break
		}
		i++
	}
	return s[start:i]
}

func parseSlashModelLines(raw string) []string {
	var parsed []string
	for rem := raw; rem != ""; {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line, rem = rem[:nl], rem[nl+1:]
		} else {
			line, rem = rem, ""
		}
		tok := firstField(line)
		if tok != "" && strings.Contains(tok, "/") && !strings.Contains(tok, "://") {
			parsed = append(parsed, tok)
		}
	}
	return parsed
}
