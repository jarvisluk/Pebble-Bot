package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func maybeOffloadToolOutputBaseline(toolName, output, workspaceDir string, thresholdBytes int) string {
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
	tmpFile, err := os.CreateTemp(outDir, ".offload-*.tmp")
	if err != nil {
		return output
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write([]byte(output)); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return output
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return output
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return output
	}
	head := utf8PrefixBytes(output, offloadPreviewHeadBytes)
	tail := utf8SuffixBytes(output, offloadPreviewTailBytes)
	truncated := len(output) - len(head) - len(tail)
	if truncated <= 0 {
		return output
	}
	return fmt.Sprintf("%s\n\n... [truncated %d bytes; full output saved to %s] ...\n\n%s", head, truncated, finalPath, tail)
}

func TestR18OffloadPreviewAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 18, 11, 22, 33, 0, time.UTC)
	gotName := formatOffloadFileName("node_exec", now, "deadbeef")
	wantName := fmt.Sprintf("%s_%s_%s.txt", "node_exec", now.UTC().Format("20060102T150405Z"), "deadbeef")
	if gotName != wantName {
		t.Fatalf("formatOffloadFileName = %q, want %q", gotName, wantName)
	}
	gotPrev := buildOffloadPreview("HEAD", 12345, "/tmp/out.txt", "TAIL")
	wantPrev := fmt.Sprintf("%s\n\n... [truncated %d bytes; full output saved to %s] ...\n\n%s", "HEAD", 12345, "/tmp/out.txt", "TAIL")
	if gotPrev != wantPrev {
		t.Fatalf("buildOffloadPreview = %q, want %q", gotPrev, wantPrev)
	}

	ws := t.TempDir()
	big := strings.Repeat("0123456789abcdef", 1024)
	res1 := maybeOffloadToolOutput("node_exec", big, ws, 6144)
	if !strings.Contains(res1, "full output saved to") {
		t.Fatalf("expected offload preview, got len=%d", len(res1))
	}
	// Externally remove tool-outputs dir; cached path must recover cleanly.
	if err := os.RemoveAll(filepath.Join(ws, ".pebble", "tool-outputs")); err != nil {
		t.Fatal(err)
	}
	res2 := maybeOffloadToolOutput("node_exec", big, ws, 6144)
	if !strings.Contains(res2, "full output saved to") {
		t.Fatalf("expected offload recovery after dir removal, got len=%d", len(res2))
	}
}

func BenchmarkR18_OffloadToolOutput_Before(b *testing.B) {
	ws := b.TempDir()
	big := strings.Repeat("log line payload 0123456789abcdef\n", 4096) // ~140KB
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = maybeOffloadToolOutputBaseline("node_exec", big, ws, 6144)
	}
}

func BenchmarkR18_OffloadToolOutput_After(b *testing.B) {
	ws := b.TempDir()
	big := strings.Repeat("log line payload 0123456789abcdef\n", 4096) // ~140KB
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = maybeOffloadToolOutput("node_exec", big, ws, 6144)
	}
}
