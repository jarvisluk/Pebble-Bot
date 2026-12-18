package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

const (
	V2AudioWireVersion  uint8  = 0x02
	V2AudioCodecPCM16LE uint8  = 0x01
	V2AudioHeaderLen           = 16
	V2AudioSampleRate   uint32 = 24000
	V2AudioChannels     uint8  = 1
)

var ErrAudioUnavailable = errors.New("system audio capture is unavailable on this host")

type AudioFrameV2 struct {
	Version    uint8
	Codec      uint8
	Channels   uint8
	SampleRate uint32
	PTSUs      uint64
	PCM16LE    []byte
}

func EncodeV2AudioFrame(channels uint8, sampleRate uint32, ptsUs uint64, pcm16le []byte) []byte {
	if channels == 0 {
		channels = V2AudioChannels
	}
	if sampleRate == 0 {
		sampleRate = V2AudioSampleRate
	}
	buf := make([]byte, V2AudioHeaderLen+len(pcm16le))
	buf[0] = V2AudioWireVersion
	buf[1] = V2AudioCodecPCM16LE
	buf[2] = channels
	buf[3] = 0x00
	binary.BigEndian.PutUint32(buf[4:8], sampleRate)
	binary.BigEndian.PutUint64(buf[8:16], ptsUs)
	copy(buf[V2AudioHeaderLen:], pcm16le)
	return buf
}

func DecodeV2AudioFrame(raw []byte) (AudioFrameV2, error) {
	if len(raw) < V2AudioHeaderLen {
		return AudioFrameV2{}, fmt.Errorf("audio v2 frame truncated: %d < %d", len(raw), V2AudioHeaderLen)
	}
	if raw[0] != V2AudioWireVersion {
		return AudioFrameV2{}, fmt.Errorf("audio v2 frame unsupported version: 0x%02x", raw[0])
	}
	if raw[1] != V2AudioCodecPCM16LE {
		return AudioFrameV2{}, fmt.Errorf("audio v2 frame unsupported codec: 0x%02x", raw[1])
	}
	return AudioFrameV2{
		Version:    raw[0],
		Codec:      raw[1],
		Channels:   raw[2],
		SampleRate: binary.BigEndian.Uint32(raw[4:8]),
		PTSUs:      binary.BigEndian.Uint64(raw[8:16]),
		PCM16LE:    raw[V2AudioHeaderLen:],
	}, nil
}

type AudioCaptureFn func(ctx context.Context, onFrame func(ptsUs uint64, pcm16le []byte)) error

type audioSub struct {
	id uint64
	ch chan []byte
}

type AudioHub struct {
	mu        sync.RWMutex
	nextID    uint64
	subs      map[uint64]*audioSub
	captureFn AudioCaptureFn
	cancel    context.CancelFunc
	done      chan struct{}
	lastErr   error
}

func NewAudioHub(captureFn AudioCaptureFn) *AudioHub {
	if captureFn == nil {
		captureFn = startNativeAudioCapture
	}
	return &AudioHub{
		subs:      make(map[uint64]*audioSub),
		captureFn: captureFn,
	}
}

func (h *AudioHub) SubscriberCount() int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

func (h *AudioHub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	cancel := h.cancel
	h.cancel = nil
	for id, sub := range h.subs {
		delete(h.subs, id)
		close(sub.ch)
	}
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (h *AudioHub) Subscribe(ctx context.Context, onWireFrame func(frame []byte) error) error {
	if h == nil || h.captureFn == nil {
		return ErrAudioUnavailable
	}
	sub := &audioSub{ch: make(chan []byte, 32)}
	h.mu.Lock()
	h.nextID++
	sub.id = h.nextID
	h.subs[sub.id] = sub
	if h.cancel == nil {
		prevDone := h.done
		cctx, ccancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		h.cancel = ccancel
		h.done = done
		h.lastErr = nil
		go h.runCapture(cctx, prevDone, done)
	}
	done := h.done
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.subs, sub.id)
		var cancel context.CancelFunc
		if len(h.subs) == 0 && h.cancel != nil {
			cancel = h.cancel
			h.cancel = nil
		}
		h.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			h.mu.Lock()
			err := h.lastErr
			h.mu.Unlock()
			if err != nil {
				return err
			}
			return ErrAudioUnavailable
		case frame, ok := <-sub.ch:
			if !ok {
				return nil
			}
			if onWireFrame != nil {
				if err := onWireFrame(frame); err != nil {
					return err
				}
			}
		}
	}
}

func (h *AudioHub) runCapture(ctx context.Context, prevDone, done chan struct{}) {
	defer close(done)
	if prevDone != nil {
		select {
		case <-prevDone:
		case <-ctx.Done():
			return
		}
	}
	err := h.captureFn(ctx, func(ptsUs uint64, pcm16le []byte) {
		if len(pcm16le) == 0 {
			return
		}
		h.mu.RLock()
		if len(h.subs) == 0 {
			h.mu.RUnlock()
			return
		}
		wire := EncodeV2AudioFrame(V2AudioChannels, V2AudioSampleRate, ptsUs, pcm16le)
		for _, sub := range h.subs {
			select {
			case sub.ch <- wire:
			default:
				// Drop oldest frame for slow subscriber to keep audio real-time.
				select {
				case <-sub.ch:
				default:
				}
				select {
				case sub.ch <- wire:
				default:
				}
			}
		}
		h.mu.RUnlock()
	})
	h.mu.Lock()
	if ctx.Err() == nil {
		h.lastErr = err
	}
	if h.done == done {
		h.cancel = nil
	}
	h.mu.Unlock()
}
