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
	tbFailIf(t, got.Session != "native-sess", "Session = %q, want native-sess", got.Session)
	tbFailIf(t, got.Profile != "/tmp/legacy-prof", "Profile = %q, want /tmp/legacy-prof", got.Profile)
	tbFailIf(t, got.CDPEndpoint != "9222", "CDPEndpoint = %q, want 9222", got.CDPEndpoint)
	explicit := ResolveOptions(Options{Session: "custom", Profile: "/tmp/custom"})
	tbFailIf(t, explicit.Session != "custom" || explicit.Profile != "/tmp/custom", "explicit options should not be overridden: %+v", explicit)
}
func TestSessionStatePersistenceAndClose(t *testing.T) {
	dir, st := t.TempDir(), &SessionState{Session: "bot-ops", Owned: false, HTTPBase: (&url.URL{Scheme: "http", Host: net.JoinHostPort(loopbackIP, "9222")}).String(), TargetID: "T1", Refs: map[string]RefEntry{"@e1": {Ref: "@e1", BackendDOMNodeID: 42, Role: "button", Name: "Submit"}}}
	tbMustf(t, SaveSessionState(dir, st), "SaveSessionState: %v")
	loaded, err := LoadSessionState(dir, "bot-ops")
	tbFailIf(t, err != nil || loaded == nil, "LoadSessionState: err=%v loaded=%v", err, loaded)
	tbFailIf(t, loaded.TargetID != "T1" || loaded.Refs["@e1"].BackendDOMNodeID != 42, "loaded mismatch: %+v", loaded)
	list, err := ListSessions(dir)
	tbFailIf(t, err != nil || len(list) != 1 || list[0].Session != "bot-ops", "ListSessions: err=%v list=%+v", err, list)
	tbMustf(t, CloseSessionInDir(context.Background(), dir, "bot-ops"), "CloseSessionInDir: %v")
	after, err := LoadSessionState(dir, "bot-ops")
	tbFailIf(t, err != nil || after != nil, "expected nil after close, got after=%+v err=%v", after, err)
}
func TestCDPHTTPBase(t *testing.T) {
	want := (&url.URL{Scheme: "http", Host: net.JoinHostPort(loopbackIP, "9222")}).String()
	cases := []struct {
		in, want string
	}{{"9222", want}, {net.JoinHostPort(loopbackIP, "9222"), want}, {want + "/", want}, {(&url.URL{Scheme: "ws", Host: net.JoinHostPort(loopbackIP, "9222"), Path: "/devtools/browser/abc"}).String(), want}}
	for _, tc := range cases {
		if got := cdpHTTPBase(tc.in); got != tc.want {
			t.Errorf("cdpHTTPBase(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
func TestParseCDPKeyCombo(t *testing.T) {
	key, code, vk, mods, text := parseCDPKeyCombo("Control+Shift+a")
	tbFailIf(t, key != "a" || code != "KeyA" || vk != 'A' || mods != (2|8) || text != "a", "Control+Shift+a -> (%q, %q, %d, %d, %q)", key, code, vk, mods, text)
	key, code, vk, mods, text = parseCDPKeyCombo("Enter")
	tbFailIf(t, key != "Enter" || code != "Enter" || vk != 13 || mods != 0 || text != "\r", "Enter -> (%q, %q, %d, %d, %q)", key, code, vk, mods, text)
	key, code, vk, mods, _ = parseCDPKeyCombo("Meta+l")
	tbFailIf(t, key != "l" || code != "KeyL" || vk != 'L' || mods != 4, "Meta+l -> (%q, %q, %d, %d)", key, code, vk, mods)
}
func TestFormatAXTree(t *testing.T) {
	nodes := []axNode{{NodeID: "root", Role: &axValue{Type: "role", Value: "RootWebArea"}, Name: &axValue{Type: "string", Value: "Login"}, ChildIDs: []string{"h1", "input1", "btn1", "ignoredBtn"}}, {NodeID: "h1", Role: &axValue{Type: "role", Value: "heading"}, Name: &axValue{Type: "string", Value: "Sign In"}, BackendDOMNodeID: 10}, {NodeID: "input1", Role: &axValue{Type: "role", Value: "textbox"}, Name: &axValue{Type: "string", Value: "Email"}, Value: &axValue{Type: "string", Value: "a@b.com"}, BackendDOMNodeID: 11}, {NodeID: "btn1", Role: &axValue{Type: "role", Value: "button"}, Name: &axValue{Type: "string", Value: "Continue"}, BackendDOMNodeID: 12}, {NodeID: "ignoredBtn", Ignored: true, Role: &axValue{Type: "role", Value: "button"}, Name: &axValue{Type: "string", Value: "Hidden"}, BackendDOMNodeID: 13}}
	tree, refs := formatAXTree(nodes, "Login", "https://example.com/login", SnapshotOptions{InteractiveOnly: true, Compact: true})
	tbFailIf(t, len(refs) != 2, "expected 2 interactive refs, got %d (%+v)", len(refs), refs)
	tbFailIf(t, refs["@e1"].BackendDOMNodeID != 11 || refs["@e2"].BackendDOMNodeID != 12, "unexpected ref mapping: %+v", refs)
	tbFailIf(t, strings.Contains(tree, "Sign In") || strings.Contains(tree, "Hidden"), "interactive-only tree should omit heading and ignored nodes:\n%s", tree)
	tbFailIf(t, !strings.Contains(tree, `@e1 [textbox] "Email" value="a@b.com"`) || !strings.Contains(tree, `@e2 [button] "Continue"`), "unexpected interactive tree:\n%s", tree)
	fullTree, _ := formatAXTree(nodes, "Login", "https://example.com/login", SnapshotOptions{})
	tbFailIf(t, !strings.Contains(fullTree, `[heading] "Sign In"`), "full tree should include structural heading:\n%s", fullTree)
}
