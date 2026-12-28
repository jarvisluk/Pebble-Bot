package channel

import (
	"bot-hub/internal/testenv"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	initGitFixtureEnv()
	code := m.Run()
	cleanupGitFixtures()
	os.Exit(code)
}
