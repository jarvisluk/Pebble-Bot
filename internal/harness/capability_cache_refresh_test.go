package harness

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeFakeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	// Bump mtime slightly forward so filesystems with coarse mtime granularity still observe a change.
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
}

func TestClaudeAutoCompactFlagCacheInvalidatesOnUpgradeAndReload(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	writeFakeExecutable(t, bin, "#!/bin/sh\necho 'usage: claude'\n")

	h := NewClaudeHarness()
	h.binary = bin
	if h.supportsAutoCompactFlag(bin) {
		t.Fatal("expected initial binary without --autocompact to return false")
	}

	// Upgrade binary in place with --autocompact support.
	writeFakeExecutable(t, bin, "#!/bin/sh\necho 'usage: claude --autocompact'\n")
	if !h.supportsAutoCompactFlag(bin) {
		t.Fatal("expected upgraded binary with --autocompact to invalidate cache and return true")
	}

	// Reload must clear autoCompactFlagCache.
	h.Reload()
	h.mu.Lock()
	n := len(h.autoCompactFlagCache)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("expected Reload() to clear autoCompactFlagCache, got %d entries", n)
	}
}

func TestCodexAppServerCacheInvalidatesOnBinaryUpgrade(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	writeFakeExecutable(t, bin, "#!/bin/sh\nexit 1\n")

	h := NewCodexHarness()
	h.binary = bin
	ok, err := h.supportsAppServer(context.Background(), bin)
	if err != nil || ok {
		t.Fatalf("initial supportsAppServer = (%v, %v), want (false, nil)", ok, err)
	}

	// Upgrade binary in place to support app-server --stdio.
	writeFakeExecutable(t, bin, "#!/bin/sh\necho 'Usage: codex app-server --stdio'\n")
	ok, err = h.supportsAppServer(context.Background(), bin)
	if err != nil || !ok {
		t.Fatalf("upgraded supportsAppServer = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestAgyACPCacheAndModelsInvalidateOnBinaryUpgrade(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	writeFakeExecutable(t, bin, "#!/bin/sh\nif [ \"$1\" = \"models\" ]; then echo 'model-v1 Model V1'; exit 0; fi\nexit 1\n")

	h := NewAgyHarness()
	h.binary = bin
	ok, err := h.supportsACP(context.Background(), bin)
	if err != nil || ok {
		t.Fatalf("initial supportsACP = (%v, %v), want (false, nil)", ok, err)
	}
	m1, err := h.Models(context.Background())
	if err != nil || len(m1) != 1 || m1[0] != "model-v1" {
		t.Fatalf("initial Models = (%v, %v), want [model-v1]", m1, err)
	}

	// Upgrade binary in place: now supports ACP and exposes model-v2.
	writeFakeExecutable(t, bin, "#!/bin/sh\nif [ \"$1\" = \"models\" ]; then echo 'model-v2 Model V2'; exit 0; fi\necho 'agy acp Agent Client Protocol'\n")
	ok, err = h.supportsACP(context.Background(), bin)
	if err != nil || !ok {
		t.Fatalf("upgraded supportsACP = (%v, %v), want (true, nil)", ok, err)
	}
	m2, err := h.Models(context.Background())
	if err != nil || len(m2) != 1 || m2[0] != "model-v2" {
		t.Fatalf("upgraded Models = (%v, %v), want [model-v2]", m2, err)
	}
}

func TestPiModelsCacheInvalidatesOnBinaryUpgrade(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "pi")
	writeFakeExecutable(t, bin, "#!/bin/sh\nif [ \"$1\" = \"--list-models\" ]; then printf 'provider model\\nopenai gpt-v1\\n'; exit 0; fi\nexit 1\n")

	h := NewPiHarness()
	h.binary = bin
	m1, err := h.Models(context.Background())
	if err != nil || len(m1) != 1 || m1[0] != "openai/gpt-v1" {
		t.Fatalf("initial Pi Models = (%v, %v), want [openai/gpt-v1]", m1, err)
	}

	// Upgrade binary in place with a new model catalog.
	writeFakeExecutable(t, bin, "#!/bin/sh\nif [ \"$1\" = \"--list-models\" ]; then printf 'provider model\\nopenai gpt-v2\\n'; exit 0; fi\nexit 1\n")
	m2, err := h.Models(context.Background())
	if err != nil || len(m2) != 1 || m2[0] != "openai/gpt-v2" {
		t.Fatalf("upgraded Pi Models = (%v, %v), want [openai/gpt-v2]", m2, err)
	}
}

func TestACPHarnessResolveBinaryFindsBareEnvBinViaFindBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ~/.local/bin resolution fixture")
	}
	fakeHome := t.TempDir()
	localBinDir := filepath.Join(fakeHome, ".local", "bin")
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	binPath := filepath.Join(localBinDir, "my-bare-acp-cli")
	writeFakeExecutable(t, binPath, "#!/bin/sh\nexit 0\n")

	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("BAREACP_BIN", "my-bare-acp-cli")

	h := NewACPHarness(ACPOptions{
		Kind:      "bareacp",
		Label:     "Bare ACP",
		Binaries:  []string{"fallback-unused"},
		EnvPrefix: "BAREACP",
	})
	detected, detPath := h.DetectBinary()
	if !detected || detPath != binPath {
		t.Fatalf("DetectBinary() = (%v, %q), want (true, %q)", detected, detPath, binPath)
	}
	resolved, err := h.resolveBinary()
	if err != nil || resolved != binPath {
		t.Fatalf("resolveBinary() = (%q, %v), want (%q, nil)", resolved, err, binPath)
	}
}
