package intranet

func zzSet[T any](c bool, dst *T, v T) {
	if c {
		*dst = v
	}
}
