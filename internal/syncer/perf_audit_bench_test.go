package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkAudit_BuildJoinMergePlan_200ProjectsSameRoot(b *testing.B) {
	const numProjects = 200
	localCfg := &config.HubConfig{
		Projects: make([]project.ProjectConfig, 0, numProjects),
		Bots:     make([]config.BotConfig, 0, 30),
	}
	remoteBundle := config.PortableBundle{
		SourceHost: "peer-host",
		Projects:   make([]project.ProjectConfig, 0, numProjects),
		Bots:       make([]config.PortableBotConfig, 0, 30),
	}
	sharedRoot := "0123456789abcdef0123456789abcdef01234567"
	for i := 0; i < numProjects; i++ {
		localCfg.Projects = append(localCfg.Projects, project.ProjectConfig{
			ID:         fmt.Sprintf("local-proj-%03d", i),
			Name:       fmt.Sprintf("Project %d", i),
			RootCommit: sharedRoot,
		})
		remoteBundle.Projects = append(remoteBundle.Projects, project.ProjectConfig{
			ID:         fmt.Sprintf("remote-proj-%03d", i),
			Name:       fmt.Sprintf("Project %d", i),
			RootCommit: sharedRoot,
		})
	}
	for i := 0; i < 30; i++ {
		localCfg.Bots = append(localCfg.Bots, config.BotConfig{
			ID:          fmt.Sprintf("bot-%02d", i),
			Name:        fmt.Sprintf("Bot %d", i),
			Description: "Shared description",
		})
		remoteBundle.Bots = append(remoteBundle.Bots, config.PortableBotConfig{
			ID:          fmt.Sprintf("bot-%02d", i),
			Name:        fmt.Sprintf("Bot %d", i),
			Description: "Shared description",
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan := BuildJoinMergePlan(localCfg, remoteBundle, "local-host")
		if plan.Summary.ProjectsSameRepoDiffID != numProjects {
			b.Fatalf("got %d same-repo matches, want %d", plan.Summary.ProjectsSameRepoDiffID, numProjects)
		}
	}
}

func BenchmarkAudit_VectorClockCompare_4Hosts(b *testing.B) {
	a := VectorClock{"mac-mini": 12, "macbook": 8, "predator": 4, "iphone": 2}
	eq := VectorClock{"mac-mini": 12, "macbook": 8, "predator": 4, "iphone": 2}
	after := VectorClock{"mac-mini": 13, "macbook": 8, "predator": 4, "iphone": 2}
	conc := VectorClock{"mac-mini": 11, "macbook": 9, "predator": 4, "iphone": 2}

	b.ReportAllocs()
	b.ResetTimer()
	var sink VCOrder
	for i := 0; i < b.N; i++ {
		sink = a.Compare(eq)
		sink ^= a.Compare(after)
		sink ^= a.Compare(conc)
	}
	if sink == 99 {
		b.Fatal("unreachable")
	}
}

func BenchmarkAudit_ComputeManifestETag_1000Files(b *testing.B) {
	files := make([]FileEntry, 1000)
	for i := range files {
		files[i] = FileEntry{
			Path:        fmt.Sprintf("workspaces/bot-%02d/notes/file-%04d.md", i%10, i),
			Size:        int64(1024 + i),
			ModTimeUnix: 1734500000 + int64(i),
			SHA256:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			VC:          VectorClock{"host-a": uint64(i%5 + 1), "host-b": 2},
		}
	}
	m := &Manifest{HostID: "mac-mini", GeneratedAt: time.Now().UTC().Format(time.RFC3339), Files: files}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		etag := ComputeManifestETag(m)
		if len(etag) == 0 {
			b.Fatal("empty etag")
		}
	}
}

func BenchmarkAudit_ApplyRemoteFileEntriesBatch_200Unchanged(b *testing.B) {
	root := b.TempDir()
	store, err := state.NewStore(filepath.Join(root, "state", "sessions.json"))
	if err != nil {
		b.Fatalf("open state store: %v", err)
	}
	defer store.Close()

	const n = 200
	now := time.Now().UTC().Truncate(time.Second)
	vc := VectorClock{"host-a": 3, "host-b": 1}
	vcJSON := vc.MarshalJSONString()
	items := make([]RemoteFileApplyItem, 0, n)
	recs := make([]state.SyncFileRecord, 0, n)

	for i := 0; i < n; i++ {
		rel := fmt.Sprintf("workspaces/bot-%02d/docs/note-%03d.md", i%5, i)
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			b.Fatal(err)
		}
		body := []byte(fmt.Sprintf("content %d", i))
		if err := os.WriteFile(abs, body, 0o644); err != nil {
			b.Fatal(err)
		}
		_ = os.Chtimes(abs, now, now)
		sum := sha256.Sum256(body)
		sha := hex.EncodeToString(sum[:])
		recs = append(recs, state.SyncFileRecord{
			Path:      rel,
			SHA256:    sha,
			Size:      int64(len(body)),
			MTimeUnix: now.Unix(),
			VCJSON:    vcJSON,
			UpdatedBy: "host-a",
			UpdatedAt: now.Format(time.RFC3339),
		})
		items = append(items, RemoteFileApplyItem{
			Entry: FileEntry{
				Path:        rel,
				Size:        int64(len(body)),
				ModTimeUnix: now.Unix(),
				SHA256:      sha,
				VC:          vc,
				UpdatedBy:   "host-b",
				UpdatedAt:   now.Format(time.RFC3339),
			},
			Data:           body,
			VerifiedSHA256: sha,
		})
	}
	if err := store.UpsertSyncFilesBatch(recs); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		synced, conflicts, err := ApplyRemoteFileEntriesBatch(root, "host-a", store, items)
		if err != nil || synced != 0 || len(conflicts) != 0 {
			b.Fatalf("unexpected result: synced=%d conflicts=%d err=%v", synced, len(conflicts), err)
		}
	}
}
