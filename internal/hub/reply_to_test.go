package hub

import (
	"context"
	"strings"
	"testing"

	"bot-hub/internal/state"
)

func TestResolveReplyToNormalizesAndIsolatesCrossBot(t *testing.T) {
	t.Parallel()
	runner := &steerTestHarness{kind: "fake-reply", supportsSteer: true}
	h, st := newQueueSteerTestHub(t, runner, DeliveryModeSteer)

	orig, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "First line of assistant reply\nSecond line details",
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.AppendMessage(state.ChatMessage{
		BotID: "other-bot",
		Role:  "assistant",
		Text:  "Secret message from another bot",
	})
	if err != nil {
		t.Fatal(err)
	}

	resolved := h.resolveReplyTo("alpha", &state.MessageReplyTo{MessageID: orig.ID})
	if resolved == nil {
		t.Fatalf("expected resolved replyTo")
	}
	if resolved.Role != "assistant" || !strings.Contains(resolved.Excerpt, "First line of assistant reply") {
		t.Fatalf("unexpected resolved replyTo: %+v", resolved)
	}

	quoted := h.resolveReplyTo("alpha", &state.MessageReplyTo{
		MessageID: orig.ID,
		Quote:     "Second line details",
	})
	if quoted == nil || quoted.Quote != "Second line details" || quoted.Excerpt != "Second line details" {
		t.Fatalf("expected quote to populate excerpt, got %+v", quoted)
	}

	if cross := h.resolveReplyTo("alpha", &state.MessageReplyTo{MessageID: other.ID}); cross != nil {
		t.Fatalf("expected cross-bot replyTo to be rejected, got %+v", cross)
	}
}

func TestReplyToEndToEndSendPersistsMetadataAndInjectsPrompt(t *testing.T) {
	t.Parallel()
	runner := &steerTestHarness{kind: "fake-reply-e2e", supportsSteer: true}
	h, st := newQueueSteerTestHub(t, runner, DeliveryModeSteer)

	target, err := st.AppendMessage(state.ChatMessage{
		BotID: "alpha",
		Role:  "assistant",
		Text:  "Step 1: migrate schema\nStep 2: update clients",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = h.HandleInput(context.Background(), "alpha", "Only change step 2", SendOptions{
		Source: "web",
		ReplyTo: &state.MessageReplyTo{
			MessageID: target.ID,
			Quote:     "Step 2: update clients",
		},
	})
	if err != nil {
		t.Fatalf("HandleInput: %v", err)
	}

	runner.mu.Lock()
	prompts := append([]string(nil), runner.prompts...)
	runner.mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("expected 1 harness prompt, got %d", len(prompts))
	}
	if !strings.Contains(prompts[0], "[Replying to earlier assistant message ("+target.ID+")]") ||
		!strings.Contains(prompts[0], "Quoted selection:\n> Step 2: update clients") ||
		!strings.Contains(prompts[0], "Only change step 2") {
		t.Fatalf("expected quoted context injected into prompt, got:\n%s", prompts[0])
	}

	msgs, err := st.ListMessages("alpha", 10)
	if err != nil {
		t.Fatal(err)
	}
	var userMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "user" {
			userMsg = &msgs[i]
			break
		}
	}
	if userMsg == nil {
		t.Fatalf("expected persisted user message")
	}
	if userMsg.Text != "Only change step 2" {
		t.Fatalf("expected clean persisted user text, got %q", userMsg.Text)
	}
	if userMsg.ReplyTo == nil || userMsg.ReplyTo.MessageID != target.ID || userMsg.ReplyTo.Quote != "Step 2: update clients" {
		t.Fatalf("expected persisted ReplyTo metadata, got %+v", userMsg.ReplyTo)
	}
}
