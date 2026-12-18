package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultOffloadThresholdBytes = 6144
	offloadPreviewHeadBytes      = 1800
	offloadPreviewTailBytes      = 1200
)

func isHeavyOutputTool(toolName string) bool {
	switch toolName {
	case "node_exec",
		"node_file",
		"task_read",
		"ripple_read",
		"desktop_task",
		"recall_session",
		"search_history",
		"expand_compact",
		"expand_compacted_block":
		return true
	default:
		return false
	}
}

func maybeOffloadToolOutput(toolName, output, workspaceDir string, thresholdBytes int) string {
	if !isHeavyOutputTool(toolName) {
		return output
	}
	if thresholdBytes <= 0 {
		thresholdBytes = defaultOffloadThresholdBytes
	}
	if len(output) <= thresholdBytes {
		return output
	}
	ws := strings.TrimSpace(workspaceDir)
	if ws == "" {
		return output
	}

	outDir := filepath.Join(ws, ".pebble", "tool-outputs")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return output
	}

	safeTool := sanitizeOffloadToolName(toolName)
	fileName := fmt.Sprintf("%s_%s_%s.txt", safeTool, time.Now().UTC().Format("20060102T150405Z"), shortOffloadRand())
	finalPath := filepath.Join(outDir, fileName)

	if err := writeFileAtomic(outDir, finalPath, []byte(output)); err != nil {
		return output
	}

	headCap := offloadPreviewHeadBytes
	tailCap := offloadPreviewTailBytes
	if headCap+tailCap >= len(output) {
		headCap = len(output) / 3
		tailCap = len(output) / 4
	}
	head := utf8PrefixBytes(output, headCap)
	tail := utf8SuffixBytes(output, tailCap)
	truncated := len(output) - len(head) - len(tail)
	if truncated <= 0 {
		return output
	}

	return fmt.Sprintf("%s\n\n... [truncated %d bytes; full output saved to %s] ...\n\n%s", head, truncated, finalPath, tail)
}

func sanitizeOffloadToolName(name string) string {
	if name == "" {
		return "tool"
	}
	clean := true
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			clean = false
			break
		}
	}
	if clean {
		return name
	}
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func shortOffloadRand() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(buf[:])
}

func writeFileAtomic(dir, finalPath string, data []byte) error {
	tmpFile, err := os.CreateTemp(dir, ".offload-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmpFile.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func utf8PrefixBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func utf8SuffixBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
