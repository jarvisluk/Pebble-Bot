package state

import (
	"fmt"
	"path/filepath"
	"testing"
)

func BenchmarkAuditGetMeta(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if err := st.SetMeta("sync_cursor_peer_a", "2026-12-17T00:00:00.000000000Z|42"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if v := st.GetMeta("sync_cursor_peer_a"); v == "" {
			b.Fatal("empty meta value")
		}
	}
}

func BenchmarkAuditGetActiveSession(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 20; i++ {
		sess, err := st.EnsureActiveSession("alpha", "claude", "claude-opus-4-6")
		if err != nil {
			b.Fatal(err)
		}
		if i < 19 {
			if _, _, err := st.ArchiveSessionByID(sess.ID, "rotated", "", "next"); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if rec, ok := st.Get("alpha"); !ok || rec.ID == "" {
			b.Fatal("active session missing")
		}
	}
}

func BenchmarkAuditGetHarnessBinding(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:               HarnessBindingOwnerSession,
		OwnerID:                 "ses_bench_1",
		Harness:                 "claude",
		RuntimeSessionID:        "rt_bench_1",
		LastSyncedSeq:           128,
		LastProvider:            "anthropic",
		LastModel:               "claude-opus-4-6",
		LastContextTokens:       42000,
		LastContextWindowTokens: 200000,
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, "ses_bench_1", "claude")
		if err != nil || !ok || got.RuntimeSessionID != "rt_bench_1" {
			b.Fatalf("GetHarnessBinding failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkAuditListPushDevices(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 8; i++ {
		if err := st.UpsertPushDevice(PushDevice{
			DeviceID:               fmt.Sprintf("dev-%d", i),
			Platform:               "ios",
			Env:                    "production",
			BundleID:               "local.pebble.mobile",
			PushToken:              fmt.Sprintf("push-tok-%d", i),
			LiveActivityStartToken: fmt.Sprintf("start-tok-%d", i),
			ActivityTokens: map[string]string{
				"bot:alpha": fmt.Sprintf("act-a-%d", i),
				"bot:beta":  fmt.Sprintf("act-b-%d", i),
			},
			Enabled: true,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		devs, err := st.ListPushDevices()
		if err != nil || len(devs) != 8 {
			b.Fatalf("ListPushDevices failed: len=%d err=%v", len(devs), err)
		}
	}
}

func BenchmarkAuditGetPushDevice(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 8; i++ {
		if err := st.UpsertPushDevice(PushDevice{
			DeviceID:       fmt.Sprintf("dev-%d", i),
			Platform:       "ios",
			PushToken:      fmt.Sprintf("push-tok-%d", i),
			ActivityTokens: map[string]string{"bot:alpha": fmt.Sprintf("act-%d", i)},
			Enabled:        true,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dev, ok, err := st.GetPushDevice("dev-3")
		if err != nil || !ok || dev.DeviceID != "dev-3" {
			b.Fatalf("GetPushDevice failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkAuditGetBotTask(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	var targetID string
	for i := 0; i < 200; i++ {
		task, err := st.CreateBotTask(BotTask{
			BotID:     "alpha",
			Title:     fmt.Sprintf("Task %d", i),
			Prompt:    "run check",
			Status:    "running",
			RippleID:  fmt.Sprintf("rip_%d", i%10),
			Alias:     fmt.Sprintf("worker-%d", i%5),
			DependsOn: []string{"dep_a", "dep_b"},
			Tools:     []string{"bash", "edit"},
		})
		if err != nil {
			b.Fatal(err)
		}
		if i == 100 {
			targetID = task.ID
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetBotTask(targetID)
		if err != nil || !ok || got.ID != targetID {
			b.Fatalf("GetBotTask failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkAuditListRippleMembers(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 200; i++ {
		if _, err := st.CreateBotTask(BotTask{
			BotID:    "alpha",
			Title:    fmt.Sprintf("Task %d", i),
			Prompt:   "run check",
			Status:   "running",
			RippleID: fmt.Sprintf("rip_%d", i%20),
			Alias:    fmt.Sprintf("worker-%d", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		members, err := st.ListRippleMembers("rip_5")
		if err != nil || len(members) != 10 {
			b.Fatalf("ListRippleMembers failed: len=%d err=%v", len(members), err)
		}
	}
}

func BenchmarkAuditCountRoutineErrors(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	routineIDs := make([]string, 10)
	watchIDs := make([]string, 4)
	for r := 0; r < 10; r++ {
		rid := fmt.Sprintf("rt_%d", r)
		routineIDs[r] = rid
		for run := 0; run < 20; run++ {
			status := "ok"
			if run == 19 && r%3 == 0 {
				status = "error"
			}
			if _, err := st.RecordRoutineRun(RoutineRun{
				ID:        fmt.Sprintf("rr_%d_%d", r, run),
				BotID:     "alpha",
				RoutineID: rid,
				Status:    status,
				StartedAt: fmt.Sprintf("2026-12-17T00:%02d:%02d.000000000Z", r, run),
			}); err != nil {
				b.Fatal(err)
			}
		}
	}
	for w := 0; w < 4; w++ {
		wid := fmt.Sprintf("rt_%d", w)
		watchIDs[w] = wid
		if err := st.UpsertRoutineWatchState(RoutineWatchState{
			BotID:         "alpha",
			RoutineID:     wid,
			LastExitCode:  w % 2,
			LastCheckedAt: "2026-12-17T01:00:00.000000000Z",
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if n := st.CountRoutineErrors("alpha", routineIDs, watchIDs); n == 0 {
			b.Fatal("expected non-zero routine error count")
		}
	}
}

func BenchmarkAuditGetBotLatestStage(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertBotLatestStage("alpha", StageRef{
		ID:    "stg_1",
		Kind:  "web",
		Title: "Audit Dashboard",
		Path:  "/stage/stg_1",
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ref, ok := st.GetBotLatestStage("alpha")
		if !ok || ref == nil || ref.ID != "stg_1" {
			b.Fatal("GetBotLatestStage failed")
		}
	}
}

func BenchmarkAuditGetBotHostAffinity(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertBotHostAffinity(BotHostAffinity{
		BotID:  "alpha",
		HostID: "mac-mini-01",
		Source: BotHostAffinitySourceTurn,
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetBotHostAffinity("alpha")
		if err != nil || !ok || got.HostID != "mac-mini-01" {
			b.Fatalf("GetBotHostAffinity failed: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkAuditGetBotScopedToken(b *testing.B) {
	st, err := NewStore(filepath.Join(b.TempDir(), "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{
		BotID: "alpha",
		Token: "pb_tok_bench_1234567890",
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		got, ok, err := st.GetBotScopedToken("alpha")
		if err != nil || !ok || got.Token != "pb_tok_bench_1234567890" {
			b.Fatalf("GetBotScopedToken failed: ok=%v err=%v", ok, err)
		}
	}
}

func TestAuditCacheInvalidationAndCloneSafety(t *testing.T) {
	t.Parallel()
	st, err := NewStore(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Meta cache invalidation
	if err := st.SetMeta("k1", "v1"); err != nil {
		t.Fatal(err)
	}
	if got := st.GetMeta("k1"); got != "v1" {
		t.Fatalf("GetMeta = %q, want v1", got)
	}
	if err := st.SetMeta("k1", "v2"); err != nil {
		t.Fatal(err)
	}
	if got := st.GetMeta("k1"); got != "v2" {
		t.Fatalf("GetMeta after update = %q, want v2", got)
	}

	// 2. Active session cache invalidation
	sess, err := st.EnsureActiveSession("alpha", "claude", "claude-opus-4-6")
	if err != nil {
		t.Fatal(err)
	}
	if rec, ok := st.Get("alpha"); !ok || rec.ID != sess.ID {
		t.Fatalf("Get(alpha) = (%v, %v), want %s", rec.ID, ok, sess.ID)
	}
	if _, _, err := st.ArchiveSessionByID(sess.ID, "done", "", "next"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Get("alpha"); ok {
		t.Fatal("expected active session cache invalidated after archive")
	}

	// 3. Harness binding cache invalidation
	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          "ses_1",
		Harness:          "claude",
		RuntimeSessionID: "rt_1",
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, "ses_1", "claude"); err != nil || !ok || got.RuntimeSessionID != "rt_1" {
		t.Fatalf("GetHarnessBinding = (%+v, %v, %v)", got, ok, err)
	}
	if err := st.UpsertHarnessBinding(HarnessBinding{
		OwnerKind:        HarnessBindingOwnerSession,
		OwnerID:          "ses_1",
		Harness:          "claude",
		RuntimeSessionID: "rt_2",
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetHarnessBinding(HarnessBindingOwnerSession, "ses_1", "claude"); err != nil || !ok || got.RuntimeSessionID != "rt_2" {
		t.Fatalf("GetHarnessBinding after update = (%+v, %v, %v)", got, ok, err)
	}

	// 4. Push device cache invalidation + clone safety
	if err := st.UpsertPushDevice(PushDevice{
		DeviceID:       "dev-1",
		Platform:       "ios",
		PushToken:      "tok-1",
		ActivityTokens: map[string]string{"bot:alpha": "act-1"},
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	dev, ok, err := st.GetPushDevice("dev-1")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice = (%v, %v)", ok, err)
	}
	dev.ActivityTokens["bot:alpha"] = "mutated"
	dev2, ok, err := st.GetPushDevice("dev-1")
	if err != nil || !ok || dev2.ActivityTokens["bot:alpha"] != "act-1" {
		t.Fatalf("push device cache was mutated by caller: %+v", dev2.ActivityTokens)
	}
	if err := st.DeletePushDevice("dev-1"); err != nil {
		t.Fatal(err)
	}
	if devs, err := st.ListPushDevices(); err != nil || len(devs) != 0 {
		t.Fatalf("ListPushDevices after delete = (%d, %v), want 0", len(devs), err)
	}

	// 5. Task & ripple members cache invalidation + clone safety
	task, err := st.CreateBotTask(BotTask{
		BotID:     "alpha",
		Title:     "T1",
		Prompt:    "p",
		Status:    "running",
		RippleID:  "rip_1",
		Alias:     "w1",
		DependsOn: []string{"d1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotTask, ok, err := st.GetBotTask(task.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask = (%v, %v)", ok, err)
	}
	gotTask.DependsOn[0] = "mutated"
	gotTask2, ok, err := st.GetBotTask(task.ID)
	if err != nil || !ok || gotTask2.DependsOn[0] != "d1" {
		t.Fatalf("task cache was mutated by caller: %+v", gotTask2.DependsOn)
	}
	members, err := st.ListRippleMembers("rip_1")
	if err != nil || len(members) != 1 || members[0].Status != "running" {
		t.Fatalf("ListRippleMembers = (%d, %v), want 1 running", len(members), err)
	}
	task.Status = "completed"
	if err := st.UpdateBotTask(task); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetBotTask(task.ID); err != nil || !ok || got.Status != "completed" {
		t.Fatalf("expected task updated in cache: status=%q ok=%v err=%v", got.Status, ok, err)
	}
	if members, err := st.ListRippleMembers("rip_1"); err != nil || len(members) != 1 || members[0].Status != "completed" {
		t.Fatalf("expected ripple members invalidated: len=%d err=%v", len(members), err)
	}

	// 6. Routine error count cache invalidation
	if _, err := st.RecordRoutineRun(RoutineRun{
		ID:        "rr_1",
		BotID:     "alpha",
		RoutineID: "rt_1",
		Status:    "error",
		StartedAt: "2026-12-17T00:00:00.000000000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if n := st.CountRoutineErrors("alpha", []string{"rt_1"}, nil); n != 1 {
		t.Fatalf("CountRoutineErrors = %d, want 1", n)
	}
	if _, err := st.AckRoutineError("alpha", "rt_1", "rr_1", ""); err != nil {
		t.Fatal(err)
	}
	if n := st.CountRoutineErrors("alpha", []string{"rt_1"}, nil); n != 0 {
		t.Fatalf("CountRoutineErrors after ack = %d, want 0", n)
	}

	// 7. Latest stage cache invalidation + clone safety
	if err := st.UpsertBotLatestStage("alpha", StageRef{
		ID:      "stg_1",
		Kind:    "web",
		Title:   "Dash",
		Path:    "/s/1",
		Payload: map[string]any{"k": "v"},
	}); err != nil {
		t.Fatal(err)
	}
	stg, ok := st.GetBotLatestStage("alpha")
	if !ok || stg == nil || stg.ID != "stg_1" {
		t.Fatalf("GetBotLatestStage = (%+v, %v)", stg, ok)
	}
	stg.Title = "mutated"
	stg.Payload["k"] = "mutated"
	stg2, ok := st.GetBotLatestStage("alpha")
	if !ok || stg2.Title != "Dash" || stg2.Payload["k"] != "v" {
		t.Fatalf("latest stage cache mutated by caller: %+v", stg2)
	}
	if err := st.DeleteBotLatestStage("alpha"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.GetBotLatestStage("alpha"); ok {
		t.Fatal("expected latest stage cache invalidated after delete")
	}

	// 8. Host affinity & scoped token cache invalidation
	if _, err := st.UpsertBotHostAffinity(BotHostAffinity{BotID: "alpha", HostID: "h1", Source: BotHostAffinitySourceTurn}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetBotHostAffinity("alpha"); err != nil || !ok || got.HostID != "h1" {
		t.Fatalf("GetBotHostAffinity = (%+v, %v, %v)", got, ok, err)
	}
	if _, err := st.UpsertBotHostAffinity(BotHostAffinity{BotID: "alpha", HostID: "h2", Source: BotHostAffinitySourceTurn}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetBotHostAffinity("alpha"); err != nil || !ok || got.HostID != "h2" {
		t.Fatalf("GetBotHostAffinity after update = (%+v, %v, %v)", got, ok, err)
	}

	if err := st.UpsertBotScopedToken(BotScopedTokenRecord{BotID: "alpha", Token: "t1"}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := st.GetBotScopedToken("alpha"); err != nil || !ok || got.Token != "t1" {
		t.Fatalf("GetBotScopedToken = (%+v, %v, %v)", got, ok, err)
	}
	if err := st.DeleteBotScopedToken("alpha"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetBotScopedToken("alpha"); err != nil || ok {
		t.Fatalf("expected scoped token cache invalidated after delete: ok=%v err=%v", ok, err)
	}
}
