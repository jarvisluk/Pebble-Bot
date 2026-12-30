package browser

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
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
	WSOnly      bool                `json:"wsOnly,omitempty"`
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
	launchManagedBrowserFn        = launchManagedBrowser
	discoverRunningCDPFn          = DiscoverRunningCDP
	discoverRunningCDPEndpointFn  = DiscoverRunningCDPEndpoint
	listRunningBrowserProcessesFn = listRunningBrowserProcesses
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

func canonicalPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return clean
}

func isProfileDirLockedByLivePID(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return false
	}
	target, err := os.Readlink(filepath.Join(trimmed, "SingletonLock"))
	if err != nil {
		return false
	}
	idx := strings.LastIndexByte(target, '-')
	if idx <= 0 || idx+1 >= len(target) {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(target[idx+1:]))
	if err != nil || pid <= 1 {
		return false
	}
	return processAlive(pid)
}

func runningBrowserProfileDirs(ctx context.Context) map[string]struct{} {
	if listRunningBrowserProcessesFn == nil {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	procs := listRunningBrowserProcessesFn(pctx)
	if len(procs) == 0 {
		return nil
	}
	dirs := make(map[string]struct{}, len(procs))
	for _, proc := range procs {
		info, ok := parseProcessBrowserFlags(proc)
		if !ok || strings.TrimSpace(info.userDataDir) == "" {
			continue
		}
		dirs[canonicalPath(info.userDataDir)] = struct{}{}
	}
	return dirs
}

func ResolveOptions(opts Options) Options {
	explicitLaunchIntent := opts.Headed || strings.TrimSpace(opts.Profile) != ""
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
	if !opts.AutoConnect && !explicitLaunchIntent {
		if v := strings.TrimSpace(os.Getenv("PEBBLE_BROWSER_AUTO_CONNECT")); v == "1" || strings.EqualFold(v, "true") {
			opts.AutoConnect = true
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
				referencedProfileDirs[canonicalPath(st.UserDataDir)] = struct{}{}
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
				if _, ref := referencedProfileDirs[canonicalPath(full)]; !ref {
					diag.OrphanTempProfiles++
				}
			}
		} else if entries, err := os.ReadDir(tempRoot); err == nil {
			for _, e := range entries {
				if !e.IsDir() || !strings.HasPrefix(e.Name(), tempProfileDirPrefix) {
					continue
				}
				full := canonicalPath(filepath.Join(tempRoot, e.Name()))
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
					activeProfileDirs[canonicalPath(st.UserDataDir)] = struct{}{}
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
				var liveAfterRecheck *SessionState
				didReap := false
				_ = withAdvisoryFileLock(fullPath+".lock", func() error {
					curRaw, cerr := os.ReadFile(fullPath)
					if cerr != nil {
						return nil
					}
					var cur SessionState
					if json.Unmarshal(curRaw, &cur) != nil {
						return nil
					}
					if !cur.Owned {
						cp := cur
						liveAfterRecheck = &cp
						return nil
					}
					curAlive := cur.PID > 0 && processAlive(cur.PID)
					curUpdatedAt := time.UnixMilli(cur.UpdatedAt)
					if cur.UpdatedAt <= 0 {
						if info, ierr := os.Stat(fullPath); ierr == nil {
							curUpdatedAt = info.ModTime()
						}
					}
					curExpired := !cur.Headed && maxIdle > 0 && now.Sub(curUpdatedAt) > maxIdle
					if curAlive && !curExpired {
						cp := cur
						liveAfterRecheck = &cp
						return nil
					}
					if curAlive {
						terminateProcess(cur.PID)
					}
					if cur.TempProfile && isSafeTempProfileDir(cur.UserDataDir) && !isProfileDirLockedByLivePID(cur.UserDataDir) {
						_ = os.RemoveAll(cur.UserDataDir)
					}
					_ = os.Remove(fullPath)
					didReap = true
					return nil
				})
				if didReap {
					reaped++
					continue
				}
				if liveAfterRecheck != nil {
					if strings.TrimSpace(liveAfterRecheck.UserDataDir) != "" {
						activeProfileDirs[canonicalPath(liveAfterRecheck.UserDataDir)] = struct{}{}
					}
					if collectAlive && liveAfterRecheck.Session != "" {
						alive = append(alive, liveAfterRecheck)
					}
				}
				continue
			}
			if strings.TrimSpace(st.UserDataDir) != "" {
				activeProfileDirs[canonicalPath(st.UserDataDir)] = struct{}{}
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
	normalizedActive := make(map[string]struct{}, len(activeDirs))
	for d := range activeDirs {
		if c := canonicalPath(d); c != "" {
			normalizedActive[c] = struct{}{}
		}
	}
	var candidates []string
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), tempProfileDirPrefix) {
			continue
		}
		full := filepath.Clean(filepath.Join(tempRoot, e.Name()))
		if _, active := normalizedActive[canonicalPath(full)]; active {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(info.ModTime()) > maxAge {
			candidates = append(candidates, full)
		}
	}
	if len(candidates) == 0 {
		return 0
	}
	var procDirs map[string]struct{}
	procDirsLoaded := false
	removed := 0
	for _, full := range candidates {
		if isProfileDirLockedByLivePID(full) {
			continue
		}
		if !procDirsLoaded {
			procDirs = runningBrowserProfileDirs(context.Background())
			procDirsLoaded = true
		}
		if _, inUse := procDirs[canonicalPath(full)]; inUse {
			continue
		}
		if os.RemoveAll(full) == nil {
			removed++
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
		ts, ok := sessionFileWatchdogActivityForPID(sessionFile, pid)
		if !ok {
			return
		}
		if ts.After(lastActive) {
			lastActive = ts
		}
		if time.Since(lastActive) >= idleTimeout {
			if _, stillOwned := sessionFileWatchdogActivityForPID(sessionFile, pid); !stillOwned {
				return
			}
			terminateProcess(pid)
			if tempProfile && isSafeTempProfileDir(userDataDir) {
				_ = os.RemoveAll(userDataDir)
			}
			if _, stillOwned := sessionFileWatchdogActivityForPID(sessionFile, pid); stillOwned {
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
	Owned     bool  `json:"owned"`
	Headed    bool  `json:"headed"`
	UpdatedAt int64 `json:"updatedAt"`
}

type cachedSessionActivity struct {
	mtimeNano int64
	size      int64
	pid       int
	owned     bool
	headed    bool
	updatedAt int64
	valid     bool
}

var (
	sessionActivityCacheMu sync.RWMutex
	sessionActivityCache   = make(map[string]cachedSessionActivity, 16)
)

func readCachedSessionActivity(sessionFile string) (cachedSessionActivity, os.FileInfo, bool) {
	info, err := os.Stat(sessionFile)
	if err != nil {
		return cachedSessionActivity{}, nil, false
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	sessionActivityCacheMu.RLock()
	ent, ok := sessionActivityCache[sessionFile]
	sessionActivityCacheMu.RUnlock()
	if !ok || ent.mtimeNano != mtimeNano || ent.size != size {
		raw, rerr := os.ReadFile(sessionFile)
		if rerr != nil {
			return cachedSessionActivity{}, nil, false
		}
		var meta sessionActivityMeta
		valid := json.Unmarshal(raw, &meta) == nil
		ent = cachedSessionActivity{mtimeNano: mtimeNano, size: size, pid: meta.PID, owned: meta.Owned, headed: meta.Headed, updatedAt: meta.UpdatedAt, valid: valid}
		sessionActivityCacheMu.Lock()
		if len(sessionActivityCache) >= 64 {
			sessionActivityCache = make(map[string]cachedSessionActivity, 16)
		}
		sessionActivityCache[sessionFile] = ent
		sessionActivityCacheMu.Unlock()
	}
	return ent, info, true
}

func sessionActivityLatestTime(ent cachedSessionActivity, info os.FileInfo) time.Time {
	latest := info.ModTime()
	if ent.updatedAt > 0 {
		if ts := time.UnixMilli(ent.updatedAt); ts.After(latest) {
			latest = ts
		}
	}
	return latest
}

func sessionFileActivityForPID(sessionFile string, pid int) (time.Time, bool) {
	ent, info, ok := readCachedSessionActivity(sessionFile)
	if !ok || !ent.valid || ent.pid != pid {
		return time.Time{}, false
	}
	return sessionActivityLatestTime(ent, info), true
}

func sessionFileWatchdogActivityForPID(sessionFile string, pid int) (time.Time, bool) {
	ent, info, ok := readCachedSessionActivity(sessionFile)
	if !ok || !ent.valid || !ent.owned || ent.headed || ent.pid != pid {
		return time.Time{}, false
	}
	return sessionActivityLatestTime(ent, info), true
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
func stopOwnedSessionProcess(ctx context.Context, st *SessionState) {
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
}
func closeOwnedSessionProcess(ctx context.Context, st *SessionState) {
	if st == nil || !st.Owned {
		return
	}
	stopOwnedSessionProcess(ctx, st)
	if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) {
		_ = os.RemoveAll(st.UserDataDir)
	}
}
func captureSessionActiveURL(ctx context.Context, st *SessionState) string {
	if st == nil || (st.HTTPBase == "" && st.WSURL == "") {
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
type pinnedTabUnavailableError struct {
	targetID string
}

func (e pinnedTabUnavailableError) Error() string {
	return fmt.Sprintf("pinned tab %s is no longer available", e.targetID)
}

func isCDPWebSocketURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "ws://") || strings.HasPrefix(lower, "wss://")
}

func isCDPPageWebSocketURL(raw string) bool {
	if !isCDPWebSocketURL(raw) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(u.Path), "/devtools/page/")
}

func pageTargetIDFromWSURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	const marker = "/devtools/page/"
	idx := strings.Index(strings.ToLower(u.Path), marker)
	if idx < 0 {
		return ""
	}
	return strings.Trim(u.Path[idx+len(marker):], "/")
}

func discoverAutoConnectEndpoint(ctx context.Context) (*DiscoveredCDP, error) {
	if discoverRunningCDPFn != nil && reflect.ValueOf(discoverRunningCDPFn).Pointer() != reflect.ValueOf(DiscoverRunningCDP).Pointer() {
		raw, err := discoverRunningCDPFn(ctx)
		if err != nil {
			return nil, err
		}
		raw = strings.TrimSpace(raw)
		if isCDPWebSocketURL(raw) {
			return &DiscoveredCDP{
				BrowserWSURL: raw,
				Port:         parseHTTPBasePort(cdpHTTPBase(raw)),
				WSOnly:       true,
			}, nil
		}
		httpBase := cdpHTTPBase(raw)
		return &DiscoveredCDP{
			HTTPBase: httpBase,
			Port:     parseHTTPBasePort(httpBase),
		}, nil
	}
	return discoverRunningCDPEndpointFn(ctx)
}

func dialAndVerifyBrowserWS(ctx context.Context, wsURL string) (*CDPClient, error) {
	cli, err := DialCDP(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	if !isCDPPageWebSocketURL(wsURL) {
		if _, err := GetBrowserVersionOverWS(ctx, cli); err != nil {
			_ = cli.Close()
			return nil, err
		}
	}
	return cli, nil
}

func connectExternalCDPEndpoint(ctx context.Context, session string, pinned bool, ep string) (*SessionState, *CDPClient, error) {
	ep = strings.TrimSpace(ep)
	httpBase := cdpHTTPBase(ep)
	port := parseHTTPBasePort(httpBase)
	if isCDPWebSocketURL(ep) {
		if !isCDPPageWebSocketURL(ep) && httpBase != "" {
			if ver, err := FetchCDPVersion(ctx, httpBase); err == nil && ver != nil {
				return &SessionState{
					Session:   session,
					Owned:     false,
					HTTPBase:  httpBase,
					WSURL:     ep,
					DebugPort: port,
					WSOnly:    false,
					Pinned:    pinned,
				}, nil, nil
			}
		}
		cli, err := dialAndVerifyBrowserWS(ctx, ep)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to CDP endpoint %s: %w", ep, err)
		}
		return &SessionState{
			Session:   session,
			Owned:     false,
			WSURL:     ep,
			DebugPort: port,
			WSOnly:    true,
			Pinned:    pinned,
		}, cli, nil
	}
	ver, err := FetchCDPVersion(ctx, httpBase)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to CDP endpoint %s: %w", ep, err)
	}
	return &SessionState{
		Session:   session,
		Owned:     false,
		HTTPBase:  httpBase,
		WSURL:     ver.WebSocketDebuggerURL,
		DebugPort: port,
		WSOnly:    false,
		Pinned:    pinned,
	}, nil, nil
}

func buildAutoConnectSessionState(ctx context.Context, session string, pinned bool, ep *DiscoveredCDP) (*SessionState, *CDPClient, error) {
	if ep == nil {
		return nil, nil, errNoRunningCDPEndpoint
	}
	if !ep.WSOnly && strings.TrimSpace(ep.HTTPBase) != "" {
		httpBase := strings.TrimSpace(ep.HTTPBase)
		wsURL := strings.TrimSpace(ep.BrowserWSURL)
		if wsURL == "" {
			ver, err := FetchCDPVersion(ctx, httpBase)
			if err != nil {
				return nil, nil, err
			}
			wsURL = ver.WebSocketDebuggerURL
		}
		return &SessionState{
			Session:   session,
			Owned:     false,
			HTTPBase:  httpBase,
			WSURL:     wsURL,
			DebugPort: cmp.Or(ep.Port, parseHTTPBasePort(httpBase)),
			WSOnly:    false,
			Pinned:    pinned,
		}, nil, nil
	}
	wsURL := strings.TrimSpace(ep.BrowserWSURL)
	if wsURL == "" {
		return nil, nil, errNoRunningCDPEndpoint
	}
	cli, err := dialAndVerifyBrowserWS(ctx, wsURL)
	if err != nil {
		return nil, nil, err
	}
	return &SessionState{
		Session:   session,
		Owned:     false,
		WSURL:     wsURL,
		DebugPort: cmp.Or(ep.Port, parseHTTPBasePort(cdpHTTPBase(wsURL))),
		WSOnly:    true,
		Pinned:    pinned,
	}, cli, nil
}

func isSameSessionEndpoint(a, b *SessionState) bool {
	if a == nil || b == nil {
		return false
	}
	if aWS, bWS := strings.TrimSpace(a.WSURL), strings.TrimSpace(b.WSURL); aWS != "" && bWS != "" && aWS == bWS {
		return true
	}
	if aHTTP, bHTTP := cdpHTTPBase(a.HTTPBase), cdpHTTPBase(b.HTTPBase); aHTTP != "" && bHTTP != "" && aHTTP == bHTTP {
		return true
	}
	aPort := a.DebugPort
	if aPort <= 0 {
		aPort = parseHTTPBasePort(cmp.Or(a.HTTPBase, cdpHTTPBase(a.WSURL)))
	}
	bPort := b.DebugPort
	if bPort <= 0 {
		bPort = parseHTTPBasePort(cmp.Or(b.HTTPBase, cdpHTTPBase(b.WSURL)))
	}
	return aPort > 0 && bPort > 0 && aPort == bPort
}

func isLiveOwnedHeadedSession(st *SessionState) bool {
	return st != nil && st.Owned && st.Headed && st.PID > 0 && processAlive(st.PID)
}

func cleanupUnreachableSession(opts Options, st *SessionState) {
	if st == nil || !st.Owned || isLiveOwnedHeadedSession(st) {
		return
	}
	if st.PID > 0 {
		terminateProcess(st.PID)
	}
	if st.TempProfile && isSafeTempProfileDir(st.UserDataDir) && !isProfileDirLockedByLivePID(st.UserDataDir) {
		_ = os.RemoveAll(st.UserDataDir)
	}
	removeSessionState(opts.StateDir, opts.Session)
}

func handleUnreachableSession(ctx context.Context, opts Options, st *SessionState, probeErr error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if isLiveOwnedHeadedSession(st) {
		return fmt.Errorf("headed browser session %q (pid=%d) is still running but its CDP endpoint is unreachable: %w (keep the window open or close it explicitly with 'pebble browser close --session %s')", opts.Session, st.PID, probeErr, opts.Session)
	}
	cleanupUnreachableSession(opts, st)
	return nil
}

func waitSessionRetryDelay(ctx context.Context) error {
	retryTimer := time.NewTimer(150 * time.Millisecond)
	defer retryTimer.Stop()
	select {
	case <-retryTimer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func EnsureSession(ctx context.Context, opts Options, launchIfMissing bool) (*SessionState, *CDPClient, error) {
	opts = ResolveOptions(opts)
	ReapStaleSessions(opts.StateDir, ResolveIdleTimeout())
	st, _ := LoadSessionState(opts.StateDir, opts.Session)
	var preDialedWS *CDPClient
	closePreDialed := func() {
		if preDialedWS != nil {
			_ = preDialedWS.Close()
			preDialedWS = nil
		}
	}

	if ep := strings.TrimSpace(opts.CDPEndpoint); ep != "" {
		sameEndpoint := false
		if st != nil {
			if isCDPWebSocketURL(ep) {
				sameEndpoint = st.WSURL == ep
			} else {
				sameEndpoint = !st.WSOnly && st.HTTPBase == cdpHTTPBase(ep)
			}
		}
		if !sameEndpoint {
			nextSt, cli, err := connectExternalCDPEndpoint(ctx, opts.Session, opts.PinTab, ep)
			if err != nil {
				return nil, nil, err
			}
			st = nextSt
			preDialedWS = cli
		}
	}

	if st != nil && preDialedWS == nil {
		if !st.WSOnly && st.HTTPBase != "" {
			if _, err := FetchCDPVersion(ctx, st.HTTPBase); err != nil {
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				// Brief single retry to avoid killing a busy or freshly starting browser on transient hiccups.
				if werr := waitSessionRetryDelay(ctx); werr != nil {
					return nil, nil, werr
				}
				if _, retryErr := FetchCDPVersion(ctx, st.HTTPBase); retryErr != nil {
					if ctx.Err() != nil {
						return nil, nil, ctx.Err()
					}
					if st.WSURL != "" {
						if cli, derr := dialAndVerifyBrowserWS(ctx, st.WSURL); derr == nil {
							st.WSOnly = true
							preDialedWS = cli
						} else {
							if herr := handleUnreachableSession(ctx, opts, st, derr); herr != nil {
								return nil, nil, herr
							}
							st = nil
						}
					} else {
						if herr := handleUnreachableSession(ctx, opts, st, retryErr); herr != nil {
							return nil, nil, herr
						}
						st = nil
					}
				}
			}
		} else if st.WSURL != "" {
			if cli, err := dialAndVerifyBrowserWS(ctx, st.WSURL); err == nil {
				preDialedWS = cli
			} else {
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				if werr := waitSessionRetryDelay(ctx); werr != nil {
					return nil, nil, werr
				}
				if cli, retryErr := dialAndVerifyBrowserWS(ctx, st.WSURL); retryErr == nil {
					preDialedWS = cli
				} else {
					if herr := handleUnreachableSession(ctx, opts, st, retryErr); herr != nil {
						return nil, nil, herr
					}
					st = nil
				}
			}
		}
	}

	launchedNow := false
	var promoteResumeURL string
	if st != nil && strings.TrimSpace(opts.CDPEndpoint) == "" {
		if opts.AutoConnect && st.Owned && !st.Headed {
			ep, err := discoverAutoConnectEndpoint(ctx)
			if err != nil {
				closePreDialed()
				return nil, nil, err
			}
			nextSt, cli, err := buildAutoConnectSessionState(ctx, opts.Session, opts.PinTab, ep)
			if err != nil {
				closePreDialed()
				return nil, nil, err
			}
			if isSameSessionEndpoint(st, nextSt) {
				if cli != nil {
					_ = cli.Close()
				}
			} else {
				closePreDialed()
				closeOwnedSessionProcess(ctx, st)
				removeSessionState(opts.StateDir, opts.Session)
				st = nextSt
				preDialedWS = cli
			}
		} else if opts.Headed && st.Owned && !st.Headed {
			promoteResumeURL = captureSessionActiveURL(ctx, st)
			reusedTempProfile := false
			if strings.TrimSpace(opts.Profile) == "" && strings.TrimSpace(st.UserDataDir) != "" {
				if !st.TempProfile || isSafeTempProfileDir(st.UserDataDir) {
					opts.Profile = st.UserDataDir
					reusedTempProfile = st.TempProfile
				}
			}
			closePreDialed()
			if reusedTempProfile {
				stopOwnedSessionProcess(ctx, st)
			} else {
				closeOwnedSessionProcess(ctx, st)
			}
			removeSessionState(opts.StateDir, opts.Session)
			launched, err := launchManagedBrowserFn(ctx, opts)
			if err != nil {
				if reusedTempProfile && isSafeTempProfileDir(st.UserDataDir) && !isProfileDirLockedByLivePID(st.UserDataDir) {
					_ = os.RemoveAll(st.UserDataDir)
				}
				return nil, nil, err
			}
			if reusedTempProfile {
				launched.TempProfile = true
			}
			st = launched
			launchedNow = true
		}
	}
	if st == nil {
		if !launchIfMissing {
			closePreDialed()
			return nil, nil, fmt.Errorf("no active browser session %q (run 'pebble browser open <url>' first)", opts.Session)
		}
		if opts.AutoConnect {
			ep, err := discoverAutoConnectEndpoint(ctx)
			if err != nil {
				return nil, nil, err
			}
			nextSt, cli, err := buildAutoConnectSessionState(ctx, opts.Session, opts.PinTab, ep)
			if err != nil {
				return nil, nil, err
			}
			st = nextSt
			preDialedWS = cli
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
		closePreDialed()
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
	target, cli, err := connectSessionPage(ctx, st, preDialedWS)
	preDialedWS = nil
	if err != nil {
		cleanupLaunched()
		return nil, nil, err
	}
	st.TargetID = target.ID
	if err := SaveSessionState(opts.StateDir, st); err != nil {
		_ = cli.Close()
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

func selectPageTarget(st *SessionState, targets []TargetInfo, requirePageWS bool) (*TargetInfo, error) {
	if st.TargetID != "" {
		for i := range targets {
			if targets[i].ID == st.TargetID && targets[i].Type == "page" && (!requirePageWS || targets[i].WebSocketDebuggerURL != "") {
				return &targets[i], nil
			}
		}
		if st.Pinned {
			return nil, pinnedTabUnavailableError{targetID: st.TargetID}
		}
	}
	for i := range targets {
		if targets[i].Type == "page" && (!requirePageWS || targets[i].WebSocketDebuggerURL != "") {
			return &targets[i], nil
		}
	}
	return nil, nil
}

func resolvePageTargetHTTP(ctx context.Context, st *SessionState) (*TargetInfo, error) {
	if st == nil || st.HTTPBase == "" {
		return nil, errors.New("browser session has no CDP HTTP endpoint")
	}
	targets, err := ListCDPTargets(ctx, st.HTTPBase)
	if err != nil {
		return nil, err
	}
	chosen, err := selectPageTarget(st, targets, true)
	if err != nil {
		return nil, err
	}
	if chosen != nil {
		return chosen, nil
	}
	return CreateCDPTab(ctx, st.HTTPBase, "about:blank")
}

func resolvePageTargetOverWS(ctx context.Context, st *SessionState, cli *CDPClient) (*TargetInfo, error) {
	targets, err := ListTargetsOverWS(ctx, cli)
	if err != nil {
		return nil, err
	}
	chosen, err := selectPageTarget(st, targets, false)
	if err != nil {
		return nil, err
	}
	if chosen != nil {
		return chosen, nil
	}
	return CreateTargetOverWS(ctx, cli, "about:blank")
}

func connectSessionPage(ctx context.Context, st *SessionState, preDialedWS *CDPClient) (*TargetInfo, *CDPClient, error) {
	if st == nil {
		if preDialedWS != nil {
			_ = preDialedWS.Close()
		}
		return nil, nil, errors.New("browser session is nil")
	}
	if isCDPPageWebSocketURL(st.WSURL) {
		cli := preDialedWS
		if cli == nil {
			var err error
			cli, err = DialCDP(ctx, st.WSURL)
			if err != nil {
				return nil, nil, err
			}
		}
		targetID := cmp.Or(st.TargetID, pageTargetIDFromWSURL(st.WSURL))
		return &TargetInfo{ID: targetID, Type: "page", WebSocketDebuggerURL: st.WSURL}, cli, nil
	}

	var httpErr error
	if !st.WSOnly && st.HTTPBase != "" && preDialedWS == nil {
		target, err := resolvePageTargetHTTP(ctx, st)
		if err == nil && target != nil && target.WebSocketDebuggerURL != "" {
			cli, derr := DialCDP(ctx, target.WebSocketDebuggerURL)
			if derr == nil {
				return target, cli, nil
			}
			httpErr = derr
		} else {
			if errors.As(err, &pinnedTabUnavailableError{}) {
				return nil, nil, err
			}
			httpErr = err
		}
		if strings.TrimSpace(st.WSURL) == "" {
			return nil, nil, httpErr
		}
	}

	cli := preDialedWS
	if cli == nil {
		if strings.TrimSpace(st.WSURL) == "" {
			if httpErr != nil {
				return nil, nil, httpErr
			}
			return nil, nil, errors.New("browser session has no CDP WebSocket endpoint")
		}
		var derr error
		cli, derr = DialCDP(ctx, st.WSURL)
		if derr != nil {
			return nil, nil, derr
		}
	}
	target, err := resolvePageTargetOverWS(ctx, st, cli)
	if err != nil {
		_ = cli.Close()
		return nil, nil, err
	}
	if _, err := AttachPageTargetOverWS(ctx, cli, target.ID); err != nil {
		_ = cli.Close()
		return nil, nil, err
	}
	if st.HTTPBase == "" || httpErr != nil {
		st.WSOnly = true
	}
	return target, cli, nil
}

func resolvePageTarget(ctx context.Context, st *SessionState) (*TargetInfo, error) {
	if st == nil {
		return nil, errors.New("browser session is nil")
	}
	if isCDPPageWebSocketURL(st.WSURL) {
		return &TargetInfo{
			ID:                   cmp.Or(st.TargetID, pageTargetIDFromWSURL(st.WSURL)),
			Type:                 "page",
			WebSocketDebuggerURL: st.WSURL,
		}, nil
	}
	var httpErr error
	if !st.WSOnly && st.HTTPBase != "" {
		target, err := resolvePageTargetHTTP(ctx, st)
		if err == nil || errors.As(err, &pinnedTabUnavailableError{}) {
			return target, err
		}
		httpErr = err
	}
	if strings.TrimSpace(st.WSURL) == "" {
		if httpErr != nil {
			return nil, httpErr
		}
		return nil, errors.New("browser session has no CDP endpoint")
	}
	cli, err := DialCDP(ctx, st.WSURL)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	return resolvePageTargetOverWS(ctx, st, cli)
}

func withBrowserWSClient(ctx context.Context, st *SessionState, cli *CDPClient, fn func(*CDPClient) error) error {
	if cli != nil && cli.SessionID() != "" {
		return fn(cli)
	}
	if st == nil || strings.TrimSpace(st.WSURL) == "" || isCDPPageWebSocketURL(st.WSURL) {
		return errors.New("browser session has no browser-level CDP WebSocket endpoint")
	}
	rootCli, err := DialCDP(ctx, st.WSURL)
	if err != nil {
		return err
	}
	defer rootCli.Close()
	return fn(rootCli)
}

func listSessionTargets(ctx context.Context, st *SessionState, cli *CDPClient) ([]TargetInfo, error) {
	var httpErr error
	if st != nil && !st.WSOnly && st.HTTPBase != "" {
		targets, err := ListCDPTargets(ctx, st.HTTPBase)
		if err == nil {
			return targets, nil
		}
		httpErr = err
	}
	var targets []TargetInfo
	wsErr := withBrowserWSClient(ctx, st, cli, func(c *CDPClient) error {
		var err error
		targets, err = ListTargetsOverWS(ctx, c)
		return err
	})
	if wsErr == nil {
		return targets, nil
	}
	if httpErr != nil {
		return nil, httpErr
	}
	return nil, wsErr
}

func createSessionTab(ctx context.Context, st *SessionState, cli *CDPClient, targetURL string) (*TargetInfo, error) {
	var httpErr error
	if st != nil && !st.WSOnly && st.HTTPBase != "" {
		t, err := CreateCDPTab(ctx, st.HTTPBase, targetURL)
		if err == nil {
			return t, nil
		}
		httpErr = err
	}
	var created *TargetInfo
	wsErr := withBrowserWSClient(ctx, st, cli, func(c *CDPClient) error {
		var err error
		created, err = CreateTargetOverWS(ctx, c, targetURL)
		return err
	})
	if wsErr == nil {
		return created, nil
	}
	if httpErr != nil {
		return nil, httpErr
	}
	return nil, wsErr
}

func activateSessionTab(ctx context.Context, st *SessionState, cli *CDPClient, targetID string) error {
	var httpErr error
	if st != nil && !st.WSOnly && st.HTTPBase != "" {
		if err := ActivateCDPTab(ctx, st.HTTPBase, targetID); err == nil {
			return nil
		} else {
			httpErr = err
		}
	}
	wsErr := withBrowserWSClient(ctx, st, cli, func(c *CDPClient) error {
		return ActivateTargetOverWS(ctx, c, targetID)
	})
	if wsErr == nil {
		return nil
	}
	if httpErr != nil {
		return httpErr
	}
	return wsErr
}

func closeSessionTab(ctx context.Context, st *SessionState, cli *CDPClient, targetID string) error {
	var httpErr error
	if st != nil && !st.WSOnly && st.HTTPBase != "" {
		if err := CloseCDPTab(ctx, st.HTTPBase, targetID); err == nil {
			return nil
		} else {
			httpErr = err
		}
	}
	wsErr := withBrowserWSClient(ctx, st, cli, func(c *CDPClient) error {
		return CloseTargetOverWS(ctx, c, targetID)
	})
	if wsErr == nil {
		return nil
	}
	if httpErr != nil {
		return httpErr
	}
	return wsErr
}
