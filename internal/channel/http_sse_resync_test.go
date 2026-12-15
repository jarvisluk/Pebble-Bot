package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type parsedSSEFrame struct {
	ID, Event, Data string
	Comments        []string
}

func readSSEFrames(t *testing.T, body *bufio.Scanner, count int) []parsedSSEFrame {
	t.Helper()
	frames := make([]parsedSSEFrame, 0, count)
	var cur parsedSSEFrame
	for len(frames) < count && body.Scan() {
		line := body.Text()
		switch {
		case line == "":
			tbIf(cur.Event != "" || cur.Data != "" || cur.ID != "", func() { frames, cur = append(frames, cur), parsedSSEFrame{} })
		case strings.HasPrefix(line, ":"):
			cur.Comments = append(cur.Comments, strings.TrimSpace(strings.TrimPrefix(line, ":")))
		case strings.HasPrefix(line, "id:"):
			cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			d := strings.TrimPrefix(line, "data:")
			d = strings.TrimPrefix(d, " ")
			if cur.Data == "" {
				cur.Data = d
			} else {
				cur.Data += "\n" + d
			}
		}
	}
	if err := body.Err(); err != nil && len(frames) < count {
		t.Fatalf("scanner error after %d/%d frames: %v", len(frames), count, err)
	}
	tbFailIf(t, len(frames) < count, "got %d SSE frames, want %d: %+v", len(frames), count, frames)
	return frames
}
func decodeResyncEnvelope(t *testing.T, raw string) hub.ResyncRequiredPayload {
	t.Helper()
	var env struct {
		Type    string                    `json:"type"`
		Payload hub.ResyncRequiredPayload `json:"payload"`
	}
	tbMustf(t, json.Unmarshal([]byte(raw), &env), "decode resync envelope %q: %v", raw)
	tbFailIf(t, env.Type != hub.SSEEventResyncRequired, "envelope type = %q, want %q", env.Type, hub.SSEEventResyncRequired)
	return env.Payload
}
func TestHTTPSSEResumeEpochMismatchAndRingEviction(t *testing.T) {
	t.Parallel()
	const tok = "sse-resync-tok"
	s, h := newR4TestServer(t, tok)
	ts := httptest.NewServer(s.srv.Handler)
	defer ts.Close()
	epoch := h.Epoch()
	tbFailNowIf(t, epoch == "", "expected non-empty hub epoch")
	openSSE := func(t *testing.T, path, lastEventIDHeader string) (*http.Response, context.CancelFunc, *bufio.Scanner) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+path, nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		tbIf(lastEventIDHeader != "", func() { req.Header.Set("Last-Event-ID", lastEventIDHeader) })
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		return resp, cancel, sc
	}
	t.Run("first_connect_no_spurious_resync", func(t *testing.T) {
		h.BroadcastEvent("pre_connect", "a", map[string]any{"n": 1})
		resp, cancel, sc := openSSE(t, "/api/events", "")
		defer cancel()
		defer resp.Body.Close()
		tbFailIf(t, resp.StatusCode != http.StatusOK, "status = %d, want 200", resp.StatusCode)
		ready := readSSEFrames(t, sc, 1)[0]
		tbFailIf(t, ready.Event != "ready", "first event = %q, want ready", ready.Event)
		tbLazyF(t, len(ready.Comments) == 0 || ready.Comments[0] != "epoch="+epoch, "ready comments = %v, want [epoch=%s]", func() []any { return []any{ready.Comments, epoch} })
		h.BroadcastEvent("live_first", "a", map[string]any{"n": 2})
		live := readSSEFrames(t, sc, 1)[0]
		tbFailIf(t, live.Event != "live_first", "expected live_first (no resync_required), got %+v", live)
		tbLazyF(t, !strings.HasPrefix(live.ID, epoch+":"), "live event id = %q, want prefix %q", func() []any { return []any{live.ID, epoch + ":"} })
	})
	h.BroadcastEvent("seq_evt", "a", map[string]any{"tag": "m1"})
	h.BroadcastEvent("seq_evt", "a", map[string]any{"tag": "m2"})
	h.BroadcastEvent("seq_evt", "a", map[string]any{"tag": "m3"})
	probeResp, probeCancel, probeSc := openSSE(t, "/api/events", "")
	_ = readSSEFrames(t, probeSc, 1)
	h.BroadcastEvent("seq_probe", "a", map[string]any{"tag": "probe"})
	probeFrame := readSSEFrames(t, probeSc, 1)[0]
	probeCancel()
	_ = probeResp.Body.Close()
	probeCur, err := hub.ParseSSECursor(probeFrame.ID)
	tbLazyF(t, err != nil || !probeCur.HasEpoch || probeCur.Epoch != epoch, "unexpected probe cursor %q: %v", func() []any { return []any{probeFrame.ID, err} })
	latestSeq := probeCur.Seq
	sinceSeq := latestSeq - 3
	t.Run("normal_reconnect_within_ring", func(t *testing.T) {
		cases := []struct {
			name, path, header string
		}{{name: "header_epoch_seq", path: "/api/events", header: hub.FormatSSEEventID(epoch, sinceSeq)}, {name: "header_legacy_seq", path: "/api/events", header: fmt.Sprintf("%d", sinceSeq)}, {name: "since_epoch_seq", path: "/api/events?since=" + url.QueryEscape(hub.FormatSSEEventID(epoch, sinceSeq))}, {name: "since_legacy_seq", path: fmt.Sprintf("/api/events?since=%d", sinceSeq)}, {name: "lastEventId_epoch_seq", path: "/api/events?lastEventId=" + url.QueryEscape(hub.FormatSSEEventID(epoch, sinceSeq))}, {name: "lastEventId_legacy_seq", path: fmt.Sprintf("/api/events?lastEventId=%d", sinceSeq)}}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp, cancel, sc := openSSE(t, tc.path, tc.header)
				defer cancel()
				defer resp.Body.Close()
				tbFailIf(t, resp.StatusCode != http.StatusOK, "status = %d, want 200", resp.StatusCode)
				frames := readSSEFrames(t, sc, 4)
				tbFailIf(t, frames[0].Event != "ready", "frame[0] = %+v, want ready", frames[0])
				for i := 1; i <= 3; i++ {
					tbFailIf(t, frames[i].Event == hub.SSEEventResyncRequired, "unexpected resync_required on normal reconnect: %+v", frames[i])
					wantID := hub.FormatSSEEventID(epoch, sinceSeq+uint64(i))
					tbFailIf(t, frames[i].ID != wantID, "frame[%d].ID = %q, want %q", i, frames[i].ID, wantID)
				}
			})
		}
	})
	t.Run("mismatched_epoch_emits_resync_and_streams_live", func(t *testing.T) {
		cases := []struct {
			name, path, header string
		}{{name: "header", path: "/api/events", header: fmt.Sprintf("oldEpoch123:%d", sinceSeq)}, {name: "since", path: fmt.Sprintf("/api/events?since=oldEpoch123:%d", sinceSeq)}, {name: "lastEventId", path: fmt.Sprintf("/api/events?lastEventId=oldEpoch123:%d", sinceSeq)}, {name: "malformed_header", path: "/api/events", header: "foreign-unparseable-id"}}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp, cancel, sc := openSSE(t, tc.path, tc.header)
				defer cancel()
				defer resp.Body.Close()
				tbFailIf(t, resp.StatusCode != http.StatusOK, "status = %d, want 200", resp.StatusCode)
				frames := readSSEFrames(t, sc, 2)
				tbFailIf(t, frames[0].Event != "ready", "frame[0] = %+v, want ready", frames[0])
				tbFailIf(t, frames[1].Event != hub.SSEEventResyncRequired, "frame[1] = %+v, want resync_required", frames[1])
				p := decodeResyncEnvelope(t, frames[1].Data)
				tbFailIf(t, p.Epoch != epoch || p.Reason != hub.ResyncReasonEpochMismatch || p.LatestSeq < latestSeq, "unexpected resync payload: %+v", p)
				tbLazyF(t, frames[1].ID != hub.FormatSSEEventID(epoch, p.LatestSeq), "resync frame id = %q, want %q", func() []any { return []any{frames[1].ID, hub.FormatSSEEventID(epoch, p.LatestSeq)} })
				h.BroadcastEvent("live_after_resync", "a", map[string]any{"case": tc.name})
				live := readSSEFrames(t, sc, 1)[0]
				tbFailIf(t, live.Event != "live_after_resync", "expected live_after_resync after resync_required, got %+v", live)
			})
		}
	})
	t.Run("hub_restart_legacy_numeric_cursor", func(t *testing.T) {
		s2, h2 := newR4TestServer(t, tok)
		ts2 := httptest.NewServer(s2.srv.Handler)
		defer ts2.Close()
		h2.BroadcastEvent("boot", "a", map[string]any{"n": 1})
		h2.BroadcastEvent("boot", "a", map[string]any{"n": 2})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts2.URL+"/api/events", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Last-Event-ID", "500")
		resp := tbVal(http.DefaultClient.Do(req))(t)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		frames := readSSEFrames(t, sc, 2)
		tbFailIf(t, frames[1].Event != hub.SSEEventResyncRequired, "expected resync_required on legacy restart cursor, got %+v", frames[1])
		p := decodeResyncEnvelope(t, frames[1].Data)
		tbFailIf(t, p.Epoch != h2.Epoch() || p.LatestSeq != 2 || p.Reason != hub.ResyncReasonEpochMismatch, "unexpected restart resync payload: %+v", p)
		h2.BroadcastEvent("post_restart_live", "a", map[string]any{"n": 3})
		live := readSSEFrames(t, sc, 1)[0]
		tbFailIf(t, live.Event != "post_restart_live" || live.ID != hub.FormatSSEEventID(h2.Epoch(), 3), "expected live seq 3 after restart resync, got %+v", live)
	})
	t.Run("ring_eviction_over_2048_events", func(t *testing.T) {
		sRing, hRing := newR4TestServer(t, tok)
		tsRing := httptest.NewServer(sRing.srv.Handler)
		defer tsRing.Close()
		const total = 2060
		for i := 1; i <= total; i++ {
			hRing.BroadcastEvent("flood", "a", map[string]any{"i": i})
		}
		ringEpoch := hRing.Epoch()
		for _, tc := range []struct {
			name, path, header string
		}{{name: "epoch_evicted_header", path: "/api/events", header: hub.FormatSSEEventID(ringEpoch, 11)}, {name: "legacy_evicted_since", path: "/api/events?since=5"}} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, tsRing.URL+tc.path, nil)
				req.Header.Set("Authorization", "Bearer "+tok)
				tbIf(tc.header != "", func() { req.Header.Set("Last-Event-ID", tc.header) })
				resp := tbVal(http.DefaultClient.Do(req))(t)
				defer resp.Body.Close()
				sc := bufio.NewScanner(resp.Body)
				frames := readSSEFrames(t, sc, 2)
				tbFailIf(t, frames[1].Event != hub.SSEEventResyncRequired, "expected resync_required, got %+v", frames[1])
				p := decodeResyncEnvelope(t, frames[1].Data)
				tbFailIf(t, p.Epoch != ringEpoch || p.LatestSeq != total || p.Reason != hub.ResyncReasonRingEvicted, "unexpected ring_evicted payload: %+v", p)
			})
		}
		ctxB, cancelB := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelB()
		reqB, _ := http.NewRequestWithContext(ctxB, http.MethodGet, tsRing.URL+"/api/events", nil)
		reqB.Header.Set("Authorization", "Bearer "+tok)
		reqB.Header.Set("Last-Event-ID", hub.FormatSSEEventID(ringEpoch, 12))
		respB := tbVal(http.DefaultClient.Do(reqB))(t)
		defer respB.Body.Close()
		scB := bufio.NewScanner(respB.Body)
		scB.Buffer(make([]byte, 0, 64*1024), 512*1024)
		framesB := readSSEFrames(t, scB, 4)
		tbFailIf(t, framesB[0].Event != "ready", "frame[0] = %+v, want ready", framesB[0])
		for i, wantSeq := range []uint64{13, 14, 15} {
			if f := framesB[i+1]; f.Event != "flood" || f.ID != hub.FormatSSEEventID(ringEpoch, wantSeq) {
				t.Fatalf("boundary frame[%d] = %+v, want flood %s:%d", i+1, f, ringEpoch, wantSeq)
			}
		}
	})
	t.Run("invalid_query_cursors_and_empty_lastEventId", func(t *testing.T) {
		for _, target := range []string{"/api/events?since=not-a-cursor", "/api/events?since=:5", "/api/events?lastEventId=bad:seq"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Host = "127.0.0.1:3789"
			req.Header.Set("Authorization", "Bearer "+tok)
			rec := httptest.NewRecorder()
			s.srv.Handler.ServeHTTP(rec, req)
			tbLazyF(t, rec.Code != http.StatusBadRequest, "GET %s status = %d, want 400; body=%s", func() []any { return []any{target, rec.Code, rec.Body.String()} })
		}
		resp, cancel, sc := openSSE(t, "/api/events?lastEventId=", "")
		defer cancel()
		defer resp.Body.Close()
		_ = readSSEFrames(t, sc, 1)
		h.BroadcastEvent("after_empty_param", "a", map[string]any{"ok": true})
		live := readSSEFrames(t, sc, 1)[0]
		tbFailIf(t, live.Event != "after_empty_param", "expected live event without resync_required, got %+v", live)
	})
	t.Run("nil_hub_returns_503", func(t *testing.T) {
		nilSrv := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
		defer nilSrv.Shutdown(t.Context())
		req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		nilSrv.srv.Handler.ServeHTTP(rec, req)
		tbFailIf(t, rec.Code != http.StatusServiceUnavailable, "nil hub /api/events status = %d, want 503", rec.Code)
	})
}

type slowConsumerBlockingWriter struct {
	http.ResponseWriter
	mu        sync.Mutex
	writes    int
	stalledCh chan struct{}
	stallOnce sync.Once
	releaseCh chan struct{}
}

func (w *slowConsumerBlockingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *slowConsumerBlockingWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}
func (w *slowConsumerBlockingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	n := w.writes
	w.mu.Unlock()
	if n == 2 {
		w.stallOnce.Do(func() { close(w.stalledCh) })
		<-w.releaseCh
	}
	return w.ResponseWriter.Write(p)
}
func TestHTTPSSESlowConsumerReceivesResyncAndDisconnects(t *testing.T) {
	t.Parallel()
	const tok = "sse-slow-tok"
	s, h := newR4TestServer(t, tok)
	bw := &slowConsumerBlockingWriter{stalledCh: make(chan struct{}), releaseCh: make(chan struct{})}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/events" {
			bw.mu.Lock()
			bw.ResponseWriter = w
			bw.mu.Unlock()
			s.srv.Handler.ServeHTTP(bw, r)
			return
		}
		s.srv.Handler.ServeHTTP(w, r)
	}))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp := tbVal(http.DefaultClient.Do(req))(t)
	defer resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK, "GET /api/events status = %d", resp.StatusCode)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	readyFrames := readSSEFrames(t, sc, 1)
	tbFailIf(t, readyFrames[0].Event != "ready", "expected initial ready frame, got %+v", readyFrames[0])
	h.BroadcastEvent("first_live", "a", map[string]any{"n": 1})
	select {
	case <-bw.stalledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE writer to enter second write")
	}
	const totalEvents = 270
	for i := 2; i <= totalEvents; i++ {
		h.BroadcastEvent("flood", "a", map[string]any{"n": i})
	}
	close(bw.releaseCh)
	var remaining []parsedSSEFrame
	var cur parsedSSEFrame
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			tbIf(cur.Event != "" || cur.Data != "" || cur.ID != "", func() { remaining, cur = append(remaining, cur), parsedSSEFrame{} })
		case strings.HasPrefix(line, "id:"):
			cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "event:"):
			cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			d := strings.TrimPrefix(line, "data:")
			d = strings.TrimPrefix(d, " ")
			if cur.Data == "" {
				cur.Data = d
			} else {
				cur.Data += "\n" + d
			}
		}
	}
	tbMustf(t, sc.Err(), "scanner error waiting for slow consumer EOF: %v")
	tbFailIf(t, len(remaining) != 2, "expected exactly [first_live, resync_required] before EOF, got %d frames: %+v", len(remaining), remaining)
	tbFailIf(t, remaining[0].Event != "first_live", "remaining[0].Event = %q, want first_live", remaining[0].Event)
	tbFailIf(t, remaining[1].Event != hub.SSEEventResyncRequired, "remaining[1].Event = %q, want %q", remaining[1].Event, hub.SSEEventResyncRequired)
	p := decodeResyncEnvelope(t, remaining[1].Data)
	tbFailIf(t, p.Epoch != h.Epoch() || p.LatestSeq != totalEvents || p.Reason != hub.ResyncReasonSlowConsumer, "unexpected slow_consumer resync payload: %+v", p)
}
