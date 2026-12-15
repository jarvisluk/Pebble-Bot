package diaglog

import "testing"

func tbFailIf(t testing.TB, cond bool, format string, args ...any) {
	t.Helper()
	if cond {
		t.Fatalf(format, args...)
	}
}
func tbLazyF(t testing.TB, cond bool, format string, argsFn func() []any) {
	t.Helper()
	if cond {
		t.Fatalf(format, argsFn()...)
	}
}
