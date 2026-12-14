package browser

import (
	"context"
	"net"
	"net/url"
	"strings"
	"testing"
)

func TestResolveOptionsEnvPrecedence(t *testing.T) {
	t.Setenv("AGENT_BROWSER_SESSION", "legacy-sess")
	t.Setenv("PEBBLE_BROWSER_SESSION", "native-sess")
	t.Setenv("AGENT_BROWSER_PROFILE", "/tmp/legacy-prof")
	t.Setenv("PEBBLE_BROWSER_PROFILE", "")
	t.Setenv("PEBBLE_BROWSER_CDP", "9222")

	got := ResolveOptions(Options{})
	if got.Session != "native-sess" {
		t.Fatalf("Session = %q, want native-sess", got.Session)
	}
	if got.Profile != "/tmp/legacy-prof" {
		t.Fatalf("Profile = %q, want /tmp/legacy-prof", got.Profile)
	}
	if got.CDPEndpoint != "9222" {
		t.Fatalf("CDPEndpoint = %q, want 9222", got.CDPEndpoint)
	}

	explicit := ResolveOptions(Options{Session: "custom", Profile: "/tmp/custom"})
	if explicit.Session != "custom" || explicit.Profile != "/tmp/custom" {
		t.Fatalf("explicit options should not be overridden: %+v", explicit)
	}
}

func TestSessionStatePersistenceAndClose(t *testing.T) {
	dir := t.TempDir()
	st := &SessionState{
		Session:  "bot-ops",
		Owned:    false,
		HTTPBase: (&url.URL{Scheme: "http", Host: net.JoinHostPort(loopbackIP, "9222")}).String(),
		TargetID: "T1",
		Refs: map[string]RefEntry{
			"@e1": {Ref: "@e1", BackendDOMNodeID: 42, Role: "button", Name: "Submit"},
		},
	}
	if err := SaveSessionState(dir, st); err != nil {
		t.Fatalf("SaveSessionState: %v", err)
	}

	loaded, err := LoadSessionState(dir, "bot-ops")
	if err != nil || loaded == nil {
		t.Fatalf("LoadSessionState: err=%v loaded=%v", err, loaded)
	}
	if loaded.TargetID != "T1" || loaded.Refs["@e1"].BackendDOMNodeID != 42 {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}

	list, err := ListSessions(dir)
	if err != nil || len(list) != 1 || list[0].Session != "bot-ops" {
		t.Fatalf("ListSessions: err=%v list=%+v", err, list)
	}

	if err := CloseSessionInDir(context.Background(), dir, "bot-ops"); err != nil {
		t.Fatalf("CloseSessionInDir: %v", err)
	}
	after, err := LoadSessionState(dir, "bot-ops")
	if err != nil || after != nil {
		t.Fatalf("expected nil after close, got after=%+v err=%v", after, err)
	}
}

func TestCDPHTTPBase(t *testing.T) {
	want := (&url.URL{Scheme: "http", Host: net.JoinHostPort(loopbackIP, "9222")}).String()
	cases := []struct {
		in   string
		want string
	}{
		{"9222", want},
		{net.JoinHostPort(loopbackIP, "9222"), want},
		{want + "/", want},
		{(&url.URL{Scheme: "ws", Host: net.JoinHostPort(loopbackIP, "9222"), Path: "/devtools/browser/abc"}).String(), want},
	}
	for _, tc := range cases {
		if got := cdpHTTPBase(tc.in); got != tc.want {
			t.Errorf("cdpHTTPBase(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseCDPKeyCombo(t *testing.T) {
	key, code, vk, mods, text := parseCDPKeyCombo("Control+Shift+a")
	if key != "a" || code != "KeyA" || vk != 'A' || mods != (2|8) || text != "a" {
		t.Fatalf("Control+Shift+a -> (%q, %q, %d, %d, %q)", key, code, vk, mods, text)
	}
	key, code, vk, mods, text = parseCDPKeyCombo("Enter")
	if key != "Enter" || code != "Enter" || vk != 13 || mods != 0 || text != "\r" {
		t.Fatalf("Enter -> (%q, %q, %d, %d, %q)", key, code, vk, mods, text)
	}
	key, code, vk, mods, _ = parseCDPKeyCombo("Meta+l")
	if key != "l" || code != "KeyL" || vk != 'L' || mods != 4 {
		t.Fatalf("Meta+l -> (%q, %q, %d, %d)", key, code, vk, mods)
	}
}

func TestFormatAXTree(t *testing.T) {
	nodes := []axNode{
		{
			NodeID:   "root",
			Role:     &axValue{Type: "role", Value: "RootWebArea"},
			Name:     &axValue{Type: "string", Value: "Login"},
			ChildIDs: []string{"h1", "input1", "btn1", "ignoredBtn"},
		},
		{
			NodeID:           "h1",
			Role:             &axValue{Type: "role", Value: "heading"},
			Name:             &axValue{Type: "string", Value: "Sign In"},
			BackendDOMNodeID: 10,
		},
		{
			NodeID:           "input1",
			Role:             &axValue{Type: "role", Value: "textbox"},
			Name:             &axValue{Type: "string", Value: "Email"},
			Value:            &axValue{Type: "string", Value: "a@b.com"},
			BackendDOMNodeID: 11,
		},
		{
			NodeID:           "btn1",
			Role:             &axValue{Type: "role", Value: "button"},
			Name:             &axValue{Type: "string", Value: "Continue"},
			BackendDOMNodeID: 12,
		},
		{
			NodeID:           "ignoredBtn",
			Ignored:          true,
			Role:             &axValue{Type: "role", Value: "button"},
			Name:             &axValue{Type: "string", Value: "Hidden"},
			BackendDOMNodeID: 13,
		},
	}

	tree, refs := formatAXTree(nodes, "Login", "https://example.com/login", SnapshotOptions{
		InteractiveOnly: true,
		Compact:         true,
	})
	if len(refs) != 2 {
		t.Fatalf("expected 2 interactive refs, got %d (%+v)", len(refs), refs)
	}
	if refs["@e1"].BackendDOMNodeID != 11 || refs["@e2"].BackendDOMNodeID != 12 {
		t.Fatalf("unexpected ref mapping: %+v", refs)
	}
	if strings.Contains(tree, "Sign In") || strings.Contains(tree, "Hidden") {
		t.Fatalf("interactive-only tree should omit heading and ignored nodes:\n%s", tree)
	}
	if !strings.Contains(tree, `@e1 [textbox] "Email" value="a@b.com"`) || !strings.Contains(tree, `@e2 [button] "Continue"`) {
		t.Fatalf("unexpected interactive tree:\n%s", tree)
	}

	fullTree, _ := formatAXTree(nodes, "Login", "https://example.com/login", SnapshotOptions{})
	if !strings.Contains(fullTree, `[heading] "Sign In"`) {
		t.Fatalf("full tree should include structural heading:\n%s", fullTree)
	}
}
