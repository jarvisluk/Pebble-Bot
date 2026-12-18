package syncer

import (
	"bot-hub/internal/config"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func r15BaselineRebuildWorkspaceGlueSerial(cfg *config.HubConfig) error {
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
	}
	for _, b := range cfg.Bots {
		ws := b.Workspace
		if ws == "" && cfg.ProjectRoot != "" {
			ws = filepath.Join(cfg.ProjectRoot, "workspaces", b.ID)
		}
		if ws == "" {
			continue
		}
		if err := os.MkdirAll(ws, 0o755); err != nil {
			return err
		}
		if sharedDir != "" {
			linkPath := filepath.Join(ws, "_shared")
			if _, err := os.Lstat(linkPath); os.IsNotExist(err) {
				relTarget, rErr := filepath.Rel(ws, sharedDir)
				if rErr != nil {
					relTarget = "../_shared"
				}
				_ = os.Symlink(relTarget, linkPath)
			}
		}
		bCopy := b
		bCopy.Workspace = ws
		_ = config.EnsureWorkspaceSkill(&bCopy)
	}
	return nil
}

func r15BaselineWriteSyncedFile(projectRoot, relPath, sourceHost string, data []byte, remoteModTime time.Time) (string, error) {
	abs, err := safeJoin(projectRoot, relPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	inSumBytes := sha256.Sum256(data)
	inSum := hex.EncodeToString(inSumBytes[:])
	if fi, statErr := os.Lstat(abs); statErr == nil && fi.Mode().IsRegular() {
		if curSum, sumErr := fileSHA256(abs); sumErr == nil && curSum == inSum {
			return "", nil
		}
	}
	return "", atomicWriteFile(abs, data, 0o644, remoteModTime)
}

func makeR15GlueBenchConfig(tb testing.TB, botCount int) *config.HubConfig {
	tb.Helper()
	root := tb.TempDir()
	bots := make([]config.BotConfig, botCount)
	for i := range bots {
		bots[i] = config.BotConfig{
			ID:      fmt.Sprintf("bot-%02d", i),
			Name:    fmt.Sprintf("Bot %02d", i),
			Harness: "claude",
		}
	}
	cfg := &config.HubConfig{ProjectRoot: root, Bots: bots}
	if err := RebuildWorkspaceGlue(cfg); err != nil {
		tb.Fatal(err)
	}
	return cfg
}

func BenchmarkR15RebuildWorkspaceGlue_BaselineSerial(b *testing.B) {
	cfg := makeR15GlueBenchConfig(b, 24)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := r15BaselineRebuildWorkspaceGlueSerial(cfg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15RebuildWorkspaceGlue_OptimizedParallel(b *testing.B) {
	cfg := makeR15GlueBenchConfig(b, 24)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := RebuildWorkspaceGlue(cfg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15WriteSyncedFile_Unchanged_BaselineSHA(b *testing.B) {
	root := b.TempDir()
	rel := "workspaces/bot-1/notes.md"
	data := bytes.Repeat([]byte("hello synced world\n"), 2048)
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := WriteSyncedFile(root, rel, "peer-a", data, now); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r15BaselineWriteSyncedFile(root, rel, "peer-a", data, now); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkR15WriteSyncedFile_Unchanged_OptimizedDirectCompare(b *testing.B) {
	root := b.TempDir()
	rel := "workspaces/bot-1/notes.md"
	data := bytes.Repeat([]byte("hello synced world\n"), 2048)
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := WriteSyncedFile(root, rel, "peer-a", data, now); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := WriteSyncedFile(root, rel, "peer-a", data, now); err != nil {
			b.Fatal(err)
		}
	}
}
