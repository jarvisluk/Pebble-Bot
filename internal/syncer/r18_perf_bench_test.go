package syncer

import (
	"bot-hub/internal/config"
	"path"
	"strings"
	"testing"
)

func baselineShouldSyncPathR18(relPath string) bool {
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
	mediaPrefix := config.DefaultMediaRelDir + "/"
	isWorkspace := strings.HasPrefix(clean, "workspaces/")
	if isMedia := strings.HasPrefix(clean, mediaPrefix); !isWorkspace && !isMedia {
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
	if hasFoldSuffix(clean, "/.agents/mcp_config.json") ||
		containsFold(clean, "/.agents/mcp_config.json/") ||
		hasFoldSuffix(clean, "/.pi/mcp.json") ||
		containsFold(clean, "/.pi/mcp.json/") {
		return false
	}
	if hasFoldSuffix(clean, setupSkillAgentsSuffix) || hasFoldSuffix(clean, setupSkillClaudeSuffix) {
		return false
	}
	if containsFold(base, ".conflict-") {
		return false
	}
	if hasFoldSuffix(base, ".db") ||
		hasFoldSuffix(base, ".db-wal") ||
		hasFoldSuffix(base, ".db-shm") ||
		hasFoldSuffix(base, ".pyc") ||
		hasFoldSuffix(base, ".pyo") {
		return false
	}
	return true
}

var r18SyncPathCorpus = []string{
	"workspaces/bot-a/notes/2026-12-18.md",
	"workspaces/bot-a/memory/items/pref_123.md",
	"workspaces/_shared/guidelines/style.md",
	"media/2026/12/photo_8812.webp",
	"workspaces/bot-a/src/README",
	"workspaces/bot-a/.agents/mcp_config.json",
	"workspaces/bot-a/.pi/mcp.json",
	"workspaces/bot-a/notes/item.conflict-host1.md",
	"workspaces/bot-a/cache/index.db-wal",
	"workspaces/bot-a/script.PYC",
	"workspaces/bot-a/CLAUDE.md",
}

func TestR18ShouldSyncPathParity(t *testing.T) {
	for _, p := range r18SyncPathCorpus {
		got := ShouldSyncPath(p)
		want := baselineShouldSyncPathR18(p)
		if got != want {
			t.Fatalf("ShouldSyncPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func BenchmarkR18ShouldSyncPath(b *testing.B) {
	hotPaths := r18SyncPathCorpus[:5]
	b.Run("Baseline", func(b *testing.B) {
		b.ReportAllocs()
		var ok int
		for i := 0; i < b.N; i++ {
			for _, p := range hotPaths {
				if baselineShouldSyncPathR18(p) {
					ok++
				}
			}
		}
		if ok == 0 {
			b.Fatal("unreachable")
		}
	})
	b.Run("Optimized", func(b *testing.B) {
		b.ReportAllocs()
		var ok int
		for i := 0; i < b.N; i++ {
			for _, p := range hotPaths {
				if ShouldSyncPath(p) {
					ok++
				}
			}
		}
		if ok == 0 {
			b.Fatal("unreachable")
		}
	})
}
