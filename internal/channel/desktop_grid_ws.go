package channel

import (
	"bot-hub/internal/desktop"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const wsGridFrameJPEG, wsSoloFrameJPEG byte = 0x10, 0x11

type gridClientMsg struct {
	Type    string   `json:"type"`
	Targets []string `json:"targets,omitempty"`
	MaxDim  int      `json:"maxDim,omitempty"`
	MaxFPS  float64  `json:"maxFps,omitempty"`
}
type gridTargetSlot struct {
	idx                         uint8
	target, lastHash, lastState string
	staticCount                 int
	nextPollAt                  time.Time
}

func (s *HTTPServer) handleDesktopGridWS(w http.ResponseWriter, r *http.Request) {
	if !s.enforceClientProtocol(w, r) {
		return
	}
	resetCh := s.sseResetChan()
	select {
	case <-resetCh:
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "token rotated"})
		return
	default:
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	s.wsWG.Add(1)
	defer s.wsWG.Done()
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-resetCh:
			cancel()
			_ = conn.Close(websocket.StatusPolicyViolation, "token rotated")
		case <-ctx.Done():
		}
	}()
	var mu sync.Mutex
	var slots []*gridTargetSlot
	var maxDim, maxFPS, paused = 640, 2.0, false
	var subVer uint64
	var writeMu sync.Mutex
	var frameSeq atomic.Uint32
	wakeCh := make(chan struct{}, 1)
	triggerWake := func() {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}
	writeText := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	var pktBuf []byte
	writeBinaryFrame := func(targetIdx uint8, seq uint32, flags byte, jpegBytes []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		needLen := 7 + len(jpegBytes)
		if cap(pktBuf) < needLen {
			pktBuf = make([]byte, needLen)
		} else {
			pktBuf = pktBuf[:needLen]
		}
		pktBuf[0], pktBuf[1] = wsGridFrameJPEG, targetIdx
		binary.BigEndian.PutUint32(pktBuf[2:6], seq)
		pktBuf[6] = flags
		copy(pktBuf[7:], jpegBytes)
		wctx, wcancel := context.WithTimeout(ctx, 3*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageBinary, pktBuf)
	}
	go func() {
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg gridClientMsg
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "subscribe":
				clean, seen := make([]*gridTargetSlot, 0, len(msg.Targets)), make(map[string]bool)
				for _, raw := range msg.Targets {
					t := desktop.NormalizeTarget(raw)
					if t == "" || seen[t] {
						continue
					}
					if seen[t] = true; len(clean) >= 16 {
						break
					}
					clean = append(clean, &gridTargetSlot{idx: uint8(len(clean)), target: t})
				}
				mu.Lock()
				if slots = clean; msg.MaxDim >= 240 && msg.MaxDim <= 1280 {
					maxDim = msg.MaxDim
				}
				if msg.MaxFPS > 0 && msg.MaxFPS <= 4 {
					maxFPS = msg.MaxFPS
				}
				paused = false
				subVer++
				ver, snapDim, snapFPS, targetList := subVer, maxDim, maxFPS, make([]string, len(clean))
				for i, sl := range clean {
					targetList[i] = sl.target
				}
				mu.Unlock()
				_ = writeText(map[string]any{"type": "subscribed", "version": ver, "targets": targetList, "maxDim": snapDim, "maxFps": snapFPS})
				triggerWake()
			case "pause":
				mu.Lock()
				paused = true
				mu.Unlock()
			case "resume":
				mu.Lock()
				paused = false
				for _, sl := range slots {
					sl.nextPollAt = time.Time{}
				}
				mu.Unlock()
				triggerWake()
			}
		}
	}()
	selfHostID, ticker := s.selfHostID(), time.NewTicker(250*time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wakeCh:
		case <-ticker.C:
		}
		mu.Lock()
		isPaused, curDim, curFPS, curVer, curSlots := paused, maxDim, maxFPS, subVer, append([]*gridTargetSlot(nil), slots...)
		mu.Unlock()
		if isPaused || len(curSlots) == 0 {
			continue
		}
		baseInterval := time.Duration(float64(time.Second) / curFPS)
		if baseInterval < 250*time.Millisecond {
			baseInterval = 250 * time.Millisecond
		}
		now := time.Now()
		var wg sync.WaitGroup
		for _, sl := range curSlots {
			mu.Lock()
			skip, prevHash := !sl.nextPollAt.IsZero() && now.Before(sl.nextPollAt), sl.lastHash
			mu.Unlock()
			if skip {
				continue
			}
			wg.Add(1)
			go func(slot *gridTargetSlot, ifNoneMatch string) {
				defer wg.Done()
				fctx, fcancel := context.WithTimeout(ctx, 4*time.Second)
				defer fcancel()
				jpegBytes, hash, stateStr, unchanged, ferr := s.fetchGridThumb(fctx, selfHostID, slot.target, curDim, 62, ifNoneMatch)
				mu.Lock()
				if subVer != curVer || paused || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				stateChanged := false
				if stateStr != "" && stateStr != slot.lastState {
					slot.lastState, stateChanged = stateStr, true
				}
				sendFrame := false
				switch {
				case ferr != nil:
					slot.nextPollAt = time.Now().Add(3 * time.Second)
				case stateStr == "frozen" || stateStr == "stopped" || stateStr == "offline" || stateStr == "permission_denied" || stateStr == "locked" || stateStr == "asleep":
					slot.nextPollAt = time.Now().Add(3 * time.Second)
				case unchanged || len(jpegBytes) == 0:
					slot.staticCount++
					delay := baseInterval
					if slot.staticCount >= 4 {
						delay = 3 * time.Second
					} else if slot.staticCount >= 2 {
						delay = 1500 * time.Millisecond
					}
					slot.nextPollAt = time.Now().Add(delay)
				default:
					slot.staticCount, slot.lastHash = 0, hash
					slot.nextPollAt = time.Now().Add(baseInterval)
					sendFrame = true
				}
				mu.Unlock()
				if stateChanged {
					msg := map[string]any{"type": "target_state", "target": slot.target, "idx": slot.idx, "state": stateStr}
					switch stateStr {
					case "locked":
						msg["code"] = ErrCodeScreenLocked
					case "asleep":
						msg["code"] = ErrCodeDisplayAsleep
					case "permission_denied":
						msg["code"] = ErrCodeScreenRecordingDenied
					}
					_ = writeText(msg)
				}
				if sendFrame {
					seq := frameSeq.Add(1)
					if err := writeBinaryFrame(slot.idx, seq, 0, jpegBytes); err != nil {
						cancel()
					}
				}
			}(sl, prevHash)
		}
		wg.Wait()
	}
}
func (s *HTTPServer) fetchGridThumb(ctx context.Context, selfHostID, target string, maxDim, quality int, ifNoneMatchHash string) (jpegBytes []byte, hash string, stateStr string, unchanged bool, err error) {
	spec := desktop.ParseTarget(target)
	if spec.IsLocalFor(selfHostID) {
		if hooks := s.v2LocalHooks; hooks != nil && hooks.frame != nil {
			fr, ferr := hooks.frame(ctx, spec.VirtualSlot, maxDim, quality)
			if ferr != nil {
				if desktop.IsScreenRecordingDeniedError(ferr) {
					return nil, "", "permission_denied", false, ferr
				}
				if desktop.IsScreenLockedError(ferr) {
					return nil, "", "locked", false, nil
				}
				if desktop.IsDisplayAsleepError(ferr) {
					return nil, "", "asleep", false, nil
				}
				return nil, "", "offline", false, ferr
			}
			if fr == nil {
				return nil, "", "offline", false, errors.New("empty frame")
			}
			h := desktop.FrameHash(fr.JPEGBase64)
			if ifNoneMatchHash != "" && h == ifNoneMatchHash {
				return nil, h, "live", true, nil
			}
			raw, derr := desktop.DecodeFrameBytes(fr)
			if derr != nil {
				return nil, "", "live", false, derr
			}
			return raw, h, "live", false, nil
		}
		eng, eerr := s.localDeskPool().ForSlot(spec.VirtualSlot)
		if eerr != nil {
			return nil, "", "offline", false, eerr
		}
		fr, h, pState, ferr := eng.FrameIfAwake(ctx, maxDim, quality)
		if errors.Is(ferr, desktop.ErrVirtualScreenAsleep) {
			st := string(pState)
			st = cmp.Or(st, "frozen")
			return nil, "", st, false, nil
		}
		if desktop.IsScreenLockedError(ferr) {
			return nil, "", "locked", false, nil
		}
		if desktop.IsDisplayAsleepError(ferr) {
			return nil, "", "asleep", false, nil
		}
		if ferr != nil {
			if desktop.IsScreenRecordingDeniedError(ferr) {
				return nil, "", "permission_denied", false, ferr
			}
			return nil, "", "offline", false, ferr
		}
		if ifNoneMatchHash != "" && h == ifNoneMatchHash {
			return nil, h, "live", true, nil
		}
		raw, derr := desktop.DecodeFrameBytes(fr)
		if derr != nil {
			return nil, "", "live", false, derr
		}
		return raw, h, "live", false, nil
	}
	if spec.IsPeerHost(selfHostID) {
		return s.fetchPeerGridThumb(ctx, spec.HostID, spec.VirtualSlot, maxDim, quality, ifNoneMatchHash)
	}
	if n, found := s.nodes().Get(spec.NodeID); !found || !n.Connected {
		return nil, "", "offline", false, nil
	}
	var thumbResp struct {
		Locked     bool   `json:"locked"`
		Asleep     bool   `json:"asleep"`
		Unchanged  bool   `json:"unchanged"`
		PowerState string `json:"powerState"`
		Code       string `json:"code"`
		Error      string `json:"error"`
		Hash       string `json:"hash"`
		JPEGBase64 string `json:"jpegBase64"`
	}
	if rerr := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_thumb", withSlotArg(map[string]any{"maxDim": maxDim, "quality": quality, "ifNoneMatchHash": ifNoneMatchHash}, spec.VirtualSlot), 3500*time.Millisecond, &thumbResp); rerr != nil {
		if desktop.IsScreenLockedError(rerr) {
			return nil, "", "locked", false, nil
		}
		if desktop.IsDisplayAsleepError(rerr) {
			return nil, "", "asleep", false, nil
		}
		if errLower := strings.ToLower(rerr.Error()); strings.Contains(errLower, "unknown desktop action") || strings.Contains(errLower, "unsupported node action") || strings.Contains(errLower, "unsupported action") {
			var fr desktop.FrameResult
			if ferr := s.callRemoteDesktop(ctx, spec.NodeID, "desktop_frame", withSlotArg(map[string]any{"maxDim": maxDim, "quality": quality}, spec.VirtualSlot), 3500*time.Millisecond, &fr); ferr != nil {
				if desktop.IsScreenRecordingDeniedError(ferr) {
					return nil, "", "permission_denied", false, ferr
				}
				if desktop.IsScreenLockedError(ferr) {
					return nil, "", "locked", false, nil
				}
				if desktop.IsDisplayAsleepError(ferr) {
					return nil, "", "asleep", false, nil
				}
				return nil, "", "offline", false, ferr
			}
			h := desktop.FrameHash(fr.JPEGBase64)
			if ifNoneMatchHash != "" && h == ifNoneMatchHash {
				return nil, h, "live", true, nil
			}
			raw, derr := desktop.DecodeFrameBytes(&fr)
			if derr != nil {
				return nil, "", "live", false, derr
			}
			return raw, h, "live", false, nil
		}
		if desktop.IsScreenRecordingDeniedError(rerr) {
			return nil, "", "permission_denied", false, rerr
		}
		return nil, "", "offline", false, rerr
	}
	if thumbResp.Locked || thumbResp.Code == ErrCodeScreenLocked {
		return nil, "", "locked", false, nil
	}
	if thumbResp.Code == ErrCodeDisplayAsleep {
		return nil, "", "asleep", false, nil
	}
	if thumbResp.Asleep {
		st := thumbResp.PowerState
		st = cmp.Or(st, "frozen")
		return nil, "", st, false, nil
	}
	if thumbResp.Unchanged || thumbResp.JPEGBase64 == "" {
		return nil, thumbResp.Hash, "live", true, nil
	}
	raw, derr := base64.StdEncoding.DecodeString(thumbResp.JPEGBase64)
	if derr != nil {
		return nil, "", "live", false, derr
	}
	h := thumbResp.Hash
	if h == "" {
		h = desktop.FrameBytesHash(raw)
	}
	return raw, h, "live", false, nil
}
