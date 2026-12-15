package secretstore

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
