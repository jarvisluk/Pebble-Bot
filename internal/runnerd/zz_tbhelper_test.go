package runnerd

import "testing"

func tbMustf(t testing.TB, err error, format string, args ...any) {
	t.Helper()
	if err != nil {
		t.Fatalf(format, append(args, err)...)
	}
}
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
func tbLazyF(t testing.TB, cond bool, format string, argsFn func() []any) {
	t.Helper()
	if cond {
		t.Fatalf(format, argsFn()...)
	}
}
func tbIf(cond bool, fn func()) {
	if cond {
		fn()
	}
}
func tbVal[T any](v T, err error) func(testing.TB, ...string) T {
	return func(t testing.TB, msg ...string) T {
		t.Helper()
		if err != nil {
			if len(msg) > 0 {
				t.Fatalf(msg[0], err)
			}
			t.Fatal(err)
		}
		return v
	}
}
