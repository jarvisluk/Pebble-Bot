package protocol

import "testing"

func TestChatOutboxAndLiveTurnAnchorCapabilitiesAdvertised(t *testing.T) {
	caps := ServerCapabilities(false)
	for _, want := range []string{
		CapChatClientMsgIDEcho,
		CapChatLiveTurnAnchor,
		CapChatMessagePagination,
		CapChatReadSync,
		CapChatGlobalSearch,
	} {
		if !HasCapability(caps, want) {
			t.Fatalf("expected capability %q in ServerCapabilities, got %v", want, caps)
		}
	}
	info := BuildServerInfo(true)
	for _, want := range []string{
		CapChatClientMsgIDEcho,
		CapChatLiveTurnAnchor,
		CapChatMessagePagination,
		CapChatReadSync,
		CapChatGlobalSearch,
	} {
		if !HasCapability(info.Capabilities, want) {
			t.Fatalf("expected chat capability %q in BuildServerInfo, got %v", want, info.Capabilities)
		}
	}
}
