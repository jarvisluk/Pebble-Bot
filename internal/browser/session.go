package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultIdleTimeout   = 15 * time.Minute
	tempProfileDirPrefix = "pebble-browser-profile-"
)

type Options struct {
	Session, Profile    string
	Headed, AutoConnect bool
	CDPEndpoint         string
	PinTab              bool
	DialogPolicy        string // "error" (default), "accept", or "dismiss"
	StateDir            string
}
type RefEntry struct {
	Ref              string `json:"ref"`
	BackendDOMNodeID int64  `json:"backendDOMNodeId"`
	Role             string `json:"role,omitempty"`
	Name             string `json:"name,omitempty"`
	Value            string `json:"value,omitempty"`
	URL              string `json:"url,omitempty"`
	Disabled         bool   `json:"disabled,omitempty"`
	ReadOnly         bool   `json:"readonly,omitempty"`
}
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
	SnapshotURL string              `json:"snapshotUrl,omitempty"`
	Refs        map[string]RefEntry `json:"refs,omitempty"`
	UpdatedAt   int64               `json:"updatedAt"`
}

var (
	launchManagedBrowserFn = launchManagedBrowser
	discoverRunningCDPFn   = DiscoverRunningCDP
)

// ResolveIdleTimeout returns the configured idle TTL for owned headless sessions.
// Set PEBBLE_BROWSER_IDLE_TIMEOUT to a Go duration (e.g. "10m") or seconds (e.g. "600"),
// or "0" to disable idle expiration.
func ResolveIdleTimeout() time.Duration {
	raw, ok := os.LookupEnv("PEBBLE_BROWSER_IDLE_TIMEOUT")
	if !ok {
		return DefaultIdleTimeout
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		return DefaultIdleTimeout
	}
	if v == "0" {
		return 0
	}
	if d, err := time.ParseDuration(v); err == nil {
		if d <= 0 {
			return 0
		}
		return d
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	return DefaultIdleTimeout
}

func isSafeTempProfileDir(dir string) bool {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." || clean == string(filepath.Separator) {
		return false
	}
	return strings.HasPrefix(filepath.Base(clean), tempProfileDirPrefix)
}

func ResolveOptions(opts Options) Options {
	if strings.TrimSpace(opts.Session) == "" {
		for _, k := range []string{"PEBBLE_BROWSER_SESSION", "AGENT_BROWSER_SESSION"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				opts.Session = v
				break
			}
		}
	}
	zzSet(strings.TrimSpace(opts.Session) == "", &opts.Session, "default")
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
	if strings.TrimSpace(opts.DialogPolicy) == "" {
		if v := strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_DIALOG")); v != "" {
			opts.DialogPolicy = v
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
func isSafeSessionByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

func sanitizeSessionName(s string) string {
	firstBad := -1
	for i := 0; i < len(s); i++ {
		if !isSafeSessionByte(s[i]) {
			firstBad = i
			break
		}
	}
	if firstBad < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:firstBad])
	b.WriteByte('_')
	inBad := true
	for i := firstBad + 1; i < len(s); i++ {
		if isSafeSessionByte(s[i]) {
			inBad = false
			b.WriteByte(s[i])
		} else if !inBad {
			inBad = true
			b.WriteByte('_')
		}
	}
	return b.String()
}

func sessionFilePath(stateDir, session string) string {
	trimmed := strings.TrimSpace(session)
	var safe string
	if trimmed == "" {
		safe = "default"
	} else {
		safe = cmp.Or(sanitizeSessionName(trimmed), "default")
	}
	return filepath.Join(sessionStoreDir(stateDir), safe+".json")
}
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
func sessionLockPath(stateDir, session string) string {
	return sessionFilePath(stateDir, session) + ".lock"
}

func saveSessionStateLocked(stateDir string, st *SessionState) error {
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
	tmpFile, err := os.CreateTemp(dir, filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmp)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func SaveSessionState(stateDir string, st *SessionState) error {
	if st == nil {
		return nil
	}
	dir := sessionStoreDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return withAdvisoryFileLock(sessionLockPath(stateDir, st.Session), func() error {
		return saveSessionStateLocked(stateDir, st)
	})
}

// UpdateSessionState serializes a read-modify-write mutation on the session JSON
// under a cross-process advisory file lock.
func UpdateSessionState(stateDir, session string, fn func(*SessionState) error) (*SessionState, error) {
	dir := sessionStoreDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var updated *SessionState
	err := withAdvisoryFileLock(sessionLockPath(stateDir, session), func() error {
		st, lerr := LoadSessionState(stateDir, session)
		if lerr != nil {
			return lerr
		}
		if st == nil {
			st = &SessionState{Session: cmp.Or(strings.TrimSpace(session), "default")}
		}
		if ferr := fn(st); ferr != nil {
			return ferr
		}
		if serr := saveSessionStateLocked(stateDir, st); serr != nil {
			return serr
		}
		updated = st
		return nil
	})
	return updated, err
}
func removeSessionState(stateDir, session string) { _ = os.Remove(sessionFilePath(stateDir, session)) }

type SessionDiagnostics struct {
	StateDir           string   `json:"stateDir"`
	ActiveSessions     int      `json:"activeSessions"`
	StaleSessions      int      `json:"staleSessions"`
	OrphanTempProfiles int      `json:"orphanTempProfiles"`
	SessionNames       []string `json:"sessionNames,omitempty"`
}

const tempProfileScanCacheTTL = 60 * time.Second

type tempProfileScanCacheEntry struct {
	dirs     []string
	cachedAt time.Time
}

var (
	tempProfileScanCacheMu sync.Mutex
	tempProfileScanCache   = map[string]tempProfileScanCacheEntry{}
)

func listTempProfileDirsCached(tempRoot string, now time.Time) []string {
	cleanRoot := filepath.Clean(tempRoot)
	tempProfileScanCacheMu.Lock()
	if ent, ok := tempProfileScanCache[cleanRoot]; ok && now.Sub(ent.cachedAt) < tempProfileScanCacheTTL {
		dirs := ent.dirs
		tempProfileScanCacheMu.Unlock()
		return dirs
	}
	tempProfileScanCacheMu.Unlock()

	var dirs []string
	if entries, err := os.ReadDir(cleanRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), tempProfileDirPrefix) {
				continue
			}
			dirs = append(dirs, filepath.Clean(filepath.Join(cleanRoot, e.Name())))
		}
	}

	tempProfileScanCacheMu.Lock()
	if len(tempProfileScanCache) >= 8 {
		clear(tempProfileScanCache)
	}
	tempProfileScanCache[cleanRoot] = tempProfileScanCacheEntry{dirs: dirs, cachedAt: now}
	tempProfileScanCacheMu.Unlock()
	return dirs
}

// InspectSessions inspects saved sessions and orphan temp profiles in a strictly read-only manner
// (never kills processes or deletes files).
func InspectSessions(stateDir string, maxIdle time.Duration) SessionDiagnostics {
	tempRoot := ""
	if strings.TrimSpace(stateDir) == "" {
		tempRoot = os.TempDir()
	}
	return inspectSessionsWithCache(stateDir, maxIdle, time.Now(), tempRoot, tempRoot != "")
}

func inspectSessionsAt(stateDir string, maxIdle time.Duration, now time.Time, tempRoot string) SessionDiagnostics {
	return inspectSessionsWithCache(stateDir, maxIdle, now, tempRoot, false)
}

func inspectSessionsWithCache(stateDir string, maxIdle time.Duration, now time.Time, tempRoot string, cacheTempScan bool) SessionDiagnostics {
	dir := sessionStoreDir(stateDir)
	diag := SessionDiagnostics{StateDir: dir}
	referencedProfileDirs := make(map[string]struct{})

	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
			if rerr != nil {
				continue
			}
			var st SessionState
			if json.Unmarshal(raw, &st) != nil {
				continue
			}
			if strings.TrimSpace(st.UserDataDir) != "" {
				referencedProfileDirs[filepath.Clean(st.UserDataDir)] = struct{}{}
			}
			if !st.Owned {
				diag.ActiveSessions++
				if st.Session != "" {
					diag.SessionNames = append(diag.SessionNames, st.Session)
				}
				continue
			}
			pidAlive := st.PID > 0 && processAlive(st.PID)
			updatedAt := time.UnixMilli(st.UpdatedAt)
			if st.UpdatedAt <= 0 {
				if info, ierr := e.Info(); ierr == nil {
					updatedAt = info.ModTime()
				}
			}
			expired := !st.Headed && maxIdle > 0 && now.Sub(updatedAt) > maxIdle
			if !pidAlive || expired {
				diag.StaleSessions++
				continue
			}
			diag.ActiveSessions++
			if st.Session != "" {
				diag.SessionNames = append(diag.SessionNames, st.Session)
			}
		}
	}

	slices.Sort(diag.SessionNames)

	if strings.TrimSpace(tempRoot) != "" {
		if cacheTempScan {
			for _, full := range listTempProfileDirsCached(tempRoot, now) {
				if _, ref := referencedProfileDirs[full]; !ref {
					diag.OrphanTempProfiles++
				}
			}
		} else if entries, err := os.ReadDir(tempRoot); err == nil {
			for _, e := range entries {
				if !e.IsDir() || !strings.HasPrefix(e.Name(), tempProfileDirPrefix) {
					continue
				}
				full := filepath.Clean(filepath.Join(tempRoot, e.Name()))
				if _, ref := referencedProfileDirs[full]; !ref {
					diag.OrphanTempProfiles++
				}
			}
		}
	}

	return diag
}

// ReapStaleSessions cleans up dead or idle-expired owned sessions and orphaned temp profiles.
// Owned == false sessions are never terminated or removed.
func ReapStaleSessions(stateDir string, maxIdle time.Duration) int {
	return reapStaleSessionsAt(stateDir, maxIdle, time.Now(), strings.TrimSpace(stateDir) == "")
}

func reapStaleSessionsAt(stateDir string, maxIdle time.Duration, now time.Time, cleanOrphanProfiles bool) int {
	reaped, _, _ := reapAndCollectSessionsAt(stateDir, maxIdle, now, cleanOrphanProfiles, false)
	return reaped
}

func reapAndCollectSessionsAt(stateDir string, maxIdle time.Duration, now time.Time, cleanOrphanProfiles, collectAlive bool) (int, []*SessionState, error) {
	dir := sessionStoreDir(stateDir)
	entries, err := os.ReadDir(dir)
	activeProfileDirs := make(map[string]struct{})
	var alive []*SessionState
	reaped := 0
	if err == nil {
		if collectAlive && len(entries) > 0 {
			alive = make([]*SessionState, 0, len(entries))
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			fullPath := filepath.Join(dir, e.Name())
			raw, rerr := os.ReadFile(fullPath)
			if rerr != nil {
				continue
			}
			var st SessionState
			if json.Unmarshal(raw, &st) != nil {
				continue
			}
			if !st.Owned {
				if strings.TrimSpace(st.UserDataDir) != "" {
					activeProfileDirs[filepath.Clean(st.UserDataDir)] = struct{}{}
				}
				if collectAlive && st.Session != "" {
					cp := st
					alive = append(alive, &cp)
				}
				continue
			}
			pidAlive := st.PID > 0 && processAlive(st.PID)
			updatedAt := time.UnixMilli(st.UpdatedAt)
			if st.UpdatedAt <= 0 {
				if info, ierr := e.Info(); ierr == nil {
					updatedAt = info.ModTime()
				}
			}
			expired := !st.Headed && maxIdle > 0 && now.Sub(updatedAt) > maxIdle
			if !pidAlive || expired {
				if pidAlive {
					terminateProcess(st.PID)
				}
				if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) {
					_ = os.RemoveAll(st.UserDataDir)
				}
				_ = os.Remove(fullPath)
				reaped++
				continue
			}
			if strings.TrimSpace(st.UserDataDir) != "" {
				activeProfileDirs[filepath.Clean(st.UserDataDir)] = struct{}{}
			}
			if collectAlive && st.Session != "" {
				cp := st
				alive = append(alive, &cp)
			}
		}
	}
	if cleanOrphanProfiles {
		profileMaxAge := maxIdle
		if profileMaxAge <= 0 {
			profileMaxAge = time.Hour
		}
		reapOrphanProfileDirs(os.TempDir(), activeProfileDirs, profileMaxAge, now)
	}
	return reaped, alive, err
}

func reapOrphanProfileDirs(tempRoot string, activeDirs map[string]struct{}, maxAge time.Duration, now time.Time) int {
	if strings.TrimSpace(tempRoot) == "" || maxAge <= 0 {
		return 0
	}
	entries, err := os.ReadDir(tempRoot)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), tempProfileDirPrefix) {
			continue
		}
		full := filepath.Clean(filepath.Join(tempRoot, e.Name()))
		if _, active := activeDirs[full]; active {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(info.ModTime()) > maxAge {
			if os.RemoveAll(full) == nil {
				removed++
			}
		}
	}
	return removed
}

// RunIdleWatchdog monitors an owned headless browser PID and terminates it once
// the session file has not been updated for idleTimeout.
func RunIdleWatchdog(ctx context.Context, sessionFile string, pid int, userDataDir string, tempProfile bool, idleTimeout time.Duration) {
	if pid <= 1 || pid == os.Getpid() || idleTimeout <= 0 || strings.TrimSpace(sessionFile) == "" {
		return
	}
	poll := idleTimeout / 4
	if poll < 100*time.Millisecond {
		poll = 100 * time.Millisecond
	}
	if poll > 30*time.Second {
		poll = 30 * time.Second
	}
	runIdleWatchdog(ctx, sessionFile, pid, userDataDir, tempProfile, idleTimeout, poll)
}

func runIdleWatchdog(ctx context.Context, sessionFile string, pid int, userDataDir string, tempProfile bool, idleTimeout, pollInterval time.Duration) {
	lastActive := time.Now()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		if !processAlive(pid) {
			return
		}
		ts, ok := sessionFileActivityForPID(sessionFile, pid)
		if !ok {
			return
		}
		if ts.After(lastActive) {
			lastActive = ts
		}
		if time.Since(lastActive) >= idleTimeout {
			if _, stillOwned := sessionFileActivityForPID(sessionFile, pid); !stillOwned {
				return
			}
			terminateProcess(pid)
			if tempProfile && isSafeTempProfileDir(userDataDir) {
				_ = os.RemoveAll(userDataDir)
			}
			if _, stillOwned := sessionFileActivityForPID(sessionFile, pid); stillOwned {
				_ = os.Remove(sessionFile)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type sessionActivityMeta struct {
	PID       int   `json:"pid"`
	UpdatedAt int64 `json:"updatedAt"`
}

type cachedSessionActivity struct {
	mtimeNano int64
	size      int64
	pid       int
	updatedAt int64
	valid     bool
}

var (
	sessionActivityCacheMu sync.RWMutex
	sessionActivityCache   = make(map[string]cachedSessionActivity, 16)
)

func sessionFileActivityForPID(sessionFile string, pid int) (time.Time, bool) {
	info, err := os.Stat(sessionFile)
	if err != nil {
		return time.Time{}, false
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	sessionActivityCacheMu.RLock()
	ent, ok := sessionActivityCache[sessionFile]
	sessionActivityCacheMu.RUnlock()
	if !ok || ent.mtimeNano != mtimeNano || ent.size != size {
		raw, rerr := os.ReadFile(sessionFile)
		if rerr != nil {
			return time.Time{}, false
		}
		var meta sessionActivityMeta
		valid := json.Unmarshal(raw, &meta) == nil
		ent = cachedSessionActivity{mtimeNano: mtimeNano, size: size, pid: meta.PID, updatedAt: meta.UpdatedAt, valid: valid}
		sessionActivityCacheMu.Lock()
		if len(sessionActivityCache) >= 64 {
			sessionActivityCache = make(map[string]cachedSessionActivity, 16)
		}
		sessionActivityCache[sessionFile] = ent
		sessionActivityCacheMu.Unlock()
	}
	if !ent.valid || ent.pid != pid {
		return time.Time{}, false
	}
	latest := info.ModTime()
	if ent.updatedAt > 0 {
		if ts := time.UnixMilli(ent.updatedAt); ts.After(latest) {
			latest = ts
		}
	}
	return latest, true
}

func ListSessions(stateDir string) ([]*SessionState, error) {
	_, out, err := reapAndCollectSessionsAt(stateDir, ResolveIdleTimeout(), time.Now(), strings.TrimSpace(stateDir) == "", true)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	slices.SortFunc(out, func(a, b *SessionState) int { return cmp.Compare(a.Session, b.Session) })
	return out, nil
}
func CloseSession(ctx context.Context, session string) error {
	return CloseSessionInDir(ctx, "", session)
}
func closeOwnedSessionProcess(ctx context.Context, st *SessionState) {
	if st == nil || !st.Owned {
		return
	}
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
	if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) {
		_ = os.RemoveAll(st.UserDataDir)
	}
}
func captureSessionActiveURL(ctx context.Context, st *SessionState) string {
	if st == nil || st.HTTPBase == "" {
		return ""
	}
	target, err := resolvePageTarget(ctx, st)
	if err != nil || target == nil {
		return ""
	}
	u := strings.TrimSpace(target.URL)
	if u == "" || strings.EqualFold(u, "about:blank") {
		return ""
	}
	return u
}
func CloseSessionInDir(ctx context.Context, stateDir, session string) error {
	opts := ResolveOptions(Options{Session: session, StateDir: stateDir})
	st, err := LoadSessionState(opts.StateDir, opts.Session)
	if err != nil || st == nil {
		removeSessionState(opts.StateDir, opts.Session)
		ReapStaleSessions(opts.StateDir, ResolveIdleTimeout())
		return nil
	}
	closeOwnedSessionProcess(ctx, st)
	removeSessionState(opts.StateDir, opts.Session)
	ReapStaleSessions(opts.StateDir, ResolveIdleTimeout())
	return nil
}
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
func EnsureSession(ctx context.Context, opts Options, launchIfMissing bool) (*SessionState, *CDPClient, error) {
	opts = ResolveOptions(opts)
	ReapStaleSessions(opts.StateDir, ResolveIdleTimeout())
	st, _ := LoadSessionState(opts.StateDir, opts.Session)
	if ep := strings.TrimSpace(opts.CDPEndpoint); ep != "" {
		if httpBase := cdpHTTPBase(ep); st == nil || st.HTTPBase != httpBase {
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, fmt.Errorf("connect to CDP endpoint %s: %w", ep, err)
			}
			st = &SessionState{Session: opts.Session, Owned: false, HTTPBase: httpBase, WSURL: ver.WebSocketDebuggerURL, Pinned: opts.PinTab}
		}
	}
	if st != nil && st.HTTPBase != "" {
		if _, err := FetchCDPVersion(ctx, st.HTTPBase); err != nil {
			// Brief single retry to avoid killing a busy or freshly starting browser on transient hiccups.
			retryTimer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-retryTimer.C:
			case <-ctx.Done():
				retryTimer.Stop()
				return nil, nil, ctx.Err()
			}
			if _, retryErr := FetchCDPVersion(ctx, st.HTTPBase); retryErr != nil {
				if st.Owned {
					if st.PID > 0 {
						terminateProcess(st.PID)
					}
					if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) {
						_ = os.RemoveAll(st.UserDataDir)
					}
					removeSessionState(opts.StateDir, opts.Session)
				}
				st = nil
			}
		}
	}
	launchedNow := false
	var promoteResumeURL string
	if st != nil && strings.TrimSpace(opts.CDPEndpoint) == "" {
		if opts.AutoConnect && st.Owned {
			httpBase, err := discoverRunningCDPFn(ctx)
			if err != nil {
				return nil, nil, err
			}
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, err
			}
			closeOwnedSessionProcess(ctx, st)
			removeSessionState(opts.StateDir, opts.Session)
			st = &SessionState{Session: opts.Session, Owned: false, HTTPBase: httpBase, WSURL: ver.WebSocketDebuggerURL, Pinned: opts.PinTab}
		} else if opts.Headed && st.Owned && !st.Headed {
			promoteResumeURL = captureSessionActiveURL(ctx, st)
			if strings.TrimSpace(opts.Profile) == "" && !st.TempProfile && strings.TrimSpace(st.UserDataDir) != "" {
				opts.Profile = st.UserDataDir
			}
			closeOwnedSessionProcess(ctx, st)
			removeSessionState(opts.StateDir, opts.Session)
			launched, err := launchManagedBrowserFn(ctx, opts)
			if err != nil {
				return nil, nil, err
			}
			st = launched
			launchedNow = true
		}
	}
	if st == nil {
		if !launchIfMissing {
			return nil, nil, fmt.Errorf("no active browser session %q (run 'pebble browser open <url>' first)", opts.Session)
		}
		if opts.AutoConnect {
			httpBase, err := discoverRunningCDPFn(ctx)
			if err != nil {
				return nil, nil, err
			}
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, err
			}
			st = &SessionState{Session: opts.Session, Owned: false, HTTPBase: httpBase, WSURL: ver.WebSocketDebuggerURL, Pinned: opts.PinTab}
		} else {
			launched, err := launchManagedBrowserFn(ctx, opts)
			if err != nil {
				return nil, nil, err
			}
			st = launched
			launchedNow = true
		}
	}
	cleanupLaunched := func() {
		if !launchedNow || st == nil || !st.Owned {
			return
		}
		if st.PID > 0 {
			terminateProcess(st.PID)
		}
		if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) {
			_ = os.RemoveAll(st.UserDataDir)
		}
		removeSessionState(opts.StateDir, opts.Session)
	}
	if opts.PinTab {
		st.Pinned = true
	}
	target, err := resolvePageTarget(ctx, st)
	if err != nil {
		cleanupLaunched()
		return nil, nil, err
	}
	st.TargetID = target.ID
	if err := SaveSessionState(opts.StateDir, st); err != nil {
		cleanupLaunched()
		return nil, nil, err
	}
	cli, err := DialCDP(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		cleanupLaunched()
		return nil, nil, err
	}
	if promoteResumeURL != "" {
		_ = cli.Call(ctx, "Page.navigate", map[string]any{"url": promoteResumeURL}, nil)
	}
	if launchedNow && st.Owned && !st.Headed && st.PID > 0 {
		startIdleWatchdog(sessionFilePath(opts.StateDir, st.Session), st.PID, st.UserDataDir, st.TempProfile, ResolveIdleTimeout())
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
		if st.Pinned {
			return nil, fmt.Errorf("pinned tab %s is no longer available", st.TargetID)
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
