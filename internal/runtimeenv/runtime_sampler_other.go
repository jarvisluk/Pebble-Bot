//go:build !linux && !darwin

package runtimeenv

func readSelfRSSBytes() uint64 {
	return 0
}

func readProcessRSSBytes(pid int) uint64 {
	return 0
}

func readSelfFDUsage() (openFDs int, maxFDs uint64) {
	return 0, 0
}
