package channel

import (
	"bot-hub/internal/desktop"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const headerDesktopTraceID = "X-Pebble-Trace-ID"

const (
	desktopSessionOpenSlowMs        = 1500
	desktopCaptureFirstFrameSlowMs  = 1500
	desktopEncodeSlowThresholdMs    = 100
	desktopEncodeSlowMinInterval    = 5 * time.Second
	desktopInputRTTWarnThresholdMs  = 120
	desktopInputRTTMinInterval      = 2 * time.Second
	desktopAudioStartSlowMs         = 1000
	desktopAudioUnderrunThresholdMs = 250
	desktopAudioPerfMinInterval     = 5 * time.Second
)

type diagRateLimiter struct {
	mu       sync.Mutex
	minGap   time.Duration
	lastEmit time.Time
}

func newDiagRateLimiter(minGap time.Duration) *diagRateLimiter {
	return &diagRateLimiter{minGap: minGap}
}

func (l *diagRateLimiter) Allow(now time.Time) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.lastEmit.IsZero() && now.Sub(l.lastEmit) < l.minGap {
		return false
	}
	l.lastEmit = now
	return true
}

func (s *HTTPServer) logDesktopSessionOpen(sessionMs int64, target, mode string, transport desktop.TransportClass, codec, preset string, fps int, status, errStr string) {
	if s == nil {
		return
	}
	if sessionMs < 0 {
		sessionMs = 0
	}
	if status == "" {
		if strings.TrimSpace(errStr) != "" {
			status = "error"
		} else {
			status = "ok"
		}
	}
	level := "info"
	if status != "ok" || strings.TrimSpace(errStr) != "" || sessionMs >= desktopSessionOpenSlowMs {
		level = "warn"
	}
	fields := map[string]string{
		"sessionMs": strconv.FormatInt(sessionMs, 10),
		"target":    target,
		"mode":      mode,
		"transport": string(transport),
		"codec":     codec,
		"preset":    preset,
		"fps":       strconv.Itoa(fps),
		"status":    status,
	}
	if strings.TrimSpace(errStr) != "" {
		fields["err"] = strings.TrimSpace(errStr)
	}
	s.logDiag(level, "perf", fmt.Sprintf("desktop_session_open %s (%dms)", status, sessionMs), fields)
}

func (s *HTTPServer) logDesktopSessionClose(durationMs int64, target, reason string, framesSent, bytesSent, droppedFrames uint64) {
	if s == nil {
		return
	}
	if durationMs < 0 {
		durationMs = 0
	}
	if strings.TrimSpace(reason) == "" {
		reason = "closed"
	}
	level := "info"
	if strings.Contains(reason, "error") || strings.Contains(reason, "denied") {
		level = "warn"
	}
	fields := map[string]string{
		"durationMs":    strconv.FormatInt(durationMs, 10),
		"target":        target,
		"reason":        reason,
		"framesSent":    strconv.FormatUint(framesSent, 10),
		"bytesSent":     strconv.FormatUint(bytesSent, 10),
		"droppedFrames": strconv.FormatUint(droppedFrames, 10),
	}
	s.logDiag(level, "perf", fmt.Sprintf("desktop_session_close %s (%dms)", reason, durationMs), fields)
}

func (s *HTTPServer) logDesktopCaptureFirstFrame(captureStartMs int64, backend, codec string, width, height, fps, bitrateKbps int) {
	if s == nil {
		return
	}
	if captureStartMs < 0 {
		captureStartMs = 0
	}
	level := "info"
	if captureStartMs >= desktopCaptureFirstFrameSlowMs {
		level = "warn"
	}
	fields := map[string]string{
		"captureStartMs": strconv.FormatInt(captureStartMs, 10),
		"backend":        backend,
		"codec":          codec,
		"width":          strconv.Itoa(width),
		"height":         strconv.Itoa(height),
		"fps":            strconv.Itoa(fps),
		"bitrateKbps":    strconv.Itoa(bitrateKbps),
	}
	s.logDiag(level, "perf", fmt.Sprintf("desktop_capture_first_frame (%dms)", captureStartMs), fields)
}

func (s *HTTPServer) logDesktopQoSAdapt(target string, transport desktop.TransportClass, action desktop.QoSAction) {
	if s == nil || (!action.PresetChanged && !action.BitrateChanged) {
		return
	}
	reason := strings.TrimSpace(action.Reason)
	if reason == "" {
		if action.PresetChanged {
			reason = "preset_change"
		} else {
			reason = "bitrate_change"
		}
	}
	preset := action.NewPreset
	if preset == "" {
		preset = action.PrevPreset
	}
	level := "info"
	if strings.Contains(reason, "backoff") || strings.Contains(reason, "congestion") || strings.Contains(reason, "step_down") {
		level = "warn"
	}
	fields := map[string]string{
		"reason":          reason,
		"prevPreset":      action.PrevPreset,
		"preset":          preset,
		"prevBitrateKbps": strconv.Itoa(action.PrevBitrateKbps),
		"bitrateKbps":     strconv.Itoa(action.NewBitrateKbps),
		"rttMs":           strconv.FormatFloat(action.RTTMs, 'f', 1, 64),
		"rttInflationMs":  strconv.FormatFloat(action.RTTInflationMs, 'f', 1, 64),
		"dropRatio":       strconv.FormatFloat(action.DropRatio, 'f', 4, 64),
		"queueDepth":      strconv.Itoa(action.QueueDepth),
		"idleResume":      strconv.FormatBool(action.IdleResume),
	}
	if target != "" {
		fields["target"] = target
	}
	if transport != "" {
		fields["transport"] = string(transport)
	}
	s.logDiag(level, "perf", fmt.Sprintf("desktop_qos_adapt %s (%s->%s %d->%dkbps)", reason, action.PrevPreset, preset, action.PrevBitrateKbps, action.NewBitrateKbps), fields)
}

func (s *HTTPServer) logDesktopEncodeSlow(encodeMs int64, queueDepth int, droppedFrames, keyframeRequests uint64, bitrateKbps, fps int, codec string) {
	if s == nil {
		return
	}
	if encodeMs < 0 {
		encodeMs = 0
	}
	fields := map[string]string{
		"encodeMs":         strconv.FormatInt(encodeMs, 10),
		"queueDepth":       strconv.Itoa(queueDepth),
		"droppedFrames":    strconv.FormatUint(droppedFrames, 10),
		"keyframeRequests": strconv.FormatUint(keyframeRequests, 10),
		"bitrateKbps":      strconv.Itoa(bitrateKbps),
		"fps":              strconv.Itoa(fps),
		"codec":            codec,
	}
	s.logDiag("warn", "perf", fmt.Sprintf("desktop_encode_slow (%dms)", encodeMs), fields)
}

func (s *HTTPServer) logDesktopInputRTT(target, kind string, rttMs int64, queueDepth int, err error) {
	if s == nil || rttMs < desktopInputRTTWarnThresholdMs {
		return
	}
	fields := map[string]string{
		"target":     target,
		"kind":       kind,
		"rttMs":      strconv.FormatInt(rttMs, 10),
		"queueDepth": strconv.Itoa(queueDepth),
	}
	if err != nil {
		fields["err"] = err.Error()
	}
	s.logDiag("warn", "perf", fmt.Sprintf("desktop_input_rtt %s (%dms)", kind, rttMs), fields)
}

func (s *HTTPServer) logDesktopAudioPerf(event, target, status string, durationMs int64, framesSent, bytesSent, underruns uint64, errStr string) {
	if s == nil {
		return
	}
	if durationMs < 0 {
		durationMs = 0
	}
	level := "info"
	if status != "ok" || strings.TrimSpace(errStr) != "" || event == "underrun" || (event == "start" && durationMs >= desktopAudioStartSlowMs) {
		level = "warn"
	}
	fields := map[string]string{
		"event":      event,
		"target":     target,
		"status":     status,
		"durationMs": strconv.FormatInt(durationMs, 10),
		"framesSent": strconv.FormatUint(framesSent, 10),
		"bytesSent":  strconv.FormatUint(bytesSent, 10),
		"underruns":  strconv.FormatUint(underruns, 10),
	}
	if strings.TrimSpace(errStr) != "" {
		fields["err"] = strings.TrimSpace(errStr)
	}
	s.logDiag(level, "perf", fmt.Sprintf("desktop_audio_perf %s %s (%dms)", event, status, durationMs), fields)
}

func generateDesktopTraceID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := uint32(time.Now().UnixNano())
		b[0], b[1], b[2], b[3] = byte(now>>24), byte(now>>16), byte(now>>8), byte(now)
	}
	return "ds_" + hex.EncodeToString(b[:])
}

func sanitizeDesktopTraceID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) > 64 {
		s = s[:64]
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func resolveDesktopTraceID(r *http.Request) string {
	if r != nil {
		if r.URL != nil {
			if id := sanitizeDesktopTraceID(r.URL.Query().Get("trace_id")); id != "" {
				return id
			}
		}
		if id := sanitizeDesktopTraceID(r.Header.Get(headerDesktopTraceID)); id != "" {
			return id
		}
	}
	return generateDesktopTraceID()
}

type desktopConnectTrace struct {
	traceID   string
	target    string
	transport desktop.TransportClass
	startedAt time.Time
}

func newDesktopConnectTrace(traceID, target string, transport desktop.TransportClass) *desktopConnectTrace {
	id := sanitizeDesktopTraceID(traceID)
	if id == "" {
		id = generateDesktopTraceID()
	}
	return &desktopConnectTrace{
		traceID:   id,
		target:    target,
		transport: transport,
		startedAt: time.Now(),
	}
}

func (t *desktopConnectTrace) elapsedMs() int64 {
	if t == nil || t.startedAt.IsZero() {
		return 0
	}
	ms := time.Since(t.startedAt).Milliseconds()
	if ms < 0 {
		return 0
	}
	return ms
}

type connectStageOpts struct {
	Detail    string
	Transport string
	Route     string
	PeerAddr  string
	Attempt   int
	Warning   string
	ErrorCode string
}

func (t *desktopConnectTrace) stageMsg(stage string, opts connectStageOpts) V2ConnectStageMsg {
	var traceID, transport string
	var elapsedMs int64
	if t != nil {
		traceID = t.traceID
		transport = string(t.transport)
		elapsedMs = t.elapsedMs()
	}
	if opts.Transport != "" {
		transport = opts.Transport
	}
	return V2ConnectStageMsg{
		Type:      "connect_stage",
		TraceID:   traceID,
		Stage:     stage,
		Detail:    opts.Detail,
		Transport: transport,
		Route:     opts.Route,
		PeerAddr:  opts.PeerAddr,
		ElapsedMs: elapsedMs,
		Attempt:   opts.Attempt,
		Warning:   opts.Warning,
		ErrorCode: opts.ErrorCode,
	}
}

func (t *desktopConnectTrace) emitStage(ctx context.Context, pw *priorityWSWriter, stage string, opts connectStageOpts) error {
	if pw == nil {
		return nil
	}
	return pw.writeJSON(ctx, t.stageMsg(stage, opts))
}

func (s *HTTPServer) logDesktopConnectEvent(level, event, traceID string, fields map[string]string) {
	if s == nil {
		return
	}
	out := make(map[string]string, len(fields)+2)
	for k, v := range fields {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	out["event"] = event
	if id := sanitizeDesktopTraceID(traceID); id != "" {
		out["traceId"] = id
	}
	s.logDiag(level, "desktop", event, out)
}
