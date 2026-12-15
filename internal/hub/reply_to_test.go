package hub

import (
	"bot-hub/internal/state"
	"context"
	"strings"
	"testing"
)

func TestResolveReplyToNormalizesAndIsolatesCrossBot(t *testing.T) {
	t.Parallel()
	runner := &steerTestHarness{kind: "fake-reply", supportsSteer: true}
	h, st := newQueueSteerTestHub(t, runner, DeliveryModeSteer)
	orig, other := tbVal(st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "assistant", Text: "First line of assistant reply\nSecond line details"}))(t), tbVal(st.AppendMessage(state.ChatMessage{BotID: "other-bot", Role: "assistant", Text: "Secret message from another bot"}))(t)
	resolved := h.resolveReplyTo("alpha", &state.MessageReplyTo{MessageID: orig.ID})
	tbFailIf(t, resolved == nil, "expected resolved replyTo")
	tbFailIf(t, resolved.Role != "assistant" || !strings.Contains(resolved.Excerpt, "First line of assistant reply"), "unexpected resolved replyTo: %+v", resolved)
	quoted := h.resolveReplyTo("alpha", &state.MessageReplyTo{MessageID: orig.ID, Quote: "Second line details"})
	tbFailIf(t, quoted == nil || quoted.Quote != "Second line details" || quoted.Excerpt != "Second line details", "expected quote to populate excerpt, got %+v", quoted)
	if cross := h.resolveReplyTo("alpha", &state.MessageReplyTo{MessageID: other.ID}); cross != nil {
		t.Fatalf("expected cross-bot replyTo to be rejected, got %+v", cross)
	}
}
func TestReplyToEndToEndSendPersistsMetadataAndInjectsPrompt(t *testing.T) {
	t.Parallel()
	runner := &steerTestHarness{kind: "fake-reply-e2e", supportsSteer: true}
	h, st := newQueueSteerTestHub(t, runner, DeliveryModeSteer)
	target, err := st.AppendMessage(state.ChatMessage{BotID: "alpha", Role: "assistant", Text: "Step 1: migrate schema\nStep 2: update clients"})
	tbMust(t, err)
	tbMustf(t, tbDrop1(h.HandleInput(context.Background(), "alpha", "Only change step 2", SendOptions{Source: "web", ReplyTo: &state.MessageReplyTo{MessageID: target.ID, Quote: "Step 2: update clients"}})), "HandleInput: %v")
	runner.mu.Lock()
	prompts := append([]string(nil), runner.prompts...)
	runner.mu.Unlock()
	tbFailIf(t, len(prompts) != 1, "expected 1 harness prompt, got %d", len(prompts))
	if !strings.Contains(prompts[0], "[Replying to earlier assistant message ("+target.ID+")]") || !strings.Contains(prompts[0], "Quoted selection:\n> Step 2: update clients") || !strings.Contains(prompts[0], "Only change step 2") {
		t.Fatalf("expected quoted context injected into prompt, got:\n%s", prompts[0])
	}
	msgs := tbVal(st.ListMessages("alpha", 10))(t)
	var userMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "user" {
			userMsg = &msgs[i]
			break
		}
	}
	tbFailIf(t, userMsg == nil, "expected persisted user message")
	tbFailIf(t, userMsg.Text != "Only change step 2", "expected clean persisted user text, got %q", userMsg.Text)
	tbFailIf(t, userMsg.ReplyTo == nil || userMsg.ReplyTo.MessageID != target.ID || userMsg.ReplyTo.Quote != "Step 2: update clients", "expected persisted ReplyTo metadata, got %+v", userMsg.ReplyTo)
}
