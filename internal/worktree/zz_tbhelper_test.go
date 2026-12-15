package worktree

import "testing"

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
func tbDrop1[T any](_ T, err error) error { return err }
