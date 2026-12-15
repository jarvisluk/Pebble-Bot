package syncer_test

import "testing"

func tbMust(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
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
func tbDrop2[A, B any](_ A, _ B, err error) error { return err }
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
