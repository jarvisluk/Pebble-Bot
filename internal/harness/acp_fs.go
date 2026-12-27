package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func resolvePathWithExistingAncestor(path string) string {
	cur := filepath.Clean(path)
	var tail []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return real
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path)
		}
		tail, cur = append(tail, filepath.Base(cur)), parent
	}
}
func isPathWithinBase(targetPath, baseDir string) bool {
	if baseDir = strings.TrimSpace(baseDir); baseDir == "" {
		return false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return false
	}
	absBase = resolvePathWithExistingAncestor(absBase)
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return false
	}
	absTarget = resolvePathWithExistingAncestor(absTarget)
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func resolveACPFSPath(workspace, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", errors.New("path is required")
	}
	if !filepath.IsAbs(p) {
		if strings.TrimSpace(workspace) == "" {
			return "", errors.New("relative path requires workspace")
		}
		p = filepath.Join(workspace, p)
	}
	return filepath.Clean(p), nil
}
func handleACPFSReadTextFile(workspace string, readOnlyPaths []string, raw json.RawMessage) (map[string]any, int, string) {
	return handleACPFSReadTextFileWithPerm(workspace, readOnlyPaths, "", raw, nil)
}
func handleACPFSReadTextFileWithPerm(workspace string, readOnlyPaths []string, permMode string, raw json.RawMessage, resolvePerm func(PermissionRequest) PermissionResponse) (map[string]any, int, string) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, -32602, "invalid params"
	}
	target, err := resolveACPFSPath(workspace, params.Path)
	if err != nil {
		return nil, -32602, err.Error()
	}
	allowed := isPathWithinBase(target, workspace)
	if !allowed {
		for _, ro := range readOnlyPaths {
			if isPathWithinBase(target, ro) {
				allowed = true
				break
			}
		}
	}
	if !allowed && permMode != config.PermissionModeAuto {
		if resolvePerm == nil {
			return nil, -32602, "path outside allowed workspace"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/read_text_file",
			Kind:     "read",
			Title:    "Read file outside workspace",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "permission denied for path outside allowed workspace")
		}
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, -32000, err.Error()
	}
	if info.IsDir() {
		return nil, -32602, "path is a directory"
	}
	if info.Size() > acpMaxFSReadBytes {
		return nil, -32000, fmt.Sprintf("file exceeds maximum readable size (%d bytes)", acpMaxFSReadBytes)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, -32000, err.Error()
	}
	var content string
	if params.Line > 0 || params.Limit > 0 {
		content = sliceACPLineWindow(data, params.Line, params.Limit)
	} else {
		content = string(data)
	}
	return map[string]any{"content": content}, 0, ""
}

func sliceACPLineWindow(data []byte, line, limit int) string {
	startLine := 0
	if line > 1 {
		startLine = line - 1
	}
	if startLine == 0 && limit <= 0 {
		return string(data)
	}
	pos, curLine := 0, 0
	for curLine < startLine {
		nl := bytes.IndexByte(data[pos:], '\n')
		if nl < 0 {
			return ""
		}
		pos += nl + 1
		curLine++
	}
	startByte := pos
	if limit <= 0 {
		return string(data[startByte:])
	}
	endByte := len(data)
	for linesTaken := 0; linesTaken < limit; linesTaken++ {
		nl := bytes.IndexByte(data[pos:], '\n')
		if nl < 0 {
			endByte = len(data)
			break
		}
		endByte = pos + nl
		pos += nl + 1
	}
	return string(data[startByte:endByte])
}
func handleACPFSWriteTextFile(workspace string, hasTurn bool, permMode string, raw json.RawMessage) (map[string]any, int, string) {
	return handleACPFSWriteTextFileWithPerm(workspace, hasTurn, permMode, raw, nil)
}
func handleACPFSWriteTextFileWithPerm(workspace string, hasTurn bool, permMode string, raw json.RawMessage, resolvePerm func(PermissionRequest) PermissionResponse) (map[string]any, int, string) {
	if !hasTurn {
		return nil, -32000, "no active turn"
	}
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, -32602, "invalid params"
	}
	target, err := resolveACPFSPath(workspace, params.Path)
	if err != nil {
		return nil, -32602, err.Error()
	}
	if permMode == config.PermissionModePlan {
		if resolvePerm == nil {
			return nil, -32000, "file writes are not allowed in plan mode"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/write_text_file",
			Kind:     "write",
			Title:    "Write file",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "file writes are not allowed in plan mode")
		}
	} else if !isPathWithinBase(target, workspace) {
		if resolvePerm == nil {
			return nil, -32602, "path outside allowed workspace"
		}
		resp := resolvePerm(PermissionRequest{
			ToolName: "fs/write_text_file",
			Kind:     "write",
			Title:    "Write file outside workspace",
			Summary:  target,
			RawInput: map[string]any{"path": target},
			Options:  StandardPermissionOptions(true),
		})
		if resp.Decision != "allow_once" && resp.Decision != "allow_always" {
			return nil, -32000, cmp.Or(strings.TrimSpace(resp.Reason), "permission denied for path outside allowed workspace")
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, -32000, err.Error()
	}
	if err := os.WriteFile(target, []byte(params.Content), 0o644); err != nil {
		return nil, -32000, err.Error()
	}
	return map[string]any{}, 0, ""
}

