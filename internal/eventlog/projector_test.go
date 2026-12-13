package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"
	"time"
)

func TestProjectorLWWOrderIndependenceAndTombstones(t *testing.T) {
	ctx := context.Background()
	base := time.UnixMilli(1700000000000).UTC()
	privA := newTestKey(t)
	privB := newTestKey(t)

	// Build deterministic signed events covering bot.*, msg.*, task.*, and tombstones.
	mkEv := func(priv ed25519.PrivateKey, stream, kind string, ms int64, seq uint32, ep EntityPayload) Event {
		t.Helper()
		raw, err := EncodeEntityPayload(ep)
		if err != nil {
			t.Fatalf("encode payload: %v", err)
		}
		ev, err := SignEvent(priv, stream, HLC{PhysicalMs: ms, Logical: seq}, kind, raw)
		if err != nil {
			t.Fatalf("SignEvent: %v", err)
		}
		return ev
	}

	events := []Event{
		// Bot 1: created at +100, updated at +150, deleted (tombstone) at +200.
		mkEv(privA, "bot:alpha", "bot.created", base.UnixMilli()+100, 0, EntityPayload{
			EntityID: "alpha", OriginHost: "desktop-a", Data: []byte(`{"name":"Alpha v1"}`),
		}),
		mkEv(privB, "bot:alpha", "bot.updated", base.UnixMilli()+150, 0, EntityPayload{
			EntityID: "alpha", OriginHost: "laptop-b", Data: []byte(`{"name":"Alpha v2"}`),
		}),
		mkEv(privA, "bot:alpha", "bot.deleted", base.UnixMilli()+200, 0, EntityPayload{
			EntityID: "alpha", OriginHost: "desktop-a", Deleted: true,
		}),
		// Bot 2: exact physical+logical tie between Peer A and Peer B -> deterministic Peer tie-break!
		mkEv(privA, "bot:beta", "bot.updated", base.UnixMilli()+300, 1, EntityPayload{
			EntityID: "beta", OriginHost: "desktop-a", Data: []byte(`{"from":"A"}`),
		}),
		mkEv(privB, "bot:beta", "bot.updated", base.UnixMilli()+300, 1, EntityPayload{
			EntityID: "beta", OriginHost: "laptop-b", Data: []byte(`{"from":"B"}`),
		}),
		// Message and Task entities.
		mkEv(privA, "msg:beta", "msg.appended", base.UnixMilli()+400, 0, EntityPayload{
			EntityID: "m1", OriginHost: "desktop-a", Data: []byte(`{"text":"hello"}`),
		}),
		mkEv(privB, "task:t1", "task.updated", base.UnixMilli()+500, 0, EntityPayload{
			EntityID: "t1", OriginHost: "laptop-b", Data: []byte(`{"status":"running"}`),
		}),
	}

	// Feed forward order to log1, reverse order to log2 (so stale bot.created/updated arrive AFTER tombstone!).
	log1 := openTestLog(t, newTestKey(t), WithClockNowFunc(func() time.Time { return base }))
	log2 := openTestLog(t, newTestKey(t), WithClockNowFunc(func() time.Time { return base }))

	for _, ev := range events {
		if _, err := log1.Append(ctx, ev); err != nil {
			t.Fatalf("log1 append: %v", err)
		}
	}
	for i := len(events) - 1; i >= 0; i-- {
		if _, err := log2.Append(ctx, events[i]); err != nil {
			t.Fatalf("log2 reverse append: %v", err)
		}
	}

	// Alpha MUST be tombstoned (Deleted: true) on BOTH logs — stale updates never resurrect it!
	for name, l := range map[string]*Log{"forward": log1, "reverse": log2} {
		alpha, ok, err := l.GetEntity(ctx, EntityTypeBot, "alpha")
		if err != nil || !ok {
			t.Fatalf("%s: GetEntity alpha failed: ok=%v err=%v", name, ok, err)
		}
		if !alpha.Deleted {
			t.Fatalf("%s: alpha must stay tombstoned (Deleted=true), got %+v", name, alpha)
		}
		if alpha.OriginHost != "desktop-a" {
			t.Fatalf("%s: alpha OriginHost=%q, want desktop-a", name, alpha.OriginHost)
		}
		activeBots, err := l.ListEntities(ctx, EntityTypeBot, false)
		if err != nil {
			t.Fatalf("%s: ListEntities active: %v", name, err)
		}
		if len(activeBots) != 1 || activeBots[0].EntityID != "beta" {
			t.Fatalf("%s: expected only active bot beta, got %+v", name, activeBots)
		}
	}

	// Beta MUST converge to the exact same winner (higher AuthorPeer bytes) on both logs.
	beta1, _, _ := log1.GetEntity(ctx, EntityTypeBot, "beta")
	beta2, _, _ := log2.GetEntity(ctx, EntityTypeBot, "beta")
	if !beta1.HLC.Equal(beta2.HLC) || !bytes.Equal(beta1.Data, beta2.Data) || beta1.AuthorPeer != beta2.AuthorPeer {
		t.Fatalf("tie-break did not converge: log1=%+v log2=%+v", beta1, beta2)
	}

	// Verify RebuildProjections matches incremental projection identically.
	if err := log2.RebuildProjections(ctx); err != nil {
		t.Fatalf("RebuildProjections: %v", err)
	}
	assertLogsBitForBitIdentical(t, ctx, log1, log2)
}

func TestProjectorRootCommitCollisionRefusesSilentMerge(t *testing.T) {
	ctx := context.Background()
	base := time.UnixMilli(1700000000000).UTC()
	privA := newTestKey(t)
	privB := newTestKey(t)

	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base }))

	root1 := "1111111111111111111111111111111111111111"
	root2 := "2222222222222222222222222222222222222222"

	// Local Peer A registers project "app" with root1 at t+100.
	p1, _ := EncodeEntityPayload(EntityPayload{
		EntityID:   "app",
		OriginHost: "mac-studio",
		RootCommit: root1,
		Data:       []byte(`{"name":"Local App Repo"}`),
	})
	ev1, err := SignEvent(privA, "project:app", HLC{PhysicalMs: base.UnixMilli() + 100}, "project.created", p1)
	if err != nil {
		t.Fatalf("SignEvent ev1: %v", err)
	}
	if _, err := logA.Append(ctx, ev1); err != nil {
		t.Fatalf("Append ev1: %v", err)
	}

	// Remote Peer B has a DIFFERENT Git repo (root2) using the SAME ID "app" with a NEWER HLC t+200!
	p2, _ := EncodeEntityPayload(EntityPayload{
		EntityID:   "app",
		OriginHost: "linux-box",
		RootCommit: root2,
		Data:       []byte(`{"name":"Unrelated Remote Repo"}`),
	})
	ev2, err := SignEvent(privB, "project:app", HLC{PhysicalMs: base.UnixMilli() + 200}, "project.updated", p2)
	if err != nil {
		t.Fatalf("SignEvent ev2: %v", err)
	}
	if _, err := logA.Append(ctx, ev2); err != nil {
		t.Fatalf("Append ev2: %v", err)
	}

	// Must REFUSE silent merge: existing project keeps root1 and local data.
	proj, ok, err := logA.GetEntity(ctx, EntityTypeProject, "app")
	if err != nil || !ok {
		t.Fatalf("GetEntity project app: ok=%v err=%v", ok, err)
	}
	if proj.RootCommit != root1 || string(proj.Data) != `{"name":"Local App Repo"}` {
		t.Fatalf("project was silently overwritten across incompatible RootCommit! got %+v", proj)
	}

	// Must record an unresolved project conflict.
	conflicts, err := logA.ListProjectConflicts(ctx, false)
	if err != nil {
		t.Fatalf("ListProjectConflicts: %v", err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("expected 1 project conflict, got %d (%+v)", len(conflicts), conflicts)
	}
	cf := conflicts[0]
	if cf.ProjectID != "app" || cf.ExistingRoot != root1 || cf.IncomingRoot != root2 ||
		cf.ExistingOrigin != "mac-studio" || cf.IncomingOrigin != "linux-box" {
		t.Fatalf("unexpected conflict details: %+v", cf)
	}

	// Same RootCommit (case-insensitive) merges cleanly via LWW.
	p3, _ := EncodeEntityPayload(EntityPayload{
		EntityID:   "app",
		OriginHost: "laptop-b",
		RootCommit: "1111111111111111111111111111111111111111",
		Data:       []byte(`{"name":"Local App Repo Renamed"}`),
	})
	ev3, err := SignEvent(privB, "project:app", HLC{PhysicalMs: base.UnixMilli() + 300}, "project.updated", p3)
	if err != nil {
		t.Fatalf("SignEvent ev3: %v", err)
	}
	if _, err := logA.Append(ctx, ev3); err != nil {
		t.Fatalf("Append ev3: %v", err)
	}
	projAfter, _, _ := logA.GetEntity(ctx, EntityTypeProject, "app")
	if string(projAfter.Data) != `{"name":"Local App Repo Renamed"}` || projAfter.OriginHost != "laptop-b" {
		t.Fatalf("compatible RootCommit update should merge, got %+v", projAfter)
	}

	// Resolve conflict and verify unresolved list is empty.
	if err := logA.ResolveProjectConflict(ctx, cf.ConflictID); err != nil {
		t.Fatalf("ResolveProjectConflict: %v", err)
	}
	unresolved, err := logA.ListProjectConflicts(ctx, false)
	if err != nil || len(unresolved) != 0 {
		t.Fatalf("expected 0 unresolved conflicts after resolve, got %d (err=%v)", len(unresolved), err)
	}
}

func TestProjectorJSONPayloadFallbackAndTombstonePropagation(t *testing.T) {
	ctx := context.Background()
	logA := openTestLog(t, newTestKey(t))
	logB := openTestLog(t, newTestKey(t))

	if _, err := logA.AppendLocal(ctx, "bot:planner", "bot.created", []byte(`{"id":"planner","originHost":"host-a","name":"Planner"}`)); err != nil {
		t.Fatalf("append json bot.created: %v", err)
	}
	if _, _, errA, errB := runPipeReconcile(t, ctx, logA, logB); errA != nil || errB != nil {
		t.Fatalf("reconcile 1: %v / %v", errA, errB)
	}
	entB, ok, err := logB.GetEntity(ctx, EntityTypeBot, "planner")
	if err != nil || !ok || entB.Deleted || entB.OriginHost != "host-a" {
		t.Fatalf("expected active bot on B from host-a, got ok=%v ent=%+v err=%v", ok, entB, err)
	}

	// Peer B deletes planner via tombstone; reconcile propagates deletion back to A.
	if _, err := logB.AppendLocal(ctx, "bot:planner", "bot.deleted", []byte(`{"id":"planner","originHost":"host-b","deleted":true}`)); err != nil {
		t.Fatalf("append bot.deleted: %v", err)
	}
	if _, _, errA, errB := runPipeReconcile(t, ctx, logA, logB); errA != nil || errB != nil {
		t.Fatalf("reconcile 2: %v / %v", errA, errB)
	}
	entA, ok, err := logA.GetEntity(ctx, EntityTypeBot, "planner")
	if err != nil || !ok || !entA.Deleted || entA.OriginHost != "host-b" {
		t.Fatalf("expected tombstoned bot on A from host-b, got ok=%v ent=%+v err=%v", ok, entA, err)
	}
}
