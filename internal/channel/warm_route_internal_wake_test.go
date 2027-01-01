package channel

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type warmWakeChannelHarness struct {
	kind   string
	host   string
	reply  string
	hits   atomic.Int32
	doneCh chan string
}

func (r *warmWakeChannelHarness) Kind() string  { return r.kind }
func (r *warmWakeChannelHarness) Label() string { return r.kind }
func (r *warmWakeChannelHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	r.hits.Add(1)
	if r.doneCh != nil {
		select {
		case r.doneCh <- opts.Prompt:
		default:
		}
	}
	sid := opts.SessionID
	if sid == "" {
		sid = "rt-" + r.host + "-1"
	}
	reply := r.reply
	if reply == "" {
		reply = "reply from " + r.host
	}
	return &harness.TurnResult{
		BotID:      opts.Bot.ID,
		SessionID:  sid,
		Text:       reply,
		DurationMs: 5,
		Usage: harness.Usage{
			InputTokens:     25000,
			OutputTokens:    120,
			CacheReadTokens: 20000,
		},
	}, nil
}
func (r *warmWakeChannelHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (r *warmWakeChannelHarness) Close()                                   {}

func waitWarmWakeHits(t *testing.T, ch <-chan string, count int, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for i := 0; i < count; i++ {
		select {
		case <-ch:
		case <-timer.C:
			t.Fatalf("timed out waiting for warm wake hit %d/%d", i+1, count)
		}
	}
}

func TestInternalWarmWakeRoutesSyncAndAsyncToWarmHostWithoutLocalExec(t *testing.T) {
	t.Parallel()

	harA := &warmWakeChannelHarness{kind: "agy", host: "host-a", reply: "warm-host-diagnosis: still compiling", doneCh: make(chan string, 16)}
	harB := &warmWakeChannelHarness{kind: "agy", host: "host-b", reply: "local-fallback-reply", doneCh: make(chan string, 16)}

	rawA := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, harA)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, _ := setupLiveSyncNode(t, "host-b", rawB, harB)

	// Warm the session on Host A first, then sync the session metadata to Host B.
	if _, err := hubA.Send(context.Background(), "pebble", "initial user turn on host A", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("initial turn on host A: %v", err)
	}
	waitWarmWakeHits(t, harA.doneCh, 1, 3*time.Second)

	expSess, _, err := hubA.Store().ExportSessionsSince("", 100)
	tbMust(t, err)
	_, err = hubB.Store().ImportSessions(expSess)
	tbMust(t, err)
	hubB.RecordBotExecutionHost("pebble", hubA.HostID(), state.BotHostAffinitySourceTurn)

	// 1. Sync internal wakeup (task:stall) on Host B must route to warm Host A without local execution.
	stageRef := &state.StageRef{ID: "task:tsk_1", Kind: "task", Title: "Build Task", TaskID: "tsk_1"}
	res, err := hubB.Send(context.Background(), "pebble", "[Task Stall Self-Check] check tsk_1", hub.SendOptions{
		Source: "task:stall:tsk_1",
		Stage:  stageRef,
	})
	tbMust(t, err)
	waitWarmWakeHits(t, harA.doneCh, 1, 3*time.Second)
	tbFailIf(t, res == nil || !strings.Contains(res.Text, "warm-host-diagnosis"), "expected diagnosis from warm host A, got %+v", res)
	tbFailIf(t, harB.hits.Load() != 0, "expected 0 local runs on Host B while warm host A is online, got %d", harB.hits.Load())
	tbFailIf(t, harA.hits.Load() != 2, "expected 2 runs on warm host A, got %d", harA.hits.Load())

	// Verify Host A persisted the forwarded wakeup as role="internal" with original source (hidden from user chat).
	msgsA, err := hubA.Store().ListMessages("pebble", 20)
	tbMust(t, err)
	for _, m := range msgsA {
		if m.Role == "user" && strings.Contains(m.Text, "[Task Stall Self-Check]") {
			t.Fatalf("forwarded internal wakeup leaked as role=user: %+v", m)
		}
	}
	var internalCount int
	tbMust(t, hubA.Store().DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE bot_id = 'pebble' AND role = 'internal' AND sender = 'task:stall:tsk_1'`).Scan(&internalCount))
	tbFailIf(t, internalCount != 1, "expected 1 role=internal message with sender=task:stall:tsk_1 on Host A, got %d", internalCount)

	// 2. Async internal wakeups (ripple:*, system:wait_escalation, routine:*) on Host B must route to Host A.
	for _, tc := range []struct {
		src    string
		prompt string
	}{
		{src: "ripple:rip_42", prompt: "[Ripple Digest] worker finished"},
		{src: "system:wait_escalation", prompt: "[Pending User Interaction Escalation]"},
		{src: "routine:ci-watch", prompt: "[Routine notification: ci-watch] all green"},
	} {
		receipt, sendErr := hubB.SendAsyncWithReceipt("pebble", tc.prompt, hub.SendOptions{Source: tc.src, TaskID: "tsk_42"})
		tbMust(t, sendErr)
		tbFailIf(t, receipt.ClientMsgID == "", "expected async warm-routed wakeup to carry clientMsgId for %s", tc.src)
	}
	waitWarmWakeHits(t, harA.doneCh, 3, 3*time.Second)
	tbFailIf(t, harA.hits.Load() != 5, "expected 5 total runs on warm host A, got %d", harA.hits.Load())
	tbFailIf(t, harB.hits.Load() != 0, "expected 0 local runs on Host B after async internal wakes, got %d", harB.hits.Load())

	// Verify Host A incurred ZERO cross_host_superseded rotations while serving all routed wakes.
	var xhostCount int
	tbMust(t, hubA.Store().DB().QueryRow(`SELECT COUNT(*) FROM context_rotations WHERE bot_id = 'pebble' AND reason = 'cross_host_superseded'`).Scan(&xhostCount))
	tbFailIf(t, xhostCount != 0, "expected 0 cross_host_superseded rotations on warm host A, got %d", xhostCount)

	// 3. SkipWarmRoute=true must stay local even when Host A is online.
	localRes, err := hubB.Send(context.Background(), "pebble", "[Secret Request Resolved] local 0600 file", hub.SendOptions{
		Source:        "system:secret",
		SkipWarmRoute: true,
	})
	tbMust(t, err)
	waitWarmWakeHits(t, harB.doneCh, 1, 3*time.Second)
	tbFailIf(t, localRes == nil || localRes.Text != "local-fallback-reply", "expected local run with SkipWarmRoute=true, got %+v", localRes)
	tbFailIf(t, harB.hits.Load() != 1, "expected 1 local run on Host B after SkipWarmRoute=true, got %d", harB.hits.Load())

	// 4. When warm Host A becomes unreachable, internal wake falls back cleanly to local execution on Host B.
	tsA.Close()
	hubB.RecordBotExecutionHost("pebble", hubA.HostID(), state.BotHostAffinitySourceTurn)
	fallbackRes, err := hubB.Send(context.Background(), "pebble", "[Task Stall Self-Check] fallback when A offline", hub.SendOptions{
		Source: "task:stall:tsk_offline",
	})
	tbMust(t, err)
	waitWarmWakeHits(t, harB.doneCh, 1, 3*time.Second)
	tbFailIf(t, fallbackRes == nil || fallbackRes.Text != "local-fallback-reply", "expected local fallback when warm host A unreachable, got %+v", fallbackRes)
	tbFailIf(t, harB.hits.Load() != 2, "expected 2 local runs on Host B after offline fallback, got %d", harB.hits.Load())
}

func TestInternalWarmWakeConcurrentRoutingRaceFree(t *testing.T) {
	t.Parallel()

	const n = 6
	harA := &warmWakeChannelHarness{kind: "agy", host: "host-a", reply: "ok-a", doneCh: make(chan string, 32)}
	harB := &warmWakeChannelHarness{kind: "agy", host: "host-b", reply: "ok-b", doneCh: make(chan string, 32)}

	rawA := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, harA)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, _ := setupLiveSyncNode(t, "host-b", rawB, harB)
	hubB.RecordBotExecutionHost("pebble", hubA.HostID(), state.BotHostAffinitySourceTurn)

	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_, sendErr := hubB.Send(context.Background(), "pebble", "concurrent sync stall wake", hub.SendOptions{Source: "task:stall:tsk_race"})
				if sendErr != nil {
					errCh <- sendErr
				}
			} else {
				_, sendErr := hubB.SendAsync("pebble", "concurrent async ripple wake", hub.SendOptions{Source: "ripple:rip_race"})
				if sendErr != nil {
					errCh <- sendErr
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for sendErr := range errCh {
		t.Fatalf("unexpected concurrent warm wake error: %v", sendErr)
	}
	waitWarmWakeHits(t, harA.doneCh, n, 5*time.Second)
	tbFailIf(t, harA.hits.Load() != n, "expected %d runs on warm host A, got %d", n, harA.hits.Load())
	tbFailIf(t, harB.hits.Load() != 0, "expected 0 local runs on Host B, got %d", harB.hits.Load())

	// Ensure a non-peer scoped token cannot spoof X-Pebble-Forwarded + internalWakeup.
	scopedTok := hubA.IssueScopedToken(hub.ScopedTokenClaims{BotID: "pebble"})
	req, err := http.NewRequest(http.MethodPost, tsA.URL+"/api/bots/pebble/message", strings.NewReader(`{"message":"hello","source":"task:spoof","internalWakeup":true,"async":true}`))
	tbMust(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+scopedTok)
	req.Header.Set(headerPeerForwarded, "1")
	resp, err := http.DefaultClient.Do(req)
	tbMust(t, err)
	_ = resp.Body.Close()
	tbFailIf(t, resp.StatusCode == http.StatusInternalServerError, "unexpected 500 on spoofed scoped request")
}
