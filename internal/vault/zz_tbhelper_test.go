package vault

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
func tbDrop1[T any](_ T, err error) error { return err }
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
