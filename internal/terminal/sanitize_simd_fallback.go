//go:build !cgo || purego || (!arm64 && !amd64)

package terminal

func isAlreadyCleanANSI(s string) bool {
	return isAlreadyCleanANSIGo(s)
}

func stripANSISinglePass(raw string) (string, bool) {
	return stripANSISinglePassGo(raw)
}
