//go:build windows

package syncstress

import "time"

func readProcessCPUTime() time.Duration {
	return 0
}
