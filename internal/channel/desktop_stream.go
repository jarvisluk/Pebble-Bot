package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	desktopFrameCacheFreshTTL       = 80 * time.Millisecond
	desktopFrameCacheStaleTTL       = 1200 * time.Millisecond
	desktopFrameCacheMaxSize        = 64
	activeStreamFrameMaxAge         = 30 * time.Second
	otherTargetActiveStreamFreshTTL = 10 * time.Second
	otherTargetActiveStreamStaleTTL = 30 * time.Second

	headerPebbleFrameThrottled = "X-Pebble-Frame-Throttled"
	frameThrottledActiveStream = "active-stream"
	frameThrottledOtherStream  = "other-stream"
)

type frameThrottlePolicy struct {
	activeForTarget bool
	anyActiveVideo  bool
	isRemoteTarget  bool
}

func (s *HTTPServer) frameThrottlePolicyForTarget(target string, isRemoteTarget bool) frameThrottlePolicy {
	activeForTarget := s.hasActiveVideoStreamForTarget(target)
	return frameThrottlePolicy{
		activeForTarget: activeForTarget,
		anyActiveVideo:  activeForTarget || s.hasAnyActiveVideoStream(),
		isRemoteTarget:  isRemoteTarget,
	}
}

type desktopFrameCacheKey struct {
	target   string
	windowID string
	maxDim   int
	quality  int
	rawOnly  bool
}

type cachedDesktopFrame struct {
	capturedAt int64
	result     desktop.FrameResult

	rawOnce sync.Once
	rawJPEG []byte
	rawETag string
	rawErr  error

	jsonOnce  sync.Once
	jsonBytes []byte
	jsonETag  string
	jsonErr   error

	refreshing atomic.Bool
}

func newCachedDesktopFrameFromResult(fr desktop.FrameResult, capturedAt int64) *cachedDesktopFrame {
	return &cachedDesktopFrame{
		capturedAt: capturedAt,
		result:     fr,
	}
}

func newCachedDesktopFrameFromRawJPEG(raw []byte, capturedAt int64) *cachedDesktopFrame {
	f := &cachedDesktopFrame{
		capturedAt: capturedAt,
		rawJPEG:    raw,
	}
	if capturedAt > 0 {
		f.rawETag = formatFrameETag("dfr-", capturedAt, len(raw))
	}
	f.rawOnce.Do(func() {})
	return f
}

func (f *cachedDesktopFrame) rawBytes() ([]byte, error) {
	f.rawOnce.Do(func() {
		if len(f.rawJPEG) == 0 && f.result.JPEGBase64 != "" {
			f.rawJPEG, f.rawErr = base64.StdEncoding.DecodeString(f.result.JPEGBase64)
		}
		if f.rawErr == nil && f.capturedAt > 0 && f.rawETag == "" {
			f.rawETag = formatFrameETag("dfr-", f.capturedAt, len(f.rawJPEG))
		}
	})
	return f.rawJPEG, f.rawErr
}

var unsafeJSONASCIITable = func() [256]byte {
	var t [256]byte
	for i := 0; i < 0x20; i++ {
		t[i] = 1
	}
	for i := 0x7f; i < 256; i++ {
		t[i] = 1
	}
	t['"'] = 1
	t['\\'] = 1
	t['<'] = 1
	t['>'] = 1
	t['&'] = 1
	return t
}()

func isSafeJSONASCII(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		if (unsafeJSONASCIITable[s[i]] |
			unsafeJSONASCIITable[s[i+1]] |
			unsafeJSONASCIITable[s[i+2]] |
			unsafeJSONASCIITable[s[i+3]] |
			unsafeJSONASCIITable[s[i+4]] |
			unsafeJSONASCIITable[s[i+5]] |
			unsafeJSONASCIITable[s[i+6]] |
			unsafeJSONASCIITable[s[i+7]]) != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if unsafeJSONASCIITable[s[i]] != 0 {
			return false
		}
	}
	return true
}

func marshalFrameResultJSON(res desktop.FrameResult, rawJPEG []byte) ([]byte, error) {
	if math.IsNaN(res.LogicalX) || math.IsInf(res.LogicalX, 0) ||
		math.IsNaN(res.LogicalY) || math.IsInf(res.LogicalY, 0) ||
		math.IsNaN(res.LogicalWidth) || math.IsInf(res.LogicalWidth, 0) ||
		math.IsNaN(res.LogicalHeight) || math.IsInf(res.LogicalHeight, 0) ||
		!isSafeJSONASCII(res.Backend) ||
		(res.JPEGBase64 != "" && !isSafeJSONASCII(res.JPEGBase64)) {
		if res.JPEGBase64 == "" && len(rawJPEG) > 0 {
			res.JPEGBase64 = base64.StdEncoding.EncodeToString(rawJPEG)
		}
		return json.Marshal(res)
	}
	b64Len := len(res.JPEGBase64)
	encodeRaw := b64Len == 0 && len(rawJPEG) > 0
	if encodeRaw {
		b64Len = base64.StdEncoding.EncodedLen(len(rawJPEG))
	}
	buf := make([]byte, 0, b64Len+len(res.Backend)+200)
	buf = append(buf, `{"jpegBase64":"`...)
	if encodeRaw {
		start := len(buf)
		buf = buf[:start+b64Len]
		base64.StdEncoding.Encode(buf[start:], rawJPEG)
	} else {
		buf = append(buf, res.JPEGBase64...)
	}
	buf = append(buf, `","imageWidth":`...)
	buf = strconv.AppendInt(buf, int64(res.ImageWidth), 10)
	buf = append(buf, `,"imageHeight":`...)
	buf = strconv.AppendInt(buf, int64(res.ImageHeight), 10)
	buf = append(buf, `,"logicalX":`...)
	buf = strconv.AppendFloat(buf, res.LogicalX, 'g', -1, 64)
	buf = append(buf, `,"logicalY":`...)
	buf = strconv.AppendFloat(buf, res.LogicalY, 'g', -1, 64)
	buf = append(buf, `,"logicalWidth":`...)
	buf = strconv.AppendFloat(buf, res.LogicalWidth, 'g', -1, 64)
	buf = append(buf, `,"logicalHeight":`...)
	buf = strconv.AppendFloat(buf, res.LogicalHeight, 'g', -1, 64)
	buf = append(buf, `,"backend":"`...)
	buf = append(buf, res.Backend...)
	buf = append(buf, `","timestamp":`...)
	buf = strconv.AppendInt(buf, res.Timestamp, 10)
	buf = append(buf, '}')
	return buf, nil
}

func (f *cachedDesktopFrame) jsonPayload() ([]byte, error) {
	f.jsonOnce.Do(func() {
		f.jsonBytes, f.jsonErr = marshalFrameResultJSON(f.result, f.rawJPEG)
		if f.jsonErr == nil && f.capturedAt > 0 && f.jsonETag == "" {
			f.jsonETag = formatFrameETag("dfj-", f.capturedAt, len(f.jsonBytes))
		}
	})
	return f.jsonBytes, f.jsonErr
}

func formatFrameETag(prefix string, capturedAt int64, bodyLen int) string {
	var buf [48]byte
	b := append(buf[:0], `W/"`...)
	b = append(b, prefix...)
	b = strconv.AppendInt(b, capturedAt, 16)
	b = append(b, '-')
	b = strconv.AppendInt(b, int64(bodyLen), 16)
	b = append(b, '"')
	return string(b)
}

type desktopFrameCache struct {
	mu      sync.RWMutex
	entries map[desktopFrameCacheKey]*cachedDesktopFrame
	sf      singleflightGroup[desktopFrameCacheKey, *cachedDesktopFrame]
}

func (s *HTTPServer) frameCache() *desktopFrameCache {
	if fc := s.frameCachePtr.Load(); fc != nil {
		return fc
	}
	fc := &desktopFrameCache{
		entries: make(map[desktopFrameCacheKey]*cachedDesktopFrame, 8),
	}
	if s.frameCachePtr.CompareAndSwap(nil, fc) {
		return fc
	}
	return s.frameCachePtr.Load()
}

func (c *desktopFrameCache) put(key desktopFrameCacheKey, entry *cachedDesktopFrame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= desktopFrameCacheMaxSize {
		var oldestKey desktopFrameCacheKey
		var oldestTime int64 = math.MaxInt64
		for k, v := range c.entries {
			if v.capturedAt < oldestTime {
				oldestTime = v.capturedAt
				oldestKey = k
			}
		}
		delete(c.entries, oldestKey)
	}
	c.entries[key] = entry
}

func (c *desktopFrameCache) hasUsable(key desktopFrameCacheKey, now int64) bool {
	c.mu.RLock()
	entry := c.entries[key]
	c.mu.RUnlock()
	return entry != nil && time.Duration(now-entry.capturedAt) <= desktopFrameCacheStaleTTL
}

func (c *desktopFrameCache) lookupAnyTargetLocked(target, windowID string, now int64, maxAge time.Duration) *cachedDesktopFrame {
	var best *cachedDesktopFrame
	for k, v := range c.entries {
		if k.target != target || k.windowID != windowID || v == nil {
			continue
		}
		if time.Duration(now-v.capturedAt) > maxAge {
			continue
		}
		if best == nil || v.capturedAt > best.capturedAt {
			best = v
		}
	}
	return best
}

func (c *desktopFrameCache) triggerAsyncRefresh(
	entry *cachedDesktopFrame,
	key desktopFrameCacheKey,
	fetch func(context.Context) (*cachedDesktopFrame, error),
) {
	if !entry.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer entry.refreshing.Store(false)
		bgCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, _, _ = c.sf.Do(bgCtx, key, func() (*cachedDesktopFrame, error) {
			fresh, err := fetch(bgCtx)
			if err != nil || fresh == nil {
				return nil, err
			}
			c.put(key, fresh)
			return fresh, nil
		})
	}()
}

func (c *desktopFrameCache) getOrFetch(
	ctx context.Context,
	key desktopFrameCacheKey,
	fetch func(context.Context) (*cachedDesktopFrame, error),
) (*cachedDesktopFrame, error) {
	frame, _, err := c.getOrFetchWithPolicy(ctx, key, frameThrottlePolicy{}, fetch)
	return frame, err
}

func (c *desktopFrameCache) getOrFetchWithPolicy(
	ctx context.Context,
	key desktopFrameCacheKey,
	policy frameThrottlePolicy,
	fetch func(context.Context) (*cachedDesktopFrame, error),
) (*cachedDesktopFrame, string, error) {
	now := time.Now().UnixNano()
	c.mu.RLock()
	entry := c.entries[key]
	if entry == nil && policy.activeForTarget {
		entry = c.lookupAnyTargetLocked(key.target, key.windowID, now, activeStreamFrameMaxAge)
	}
	c.mu.RUnlock()

	if entry != nil {
		age := time.Duration(now - entry.capturedAt)
		// Pause background frame capture for any target with an active live video stream
		// so thumbnail polling never contends with the live hardware encoder.
		if policy.activeForTarget && age <= activeStreamFrameMaxAge {
			return entry, frameThrottledActiveStream, nil
		}
		// While another target has an active live video stream, throttle background
		// remote/peer thumbnail polling (10s fresh / 30s stale SWR) to avoid starving it.
		if !policy.activeForTarget && policy.anyActiveVideo && policy.isRemoteTarget {
			if age <= otherTargetActiveStreamFreshTTL {
				return entry, frameThrottledOtherStream, nil
			}
			if age <= otherTargetActiveStreamStaleTTL {
				c.triggerAsyncRefresh(entry, key, fetch)
				return entry, frameThrottledOtherStream, nil
			}
		}
		if age <= desktopFrameCacheFreshTTL {
			return entry, "", nil
		}
		if age <= desktopFrameCacheStaleTTL {
			c.triggerAsyncRefresh(entry, key, fetch)
			return entry, "", nil
		}
	}

	fresh, err, _ := c.sf.Do(ctx, key, func() (*cachedDesktopFrame, error) {
		nowInner := time.Now().UnixNano()
		c.mu.RLock()
		cur := c.entries[key]
		if cur == nil && policy.activeForTarget {
			cur = c.lookupAnyTargetLocked(key.target, key.windowID, nowInner, activeStreamFrameMaxAge)
		}
		c.mu.RUnlock()
		if cur != nil {
			age := time.Duration(nowInner - cur.capturedAt)
			if policy.activeForTarget && age <= activeStreamFrameMaxAge {
				return cur, nil
			}
			if !policy.activeForTarget && policy.anyActiveVideo && policy.isRemoteTarget && age <= otherTargetActiveStreamFreshTTL {
				return cur, nil
			}
			if age <= desktopFrameCacheFreshTTL {
				return cur, nil
			}
		}
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		res, err := fetch(fctx)
		if err != nil || res == nil {
			return nil, err
		}
		c.put(key, res)
		return res, nil
	})
	return fresh, "", err
}

// queryParamFast extracts the first value for key from a URL RawQuery string
// without allocating a url.Values map on the common ASCII path.
func queryParamFast(rawQuery, key string) string {
	v, _ := queryParamFastOK(rawQuery, key)
	return v
}

// queryParamFastOK extracts the first value for key from a URL RawQuery string
// and reports whether the key was present, avoiding url.Values map allocations.
func queryParamFastOK(rawQuery, key string) (string, bool) {
	for rawQuery != "" {
		var part string
		part, rawQuery, _ = strings.Cut(rawQuery, "&")
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		if k != key {
			if strings.ContainsAny(k, "%+") {
				if uk, err := url.QueryUnescape(k); err == nil && uk == key {
					k = key
				} else {
					continue
				}
			} else {
				continue
			}
		}
		if !hasEq || v == "" {
			return "", true
		}
		if strings.ContainsAny(v, "%+") {
			if uv, err := url.QueryUnescape(v); err == nil {
				return uv, true
			}
		}
		return v, true
	}
	return "", false
}

func wantsRawJPEG(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.URL != nil && r.URL.RawQuery != "" {
		if raw := strings.TrimSpace(queryParamFast(r.URL.RawQuery, "raw")); raw == "1" || strings.EqualFold(raw, "true") {
			return true
		}
	}
	return containsASCIIFold(r.Header.Get("Accept"), "image/jpeg")
}

func writeDesktopFrameResponse(w http.ResponseWriter, r *http.Request, frame *cachedDesktopFrame) {
	if wantsRawJPEG(r) {
		raw, err := frame.rawBytes()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to decode frame jpeg"})
			return
		}
		h := w.Header()
		if frame.capturedAt > 0 {
			etag := frame.rawETag
			if etag == "" {
				etag = formatFrameETag("dfr-", frame.capturedAt, len(raw))
			}
			h.Set("ETag", etag)
			if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
				h.Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		h.Set("Content-Type", "image/jpeg")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Length", strconv.Itoa(len(raw)))
		if frame.result.ImageWidth > 0 {
			h.Set("X-Frame-Width", strconv.Itoa(frame.result.ImageWidth))
		}
		if frame.result.ImageHeight > 0 {
			h.Set("X-Frame-Height", strconv.Itoa(frame.result.ImageHeight))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	payload, err := frame.jsonPayload()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encode frame json"})
		return
	}
	h := w.Header()
	if frame.capturedAt > 0 {
		etag := frame.jsonETag
		if etag == "" {
			etag = formatFrameETag("dfj-", frame.capturedAt, len(payload))
		}
		h.Set("ETag", etag)
		if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
			h.Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func writeDesktopFrameError(w http.ResponseWriter, err error) {
	status, payload := http.StatusBadRequest, map[string]any{"error": err.Error()}
	switch {
	case desktop.IsScreenRecordingDeniedError(err):
		status, payload["code"] = http.StatusForbidden, ErrCodeScreenRecordingDenied
	case desktop.IsScreenLockedError(err):
		status, payload["code"] = http.StatusServiceUnavailable, ErrCodeScreenLocked
	case desktop.IsDisplayAsleepError(err):
		status, payload["code"] = http.StatusServiceUnavailable, ErrCodeDisplayAsleep
	}
	writeJSON(w, status, payload)
}

func (s *HTTPServer) handleDesktopFrame(w http.ResponseWriter, r *http.Request) {
	target := s.resolveDesktopTarget(r, "")
	rawQ := r.URL.RawQuery
	spec, winID := desktop.ParseTarget(target), strings.TrimSpace(queryParamFast(rawQ, "windowId"))
	maxDim, _ := strconv.Atoi(queryParamFast(rawQ, "maxDim"))
	quality, _ := strconv.Atoi(queryParamFast(rawQ, "quality"))
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	selfHostID := s.selfHostID()
	canonicalTarget := desktop.CanonicalTarget(target, selfHostID)
	cacheKey := desktopFrameCacheKey{
		target:   canonicalTarget,
		windowID: winID,
		maxDim:   maxDim,
		quality:  quality,
	}
	if spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		hasHop := hasDesktopHopHeader(r)
		policy := s.frameThrottlePolicyForTarget(canonicalTarget, false)
		frame, throttled, err := s.frameCache().getOrFetchWithPolicy(ctx, cacheKey, policy, func(fctx context.Context) (*cachedDesktopFrame, error) {
			triedFallbackFirst := false
			if spec.VirtualSlot == "" && !hasHop && winID == "" && s.shouldFallbackToRemoteDesktop(fctx, true, false) {
				triedFallbackFirst = true
				raw, ok, ferr := s.tryFallbackRemoteDesktopFrameRawWithHop(fctx, hasHop, maxDim, quality)
				if ferr != nil {
					return nil, ferr
				}
				if ok {
					return newCachedDesktopFrameFromRawJPEG(raw, time.Now().UnixNano()), nil
				}
			}
			fr, err := eng.Frame(fctx, winID, maxDim, quality)
			if err != nil {
				if !desktop.IsDisplayAsleepOrLockedError(err) && spec.VirtualSlot == "" && !triedFallbackFirst && winID == "" {
					raw, ok, ferr := s.tryFallbackRemoteDesktopFrameRawWithHop(fctx, hasHop, maxDim, quality)
					if ferr != nil {
						return nil, ferr
					}
					if ok {
						return newCachedDesktopFrameFromRawJPEG(raw, time.Now().UnixNano()), nil
					}
				}
				return nil, err
			}
			if fr == nil {
				return newCachedDesktopFrameFromResult(desktop.FrameResult{}, time.Now().UnixNano()), nil
			}
			return newCachedDesktopFrameFromResult(*fr, time.Now().UnixNano()), nil
		})
		if err != nil {
			writeDesktopFrameError(w, err)
			return
		}
		if throttled != "" {
			w.Header().Set(headerPebbleFrameThrottled, throttled)
		}
		writeDesktopFrameResponse(w, r, frame)
		return
	}
	if spec.IsPeerHost(selfHostID) {
		fc := s.frameCache()
		policy := s.frameThrottlePolicyForTarget(canonicalTarget, true)
		rawKey := cacheKey
		rawKey.rawOnly = true
		now := time.Now().UnixNano()
		useRawPeer := wantsRawJPEG(r) && (!fc.hasUsable(cacheKey, now) || fc.hasUsable(rawKey, now))
		var (
			frame     *cachedDesktopFrame
			throttled string
			err       error
		)
		if useRawPeer {
			frame, throttled, err = fc.getOrFetchWithPolicy(ctx, rawKey, policy, func(fctx context.Context) (*cachedDesktopFrame, error) {
				return s.callPeerDesktopFrameRaw(fctx, spec.HostID, spec.VirtualSlot, winID, maxDim, quality)
			})
		} else {
			frame, throttled, err = fc.getOrFetchWithPolicy(ctx, cacheKey, policy, func(fctx context.Context) (*cachedDesktopFrame, error) {
				q := url.Values{}
				zzIf(spec.VirtualSlot != "", func() { q.Set("slot", spec.VirtualSlot) })
				zzIf(winID != "", func() { q.Set("windowId", winID) })
				zzIf(maxDim > 0, func() { q.Set("maxDim", strconv.Itoa(maxDim)) })
				zzIf(quality > 0, func() { q.Set("quality", strconv.Itoa(quality)) })
				var fr desktop.FrameResult
				if err := s.callPeerDesktopJSON(fctx, spec.HostID, http.MethodGet, "/api/peer/desktop/frame?"+q.Encode(), nil, &fr); err != nil {
					return nil, err
				}
				return newCachedDesktopFrameFromResult(fr, time.Now().UnixNano()), nil
			})
		}
		if err != nil {
			var pe *peerHTTPError
			if errors.As(err, &pe) && pe.Status >= 400 {
				writePeerHTTPError(w, pe)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if throttled != "" {
			w.Header().Set(headerPebbleFrameThrottled, throttled)
		}
		writeDesktopFrameResponse(w, r, frame)
		return
	}
	if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
		writeNodeUpgradeErr(w, status, msg, reqCap)
		return
	}
	policy := s.frameThrottlePolicyForTarget(canonicalTarget, true)
	frame, throttled, err := s.frameCache().getOrFetchWithPolicy(ctx, cacheKey, policy, func(fctx context.Context) (*cachedDesktopFrame, error) {
		var fr desktop.FrameResult
		if err := s.callRemoteDesktop(fctx, spec.NodeID, "desktop_frame", withSlotArg(map[string]any{"windowId": winID, "maxDim": maxDim, "quality": quality}, spec.VirtualSlot), 10*time.Second, &fr); err != nil {
			return nil, err
		}
		return newCachedDesktopFrameFromResult(fr, time.Now().UnixNano()), nil
	})
	if err != nil {
		writeDesktopFrameError(w, err)
		return
	}
	if throttled != "" {
		w.Header().Set(headerPebbleFrameThrottled, throttled)
	}
	writeDesktopFrameResponse(w, r, frame)
}
func (s *HTTPServer) handleDesktopInput(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target   string `json:"target"`
		ClientID string `json:"clientId"`
		desktop.UnifiedInput
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	if s.isSelfControlTarget(r, target) {
		writeSelfControlBlockedErr(w)
		return
	}
	coordTarget, clientID := s.normalizeCoordTarget(target), desktopClientIDFromRequest(r, body.ClientID)
	if err := s.desktopCoord().AllowManualInput(coordTarget, clientID); err != nil {
		writeControlHeldErr(w, err)
		return
	}
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var err error
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		triedFallbackFirst := false
		if spec.VirtualSlot == "" && !hasDesktopHopHeader(r) && s.shouldFallbackToRemoteDesktop(ctx, false, true) {
			triedFallbackFirst = true
			if s.tryFallbackRemoteDesktopInput(ctx, r, body.UnifiedInput) {
				err = nil
			} else {
				var eng *desktop.Engine
				eng, err = s.localDeskPool().ForSlot(spec.VirtualSlot)
				zzIf(err == nil, func() { err = eng.SendInput(ctx, body.UnifiedInput) })
			}
		} else {
			var eng *desktop.Engine
			eng, err = s.localDeskPool().ForSlot(spec.VirtualSlot)
			zzIf(err == nil, func() { err = eng.SendInput(ctx, body.UnifiedInput) })
			if err != nil && spec.VirtualSlot == "" && !triedFallbackFirst && s.tryFallbackRemoteDesktopInput(ctx, r, body.UnifiedInput) {
				err = nil
			}
		}
	} else if spec.IsPeerHost(selfHostID) {
		err = s.callPeerDesktopJSON(ctx, spec.HostID, http.MethodPost, "/api/peer/desktop/input", withSlotInput(body.UnifiedInput, spec.VirtualSlot), nil)
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, ""); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		err = s.callRemoteDesktop(ctx, spec.NodeID, "desktop_input", withSlotInput(body.UnifiedInput, spec.VirtualSlot), 8*time.Second, nil)
	}
	if err != nil {
		var pe *peerHTTPError
		if errors.As(err, &pe) && pe.Status >= 400 {
			writePeerHTTPError(w, pe)
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *HTTPServer) handleDesktopSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	target := s.resolveDesktopTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	var res desktop.SetupResult
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		rp, err := eng.Setup(ctx)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		zzIf(rp != nil, func() { res = *rp })
	} else if spec.IsPeerHost(selfHostID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "desktop setup is not supported for remote peer hosts"})
		return
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, protocol.CapNodeDesktopPower); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_setup", withSlotArg(map[string]any{}, spec.VirtualSlot), 5*time.Minute, &res); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	if !res.OK {
		writeJSON(w, http.StatusBadRequest, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleDesktopPower(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Action) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action is required"})
		return
	}
	target := s.resolveDesktopTarget(r, body.Target)
	spec := desktop.ParseTarget(target)
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var st desktop.HostStatus
	if selfHostID := s.selfHostID(); spec.IsLocalFor(selfHostID) {
		eng, err := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		sp, err := eng.Power(ctx, body.Action)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		zzIf(sp != nil, func() { st = *sp })
	} else if spec.IsPeerHost(selfHostID) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "desktop power control is not supported for remote peer hosts"})
		return
	} else {
		if status, msg, reqCap, ok := s.checkRemoteDesktopCapability(spec.NodeID, spec.VirtualSlot, protocol.CapNodeDesktopPower); !ok {
			writeNodeUpgradeErr(w, status, msg, reqCap)
			return
		}
		if err := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_power", withSlotArg(map[string]any{"action": body.Action}, spec.VirtualSlot), 12*time.Second, &st); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "target": target, "status": st})
}
func (s *HTTPServer) listTakeoversMerged() []desktop.TakeoverRequest {
	if s.hub != nil {
		items := s.hub.ListTakeovers()
		zzIf(items == nil, func() { items = []desktop.TakeoverRequest{} })
		return items
	}
	items := s.desktopCoord().ListTakeovers()
	zzIf(items == nil, func() { items = []desktop.TakeoverRequest{} })
	return items
}
func (s *HTTPServer) handleDesktopTakeovers(w http.ResponseWriter, r *http.Request) {
	items := s.listTakeoversMerged()
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		filtered := make([]desktop.TakeoverRequest, 0, len(items))
		for _, it := range items {
			if it.BotID == p.BotID {
				filtered = append(filtered, it)
			}
		}
		items = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *HTTPServer) handleDesktopTakeoverRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target     string `json:"target"`
		BotID      string `json:"botId"`
		TaskID     string `json:"taskId"`
		DeviceID   string `json:"deviceId"`
		Reason     string `json:"reason"`
		App        string `json:"app"`
		TimeoutSec int    `json:"timeoutSec"`
		Async      bool   `json:"async"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		zzIf(p.BotID != "", func() { body.BotID = p.BotID })
		zzIf(p.TaskID != "", func() { body.TaskID = p.TaskID })
		if did := strings.TrimSpace(p.DeviceID); did != "" {
			body.DeviceID = did
			zzIf(strings.EqualFold(strings.TrimSpace(p.Role), "computer_use"), func() { body.Target = did })
		}
	}
	botName := body.BotID
	zzIf(s.hub != nil && body.BotID != "", func() { botName = s.hub.BotName(body.BotID) })
	selfHostID := strings.TrimSpace(s.selfHostID())
	if s.hub != nil && strings.TrimSpace(body.TaskID) != "" {
		if taskTarget := strings.TrimSpace(s.hub.ResolveTaskDesktopTarget(body.TaskID)); taskTarget != "" {
			curTarget := strings.TrimSpace(body.Target)
			if curTarget == "" || (strings.EqualFold(curTarget, "local") && !desktop.ParseTarget(taskTarget).IsLocalFor(selfHostID)) {
				body.Target = taskTarget
			}
		}
	}
	if strings.TrimSpace(body.Target) == "" {
		if did := strings.TrimSpace(body.DeviceID); did != "" && !strings.EqualFold(did, "local") {
			body.Target = did
		}
	}
	if s.hub != nil && (strings.TrimSpace(body.Target) != "" || body.BotID != "") {
		if resolved, rerr := s.hub.ResolveBotDesktopTarget(body.BotID, body.Target); rerr == nil && resolved != "" {
			body.Target = resolved
		}
	}
	coordTarget := s.normalizeCoordTarget(desktop.NormalizeTarget(body.Target))
	if !desktop.ParseTarget(coordTarget).IsLocalFor(selfHostID) {
		body.DeviceID = coordTarget
	} else if strings.TrimSpace(body.DeviceID) == "" || strings.EqualFold(strings.TrimSpace(body.DeviceID), "local") {
		if selfHostID != "" {
			body.DeviceID = selfHostID
		} else {
			body.DeviceID = "local"
		}
	}
	targetName := ""
	if s.hub != nil {
		targetName = s.hub.ResolveDesktopTargetDisplayName(coordTarget, body.DeviceID)
	}
	if body.Async && s.hub != nil {
		if tid := strings.TrimSpace(body.TaskID); tid != "" {
			if handle, ok := s.hub.BeginTaskTakeover(tid, coordTarget, body.BotID, botName, body.Reason, body.App, body.DeviceID); ok {
				if targetName != "" && handle.Req.TargetName != targetName {
					s.desktopCoord().SetTakeoverTargetName(handle.ID, targetName)
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "async": true, "takeoverId": handle.ID, "note": "Takeover requested on " + coordTarget + ". Stop calling tools and end this turn now; this task will stay paused in waiting_takeover and automatically resume as soon as the user clicks 'Done & Resume AI'."})
				return
			}
		} else if bid := strings.TrimSpace(body.BotID); bid != "" {
			if handle, ok := s.hub.BeginBotTakeover(bid, coordTarget, botName, body.Reason, body.App, body.DeviceID); ok {
				if targetName != "" && handle.Req.TargetName != targetName {
					s.desktopCoord().SetTakeoverTargetName(handle.ID, targetName)
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "async": true, "takeoverId": handle.ID, "note": "Takeover requested on " + coordTarget + ". Stop calling tools and end this turn now; you will automatically be resumed as soon as the user clicks 'Done & Resume AI'."})
				return
			}
		}
	}
	ctx := r.Context()
	if body.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(body.TimeoutSec)*time.Second)
		defer cancel()
	}
	syncReq := desktop.TakeoverRequest{
		Target:       coordTarget,
		TargetName:   targetName,
		BotID:        body.BotID,
		BotName:      botName,
		TaskID:       body.TaskID,
		DeviceID:     body.DeviceID,
		OriginHostID: selfHostID,
		Reason:       body.Reason,
		App:          body.App,
	}
	var handle *desktop.TakeoverHandle
	if s.hub != nil {
		handle = s.hub.StartSyncTakeover(syncReq)
	} else {
		handle = s.desktopCoord().StartTakeoverWithMeta(syncReq)
	}
	if s.hub != nil {
		if strings.TrimSpace(body.TaskID) == "" && strings.TrimSpace(body.BotID) != "" {
			s.hub.MarkBotUserOutbound(body.BotID)
		}
		defer s.hub.PauseTurnTimeoutForTakeover(body.TaskID, body.BotID)()
		if strings.TrimSpace(body.TaskID) != "" {
			s.hub.NotifyTaskTakeoverStarted(body.TaskID, coordTarget)
			defer s.hub.NotifyTaskTakeoverEnded(body.TaskID)
		}
	}
	var note string
	var revoked bool
	var err error
	select {
	case res, ok := <-handle.ResultCh:
		if !ok {
			if s.hub != nil {
				s.hub.MarkTakeoverCardCancelled(handle.ID)
			}
			err = context.Canceled
		} else {
			if s.hub != nil {
				switch {
				case res.Replaced:
					s.hub.MarkTakeoverCardSuperseded(handle.ID)
				case res.Revoked:
					s.hub.MarkTakeoverCardRevoked(handle.ID)
				default:
					s.hub.MarkTakeoverCardResolved(handle.ID)
				}
			}
			note = res.Note
			revoked = res.Revoked
		}
	case <-ctx.Done():
		_, _ = s.desktopCoord().RevokeTakeover(handle.ID, "timed out")
		if s.hub != nil {
			s.hub.MarkTakeoverCardCancelled(handle.ID)
		}
		err = ctx.Err()
	}
	if err != nil {
		writeJSON(w, http.StatusRequestTimeout, map[string]any{"error": err.Error()})
		return
	}
	if s.hub != nil && strings.TrimSpace(body.TaskID) == "" && strings.TrimSpace(body.BotID) != "" {
		s.hub.MarkBotWorkAfterOutbound(body.BotID)
	}
	resp := map[string]any{"ok": true, "note": note}
	if revoked {
		resp["revoked"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleDesktopTakeoverRevoke(w http.ResponseWriter, r *http.Request) {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		role := strings.ToLower(strings.TrimSpace(p.Role))
		if p.TaskID != "" || role == "computer_use" || role == "watch_probe" {
			writeForbidden(w, "coordinator_only", "revoking a takeover is restricted to the main bot coordinator; sub-task tokens cannot self-revoke")
			return
		}
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<14))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	var body struct {
		TakeoverID  string `json:"takeoverId"`
		ID          string `json:"id"`
		TaskID      string `json:"taskId"`
		BotID       string `json:"botId"`
		Instruction string `json:"instruction"`
		Note        string `json:"note"`
	}
	if len(bytes.TrimSpace(rawBody)) > 0 {
		if err := json.Unmarshal(rawBody, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	takeoverID := cmp.Or(strings.TrimSpace(body.TakeoverID), strings.TrimSpace(body.ID))
	taskID := strings.TrimSpace(body.TaskID)
	instruction := cmp.Or(strings.TrimSpace(body.Instruction), strings.TrimSpace(body.Note))
	callerBotID := ""
	allowAnyBot := true
	if p.Kind == principalScoped {
		callerBotID = strings.TrimSpace(p.BotID)
		allowAnyBot = false
	} else {
		callerBotID = cmp.Or(strings.TrimSpace(body.BotID), strings.TrimSpace(p.BotID))
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	res, rerr := s.hub.RevokeTakeoverAndRedirect(r.Context(), callerBotID, takeoverID, taskID, instruction)
	if errors.Is(rerr, hub.ErrTakeoverNotFound) && r.Header.Get(headerPeerForwarded) == "" {
		cand, originHost, merr := s.hub.MatchRemoteTakeoverForRevoke(callerBotID, takeoverID, taskID, allowAnyBot)
		if merr == nil && originHost != "" {
			if (cand.TaskID != "" || taskID != "") && instruction == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": hub.ErrTakeoverInstructionRequired.Error()})
				return
			}
			fwdPayload, _ := json.Marshal(map[string]any{
				"takeoverId":  cand.ID,
				"taskId":      cand.TaskID,
				"instruction": instruction,
			})
			s.forwardPendingReplyToPeer(w, r, originHost, "/api/desktop/takeover/revoke", fwdPayload, "takeover", func() {
				s.hub.RemoveRemoteTakeover(cand.ID)
			})
			return
		}
		if merr != nil && !errors.Is(merr, hub.ErrTakeoverNotFound) {
			rerr = merr
		}
	}
	if rerr != nil {
		switch {
		case errors.Is(rerr, hub.ErrTakeoverInstructionRequired):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": rerr.Error()})
		case errors.Is(rerr, hub.ErrTakeoverForbidden):
			writeForbidden(w, "takeover_forbidden", rerr.Error())
		case errors.Is(rerr, hub.ErrTakeoverAmbiguous):
			writeJSON(w, http.StatusConflict, map[string]any{"error": rerr.Error()})
		case errors.Is(rerr, hub.ErrTakeoverNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": rerr.Error()})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": rerr.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleDesktopTakeoverResolve(w http.ResponseWriter, r *http.Request) {
	rawBody, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<12))
	var body struct {
		ID        string `json:"id"`
		BotID     string `json:"botId"`
		Note      string `json:"note"`
		Cancelled bool   `json:"cancelled"`
		Action    string `json:"action"`
	}
	_ = json.Unmarshal(rawBody, &body)
	key := strings.TrimSpace(body.ID)
	zzIf(key == "", func() { key = strings.TrimSpace(body.BotID) })
	action := strings.ToLower(strings.TrimSpace(body.Action))
	cancelled := body.Cancelled || action == "cancel" || action == "dismiss"
	var ok bool
	if cancelled {
		if s.hub != nil {
			ok = s.hub.CancelLocalTakeover(key)
		} else {
			ok = s.cancelLocalTakeover(key)
		}
	} else {
		if s.hub != nil {
			ok = s.hub.ResolveLocalTakeover(key, body.Note)
		} else {
			ok = s.desktopCoord().ResolveTakeover(key, body.Note)
		}
	}
	if !ok && key != "" && s.hub != nil && r.Header.Get(headerPeerForwarded) == "" {
		if originHost, found := s.hub.LookupRemoteTakeoverOrigin(key); found {
			s.forwardPendingReplyToPeer(w, r, originHost, "/api/desktop/takeover/resolve", rawBody, "takeover", func() {
				s.hub.RemoveRemoteTakeover(key)
			})
			return
		}
	}
	resp := map[string]any{"ok": ok, "items": s.listTakeoversMerged()}
	if cancelled {
		resp["cancelled"] = true
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *HTTPServer) cancelLocalTakeover(key string) bool {
	if key = strings.TrimSpace(key); key == "" {
		return false
	}
	coord := s.desktopCoord()
	items := coord.ListTakeovers()
	var matched []desktop.TakeoverRequest
	for _, it := range items {
		if it.ID == key {
			matched = append(matched, it)
		}
	}
	if len(matched) == 0 {
		for _, it := range items {
			if it.BotID == key {
				matched = append(matched, it)
			}
		}
	}
	if len(matched) == 0 {
		return false
	}
	for _, it := range matched {
		if tid := strings.TrimSpace(it.TaskID); tid != "" {
			coord.CancelTakeoversByTask(tid)
		} else if bid := strings.TrimSpace(it.BotID); bid != "" {
			coord.CancelMainSessionTakeoversByBot(bid)
		}
	}
	return true
}
func (s *HTTPServer) handleDesktopTask(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	var body struct {
		BotID      string `json:"botId"`
		NodeID     string `json:"nodeId"`
		Mode       string `json:"mode"`
		Goal       string `json:"goal"`
		App        string `json:"app"`
		TimeoutSec int    `json:"timeoutSec"`
		Async      bool   `json:"async"`
		Delivery   string `json:"delivery"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		body.BotID = p.BotID
	}
	res, err, disconnected := runDetached(s.hub, r.Context(), s.hub.TurnContext(), func(ctx context.Context) (*hub.DesktopTaskResult, error) {
		return s.hub.RunDesktopTaskResult(ctx, hub.DesktopTaskRequest{BotID: body.BotID, Target: body.NodeID, Mode: body.Mode, Goal: body.Goal, App: body.App, TimeoutSec: body.TimeoutSec, Async: body.Async, Delivery: body.Delivery})
	})
	if disconnected {
		return
	}
	if err != nil {
		if errors.Is(err, hub.ErrHubDraining) {
			writeHubErr(w, err)
			return
		}
		if errors.Is(err, hub.ErrNodeUpgradeRequired) {
			writeNodeUpgradeErr(w, http.StatusUnprocessableEntity, err.Error(), protocol.CapNodeVirtualSlots)
			return
		}
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, hub.ErrHubClosed):
			status = http.StatusServiceUnavailable
		case errors.Is(err, hub.ErrBotNotFound):
			status = http.StatusNotFound
		case errors.Is(err, hub.ErrDesktopTaskBusy):
			status = http.StatusConflict
		case errors.Is(err, hub.ErrLocalDesktopDisabled):
			status = http.StatusForbidden
		case errors.Is(err, hub.ErrBoundDesktopOffline):
			status = http.StatusServiceUnavailable
		case errors.Is(err, hub.ErrDesktopModelNotConfigured):
			status = http.StatusPreconditionFailed
		case errors.Is(err, context.DeadlineExceeded):
			status = http.StatusGatewayTimeout
		case strings.Contains(err.Error(), "goal is required"), strings.Contains(err.Error(), "invalid mode"), strings.Contains(err.Error(), "invalid delivery"):
			status = http.StatusBadRequest
		}
		resp := map[string]any{"error": err.Error()}
		zzIf(errors.Is(err, hub.ErrDesktopModelNotConfigured), func() { resp["code"] = "desktop_model_not_configured" })
		writeJSON(w, status, resp)
		return
	}
	if res.Async {
		resp := map[string]any{"ok": true, "async": true, "taskId": res.TaskID, "status": res.Status, "target": res.Target, "mode": res.Mode, "message": res.Message}
		zzIf(res.Delivery != "", func() { resp["delivery"] = res.Delivery })
		writeJSON(w, http.StatusAccepted, resp)
		return
	}
	turn := res.Turn
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "botId": turn.BotID, "sessionId": turn.SessionID, "harness": turn.Provider, "model": turn.Model, "text": turn.Text, "tools": turn.Tools, "durationMs": turn.DurationMs, "usage": turn.Usage})
}
