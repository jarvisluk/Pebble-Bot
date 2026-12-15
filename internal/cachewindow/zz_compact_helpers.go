package cachewindow

func zzIf(c bool, fn func()) {
	if c {
		fn()
	}
}
func zzPick[T any](c bool, a, b T) T {
	if c {
		return a
	}
	return b
}
func zzSet[T any](c bool, dst *T, v T) {
	if c {
		*dst = v
	}
}
