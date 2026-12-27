package hub

import (
	"bot-hub/internal/state"
	"cmp"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	maxReplyExcerptRunes = 240
	maxReplyQuoteRunes   = 1600
	maxReplyPromptRunes  = 1200
)

func cloneReplyTo(in *state.MessageReplyTo) *state.MessageReplyTo {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}
func (h *Hub) resolveReplyTo(botID string, raw *state.MessageReplyTo) *state.MessageReplyTo {
	if raw == nil {
		return nil
	}
	msgID := strings.TrimSpace(raw.MessageID)
	if msgID == "" {
		return nil
	}
	quote := strings.TrimSpace(raw.Quote)
	if quote != "" {
		quote = truncateRunes(quote, maxReplyQuoteRunes)
	}
	out := &state.MessageReplyTo{MessageID: msgID, Role: strings.TrimSpace(raw.Role), SenderName: truncateRunes(strings.TrimSpace(raw.SenderName), 80), Excerpt: firstLineSummary(strings.TrimSpace(raw.Excerpt), maxReplyExcerptRunes), Quote: quote}
	if h != nil && h.store != nil {
		if target, ok, err := h.store.GetMessageByUID(msgID); err == nil && ok {
			if target.BotID != "" && botID != "" && target.BotID != botID {
				return nil
			}
			if target.Role != "" {
				out.Role = target.Role
			}
			if out.Excerpt == "" {
				if quote != "" {
					out.Excerpt = firstLineSummary(quote, maxReplyExcerptRunes)
				} else if strings.TrimSpace(target.Text) != "" {
					out.Excerpt = firstLineSummary(target.Text, maxReplyExcerptRunes)
				}
			}
		}
	}
	if out.Excerpt == "" && quote != "" {
		out.Excerpt = firstLineSummary(quote, maxReplyExcerptRunes)
	}
	return out
}
func (h *Hub) formatPromptWithReplyTo(botID, prompt string, replyTo *state.MessageReplyTo) string {
	if replyTo == nil || strings.TrimSpace(replyTo.MessageID) == "" {
		return prompt
	}
	roleLabel := strings.TrimSpace(replyTo.Role)
	roleLabel = cmp.Or(roleLabel, "chat")
	header, label, body, truncated := fmt.Sprintf("[Replying to earlier %s message (%s)]", roleLabel, strings.TrimSpace(replyTo.MessageID)), "Referenced message:", "", false
	if q := strings.TrimSpace(replyTo.Quote); q != "" {
		label, body = "Quoted selection:", q
	} else {
		if h != nil && h.store != nil {
			if target, ok, err := h.store.GetMessageByUID(strings.TrimSpace(replyTo.MessageID)); err == nil && ok {
				if target.BotID == "" || botID == "" || target.BotID == botID {
					body = strings.TrimSpace(target.Text)
				}
			}
		}
		if body == "" {
			body = strings.TrimSpace(replyTo.Excerpt)
		}
		if len(body) > maxReplyPromptRunes && utf8.RuneCountInString(body) > maxReplyPromptRunes {
			body = truncateRunes(body, maxReplyPromptRunes)
			truncated = true
		}
	}
	var b strings.Builder
	growCap := len(header) + len(prompt) + 8
	if body != "" {
		growCap += len(label) + len(body) + 16
		if truncated {
			growCap += 68
		}
	}
	b.Grow(growCap)
	b.WriteString(header)
	if body != "" {
		b.WriteByte('\n')
		b.WriteString(label)
		b.WriteByte('\n')
		rest := body
		for {
			line, after, hasNL := strings.Cut(rest, "\n")
			rest = after
			b.WriteString("> ")
			b.WriteString(line)
			b.WriteByte('\n')
			if !hasNL {
				break
			}
		}
		if truncated {
			b.WriteString("... (truncated; search chat history if full message text is needed)\n")
		}
	} else {
		b.WriteByte('\n')
	}
	if strings.TrimSpace(prompt) != "" {
		b.WriteByte('\n')
		b.WriteString(prompt)
	}
	return b.String()
}
