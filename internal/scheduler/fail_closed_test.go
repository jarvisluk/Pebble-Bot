package scheduler

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnknownSchemeConfigErrorVetoesWithoutAccumulatingOffline(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "standby", 60, func(cfg *config.HubConfig) {
		cfg.Sync.Priority = 20
		cfg.Sync.Peers = []config.SyncPeerConfig{
			{ID: "predator", URL: "pebble://future-v2/12D3KooWTest@10.0.0.1:43237", Priority: 10},
		}
	})
	s := New(h)
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }

	anyAlive, minUnreach, hasTargets := s.probeHigherPeersOnce(context.Background())
	if !hasTargets || !anyAlive || minUnreach != 0 {
		t.Fatalf("expected unknown scheme to fail closed (alive=true, unreach=0, hasTargets=true), got alive=%v unreach=%s hasTargets=%v", anyAlive, minUnreach, hasTargets)
	}
	if veto := s.ElectionVetoReason(); !strings.Contains(veto, "config_error") || !strings.Contains(veto, "unsupported peer URL scheme") {
		t.Fatalf("expected config_error veto reason, got %q", veto)
	}
	s.probeMu.Lock()
	unreachLen := len(s.firstUnreachableAt)
	s.probeMu.Unlock()
	if unreachLen != 0 {
		t.Fatalf("unknown scheme must NOT accumulate toward firstUnreachableAt, got %d entries", unreachLen)
	}

	now = now.Add(6 * time.Hour)
	sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "daily"); err != nil || run != nil {
		t.Fatalf("expected vetoed node to block routine execution even after 6h, got run=%+v err=%v", run, err)
	}
}

func TestNewerHigherPriorityVersionConfigVetoes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		peer config.SyncPeerConfig
	}{
		{
			name: "newer protocolVersion",
			peer: config.SyncPeerConfig{ID: "predator", URL: "http://127.0.0.1:1", Priority: 10, ProtocolVersion: protocol.CurrentProtocol + 1},
		},
		{
			name: "newer minSupportedVersion",
			peer: config.SyncPeerConfig{ID: "predator", URL: "http://127.0.0.1:1", Priority: 10, MinSupportedVersion: "9.9.9"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newTestFailoverHub(t, "standby", 1, func(cfg *config.HubConfig) {
				cfg.Sync.Priority = 20
				cfg.Sync.Peers = []config.SyncPeerConfig{tc.peer}
			})
			s := New(h)
			now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
			s.nowFn = func() time.Time { return now }

			anyAlive, minUnreach, _ := s.probeHigherPeersOnce(context.Background())
			if !anyAlive || minUnreach != 0 {
				t.Fatalf("expected version veto to fail closed, got alive=%v unreach=%s", anyAlive, minUnreach)
			}
			if veto := s.ElectionVetoReason(); !strings.Contains(veto, "upgrade_required") {
				t.Fatalf("expected upgrade_required veto reason, got %q", veto)
			}
			sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
			if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "daily"); err != nil || run != nil {
				t.Fatalf("expected version-vetoed node to stay standby, got run=%+v err=%v", run, err)
			}
		})
	}
}

func TestTransportAliveHandshakeFailureBlocksTakeover(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		statusCode int
		headers    map[string]string
		wantSub    string
	}{
		{
			name:       "http 401 auth mismatch",
			statusCode: http.StatusUnauthorized,
			wantSub:    "handshake_mismatch",
		},
		{
			name:       "http 426 upgrade required",
			statusCode: http.StatusUpgradeRequired,
			wantSub:    "upgrade_required",
		},
		{
			name:       "newer protocol header on 200",
			statusCode: http.StatusOK,
			headers:    map[string]string{protocol.HeaderProtocol: "99"},
			wantSub:    "upgrade_required",
		},
		{
			name:       "newer version header on 200",
			statusCode: http.StatusOK,
			headers:    map[string]string{protocol.HeaderVersion: "9.9.9"},
			wantSub:    "upgrade_required",
		},
		{
			name:       "excessive clock skew on 200",
			statusCode: http.StatusOK,
			headers:    map[string]string{"Date": time.Now().UTC().Add(5 * time.Minute).Format(http.TimeFormat)},
			wantSub:    "clock_skew",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.statusCode)
			}))
			defer srv.Close()

			res := probeHealthzWithMeshStatus(context.Background(), srv.URL, nil, nil)
			if res.status != probeMismatch {
				t.Fatalf("expected probeMismatch, got status=%d detail=%q", res.status, res.detail)
			}
			if !strings.Contains(res.detail, tc.wantSub) {
				t.Fatalf("expected detail containing %q, got %q", tc.wantSub, res.detail)
			}

			h := newTestFailoverHub(t, "standby", 1, func(cfg *config.HubConfig) {
				cfg.Sync.Priority = 20
				cfg.Sync.Peers = []config.SyncPeerConfig{{ID: "predator", URL: srv.URL, Priority: 10}}
			})
			s := New(h)
			now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
			s.nowFn = func() time.Time { return now }

			anyAlive, minUnreach, _ := s.probeHigherPeersOnce(context.Background())
			if !anyAlive || minUnreach != 0 {
				t.Fatalf("expected mismatch to block offline accumulation, got alive=%v unreach=%s", anyAlive, minUnreach)
			}
			if !strings.Contains(s.ElectionVetoReason(), tc.wantSub) {
				t.Fatalf("expected veto containing %q, got %q", tc.wantSub, s.ElectionVetoReason())
			}
			now = now.Add(2 * time.Hour)
			sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
			if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "daily"); err != nil || run != nil {
				t.Fatalf("expected transport-alive mismatch to block takeover, got run=%+v err=%v", run, err)
			}
		})
	}
}

func TestMissedPeriodicWindowSkippedAndSlotIdempotency(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "primary", 60)
	s := New(h)
	scheduledAt := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

	if !isMissedPeriodicWindow("daily", scheduledAt, scheduledAt.Add(15*time.Minute)) {
		t.Fatal("expected daily window 15m past scheduled time to be classified as missed")
	}
	if !isMissedPeriodicWindow("interval", scheduledAt, scheduledAt.Add(6*time.Minute)) {
		t.Fatal("expected interval window 6m past scheduled time to be classified as missed")
	}
	if !isMissedPeriodicWindow("cron", scheduledAt, scheduledAt.Add(10*time.Minute)) {
		t.Fatal("expected cron window 10m past scheduled time to be classified as missed")
	}
	if isMissedPeriodicWindow("daily", scheduledAt, scheduledAt.Add(2*time.Minute)) {
		t.Fatal("expected daily window 2m past scheduled time to remain runnable")
	}
	if isMissedPeriodicWindow("once", scheduledAt, scheduledAt.Add(15*time.Minute)) {
		t.Fatal("expected one-shot window not to be suppressed by periodic catch-up guard")
	}

	s.nowFn = func() time.Time { return scheduledAt }
	sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", scheduledAt, "daily")
	if err != nil || run == nil {
		t.Fatalf("expected on-time daily window to execute once, got run=%+v err=%v", run, err)
	}
	dupRun, dupErr := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", scheduledAt.Add(20*time.Millisecond), "daily")
	if dupErr != nil || dupRun != nil {
		t.Fatalf("expected duplicate execution within same routine_id+scheduled_window to be skipped, got run=%+v err=%v", dupRun, dupErr)
	}
}

func TestIsMeshScheduleLeaderDemotesOnNewerPeerVersion(t *testing.T) {
	t.Parallel()
	meshEnabled := true
	tmpA, tmpB := t.TempDir(), t.TempDir()
	storeA, err := state.NewStore(filepath.Join(tmpA, "sessions.json"))
	tbMust(t, err)
	storeB, err := state.NewStore(filepath.Join(tmpB, "sessions.json"))
	tbMust(t, err)
	regA, regB := harness.NewRegistry(), harness.NewRegistry()
	regA.Register(&fakeSchedHarness{})
	regB.Register(&fakeSchedHarness{})

	cfgB := &config.HubConfig{ProjectRoot: tmpB, SharedDir: filepath.Join(tmpB, "workspaces", "_shared"), StateFile: filepath.Join(tmpB, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}, Node: &config.NodeConfig{ID: "predator-new", Name: "predator", PriorityTier: config.PeerPriorityStandard, PriorityWeight: 100}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpB, "workspaces", "ops"), Harness: "fake"}}}
	hubB := hub.New(cfgB, storeB, nil, regB)
	defer hubB.Close()
	mnB := hubB.MeshNode()
	tbFailNowIf(t, mnB == nil, "expected hubB mesh node")

	cfgA := &config.HubConfig{ProjectRoot: tmpA, SharedDir: filepath.Join(tmpA, "workspaces", "_shared"), StateFile: filepath.Join(tmpA, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}, Node: &config.NodeConfig{ID: "macbook-old", Name: "MacBook", PriorityTier: config.PeerPriorityPrimary, PriorityWeight: 1000}, Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmpA, "workspaces", "ops"), Harness: "fake"}}}
	hubA := hub.New(cfgA, storeA, nil, regA)
	defer hubA.Close()
	hubA.RegisterDeviceMeshPeer("predator-new", mnB.PeerID(), mnB.LocalAddr().String())
	hubA.SetDeviceMeshCapability("predator-new", execplane.PeerCapability{
		PeerID:          "predator-new",
		Name:            "predator",
		Online:          true,
		PriorityTier:    execplane.PriorityStandard,
		PriorityWeight:  100,
		ProtocolVersion: protocol.CurrentProtocol + 1,
	})

	isLeader, winner, reason := hubA.IsMeshScheduleLeader(context.Background())
	if isLeader || winner != "predator-new" || !strings.Contains(reason, "upgrade_required") {
		t.Fatalf("expected older local node to demote to predator-new with upgrade_required, got isLeader=%v winner=%q reason=%q", isLeader, winner, reason)
	}
}

func TestConfigVetoReasonBlocksScheduledExecution(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "primary", 60)
	h.Config().ConfigVetoReason = "schema_version_too_new: bots.json schemaVersion 99 > supported 1"
	s := New(h)
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}
	if run, err := s.executeWithSlotKind(context.Background(), "ops", sched, "schedule", "", now, "daily"); err != nil || run != nil {
		t.Fatalf("expected config veto reason to block routine execution, got run=%+v err=%v", run, err)
	}
	if !strings.Contains(s.ElectionVetoReason(), "schema_version_too_new") {
		t.Fatalf("expected ElectionVetoReason to contain schema_version_too_new, got %q", s.ElectionVetoReason())
	}
}

func TestMeshRoutineSlotLeaseLoopRenewsAndStops(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	meshEnabled := true
	h := hub.New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}}, store, nil, harness.NewRegistry())
	defer h.Close()
	tbFailIf(t, h.StartMesh() != nil, "start mesh")
	slotKey := "ops:long-job:once:2026-12-19T09:00:00"
	h.RecordMeshRoutineSlotStarted("ops", "long-job", slotKey)
	stop := h.StartMeshRoutineSlotLeaseLoop(context.Background(), "ops", "long-job", slotKey)
	if !h.HasMeshRoutineSlotKey(slotKey, true) {
		stop()
		t.Fatal("expected active running slot lease to block completedOnly check")
	}
	h.RenewMeshRoutineSlotLease("ops", "long-job", slotKey)
	stop()
	if !h.HasMeshRoutineSlotKey(slotKey, true) {
		t.Fatal("expected renewed running slot lease to stay active")
	}
}

func TestConfigVetoReasonAutoRecoversAndMirrorsToHub(t *testing.T) {
	t.Parallel()
	h := newTestFailoverHub(t, "primary", 60)
	h.Config().ConfigVetoReason = "schema_version_too_new: bots.json schemaVersion 99 > supported 1"
	s := New(h)
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	s.nowFn = func() time.Time { return now }
	sched := config.ScheduleConfig{ID: "daily-patrol", Name: "Daily Patrol", DailyAt: "09:00", Prompt: "check", FailoverPolicy: config.RoutineFailoverAuto}

	if ok := s.shouldRunScheduled(context.Background(), config.BotConfig{ID: "ops"}, sched, "", "daily"); ok {
		t.Fatal("expected ConfigVetoReason to block shouldRunScheduled")
	}
	if !strings.Contains(h.ElectionVetoReason(), "schema_version_too_new") {
		t.Fatalf("expected Hub.ElectionVetoReason to mirror veto, got %q", h.ElectionVetoReason())
	}

	h.Config().ConfigVetoReason = ""
	if ok := s.shouldRunScheduled(context.Background(), config.BotConfig{ID: "ops"}, sched, "", "daily"); !ok {
		t.Fatalf("expected shouldRunScheduled to auto-recover once ConfigVetoReason clears (veto=%q)", s.ElectionVetoReason())
	}
	if s.ElectionVetoReason() != "" || h.ElectionVetoReason() != "" {
		t.Fatalf("expected veto to be cleared on both scheduler and hub, got sched=%q hub=%q", s.ElectionVetoReason(), h.ElectionVetoReason())
	}
}

func TestMeshRoutineSlotLegacyLeaseTTLCompatibility(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	meshEnabled := true
	h := hub.New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "shared"), StateFile: filepath.Join(tmp, "sessions.json"), Mesh: &config.MeshConfig{Enabled: &meshEnabled, ListenAddr: "127.0.0.1:0"}}, store, nil, harness.NewRegistry())
	defer h.Close()
	tbFailIf(t, h.StartMesh() != nil, "start mesh")
	evLog := h.EventLog()
	tbFailNowIf(t, evLog == nil, "expected eventlog")

	oldTime := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339Nano)
	legacyKey := "ops:legacy-job:once:2026-12-19T09:00:00"
	legacyPayload := []byte(`{"slotKey":"` + legacyKey + `","botId":"ops","routineId":"legacy-job","status":"running","hostId":"predator","recordedAt":"` + oldTime + `"}`)
	_, err := evLog.AppendLocal(context.Background(), "routine:slot:"+legacyKey, "routine.slot.recorded", legacyPayload)
	if err != nil {
		t.Fatalf("append legacy slot event: %v", err)
	}
	if !h.HasMeshRoutineSlotKey(legacyKey, true) {
		t.Fatal("expected legacy running slot without leaseTtlSec to stay active for 30m during rolling upgrade")
	}

	modernKey := "ops:modern-job:once:2026-12-19T09:00:00"
	modernPayload := []byte(`{"slotKey":"` + modernKey + `","botId":"ops","routineId":"modern-job","status":"running","hostId":"predator","recordedAt":"` + oldTime + `","leaseTtlSec":300}`)
	_, err = evLog.AppendLocal(context.Background(), "routine:slot:"+modernKey, "routine.slot.recorded", modernPayload)
	if err != nil {
		t.Fatalf("append modern slot event: %v", err)
	}
	if h.HasMeshRoutineSlotKey(modernKey, true) {
		t.Fatal("expected modern running slot with leaseTtlSec=300 to expire after 10m without renewal")
	}
}

func TestHealthProbeTimeoutTreatedAsUnreachableNotHandshakeMismatch(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res := probeHealthzWithMeshStatus(ctx, srv.URL, nil, nil)
	if res.status != probeUnreachable {
		t.Fatalf("expected timeout on alive listener to return probeUnreachable (not handshake_mismatch), got status=%v detail=%q", res.status, res.detail)
	}
}

func TestIsTransientProbeErrorTreatsQUICRemoteStreamCancel1028AsTransient(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "quic_1028", err: errors.New(`Get "http://mesh.local/healthz": stream 1816 canceled by remote with error code 1028`), want: true},
		{name: "quic_remote_cancel", err: errors.New(`stream 24 canceled by remote with error code 0`), want: true},
		{name: "http2_stream_closed", err: errors.New(`http2: stream closed`), want: true},
		{name: "eof", err: io.EOF, want: true},
		{name: "tls_cert_mismatch", err: errors.New(`x509: certificate signed by unknown authority`), want: false},
	}
	for _, tc := range cases {
		if got := isTransientProbeError(tc.err); got != tc.want {
			t.Errorf("%s: isTransientProbeError(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

func TestHealthProbeRemoteCloseTreatedAsUnreachableNotHandshakeMismatch(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res := probeHealthzWithMeshStatus(ctx, srv.URL, nil, nil)
	if res.status != probeUnreachable {
		t.Fatalf("expected remote close on alive listener to return probeUnreachable (not handshake_mismatch), got status=%v detail=%q", res.status, res.detail)
	}
}
