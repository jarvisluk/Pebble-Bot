package pebbleapi

func zzIf(c bool, fn func()) {
	if c {
		fn()
	}
}
func zzSet[T any](c bool, dst *T, v T) {
	if c {
		*dst = v
	}
}
