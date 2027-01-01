package stress

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubMultiBotLaneScopedTokensTasksAndShutdownChaos(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stress test in -short mode")
	}
	heavy, botCount, turnWorkers, tokenWorkers, taskWorkers, cycleWorkers, steadyDur, chaosTail := isHeavy(), 8, 8, 8, 6, 4, 1500*time.Millisecond, 250*time.Millisecond
	if heavy {
		botCount, turnWorkers, tokenWorkers, taskWorkers, cycleWorkers, steadyDur, chaosTail = 18, 18, 16, 12, 8, 3500*time.Millisecond, 400*time.Millisecond
	}
	baseGoroutines, memBefore, tmp := goroutineBaseline(), readMemSnap(), t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(sharedDir, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "state", "messages"))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	bots, botIDs := make([]config.BotConfig, 0, botCount), make([]string, 0, botCount)
	for i := range botCount {
		id := fmt.Sprintf("chaos-bot-%02d", i+1)
		wsDir := filepath.Join(tmp, "workspaces", id)
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		bots, botIDs = append(bots, config.BotConfig{ID: id, Name: fmt.Sprintf("Chaos Bot %02d", i+1), Workspace: wsDir, Harness: "stress-mock"}), append(botIDs, id)
	}
	var h *hub.Hub
	var cycleRejects, cycleUnexpectedOK atomic.Int64
	cycleRejectedCh := make(chan struct{}, 1)
	notifyCycleRejected := func() {
		select {
		case cycleRejectedCh <- struct{}{}:
		default:
		}
	}
	var cycleRejectLat = newLatencyRecorder(500)
	mockH := &stressMockHarness{
		kind: "stress-mock", baseDelay: 2 * time.Millisecond, jitter: 4 * time.Millisecond, chunks: 3, tools: []string{"bash", "read_file"},
		onTurn: func(ctx context.Context, opts harness.RunOptions) (string, error) {
			const marker = "[CYCLE_BACK:"
			if idx := strings.Index(opts.Prompt, marker); idx >= 0 {
				rest := opts.Prompt[idx+len(marker):]
				if end := strings.IndexByte(rest, ']'); end > 0 {
					target, t0 := rest[:end], time.Now()
					_, cerr := h.MessageBot(ctx, opts.Bot.ID, target, "cycle rebound", 0)
					if dur := time.Since(t0); cerr != nil && strings.Contains(cerr.Error(), "cycle detected") {
						cycleRejects.Add(1)
						notifyCycleRejected()
						cycleRejectLat.Record(dur)
						return "cycle-rejected-cleanly", nil
					}
					if cerr == nil {
						cycleUnexpectedOK.Add(1)
						return "unexpected-cycle-ok", nil
					}
					return "cycle-aborted-on-close", nil
				}
			}
			return "", nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(mockH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: sharedDir, StateFile: filepath.Join(tmp, "state", "hub.db"), MessagesDir: filepath.Join(tmp, "state", "messages"), Bots: bots}
	h = hub.New(cfg, store, msgStore, reg)
	subID, subCh := h.Subscribe()
	var subEvents atomic.Int64
	subDone := make(chan struct{})
	go func() {
		defer close(subDone)
		for range subCh {
			subEvents.Add(1)
		}
	}()
	var closing atomic.Bool
	var turnLat = newLatencyRecorder(2000)
	var tokenOps, tokenBadClaims, turnsOK, turnsAsyncOK, turnsErrPre, turnsErrClose, botMsgOK, tasksSpawned, tasksSent, tasksCancelled, taskErrPre atomic.Int64
	var unexpectedMu sync.Mutex
	var unexpectedErrs []string
	recordUnexpected := func(where string, err error) {
		if err == nil {
			return
		}
		if closing.Load() || errors.Is(err, hub.ErrHubClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			turnsErrClose.Add(1)
			return
		}
		unexpectedMu.Lock()
		if len(unexpectedErrs) < 12 {
			unexpectedErrs = append(unexpectedErrs, fmt.Sprintf("%s: %v", where, err))
		}
		unexpectedMu.Unlock()
	}
	stormCtx, cancelStorm := context.WithCancel(context.Background())
	defer cancelStorm()
	var wg sync.WaitGroup
	stormStart := time.Now()
	for w := range turnWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(worker+1)*1009, uint64(worker+5)*4999))
			for iter := 0; stormCtx.Err() == nil; iter++ {
				botID := botIDs[(worker+iter)%len(botIDs)]
				if iter%4 == 0 {
					if _, err := h.SendAsync(botID, fmt.Sprintf("async turn w=%d i=%d", worker, iter), hub.SendOptions{Source: "stress"}); err == nil {
						turnsAsyncOK.Add(1)
					} else if !errors.Is(err, hub.ErrBotQueueFull) && !errors.Is(err, hub.ErrHubClosed) {
						if !closing.Load() {
							turnsErrPre.Add(1)
							recordUnexpected("SendAsync", err)
						}
					}
					continue
				}
				tctx, tcancel := context.WithTimeout(stormCtx, 4*time.Second)
				t0 := time.Now()
				res, err := h.Send(tctx, botID, fmt.Sprintf("sync turn w=%d i=%d", worker, iter), hub.SendOptions{Source: "stress"})
				dur := time.Since(t0)
				tcancel()
				if err != nil {
					if !closing.Load() && !errors.Is(err, hub.ErrHubClosed) && !errors.Is(err, context.Canceled) {
						turnsErrPre.Add(1)
						recordUnexpected("Send", err)
					}
				} else if res != nil {
					turnsOK.Add(1)
					turnLat.Record(dur)
				}
				if rng.IntN(8) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}(w)
	}
	for w := range cycleWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iter := 0; stormCtx.Err() == nil; iter++ {
				fromBot, toBot := botIDs[(worker*2)%len(botIDs)], botIDs[(worker*2+1)%len(botIDs)]
				tctx, tcancel := context.WithTimeout(stormCtx, 8*time.Second)
				if iter%2 == 0 {
					prompt := fmt.Sprintf("check cycle [CYCLE_BACK:%s] iter=%d", fromBot, iter)
					if _, err := h.MessageBot(tctx, fromBot, toBot, prompt, 0); err != nil && !strings.Contains(err.Error(), "cycle detected") {
						recordUnexpected("MessageBot(cycle)", err)
					}
				} else {
					if _, err := h.MessageBot(tctx, fromBot, toBot, fmt.Sprintf("collab ping %d", iter), 0); err != nil {
						if !strings.Contains(err.Error(), "cycle detected") {
							recordUnexpected("MessageBot(normal)", err)
						} else {
							cycleRejects.Add(1)
							notifyCycleRejected()
						}
					} else {
						botMsgOK.Add(1)
					}
				}
				tcancel()
			}
		}(w)
	}
	for w := range taskWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(worker+31)*8191, uint64(worker+7)*27449))
			for iter := 0; stormCtx.Err() == nil; iter++ {
				botID := botIDs[(worker+iter)%len(botIDs)]
				task, err := h.SpawnTask(stormCtx, hub.TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, Title: fmt.Sprintf("ChaosTask w%d-%d", worker, iter), Prompt: fmt.Sprintf("execute worker task %d-%d", worker, iter), Delivery: state.TaskDeliverySilent})
				if err != nil {
					if !closing.Load() && !errors.Is(err, hub.ErrHubClosed) {
						taskErrPre.Add(1)
						recordUnexpected("SpawnTask", err)
					}
					continue
				}
				tasksSpawned.Add(1)
				if iter%2 == 1 {
					if _, serr := h.SendToTask(stormCtx, task.ID, "follow-up ordered"); serr == nil {
						tasksSent.Add(1)
					}
					if _, cerr := h.CancelTask(task.ID); cerr == nil {
						tasksCancelled.Add(1)
					}
					continue
				}
				sendDelay, cancelDelay := time.Duration(rng.IntN(2))*time.Millisecond, time.Duration(2+rng.IntN(6))*time.Millisecond
				if iter%4 == 0 {
					sendDelay, cancelDelay = 0, 0
				}
				var raceWG sync.WaitGroup
				raceWG.Add(2)
				go func(tid string, d time.Duration) {
					defer raceWG.Done()
					if d > 0 {
						time.Sleep(d)
					}
					if _, serr := h.SendToTask(stormCtx, tid, "follow-up race"); serr == nil {
						tasksSent.Add(1)
					}
				}(task.ID, sendDelay)
				go func(tid string, d time.Duration) {
					defer raceWG.Done()
					if d > 0 {
						time.Sleep(d)
					}
					if _, cerr := h.CancelTask(tid); cerr == nil {
						tasksCancelled.Add(1)
					}
				}(task.ID, cancelDelay)
				raceWG.Wait()
			}
		}(w)
	}
	for w := range tokenWorkers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for iter := 0; stormCtx.Err() == nil; iter++ {
				botID, ttl := botIDs[(worker+iter)%len(botIDs)], 5*time.Minute
				zzSet(iter%16 == 0, &ttl, -time.Millisecond)
				tok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: botID, TaskID: fmt.Sprintf("tsk_%d_%d", worker, iter), Role: "", ExpiresAt: time.Now().Add(ttl)})
				tokenOps.Add(1)
				claims, ok := h.LookupScopedToken(tok)
				tokenOps.Add(1)
				if ttl > 0 {
					if !ok || claims.BotID != botID {
						tokenBadClaims.Add(1)
					}
				} else if ok {
					tokenBadClaims.Add(1)
				}
				h.RevokeScopedToken(tok)
				tokenOps.Add(1)
				if _, stillOK := h.LookupScopedToken(tok); stillOK {
					tokenBadClaims.Add(1)
				}
				tokenOps.Add(1)
				if iter%10 == 0 {
					btok := h.GetOrIssueBotToken(botID)
					if c, ok := h.LookupScopedToken(btok); ok && c.BotID != botID {
						tokenBadClaims.Add(1)
					}
					tokenOps.Add(2)
				}
				if iter%250 == 0 {
					_ = h.RotateBotToken(botID)
					tokenOps.Add(1)
				}
			}
		}(w)
	}
	time.Sleep(steadyDur)
	// Under -race on contended CI runners, SQLite writer contention from tokenWorkers
	// can delay the first AB-BA cycle turn slightly past steadyDur; give cycleWorkers
	// a bounded grace window so cycle rejection is exercised before Hub.Close().
	if cycleRejects.Load() == 0 {
		select {
		case <-cycleRejectedCh:
		case <-time.After(4 * time.Second):
		}
	}
	steadyElapsed, steadyTurns, steadyTokens := time.Since(stormStart), turnsOK.Load()+turnsAsyncOK.Load(), tokenOps.Load()
	time.Sleep(chaosTail)
	closing.Store(true)
	closeStart, closeDone := time.Now(), make(chan struct{})
	go func() {
		h.Close()
		close(closeDone)
	}()
	time.Sleep(80 * time.Millisecond)
	cancelStorm()
	var closeDur time.Duration
	select {
	case <-closeDone:
		closeDur = time.Since(closeStart)
	case <-time.After(10 * time.Second):
		t.Fatal("Hub.Close() deadlocked / exceeded 10s under active load!")
	}
	workersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(workersDone)
	}()
	select {
	case <-workersDone:
	case <-time.After(8 * time.Second):
		t.Fatal("storm workers did not unblock after Hub.Close()")
	}
	h.Unsubscribe(subID)
	<-subDone
	finalGoroutines, goroutineDelta := waitGoroutinesSettle(baseGoroutines, 6, 3*time.Second)
	memAfter := readMemSnap()
	t.Logf("[Hub Chaos Stress] heavy=%v bots=%d steady=%s", heavy, botCount, steadyElapsed.Round(time.Millisecond))
	t.Logf("  Turns: syncOK=%d asyncOK=%d botMsgOK=%d (%.1f turns/s) mockCompleted=%d mockCancelled=%d | syncTurnLat: %s", turnsOK.Load(), turnsAsyncOK.Load(), botMsgOK.Load(), float64(steadyTurns)/steadyElapsed.Seconds(), mockH.completed.Load(), mockH.cancelled.Load(), turnLat.Summary())
	t.Logf("  Cycles: rejected=%d unexpectedOK=%d rejectLat: %s", cycleRejects.Load(), cycleUnexpectedOK.Load(), cycleRejectLat.Summary())
	t.Logf("  Tasks: spawned=%d followUpsSent=%d cancelled=%d | ScopedTokens: %d ops (%.0f ops/s) badClaims=%d | SSE events=%d", tasksSpawned.Load(), tasksSent.Load(), tasksCancelled.Load(), tokenOps.Load(), float64(steadyTokens)/steadyElapsed.Seconds(), tokenBadClaims.Load(), subEvents.Load())
	t.Logf("  Shutdown-Under-Load: Hub.Close()=%s | preCloseErrs(turns=%d,tasks=%d) closeErrs=%d | goroutines: base=%d final=%d delta=%+d | heap=%s->%s (totalAlloc +%s)", closeDur.Round(time.Millisecond), turnsErrPre.Load(), taskErrPre.Load(), turnsErrClose.Load(), baseGoroutines, finalGoroutines, goroutineDelta, formatMB(memBefore.HeapAlloc), formatMB(memAfter.HeapAlloc), formatMB(memAfter.TotalAlloc-memBefore.TotalAlloc))
	if cycleUnexpectedOK.Load() > 0 {
		t.Errorf("AB-BA cycle was NOT rejected %d times", cycleUnexpectedOK.Load())
	}
	tbErrIf(t, cycleRejects.Load() == 0, "expected AB-BA cycles to be triggered and rejected, got 0")
	if tokenBadClaims.Load() > 0 {
		t.Errorf("scoped token claim/revocation violation count = %d, want 0", tokenBadClaims.Load())
	}
	if len(unexpectedErrs) > 0 {
		t.Errorf("unexpected pre-close errors: %s", strings.Join(unexpectedErrs, " | "))
	}
	tbErrIf(t, closeDur >= 5*time.Second, "Hub.Close() under load took %s (>= 5s)", closeDur)
	tbErrIf(t, goroutineDelta > 10, "goroutine leak suspected after Hub.Close(): base=%d final=%d delta=%+d", baseGoroutines, finalGoroutines, goroutineDelta)
}
