package project

import (
	"bot-hub/internal/testenv"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	initProjectGitFixtureEnv()
	code := m.Run()
	cleanupProjectGitFixtures()
	os.Exit(code)
}
