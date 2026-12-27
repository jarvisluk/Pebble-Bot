package protocol

import "testing"

func TestChatOutboxAndLiveTurnAnchorCapabilitiesAdvertised(t *testing.T) {
	caps := ServerCapabilities(false)
	if !HasCapability(caps, CapChatClientMsgIDEcho) {
		t.Fatalf("expected capability %q in ServerCapabilities, got %v", CapChatClientMsgIDEcho, caps)
	}
	if !HasCapability(caps, CapChatLiveTurnAnchor) {
		t.Fatalf("expected capability %q in ServerCapabilities, got %v", CapChatLiveTurnAnchor, caps)
	}
	info := BuildServerInfo(true)
	if !HasCapability(info.Capabilities, CapChatClientMsgIDEcho) || !HasCapability(info.Capabilities, CapChatLiveTurnAnchor) {
		t.Fatalf("expected chat capabilities in BuildServerInfo, got %v", info.Capabilities)
	}
}
