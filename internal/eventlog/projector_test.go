package eventlog

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"
	"time"
)

func TestProjectorLWWOrderIndependenceAndTombstones(t *testing.T) {
	ctx, base, privA, privB := context.Background(), time.UnixMilli(1700000000000).UTC(), newTestKey(t), newTestKey(t)
	mkEv := func(priv ed25519.PrivateKey, stream, kind string, ms int64, seq uint32, ep EntityPayload) Event {
		t.Helper()
		raw := tbVal(EncodeEntityPayload(ep))(t, "encode payload: %v")
		ev := tbVal(SignEvent(priv, stream, HLC{PhysicalMs: ms, Logical: seq}, kind, raw))(t, "SignEvent: %v")
		return ev
	}
	events := []Event{mkEv(privA, "bot:alpha", "bot.created", base.UnixMilli()+100, 0, EntityPayload{EntityID: "alpha", OriginHost: "desktop-a", Data: []byte(`{"name":"Alpha v1"}`)}), mkEv(privB, "bot:alpha", "bot.updated", base.UnixMilli()+150, 0, EntityPayload{EntityID: "alpha", OriginHost: "laptop-b", Data: []byte(`{"name":"Alpha v2"}`)}), mkEv(privA, "bot:alpha", "bot.deleted", base.UnixMilli()+200, 0, EntityPayload{EntityID: "alpha", OriginHost: "desktop-a", Deleted: true}), mkEv(privA, "bot:beta", "bot.updated", base.UnixMilli()+300, 1, EntityPayload{EntityID: "beta", OriginHost: "desktop-a", Data: []byte(`{"from":"A"}`)}), mkEv(privB, "bot:beta", "bot.updated", base.UnixMilli()+300, 1, EntityPayload{EntityID: "beta", OriginHost: "laptop-b", Data: []byte(`{"from":"B"}`)}), mkEv(privA, "msg:beta", "msg.appended", base.UnixMilli()+400, 0, EntityPayload{EntityID: "m1", OriginHost: "desktop-a", Data: []byte(`{"text":"hello"}`)}), mkEv(privB, "task:t1", "task.updated", base.UnixMilli()+500, 0, EntityPayload{EntityID: "t1", OriginHost: "laptop-b", Data: []byte(`{"status":"running"}`)})}
	log1, log2 := openTestLog(t, newTestKey(t), WithClockNowFunc(func() time.Time { return base })), openTestLog(t, newTestKey(t), WithClockNowFunc(func() time.Time { return base }))
	for _, ev := range events {
		tbMustf(t, tbDrop1(log1.Append(ctx, ev)), "log1 append: %v")
	}
	for i := len(events) - 1; i >= 0; i-- {
		tbMustf(t, tbDrop1(log2.Append(ctx, events[i])), "log2 reverse append: %v")
	}
	for name, l := range map[string]*Log{"forward": log1, "reverse": log2} {
		alpha, ok, err := l.GetEntity(ctx, EntityTypeBot, "alpha")
		tbFailIf(t, err != nil || !ok, "%s: GetEntity alpha failed: ok=%v err=%v", name, ok, err)
		tbFailIf(t, !alpha.Deleted, "%s: alpha must stay tombstoned (Deleted=true), got %+v", name, alpha)
		tbFailIf(t, alpha.OriginHost != "desktop-a", "%s: alpha OriginHost=%q, want desktop-a", name, alpha.OriginHost)
		activeBots, err := l.ListEntities(ctx, EntityTypeBot, false)
		tbFailIf(t, err != nil, "%s: ListEntities active: %v", name, err)
		tbFailIf(t, len(activeBots) != 1 || activeBots[0].EntityID != "beta", "%s: expected only active bot beta, got %+v", name, activeBots)
	}
	beta1, _, _ := log1.GetEntity(ctx, EntityTypeBot, "beta")
	beta2, _, _ := log2.GetEntity(ctx, EntityTypeBot, "beta")
	tbFailIf(t, !beta1.HLC.Equal(beta2.HLC) || !bytes.Equal(beta1.Data, beta2.Data) || beta1.AuthorPeer != beta2.AuthorPeer, "tie-break did not converge: log1=%+v log2=%+v", beta1, beta2)
	tbMustf(t, log2.RebuildProjections(ctx), "RebuildProjections: %v")
	assertLogsBitForBitIdentical(t, ctx, log1, log2)
}
func TestProjectorRootCommitCollisionRefusesSilentMerge(t *testing.T) {
	ctx, base, privA, privB := context.Background(), time.UnixMilli(1700000000000).UTC(), newTestKey(t), newTestKey(t)
	logA, root1, root2 := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base })), "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	p1, _ := EncodeEntityPayload(EntityPayload{EntityID: "app", OriginHost: "mac-studio", RootCommit: root1, Data: []byte(`{"name":"Local App Repo"}`)})
	ev1, err := SignEvent(privA, "project:app", HLC{PhysicalMs: base.UnixMilli() + 100}, "project.created", p1)
	tbFailIf(t, err != nil, "SignEvent ev1: %v", err)
	tbMustf(t, tbDrop1(logA.Append(ctx, ev1)), "Append ev1: %v")
	p2, _ := EncodeEntityPayload(EntityPayload{EntityID: "app", OriginHost: "linux-box", RootCommit: root2, Data: []byte(`{"name":"Unrelated Remote Repo"}`)})
	ev2, err := SignEvent(privB, "project:app", HLC{PhysicalMs: base.UnixMilli() + 200}, "project.updated", p2)
	tbFailIf(t, err != nil, "SignEvent ev2: %v", err)
	tbMustf(t, tbDrop1(logA.Append(ctx, ev2)), "Append ev2: %v")
	proj, ok, err := logA.GetEntity(ctx, EntityTypeProject, "app")
	tbFailIf(t, err != nil || !ok, "GetEntity project app: ok=%v err=%v", ok, err)
	tbFailIf(t, proj.RootCommit != root1 || string(proj.Data) != `{"name":"Local App Repo"}`, "project was silently overwritten across incompatible RootCommit! got %+v", proj)
	conflicts, err := logA.ListProjectConflicts(ctx, false)
	tbFailIf(t, err != nil, "ListProjectConflicts: %v", err)
	tbFailIf(t, len(conflicts) != 1, "expected 1 project conflict, got %d (%+v)", len(conflicts), conflicts)
	cf := conflicts[0]
	tbFailIf(t, cf.ProjectID != "app" || cf.ExistingRoot != root1 || cf.IncomingRoot != root2 || cf.ExistingOrigin != "mac-studio" || cf.IncomingOrigin != "linux-box", "unexpected conflict details: %+v", cf)
	p3, _ := EncodeEntityPayload(EntityPayload{EntityID: "app", OriginHost: "laptop-b", RootCommit: "1111111111111111111111111111111111111111", Data: []byte(`{"name":"Local App Repo Renamed"}`)})
	ev3, err := SignEvent(privB, "project:app", HLC{PhysicalMs: base.UnixMilli() + 300}, "project.updated", p3)
	tbFailIf(t, err != nil, "SignEvent ev3: %v", err)
	tbMustf(t, tbDrop1(logA.Append(ctx, ev3)), "Append ev3: %v")
	projAfter, _, _ := logA.GetEntity(ctx, EntityTypeProject, "app")
	tbFailIf(t, string(projAfter.Data) != `{"name":"Local App Repo Renamed"}` || projAfter.OriginHost != "laptop-b", "compatible RootCommit update should merge, got %+v", projAfter)
	tbMustf(t, logA.ResolveProjectConflict(ctx, cf.ConflictID), "ResolveProjectConflict: %v")
	unresolved, err := logA.ListProjectConflicts(ctx, false)
	tbFailIf(t, err != nil || len(unresolved) != 0, "expected 0 unresolved conflicts after resolve, got %d (err=%v)", len(unresolved), err)
}
func TestProjectorJSONPayloadFallbackAndTombstonePropagation(t *testing.T) {
	ctx, logA, logB := context.Background(), openTestLog(t, newTestKey(t)), openTestLog(t, newTestKey(t))
	tbMustf(t, tbDrop1(logA.AppendLocal(ctx, "bot:planner", "bot.created", []byte(`{"id":"planner","originHost":"host-a","name":"Planner"}`))), "append json bot.created: %v")
	if _, _, errA, errB := runPipeReconcile(t, ctx, logA, logB); errA != nil || errB != nil {
		t.Fatalf("reconcile 1: %v / %v", errA, errB)
	}
	entB, ok, err := logB.GetEntity(ctx, EntityTypeBot, "planner")
	tbFailIf(t, err != nil || !ok || entB.Deleted || entB.OriginHost != "host-a", "expected active bot on B from host-a, got ok=%v ent=%+v err=%v", ok, entB, err)
	tbMustf(t, tbDrop1(logB.AppendLocal(ctx, "bot:planner", "bot.deleted", []byte(`{"id":"planner","originHost":"host-b","deleted":true}`))), "append bot.deleted: %v")
	if _, _, errA, errB := runPipeReconcile(t, ctx, logA, logB); errA != nil || errB != nil {
		t.Fatalf("reconcile 2: %v / %v", errA, errB)
	}
	entA, ok, err := logA.GetEntity(ctx, EntityTypeBot, "planner")
	tbFailIf(t, err != nil || !ok || !entA.Deleted || entA.OriginHost != "host-b", "expected tombstoned bot on A from host-b, got ok=%v ent=%+v err=%v", ok, entA, err)
}

func TestProjectorCompactionBlockEntityProjection(t *testing.T) {
	ctx, base, privA, privB := context.Background(), time.UnixMilli(1700000000000).UTC(), newTestKey(t), newTestKey(t)
	logA := openTestLog(t, privA, WithClockNowFunc(func() time.Time { return base }))
	logB := openTestLog(t, privB, WithClockNowFunc(func() time.Time { return base }))

	p1, err := EncodeEntityPayload(EntityPayload{
		EntityID:   "cmp_a1b2c3d4",
		OriginHost: "mac-mini",
		Data:       []byte(`{"id":"cmp_a1b2c3d4","botId":"coder","tier":1,"topic":"OAuth flow"}`),
	})
	tbMustf(t, err, "encode p1: %v")
	tbMustf(t, tbDrop1(logA.AppendLocal(ctx, "compaction_block:coder", "compaction_block.upserted", p1)), "append upserted: %v")

	pSup, err := EncodeEntityPayload(EntityPayload{
		EntityID:   "supersede:cmp_parent01",
		OriginHost: "mac-mini",
		Data:       []byte(`{"parentBlockId":"cmp_parent01","childBlockIds":["cmp_a1b2c3d4"],"botId":"coder"}`),
	})
	tbMustf(t, err, "encode pSup: %v")
	tbMustf(t, tbDrop1(logA.AppendLocal(ctx, "compaction_block:coder", "compaction_block.superseded", pSup)), "append superseded: %v")

	if _, _, errA, errB := runPipeReconcile(t, ctx, logA, logB); errA != nil || errB != nil {
		t.Fatalf("reconcile: %v / %v", errA, errB)
	}
	ent, ok, err := logB.GetEntity(ctx, EntityTypeCompactionBlock, "cmp_a1b2c3d4")
	tbFailIf(t, err != nil || !ok || ent.OriginHost != "mac-mini", "expected compaction_block entity on B, got ok=%v ent=%+v err=%v", ok, ent, err)
	sup, ok, err := logB.GetEntity(ctx, EntityTypeCompactionBlock, "supersede:cmp_parent01")
	tbFailIf(t, err != nil || !ok || sup.OriginHost != "mac-mini", "expected compaction_block supersede entity on B, got ok=%v ent=%+v err=%v", ok, sup, err)
	assertLogsBitForBitIdentical(t, ctx, logA, logB)
}
