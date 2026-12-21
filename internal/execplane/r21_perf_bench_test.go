package execplane

import "testing"

func BenchmarkR21_BuildMeshShellCommandWithEnv(b *testing.B) {
	env := map[string]string{
		"PEBBLE_BOT_ID":    "bot-alpha",
		"PEBBLE_TASK_ID":   "task-12345",
		"PEBBLE_WORKSPACE": "/tmp/ws",
		"NODE_ENV":         "production",
		"CI":               "1",
		"HOME":             "/Users/test",
		"PATH":             "/usr/bin:/bin",
		"LANG":             "en_US.UTF-8",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := buildMeshShellCommandWithEnv("echo ok", env); err != nil {
			b.Fatal(err)
		}
	}
}

func TestR21_BuildMeshShellCommandWithEnvValidation(t *testing.T) {
	valid := map[string]string{"FOO": "bar", "_BAZ_1": "a'b", "A1": "2"}
	got, err := buildMeshShellCommandWithEnv("ls", valid)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "export A1='2' FOO='bar' _BAZ_1='a'\\''b'; ls"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, bad := range []string{"", "1ABC", "FOO-BAR", "FOO=BAR", "FOO;rm", "FOO BAR", "ü"} {
		if _, err := buildMeshShellCommandWithEnv("ls", map[string]string{bad: "x"}); err == nil {
			t.Fatalf("expected error for invalid env key %q", bad)
		}
	}
}
