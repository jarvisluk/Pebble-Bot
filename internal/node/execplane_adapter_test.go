package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/protocol"
	"context"
	"encoding/json"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type adapterTestHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *adapterTestHarness) Kind() string                             { return h.kind }
func (h *adapterTestHarness) Label() string                            { return h.kind }
func (h *adapterTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *adapterTestHarness) Close()                                   {}
func (h *adapterTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return h.fn(ctx, opts)
}
func TestNodePriorityMetricsHelloHeartbeatAndRemoteExecutor(t *testing.T) {
	t.Parallel()
	reg, mux := NewRegistry(nil), http.NewServeMux()
	mux.HandleFunc("GET /api/nodes/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	})
	mux.HandleFunc("POST /api/nodes/disconnect", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	var onBattery atomic.Bool
	onBattery.Store(true)
	hReg := harness.NewRegistry()
	hReg.Register(&adapterTestHarness{
		kind: "codex",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			tbIf(opts.OnText != nil, func() { opts.OnText("adapter-chunk ") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "remote-sess-1", Text: "adapter-done:" + opts.Prompt}, nil
		},
	})
	agent := NewAgent(AgentOptions{NodeID: "studio-primary", Name: "Mac Studio", PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 110, OnBatteryFunc: func() bool { return onBattery.Load() }, BaseURL: srv.URL, Permissions: []string{PermAgent, PermExec, PermFiles, PermDesktop}, HarnessRegistry: hReg, Enabled: true})
	defer agent.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if info, ok := reg.Get("studio-primary"); ok && info.Connected && info.Transport == "ws" {
			break
		}
		tbFailNowIf(t, time.Now().After(deadline), "timed out waiting for studio-primary WS connect")
		time.Sleep(15 * time.Millisecond)
	}
	info, ok := reg.Get("studio-primary")
	tbFailNowIf(t, !ok, "expected studio-primary in registry")
	tbFailIf(t, info.PriorityTier != protocol.PeerPriorityPrimary || info.PriorityWeight != 110 || !info.OnBattery || !info.HarnessesProbed, "unexpected hello priority/metrics: %+v", info)
	tbLazyF(t, !info.HasCapability(protocol.CapNodeExecPlane), "expected %s capability, got %v", func() []any { return []any{protocol.CapNodeExecPlane, info.Capabilities} })
	onBattery.Store(false)
	agent.SetPriority(protocol.PeerPriorityStandard, 75)
	deadline = time.Now().Add(5 * time.Second)
	for {
		cur, _ := reg.Get("studio-primary")
		if cur.PriorityTier == protocol.PeerPriorityStandard && cur.PriorityWeight == 75 && !cur.OnBattery {
			break
		}
		tbFailIf(t, time.Now().After(deadline), "timed out waiting for live priority update, got %+v", cur)
		time.Sleep(15 * time.Millisecond)
	}
	remoteExec := NewRemoteExecutor(reg, "studio-primary")
	cap, err := remoteExec.InspectCapabilities(context.Background())
	tbFailIf(t, err != nil, "InspectCapabilities failed: %v", err)
	tbFailIf(t, !cap.Online || !cap.HasAgent || !cap.HasShell || !cap.HasDesktop || !cap.HasReadyHarness("codex"), "unexpected PeerCapability: %+v", cap)
	var gotChunk string
	res, err := remoteExec.RunTurn(context.Background(), execplane.TurnRequest{TaskID: "adapter-tk-1", DispatchSeq: 1, Bot: config.BotConfig{ID: "ops", Name: "Ops", Harness: "codex"}, Prompt: "ping-brain", OnText: func(c string) { gotChunk += c }})
	tbFailIf(t, err != nil || res == nil || res.Text != "adapter-done:ping-brain" || gotChunk != "adapter-chunk ", "RemoteExecutor RunTurn failed: res=%+v chunk=%q err=%v", res, gotChunk, err)
	sres, err := remoteExec.RunShell(context.Background(), execplane.ShellRequest{Command: "echo remote-shell-ok", TimeoutSec: 10})
	tbFailIf(t, err != nil || !sres.OK || sres.ExitCode != 0 || !strings.Contains(sres.Output, "remote-shell-ok"), "RemoteExecutor RunShell failed: res=%+v err=%v", sres, err)
}
func TestWSHeartbeatUpdatesMetricsAndRTT(t *testing.T) {
	t.Parallel()
	reg := NewRegistry(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		reg.ServeWS(r.Context(), conn)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	tbMust(t, err)
	defer conn.CloseNow()
	writeFrame := func(frameType string, payload any) {
		b, _ := json.Marshal(payload)
		raw, _ := json.Marshal(WSFrame{Type: frameType, Payload: b})
		tbMustf(t, conn.Write(ctx, websocket.MessageText, raw), "write %s: %v", frameType)
	}
	writeFrame(FrameHello, WSHelloPayload{ID: "hb-node", Name: "HB Node", PriorityTier: protocol.PeerPriorityStandard, Permissions: []string{PermAgent, PermExec}, HarnessesProbed: true, Harnesses: []NodeHarnessInfo{{Kind: "claude", Installed: true, AuthStatus: "needs_login"}}})
	tbMust(t, tbDrop2(conn.Read(ctx)))
	activeCnt, onBatt, probed, ts := 3, true, true, time.Now().Add(-25*time.Millisecond).UnixMilli()
	writeFrame(FramePong, WSPingPayload{Timestamp: ts, PriorityTier: protocol.PeerPriorityPrimary, PriorityWeight: 95, ActiveTaskCount: &activeCnt, OnBattery: &onBatt, HarnessesProbed: &probed, Harnesses: []NodeHarnessInfo{{Kind: "claude", Installed: true, AuthStatus: "ready"}}})
	deadline := time.Now().Add(3 * time.Second)
	for {
		info, ok := reg.Get("hb-node")
		if ok && info.PriorityTier == protocol.PeerPriorityPrimary && info.PriorityWeight == 95 && info.ActiveTaskCount == 3 && info.OnBattery && info.RTTMs >= 15 && len(info.Harnesses) == 1 && info.Harnesses[0].AuthStatus == "ready" {
			break
		}
		tbFailIf(t, time.Now().After(deadline), "heartbeat telemetry not applied: %+v", info)
		time.Sleep(15 * time.Millisecond)
	}
}
