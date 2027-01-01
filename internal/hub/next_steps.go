package hub

import (
	"bot-hub/internal/state"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrNextStepNotFound        = errors.New("next step card not found")
	ErrNextStepAlreadySelected = errors.New("next step option already selected")
	ErrNextStepInvalidOption   = errors.New("invalid next step option")
)

const nextStepFenceMarker = "```pebble-next"

// extractNextStepCard parses and strips a trailing ```pebble-next ... ``` JSON block.
// It accepts either {"title":"...","options":[...]} or a bare 2-element option array.
func extractNextStepCard(text string) (string, *state.NextStepCard) {
	if text == "" || !strings.Contains(text, nextStepFenceMarker) {
		return text, nil
	}
	fenceStart, headerEnd := findLastNextStepFenceLine(text)
	if fenceStart < 0 {
		return text, nil
	}
	before := strings.TrimRight(text[:fenceStart], " \t\r\n")
	if headerEnd >= len(text) {
		// Unclosed fence with nothing after header line.
		if strings.TrimSpace(before) == "" {
			return text, nil
		}
		return before, nil
	}
	rest := text[headerEnd:]
	closeLineStart, closeLineEnd := findClosingFenceLine(rest)
	if closeLineStart < 0 {
		// Unclosed trailing pebble-next fence.
		if strings.TrimSpace(before) == "" {
			return text, nil
		}
		return before, nil
	}
	// Must be a trailing block: only whitespace/newlines allowed after closing fence.
	if strings.TrimSpace(rest[closeLineEnd:]) != "" {
		return text, nil
	}
	payload := strings.TrimSpace(rest[:closeLineStart])
	card := parseNextStepPayload(payload)
	if card == nil {
		if strings.TrimSpace(before) == "" {
			return text, nil
		}
		return before, nil
	}
	return before, card
}

func findLastNextStepFenceLine(text string) (lineStart, contentStart int) {
	lineStart, contentStart = -1, -1
	pos := 0
	for pos < len(text) {
		nl := strings.IndexByte(text[pos:], '\n')
		var lineEnd, nextPos int
		if nl < 0 {
			lineEnd = len(text)
			nextPos = len(text)
		} else {
			lineEnd = pos + nl
			nextPos = lineEnd + 1
		}
		line := strings.TrimSuffix(text[pos:lineEnd], "\r")
		trimmedLeft := strings.TrimLeft(line, " ")
		if len(line)-len(trimmedLeft) <= 3 && strings.HasPrefix(trimmedLeft, nextStepFenceMarker) {
			afterMarker := trimmedLeft[len(nextStepFenceMarker):]
			if strings.Trim(afterMarker, " \t") == "" {
				lineStart = pos
				contentStart = nextPos
			}
		}
		pos = nextPos
	}
	return lineStart, contentStart
}

func findClosingFenceLine(s string) (lineStart, lineEnd int) {
	pos := 0
	for pos < len(s) {
		nl := strings.IndexByte(s[pos:], '\n')
		var end, nextPos int
		if nl < 0 {
			end = len(s)
			nextPos = len(s)
		} else {
			end = pos + nl
			nextPos = end + 1
		}
		trimmed := strings.TrimSpace(s[pos:end])
		if len(trimmed) >= 3 && strings.Trim(trimmed, "`") == "" {
			return pos, nextPos
		}
		pos = nextPos
	}
	return -1, -1
}

func parseNextStepPayload(payload string) *state.NextStepCard {
	if payload == "" {
		return nil
	}
	var card state.NextStepCard
	switch payload[0] {
	case '[':
		var opts []state.NextStepOption
		if err := json.Unmarshal([]byte(payload), &opts); err != nil {
			return nil
		}
		card.Options = opts
	case '{':
		if err := json.Unmarshal([]byte(payload), &card); err != nil {
			return nil
		}
	default:
		return nil
	}
	if len(card.Options) != 2 {
		return nil
	}
	card.Title = strings.TrimSpace(card.Title)
	card.SelectedOptionID = ""
	card.SelectedLabel = ""
	card.SelectedAt = ""
	defaultIDs := [2]string{"a", "b"}
	defaultStyles := [2]string{"primary", "secondary"}
	for i := range card.Options {
		opt := &card.Options[i]
		opt.ID = strings.TrimSpace(opt.ID)
		opt.Label = strings.TrimSpace(opt.Label)
		opt.Description = strings.TrimSpace(opt.Description)
		opt.Prompt = strings.TrimSpace(opt.Prompt)
		opt.Style = strings.ToLower(strings.TrimSpace(opt.Style))
		if opt.Label == "" || opt.Prompt == "" {
			return nil
		}
		if opt.ID == "" {
			opt.ID = defaultIDs[i]
		}
		if opt.Style != "primary" && opt.Style != "secondary" {
			opt.Style = defaultStyles[i]
		}
	}
	if card.Options[0].ID == card.Options[1].ID {
		card.Options[0].ID = defaultIDs[0]
		card.Options[1].ID = defaultIDs[1]
	}
	return &card
}

func (h *Hub) SelectNextStep(ctx context.Context, msgID, optionID, source string) (state.ChatMessage, bool, error) {
	if h == nil || h.store == nil {
		return state.ChatMessage{}, false, fmt.Errorf("message store unavailable")
	}
	msgID = strings.TrimSpace(msgID)
	optionID = strings.TrimSpace(optionID)
	source = strings.TrimSpace(source)
	if msgID == "" {
		return state.ChatMessage{}, false, ErrNextStepNotFound
	}
	if optionID == "" {
		return state.ChatMessage{}, false, ErrNextStepInvalidOption
	}
	lockKey := "nextstep:" + msgID
	h.cardsMu.Lock()
	if h.resolvingCards == nil {
		h.resolvingCards = make(map[string]bool)
	}
	if h.resolvingCards[lockKey] {
		h.cardsMu.Unlock()
		return state.ChatMessage{}, false, ErrNextStepAlreadySelected
	}
	h.resolvingCards[lockKey] = true
	h.cardsMu.Unlock()
	defer func() {
		h.cardsMu.Lock()
		delete(h.resolvingCards, lockKey)
		h.cardsMu.Unlock()
	}()

	msg, found, err := h.store.GetMessageByUID(msgID)
	if err != nil {
		return state.ChatMessage{}, false, err
	}
	if !found || msg.NextSteps == nil {
		return state.ChatMessage{}, false, ErrNextStepNotFound
	}
	card := *msg.NextSteps
	card.Options = append([]state.NextStepOption(nil), msg.NextSteps.Options...)
	if strings.TrimSpace(card.SelectedOptionID) != "" {
		return state.ChatMessage{}, false, ErrNextStepAlreadySelected
	}
	var chosen *state.NextStepOption
	for i := range card.Options {
		if card.Options[i].ID == optionID {
			optCopy := card.Options[i]
			chosen = &optCopy
			break
		}
	}
	if chosen == nil || strings.TrimSpace(chosen.Prompt) == "" {
		return state.ChatMessage{}, false, ErrNextStepInvalidOption
	}
	origCard := *msg.NextSteps
	origCard.Options = append([]state.NextStepOption(nil), msg.NextSteps.Options...)

	card.SelectedOptionID = chosen.ID
	card.SelectedLabel = chosen.Label
	card.SelectedAt = time.Now().UTC().Format(time.RFC3339)

	updated, err := h.store.UpdateMessageNextStepsWithBase(msg, &card)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return state.ChatMessage{}, false, ErrNextStepNotFound
		}
		return state.ChatMessage{}, false, err
	}

	if source == "" {
		source = "web"
	}
	if _, sendErr := h.SendAsync(updated.BotID, chosen.Prompt, SendOptions{Source: source}); sendErr != nil {
		// Roll back selection so the user can retry once the bot/hub is available.
		_, _ = h.store.UpdateMessageNextStepsWithBase(updated, &origCard)
		return state.ChatMessage{}, false, sendErr
	}

	h.broadcast(Event{Type: "message_updated", BotID: updated.BotID, Payload: updated})
	h.enqueueEventLogMessage(updated, false)
	h.notifyLocalSyncChange("messages", updated.ID)

	return updated, true, nil
}
