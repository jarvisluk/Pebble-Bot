package web

import "testing"

func tbFailIf(t testing.TB, cond bool, format string, args ...any) {
	t.Helper()
	if cond {
		t.Fatalf(format, args...)
	}
}
func tbFailNowIf(t testing.TB, cond bool, args ...any) {
	t.Helper()
	if cond {
		t.Fatal(args...)
	}
}
func tbErrIf(t testing.TB, cond bool, format string, args ...any) {
	t.Helper()
	if cond {
		t.Errorf(format, args...)
	}
}
func tbErrNowIf(t testing.TB, cond bool, args ...any) {
	t.Helper()
	if cond {
		t.Error(args...)
	}
}
