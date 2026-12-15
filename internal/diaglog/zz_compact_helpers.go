package diaglog

func zzIf(c bool, fn func()) {
	if c {
		fn()
	}
}
