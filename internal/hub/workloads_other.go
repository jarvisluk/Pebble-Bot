//go:build windows

package hub

func isLocalPIDAlive(pid int) bool {
	return pid > 0
}
