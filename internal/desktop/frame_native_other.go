//go:build !darwin || !cgo

package desktop

import "context"

func captureNativeMacFrame(_ context.Context, _ []string, _ uint32, _ string, _, _ int) (*FrameResult, bool, error) {
	return nil, false, nil
}
