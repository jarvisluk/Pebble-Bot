package scheduler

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
