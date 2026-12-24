package main

import (
	"reflect"
	"testing"
)

func TestParseDesktopLaunchArgs(t *testing.T) {
	hidden, cliArgs := parseDesktopLaunchArgs([]string{"--background"})
	if !hidden || len(cliArgs) != 0 {
		t.Fatalf("got hidden=%v cliArgs=%v, want hidden=true cliArgs=[]", hidden, cliArgs)
	}
	hidden, cliArgs = parseDesktopLaunchArgs([]string{"-psn_0_12345", "--hidden"})
	if !hidden || len(cliArgs) != 0 {
		t.Fatalf("got hidden=%v cliArgs=%v, want hidden=true cliArgs=[]", hidden, cliArgs)
	}
	hidden, cliArgs = parseDesktopLaunchArgs([]string{"--start-hidden"})
	if !hidden || len(cliArgs) != 0 {
		t.Fatalf("got hidden=%v cliArgs=%v, want hidden=true cliArgs=[]", hidden, cliArgs)
	}
	hidden, cliArgs = parseDesktopLaunchArgs([]string{"status", "--json"})
	if hidden || !reflect.DeepEqual(cliArgs, []string{"status", "--json"}) {
		t.Fatalf("got hidden=%v cliArgs=%v", hidden, cliArgs)
	}
}

func TestAutostartPrefsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if p := loadAutostartPrefs(dir); !p.StartWithoutWindow {
		t.Fatal("expected default StartWithoutWindow=true")
	}
	if err := saveAutostartPrefs(dir, autostartPrefs{StartWithoutWindow: false}); err != nil {
		t.Fatalf("saveAutostartPrefs: %v", err)
	}
	if p := loadAutostartPrefs(dir); p.StartWithoutWindow {
		t.Fatal("expected persisted StartWithoutWindow=false")
	}
}

func TestFormatAutostartExecLine(t *testing.T) {
	if got := formatAutostartExecLine(`/usr/bin/pebble`, true); got != `"/usr/bin/pebble" --background` {
		t.Fatalf("got %q", got)
	}
	if got := formatAutostartExecLine(`/usr/bin/pebble`, false); got != `"/usr/bin/pebble"` {
		t.Fatalf("got %q", got)
	}
}
