//go:build !windows

package runnerd

import (
	"strings"
	"testing"
)

func TestSystemdRunnerScopeUnitUnique(t *testing.T) {
	u1 := systemdRunnerScopeUnit("/tmp/pebble/state")
	u2 := systemdRunnerScopeUnit("/tmp/pebble/state")
	if !strings.HasPrefix(u1, "pebble-runner-") || !strings.HasPrefix(u2, "pebble-runner-") {
		t.Fatalf("unexpected unit names: %q, %q", u1, u2)
	}
	if u1 == u2 {
		t.Fatalf("expected unique transient scope unit names per spawn, both were %q", u1)
	}
}
