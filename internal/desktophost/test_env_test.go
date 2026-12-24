package desktophost

import (
	"bot-hub/internal/testenv"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	os.Exit(m.Run())
}
