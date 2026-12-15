package desktop

import (
	"testing"
	"time"
)

func tbMust(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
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
func tbLazyErrF(t testing.TB, cond bool, format string, argsFn func() []any) {
	t.Helper()
	if cond {
		t.Errorf(format, argsFn()...)
	}
}
func tbIf(cond bool, fn func()) {
	if cond {
		fn()
	}
}
func tbDrop1[T any](_ T, err error) error { return err }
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
func tbVal2[A, B any](a A, b B, err error) func(testing.TB, ...string) (A, B) {
	return func(t testing.TB, msg ...string) (A, B) {
		t.Helper()
		if err != nil {
			if len(msg) > 0 {
				t.Fatalf(msg[0], err)
			}
			t.Fatal(err)
		}
		return a, b
	}
}
func tbGotEq[T comparable](t testing.TB, got, want T, format string) {
	t.Helper()
	if got != want {
		t.Fatalf(format, got)
	}
}
func tbDurLt(t testing.TB, got, limit time.Duration, format string) {
	t.Helper()
	if got >= limit {
		t.Fatalf(format, got)
	}
}
func tbDurLe(t testing.TB, got, limit time.Duration, format string) {
	t.Helper()
	if got > limit {
		t.Fatalf(format, got)
	}
}
