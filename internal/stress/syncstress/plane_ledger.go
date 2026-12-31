package syncstress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/state"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type ledgerNode struct {
	id         string
	dir        string
	privKey    ed25519.PrivateKey
	peerID     [32]byte
	cfg        *config.HubConfig
	store      *state.Store
	bridge     *state.EventLogBridge
	lastMsgCur map[string]int64
}

func newLedgerNode(id, dir string, bots []config.BotConfig) (*ledgerNode, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var peer [32]byte
	copy(peer[:], pub)
	n := &ledgerNode{
		id:         id,
		dir:        dir,
		privKey:    priv,
		peerID:     peer,
		lastMsgCur: make(map[string]int64),
	}
	if err := n.open(bots); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *ledgerNode) open(bots []config.BotConfig) error {
	if err := os.MkdirAll(filepath.Join(n.dir, "state"), 0o755); err != nil {
		return err
	}
	st, err := state.NewStore(filepath.Join(n.dir, "state", "hub.db"))
	if err != nil {
		return err
	}
	if err := st.SetMeta("sync_host_id", n.id); err != nil {
		_ = st.Close()
		return err
	}
	if n.cfg == nil {
		cpBots := make([]config.BotConfig, len(bots))
		for i, b := range bots {
			if b.Workspace == "" {
				b.Workspace = filepath.Join(n.dir, "workspaces", b.ID)
			}
			cpBots[i] = b
		}
		n.cfg = &config.HubConfig{
			ProjectRoot:    n.dir,
			SharedDir:      filepath.Join(n.dir, "workspaces", "_shared"),
			StateFile:      filepath.Join(n.dir, "state", "hub.db"),
			DefaultHarness: "opencode",
			PrimaryBotID:   "forge",
			Bots:           cpBots,
		}
	}
	bridge, err := st.OpenEventLog(
		state.WithEventLogPrivateKey(n.privKey),
		state.WithEventLogOriginHost(n.id),
		state.WithEventLogDBPath(filepath.Join(n.dir, "state", "eventlog.db")),
	)
	if err != nil {
		_ = st.Close()
		return err
	}
	n.store = st
	n.bridge = bridge
	return nil
}

func (n *ledgerNode) close() {
	if n.bridge != nil {
		_ = n.bridge.Close()
		n.bridge = nil
	}
	if n.store != nil {
		_ = n.store.Close()
		n.store = nil
	}
}

func (n *ledgerNode) hardKillAndRestart(chaos *ChaosController) error {
	chaos.RecordHardKill()
	n.close()
	return n.open(nil)
}

func reconcileLedgerPair(
	ctx context.Context,
	a, b *ledgerNode,
	chaos *ChaosController,
	abortAfterBytes int64,
	hook LedgerSyncHook,
) (transferred int, err error) {
	if chaos != nil && chaos.IsPartitioned(a.id, b.id) {
		chaos.requestsPartition.Add(1)
		return 0, fmt.Errorf("%w: %s <-> %s", ErrChaosPartitioned, a.id, b.id)
	}
	// 1. Reconcile signed eventlog over ChaosStream-wrapped bidirectional pipe.
	c1, c2 := net.Pipe()
	s1 := NewChaosStream(c1, a.id, b.id, chaos, abortAfterBytes)
	s2 := NewChaosStream(c2, b.id, a.id, chaos, 0)

	var wg sync.WaitGroup
	var stA, stB eventlog.ReconcileStats
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer s1.Close()
		stA, errA = a.bridge.Log().Reconcile(ctx, s1, b.peerID)
	}()
	go func() {
		defer wg.Done()
		defer s2.Close()
		stB, errB = b.bridge.Log().Reconcile(ctx, s2, a.peerID)
	}()
	wg.Wait()
	if errA != nil {
		return stA.Received + stB.Received, errA
	}
	if errB != nil {
		return stA.Received + stB.Received, errB
	}
	transferred += stA.Received + stB.Received

	// Replay newly received eventlog messages and task events into SQLite projections.
	if len(stA.ReceivedEvents) > 0 {
		_, _ = a.bridge.ReplayMessageEvents(stA.ReceivedEvents)
		_, _ = a.bridge.ReplayTaskEventSlice(ctx, stA.ReceivedEvents)
	}
	if len(stB.ReceivedEvents) > 0 {
		_, _ = b.bridge.ReplayMessageEvents(stB.ReceivedEvents)
		_, _ = b.bridge.ReplayTaskEventSlice(ctx, stB.ReceivedEvents)
	}

	// 2. Sync SQLite message deltas (using OriginHost echo prevention).
	for _, pair := range [][2]*ledgerNode{{a, b}, {b, a}} {
		dst, src := pair[0], pair[1]
		afterID := dst.lastMsgCur[src.id]
		rows, nextCur, eErr := src.store.ExportMessagesSinceExcludingOrigin(afterID, 1000, dst.id)
		if eErr != nil {
			return transferred, eErr
		}
		if len(rows) > 0 {
			imp, iErr := dst.store.ImportSyncDelta(state.SyncDelta{Messages: rows, NextMsgCursor: nextCur})
			if iErr != nil {
				return transferred, iErr
			}
			transferred += imp.Messages.Affected
			dst.lastMsgCur[src.id] = nextCur
		}
	}

	// 3. Bidirectional portable config merge with UpdatedAt & bot tombstones.
	for _, pair := range [][2]*ledgerNode{{a, b}, {b, a}} {
		dst, src := pair[0], pair[1]
		srcMeta, _ := src.store.LoadPortableMeta()
		dstMeta, _ := dst.store.LoadPortableMeta()
		bundle := config.ExportPortableWithOptions(src.cfg, src.id, config.PortableExportOptions{
			BotMeta: toConfigBotMeta(srcMeta.Bots),
		})
		dstBotMeta := toConfigBotMeta(dstMeta.Bots)
		res, aErr := config.ApplyPortableWithOptions(dst.cfg, bundle, config.PortableApplyOptions{
			LocalHost:       dst.id,
			LocalBotMeta:    dstBotMeta,
			SkipDiskPersist: true,
		})
		if aErr != nil {
			return transferred, aErr
		}
		if res.Changed || len(res.Deleted) > 0 {
			if dstMeta.Bots == nil {
				dstMeta.Bots = make(map[string]state.PortableBotMeta)
			}
			for id, bm := range dstBotMeta {
				dstMeta.Bots[id] = state.PortableBotMeta{
					UpdatedAt: bm.UpdatedAt,
					UpdatedBy: bm.UpdatedBy,
					Deleted:   bm.Deleted,
				}
			}
			for _, delID := range res.Deleted {
				cur := dstMeta.Bots[delID]
				cur.Deleted = true
				if bm, ok := srcMeta.Bots[delID]; ok && bm.UpdatedAt != "" {
					cur.UpdatedAt = bm.UpdatedAt
					cur.UpdatedBy = bm.UpdatedBy
				}
				dstMeta.Bots[delID] = cur
			}
			_ = dst.store.SavePortableMeta(dstMeta)
			transferred++
		}
	}

	if hook != nil {
		if hErr := hook(ctx, a.id, b.id); hErr != nil {
			return transferred, hErr
		}
		if hErr := hook(ctx, b.id, a.id); hErr != nil {
			return transferred, hErr
		}
	}
	return transferred, nil
}

func toConfigBotMeta(in map[string]state.PortableBotMeta) map[string]config.PortableBotMeta {
	out := make(map[string]config.PortableBotMeta, len(in))
	for id, bm := range in {
		out[id] = config.PortableBotMeta{
			UpdatedAt: bm.UpdatedAt,
			UpdatedBy: bm.UpdatedBy,
			Deleted:   bm.Deleted,
		}
	}
	return out
}

func hashLedgerNode(ctx context.Context, n *ledgerNode, bots []string) (string, error) {
	h := sha256.New()
	// 1. Messages per bot ordered by (created_at, id) via ListMessages.
	for _, bid := range bots {
		msgs, err := n.store.ListMessages(bid, 5000)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "BOT_MSGS:%s:%d\n", bid, len(msgs))
		for _, m := range msgs {
			fmt.Fprintf(h, "%s|%s|%s|%s|%s\n", m.ID, m.CreatedAt, m.Role, m.OriginHost, m.Text)
		}
	}
	// 2. EventLog count + sorted event IDs.
	evs, err := n.bridge.Log().QueryAll(ctx, eventlog.HLC{}, 10000)
	if err != nil {
		return "", err
	}
	evIDs := make([]string, 0, len(evs))
	for _, ev := range evs {
		evIDs = append(evIDs, hex.EncodeToString(ev.ID[:])+"|"+ev.StreamID+"|"+ev.Kind)
	}
	slices.Sort(evIDs)
	fmt.Fprintf(h, "EVENTLOG:%d\n", len(evIDs))
	for _, line := range evIDs {
		h.Write([]byte(line))
		h.Write([]byte("\n"))
	}
	// 3. Portable bot IDs + deleted tombstones.
	botIDs := make([]string, 0, len(n.cfg.Bots))
	for _, b := range n.cfg.Bots {
		botIDs = append(botIDs, b.ID+":"+b.Name+":"+b.Model)
	}
	slices.Sort(botIDs)
	fmt.Fprintf(h, "BOTS:%s\n", strings.Join(botIDs, ","))
	meta, _ := n.store.LoadPortableMeta()
	tombKeys := make([]string, 0, len(meta.Bots))
	for id, bm := range meta.Bots {
		if bm.Deleted {
			tombKeys = append(tombKeys, id)
		}
	}
	slices.Sort(tombKeys)
	fmt.Fprintf(h, "TOMBSTONES:%s\n", strings.Join(tombKeys, ","))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RunLedgerConcurrentMutation tests Plane 2 across 3-4 nodes with concurrent
// messages (checking (created_at, id) timeline ordering invariant), task events,
// ripple posts, and portable config bot edits + deletion tombstones.
func RunLedgerConcurrentMutation(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	nodeCount := 3
	msgsPerNode := 15
	if cfg.Profile == ProfileStandard {
		nodeCount = 4
		msgsPerNode = 30
	} else if cfg.Profile == ProfileHeavy {
		nodeCount = 4
		msgsPerNode = 80
	}
	res := ScenarioResult{
		Name:      "ledger_concurrent_mutation",
		Plane:     PlaneClusterLedger,
		Topology:  TopologyFullMesh,
		NodeCount: nodeCount,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 201,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(128)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:        res.Seed,
		LatencyMin:  500 * time.Microsecond,
		LatencyMax:  2 * time.Millisecond,
		ReorderRate: 0.10,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ledger-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	baseBots := []config.BotConfig{
		{ID: "forge", Name: "Forge", Harness: "opencode", Model: "gpt-5"},
		{ID: "tempbot", Name: "TempBot", Harness: "opencode", Model: "gpt-5"},
	}
	nodes := make([]*ledgerNode, 0, nodeCount)
	for i := 0; i < nodeCount; i++ {
		id := fmt.Sprintf("ledger-node-%d", i+1)
		n, nErr := newLedgerNode(id, filepath.Join(baseDir, id), baseBots)
		if nErr != nil {
			for _, created := range nodes {
				created.close()
			}
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}
	defer func() {
		for _, n := range nodes {
			n.close()
		}
	}()

	// Initialize portable meta timestamps on all nodes cleanly before deleting tempbot.
	baseTS := time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat)
	for _, n := range nodes {
		meta, _ := n.store.LoadPortableMeta()
		if meta.Bots == nil {
			meta.Bots = make(map[string]state.PortableBotMeta)
		}
		for _, b := range baseBots {
			meta.Bots[b.ID] = state.PortableBotMeta{UpdatedAt: baseTS, UpdatedBy: "seed"}
		}
		_ = n.store.SavePortableMeta(meta)
	}

	// Node-1 deletes tempbot with explicit newer tombstone.
	delTS := time.Now().UTC().Add(-10 * time.Second).Format(state.FixedWidthUTCFormat)
	nodes[0].cfg.Bots = []config.BotConfig{nodes[0].cfg.Bots[0]}
	m0, _ := nodes[0].store.LoadPortableMeta()
	m0.Bots["tempbot"] = state.PortableBotMeta{UpdatedAt: delTS, UpdatedBy: nodes[0].id, Deleted: true}
	_ = nodes[0].store.SavePortableMeta(m0)

	// Write messages with intentionally interleaved timestamps (older remote timestamps
	// imported later) to assert (created_at, id) ordering invariant.
	var ops int64
	tBase := time.Now().UTC().Add(-1 * time.Hour)
	for idx, n := range nodes {
		for m := 0; m < msgsPerNode; m++ {
			ts := tBase.Add(time.Duration(m*nodeCount+idx) * time.Second).Format(state.FixedWidthUTCFormat)
			msg := state.ChatMessage{
				ID:         fmt.Sprintf("uid_%s_%03d", n.id, m),
				BotID:      "forge",
				Role:       "user",
				From:       n.id,
				Text:       fmt.Sprintf("ledger-msg from %s seq %d", n.id, m),
				OriginHost: n.id,
				CreatedAt:  ts,
			}
			if _, _, aErr := n.bridge.AppendAndRecordMessage(ctx, msg); aErr != nil {
				res.Error = fmt.Sprintf("append msg on %s: %v", n.id, aErr)
				break
			}
			ops++
		}
		// Record task lifecycle events in eventlog too.
		taskID := fmt.Sprintf("tsk_stress_%s", n.id)
		_, _ = n.store.CreateBotTask(state.BotTask{
			ID:     taskID,
			BotID:  "forge",
			Kind:   state.TaskKindWorker,
			Title:  "Stress task " + n.id,
			Prompt: "verify ledger sync",
			Status: state.TaskStatusRunning,
		})
		_, _, _ = n.bridge.AppendAndRecordTaskEvent(ctx, taskID, "forge", state.TaskEventStatus, map[string]any{"status": "running", "node": n.id})
		ops++
	}

	// Converge across full mesh.
	rounds := 0
	for r := 1; r <= cfg.MaxRounds; r++ {
		rounds = r
		roundDelta := 0
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				t0 := time.Now()
				tx, rErr := reconcileLedgerPair(ctx, nodes[i], nodes[j], chaos, 0, cfg.LedgerSyncHook)
				lat.Record(time.Since(t0))
				if rErr != nil && res.Error == "" {
					res.Error = rErr.Error()
				}
				roundDelta += tx
			}
		}
		if roundDelta == 0 && r >= 2 {
			break
		}
	}

	// Steady-state 2 extra rounds must transfer 0 items.
	steadyRounds := 2
	var steadyTransfers int64
	for sr := 0; sr < steadyRounds; sr++ {
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				t0 := time.Now()
				tx, _ := reconcileLedgerPair(ctx, nodes[i], nodes[j], chaos, 0, cfg.LedgerSyncHook)
				lat.Record(time.Since(t0))
				steadyTransfers += int64(tx)
			}
		}
	}

	hashes := make(map[string]string, len(nodes))
	orderingViolations := 0
	ghostBots := 0
	expectedTotalMsgs := nodeCount * msgsPerNode
	msgCountMismatches := 0
	for _, n := range nodes {
		h, hErr := hashLedgerNode(ctx, n, []string{"forge"})
		if hErr != nil && res.Error == "" {
			res.Error = hErr.Error()
		}
		hashes[n.id] = h

		msgs, _ := n.store.ListMessages("forge", expectedTotalMsgs+100)
		if len(msgs) != expectedTotalMsgs {
			msgCountMismatches++
		}
		for k := 1; k < len(msgs); k++ {
			if msgs[k].CreatedAt < msgs[k-1].CreatedAt {
				orderingViolations++
			}
		}
		for _, b := range n.cfg.Bots {
			if b.ID == "tempbot" {
				ghostBots++
			}
		}
	}

	ic.CheckStrongHashEquality("strong_ledger_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)
	ic.Check("zero_message_loss", msgCountMismatches == 0, "expected %d msgs on every node, mismatchedNodes=%d", expectedTotalMsgs, msgCountMismatches)
	ic.Check("cross_host_chronological_ordering", orderingViolations == 0, "created_at ordering inversions=%d", orderingViolations)
	ic.Check("zero_ghost_bot_resurrection", ghostBots == 0, "tempbot resurrected on %d nodes", ghostBots)

	for _, n := range nodes {
		n.close()
	}
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, 0, ops, hashes)
	return res
}

// RunLedgerPartitionCrashAndHeal partitions a 3-node cluster, injects a mid-flight
// stream abort + SQLite hard crash/reopen, then heals and verifies exact convergence.
func RunLedgerPartitionCrashAndHeal(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	res := ScenarioResult{
		Name:      "ledger_partition_crash_heal",
		Plane:     PlaneClusterLedger,
		Topology:  TopologyFullMesh,
		NodeCount: 3,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 202,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(64)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:             res.Seed,
		EnablePartitions: true,
		EnableHardKill:   true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-ledger-crash-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	bots := []config.BotConfig{{ID: "forge", Name: "Forge", Harness: "opencode", Model: "gpt-5"}}
	nodes := make([]*ledgerNode, 0, 3)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("crash-node-%d", i+1)
		n, nErr := newLedgerNode(id, filepath.Join(baseDir, id), bots)
		if nErr != nil {
			for _, created := range nodes {
				created.close()
			}
			res.Error = nErr.Error()
			return res
		}
		nodes = append(nodes, n)
	}
	defer func() {
		for _, n := range nodes {
			n.close()
		}
	}()

	// Partition node-3 and write independent event batches on all 3 nodes.
	chaos.IsolateNode(nodes[2].id)
	_, partErr := reconcileLedgerPair(ctx, nodes[0], nodes[2], chaos, 0, nil)
	partBlocked := partErr != nil

	t0 := time.Now().UTC().Add(-10 * time.Minute)
	var ops int64
	for idx, n := range nodes {
		for m := 0; m < 12; m++ {
			msg := state.ChatMessage{
				ID:         fmt.Sprintf("crash_%s_%02d", n.id, m),
				BotID:      "forge",
				Role:       "assistant",
				Text:       fmt.Sprintf("durable event %s/%d %s", n.id, m, strings.Repeat("payload-", 12)),
				OriginHost: n.id,
				CreatedAt:  t0.Add(time.Duration(m*3+idx) * time.Second).Format(state.FixedWidthUTCFormat),
			}
			_, _, _ = n.bridge.AppendAndRecordMessage(ctx, msg)
			ops++
		}
	}

	// Inject mid-flight stream abort between node-1 and node-2 after 256 bytes,
	// simulating sudden power cut mid-reconciliation, then hard-kill & restart node-2.
	_, abortErr := reconcileLedgerPair(ctx, nodes[0], nodes[1], chaos, 256, nil)
	abortObserved := abortErr != nil
	if restartErr := nodes[1].hardKillAndRestart(chaos); restartErr != nil {
		res.Error = fmt.Sprintf("restart node-2: %v", restartErr)
	}

	// Heal partition and converge cleanly.
	healStart := time.Now()
	chaos.HealAll()
	rounds := 0
	for r := 1; r <= cfg.MaxRounds; r++ {
		rounds = r
		delta := 0
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				ts := time.Now()
				tx, rErr := reconcileLedgerPair(ctx, nodes[i], nodes[j], chaos, 0, cfg.LedgerSyncHook)
				lat.Record(time.Since(ts))
				if rErr != nil && res.Error == "" {
					res.Error = rErr.Error()
				}
				delta += tx
			}
		}
		if delta == 0 && r >= 2 {
			break
		}
	}
	recoveryMs := round3(float64(time.Since(healStart)) / float64(time.Millisecond))

	steadyRounds := 2
	var steadyTransfers int64
	for sr := 0; sr < steadyRounds; sr++ {
		for i := 0; i < len(nodes); i++ {
			for j := i + 1; j < len(nodes); j++ {
				tx, _ := reconcileLedgerPair(ctx, nodes[i], nodes[j], chaos, 0, cfg.LedgerSyncHook)
				steadyTransfers += int64(tx)
			}
		}
	}

	hashes := make(map[string]string, len(nodes))
	missing := 0
	for _, n := range nodes {
		h, _ := hashLedgerNode(ctx, n, []string{"forge"})
		hashes[n.id] = h
		msgs, _ := n.store.ListMessages("forge", 200)
		if len(msgs) != 36 {
			missing++
		}
	}

	ic.Check("partition_blocked_isolated_node", partBlocked, "partErr=%v", partErr)
	ic.Check("mid_flight_stream_abort_injected", abortObserved && chaos.Stats().StreamAborts >= 1, "abortErr=%v streamAborts=%d", abortErr, chaos.Stats().StreamAborts)
	ic.CheckStrongHashEquality("strong_ledger_hash_equality", hashes)
	ic.CheckBoundedConvergence(rounds, cfg.MaxRounds, steadyRounds, steadyTransfers)
	ic.Check("zero_data_loss_after_crash_and_heal", missing == 0, "nodesWithMissingMessages=%d (want 0)", missing)

	for _, n := range nodes {
		n.close()
	}
	finalizeScenario(&res, sampler, lat, chaos, ic, rounds, steadyRounds, steadyTransfers, recoveryMs, ops, hashes)
	return res
}

// RunLedgerHeterogeneousCompacted exercises the global iron rule: an old
// uncompacted peer holding hundreds of superseded durable.lease events syncing
// against a new compacted peer with suppression table over real pebble-kit/mesh
// across 5 consecutive bidirectional rounds.
func RunLedgerHeterogeneousCompacted(ctx context.Context, cfg SuiteConfig) ScenarioResult {
	numTasks := 10
	leasesPerTask := 35
	if cfg.Profile == ProfileStandard {
		numTasks = 16
		leasesPerTask = 60
	} else if cfg.Profile == ProfileHeavy {
		numTasks = 24
		leasesPerTask = 80
	}
	res := ScenarioResult{
		Name:      "ledger_heterogeneous_compacted",
		Plane:     PlaneClusterLedger,
		Topology:  TopologyFullMesh,
		NodeCount: 2,
		Profile:   cfg.Profile,
		Seed:      cfg.Seed + 203,
	}
	sampler := StartResourceSampler()
	lat := NewLatencyTracker(32)
	ic := NewInvariantChecker()
	chaos := NewChaosController(ChaosConfig{
		Seed:              res.Seed,
		EnableHeteroPeers: true,
	})

	baseDir, err := os.MkdirTemp("", "pebble-syncstress-mesh-hetero-*")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer os.RemoveAll(baseDir)

	idOld, err := mesh.GenerateIdentity()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	idNew, err := mesh.GenerateIdentity()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	nodeOld, err := mesh.NewNode(mesh.NodeConfig{Identity: idOld, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer nodeOld.Close()
	nodeNew, err := mesh.NewNode(mesh.NodeConfig{Identity: idNew, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer nodeNew.Close()
	nodeOld.AddPeer(nodeNew.PeerID(), nodeNew.LocalAddr().String())
	nodeNew.AddPeer(nodeOld.PeerID(), nodeOld.LocalAddr().String())

	baseTime := time.Now().UTC().Add(-2 * time.Hour)
	var clkMu sync.Mutex
	cur := baseTime
	oldClock := func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		cur = cur.Add(2 * time.Millisecond)
		return cur
	}
	logOld, err := eventlog.Open(filepath.Join(baseDir, "old.db"), idOld.PrivateKey, eventlog.WithClockNowFunc(oldClock))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer logOld.Close()
	logNew, err := eventlog.Open(filepath.Join(baseDir, "new.db"), idNew.PrivateKey)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer logNew.Close()

	// Seed live messages + superseded durable.lease history on Old node.
	const liveMsgs = 30
	msgInputs := make([]eventlog.LocalEventInput, liveMsgs)
	for i := 0; i < liveMsgs; i++ {
		msgInputs[i] = eventlog.LocalEventInput{
			StreamID: "msg:forge",
			Kind:     state.EventKindMsgAppended,
			Payload:  []byte(fmt.Sprintf(`{"seq":%d,"text":"shared-history"}`, i)),
		}
	}
	if _, err := logOld.AppendLocalBatch(ctx, msgInputs); err != nil {
		res.Error = err.Error()
		return res
	}

	totalLeases := numTasks * leasesPerTask
	suppressedExpected := totalLeases - numTasks
	leaseInputs := make([]eventlog.LocalEventInput, 0, totalLeases)
	for tIdx := 0; tIdx < numTasks; tIdx++ {
		tid := fmt.Sprintf("task-%02d", tIdx)
		for hb := 0; hb < leasesPerTask-1; hb++ {
			ts := baseTime.Add(time.Duration(hb) * time.Second).UTC()
			p, _ := json.Marshal(map[string]any{
				"lease": map[string]any{
					"taskId":     tid,
					"ownerPeer":  "peer-old",
					"epoch":      1,
					"acquiredAt": ts.Add(-time.Minute).Format(time.RFC3339Nano),
					"expiresAt":  ts.Add(30 * time.Second).Format(time.RFC3339Nano),
					"active":     true,
				},
				"updatedAt": ts.Format(time.RFC3339Nano),
			})
			leaseInputs = append(leaseInputs, eventlog.LocalEventInput{
				StreamID: "task:" + tid,
				Kind:     eventlog.DurableLeaseEventKind,
				Payload:  p,
			})
		}
		tsFinal := baseTime.Add(time.Duration(leasesPerTask) * time.Second).UTC()
		pFinal, _ := json.Marshal(map[string]any{
			"lease": map[string]any{
				"taskId":     tid,
				"ownerPeer":  "peer-old",
				"epoch":      2,
				"acquiredAt": tsFinal.Add(-time.Minute).Format(time.RFC3339Nano),
				"expiresAt":  tsFinal.Add(30 * time.Second).Format(time.RFC3339Nano),
				"active":     false,
			},
			"updatedAt": tsFinal.Format(time.RFC3339Nano),
		})
		leaseInputs = append(leaseInputs, eventlog.LocalEventInput{
			StreamID: "task:" + tid,
			Kind:     eventlog.DurableLeaseEventKind,
			Payload:  pFinal,
		})
	}
	if _, err := logOld.AppendLocalBatch(ctx, leaseInputs); err != nil {
		res.Error = err.Error()
		return res
	}

	syncOld, err := eventlog.NewMeshSync(nodeOld, logOld)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer syncOld.Close()
	syncNew, err := eventlog.NewMeshSync(nodeNew, logNew)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer syncNew.Close()

	// Round 1: Initial sync against Old uncompacted peer pre-filters superseded leases
	// in-flight (suppressedExpected suppressed, only liveMsgs + numTasks winning leases ingested).
	tStart := time.Now()
	stInit, err := syncNew.SyncEventLog(ctx, nodeOld.PeerID())
	lat.Record(time.Since(tStart))
	if err != nil {
		res.Error = err.Error()
		syncOld.Close()
		syncNew.Close()
		_ = nodeOld.Close()
		_ = nodeNew.Close()
		_ = logOld.Close()
		_ = logNew.Close()
		finalizeScenario(&res, sampler, lat, chaos, ic, 1, 0, 0, 0, int64(liveMsgs+totalLeases), nil)
		return res
	}
	// Run compaction maintenance pass as well to verify idempotency on already-clean state.
	compactRep, err := logNew.CompactDurableLeases(ctx, eventlog.CompactDurableLeasesOptions{
		MinAge: 1 * time.Second,
	})
	if err != nil {
		res.Error = err.Error()
	}

	// Rounds 2..5 (4 consecutive bidirectional rounds): strict zero-transfer, zero-suppression,
	// O(1) rounds convergence between old uncompacted and new compacted peers.
	steadyRounds := 4
	var steadyTransfers int64
	var steadySuppressed int
	maxSteadyProtoRounds := 0
	for r := 2; r <= 5; r++ {
		tR := time.Now()
		var st eventlog.ReconcileStats
		var rErr error
		if r%2 == 0 {
			st, rErr = syncNew.SyncEventLog(ctx, nodeOld.PeerID())
		} else {
			st, rErr = syncOld.SyncEventLog(ctx, nodeNew.PeerID())
		}
		lat.Record(time.Since(tR))
		if rErr != nil && res.Error == "" {
			res.Error = rErr.Error()
		}
		steadyTransfers += int64(st.Received + st.WireReceived)
		steadySuppressed += st.Suppressed
		if st.Rounds > maxSteadyProtoRounds {
			maxSteadyProtoRounds = st.Rounds
		}
	}

	cntNew, _ := logNew.CountEvents(ctx)
	supCount := logNew.PeerSuppressedCount(ctx, [32]byte(nodeOld.PeerID()))
	ic.Check("round1_prefilter_and_compaction",
		stInit.WireReceived == liveMsgs+totalLeases && stInit.Received == liveMsgs+numTasks && stInit.Suppressed == suppressedExpected && compactRep.EventsDeleted == 0,
		"wireReceived=%d received=%d suppressed=%d (want %d) compactDeleted=%d",
		stInit.WireReceived, stInit.Received, stInit.Suppressed, suppressedExpected, compactRep.EventsDeleted)
	ic.Check("zero_superseded_lease_resurrection", cntNew == int64(liveMsgs+numTasks) && supCount == suppressedExpected,
		"logNewCount=%d (want %d) suppressedCached=%d (want %d)", cntNew, liveMsgs+numTasks, supCount, suppressedExpected)
	ic.CheckBoundedConvergence(1, cfg.MaxRounds, steadyRounds, steadyTransfers)
	ic.Check("steady_state_zero_resuppression_and_o1_rounds", steadySuppressed == 0 && maxSteadyProtoRounds <= 2,
		"steadySuppressed=%d maxProtoRounds=%d", steadySuppressed, maxSteadyProtoRounds)

	hashes := map[string]string{
		"old-uncompacted": fmt.Sprintf("events=%d", liveMsgs+totalLeases),
		"new-compacted":   fmt.Sprintf("events=%d,suppressed=%d", cntNew, supCount),
	}
	res.Notes = append(res.Notes, "Real pebble-kit/mesh loopback Negentropy sync between uncompacted legacy peer and compacted suppression-aware peer")
	syncOld.Close()
	syncNew.Close()
	_ = nodeOld.Close()
	_ = nodeNew.Close()
	_ = logOld.Close()
	_ = logNew.Close()
	finalizeScenario(&res, sampler, lat, chaos, ic, 1, steadyRounds, steadyTransfers, 0, int64(liveMsgs+totalLeases), hashes)
	return res
}
