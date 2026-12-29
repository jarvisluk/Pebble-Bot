package mcp

import (
	"bot-hub/internal/testenv"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	tmpHome, err := os.MkdirTemp("", "pebble-mcp-test-home-*")
	if err == nil {
		_ = os.Setenv("HOME", tmpHome)
		_ = os.Setenv("USERPROFILE", tmpHome)
	}
	code := m.Run()
	if tmpHome != "" {
		_ = os.RemoveAll(tmpHome)
	}
	os.Exit(code)
}
