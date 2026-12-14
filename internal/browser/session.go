package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Options configures how a browser command locates or starts its CDP session.
type Options struct {
	Session     string
	Profile     string
	Headed      bool
	AutoConnect bool
	CDPEndpoint string
	PinTab      bool
	StateDir    string
}

// RefEntry maps a short snapshot handle (e.g. "@e3") to a CDP DOM node.
type RefEntry struct {
	Ref              string `json:"ref"`
	BackendDOMNodeID int64  `json:"backendDOMNodeId"`
	Role             string `json:"role,omitempty"`
	Name             string `json:"name,omitempty"`
	Value            string `json:"value,omitempty"`
}

// SessionState persists across CLI invocations for a named browser session.
type SessionState struct {
	Session     string              `json:"session"`
	PID         int                 `json:"pid,omitempty"`
	Owned       bool                `json:"owned,omitempty"`
	HTTPBase    string              `json:"httpBase,omitempty"`
	WSURL       string              `json:"wsUrl,omitempty"`
	DebugPort   int                 `json:"debugPort,omitempty"`
	TargetID    string              `json:"targetId,omitempty"`
	Pinned      bool                `json:"pinned,omitempty"`
	UserDataDir string              `json:"userDataDir,omitempty"`
	TempProfile bool                `json:"tempProfile,omitempty"`
	Headed      bool                `json:"headed,omitempty"`
	Refs        map[string]RefEntry `json:"refs,omitempty"`
	UpdatedAt   int64               `json:"updatedAt"`
}

var safeSessionNameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// ResolveOptions fills defaults from environment variables.
func ResolveOptions(opts Options) Options {
	if strings.TrimSpace(opts.Session) == "" {
		for _, k := range []string{"PEBBLE_BROWSER_SESSION", "AGENT_BROWSER_SESSION"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				opts.Session = v
				break
			}
		}
	}
	if strings.TrimSpace(opts.Session) == "" {
		opts.Session = "default"
	}
	if strings.TrimSpace(opts.Profile) == "" {
		for _, k := range []string{"PEBBLE_BROWSER_PROFILE", "AGENT_BROWSER_PROFILE"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				opts.Profile = v
				break
			}
		}
	}
	if strings.TrimSpace(opts.CDPEndpoint) == "" {
		if v := strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_CDP")); v != "" {
			opts.CDPEndpoint = v
		}
	}
	return opts
}

func sessionStoreDir(stateDir string) string {
	if strings.TrimSpace(stateDir) != "" {
		return stateDir
	}
	if env := strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_STATE_DIR")); env != "" {
		return env
	}
	return filepath.Join(os.TempDir(), "pebble-browser", "sessions")
}

func sessionFilePath(stateDir, session string) string {
	safe := safeSessionNameRe.ReplaceAllString(strings.TrimSpace(session), "_")
	if safe == "" {
		safe = "default"
	}
	return filepath.Join(sessionStoreDir(stateDir), safe+".json")
}

// LoadSessionState reads the persisted state for a session, or nil if absent.
func LoadSessionState(stateDir, session string) (*SessionState, error) {
	path := sessionFilePath(stateDir, session)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var st SessionState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, nil
	}
	return &st, nil
}

// SaveSessionState atomically writes session state with 0600 permissions.
func SaveSessionState(stateDir string, st *SessionState) error {
	if st == nil {
		return nil
	}
	dir := sessionStoreDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st.UpdatedAt = time.Now().UnixMilli()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	target := sessionFilePath(stateDir, st.Session)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func removeSessionState(stateDir, session string) {
	_ = os.Remove(sessionFilePath(stateDir, session))
}

// ListSessions returns all persisted session states.
func ListSessions(stateDir string) ([]*SessionState, error) {
	dir := sessionStoreDir(stateDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*SessionState
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var st SessionState
		if json.Unmarshal(raw, &st) == nil && st.Session != "" {
			out = append(out, &st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Session < out[j].Session })
	return out, nil
}

// CloseSession closes a named browser session, terminating its managed Chrome
// process and removing any temporary profile directory.
func CloseSession(ctx context.Context, session string) error {
	return CloseSessionInDir(ctx, "", session)
}

// CloseSessionInDir closes a named session stored in stateDir.
func CloseSessionInDir(ctx context.Context, stateDir, session string) error {
	opts := ResolveOptions(Options{Session: session, StateDir: stateDir})
	st, err := LoadSessionState(opts.StateDir, opts.Session)
	if err != nil || st == nil {
		removeSessionState(opts.StateDir, opts.Session)
		return nil
	}
	if st.Owned {
		if st.WSURL != "" {
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			if cli, derr := DialCDP(cctx, st.WSURL); derr == nil {
				_ = cli.Call(cctx, "Browser.close", nil, nil)
				_ = cli.Close()
			}
			cancel()
		}
		if st.PID > 0 {
			terminateProcess(st.PID)
		}
		if st.TempProfile && st.UserDataDir != "" {
			_ = os.RemoveAll(st.UserDataDir)
		}
	}
	removeSessionState(opts.StateDir, opts.Session)
	return nil
}

// CloseAllSessions closes all persisted browser sessions.
func CloseAllSessions(ctx context.Context, stateDir string) error {
	list, err := ListSessions(stateDir)
	if err != nil {
		return err
	}
	for _, st := range list {
		_ = CloseSessionInDir(ctx, stateDir, st.Session)
	}
	return nil
}

// EnsureSession returns an active SessionState and a connected page-level CDPClient.
// If launchIfMissing is true and no live session exists, it launches or attaches one.
func EnsureSession(ctx context.Context, opts Options, launchIfMissing bool) (*SessionState, *CDPClient, error) {
	opts = ResolveOptions(opts)

	st, _ := LoadSessionState(opts.StateDir, opts.Session)

	// Explicit --cdp endpoint takes priority.
	if ep := strings.TrimSpace(opts.CDPEndpoint); ep != "" {
		httpBase := cdpHTTPBase(ep)
		if st == nil || st.HTTPBase != httpBase {
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, fmt.Errorf("connect to CDP endpoint %s: %w", ep, err)
			}
			st = &SessionState{
				Session:  opts.Session,
				Owned:    false,
				HTTPBase: httpBase,
				WSURL:    ver.WebSocketDebuggerURL,
				Pinned:   opts.PinTab,
			}
		}
	}

	// Verify existing session is still reachable.
	if st != nil && st.HTTPBase != "" {
		if _, err := FetchCDPVersion(ctx, st.HTTPBase); err != nil {
			if st.Owned && st.TempProfile && st.UserDataDir != "" {
				_ = os.RemoveAll(st.UserDataDir)
			}
			st = nil
		}
	}

	if st == nil {
		if !launchIfMissing {
			return nil, nil, fmt.Errorf("no active browser session %q (run 'pebble browser open <url>' first)", opts.Session)
		}
		if opts.AutoConnect {
			httpBase, err := DiscoverRunningCDP(ctx)
			if err != nil {
				return nil, nil, err
			}
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, err
			}
			st = &SessionState{
				Session:  opts.Session,
				Owned:    false,
				HTTPBase: httpBase,
				WSURL:    ver.WebSocketDebuggerURL,
				Pinned:   opts.PinTab,
			}
		} else {
			launched, err := launchManagedBrowser(ctx, opts)
			if err != nil {
				return nil, nil, err
			}
			st = launched
		}
	}

	if opts.PinTab {
		st.Pinned = true
	}

	target, err := resolvePageTarget(ctx, st)
	if err != nil {
		return nil, nil, err
	}
	st.TargetID = target.ID
	if err := SaveSessionState(opts.StateDir, st); err != nil {
		return nil, nil, err
	}

	cli, err := DialCDP(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		return nil, nil, err
	}
	return st, cli, nil
}

func resolvePageTarget(ctx context.Context, st *SessionState) (*TargetInfo, error) {
	if st == nil || st.HTTPBase == "" {
		return nil, errors.New("browser session has no CDP HTTP endpoint")
	}
	targets, err := ListCDPTargets(ctx, st.HTTPBase)
	if err != nil {
		return nil, err
	}
	if st.TargetID != "" {
		for i := range targets {
			if targets[i].ID == st.TargetID && targets[i].Type == "page" && targets[i].WebSocketDebuggerURL != "" {
				return &targets[i], nil
			}
		}
	}
	for i := range targets {
		if targets[i].Type == "page" && targets[i].WebSocketDebuggerURL != "" {
			return &targets[i], nil
		}
	}
	created, err := CreateCDPTab(ctx, st.HTTPBase, "about:blank")
	if err != nil {
		return nil, err
	}
	return created, nil
}
