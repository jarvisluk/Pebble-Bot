package channel

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxSpeedtestBytes      = 4 << 20 // 4 MiB
	speedtestChunkSize     = 64 << 10
	maxSpeedtestReportSize = 64 << 10
)

var (
	speedtestPatternOnce sync.Once
	speedtestPatternBuf  []byte
)

// speedtestPayloadChunk returns a deterministic pseudo-random 64 KiB buffer
// so transparent compression proxies cannot inflate downlink measurements.
func speedtestPayloadChunk() []byte {
	speedtestPatternOnce.Do(func() {
		buf := make([]byte, speedtestChunkSize)
		var state uint64 = 0x9e3779b97f4a7c15
		for i := range buf {
			state ^= state << 13
			state ^= state >> 7
			state ^= state << 17
			buf[i] = byte(state)
		}
		speedtestPatternBuf = buf
	})
	return speedtestPatternBuf
}

type speedtestReportRequest struct {
	Source       string  `json:"source"`
	SourceID     string  `json:"sourceId"`
	SourceName   string  `json:"sourceName"`
	Target       string  `json:"target"`
	Transport    string  `json:"transport"`
	RTTMs        float64 `json:"rttMs"`
	JitterMs     float64 `json:"jitterMs"`
	DownlinkMbps float64 `json:"downlinkMbps"`
	UplinkMbps   float64 `json:"uplinkMbps"`
	LossPct      float64 `json:"lossPct"`
	ProbeBytes   int64   `json:"probeBytes"`
	DurationMs   int64   `json:"durationMs"`
	Status       string  `json:"status"`
	Err          string  `json:"err"`
}

func (s *HTTPServer) handleDebugSpeedtestGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	rawBytes := strings.TrimSpace(q.Get("bytes"))
	isPing := strings.EqualFold(strings.TrimSpace(q.Get("ping")), "1") ||
		strings.EqualFold(strings.TrimSpace(q.Get("ping")), "true")
	if isPing || rawBytes == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"serverTsMs": time.Now().UTC().UnixMilli(),
			"hostId":     s.selfHostID(),
		})
		return
	}

	n, err := strconv.Atoi(rawBytes)
	if err != nil || n < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid bytes parameter"})
		return
	}
	if n > maxSpeedtestBytes {
		n = maxSpeedtestBytes
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(n))
	w.Header().Set("X-Speedtest-Bytes", strconv.Itoa(n))
	w.Header().Set("X-Speedtest-Server-Ts", strconv.FormatInt(time.Now().UTC().UnixMilli(), 10))
	w.WriteHeader(http.StatusOK)

	chunk := speedtestPayloadChunk()
	rem := n
	for rem > 0 {
		toWrite := len(chunk)
		if rem < toWrite {
			toWrite = rem
		}
		if _, werr := w.Write(chunk[:toWrite]); werr != nil {
			return
		}
		rem -= toWrite
	}
}

func (s *HTTPServer) handleDebugSpeedtestPost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "application/json") {
		s.handleDebugSpeedtestReport(w, r)
		return
	}

	start := time.Now()
	r.Body = http.MaxBytesReader(w, r.Body, maxSpeedtestBytes)
	n, err := io.Copy(io.Discard, r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if strings.Contains(err.Error(), "request body too large") || isMaxBytesErr(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
				"error":    "speedtest uplink payload exceeds 4MB limit",
				"maxBytes": maxSpeedtestBytes,
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read speedtest uplink payload"})
		return
	}
	dur := time.Since(start)
	var mbps float64
	if dur > 0 && n > 0 {
		mbps = (float64(n) * 8.0) / dur.Seconds() / 1_000_000.0
		mbps = math.Round(mbps*100) / 100
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"bytesReceived": n,
		"durationMs":    dur.Milliseconds(),
		"uplinkMbps":    mbps,
		"serverTsMs":    time.Now().UTC().UnixMilli(),
	})
}

func isMaxBytesErr(err error, target **http.MaxBytesError) bool {
	if err == nil {
		return false
	}
	mbe, ok := err.(*http.MaxBytesError)
	if ok && target != nil {
		*target = mbe
	}
	return ok
}

func (s *HTTPServer) handleDebugSpeedtestReport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSpeedtestReportSize)
	var req speedtestReportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid speedtest report payload"})
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		if strings.TrimSpace(req.Err) != "" {
			status = "error"
		} else {
			status = "ok"
		}
	}
	level := "info"
	if status != "ok" || strings.TrimSpace(req.Err) != "" || req.RTTMs >= 250 || (req.DownlinkMbps > 0 && req.DownlinkMbps < 2) || req.LossPct >= 5 {
		level = "warn"
	}

	fields := map[string]string{
		"status": status,
	}
	if v := strings.TrimSpace(req.Source); v != "" {
		fields["clientSource"] = v
	} else if v := strings.TrimSpace(r.Header.Get("X-Pebble-Client")); v != "" {
		fields["clientSource"] = v
	}
	if v := strings.TrimSpace(req.SourceID); v != "" {
		fields["clientId"] = v
	} else if v := strings.TrimSpace(r.Header.Get("X-Pebble-Client-Id")); v != "" {
		fields["clientId"] = v
	}
	if v := strings.TrimSpace(req.SourceName); v != "" {
		fields["clientName"] = v
	}
	if v := strings.TrimSpace(req.Target); v != "" {
		fields["target"] = v
	}
	if v := strings.TrimSpace(req.Transport); v != "" {
		fields["transport"] = v
	}
	if req.RTTMs > 0 {
		fields["rttMs"] = strconv.FormatFloat(req.RTTMs, 'f', 1, 64)
	}
	if req.JitterMs > 0 {
		fields["jitterMs"] = strconv.FormatFloat(req.JitterMs, 'f', 1, 64)
	}
	if req.DownlinkMbps > 0 {
		fields["downlinkMbps"] = strconv.FormatFloat(req.DownlinkMbps, 'f', 2, 64)
	}
	if req.UplinkMbps > 0 {
		fields["uplinkMbps"] = strconv.FormatFloat(req.UplinkMbps, 'f', 2, 64)
	}
	if req.LossPct > 0 {
		fields["lossPct"] = strconv.FormatFloat(req.LossPct, 'f', 2, 64)
	}
	if req.ProbeBytes > 0 {
		fields["probeBytes"] = strconv.FormatInt(req.ProbeBytes, 10)
	}
	if req.DurationMs > 0 {
		fields["durationMs"] = strconv.FormatInt(req.DurationMs, 10)
	}
	if v := strings.TrimSpace(req.Err); v != "" {
		fields["err"] = v
	}

	msg := fmt.Sprintf("desktop_speedtest %s (rtt=%.1fms down=%.2fMbps up=%.2fMbps)", status, req.RTTMs, req.DownlinkMbps, req.UplinkMbps)
	s.logDiag(level, "perf", msg, fields)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"recorded":   true,
		"serverTsMs": time.Now().UTC().UnixMilli(),
	})
}
