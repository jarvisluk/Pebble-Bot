//go:build !darwin && !linux && !windows

package intranet

import "context"

func listOSListeningPorts(_ context.Context) []rawListeningPort {
	return nil
}
