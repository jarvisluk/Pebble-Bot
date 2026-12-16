//go:build !darwin || !cgo

package desktop

import "context"

func startNativeAudioCapture(_ context.Context, _ func(ptsUs uint64, pcm16le []byte)) error {
	return ErrAudioUnavailable
}
