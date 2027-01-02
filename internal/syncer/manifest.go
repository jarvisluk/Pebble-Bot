package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	MaxSyncFileSize         = 50 * 1024 * 1024
	smallSyncFileReadCutoff = 1 << 20 // 1 MiB: single-read small files; stream larger files
	syncCopyBufSize         = 128 * 1024
	syncSmallHashBufSize    = 32 * 1024
)

// ErrLocalFileExceedsMaxSyncSize indicates that the target path already exists
// locally as a regular file larger than MaxSyncFileSize and must be skipped
// instead of overwritten or hashed during sync.
var ErrLocalFileExceedsMaxSyncSize = errors.New("local file exceeds max sync size")

// ErrSyncFileChangedDuringPush indicates that a file's size or content changed
// on disk after BuildManifest captured its VC/SHA256. Callers must skip pushing
// the mutated content under the stale VC and let the next manifest pass advance VC.
var ErrSyncFileChangedDuringPush = errors.New("sync file changed during push")

var (
	syncCopyBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, syncCopyBufSize)
			return &b
		},
	}
	syncSmallHashBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, syncSmallHashBufSize)
			return &b
		},
	}
	syncSHA256Pool = sync.Pool{
		New: func() any {
			return sha256.New()
		},
	}
)

type FileEntry struct {
	Path        string      `json:"path"`
	Size        int64       `json:"size"`
	ModTimeUnix int64       `json:"modTimeUnix"`
	SHA256      string      `json:"sha256"`
	Executable  bool        `json:"executable,omitempty"`
	Deleted     bool        `json:"deleted,omitempty"`
	VC          VectorClock `json:"vc,omitempty"`
	UpdatedBy   string      `json:"updatedBy,omitempty"`
	UpdatedAt   string      `json:"updatedAt,omitempty"`
}
type Manifest struct {
	HostID      string      `json:"hostId"`
	GeneratedAt string      `json:"generatedAt"`
	Files       []FileEntry `json:"files"`
}

// ManifestSnapshot holds an immutable Manifest alongside its precomputed ETag
// and lazily-cached JSON / gzipped-JSON response bytes so HTTP handlers can
// serve 304 Not Modified and 200 OK without re-hashing, re-marshaling, or
// re-compressing on every request.
type ManifestSnapshot struct {
	Manifest *Manifest
	ETag     string

	jsonOnce  sync.Once
	jsonBytes []byte
	jsonErr   error

	gzOnce    sync.Once
	gzipBytes []byte
	gzOK      bool
}

// NewManifestSnapshot wraps m with a precomputed content ETag.
func NewManifestSnapshot(m *Manifest) *ManifestSnapshot {
	if m == nil {
		return &ManifestSnapshot{ETag: ComputeManifestETag(nil)}
	}
	return &ManifestSnapshot{
		Manifest: m,
		ETag:     ComputeManifestETag(m),
	}
}

// JSONBytes returns the cached JSON encoding of the snapshot's manifest.
// Callers must treat the returned slice as immutable.
func (ms *ManifestSnapshot) JSONBytes() ([]byte, error) {
	if ms == nil || ms.Manifest == nil {
		return nil, errors.New("manifest snapshot is nil")
	}
	ms.jsonOnce.Do(func() {
		ms.jsonBytes, ms.jsonErr = MarshalManifestJSON(ms.Manifest)
	})
	return ms.jsonBytes, ms.jsonErr
}

// MarshalManifestJSON encodes m into JSON with exact encoding/json byte parity
// while avoiding reflection and per-entry allocations.
func MarshalManifestJSON(m *Manifest) ([]byte, error) {
	if m == nil {
		return []byte("null"), nil
	}
	est := 64 + len(m.HostID) + len(m.GeneratedAt)
	for i := range m.Files {
		f := &m.Files[i]
		est += 96 + len(f.Path) + len(f.SHA256) + len(f.UpdatedBy) + len(f.UpdatedAt) + len(f.VC)*24
	}
	dst := make([]byte, 0, est)
	dst = append(dst, `{"hostId":`...)
	dst = appendJSONStringSyncer(dst, m.HostID)
	dst = append(dst, `,"generatedAt":`...)
	dst = appendJSONStringSyncer(dst, m.GeneratedAt)
	if m.Files == nil {
		dst = append(dst, `,"files":null}`...)
		return dst, nil
	}
	dst = append(dst, `,"files":[`...)
	for i := range m.Files {
		if i > 0 {
			dst = append(dst, ',')
		}
		f := &m.Files[i]
		dst = append(dst, `{"path":`...)
		dst = appendJSONStringSyncer(dst, f.Path)
		dst = append(dst, `,"size":`...)
		dst = strconv.AppendInt(dst, f.Size, 10)
		dst = append(dst, `,"modTimeUnix":`...)
		dst = strconv.AppendInt(dst, f.ModTimeUnix, 10)
		dst = append(dst, `,"sha256":`...)
		dst = appendJSONStringSyncer(dst, f.SHA256)
		if f.Executable {
			dst = append(dst, `,"executable":true`...)
		}
		if f.Deleted {
			dst = append(dst, `,"deleted":true`...)
		}
		if len(f.VC) > 0 {
			dst = append(dst, `,"vc":`...)
			dst = f.VC.appendJSON(dst)
		}
		if f.UpdatedBy != "" {
			dst = append(dst, `,"updatedBy":`...)
			dst = appendJSONStringSyncer(dst, f.UpdatedBy)
		}
		if f.UpdatedAt != "" {
			dst = append(dst, `,"updatedAt":`...)
			dst = appendJSONStringSyncer(dst, f.UpdatedAt)
		}
		dst = append(dst, '}')
	}
	dst = append(dst, ']', '}')
	return dst, nil
}

const syncerHexDigits = "0123456789abcdef"

func appendJSONStringSyncer(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', syncerHexDigits[b>>4], syncerHexDigits[b&0x0f])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, `\ufffd`...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', syncerHexDigits[c&0xf])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	dst = append(dst, '"')
	return dst
}

// GzipJSONBytes returns the cached gzip-compressed JSON encoding when
// compression is worthwhile (body >= syncerGzipMinBodyBytes and smaller than raw).
// Callers must treat the returned slice as immutable.
func (ms *ManifestSnapshot) GzipJSONBytes() ([]byte, bool) {
	if ms == nil || ms.Manifest == nil {
		return nil, false
	}
	ms.gzOnce.Do(func() {
		raw, err := ms.JSONBytes()
		if err != nil || len(raw) < syncerGzipMinBodyBytes {
			return
		}
		if gz, ok := maybeGzipBytes(raw); ok {
			ms.gzipBytes = gz
			ms.gzOK = true
		}
	})
	return ms.gzipBytes, ms.gzOK
}

// ComputeManifestETag returns a weak ETag covering the manifest's HostID and
// file entries (independent of GeneratedAt) using zero-reflection formatting.
func ComputeManifestETag(m *Manifest) string {
	h := sha256.New()
	if m != nil {
		var scratch [4096]byte
		buf := scratch[:0]
		if len(m.HostID) <= len(scratch) {
			buf = append(buf, m.HostID...)
		} else {
			_, _ = io.WriteString(h, m.HostID)
		}
		for i := range m.Files {
			f := &m.Files[i]
			// Upper bound for a single entry before VC; flush before appending if tight.
			need := 32 + len(f.Path) + len(f.SHA256) + len(f.VC)*24
			if len(buf) > 0 && len(buf)+need > cap(buf) {
				_, _ = h.Write(buf)
				buf = buf[:0]
			}
			buf = append(buf, 0)
			buf = append(buf, f.Path...)
			buf = append(buf, '|')
			buf = append(buf, f.SHA256...)
			buf = append(buf, '|')
			buf = strconv.AppendInt(buf, f.Size, 10)
			buf = append(buf, '|')
			buf = strconv.AppendInt(buf, f.ModTimeUnix, 10)
			if f.Deleted {
				buf = append(buf, "|D"...)
			}
			if len(f.VC) > 0 {
				buf = append(buf, '|')
				buf = f.VC.appendJSON(buf)
			}
			if len(buf) >= cap(buf)-256 {
				_, _ = h.Write(buf)
				buf = buf[:0]
			}
		}
		if len(buf) > 0 {
			_, _ = h.Write(buf)
		}
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var out [36]byte
	out[0], out[1], out[2] = 'W', '/', '"'
	hex.Encode(out[3:35], sum[:16])
	out[35] = '"'
	return string(out[:])
}

var (
	platformInstructionsLower       = strings.ToLower(config.PlatformInstructionsFilename)
	legacyPlatformInstructionsLower = strings.ToLower(config.LegacyPlatformInstructionsFilename)
	mediaRelPrefix                  = config.DefaultMediaRelDir + "/"
	managedBuiltinSkillMarkers      = buildManagedBuiltinSkillMarkers()
	managedBuiltinRuleMarkers       = []string{
		"/.agents/rules/pebble.md",
		"/.agents/rules/bot-hub.md",
		"/.agents/rules/user-prefs.md",
	}
)

func buildManagedBuiltinSkillMarkers() []string {
	names := config.BuiltinWorkspaceSkillNames()
	out := make([]string, 0, len(names)*2)
	for _, name := range names {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" {
			continue
		}
		out = append(out, "/.agents/skills/"+lower, "/.claude/skills/"+lower)
	}
	return out
}

func isPebbleManagedDotPath(clean string) bool {
	if strings.Index(clean, "/.") < 0 {
		return false
	}
	for _, marker := range managedBuiltinSkillMarkers {
		if hasFoldSuffix(clean, marker) || containsFold(clean, marker+"/") {
			return true
		}
	}
	for _, marker := range managedBuiltinRuleMarkers {
		if hasFoldSuffix(clean, marker) || containsFold(clean, marker+"/") {
			return true
		}
	}
	return false
}

// IsPebbleManagedWorkspacePath reports whether relPath is a non-secret workspace
// file automatically materialized locally by Pebble (platform instructions,
// built-in skills and their reference docs, or built-in harness rule mirrors).
// Secret-bearing local configs (.env, .pebble, opencode.json, mcp_config.json,
// .pi/mcp.json), traversal paths, and user-authored custom skills/rules return false.
func IsPebbleManagedWorkspacePath(relPath string) bool {
	p := strings.TrimSpace(relPath)
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	if p[0] == '/' {
		return false
	}
	clean := p
	if strings.Contains(p, "//") || strings.Contains(p, "/.") || p[0] == '.' || p[len(p)-1] == '/' {
		clean = path.Clean(p)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return false
	}
	if !strings.HasPrefix(clean, "workspaces/") || clean == "workspaces" {
		return false
	}
	var seg1, base string
	segIdx := 0
	rest := clean
	for {
		slash := strings.IndexByte(rest, '/')
		var seg string
		if slash < 0 {
			seg = rest
		} else {
			seg = rest[:slash]
		}
		if isDisallowedSyncSegment(seg) {
			return false
		}
		if segIdx == 1 {
			seg1 = seg
		} else if segIdx == 2 && strings.EqualFold(seg, "_shared") && !strings.EqualFold(seg1, "_shared") {
			return false
		}
		if slash < 0 {
			base = seg
			break
		}
		rest = rest[slash+1:]
		segIdx++
	}
	if strings.EqualFold(base, "opencode.json") {
		return false
	}
	if strings.Index(clean, "/.") >= 0 {
		if hasFoldSuffix(clean, "/.agents/mcp_config.json") ||
			containsFold(clean, "/.agents/mcp_config.json/") ||
			hasFoldSuffix(clean, "/.pi/mcp.json") ||
			containsFold(clean, "/.pi/mcp.json/") {
			return false
		}
	}
	if strings.IndexByte(base, '.') >= 0 {
		if hasSyncTempPrefix(base) || containsFold(base, ".conflict-") || hasDisallowedSyncExt(base) {
			return false
		}
	}
	if strings.EqualFold(base, platformInstructionsLower) ||
		strings.EqualFold(base, legacyPlatformInstructionsLower) ||
		strings.EqualFold(base, "claude.md") {
		return true
	}
	return isPebbleManagedDotPath(clean)
}

func isDisallowedSyncSegment(seg string) bool {
	if len(seg) == 0 {
		return true
	}
	switch len(seg) {
	case 1:
		return seg == "."
	case 2:
		return seg == ".."
	case 4:
		return strings.EqualFold(seg, ".git") || strings.EqualFold(seg, "venv") || strings.EqualFold(seg, ".env")
	case 5:
		return strings.EqualFold(seg, ".venv") || (len(seg) >= 5 && strings.EqualFold(seg[:5], ".env."))
	case 7:
		return strings.EqualFold(seg, ".pebble") || strings.EqualFold(seg[:5], ".env.")
	case 9:
		return strings.EqualFold(seg, ".ds_store") || strings.EqualFold(seg[:5], ".env.")
	case 11:
		return strings.EqualFold(seg, "__pycache__") || strings.EqualFold(seg, ".mypy_cache") || strings.EqualFold(seg[:5], ".env.")
	case 12:
		return strings.EqualFold(seg, "node_modules") || strings.EqualFold(seg[:5], ".env.")
	case 13:
		return strings.EqualFold(seg, ".pytest_cache") || strings.EqualFold(seg[:5], ".env.")
	default:
		return len(seg) > 5 && strings.EqualFold(seg[:5], ".env.")
	}
}

func hasFoldSuffix(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func containsFold(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	if len(s) < len(sub) {
		return false
	}
	firstLo := sub[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	} else if firstLo >= 'A' && firstLo <= 'Z' {
		firstLo = firstLo + ('a' - 'A')
	}
	limit := len(s) - len(sub)
	for i := 0; i <= limit; i++ {
		if s[i] == firstLo || s[i] == firstHi {
			if strings.EqualFold(s[i:i+len(sub)], sub) {
				return true
			}
		}
	}
	return false
}

func ShouldSyncPath(relPath string) bool {
	p := strings.TrimSpace(relPath)
	if p == "" || strings.ContainsRune(p, 0) {
		return false
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	if p[0] == '/' {
		return false
	}
	clean := p
	if strings.Contains(p, "//") || strings.Contains(p, "/.") || p[0] == '.' || p[len(p)-1] == '/' {
		clean = path.Clean(p)
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return false
	}
	isWorkspace := strings.HasPrefix(clean, "workspaces/")
	if isMedia := strings.HasPrefix(clean, mediaRelPrefix); !isWorkspace && !isMedia {
		return false
	}
	if clean == "workspaces" || clean == config.DefaultMediaRelDir {
		return false
	}
	var seg1, base string
	segIdx := 0
	rest := clean
	for {
		slash := strings.IndexByte(rest, '/')
		var seg string
		if slash < 0 {
			seg = rest
		} else {
			seg = rest[:slash]
		}
		if isDisallowedSyncSegment(seg) {
			return false
		}
		if segIdx == 1 {
			seg1 = seg
		} else if isWorkspace && segIdx == 2 && strings.EqualFold(seg, "_shared") && !strings.EqualFold(seg1, "_shared") {
			return false
		}
		if slash < 0 {
			base = seg
			break
		}
		rest = rest[slash+1:]
		segIdx++
	}
	if strings.EqualFold(base, "opencode.json") ||
		strings.EqualFold(base, platformInstructionsLower) ||
		strings.EqualFold(base, legacyPlatformInstructionsLower) ||
		strings.EqualFold(base, "claude.md") {
		return false
	}
	if strings.Index(clean, "/.") >= 0 {
		if hasFoldSuffix(clean, "/.agents/mcp_config.json") ||
			containsFold(clean, "/.agents/mcp_config.json/") ||
			hasFoldSuffix(clean, "/.pi/mcp.json") ||
			containsFold(clean, "/.pi/mcp.json/") {
			return false
		}
		if isPebbleManagedDotPath(clean) {
			return false
		}
	}
	if strings.IndexByte(base, '.') >= 0 {
		if hasSyncTempPrefix(base) || containsFold(base, ".conflict-") || hasDisallowedSyncExt(base) {
			return false
		}
	}
	return true
}

func hasSyncTempPrefix(base string) bool {
	return len(base) >= 6 && strings.EqualFold(base[:6], ".sync-")
}

func hasDisallowedSyncExt(base string) bool {
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 {
		return false
	}
	ext := base[dot:]
	switch len(ext) {
	case 3:
		return strings.EqualFold(ext, ".db")
	case 4:
		return strings.EqualFold(ext, ".pyc") ||
			strings.EqualFold(ext, ".pyo") ||
			strings.EqualFold(ext, ".tmp") ||
			strings.EqualFold(ext, ".swp") ||
			strings.EqualFold(ext, ".swo")
	case 5:
		return strings.EqualFold(ext, ".part") ||
			strings.EqualFold(ext, ".lock")
	case 7:
		return strings.EqualFold(ext, ".db-wal") ||
			strings.EqualFold(ext, ".db-shm") ||
			strings.EqualFold(ext, ".sqlite")
	case 8:
		return strings.EqualFold(ext, ".session") ||
			strings.EqualFold(ext, ".sqlite3")
	case 11:
		return strings.EqualFold(ext, ".db-journal") ||
			strings.EqualFold(ext, ".sqlite-wal") ||
			strings.EqualFold(ext, ".sqlite-shm")
	case 12:
		return strings.EqualFold(ext, ".session-wal") ||
			strings.EqualFold(ext, ".session-shm") ||
			strings.EqualFold(ext, ".sqlite3-wal") ||
			strings.EqualFold(ext, ".sqlite3-shm")
	case 15:
		return strings.EqualFold(ext, ".sqlite-journal")
	case 16:
		return strings.EqualFold(ext, ".session-journal") ||
			strings.EqualFold(ext, ".sqlite3-journal")
	}
	return false
}

type manifestWalkMeta struct {
	walkedRoots    map[string]bool
	skippedPaths   map[string]struct{}
	skippedSymDirs []string
}

func (wm *manifestWalkMeta) mightExistOnDisk(relPath, root string) bool {
	if wm == nil || !wm.walkedRoots[root] {
		return true
	}
	if _, skipped := wm.skippedPaths[relPath]; skipped {
		return true
	}
	for _, sym := range wm.skippedSymDirs {
		if relPath == sym || (len(relPath) > len(sym) && relPath[len(sym)] == '/' && strings.HasPrefix(relPath, sym)) {
			return true
		}
	}
	return false
}

func shouldSkipSyncDir(root, rel, name string) bool {
	if rel == root {
		return false
	}
	if isDisallowedSyncSegment(name) {
		return true
	}
	// Prune workspaces/<bot>/_shared when <bot> != "_shared".
	if root == "workspaces" && strings.EqualFold(name, "_shared") {
		rest := strings.TrimPrefix(rel, "workspaces/")
		if seg1, sub, ok := strings.Cut(rest, "/"); ok && strings.EqualFold(sub, "_shared") && !strings.EqualFold(seg1, "_shared") {
			return true
		}
	}
	// Prune rare directories masquerading as disallowed MCP config paths, plus
	// built-in Pebble skill/rule trees materialized locally per host.
	if (len(name) == 15 && strings.EqualFold(name, "mcp_config.json") && hasFoldSuffix(rel, "/.agents/mcp_config.json")) ||
		(len(name) == 8 && strings.EqualFold(name, "mcp.json") && hasFoldSuffix(rel, "/.pi/mcp.json")) {
		return true
	}
	if isPebbleManagedDotPath(rel) {
		return true
	}
	return false
}

// shouldSyncWalkedFile validates a leaf filename discovered by walkSyncDir,
// where ancestor directories have already passed shouldSkipSyncDir and rel is
// guaranteed to be a clean slash-separated path under "workspaces/" or media.
func shouldSyncWalkedFile(rel, base string) bool {
	if isDisallowedSyncSegment(base) {
		return false
	}
	switch len(base) {
	case 8:
		if strings.EqualFold(base, "mcp.json") && hasFoldSuffix(rel, "/.pi/mcp.json") {
			return false
		}
	case 9:
		if strings.EqualFold(base, "claude.md") {
			return false
		}
	case 13:
		if strings.EqualFold(base, "opencode.json") {
			return false
		}
	case 15:
		if strings.EqualFold(base, "mcp_config.json") && hasFoldSuffix(rel, "/.agents/mcp_config.json") {
			return false
		}
	}
	if isPebbleManagedDotPath(rel) {
		return false
	}
	if len(base) == len(platformInstructionsLower) && strings.EqualFold(base, platformInstructionsLower) {
		return false
	}
	if len(base) == len(legacyPlatformInstructionsLower) && strings.EqualFold(base, legacyPlatformInstructionsLower) {
		return false
	}
	if hasSyncTempPrefix(base) {
		return false
	}
	if len(base) >= 10 && containsFold(base, ".conflict-") {
		return false
	}
	if hasDisallowedSyncExt(base) {
		return false
	}
	return true
}

// shouldSkipWalkedFileName performs the filename-only exclusion checks before
// allocating joined absolute/relative path strings or issuing Lstat syscalls.
func shouldSkipWalkedFileName(base string) bool {
	if isDisallowedSyncSegment(base) || hasSyncTempPrefix(base) {
		return true
	}
	switch len(base) {
	case 9:
		if strings.EqualFold(base, "claude.md") {
			return true
		}
	case 13:
		if strings.EqualFold(base, "opencode.json") {
			return true
		}
	}
	if len(base) == len(platformInstructionsLower) && strings.EqualFold(base, platformInstructionsLower) {
		return true
	}
	if len(base) == len(legacyPlatformInstructionsLower) && strings.EqualFold(base, legacyPlatformInstructionsLower) {
		return true
	}
	if len(base) >= 10 && containsFold(base, ".conflict-") {
		return true
	}
	if hasDisallowedSyncExt(base) {
		return true
	}
	return false
}

// shouldSkipWalkedFileRel checks the rare path-suffix exclusions (e.g.
// /.pi/mcp.json, /.agents/mcp_config.json, builtin skills & rules) after
// filename-only checks have already passed.
func shouldSkipWalkedFileRel(rel, base string) bool {
	switch len(base) {
	case 8:
		if strings.EqualFold(base, "mcp.json") && hasFoldSuffix(rel, "/.pi/mcp.json") {
			return true
		}
	case 15:
		if strings.EqualFold(base, "mcp_config.json") && hasFoldSuffix(rel, "/.agents/mcp_config.json") {
			return true
		}
	}
	return isPebbleManagedDotPath(rel)
}

func readDirUnsorted(absDir string) ([]fs.DirEntry, error) {
	f, err := os.Open(absDir)
	if err != nil {
		return nil, err
	}
	ents, err := f.ReadDir(-1)
	_ = f.Close()
	return ents, err
}

func BuildManifest(projectRoot, hostID string, includeMedia bool) (*Manifest, error) {
	m, _, err := buildManifestWithCacheTracked(projectRoot, hostID, includeMedia, nil, nil, nil, defaultManifestDirCache, true)
	return m, err
}

// syncRecordHashSafe reports whether rec.SHA256 was recorded strictly after
// the file's 1-second MTimeUnix window closed (racy-git rule). A record
// written in the same second as rec.MTimeUnix (or within 1s) could have been
// followed by a same-second, same-size overwrite on disk and must not be
// trusted to skip re-hashing even after wall-clock time advances.
func syncRecordHashSafe(rec state.SyncFileRecord) bool {
	if rec.Deleted || rec.SHA256 == "" || rec.UpdatedAt == "" {
		return false
	}
	updatedAt, err := time.Parse(time.RFC3339, rec.UpdatedAt)
	if err != nil {
		return false
	}
	return rec.MTimeUnix < updatedAt.Unix()-1
}

func buildManifestWithCacheTracked(projectRoot, hostID string, includeMedia bool, tracked []state.SyncFileRecord, trackedIdx map[string]int, hashLookup func(rel string, size, mtimeUnix int64) (string, bool), dirCache *manifestDirCache, sortFiles bool) (*Manifest, *manifestWalkMeta, error) {
	if strings.TrimSpace(projectRoot) == "" {
		return nil, nil, errors.New("projectRoot is required")
	}
	roots := []string{"workspaces"}
	if includeMedia {
		roots = append(roots, config.DefaultMediaRelDir)
	}
	type hashJob struct {
		idx  int
		abs  string
		size int64
	}
	type subWalkTask struct {
		root   string
		absSub string
		relSub string
	}
	type walkPart struct {
		files          []FileEntry
		jobs           []hashJob
		skippedPaths   []string
		skippedSymDirs []string
		err            error
	}

	walkMeta := &manifestWalkMeta{
		walkedRoots: make(map[string]bool, len(roots)),
	}
	var (
		files    []FileEntry
		jobs     []hashJob
		subTasks []subWalkTask
	)

	now := time.Now()
	safeCutoffNano := now.Add(-dirMTimeCacheSafeAge).UnixNano()
	// Racy-second guard (same principle as racy-git / dirMTimeCacheSafeAge):
	// sync_files and fileHashCache key on 1-second MTimeUnix + Size, so a file
	// overwritten in the same second with the same size would otherwise poison
	// the cached SHA256 permanently. Only trust cached SHA256 for files whose
	// mtime is strictly older than now - 1s.
	safeFileMTimeUnix := now.Unix() - 1

	appendStattedFile := func(dstFiles *[]FileEntry, dstJobs *[]hashJob, dstSkipped *[]string, dstSymDirs *[]string, absDir, rel, p string, d fs.DirEntry, fromCache bool) {
		isReg, isSym, isExec, size, mtimeUnix, err := lstatWalkEntry(p, d)
		if err != nil || isSym || !isReg || size > MaxSyncFileSize {
			*dstSkipped = append(*dstSkipped, rel)
			if isSym {
				*dstSymDirs = append(*dstSymDirs, rel)
			}
			if fromCache && dirCache != nil && (errors.Is(err, os.ErrNotExist) || isSym || !isReg) {
				dirCache.Evict(absDir)
			}
			return
		}
		var sum string
		if mtimeUnix < safeFileMTimeUnix {
			if trackedIdx != nil {
				if tidx, ok := trackedIdx[rel]; ok {
					rec := &tracked[tidx]
					if !rec.Deleted && rec.SHA256 != "" && size == rec.Size && mtimeUnix == rec.MTimeUnix && syncRecordHashSafe(*rec) {
						sum = rec.SHA256
					}
				}
			}
			if sum == "" && hashLookup != nil {
				if cached, ok := hashLookup(rel, size, mtimeUnix); ok && cached != "" {
					sum = cached
				}
			}
		}
		idx := len(*dstFiles)
		execFlag := isExec && strings.HasPrefix(rel, "workspaces/")
		*dstFiles = append(*dstFiles, FileEntry{Path: rel, Size: size, ModTimeUnix: mtimeUnix, SHA256: sum, Executable: execFlag})
		if sum == "" {
			*dstJobs = append(*dstJobs, hashJob{idx: idx, abs: p, size: size})
		}
	}

	handleFileEntry := func(dstFiles *[]FileEntry, dstJobs *[]hashJob, dstSkipped *[]string, dstSymDirs *[]string, absDir, relDir, name string, d fs.DirEntry) (rel string, abs string, isSymEntry bool, candidate bool) {
		if d.Type()&os.ModeSymlink != 0 {
			rel = relDir + "/" + name
			*dstSkipped = append(*dstSkipped, rel)
			*dstSymDirs = append(*dstSymDirs, rel)
			return rel, "", true, false
		}
		if shouldSkipWalkedFileName(name) {
			return "", "", false, false
		}
		rel = relDir + "/" + name
		if shouldSkipWalkedFileRel(rel, name) {
			return "", "", false, false
		}
		p := absDir + string(filepath.Separator) + name
		appendStattedFile(dstFiles, dstJobs, dstSkipped, dstSymDirs, absDir, rel, p, d, false)
		return rel, p, false, true
	}

	const sepStr = string(filepath.Separator)
	recordSkipped := func(sp, sd []string) {
		if len(sp) > 0 {
			if walkMeta.skippedPaths == nil {
				walkMeta.skippedPaths = make(map[string]struct{}, 8)
			}
			for _, s := range sp {
				walkMeta.skippedPaths[s] = struct{}{}
			}
		}
		if len(sd) > 0 {
			walkMeta.skippedSymDirs = append(walkMeta.skippedSymDirs, sd...)
		}
	}

	for _, r := range roots {
		absRoot, err := rejectSymlinkComponents(projectRoot, r)
		if err != nil {
			continue
		}
		info, err := os.Stat(absRoot)
		if err != nil || !info.IsDir() {
			continue
		}
		topEntries, err := readDirUnsorted(absRoot)
		if err != nil {
			continue
		}
		walkMeta.walkedRoots[r] = true
		for _, ent := range topEntries {
			name := ent.Name()
			if ent.IsDir() {
				rel := r + "/" + name
				if shouldSkipSyncDir(r, rel, name) {
					continue
				}
				subTasks = append(subTasks, subWalkTask{root: r, absSub: absRoot + sepStr + name, relSub: rel})
				continue
			}
			var sp, sd []string
			handleFileEntry(&files, &jobs, &sp, &sd, absRoot, r, name, ent)
			recordSkipped(sp, sd)
		}
	}

	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}
	// If top-level fanout is narrower than available workers (e.g., 1-2 bots),
	// expand one level deeper so multi-core Lstat walks stay saturated.
	if len(subTasks) > 0 && len(subTasks) < workers {
		expanded := make([]subWalkTask, 0, len(subTasks)*4)
		for _, t := range subTasks {
			ents, err := readDirUnsorted(t.absSub)
			if err != nil {
				continue
			}
			for _, ent := range ents {
				name := ent.Name()
				if ent.IsDir() {
					rel := t.relSub + "/" + name
					if shouldSkipSyncDir(t.root, rel, name) {
						continue
					}
					expanded = append(expanded, subWalkTask{root: t.root, absSub: t.absSub + sepStr + name, relSub: rel})
					continue
				}
				var sp, sd []string
				handleFileEntry(&files, &jobs, &sp, &sd, t.absSub, t.relSub, name, ent)
				recordSkipped(sp, sd)
			}
		}
		subTasks = expanded
	}

	var walkSubDir func(part *walkPart, root, absDir, relDir string)
	walkSubDir = func(part *walkPart, root, absDir, relDir string) {
		var (
			dirMTimeNano int64
			shouldCache  bool
		)
		if dirCache != nil {
			mt, isDir, err := lstatDirMTimeNano(absDir)
			if err != nil || !isDir {
				return
			}
			dirMTimeNano = mt
			if cached, ok := dirCache.Lookup(absDir, dirMTimeNano, safeCutoffNano); ok {
				if len(cached.symlinkRels) > 0 {
					part.skippedPaths = append(part.skippedPaths, cached.symlinkRels...)
					part.skippedSymDirs = append(part.skippedSymDirs, cached.symlinkRels...)
				}
				for i := range cached.files {
					fc := &cached.files[i]
					appendStattedFile(&part.files, &part.jobs, &part.skippedPaths, &part.skippedSymDirs, absDir, fc.rel, fc.abs, nil, true)
				}
				for i := range cached.subdirs {
					sub := &cached.subdirs[i]
					walkSubDir(part, root, sub.abs, sub.rel)
				}
				return
			}
			shouldCache = dirMTimeNano != 0 && dirMTimeNano < safeCutoffNano
		}
		ents, err := readDirUnsorted(absDir)
		if err != nil {
			return
		}
		var listing *cachedDirListing
		if shouldCache {
			listing = &cachedDirListing{mtimeNano: dirMTimeNano}
		}
		for _, ent := range ents {
			name := ent.Name()
			if ent.IsDir() {
				rel := relDir + "/" + name
				if shouldSkipSyncDir(root, rel, name) {
					continue
				}
				subAbs := absDir + sepStr + name
				if listing != nil {
					listing.subdirs = append(listing.subdirs, cachedSubdirEntry{name: name, rel: rel, abs: subAbs})
				}
				walkSubDir(part, root, subAbs, rel)
				continue
			}
			rel, abs, isSymEntry, candidate := handleFileEntry(&part.files, &part.jobs, &part.skippedPaths, &part.skippedSymDirs, absDir, relDir, name, ent)
			if listing != nil {
				if isSymEntry {
					listing.symlinkRels = append(listing.symlinkRels, rel)
				} else if candidate {
					listing.files = append(listing.files, cachedFileEntry{rel: rel, abs: abs})
				}
			}
		}
		if listing != nil {
			dirCache.Store(absDir, listing, safeCutoffNano)
		}
	}
	walkSub := func(t subWalkTask) walkPart {
		var part walkPart
		walkSubDir(&part, t.root, t.absSub, t.relSub)
		return part
	}

	if len(subTasks) == 1 {
		part := walkSub(subTasks[0])
		if part.err != nil {
			return nil, nil, part.err
		}
		base := len(files)
		files = append(files, part.files...)
		for _, j := range part.jobs {
			jobs = append(jobs, hashJob{idx: base + j.idx, abs: j.abs, size: j.size})
		}
		recordSkipped(part.skippedPaths, part.skippedSymDirs)
	} else if len(subTasks) > 1 {
		parts := make([]walkPart, len(subTasks))
		wCount := workers
		if wCount > len(subTasks) {
			wCount = len(subTasks)
		}
		taskCh := make(chan int, len(subTasks))
		for i := range subTasks {
			taskCh <- i
		}
		close(taskCh)
		var wg sync.WaitGroup
		for w := 0; w < wCount; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range taskCh {
					parts[i] = walkSub(subTasks[i])
				}
			}()
		}
		wg.Wait()
		totalFiles := len(files)
		totalJobs := len(jobs)
		for i := range parts {
			if parts[i].err != nil {
				return nil, nil, parts[i].err
			}
			totalFiles += len(parts[i].files)
			totalJobs += len(parts[i].jobs)
		}
		if cap(files) < totalFiles {
			grown := make([]FileEntry, len(files), totalFiles)
			copy(grown, files)
			files = grown
		}
		if cap(jobs) < totalJobs {
			grown := make([]hashJob, len(jobs), totalJobs)
			copy(grown, jobs)
			jobs = grown
		}
		for i := range parts {
			base := len(files)
			files = append(files, parts[i].files...)
			for _, j := range parts[i].jobs {
				jobs = append(jobs, hashJob{idx: base + j.idx, abs: j.abs, size: j.size})
			}
			recordSkipped(parts[i].skippedPaths, parts[i].skippedSymDirs)
		}
	}

	if len(jobs) > 0 {
		failed := make([]bool, len(files))
		if len(jobs) >= 4 {
			wCount := workers
			if wCount > len(jobs) {
				wCount = len(jobs)
			}
			jobCh := make(chan hashJob, len(jobs))
			for _, j := range jobs {
				jobCh <- j
			}
			close(jobCh)
			var wg sync.WaitGroup
			for w := 0; w < wCount; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := range jobCh {
						sum, err := fileSHA256Sized(j.abs, j.size)
						if err != nil {
							failed[j.idx] = true
							continue
						}
						files[j.idx].SHA256 = sum
					}
				}()
			}
			wg.Wait()
		} else {
			for _, j := range jobs {
				sum, err := fileSHA256Sized(j.abs, j.size)
				if err != nil {
					failed[j.idx] = true
					continue
				}
				files[j.idx].SHA256 = sum
			}
		}
		n := 0
		for i, f := range files {
			if failed[i] {
				if walkMeta.skippedPaths == nil {
					walkMeta.skippedPaths = make(map[string]struct{}, 4)
				}
				walkMeta.skippedPaths[f.Path] = struct{}{}
				continue
			}
			files[n] = f
			n++
		}
		files = files[:n]
	}
	if sortFiles {
		slices.SortFunc(files, func(a, b FileEntry) int { return cmp.Compare(a.Path, b.Path) })
	}
	return &Manifest{HostID: strings.TrimSpace(hostID), GeneratedAt: time.Now().UTC().Format(time.RFC3339), Files: files}, walkMeta, nil
}
func BuildManifestWithStore(projectRoot, hostID string, store *state.Store, includeMedia bool) (*Manifest, error) {
	return buildManifestWithStoreAndCache(projectRoot, hostID, store, includeMedia, nil, defaultManifestDirCache)
}

func buildManifestWithStoreAndCache(projectRoot, hostID string, store *state.Store, includeMedia bool, hashLookup func(rel string, size, mtimeUnix int64) (string, bool), dirCache *manifestDirCache) (*Manifest, error) {
	if store == nil {
		m, _, err := buildManifestWithCacheTracked(projectRoot, hostID, includeMedia, nil, nil, hashLookup, dirCache, true)
		return m, err
	}
	tracked, err := store.ListSyncFiles()
	if err != nil {
		return nil, err
	}
	trackedIdx := make(map[string]int, len(tracked))
	for i := range tracked {
		trackedIdx[tracked[i].Path] = i
	}
	m, walkMeta, err := buildManifestWithCacheTracked(projectRoot, hostID, includeMedia, tracked, trackedIdx, hashLookup, dirCache, false)
	if err != nil {
		return nil, err
	}
	nowTime := time.Now().UTC()
	nowStr := nowTime.Format(time.RFC3339)
	nowUnix := nowTime.Unix()
	seen := make([]bool, len(tracked))
	vcCache := make(map[string]VectorClock, 16)
	parseVCCached := func(raw string) VectorClock {
		if raw == "" || raw == "{}" {
			return nil
		}
		if vc, ok := vcCache[raw]; ok {
			return vc
		}
		vc := ParseVectorClock(raw)
		if len(vc) == 0 {
			vc = nil
		}
		vcCache[raw] = vc
		return vc
	}
	var toUpsert []state.SyncFileRecord
	for i := range m.Files {
		f := &m.Files[i]
		tidx, exists := trackedIdx[f.Path]
		var rec state.SyncFileRecord
		if exists {
			seen[tidx] = true
			rec = tracked[tidx]
		}
		vc := parseVCCached(rec.VCJSON)
		if !exists || rec.Deleted || rec.SHA256 != f.SHA256 {
			if vc == nil {
				vc = make(VectorClock, 1)
			} else {
				vc = vc.Clone()
			}
			vc.Increment(hostID)
			rec = state.SyncFileRecord{Path: f.Path, SHA256: f.SHA256, Size: f.Size, MTimeUnix: f.ModTimeUnix, Deleted: false, VCJSON: vc.MarshalJSONString(), UpdatedBy: hostID, UpdatedAt: nowStr}
			toUpsert = append(toUpsert, rec)
		} else if rec.Size != f.Size || rec.MTimeUnix != f.ModTimeUnix {
			rec.Size = f.Size
			rec.MTimeUnix = f.ModTimeUnix
			toUpsert = append(toUpsert, rec)
		}
		f.Deleted = false
		f.VC = vc
		f.UpdatedBy = rec.UpdatedBy
		f.UpdatedAt = rec.UpdatedAt
	}
	mediaPrefix := config.DefaultMediaRelDir + "/"
	for i := range tracked {
		if seen[i] {
			continue
		}
		rec := tracked[i]
		if !includeMedia && strings.HasPrefix(rec.Path, mediaPrefix) {
			continue
		}
		if !ShouldSyncPath(rec.Path) {
			continue
		}
		root := "workspaces"
		if strings.HasPrefix(rec.Path, mediaPrefix) {
			root = config.DefaultMediaRelDir
		}
		if walkMeta.mightExistOnDisk(rec.Path, root) {
			absPath := filepath.Join(projectRoot, filepath.FromSlash(rec.Path))
			if _, statErr := os.Lstat(absPath); !errors.Is(statErr, os.ErrNotExist) {
				continue
			}
		}
		vc := parseVCCached(rec.VCJSON)
		if !rec.Deleted {
			if vc == nil {
				vc = make(VectorClock, 1)
			} else {
				vc = vc.Clone()
			}
			vc.Increment(hostID)
			rec = state.SyncFileRecord{Path: rec.Path, SHA256: "", Size: 0, MTimeUnix: nowUnix, Deleted: true, VCJSON: vc.MarshalJSONString(), UpdatedBy: hostID, UpdatedAt: nowStr}
			toUpsert = append(toUpsert, rec)
		}
		m.Files = append(m.Files, FileEntry{Path: rec.Path, Size: 0, ModTimeUnix: rec.MTimeUnix, SHA256: "", Deleted: true, VC: vc, UpdatedBy: rec.UpdatedBy, UpdatedAt: rec.UpdatedAt})
	}
	if len(toUpsert) > 0 {
		_ = store.UpsertSyncFilesBatch(toUpsert)
	}
	slices.SortFunc(m.Files, func(a, b FileEntry) int { return cmp.Compare(a.Path, b.Path) })
	return m, nil
}
func ApplyRemoteFileEntry(
	projectRoot, localHostID string,
	store *state.Store,
	remote FileEntry,
	fetchData func() ([]byte, error),
) (applied bool, conflictPath string, err error) {
	return applyRemoteFileEntry(projectRoot, localHostID, store, remote, fetchData, "")
}

// ApplyRemoteFileEntryVerified applies a remote file entry whose payload SHA256
// has already been computed and verified by the caller (e.g. HTTP PUT handler),
// avoiding a second full-buffer SHA256 pass on large files.
func ApplyRemoteFileEntryVerified(
	projectRoot, localHostID string,
	store *state.Store,
	remote FileEntry,
	data []byte,
	verifiedSHA256 string,
) (applied bool, conflictPath string, err error) {
	return applyRemoteFileEntry(projectRoot, localHostID, store, remote, func() ([]byte, error) { return data, nil }, verifiedSHA256)
}

// CheckLocalFileOversized returns ErrLocalFileExceedsMaxSyncSize if relPath
// already exists under projectRoot as a regular file larger than MaxSyncFileSize.
func CheckLocalFileOversized(projectRoot, relPath string) error {
	return checkLocalFileOversized(projectRoot, relPath, nil)
}

func checkLocalFileOversized(projectRoot, relPath string, verifiedDirs map[string]bool) error {
	if !ShouldSyncPath(relPath) {
		return fmt.Errorf("path %q is not syncable", relPath)
	}
	_, fi, statErr, err := safeJoinStat(projectRoot, relPath, verifiedDirs)
	if err != nil {
		return err
	}
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		return statErr
	}
	if fi != nil && fi.Mode()&os.ModeSymlink == 0 && fi.Mode().IsRegular() && fi.Size() > MaxSyncFileSize {
		return fmt.Errorf("%w: %q (%d bytes)", ErrLocalFileExceedsMaxSyncSize, relPath, MaxSyncFileSize)
	}
	return nil
}

type RemoteFileApplyItem struct {
	Entry          FileEntry
	Data           []byte
	VerifiedSHA256 string
}

type applyRemoteBatchState struct {
	trackedMap   map[string]state.SyncFileRecord
	toUpsert     []state.SyncFileRecord
	toConflicts  []state.SyncConflict
	ensuredDirs  map[string]bool
	verifiedDirs map[string]bool
	vcCache      map[string]VectorClock
	nowStr       string
	nowUnix      int64
}

func (b *applyRemoteBatchState) parseVC(raw string) VectorClock {
	if raw == "" || raw == "{}" {
		return nil
	}
	if vc, ok := b.vcCache[raw]; ok {
		return vc
	}
	vc := ParseVectorClock(raw)
	b.vcCache[raw] = vc
	return vc
}

func (b *applyRemoteBatchState) getSyncFile(p string) (state.SyncFileRecord, bool) {
	rec, ok := b.trackedMap[p]
	return rec, ok
}

func (b *applyRemoteBatchState) queueUpsert(rec state.SyncFileRecord) {
	b.trackedMap[rec.Path] = rec
	b.toUpsert = append(b.toUpsert, rec)
}

func (b *applyRemoteBatchState) ensureDir(dir string) error {
	if b.ensuredDirs[dir] {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b.ensuredDirs[dir] = true
	return nil
}

// ApplyRemoteFileEntriesBatch applies a batch of already-fetched remote file entries
// with a single SQLite read (ListSyncFiles) and a single batched SQLite write
// (UpsertSyncFilesBatch), preserving exact per-file conflict, vector-clock,
// tombstone, and oversize semantics.
func ApplyRemoteFileEntriesBatch(
	projectRoot, localHostID string,
	store *state.Store,
	items []RemoteFileApplyItem,
) (synced int, conflicts []string, err error) {
	if len(items) == 0 {
		return 0, nil, nil
	}
	var batch *applyRemoteBatchState
	if store != nil {
		tracked, lErr := store.ListSyncFiles()
		if lErr != nil {
			return 0, nil, lErr
		}
		trackedMap := make(map[string]state.SyncFileRecord, len(tracked)+len(items))
		for _, rec := range tracked {
			trackedMap[rec.Path] = rec
		}
		now := time.Now().UTC()
		batch = &applyRemoteBatchState{
			trackedMap:   trackedMap,
			toUpsert:     make([]state.SyncFileRecord, 0, len(items)),
			ensuredDirs:  make(map[string]bool, 16),
			verifiedDirs: make(map[string]bool, 16),
			vcCache:      make(map[string]VectorClock, 16),
			nowStr:       now.Format(time.RFC3339),
			nowUnix:      now.Unix(),
		}
		defer func() {
			if len(batch.toUpsert) > 0 {
				_ = store.UpsertSyncFilesBatch(batch.toUpsert)
			}
			for _, cf := range batch.toConflicts {
				_, _ = store.RecordSyncConflict(cf)
			}
		}()
	}
	for i := range items {
		data := items[i].Data
		applied, conflict, aErr := applyRemoteFileEntryWithBatch(
			projectRoot,
			localHostID,
			store,
			batch,
			items[i].Entry,
			func() ([]byte, error) { return data, nil },
			items[i].VerifiedSHA256,
		)
		if aErr != nil {
			if errors.Is(aErr, ErrLocalFileExceedsMaxSyncSize) {
				continue
			}
			return synced, conflicts, fmt.Errorf("apply %s: %w", items[i].Entry.Path, aErr)
		}
		if applied || conflict != "" {
			synced++
		}
		if conflict != "" {
			conflicts = append(conflicts, conflict)
		}
	}
	return synced, conflicts, nil
}

func applyRemoteFileEntry(
	projectRoot, localHostID string,
	store *state.Store,
	remote FileEntry,
	fetchData func() ([]byte, error),
	verifiedSHA256 string,
) (applied bool, conflictPath string, err error) {
	return applyRemoteFileEntryWithBatch(projectRoot, localHostID, store, nil, remote, fetchData, verifiedSHA256)
}

func applyRemoteFileEntryWithBatch(
	projectRoot, localHostID string,
	store *state.Store,
	batch *applyRemoteBatchState,
	remote FileEntry,
	fetchData func() ([]byte, error),
	verifiedSHA256 string,
) (applied bool, conflictPath string, err error) {
	if !ShouldSyncPath(remote.Path) {
		return false, "", fmt.Errorf("path %q is not syncable", remote.Path)
	}
	var verifiedDirs map[string]bool
	if batch != nil {
		verifiedDirs = batch.verifiedDirs
	}
	abs, fi, statErr, err := safeJoinStat(projectRoot, remote.Path, verifiedDirs)
	if err != nil {
		return false, "", err
	}
	if store == nil {
		if statErr == nil && fi != nil && fi.Mode()&os.ModeSymlink == 0 && fi.Mode().IsRegular() && fi.Size() > MaxSyncFileSize {
			return false, "", fmt.Errorf("%w: %q (%d bytes)", ErrLocalFileExceedsMaxSyncSize, remote.Path, MaxSyncFileSize)
		}
		if remote.Deleted {
			if rmErr := os.Remove(abs); rmErr == nil || os.IsNotExist(rmErr) {
				return rmErr == nil, "", nil
			}
			return false, "", nil
		}
		data, _, fErr := fetchAndVerifyRemoteData(remote, fetchData, verifiedSHA256)
		if fErr != nil {
			return false, "", fErr
		}
		cPath, wErr := WriteSyncedFile(projectRoot, remote.Path, remote.UpdatedBy, data, time.Unix(remote.ModTimeUnix, 0))
		return true, cPath, wErr
	}
	var (
		rec    state.SyncFileRecord
		exists bool
	)
	if batch != nil {
		rec, exists = batch.getSyncFile(remote.Path)
	} else {
		rec, exists, err = store.GetSyncFile(remote.Path)
		if err != nil {
			return false, "", err
		}
	}
	upsertRec := func(r state.SyncFileRecord) {
		if batch != nil {
			batch.queueUpsert(r)
		} else {
			_ = store.UpsertSyncFile(r)
		}
	}
	recordConflict := func(cf state.SyncConflict) {
		if batch != nil {
			batch.toConflicts = append(batch.toConflicts, cf)
		} else {
			_, _ = store.RecordSyncConflict(cf)
		}
	}
	ensureParentDir := func(dir string) error {
		if batch != nil {
			return batch.ensureDir(dir)
		}
		return os.MkdirAll(dir, 0o755)
	}
	nowRFC3339 := func() string {
		if batch != nil {
			return batch.nowStr
		}
		return time.Now().UTC().Format(time.RFC3339)
	}
	nowUnix := func() int64 {
		if batch != nil {
			return batch.nowUnix
		}
		return time.Now().Unix()
	}
	var localVC VectorClock
	localVCShared := false
	if batch != nil {
		localVC = batch.parseVC(rec.VCJSON)
		localVCShared = localVC != nil
	} else {
		localVC = ParseVectorClock(rec.VCJSON)
	}
	remoteVC := remote.VC
	if len(remoteVC) == 0 {
		remoteVC = make(VectorClock, 1)
		remoteVC.Increment(remote.UpdatedBy)
	}
	if statErr == nil && fi != nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return false, "", fmt.Errorf("local path %q is not a regular file", remote.Path)
		}
		if fi.Size() > MaxSyncFileSize {
			return false, "", fmt.Errorf("%w: %q (%d bytes)", ErrLocalFileExceedsMaxSyncSize, remote.Path, MaxSyncFileSize)
		}
		var diskSHA string
		if exists && !rec.Deleted && rec.SHA256 != "" && fi.Size() == rec.Size && fi.ModTime().Unix() == rec.MTimeUnix && fi.ModTime().Unix() < nowUnix()-1 && syncRecordHashSafe(rec) {
			diskSHA = rec.SHA256
		} else {
			var hErr error
			if diskSHA, hErr = fileSHA256Sized(abs, fi.Size()); hErr != nil {
				return false, "", hErr
			}
		}
		if !exists || rec.Deleted || rec.SHA256 != diskSHA {
			if localVC == nil {
				localVC = make(VectorClock)
			} else if localVCShared {
				localVC = localVC.Clone()
				localVCShared = false
			}
			localVC.Increment(localHostID)
			if localHostID != "" {
				if rv := remoteVC[localHostID]; localVC[localHostID] <= rv {
					localVC[localHostID] = rv + 1
				}
			}
			rec = state.SyncFileRecord{Path: remote.Path, SHA256: diskSHA, Size: fi.Size(), MTimeUnix: fi.ModTime().Unix(), Deleted: false, VCJSON: localVC.MarshalJSONString(), UpdatedBy: localHostID, UpdatedAt: nowRFC3339()}
			exists = true
			upsertRec(rec)
		}
	} else if errors.Is(statErr, os.ErrNotExist) {
		if exists && !rec.Deleted {
			if localVC == nil {
				localVC = make(VectorClock)
			} else if localVCShared {
				localVC = localVC.Clone()
				localVCShared = false
			}
			localVC.Increment(localHostID)
			rec = state.SyncFileRecord{Path: remote.Path, SHA256: "", Size: 0, MTimeUnix: nowUnix(), Deleted: true, VCJSON: localVC.MarshalJSONString(), UpdatedBy: localHostID, UpdatedAt: nowRFC3339()}
			upsertRec(rec)
		}
	} else {
		return false, "", statErr
	}
	var ord VCOrder
	if !exists {
		ord = VCBefore
	} else {
		ord = localVC.Compare(remoteVC)
	}
	switch ord {
	case VCEqual, VCAfter:
		return false, "", nil
	case VCBefore:
		if remote.Deleted {
			_ = os.Remove(abs)
			upsertRec(state.SyncFileRecord{Path: remote.Path, SHA256: "", Size: 0, MTimeUnix: remote.ModTimeUnix, Deleted: true, VCJSON: remoteVC.MarshalJSONString(), UpdatedBy: remote.UpdatedBy, UpdatedAt: remote.UpdatedAt})
			return true, "", nil
		}
		data, actualSHA, fErr := fetchAndVerifyRemoteData(remote, fetchData, verifiedSHA256)
		if fErr != nil {
			return false, "", fErr
		}
		if err := ensureParentDir(filepath.Dir(abs)); err != nil {
			return false, "", err
		}
		if err := atomicWriteFile(abs, data, syncedFilePerm(remote.Path, data, remote.Executable), time.Unix(remote.ModTimeUnix, 0)); err != nil {
			return false, "", err
		}
		upsertRec(state.SyncFileRecord{Path: remote.Path, SHA256: actualSHA, Size: int64(len(data)), MTimeUnix: remote.ModTimeUnix, Deleted: false, VCJSON: remoteVC.MarshalJSONString(), UpdatedBy: remote.UpdatedBy, UpdatedAt: remote.UpdatedAt})
		return true, "", nil
	default:
		mergedVC := localVC.Merge(remoteVC)
		if (rec.Deleted && remote.Deleted) || (!rec.Deleted && !remote.Deleted && rec.SHA256 != "" && remote.SHA256 != "" && strings.EqualFold(rec.SHA256, remote.SHA256)) {
			rec.VCJSON = mergedVC.MarshalJSONString()
			upsertRec(rec)
			return false, "", nil
		}
		if rec.Deleted && !remote.Deleted {
			data, actualSHA, fErr := fetchAndVerifyRemoteData(remote, fetchData, verifiedSHA256)
			if fErr != nil {
				return false, "", fErr
			}
			if err := ensureParentDir(filepath.Dir(abs)); err != nil {
				return false, "", err
			}
			if err := atomicWriteFile(abs, data, syncedFilePerm(remote.Path, data, remote.Executable), time.Unix(remote.ModTimeUnix, 0)); err != nil {
				return false, "", err
			}
			mergedVC.Increment(localHostID)
			upsertRec(state.SyncFileRecord{Path: remote.Path, SHA256: actualSHA, Size: int64(len(data)), MTimeUnix: remote.ModTimeUnix, Deleted: false, VCJSON: mergedVC.MarshalJSONString(), UpdatedBy: remote.UpdatedBy, UpdatedAt: remote.UpdatedAt})
			return true, "", nil
		}
		if !rec.Deleted && remote.Deleted {
			mergedVC.Increment(localHostID)
			rec.VCJSON = mergedVC.MarshalJSONString()
			upsertRec(rec)
			return false, "", nil
		}
		data, actualSHA, fErr := fetchAndVerifyRemoteData(remote, fetchData, verifiedSHA256)
		if fErr != nil {
			return false, "", fErr
		}
		if rec.SHA256 != "" && strings.EqualFold(rec.SHA256, actualSHA) {
			rec.VCJSON = mergedVC.MarshalJSONString()
			upsertRec(rec)
			return false, "", nil
		}
		var (
			localDataLoaded bool
			localDataCache  []byte
			localDataErr    error
		)
		loadLocalData := func() ([]byte, error) {
			if !localDataLoaded {
				localDataLoaded = true
				localDataCache, localDataErr = readLocalFileBounded(abs, MaxSyncFileSize)
			}
			return localDataCache, localDataErr
		}
		if strings.EqualFold(path.Base(remote.Path), "AGENTS.md") {
			localData, rErr := loadLocalData()
			localBootstrap := rErr == nil && isBootstrapAgentsMD(localData)
			remoteBootstrap := isBootstrapAgentsMD(data)
			if localBootstrap && !remoteBootstrap {
				if err := ensureParentDir(filepath.Dir(abs)); err != nil {
					return false, "", err
				}
				if err := atomicWriteFile(abs, data, 0o644, time.Unix(remote.ModTimeUnix, 0)); err != nil {
					return false, "", err
				}
				upsertRec(state.SyncFileRecord{Path: remote.Path, SHA256: actualSHA, Size: int64(len(data)), MTimeUnix: remote.ModTimeUnix, Deleted: false, VCJSON: mergedVC.MarshalJSONString(), UpdatedBy: remote.UpdatedBy, UpdatedAt: remote.UpdatedAt})
				return true, "", nil
			}
			if remoteBootstrap && !localBootstrap {
				rec.VCJSON = mergedVC.MarshalJSONString()
				upsertRec(rec)
				return false, "", nil
			}
		}
		if IsDailyLogRelPath(remote.Path) {
			if localData, rErr := loadLocalData(); rErr == nil {
				merged := MergeDailyLogMarkdown(localData, data, remote.Path)
				mergedSum := sha256.Sum256(merged)
				mergedSHA := encodeSHA256Hex(mergedSum)
				nextMTime := rec.MTimeUnix
				if remote.ModTimeUnix > nextMTime {
					nextMTime = remote.ModTimeUnix
				}
				if nextMTime <= 0 {
					nextMTime = nowUnix()
				}
				nextVC := mergedVC
				localMatchesMerged := bytes.Equal(localData, merged)
				remoteMatchesMerged := bytes.Equal(data, merged)
				if !remoteMatchesMerged {
					// Advance local VC clock and mtime (+1s if tied) so both new VC peers
					// and legacy mtime-only peers immediately adopt the merged superset on push.
					nextVC.Increment(localHostID)
					if remote.ModTimeUnix > 0 && nextMTime <= remote.ModTimeUnix {
						nextMTime = remote.ModTimeUnix + 1
					}
				}
				if localMatchesMerged {
					rec.VCJSON = nextVC.MarshalJSONString()
					rec.MTimeUnix = nextMTime
					upsertRec(rec)
					return false, "", nil
				}
				if err := ensureParentDir(filepath.Dir(abs)); err != nil {
					return false, "", err
				}
				if err := atomicWriteFile(abs, merged, 0o644, time.Unix(nextMTime, 0)); err != nil {
					return false, "", err
				}
				upsertRec(state.SyncFileRecord{
					Path:      remote.Path,
					SHA256:    mergedSHA,
					Size:      int64(len(merged)),
					MTimeUnix: nextMTime,
					Deleted:   false,
					VCJSON:    nextVC.MarshalJSONString(),
					UpdatedBy: localHostID,
					UpdatedAt: nowRFC3339(),
				})
				return true, "", nil
			}
		}
		isCoreMemItem := IsCoreMemoryItemRelPath(remote.Path)
		if remoteWinsConflict(rec, localVC, remote, remoteVC) {
			conflictOriginHost := cmp.Or(strings.TrimSpace(rec.UpdatedBy), localHostID)
			localData, rErr := loadLocalData()
			if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				return false, "", rErr
			}
			if rErr == nil {
				conflictRel := conflictRelPath(remote.Path, sanitizeHostTag(conflictOriginHost))
				conflictAbs, cErr := safeJoin(projectRoot, conflictRel)
				if cErr != nil {
					return false, "", cErr
				}
				conflictBytes := localData
				if isCoreMemItem {
					conflictBytes = TagCoreMemoryConflictCopy(localData, remote.Path, conflictOriginHost, time.Now().UTC())
				}
				if err := ensureParentDir(filepath.Dir(conflictAbs)); err != nil {
					return false, "", err
				}
				if err := atomicWriteFile(conflictAbs, conflictBytes, 0o644, time.Unix(rec.MTimeUnix, 0)); err != nil {
					return false, "", err
				}
				conflictPath = conflictRel
			}
			if err := ensureParentDir(filepath.Dir(abs)); err != nil {
				return false, "", err
			}
			if err := atomicWriteFile(abs, data, syncedFilePerm(remote.Path, data, remote.Executable), time.Unix(remote.ModTimeUnix, 0)); err != nil {
				return false, "", err
			}
			upsertRec(state.SyncFileRecord{Path: remote.Path, SHA256: actualSHA, Size: int64(len(data)), MTimeUnix: remote.ModTimeUnix, Deleted: false, VCJSON: mergedVC.MarshalJSONString(), UpdatedBy: remote.UpdatedBy, UpdatedAt: remote.UpdatedAt})
			if conflictPath != "" {
				recordConflict(state.SyncConflict{
					Path:         remote.Path,
					LocalHost:    localHostID,
					RemoteHost:   remote.UpdatedBy,
					WinnerHost:   remote.UpdatedBy,
					ConflictHost: conflictOriginHost,
					WinnerSHA:    actualSHA,
					ConflictSHA:  rec.SHA256,
					ConflictPath: conflictPath,
				})
			}
			return true, conflictPath, nil
		}
		conflictRel := conflictRelPath(remote.Path, sanitizeHostTag(remote.UpdatedBy))
		conflictAbs, cErr := safeJoin(projectRoot, conflictRel)
		if cErr != nil {
			return false, "", cErr
		}
		conflictBytes := data
		if isCoreMemItem {
			conflictBytes = TagCoreMemoryConflictCopy(data, remote.Path, remote.UpdatedBy, time.Now().UTC())
		}
		if err := ensureParentDir(filepath.Dir(conflictAbs)); err != nil {
			return false, "", err
		}
		if err := atomicWriteFile(conflictAbs, conflictBytes, 0o644, time.Unix(remote.ModTimeUnix, 0)); err != nil {
			return false, "", err
		}
		conflictPath = conflictRel
		rec.VCJSON = mergedVC.MarshalJSONString()
		upsertRec(rec)
		if conflictPath != "" {
			winnerHost := cmp.Or(strings.TrimSpace(rec.UpdatedBy), localHostID)
			recordConflict(state.SyncConflict{
				Path:         remote.Path,
				LocalHost:    localHostID,
				RemoteHost:   remote.UpdatedBy,
				WinnerHost:   winnerHost,
				ConflictHost: remote.UpdatedBy,
				WinnerSHA:    rec.SHA256,
				ConflictSHA:  actualSHA,
				ConflictPath: conflictPath,
			})
		}
		return false, conflictPath, nil
	}
}
func fetchAndVerifyRemoteData(remote FileEntry, fetchData func() ([]byte, error), verifiedSHA256 string) ([]byte, string, error) {
	if fetchData == nil {
		return nil, "", errors.New("fetchData callback is required")
	}
	data, err := fetchData()
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxSyncFileSize {
		return nil, "", fmt.Errorf("file %q exceeds max sync size (%d bytes)", remote.Path, MaxSyncFileSize)
	}
	actualSHA := strings.TrimSpace(verifiedSHA256)
	if actualSHA == "" {
		sum := sha256.Sum256(data)
		actualSHA = encodeSHA256Hex(sum)
	}
	if want := strings.TrimSpace(remote.SHA256); want != "" && !strings.EqualFold(actualSHA, want) {
		return nil, "", fmt.Errorf("sha256 mismatch for %q: got %s want %s", remote.Path, actualSHA, want)
	}
	return data, actualSHA, nil
}
func readLocalFileBounded(abs string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := int64(-1)
	if info, statErr := f.Stat(); statErr == nil {
		if info.Size() > maxBytes {
			return nil, ErrLocalFileExceedsMaxSyncSize
		}
		size = info.Size()
	}
	if size >= 0 {
		buf := make([]byte, size+1)
		n, err := io.ReadFull(io.LimitReader(f, maxBytes+1), buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, err
		}
		if n <= int(size) {
			return buf[:n], nil
		}
		if int64(n) > maxBytes {
			return nil, ErrLocalFileExceedsMaxSyncSize
		}
		// File grew past stat size; finish bounded read.
		rest, err := io.ReadAll(io.LimitReader(f, maxBytes+1-int64(n)))
		if err != nil {
			return nil, err
		}
		if int64(n+len(rest)) > maxBytes {
			return nil, ErrLocalFileExceedsMaxSyncSize
		}
		return append(buf[:n], rest...), nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrLocalFileExceedsMaxSyncSize
	}
	return data, nil
}
func remoteWinsConflict(localRec state.SyncFileRecord, localVC VectorClock, remote FileEntry, remoteVC VectorClock) bool {
	lm, rm := localVC.MaxClock(), remoteVC.MaxClock()
	if rm != lm {
		return rm > lm
	}
	if remote.ModTimeUnix != localRec.MTimeUnix {
		return remote.ModTimeUnix > localRec.MTimeUnix
	}
	return remote.UpdatedBy > localRec.UpdatedBy
}

// isBootstrapAgentsMD reports whether data is an untouched cold-start default
// AGENTS.md template generated by config.EnsureWorkspace. Any user customization
// (modified lines or extra content) returns false so genuine edits still conflict.
func isBootstrapAgentsMD(data []byte) bool {
	if len(data) == 0 || len(data) > 2048 {
		return false
	}
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	if len(lines) != 7 {
		return false
	}
	if !strings.HasPrefix(lines[0], "# ") || lines[1] != "" || strings.TrimSpace(lines[2]) == "" || lines[3] != "" {
		return false
	}
	if lines[4] != "## Role & Focus" {
		return false
	}
	if lines[5] != "- Your persona defines your focus and communication style; use your available tools across domains and escalate blockers or user decisions through Pebble's interactive tools." {
		return false
	}
	wantLine6Current := "- Follow platform conventions in `_shared/" + config.PlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`."
	wantLine6Legacy := "- Follow platform conventions in `_shared/" + config.LegacyPlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`."
	return lines[6] == wantLine6Current || lines[6] == wantLine6Legacy
}
func ReadSyncedFile(projectRoot, relPath string) ([]byte, FileEntry, error) {
	if !ShouldSyncPath(relPath) {
		return nil, FileEntry{}, fmt.Errorf("path %q is not syncable", relPath)
	}
	abs, fi, statErr, err := safeJoinStat(projectRoot, relPath, nil)
	if err != nil {
		return nil, FileEntry{}, err
	}
	if statErr != nil {
		return nil, FileEntry{}, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, FileEntry{}, errors.New("only regular files can be synced")
	}
	if fi.Size() > MaxSyncFileSize {
		return nil, FileEntry{}, fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, FileEntry{}, err
	}
	sum := sha256.Sum256(data)
	cleanRel := cleanSyncRelPath(relPath)
	execFlag := fi.Mode()&0o111 != 0 && strings.HasPrefix(cleanRel, "workspaces/")
	return data, FileEntry{Path: cleanRel, Size: fi.Size(), ModTimeUnix: fi.ModTime().Unix(), SHA256: encodeSHA256Hex(sum), Executable: execFlag}, nil
}

// OpenSyncedFileWithStore opens a syncable file for streaming without loading
// large files into memory. When store has a matching (size, mtime) record, its
// cached SHA256 is reused to avoid re-hashing multi-megabyte files on every GET.
func OpenSyncedFileWithStore(projectRoot, relPath string, store *state.Store) (io.ReadCloser, FileEntry, error) {
	return openSyncedFileWithLookup(projectRoot, relPath, store, nil, nil)
}

func openSyncedFileWithLookup(
	projectRoot, relPath string,
	store *state.Store,
	memLookup func(rel string, size, mtimeUnix int64) (string, bool),
	memStore func(rel string, size, mtimeUnix int64, sha string),
) (io.ReadCloser, FileEntry, error) {
	if !ShouldSyncPath(relPath) {
		return nil, FileEntry{}, fmt.Errorf("path %q is not syncable", relPath)
	}
	cleanRel := cleanSyncRelPath(relPath)
	abs, fi, statErr, err := rejectSymlinkComponentsStat(projectRoot, cleanRel, nil)
	if err != nil {
		return nil, FileEntry{}, err
	}
	if statErr != nil {
		return nil, FileEntry{}, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, FileEntry{}, errors.New("only regular files can be synced")
	}
	if fi.Size() > MaxSyncFileSize {
		return nil, FileEntry{}, fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
	}
	mtimeUnix := fi.ModTime().Unix()
	execFlag := fi.Mode()&0o111 != 0 && strings.HasPrefix(cleanRel, "workspaces/")
	var cachedSHA string
	if mtimeUnix < time.Now().Unix()-1 {
		if memLookup != nil {
			if sha, ok := memLookup(cleanRel, fi.Size(), mtimeUnix); ok && sha != "" {
				cachedSHA = sha
			}
		}
		if cachedSHA == "" && store != nil {
			if rec, ok, gErr := store.GetSyncFile(cleanRel); gErr == nil && ok && !rec.Deleted && rec.SHA256 != "" && rec.Size == fi.Size() && rec.MTimeUnix == mtimeUnix && syncRecordHashSafe(rec) {
				cachedSHA = rec.SHA256
				if memStore != nil {
					memStore(cleanRel, fi.Size(), mtimeUnix, cachedSHA)
				}
			}
		}
	}
	if cachedSHA != "" {
		f, err := os.Open(abs)
		if err != nil {
			return nil, FileEntry{}, err
		}
		return f, FileEntry{Path: cleanRel, Size: fi.Size(), ModTimeUnix: mtimeUnix, SHA256: cachedSHA, Executable: execFlag}, nil
	}
	if fi.Size() <= smallSyncFileReadCutoff {
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, FileEntry{}, err
		}
		if int64(len(data)) > MaxSyncFileSize {
			return nil, FileEntry{}, fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
		}
		sum := sha256.Sum256(data)
		shaHex := encodeSHA256Hex(sum)
		if memStore != nil {
			memStore(cleanRel, int64(len(data)), mtimeUnix, shaHex)
		}
		return io.NopCloser(bytes.NewReader(data)), FileEntry{Path: cleanRel, Size: int64(len(data)), ModTimeUnix: mtimeUnix, SHA256: shaHex, Executable: execFlag}, nil
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, FileEntry{}, err
	}
	sum, err := hashReader(io.LimitReader(f, fi.Size()))
	if err != nil {
		_ = f.Close()
		return nil, FileEntry{}, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, FileEntry{}, err
	}
	if memStore != nil {
		memStore(cleanRel, fi.Size(), mtimeUnix, sum)
	}
	return f, FileEntry{Path: cleanRel, Size: fi.Size(), ModTimeUnix: mtimeUnix, SHA256: sum, Executable: execFlag}, nil
}

// readSyncedFileForPush reads a file for PushToPeer without recomputing SHA256
// when its size and mtime still match the manifest entry.
func readSyncedFileForPush(projectRoot string, entry FileEntry) ([]byte, FileEntry, error) {
	if !ShouldSyncPath(entry.Path) {
		return nil, entry, fmt.Errorf("path %q is not syncable", entry.Path)
	}
	abs, fi, statErr, err := safeJoinStat(projectRoot, entry.Path, nil)
	if err != nil {
		return nil, entry, err
	}
	if statErr != nil {
		return nil, entry, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, entry, errors.New("only regular files can be synced")
	}
	if fi.Size() > MaxSyncFileSize {
		return nil, entry, fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, entry, err
	}
	if int64(len(data)) > MaxSyncFileSize {
		return nil, entry, fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
	}
	entry.Executable = fi.Mode()&0o111 != 0 && strings.HasPrefix(cleanSyncRelPath(entry.Path), "workspaces/")
	mtimeUnix := fi.ModTime().Unix()
	if len(entry.VC) > 0 && entry.SHA256 != "" {
		if int64(len(data)) != entry.Size {
			return nil, entry, ErrSyncFileChangedDuringPush
		}
		if mtimeUnix != entry.ModTimeUnix || mtimeUnix >= time.Now().Unix()-1 {
			sum := sha256.Sum256(data)
			if !strings.EqualFold(encodeSHA256Hex(sum), entry.SHA256) {
				return nil, entry, ErrSyncFileChangedDuringPush
			}
		}
		return data, entry, nil
	}
	if entry.SHA256 == "" || int64(len(data)) != entry.Size || mtimeUnix != entry.ModTimeUnix || mtimeUnix >= time.Now().Unix()-1 {
		sum := sha256.Sum256(data)
		entry.SHA256 = encodeSHA256Hex(sum)
		entry.Size = int64(len(data))
		entry.ModTimeUnix = mtimeUnix
	}
	return data, entry, nil
}
func WriteSyncedFile(projectRoot, relPath, sourceHost string, data []byte, remoteModTime time.Time) (conflictPath string, err error) {
	if !ShouldSyncPath(relPath) {
		return "", fmt.Errorf("path %q is not syncable", relPath)
	}
	if len(data) > MaxSyncFileSize {
		return "", fmt.Errorf("file exceeds max sync size (%d bytes)", MaxSyncFileSize)
	}
	abs, err := safeJoin(projectRoot, relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	if fi, statErr := os.Lstat(abs); statErr == nil && fi.Mode().IsRegular() {
		var localData []byte
		var haveLocalData bool
		if fi.Size() == int64(len(data)) {
			if fi.Size() <= smallSyncFileReadCutoff {
				if rawLocal, rErr := os.ReadFile(abs); rErr == nil {
					if bytes.Equal(rawLocal, data) {
						return "", nil
					}
					localData = rawLocal
					haveLocalData = true
				}
			} else {
				inSumBytes := sha256.Sum256(data)
				inSum := encodeSHA256Hex(inSumBytes)
				if curSum, sumErr := fileSHA256Sized(abs, fi.Size()); sumErr == nil && curSum == inSum {
					return "", nil
				}
			}
		}
		if IsDailyLogRelPath(relPath) {
			if !haveLocalData {
				if rawLocal, rErr := os.ReadFile(abs); rErr == nil {
					localData = rawLocal
					haveLocalData = true
				}
			}
			if haveLocalData {
				merged := MergeDailyLogMarkdown(localData, data, relPath)
				nextMTime := fi.ModTime()
				if !remoteModTime.IsZero() && remoteModTime.After(nextMTime) {
					nextMTime = remoteModTime
				}
				if !bytes.Equal(data, merged) && !remoteModTime.IsZero() && !nextMTime.After(remoteModTime) {
					nextMTime = remoteModTime.Add(time.Second)
				}
				if err := atomicWriteFile(abs, merged, 0o644, nextMTime); err != nil {
					return "", err
				}
				return "", nil
			}
		}
		isCoreMemItem := IsCoreMemoryItemRelPath(relPath)
		if hostTag := sanitizeHostTag(sourceHost); !remoteModTime.IsZero() && fi.ModTime().After(remoteModTime) {
			conflictRel := conflictRelPath(relPath, hostTag)
			conflictAbs, cErr := safeJoin(projectRoot, conflictRel)
			if cErr != nil {
				return "", cErr
			}
			conflictBytes := data
			if isCoreMemItem {
				conflictBytes = TagCoreMemoryConflictCopy(data, relPath, sourceHost, time.Now().UTC())
			}
			if err := atomicWriteFile(conflictAbs, conflictBytes, 0o644, remoteModTime); err != nil {
				return "", err
			}
			return conflictRel, nil
		}
		if !haveLocalData {
			rawLocal, rErr := os.ReadFile(abs)
			if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				return "", rErr
			}
			if rErr == nil {
				localData = rawLocal
				haveLocalData = true
			}
		}
		if haveLocalData {
			conflictRel := conflictRelPath(relPath, "local")
			conflictAbs, cErr := safeJoin(projectRoot, conflictRel)
			if cErr != nil {
				return "", cErr
			}
			conflictBytes := localData
			if isCoreMemItem {
				conflictBytes = TagCoreMemoryConflictCopy(localData, relPath, "local", time.Now().UTC())
			}
			if err := atomicWriteFile(conflictAbs, conflictBytes, 0o644, fi.ModTime()); err != nil {
				return "", err
			}
			conflictPath = conflictRel
		}
	}
	if err := atomicWriteFile(abs, data, syncedFilePerm(relPath, data, false), remoteModTime); err != nil {
		return "", err
	}
	return conflictPath, nil
}

func hasShebangScript(data []byte) bool {
	return len(data) >= 3 && data[0] == '#' && data[1] == '!'
}

func syncedFilePerm(relPath string, data []byte, explicitExec bool) os.FileMode {
	if strings.HasPrefix(cleanSyncRelPath(relPath), "workspaces/") {
		if explicitExec || hasShebangScript(data) {
			return 0o755
		}
	}
	return 0o644
}
func rebuildSingleBotWorkspaceGlue(b config.BotConfig, projectRoot, sharedDir string) error {
	ws := b.Workspace
	if ws == "" && projectRoot != "" {
		ws = filepath.Join(projectRoot, "workspaces", b.ID)
	}
	if ws == "" {
		return nil
	}
	needMkdir := true
	if sharedDir != "" {
		linkPath := filepath.Join(ws, "_shared")
		if _, err := os.Lstat(linkPath); err == nil {
			needMkdir = false
		} else if os.IsNotExist(err) {
			if err := os.MkdirAll(ws, 0o755); err != nil {
				return err
			}
			needMkdir = false
			relTarget, rErr := filepath.Rel(ws, sharedDir)
			if rErr != nil {
				relTarget = "../_shared"
			}
			_ = os.Symlink(relTarget, linkPath)
		}
	}
	if needMkdir {
		if err := os.MkdirAll(ws, 0o755); err != nil {
			return err
		}
	}
	_ = os.MkdirAll(filepath.Join(ws, config.DefaultScriptsRelDir), 0o755)
	bCopy := b
	bCopy.Workspace = ws
	_ = config.EnsureWorkspaceSkill(&bCopy)
	return nil
}
func RebuildWorkspaceGlue(cfg *config.HubConfig) error {
	if cfg == nil {
		return nil
	}
	sharedDir := cfg.SharedDir
	if sharedDir == "" && cfg.ProjectRoot != "" {
		sharedDir = filepath.Join(cfg.ProjectRoot, "workspaces", "_shared")
	}
	if sharedDir != "" {
		if err := os.MkdirAll(sharedDir, 0o755); err != nil {
			return err
		}
		_ = os.MkdirAll(filepath.Join(sharedDir, config.DefaultScriptsRelDir), 0o755)
	}
	n := len(cfg.Bots)
	if n < 4 {
		for _, b := range cfg.Bots {
			if err := rebuildSingleBotWorkspaceGlue(b, cfg.ProjectRoot, sharedDir); err != nil {
				return err
			}
		}
		return nil
	}
	workers := 8
	if n < workers {
		workers = n
	}
	errs := make([]error, n)
	var nextIdx atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				i := int(nextIdx.Add(1) - 1)
				if i >= n {
					return
				}
				errs[i] = rebuildSingleBotWorkspaceGlue(cfg.Bots[i], cfg.ProjectRoot, sharedDir)
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
func encodeSHA256Hex(sum [sha256.Size]byte) string {
	var out [sha256.Size * 2]byte
	hex.Encode(out[:], sum[:])
	return string(out[:])
}

func hashReader(r io.Reader) (string, error) {
	h := syncSHA256Pool.Get().(hash.Hash)
	h.Reset()
	bufPtr := syncCopyBufPool.Get().(*[]byte)
	// Wrap r to hide io.WriterTo (e.g. *os.File.WriteTo), which causes io.CopyBuffer
	// to delegate to os.genericWriteTo -> io.Copy and allocate a fresh 32 KiB buffer.
	_, err := io.CopyBuffer(h, struct{ io.Reader }{r}, *bufPtr)
	syncCopyBufPool.Put(bufPtr)
	if err != nil {
		syncSHA256Pool.Put(h)
		return "", err
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	syncSHA256Pool.Put(h)
	return encodeSHA256Hex(sum), nil
}

func fileSHA256(absPath string) (string, error) {
	return fileSHA256Sized(absPath, -1)
}

func fileSHA256Sized(absPath string, sizeHint int64) (string, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if sizeHint >= 0 && sizeHint <= syncSmallHashBufSize {
		bufPtr := syncSmallHashBufPool.Get().(*[]byte)
		buf := *bufPtr
		total := 0
		for {
			n, rErr := f.Read(buf[total:])
			total += n
			if rErr == io.EOF {
				sum := sha256.Sum256(buf[:total])
				syncSmallHashBufPool.Put(bufPtr)
				return encodeSHA256Hex(sum), nil
			}
			if rErr != nil {
				syncSmallHashBufPool.Put(bufPtr)
				return "", rErr
			}
			if total == len(buf) {
				// File grew beyond small buffer; stream remainder into pooled hash.Hash.
				h := syncSHA256Pool.Get().(hash.Hash)
				h.Reset()
				_, _ = h.Write(buf[:total])
				syncSmallHashBufPool.Put(bufPtr)
				copyBufPtr := syncCopyBufPool.Get().(*[]byte)
				// Hide *os.File.WriteTo so io.CopyBuffer reuses the pooled buffer.
				_, cErr := io.CopyBuffer(h, struct{ io.Reader }{f}, *copyBufPtr)
				syncCopyBufPool.Put(copyBufPtr)
				if cErr != nil {
					syncSHA256Pool.Put(h)
					return "", cErr
				}
				var sum [sha256.Size]byte
				h.Sum(sum[:0])
				syncSHA256Pool.Put(h)
				return encodeSHA256Hex(sum), nil
			}
		}
	}
	return hashReader(f)
}

var errForbiddenPath = errors.New("forbidden path")

func cleanSyncRelPath(relPath string) string {
	p := strings.TrimSpace(relPath)
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	if p != "" && !strings.Contains(p, "//") && !strings.Contains(p, "/.") && p[0] != '.' && p[len(p)-1] != '/' {
		return p
	}
	return path.Clean(p)
}

func rejectSymlinkComponents(root, cleanRel string) (string, error) {
	absTarget, _, _, err := rejectSymlinkComponentsStat(root, cleanRel, nil)
	return absTarget, err
}

func rejectSymlinkComponentsStat(root, cleanRel string, verifiedDirs map[string]bool) (string, os.FileInfo, error, error) {
	var absRoot string
	if filepath.IsAbs(root) {
		absRoot = filepath.Clean(root)
	} else {
		var err error
		absRoot, err = filepath.Abs(root)
		if err != nil {
			return "", nil, nil, err
		}
	}
	if cleanRel == "" {
		return absRoot, nil, nil, nil
	}
	relOS := cleanRel
	if filepath.Separator != '/' {
		relOS = filepath.FromSlash(cleanRel)
	}
	const sepStr = string(filepath.Separator)
	absTarget := absRoot + sepStr + relOS
	if absRoot == sepStr {
		absTarget = sepStr + relOS
	}
	relOffset := len(absRoot) + 1
	if absRoot == sepStr {
		relOffset = 1
	}
	// Walk every path component strictly below absRoot via os.Lstat, rejecting
	// any empty/dot/dotdot segment or symlink. Because no component below absRoot
	// can traverse upward or follow a symlink, absTarget is guaranteed to remain
	// inside absRoot without expensive full-path EvalSymlinks walks.
	// Slicing absTarget avoids per-segment string allocations.
	pos := 0
	rest := cleanRel
	for {
		slash := strings.IndexByte(rest, '/')
		var seg string
		isLast := slash < 0
		if isLast {
			seg = rest
		} else {
			seg = rest[:slash]
		}
		if seg == "" || seg == "." || seg == ".." {
			return "", nil, nil, fmt.Errorf("%w: invalid relative path %q", errForbiddenPath, cleanRel)
		}
		cur := absTarget[:relOffset+pos+len(seg)]
		if !isLast && verifiedDirs != nil && verifiedDirs[cur] {
			pos += slash + 1
			rest = rest[slash+1:]
			continue
		}
		fi, lerr := os.Lstat(cur)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				// Validate remaining segments syntactically even when prefix doesn't exist yet.
				if !isLast {
					rem := rest[slash+1:]
					for {
						s := strings.IndexByte(rem, '/')
						var tailSeg string
						if s < 0 {
							tailSeg = rem
						} else {
							tailSeg = rem[:s]
						}
						if tailSeg == "" || tailSeg == "." || tailSeg == ".." {
							return "", nil, nil, fmt.Errorf("%w: invalid relative path %q", errForbiddenPath, cleanRel)
						}
						if s < 0 {
							break
						}
						rem = rem[s+1:]
					}
				}
				return absTarget, nil, lerr, nil
			}
			return "", nil, nil, lerr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", nil, nil, fmt.Errorf("%w: symlink path rejected: %q", errForbiddenPath, cleanRel)
		}
		if isLast {
			return absTarget, fi, nil, nil
		}
		if verifiedDirs != nil && fi.IsDir() {
			verifiedDirs[cur] = true
		}
		pos += slash + 1
		rest = rest[slash+1:]
	}
}

func safeJoin(root, relPath string) (string, error) {
	abs, _, _, err := safeJoinStat(root, relPath, nil)
	return abs, err
}

func safeJoinStat(root, relPath string, verifiedDirs map[string]bool) (string, os.FileInfo, error, error) {
	clean := cleanSyncRelPath(relPath)
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") {
		return "", nil, nil, fmt.Errorf("invalid relative path %q", relPath)
	}
	return rejectSymlinkComponentsStat(root, clean, verifiedDirs)
}
func atomicWriteFile(absPath string, data []byte, perm os.FileMode, modTime time.Time) error {
	dir := filepath.Dir(absPath)
	tmp, err := os.CreateTemp(dir, ".sync-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, absPath); err != nil {
		return err
	}
	if cleanup = false; !modTime.IsZero() {
		_ = os.Chtimes(absPath, modTime, modTime)
	}
	return nil
}
func conflictRelPath(relPath, hostTag string) string {
	clean := path.Clean(strings.ReplaceAll(relPath, "\\", "/"))
	dir := path.Dir(clean)
	base := path.Base(clean)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	name := fmt.Sprintf("%s.conflict-%s%s", stem, hostTag, ext)
	if dir == "." {
		return name
	}
	return dir + "/" + name
}
func sanitizeHostTag(host string) string {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return "peer"
	}
	clean := trimmed[0] != '-' && trimmed[len(trimmed)-1] != '-'
	if clean {
		for i := 0; i < len(trimmed); i++ {
			c := trimmed[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
				clean = false
				break
			}
		}
		if clean {
			return trimmed
		}
	}
	h := strings.ToLower(trimmed)
	var b strings.Builder
	b.Grow(len(h))
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "peer"
	}
	return s
}
