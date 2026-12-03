package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

const (
	defaultMaxWebRTCSessions      = 4
	defaultWebRTCConnectTimeout   = 30 * time.Second
	defaultWebRTCDisconnectGrace  = 5 * time.Second
	maxWebRTCDataChannelMsg       = 64 * 1024
)

// ErrMaxWebRTCSessions indicates the concurrent Pion WebRTC session cap has been reached.
var ErrMaxWebRTCSessions = errors.New("maximum concurrent WebRTC sessions reached")

type nativeWebRTCSession struct {
	id              string
	pc              *webrtc.PeerConnection
	cancel          context.CancelFunc
	connected       atomic.Bool
	connectedCh     chan struct{}
	connectedOnce   sync.Once
	mu              sync.Mutex
	ctrl            StreamControl
	connectTimer    *time.Timer
	disconnectTimer *time.Timer
	closed          bool
}

func (s *nativeWebRTCSession) setControl(c StreamControl) {
	s.mu.Lock()
	s.ctrl = c
	s.mu.Unlock()
}

func (s *nativeWebRTCSession) getControl() StreamControl {
	s.mu.Lock()
	c := s.ctrl
	s.mu.Unlock()
	return c
}

func (s *nativeWebRTCSession) setConnectTimer(t *time.Timer) {
	s.mu.Lock()
	if s.closed || s.connected.Load() {
		s.mu.Unlock()
		if t != nil {
			t.Stop()
		}
		return
	}
	s.connectTimer = t
	s.mu.Unlock()
}

func (s *nativeWebRTCSession) setDisconnectTimer(t *time.Timer) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if t != nil {
			t.Stop()
		}
		return
	}
	if s.disconnectTimer != nil {
		s.disconnectTimer.Stop()
	}
	s.disconnectTimer = t
	s.mu.Unlock()
}

func (s *nativeWebRTCSession) clearDisconnectTimer() {
	s.mu.Lock()
	t := s.disconnectTimer
	s.disconnectTimer = nil
	s.mu.Unlock()
	if t != nil {
		t.Stop()
	}
}

func (s *nativeWebRTCSession) markConnected() (reconnected bool) {
	wasConnected := s.connected.Swap(true)
	s.mu.Lock()
	ct := s.connectTimer
	s.connectTimer = nil
	dt := s.disconnectTimer
	s.disconnectTimer = nil
	s.mu.Unlock()
	if ct != nil {
		ct.Stop()
	}
	if dt != nil {
		dt.Stop()
	}
	s.connectedOnce.Do(func() {
		if s.connectedCh != nil {
			close(s.connectedCh)
		}
	})
	return wasConnected
}

func (s *nativeWebRTCSession) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancel
	pc := s.pc
	ct := s.connectTimer
	s.connectTimer = nil
	dt := s.disconnectTimer
	s.disconnectTimer = nil
	s.mu.Unlock()

	if ct != nil {
		ct.Stop()
	}
	if dt != nil {
		dt.Stop()
	}
	if cancel != nil {
		cancel()
	}
	if pc != nil {
		_ = pc.Close()
	}
}

func (e *Engine) webrtcSessionCap() int {
	if e != nil && e.maxWebRTCSessions > 0 {
		return e.maxWebRTCSessions
	}
	return defaultMaxWebRTCSessions
}

func (e *Engine) webrtcConnectDeadline() time.Duration {
	if e != nil && e.webrtcConnectTimeout > 0 {
		return e.webrtcConnectTimeout
	}
	return defaultWebRTCConnectTimeout
}

func (e *Engine) webrtcDisconnectGraceDuration() time.Duration {
	if e != nil && e.webrtcDisconnectGrace > 0 {
		return e.webrtcDisconnectGrace
	}
	return defaultWebRTCDisconnectGrace
}

func (e *Engine) activeWebRTCSessionCount() int {
	if e == nil {
		return 0
	}
	e.webrtcMu.Lock()
	n := len(e.webrtcSessions)
	e.webrtcMu.Unlock()
	return n
}

func newWebRTCSessionID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "rtc_" + hex.EncodeToString(b[:])
}

func newDesktopWebRTCAPI() (*webrtc.API, error) {
	me := &webrtc.MediaEngine{}
	videoRTCPFeedback := []webrtc.RTCPFeedback{
		{Type: "goog-remb", Parameter: ""},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack", Parameter: ""},
		{Type: "nack", Parameter: "pli"},
	}
	// Register High Profile H.264 first (matching VideoToolbox/libx264 output), followed by
	// Constrained Baseline / Baseline so peers that only advertise Baseline still negotiate cleanly.
	h264Fmtps := []struct {
		payloadType webrtc.PayloadType
		fmtp        string
	}{
		{102, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=640032"},
		{104, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64001f"},
		{106, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
		{108, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f"},
	}
	for _, entry := range h264Fmtps {
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType:     webrtc.MimeTypeH264,
				ClockRate:    90000,
				Channels:     0,
				SDPFmtpLine:  entry.fmtp,
				RTCPFeedback: videoRTCPFeedback,
			},
			PayloadType: entry.payloadType,
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(me)), nil
}

func (e *Engine) startPionWebRTC(
	ctx context.Context,
	sdpOffer string,
	fps, maxDim, bitrate int,
) (*StreamOfferResult, error) {
	if err := e.prepareActive(ctx); err != nil {
		return nil, err
	}
	if e.isScreenRecordingDenied(ctx) {
		return nil, ErrScreenRecordingDenied
	}
	maxSessions := e.webrtcSessionCap()
	e.webrtcMu.Lock()
	if e.webrtcClosed {
		e.webrtcMu.Unlock()
		return nil, errors.New("desktop engine closed")
	}
	if len(e.webrtcSessions) >= maxSessions {
		e.webrtcMu.Unlock()
		return nil, ErrMaxWebRTCSessions
	}
	e.webrtcMu.Unlock()

	if macDisplayIsAsleep() {
		e.wakeMacDisplay(true)
	}

	api, err := newDesktopWebRTCAPI()
	if err != nil {
		return nil, err
	}
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}

	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264},
		"video",
		"bot-hub-desktop",
	)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}

	rtpSender, err := pc.AddTrack(track)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}

	sctx, scancel := context.WithCancel(context.Background())
	id := newWebRTCSessionID()
	sess := &nativeWebRTCSession{
		id:          id,
		pc:          pc,
		cancel:      scancel,
		connectedCh: make(chan struct{}),
	}

	e.webrtcMu.Lock()
	if e.webrtcClosed {
		e.webrtcMu.Unlock()
		scancel()
		_ = pc.Close()
		return nil, errors.New("desktop engine closed")
	}
	if len(e.webrtcSessions) >= maxSessions {
		e.webrtcMu.Unlock()
		scancel()
		_ = pc.Close()
		return nil, ErrMaxWebRTCSessions
	}
	if e.webrtcSessions == nil {
		e.webrtcSessions = make(map[string]*nativeWebRTCSession)
	}
	e.webrtcSessions[id] = sess
	e.webrtcMu.Unlock()

	inputSess := NewInputSession()
	releaseHeldInput := func() {
		if rels := inputSess.ReleaseEvents(); len(rels) > 0 {
			rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Second)
			for _, ev := range rels {
				_ = e.SendInput(rctx, ev)
			}
			rcancel()
		}
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			e.webrtcMu.Lock()
			if e.webrtcSessions[id] == sess {
				delete(e.webrtcSessions, id)
			}
			e.webrtcMu.Unlock()
			sess.close()
			releaseHeldInput()
		})
	}

	sess.setConnectTimer(time.AfterFunc(e.webrtcConnectDeadline(), func() {
		if !sess.connected.Load() {
			cleanup()
		}
	}))

	// Adaptive bitrate state for WebRTC (2 Mbps ~ 35 Mbps, starting conservatively at 3 Mbps unless specified).
	var abrMu sync.Mutex
	curKbps := 3000
	if bitrate > 0 {
		curKbps = min(35000, max(2000, bitrate/1000))
	}
	const minKbps = 2000
	const maxKbps = 35000
	lastDownAt := time.Time{}
	lastUpAt := time.Now()
	pliCount := 0
	pliWindowAt := time.Now()

	stepDown := func() {
		abrMu.Lock()
		now := time.Now()
		if !lastDownAt.IsZero() && now.Sub(lastDownAt) < 2*time.Second {
			abrMu.Unlock()
			return
		}
		lastDownAt = now
		lastUpAt = now
		next := max(minKbps, (curKbps*7)/10)
		changed := next != curKbps
		curKbps = next
		abrMu.Unlock()
		if changed {
			if ctrl := sess.getControl(); ctrl != nil {
				ctrl.SetBitrate(next)
			}
		}
	}

	stepUp := func() {
		abrMu.Lock()
		now := time.Now()
		if now.Sub(lastUpAt) < 6*time.Second {
			abrMu.Unlock()
			return
		}
		lastUpAt = now
		next := min(maxKbps, (curKbps*5)/4)
		changed := next != curKbps
		curKbps = next
		abrMu.Unlock()
		if changed {
			if ctrl := sess.getControl(); ctrl != nil {
				ctrl.SetBitrate(next)
			}
		}
	}

	// Read RTCP feedback (PLI/FIR/ReceiverReport) for immediate IDR and loss-based ABR.
	go func() {
		buf := make([]byte, 1500)
		for {
			n, _, rerr := rtpSender.Read(buf)
			if rerr != nil {
				return
			}
			pkts, perr := rtcp.Unmarshal(buf[:n])
			if perr != nil {
				continue
			}
			for _, pkt := range pkts {
				switch p := pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					if ctrl := sess.getControl(); ctrl != nil {
						ctrl.ForceKeyframe()
					}
					abrMu.Lock()
					now := time.Now()
					if now.Sub(pliWindowAt) > 3*time.Second {
						pliWindowAt = now
						pliCount = 1
					} else {
						pliCount++
					}
					burst := pliCount >= 2
					abrMu.Unlock()
					if burst {
						stepDown()
					}
				case *rtcp.ReceiverReport:
					for _, r := range p.Reports {
						if r.FractionLost > 5 { // > ~2% packet loss
							stepDown()
							break
						}
					}
				}
			}
		}
	}()

	// Handle DataChannel input, client RTT/loss telemetry, blur, and keyframe requests.
	inputCh := make(chan UnifiedInput, 128)
	go func() {
		defer releaseHeldInput()
		for {
			select {
			case <-sctx.Done():
				return
			case ev := <-inputCh:
				inputSess.Track(ev)
				ictx, icancel := context.WithTimeout(sctx, 4*time.Second)
				_ = e.SendInput(ictx, ev)
				icancel()
			}
		}
	}()

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if sctx.Err() != nil || !msg.IsString || len(msg.Data) > maxWebRTCDataChannelMsg {
				return
			}
			var raw struct {
				Type       string   `json:"type"`
				RTTMs      float64  `json:"rttMs"`
				LossPct    float64  `json:"lossPct"`
				X          *float64 `json:"x"`
				Y          *float64 `json:"y"`
				NX         *float64 `json:"nx"`
				NY         *float64 `json:"ny"`
				Button     string   `json:"button"`
				ClickCount int      `json:"clickCount"`
				DX         float64  `json:"dx"`
				DY         float64  `json:"dy"`
				DeltaX     float64  `json:"deltaX"`
				DeltaY     float64  `json:"deltaY"`
				Key        string   `json:"key"`
				Code       string   `json:"code"`
				Shift      bool     `json:"shift"`
				Ctrl       bool     `json:"ctrl"`
				Alt        bool     `json:"alt"`
				Meta       bool     `json:"meta"`
				Text       string   `json:"text"`
			}
			if json.Unmarshal(msg.Data, &raw) != nil {
				return
			}
			switch strings.ToLower(raw.Type) {
			case "keyframe":
				if ctrl := sess.getControl(); ctrl != nil {
					ctrl.ForceKeyframe()
				}
				return
			case "blur":
				for _, rel := range inputSess.ReleaseEvents() {
					select {
					case inputCh <- rel:
					case <-sctx.Done():
						return
					}
				}
				return
			case "stats":
				if raw.LossPct > 1.5 || raw.RTTMs > 120 {
					stepDown()
				} else if raw.LossPct <= 0.2 && raw.RTTMs > 0 && raw.RTTMs < 70 {
					stepUp()
				} else {
					abrMu.Lock()
					lastUpAt = time.Now()
					abrMu.Unlock()
				}
				return
			}
			if e.streamInputDisabled.Load() {
				return
			}
			ev := UnifiedInput{
				Kind:       raw.Type,
				X:          raw.X,
				Y:          raw.Y,
				NX:         raw.NX,
				NY:         raw.NY,
				Button:     raw.Button,
				ClickCount: raw.ClickCount,
				DX:         raw.DX,
				DY:         raw.DY,
				DeltaX:     raw.DeltaX,
				DeltaY:     raw.DeltaY,
				Key:        raw.Key,
				Code:       raw.Code,
				Shift:      raw.Shift,
				Ctrl:       raw.Ctrl,
				Alt:        raw.Alt,
				Meta:       raw.Meta,
				Text:       raw.Text,
			}
			select {
			case inputCh <- ev:
			default:
				if !strings.EqualFold(ev.Kind, "move") {
					select {
					case inputCh <- ev:
					case <-sctx.Done():
					}
				}
			}
		})
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			reconnected := sess.markConnected()
			if reconnected {
				if ctrl := sess.getControl(); ctrl != nil {
					ctrl.ForceKeyframe()
				}
			}
		case webrtc.PeerConnectionStateDisconnected:
			// Release held modifiers/buttons immediately, but tolerate transient disconnects
			// for a grace window before tearing down the PeerConnection.
			go releaseHeldInput()
			sess.setDisconnectTimer(time.AfterFunc(e.webrtcDisconnectGraceDuration(), func() {
				if pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					cleanup()
				}
			}))
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			cleanup()
		}
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  sdpOffer,
	}); err != nil {
		cleanup()
		return nil, err
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		cleanup()
		return nil, err
	}
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		cleanup()
		return nil, err
	}
	select {
	case <-gatherComplete:
	case <-sctx.Done():
		cleanup()
		return nil, sctx.Err()
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	}

	if sctx.Err() != nil {
		cleanup()
		return nil, sctx.Err()
	}

	localDesc := pc.LocalDescription()
	if localDesc == nil {
		cleanup()
		return nil, errors.New("webrtc local description unavailable")
	}

	preset := presetFromParams(fps, maxDim, bitrate)
	initDur := time.Second / time.Duration(max(1, fps))
	if initDur <= 0 {
		initDur = time.Second / 60
	}
	var frameDurNanos atomic.Int64
	frameDurNanos.Store(int64(initDur))

	backendName := "pion/ffmpeg"
	if nativeCaptureAvailable() {
		backendName = "pion/sck"
	}

	// Defer SubscribeVideoStream until PeerConnectionStateConnected so the initial static-screen
	// IDR is never dropped into a pre-DTLS RTP sender.
	go func() {
		defer cleanup()
		select {
		case <-sess.connectedCh:
		case <-sctx.Done():
			return
		}
		_ = e.SubscribeVideoStream(
			sctx,
			preset,
			"h264",
			func(m H264Meta) error {
				if m.FPS > 0 {
					frameDurNanos.Store(int64(time.Second / time.Duration(m.FPS)))
				}
				return nil
			},
			func(ctrl StreamControl) {
				sess.setControl(ctrl)
				if bitrate > 0 {
					ctrl.SetBitrate(min(maxKbps, max(minKbps, bitrate/1000)))
				}
			},
			func(chunk H264Chunk) error {
				if sctx.Err() != nil {
					return sctx.Err()
				}
				return track.WriteSample(media.Sample{
					Data:     chunk.Data,
					Duration: time.Duration(frameDurNanos.Load()),
				})
			},
		)
	}()

	return &StreamOfferResult{
		SDP:     localDesc.SDP,
		Session: id,
		Codec:   "h264",
		Backend: backendName,
	}, nil
}

func presetFromParams(fps, maxDim, bitrate int) string {
	switch {
	case maxDim >= 3000 || bitrate >= 25_000_000:
		return "ultra"
	case maxDim >= 2000 || fps >= 45 || bitrate >= 12_000_000:
		return "high"
	case maxDim >= 1200 || fps >= 24:
		return "medium"
	default:
		return "low"
	}
}

func (e *Engine) closePionSession(session string) {
	if session == "" {
		e.closeAllPionSessions(false)
		return
	}
	e.webrtcMu.Lock()
	s := e.webrtcSessions[session]
	delete(e.webrtcSessions, session)
	e.webrtcMu.Unlock()
	if s != nil {
		s.close()
	}
}

func (e *Engine) closeAllPionSessions(markClosed bool) {
	e.webrtcMu.Lock()
	if markClosed {
		e.webrtcClosed = true
	}
	all := make([]*nativeWebRTCSession, 0, len(e.webrtcSessions))
	for k, s := range e.webrtcSessions {
		all = append(all, s)
		delete(e.webrtcSessions, k)
	}
	e.webrtcMu.Unlock()
	for _, s := range all {
		s.close()
	}
}
