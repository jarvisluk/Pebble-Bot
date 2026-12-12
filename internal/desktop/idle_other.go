//go:build !darwin || !cgo

package desktop

import "time"

func nativePhysicalUserIdleDuration() (time.Duration, bool) {
	return 0, false
}
