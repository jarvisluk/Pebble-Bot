package hub

import (
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrWorkspacePathBlocked, ErrWorkspaceIsDir, ErrWorkspaceNotFound, ErrInvalidStageKind = errors.New("workspace path is outside allowed sandbox or blocked"), errors.New("path is a directory"), errors.New("workspace path not found"), errors.New("invalid stage kind")

const defaultWorkspaceFileMaxBytes, hardWorkspaceFileMaxBytes, maxWorkspaceListEntries = 256 * 1024, 4 * 1024 * 1024, 1000

type WorkspaceFileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	IsSymlink bool   `json:"isSymlink,omitempty"`
	IsShared  bool   `json:"isShared,omitempty"`
	Size      int64  `json:"size"`
	ModTime   string `json:"modTime"`
	MimeType  string `json:"mimeType,omitempty"`
}
type WorkspaceListResult struct {
	BotID     string               `json:"botId"`
	Path      string               `json:"path"`
	Parent    string               `json:"parent"`
	Entries   []WorkspaceFileEntry `json:"entries"`
	Truncated bool                 `json:"truncated,omitempty"`
}
type WorkspaceFileContent struct {
	BotID     string `json:"botId"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	ModTime   string `json:"modTime"`
	MimeType  string `json:"mimeType"`
	Kind      string `json:"kind"`
	Language  string `json:"language,omitempty"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}
type StageOpenPayload struct {
	ID          string         `json:"id,omitempty"`
	Kind        string         `json:"kind"`
	Title       string         `json:"title,omitempty"`
	Subtitle    string         `json:"subtitle,omitempty"`
	BotID       string         `json:"botId,omitempty"`
	Path        string         `json:"path,omitempty"`
	URL         string         `json:"url,omitempty"`
	ResourceURI string         `json:"resourceUri,omitempty"`
	Target      string         `json:"target,omitempty"`
	TaskID      string         `json:"taskId,omitempty"`
	RippleID    string         `json:"rippleId,omitempty"`
	TerminalID  string         `json:"terminalId,omitempty"`
	Closable    *bool          `json:"closable,omitempty"`
	AutoOpen    bool           `json:"autoOpen,omitempty"`
	Silent      bool           `json:"silent,omitempty"`
	Pin         bool           `json:"pin,omitempty"`
	CreatedAt   string         `json:"createdAt,omitempty"`
	Payload     map[string]any `json:"payload,omitempty"`
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
func isSensitiveWorkspaceSegment(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return false
	}
	if strings.EqualFold(s, ".env") || hasPrefixFold(s, ".env.") || hasSuffixFold(s, ".pem") || hasSuffixFold(s, ".key") || hasSuffixFold(s, ".p12") {
		return true
	}
	switch len(s) {
	case 4:
		return strings.EqualFold(s, ".git")
	case 6:
		return strings.EqualFold(s, "id_rsa") || strings.EqualFold(s, "id_dsa") || strings.EqualFold(s, ".netrc") || strings.EqualFold(s, ".npmrc")
	case 7:
		return strings.EqualFold(s, ".pebble") || strings.EqualFold(s, ".pypirc")
	case 8:
		return strings.EqualFold(s, "id_ecdsa")
	case 10:
		return strings.EqualFold(s, "id_ed25519")
	case 13:
		return strings.EqualFold(s, "opencode.json")
	}
	return false
}
func isSensitiveWorkspaceRelPath(rel string) bool {
	if strings.TrimSpace(rel) == "" {
		return false
	}
	prevSeg := ""
	for i := 0; i < len(rel); {
		j := i
		for j < len(rel) && rel[j] != '/' && rel[j] != os.PathSeparator {
			j++
		}
		seg := rel[i:j]
		i = j + 1
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || isSensitiveWorkspaceSegment(seg) {
			return true
		}
		ts := strings.TrimSpace(seg)
		if (strings.EqualFold(prevSeg, ".agents") && strings.EqualFold(ts, "mcp_config.json")) ||
			(strings.EqualFold(prevSeg, ".pi") && strings.EqualFold(ts, "mcp.json")) {
			return true
		}
		prevSeg = ts
	}
	return false
}
func cleanWorkspaceRelPath(raw string) (string, error) {
	if strings.IndexByte(raw, 0) >= 0 || strings.IndexByte(raw, '\\') >= 0 {
		return "", ErrWorkspacePathBlocked
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "." || trimmed == "/" {
		return "", nil
	}
	if trimmed[0] == '/' {
		return "", ErrWorkspacePathBlocked
	}
	needsJoin, prevSeg := strings.HasSuffix(trimmed, "/"), ""
	for i := 0; i < len(trimmed); {
		slash := strings.IndexByte(trimmed[i:], '/')
		var seg string
		if slash < 0 {
			seg, i = trimmed[i:], len(trimmed)
		} else {
			seg = trimmed[i : i+slash]
			i += slash + 1
		}
		if seg == "" || seg == "." {
			needsJoin = true
			continue
		}
		if seg == ".." || isSensitiveWorkspaceSegment(seg) {
			return "", ErrWorkspacePathBlocked
		}
		ts := strings.TrimSpace(seg)
		if (strings.EqualFold(prevSeg, ".agents") && strings.EqualFold(ts, "mcp_config.json")) || (strings.EqualFold(prevSeg, ".pi") && strings.EqualFold(ts, "mcp.json")) {
			return "", ErrWorkspacePathBlocked
		}
		prevSeg = ts
	}
	if prevSeg == "" {
		return "", nil
	}
	if !needsJoin {
		return trimmed, nil
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); {
		slash := strings.IndexByte(trimmed[i:], '/')
		var seg string
		if slash < 0 {
			seg, i = trimmed[i:], len(trimmed)
		} else {
			seg = trimmed[i : i+slash]
			i += slash + 1
		}
		if seg == "" || seg == "." {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('/')
		}
		b.WriteString(seg)
	}
	return b.String(), nil
}
func evalSymlinksOrClean(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
func isSharedRel(cleanRel string) bool {
	return cleanRel == "_shared" || strings.HasPrefix(cleanRel, "_shared/")
}
func isResolvedPathSensitive(rootReal, resolved string) bool {
	rel, err := filepath.Rel(rootReal, resolved)
	if err != nil {
		return true
	}
	if rel == "." {
		return false
	}
	return isSensitiveWorkspaceRelPath(filepath.ToSlash(rel))
}
func resolveWorkspacePathForDir(ws, relPath string) (absPath, cleanRel string, isShared bool, err error) {
	if ws = strings.TrimSpace(ws); ws == "" {
		return "", "", false, ErrWorkspaceNotFound
	}
	if cleanRel, err = cleanWorkspaceRelPath(relPath); err != nil {
		return "", "", false, err
	}
	if cleanRel == "" {
		if wsReal, ok := resolveCachedRootReal(ws); ok {
			return wsReal, "", false, nil
		}
		return evalSymlinksOrClean(ws), "", false, nil
	}
	if isSharedRel(cleanRel) {
		sharedDir := filepath.Join(ws, "_shared")
		if sharedReal, ok := resolveCachedRootReal(sharedDir); ok && sharedReal != "" {
			subRel := strings.TrimPrefix(cleanRel, "_shared")
			subRel = strings.TrimPrefix(subRel, "/")
			if resolved, fastOK, fastErr := resolveRelFast(sharedReal, subRel); fastErr != nil {
				return "", "", false, fastErr
			} else if fastOK {
				return resolved, cleanRel, true, nil
			}
			candidate := filepath.Join(ws, filepath.FromSlash(cleanRel))
			resolved, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return "", "", false, ErrWorkspaceNotFound
				}
				return "", "", false, ErrWorkspacePathBlocked
			}
			if !isWithinRoot(sharedReal, resolved) || isResolvedPathSensitive(sharedReal, resolved) {
				return "", "", false, ErrWorkspacePathBlocked
			}
			return resolved, cleanRel, true, nil
		}
	} else {
		if wsReal, ok := resolveCachedRootReal(ws); ok && wsReal != "" {
			if resolved, fastOK, fastErr := resolveRelFast(wsReal, cleanRel); fastErr != nil {
				return "", "", false, fastErr
			} else if fastOK {
				return resolved, cleanRel, false, nil
			}
			candidate := filepath.Join(ws, filepath.FromSlash(cleanRel))
			resolved, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return "", "", false, ErrWorkspaceNotFound
				}
				return "", "", false, ErrWorkspacePathBlocked
			}
			if !isWithinRoot(wsReal, resolved) || isResolvedPathSensitive(wsReal, resolved) {
				return "", "", false, ErrWorkspacePathBlocked
			}
			return resolved, cleanRel, false, nil
		}
	}
	candidate := filepath.Join(ws, filepath.FromSlash(cleanRel))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", false, ErrWorkspaceNotFound
		}
		return "", "", false, ErrWorkspacePathBlocked
	}
	if isSharedRel(cleanRel) {
		if sharedReal, sErr := filepath.EvalSymlinks(filepath.Join(ws, "_shared")); sErr != nil || sharedReal == "" || !isWithinRoot(sharedReal, resolved) || isResolvedPathSensitive(sharedReal, resolved) {
			return "", "", false, ErrWorkspacePathBlocked
		}
		return resolved, cleanRel, true, nil
	}
	if wsReal := evalSymlinksOrClean(ws); !isWithinRoot(wsReal, resolved) || isResolvedPathSensitive(wsReal, resolved) {
		return "", "", false, ErrWorkspacePathBlocked
	}
	return resolved, cleanRel, false, nil
}
func (h *Hub) botWorkspaceDir(botID string) (string, bool) {
	if h == nil {
		return "", false
	}
	h.lanesMu.RLock()
	lane, ok := h.lanes[botID]
	var ws string
	if ok {
		ws = lane.bot.Workspace
	}
	h.lanesMu.RUnlock()
	return ws, ok
}
func (h *Hub) ResolveWorkspacePath(botID, relPath string) (absPath, cleanRel string, isShared bool, err error) {
	ws, ok := h.botWorkspaceDir(botID)
	if !ok {
		return "", "", false, ErrBotNotFound
	}
	return resolveWorkspacePathForDir(ws, relPath)
}

// ResolveWorkspaceTargetPath validates and resolves a target file path inside a
// bot's workspace (or its _shared directory) without requiring the target file
// or missing intermediate directories to already exist on disk. Existing
// ancestor symlinks are still checked to prevent root escape or sensitive-path access.
func (h *Hub) ResolveWorkspaceTargetPath(botID, relPath string) (absPath, cleanRel string, isShared bool, err error) {
	ws, ok := h.botWorkspaceDir(botID)
	if !ok {
		return "", "", false, ErrBotNotFound
	}
	if ws = strings.TrimSpace(ws); ws == "" {
		return "", "", false, ErrWorkspaceNotFound
	}
	if cleanRel, err = cleanWorkspaceRelPath(relPath); err != nil {
		return "", "", false, err
	}
	if cleanRel == "" {
		return evalSymlinksOrClean(ws), "", false, nil
	}
	var rootReal, subRel string
	if isSharedRel(cleanRel) {
		isShared = true
		sharedReal, sErr := filepath.EvalSymlinks(filepath.Join(ws, "_shared"))
		if sErr != nil || sharedReal == "" {
			return "", "", false, ErrWorkspaceNotFound
		}
		rootReal = sharedReal
		subRel = strings.TrimPrefix(strings.TrimPrefix(cleanRel, "_shared"), "/")
	} else {
		rootReal = evalSymlinksOrClean(ws)
		subRel = cleanRel
	}
	if subRel == "" {
		return rootReal, cleanRel, isShared, nil
	}
	cur := rootReal
	parts := strings.Split(subRel, "/")
	for i, seg := range parts {
		next := filepath.Join(cur, seg)
		info, lerr := os.Lstat(next)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				// Remaining path segments do not exist yet; append them cleanly
				// under the already-verified real directory cur.
				tail := append([]string{cur}, parts[i:]...)
				target := filepath.Join(tail...)
				if !isWithinRoot(rootReal, target) || isResolvedPathSensitive(rootReal, target) {
					return "", "", false, ErrWorkspacePathBlocked
				}
				return target, cleanRel, isShared, nil
			}
			return "", "", false, ErrWorkspacePathBlocked
		}
		if info.Mode()&os.ModeSymlink != 0 {
			resolved, rErr := filepath.EvalSymlinks(next)
			if rErr != nil {
				if errors.Is(rErr, os.ErrNotExist) {
					return "", "", false, ErrWorkspacePathBlocked
				}
				return "", "", false, ErrWorkspacePathBlocked
			}
			if !isWithinRoot(rootReal, resolved) || isResolvedPathSensitive(rootReal, resolved) {
				return "", "", false, ErrWorkspacePathBlocked
			}
			cur = resolved
			continue
		}
		cur = next
	}
	if !isWithinRoot(rootReal, cur) || isResolvedPathSensitive(rootReal, cur) {
		return "", "", false, ErrWorkspacePathBlocked
	}
	return cur, cleanRel, isShared, nil
}
func (h *Hub) ListWorkspaceFiles(botID, relPath string, showHidden bool) (*WorkspaceListResult, error) {
	absDir, cleanRel, dirShared, err := h.ResolveWorkspacePath(botID, relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrWorkspaceNotFound
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrWorkspacePathBlocked
	}
	bot, _ := h.GetBot(botID)
	wsReal := evalSymlinksOrClean(bot.Workspace)
	var sharedReal string
	if s, sErr := filepath.EvalSymlinks(filepath.Join(bot.Workspace, "_shared")); sErr == nil {
		sharedReal = s
	}
	allowedRoot := zzPick(dirShared && sharedReal != "", sharedReal, wsReal)
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		return nil, err
	}
	out, truncated := make([]WorkspaceFileEntry, 0, len(dirEntries)), false
	for _, ent := range dirEntries {
		name := ent.Name()
		entryRel := name
		if cleanRel != "" {
			entryRel = cleanRel + "/" + name
		}
		if isSensitiveWorkspaceSegment(name) || isSensitiveWorkspaceRelPath(entryRel) {
			continue
		}
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if !showHidden && skipMentionDirs[name] {
			continue
		}
		if showHidden && (strings.EqualFold(name, ".git") || strings.EqualFold(name, "node_modules") || strings.EqualFold(name, ".uploads")) {
			continue
		}
		fullPath, isSymlink := filepath.Join(absDir, name), ent.Type()&fs.ModeSymlink != 0
		var stat os.FileInfo
		entryShared := dirShared
		if isSymlink {
			if cleanRel == "" && name == "_shared" && sharedReal != "" {
				s, sErr := os.Stat(fullPath)
				if sErr != nil || !s.IsDir() {
					continue
				}
				stat, entryShared = s, true
			} else {
				resolved, rErr := filepath.EvalSymlinks(fullPath)
				if rErr != nil || !isWithinRoot(allowedRoot, resolved) || isResolvedPathSensitive(allowedRoot, resolved) {
					continue
				}
				s, sErr := os.Stat(resolved)
				if sErr != nil {
					continue
				}
				stat = s
			}
		} else {
			s, sErr := ent.Info()
			if sErr != nil {
				continue
			}
			stat = s
		}
		if len(out) >= maxWorkspaceListEntries {
			truncated = true
			break
		}
		var mimeType string
		if !stat.IsDir() {
			mimeType = detectWorkspaceMIME(fullPath, nil)
		}
		out = append(out, WorkspaceFileEntry{Name: name, Path: entryRel, IsDir: stat.IsDir(), IsSymlink: isSymlink, IsShared: entryShared, Size: stat.Size(), ModTime: stat.ModTime().UTC().Format(time.RFC3339), MimeType: mimeType})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	parent := ""
	if cleanRel != "" {
		if p := path.Dir(cleanRel); p != "." {
			parent = p
		}
	}
	return &WorkspaceListResult{BotID: botID, Path: cleanRel, Parent: parent, Entries: out, Truncated: truncated}, nil
}
func mimeBaseType(mimeType string) string {
	if idx := strings.IndexByte(mimeType, ';'); idx >= 0 {
		mimeType = mimeType[:idx]
	}
	return strings.ToLower(strings.TrimSpace(mimeType))
}
func detectWorkspaceMIMEByExt(ext string) (string, bool) {
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "text/markdown; charset=utf-8", true
	case ".svg":
		return "image/svg+xml", true
	case ".html", ".htm":
		return "text/html; charset=utf-8", true
	case ".css":
		return "text/css; charset=utf-8", true
	case ".json":
		return "application/json", true
	case ".csv":
		return "text/csv; charset=utf-8", true
	case ".tsv":
		return "text/tab-separated-values; charset=utf-8", true
	case ".diff", ".patch":
		return "text/x-diff; charset=utf-8", true
	case ".pdf":
		return "application/pdf", true
	case ".xlsx":
		return xlsxMIMEType, true
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".bmp":
		return "image/bmp", true
	case ".ico":
		return "image/x-icon", true
	case ".avif":
		return "image/avif", true
	case ".mp3":
		return "audio/mpeg", true
	case ".wav":
		return "audio/wav", true
	case ".m4a":
		return "audio/mp4", true
	case ".ogg":
		return "audio/ogg", true
	case ".flac":
		return "audio/flac", true
	case ".aac":
		return "audio/aac", true
	case ".opus":
		return "audio/opus", true
	case ".mp4":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	case ".mov":
		return "video/quicktime", true
	case ".m4v":
		return "video/x-m4v", true
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".go", ".py", ".rs", ".swift", ".kt", ".kts", ".java", ".c", ".h", ".cpp", ".cc", ".hpp", ".cs", ".rb", ".php", ".sh", ".bash", ".zsh", ".fish", ".ps1", ".jsonc", ".yaml", ".yml", ".toml", ".xml", ".sql", ".scss", ".less", ".vue", ".svelte", ".lua", ".r", ".dart", ".zig", ".proto", ".graphql", ".tf", ".hcl", ".ini", ".conf", ".env", ".txt", ".log":
		return "text/plain; charset=utf-8", true
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt, true
	}
	return "", false
}
func detectWorkspaceMIME(filePath string, head []byte) string {
	return detectWorkspaceMIMEWithExt(strings.ToLower(filepath.Ext(filePath)), head)
}
func detectWorkspaceMIMEWithExt(ext string, head []byte) string {
	if mt, ok := detectWorkspaceMIMEByExt(ext); ok {
		return mt
	}
	if len(head) > 0 {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}
func isPreviewImageBaseMIME(baseMime string) bool {
	switch baseMime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon", "image/avif":
		return true
	default:
		return false
	}
}
func isPreviewImageMIME(mimeType string) bool {
	return isPreviewImageBaseMIME(mimeBaseType(mimeType))
}
func isPDFExt(ext string) bool {
	return ext == ".pdf"
}
func isPDFFile(name, mimeType string) bool {
	return mimeBaseType(mimeType) == "application/pdf" || strings.EqualFold(filepath.Ext(name), ".pdf")
}
func isAudioExt(ext string) bool {
	switch ext {
	case ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus":
		return true
	}
	return false
}
func isAudioFile(name, mimeType string) bool {
	return strings.HasPrefix(mimeBaseType(mimeType), "audio/") || isAudioExt(strings.ToLower(filepath.Ext(name)))
}
func isVideoExt(ext string) bool {
	switch ext {
	case ".mp4", ".webm", ".mov", ".m4v":
		return true
	}
	return false
}
func isVideoFile(name, mimeType string) bool {
	return strings.HasPrefix(mimeBaseType(mimeType), "video/") || isVideoExt(strings.ToLower(filepath.Ext(name)))
}
func classifyBinaryMediaKind(baseMime, ext string) string {
	if isPreviewImageBaseMIME(baseMime) {
		return "image"
	}
	if baseMime == "application/pdf" || isPDFExt(ext) {
		return "pdf"
	}
	if strings.HasPrefix(baseMime, "audio/") || isAudioExt(ext) {
		return "audio"
	}
	if strings.HasPrefix(baseMime, "video/") || isVideoExt(ext) {
		return "video"
	}
	return ""
}
func isMarkdownExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".markdown" || ext == ".mdx"
}
func isHTMLExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".html" || ext == ".htm"
}
func isDiffExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".diff" || ext == ".patch"
}
func detectCodeLanguage(name string, content []byte) string {
	return detectCodeLanguageWithExt(strings.ToLower(path.Base(name)), strings.ToLower(filepath.Ext(name)), content)
}
func detectCodeLanguageWithExt(baseLower, ext string, content []byte) string {
	switch {
	case baseLower == "dockerfile" || strings.HasPrefix(baseLower, "dockerfile."):
		return "dockerfile"
	case baseLower == "makefile" || baseLower == "gnumakefile":
		return "makefile"
	case baseLower == "cmakelists.txt":
		return "cmake"
	case baseLower == "gemfile" || baseLower == "podfile":
		return "ruby"
	case baseLower == "justfile":
		return "just"
	}
	switch ext {
	case ".py":
		return "python"
	case ".go":
		return "go"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "jsx"
	case ".swift":
		return "swift"
	case ".kt", ".kts":
		return "kotlin"
	case ".rs":
		return "rust"
	case ".java":
		return "java"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".hpp":
		return "cpp"
	case ".cs":
		return "csharp"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".sh", ".bash":
		return "bash"
	case ".zsh":
		return "zsh"
	case ".fish":
		return "fish"
	case ".ps1":
		return "powershell"
	case ".json", ".jsonc":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".xml":
		return "xml"
	case ".sql":
		return "sql"
	case ".css":
		return "css"
	case ".scss":
		return "scss"
	case ".less":
		return "less"
	case ".vue":
		return "vue"
	case ".svelte":
		return "svelte"
	case ".lua":
		return "lua"
	case ".r":
		return "r"
	case ".dart":
		return "dart"
	case ".zig":
		return "zig"
	case ".proto":
		return "protobuf"
	case ".graphql":
		return "graphql"
	case ".tf", ".hcl":
		return "hcl"
	case ".ini", ".conf", ".env":
		return "ini"
	}
	if len(content) >= 2 && content[0] == '#' && content[1] == '!' {
		firstLine := content
		if idx := bytes.IndexByte(content, '\n'); idx >= 0 {
			firstLine = content[:idx]
		}
		line := strings.TrimSpace(strings.TrimPrefix(string(firstLine), "#!"))
		fields := strings.Fields(line)
		if len(fields) > 0 {
			bin := path.Base(fields[0])
			if bin == "env" && len(fields) > 1 {
				for _, f := range fields[1:] {
					if !strings.HasPrefix(f, "-") {
						bin = path.Base(f)
						break
					}
				}
			}
			bin = strings.ToLower(bin)
			switch {
			case strings.HasPrefix(bin, "python"):
				return "python"
			case bin == "bash" || bin == "sh" || bin == "dash" || bin == "ksh":
				return "bash"
			case bin == "zsh":
				return "zsh"
			case bin == "fish":
				return "fish"
			case bin == "node" || bin == "nodejs" || bin == "deno" || bin == "bun":
				return "javascript"
			case bin == "ruby":
				return "ruby"
			case bin == "perl":
				return "perl"
			case bin == "php":
				return "php"
			case bin == "pwsh" || bin == "powershell":
				return "powershell"
			}
		}
	}
	return ""
}
func trimIncompleteUTF8Tail(b []byte) []byte {
	n := len(b)
	if n == 0 || b[n-1] < utf8.RuneSelf {
		return b
	}
	// Walk back at most utf8.UTFMax-1 bytes to find the start of the last rune.
	start := n - 1
	limit := max(0, n-utf8.UTFMax)
	for start > limit && !utf8.RuneStart(b[start]) {
		start--
	}
	if utf8.RuneStart(b[start]) && !utf8.FullRune(b[start:]) {
		return b[:start]
	}
	return b
}
func readWorkspaceFileBounded(absPath string, fileSize int64, maxBytes int) ([]byte, bool, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	limit := maxBytes + 1
	initCap := limit
	if fileSize >= 0 && fileSize < int64(limit) {
		initCap = int(fileSize) + 1
	}
	buf := make([]byte, 0, initCap)
	for len(buf) < limit {
		if len(buf) == cap(buf) {
			// File grew past Stat size; expand directly to limit once.
			next := make([]byte, len(buf), limit)
			copy(next, buf)
			buf = next
		}
		n, readErr := f.Read(buf[len(buf):cap(buf)])
		if n > 0 {
			buf = buf[:len(buf)+n]
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, false, readErr
		}
	}
	if len(buf) > maxBytes {
		return trimIncompleteUTF8Tail(buf[:maxBytes]), true, nil
	}
	return buf, false, nil
}
func (h *Hub) ReadWorkspaceFile(botID, relPath string, maxBytes int) (*WorkspaceFileContent, error) {
	if strings.TrimSpace(relPath) == "" {
		return nil, ErrWorkspaceIsDir
	}
	absPath, cleanRel, _, err := h.ResolveWorkspacePath(botID, relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrWorkspaceNotFound
		}
		return nil, err
	}
	if info.IsDir() {
		return nil, ErrWorkspaceIsDir
	}
	if maxBytes <= 0 {
		maxBytes = defaultWorkspaceFileMaxBytes
	}
	if maxBytes > hardWorkspaceFileMaxBytes {
		maxBytes = hardWorkspaceFileMaxBytes
	}
	name := path.Base(cleanRel)
	ext := strings.ToLower(filepath.Ext(name))
	res := &WorkspaceFileContent{
		BotID:   botID,
		Path:    cleanRel,
		Name:    name,
		Size:    info.Size(),
		ModTime: info.ModTime().UTC().Format(time.RFC3339),
	}
	// Fast path: .xlsx spreadsheet preview (parse bounded workbook directly from ZIP).
	if isXlsxExt(ext) {
		res.MimeType = xlsxMIMEType
		if info.Size() <= maxXlsxFileBytes {
			maxRows := defaultXlsxMaxRows
			if maxBytes > defaultWorkspaceFileMaxBytes {
				maxRows = fullXlsxMaxRows
			}
			if wb, xerr := ParseXlsxFile(absPath, maxRows, maxXlsxCols); xerr == nil {
				if encoded, merr := json.Marshal(wb); merr == nil {
					res.Kind = "xlsx"
					res.Content = string(encoded)
					res.Truncated = wb.Truncated
					return res, nil
				}
			}
		}
		res.Kind = "binary"
		res.Truncated = false
		return res, nil
	}
	// Fast path: skip reading file bytes for known image/pdf/audio/video extensions.
	if extMIME, ok := detectWorkspaceMIMEByExt(ext); ok {
		if mediaKind := classifyBinaryMediaKind(mimeBaseType(extMIME), ext); mediaKind != "" {
			res.MimeType = extMIME
			res.Kind = mediaKind
			return res, nil
		}
	}
	buf, truncated, err := readWorkspaceFileBounded(absPath, info.Size(), maxBytes)
	if err != nil {
		return nil, err
	}
	mimeType := detectWorkspaceMIMEWithExt(ext, buf)
	baseMime := mimeBaseType(mimeType)
	res.MimeType = mimeType
	res.Truncated = truncated
	if mediaKind := classifyBinaryMediaKind(baseMime, ext); mediaKind != "" {
		res.Kind = mediaKind
		res.Truncated = false
		return res, nil
	}
	if bytes.IndexByte(buf, 0) < 0 && utf8.Valid(buf) {
		switch ext {
		case ".svg":
			res.Kind, res.Language = "svg", "svg"
		case ".md", ".markdown", ".mdx":
			res.Kind, res.Language = "markdown", "markdown"
		case ".html", ".htm":
			res.Kind, res.Language = "html", "html"
		case ".csv":
			res.Kind, res.Language = "csv", "csv"
		case ".tsv":
			res.Kind, res.Language = "csv", "tsv"
		case ".diff", ".patch":
			res.Kind, res.Language = "diff", "diff"
		default:
			if baseMime == "image/svg+xml" {
				res.Kind, res.Language = "svg", "svg"
			} else if lang := detectCodeLanguageWithExt(strings.ToLower(name), ext, buf); lang != "" {
				res.Kind, res.Language = "code", lang
			} else {
				res.Kind = "text"
			}
		}
		res.Content = string(buf)
		return res, nil
	}
	res.Kind, res.Truncated = "binary", false
	return res, nil
}
func (h *Hub) getBotLatestStage(botID string) *state.StageRef {
	if botID == "" {
		return nil
	}
	h.stageMu.RLock()
	cached, ok := h.latestStages[botID]
	gen := h.stageGen[botID]
	h.stageMu.RUnlock()
	if ok {
		if cached == nil {
			return nil
		}
		cp := *cached
		return &cp
	}
	var loaded *state.StageRef
	if h.store != nil {
		if ref, found := h.store.GetBotLatestStage(botID); found && ref != nil {
			loaded = ref
		}
	}
	h.stageMu.Lock()
	if h.stageGen[botID] == gen {
		if h.latestStages == nil {
			h.latestStages = make(map[string]*state.StageRef)
		}
		h.latestStages[botID] = loaded
	}
	h.stageMu.Unlock()
	if loaded == nil {
		return nil
	}
	cp := *loaded
	return &cp
}
func (h *Hub) setBotLatestStage(botID string, ref state.StageRef) {
	if botID == "" {
		return
	}
	cp := ref
	h.stageMu.Lock()
	if h.latestStages == nil {
		h.latestStages = make(map[string]*state.StageRef)
	}
	if h.stageGen == nil {
		h.stageGen = make(map[string]uint64)
	}
	h.stageGen[botID]++
	h.latestStages[botID] = &cp
	h.stageMu.Unlock()
	if h.store != nil {
		_ = h.store.UpsertBotLatestStage(botID, ref)
	}
}
func (h *Hub) OpenBotStage(botID string, req StageOpenPayload) (*StageOpenPayload, error) {
	if _, ok := h.GetBot(botID); !ok {
		return nil, ErrBotNotFound
	}
	kind := strings.TrimSpace(req.Kind)
	if !protocol.IsValidStageKind(kind) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidStageKind, kind)
	}
	now := h.now().UTC().Format(time.RFC3339Nano)
	out := StageOpenPayload{ID: strings.TrimSpace(req.ID), Kind: kind, Title: strings.TrimSpace(req.Title), Subtitle: strings.TrimSpace(req.Subtitle), BotID: botID, Path: strings.TrimSpace(req.Path), URL: strings.TrimSpace(req.URL), ResourceURI: strings.TrimSpace(req.ResourceURI), Target: strings.TrimSpace(req.Target), TaskID: strings.TrimSpace(req.TaskID), RippleID: strings.TrimSpace(req.RippleID), TerminalID: strings.TrimSpace(req.TerminalID), Closable: req.Closable, AutoOpen: req.AutoOpen, Silent: req.Silent, CreatedAt: now, Payload: req.Payload}
	if kind == "file" || (kind == "files" && out.Path != "") {
		if out.Path == "" {
			return nil, ErrWorkspaceNotFound
		}
		_, cleanRel, _, err := h.ResolveWorkspacePath(botID, out.Path)
		if err != nil {
			return nil, err
		}
		if out.Path = cleanRel; out.Title == "" {
			out.Title = path.Base(cleanRel)
		}
		if out.Subtitle == "" {
			out.Subtitle = cleanRel
		}
		if req.Pin && kind == "file" {
			_, _ = h.PinArtifact(botID, cleanRel, out.Title, "bot")
		}
	} else if kind == "desktop" {
		if resolved, err := h.ResolveBotDesktopTarget(botID, out.Target); err == nil && strings.TrimSpace(resolved) != "" {
			out.Target = resolved
		} else if out.Target == "" {
			out.Target = "local"
		}
		if out.Subtitle == "" && out.Target != "local" {
			out.Subtitle = out.Target
		}
	} else if kind == "task" {
		resolvedTaskID := out.TaskID
		if resolvedTaskID == "" && out.Payload != nil {
			if v, ok := out.Payload["taskId"].(string); ok {
				resolvedTaskID = strings.TrimSpace(v)
			}
		}
		if resolvedTaskID == "" && strings.HasPrefix(out.ID, "task:") {
			resolvedTaskID = strings.TrimSpace(strings.TrimPrefix(out.ID, "task:"))
		}
		if resolvedTaskID == "" {
			return nil, fmt.Errorf("%w: taskId is required", state.ErrTaskNotFound)
		}
		task, err := h.GetTask(resolvedTaskID)
		if err != nil {
			return nil, err
		}
		if task.BotID != botID {
			return nil, fmt.Errorf("%w: task %s does not belong to bot %s", state.ErrTaskNotFound, task.ID, botID)
		}
		if out.TaskID = task.ID; out.Title == "" {
			title := strings.TrimSpace(task.Title)
			if title == "" {
				title = strings.TrimSpace(task.RoutineName)
			}
			if title == "" {
				line := strings.TrimSpace(strings.SplitN(task.Prompt, "\n", 2)[0])
				if len(line) > 64 && utf8.RuneCountInString(line) > 64 {
					line = sliceFirstRunes(line, 61) + "..."
				}
				title = line
			}
			if title == "" {
				title = task.ID
			}
			out.Title = title
		}
		if out.Subtitle == "" {
			var parts []string
			if task.Kind != "" {
				parts = append(parts, task.Kind)
			}
			if task.DeviceID != "" && task.DeviceID != "local" {
				parts = append(parts, task.DeviceID)
			}
			if task.Harness != "" {
				parts = append(parts, task.Harness)
			}
			if task.Status != "" {
				parts = append(parts, task.Status)
			}
			out.Subtitle = strings.Join(parts, " · ")
		}
	} else if kind == "ripple" {
		resolvedRippleID := out.RippleID
		if resolvedRippleID == "" && out.Payload != nil {
			if v, ok := out.Payload["rippleId"].(string); ok {
				resolvedRippleID = strings.TrimSpace(v)
			}
		}
		if resolvedRippleID == "" && strings.HasPrefix(out.ID, "ripple:") {
			resolvedRippleID = strings.TrimSpace(strings.TrimPrefix(out.ID, "ripple:"))
		}
		if resolvedRippleID == "" {
			return nil, fmt.Errorf("%w: rippleId is required", state.ErrRippleNotFound)
		}
		ripple, err := h.GetRipple(resolvedRippleID)
		if err != nil {
			return nil, err
		}
		if ripple.BotID != botID {
			return nil, fmt.Errorf("%w: ripple %s does not belong to bot %s", state.ErrRippleNotFound, ripple.ID, botID)
		}
		if out.RippleID = ripple.ID; out.Title == "" {
			out.Title = ripple.Title
		}
		if out.Subtitle == "" {
			out.Subtitle = fmt.Sprintf("%s · %d members · %d posts", ripple.Status, len(ripple.Members), ripple.PostCount)
		}
	} else if kind == "browser" || kind == "artifact" || kind == "mcp-app" {
		if kind == "browser" {
			if out.Target == "" || strings.EqualFold(out.Target, "local") {
				if b, ok := h.GetBot(botID); ok {
					pt, dt := strings.TrimSpace(b.ProjectTarget), strings.TrimSpace(b.DesktopTarget)
					if pt != "" && !strings.EqualFold(pt, "local") {
						out.Target = pt
					} else if dt != "" && !strings.EqualFold(dt, "local") {
						out.Target = dt
					}
				}
				if out.Target == "" || strings.EqualFold(out.Target, "local") {
					if hid := strings.TrimSpace(h.HostID()); hid != "" {
						out.Target = "host:" + hid
					} else {
						out.Target = "local"
					}
				}
			}
		}
		if out.Subtitle == "" {
			if out.URL != "" {
				out.Subtitle = out.URL
			} else if out.ResourceURI != "" {
				out.Subtitle = out.ResourceURI
			}
		}
	}
	if out.ID == "" {
		switch {
		case kind == "file" || (kind == "files" && out.Path != ""):
			out.ID = "file:" + out.Path
		case kind == "files":
			out.ID = "files"
		case kind == "desktop":
			if out.Target != "" && out.Target != "local" {
				out.ID = "desktop:" + out.Target
			} else {
				out.ID = "desktop"
			}
		case kind == "task":
			out.ID = "task:" + out.TaskID
		case kind == "ripple":
			out.ID = "ripple:" + out.RippleID
		case kind == "terminal":
			if out.TerminalID != "" {
				out.ID = "terminal:" + out.TerminalID
			} else {
				out.ID = "terminal:" + botID + ":" + strconv.FormatInt(time.Now().UnixMilli(), 10)
			}
		case kind == "browser" && out.URL != "":
			t := out.Target
			if t == "" {
				t = "local"
			}
			out.ID = "browser:" + t + ":" + out.URL
		default:
			out.ID = kind + ":" + botID + ":" + strconv.FormatInt(time.Now().UnixMilli(), 10)
		}
	}
	ref := state.StageRef{ID: out.ID, Kind: out.Kind, Title: out.Title, Subtitle: out.Subtitle, Path: out.Path, URL: out.URL, ResourceURI: out.ResourceURI, Target: out.Target, TaskID: out.TaskID, RippleID: out.RippleID, TerminalID: out.TerminalID, Closable: out.Closable, Payload: out.Payload, CreatedAt: out.CreatedAt}
	h.setBotLatestStage(botID, ref)
	h.broadcast(Event{Type: "stage_open", BotID: botID, Payload: out})
	if !req.Silent {
		fallbackText := out.Title
		if fallbackText == "" {
			fallbackText = out.Path
		}
		if fallbackText == "" {
			fallbackText = out.URL
		}
		if fallbackText == "" {
			fallbackText = out.Kind
		}
		sessID, turn := h.currentMessageTurnContext(botID)
		h.appendBoundaryMessageAndCheckpoint(botID, state.ChatMessage{BotID: botID, SessionID: sessID, Turn: turn, Role: "stage", From: "stage", Text: fallbackText, Stage: &ref, CreatedAt: out.CreatedAt})
	}
	if st, err := h.statusOne(botID); err == nil {
		h.broadcast(Event{Type: "bot_status", BotID: botID, Payload: st})
	}
	return &out, nil
}
