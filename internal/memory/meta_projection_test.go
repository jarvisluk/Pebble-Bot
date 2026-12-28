package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryDocsMetadataProjectionAndLegacyMigration(t *testing.T) {
	ms, wsDir := newR4TestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	staleISO := now.Add(-time.Duration(DreamCandidateExpireDays+10) * 24 * time.Hour).Format(time.RFC3339)
	freshISO := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)

	dir := filepath.Join(wsDir, "alpha", "memory", "items")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fm := Frontmatter{
		ID:              "cand_meta_legacy",
		Kind:            KindFact,
		Title:           "Legacy Candidate",
		Status:          StatusCandidate,
		Confidence:      0.9,
		Explicit:        true,
		EvidenceCount:   4,
		CreatedAt:       staleISO,
		UpdatedAt:       staleISO,
		LastConfirmedAt: freshISO,
		SourceAuthor:    AuthorUser,
	}
	absPath := filepath.Join(dir, fm.ID+".md")
	if err := AtomicWriteFile(absPath, []byte(RenderMarkdownItem(fm, "Body for legacy metadata projection test.")), 0o644); err != nil {
		t.Fatal(err)
	}
	backdateMemoryTree(t, wsDir)
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}

	var explicitInt, evidenceCount, metaV int
	var lastConfirmed string
	if err := ms.db.QueryRowContext(ctx, `SELECT explicit, evidence_count, last_confirmed_at, meta_v FROM memory_docs WHERE doc_id = ?`, fm.ID).Scan(&explicitInt, &evidenceCount, &lastConfirmed, &metaV); err != nil {
		t.Fatalf("query projected metadata: %v", err)
	}
	if explicitInt != 1 || evidenceCount != 4 || lastConfirmed != freshISO || metaV != memoryDocMetaVersion {
		t.Fatalf("unexpected projected metadata: explicit=%d evidence=%d lastConfirmed=%q metaV=%d", explicitInt, evidenceCount, lastConfirmed, metaV)
	}

	// Simulate a pre-migration row (meta_v = 0, new columns defaulted to empty/zero).
	if _, err := ms.db.ExecContext(ctx, `UPDATE memory_docs SET explicit = 0, evidence_count = 0, last_confirmed_at = '', meta_v = 0 WHERE doc_id = ?`, fm.ID); err != nil {
		t.Fatalf("simulate legacy row: %v", err)
	}

	// maintainScopeHygiene must fall back to disk frontmatter for meta_v = 0 and NOT expire it,
	// because last_confirmed_at on disk is freshISO.
	// Note: ensureSynced runs inside maintainScopeHygiene and should also backfill meta_v = 1.
	res := &DreamApplyResult{}
	var diaryOps []string
	_ = ms.maintainScopeHygiene(ctx, ScopeBot, "alpha", now, res, &diaryOps)
	if res.Expired != 0 {
		t.Fatalf("expected legacy candidate with fresh last_confirmed_at to be retained, got Expired=%d ops=%v", res.Expired, diaryOps)
	}

	// Verify SyncFromDisk automatically backfills meta_v = 1 and projected columns
	// even when file mtime/size/sha are unchanged.
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatalf("SyncFromDisk backfill: %v", err)
	}
	if err := ms.db.QueryRowContext(ctx, `SELECT explicit, evidence_count, last_confirmed_at, meta_v FROM memory_docs WHERE doc_id = ?`, fm.ID).Scan(&explicitInt, &evidenceCount, &lastConfirmed, &metaV); err != nil {
		t.Fatalf("query backfilled metadata: %v", err)
	}
	if explicitInt != 1 || evidenceCount != 4 || lastConfirmed != freshISO || metaV != memoryDocMetaVersion {
		t.Fatalf("expected auto-backfilled metadata, got explicit=%d evidence=%d lastConfirmed=%q metaV=%d", explicitInt, evidenceCount, lastConfirmed, metaV)
	}
}
