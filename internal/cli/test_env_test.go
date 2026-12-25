package cli

import (
	"bot-hub/internal/testenv"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	// Allow subprocess tests to re-exec the compiled test binary as runner-daemon
	// without rebuilding ../../cmd/pebble on every test run.
	if len(os.Args) > 1 && os.Args[1] == "runner-daemon" {
		cwd, _ := os.Getwd()
		os.Exit(runRunnerDaemon(os.Args[2:], cwd, os.Stderr))
	}
	os.Exit(m.Run())
}
