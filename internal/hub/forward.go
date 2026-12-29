package hub

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxForwardNoteRunes = 4000
	maxForwardNameRunes = 80
)

var (
	ErrMessageNotFound            = errors.New("message not found")
	ErrMessageNotForwardable      = errors.New("message cannot be forwarded")
	ErrForwardSameBot             = errors.New("cannot forward message to the same bot")
	ErrForwardAttachmentNotFound  = errors.New("forwarded attachment unavailable")
)

type ForwardMessageRequest struct {
	SourceBotID string
	MessageID   string
	TargetBotID string
	Note        string
	MediaIDs    []string
	Source      string
	Mode        string
	ClientMsgID string
}

type PreparedForwardMessage struct {
	TargetBotID    string
	Prompt         string
	DisplayText    string
	MediaIDs       []string
	copiedMediaIDs []string
	ForwardedFrom  *state.MessageForwardedFrom
	Source         string
	Mode           string
	ClientMsgID    string
}

func (p *PreparedForwardMessage) SendOptions() SendOptions {
	return SendOptions{
		Source:        p.Source,
		MediaIDs:      append([]string(nil), p.MediaIDs...),
		DeliveryMode:  p.Mode,
		ClientMsgID:   p.ClientMsgID,
		ForwardedFrom: cloneForwardedFrom(p.ForwardedFrom),
		displayText:   p.DisplayText,
	}
}

func (p *PreparedForwardMessage) CleanupStaged(h *Hub) {
	if h == nil || p == nil || len(p.copiedMediaIDs) == 0 {
		return
	}
	for _, id := range p.copiedMediaIDs {
		_ = h.DeleteStagedAttachment(p.TargetBotID, id)
	}
}

func normalizeDistinctMediaIDs(raw []string) []string {
	switch len(raw) {
	case 0:
		return nil
	case 1:
		id := strings.TrimSpace(raw[0])
		if id == "" {
			return nil
		}
		return []string{id}
	}
	if len(raw) <= 8 {
		var out []string
		for _, item := range raw {
			id := strings.TrimSpace(item)
			if id == "" {
				continue
			}
			dup := false
			for _, prev := range out {
				if prev == id {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			if out == nil {
				out = make([]string, 0, len(raw))
			}
			out = append(out, id)
		}
		return out
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(item)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneForwardedFrom(in *state.MessageForwardedFrom) *state.MessageForwardedFrom {
	if in == nil {
		return nil
	}
	cp := *in
	if len(in.MediaIDs) > 0 {
		cp.MediaIDs = append([]string(nil), in.MediaIDs...)
	} else {
		cp.MediaIDs = nil
	}
	return &cp
}

func sanitizeForwardedFrom(raw *state.MessageForwardedFrom) *state.MessageForwardedFrom {
	if raw == nil {
		return nil
	}
	botID := truncateRunes(strings.TrimSpace(raw.BotID), 128)
	msgID := truncateRunes(strings.TrimSpace(raw.MessageID), 128)
	if botID == "" && msgID == "" {
		return nil
	}
	comment := strings.TrimSpace(raw.Comment)
	if comment != "" {
		comment = truncateRunes(comment, maxForwardNoteRunes)
	}
	return &state.MessageForwardedFrom{
		BotID:      botID,
		BotName:    truncateRunes(strings.TrimSpace(raw.BotName), maxForwardNameRunes),
		MessageID:  msgID,
		Role:       truncateRunes(strings.TrimSpace(raw.Role), 32),
		SenderName: truncateRunes(strings.TrimSpace(raw.SenderName), maxForwardNameRunes),
		CreatedAt:  truncateRunes(strings.TrimSpace(raw.CreatedAt), 64),
		Text:       strings.TrimSpace(raw.Text),
		MediaIDs:   normalizeDistinctMediaIDs(raw.MediaIDs),
		Comment:    comment,
		HasPayload: raw.HasPayload,
	}
}

func formatPromptWithForwardedFrom(prompt string, fwd *state.MessageForwardedFrom) string {
	if fwd == nil {
		return prompt
	}
	bid := strings.TrimSpace(fwd.BotID)
	mid := strings.TrimSpace(fwd.MessageID)
	if bid == "" && mid == "" {
		return prompt
	}
	botLabel := strings.TrimSpace(fwd.BotName)
	if botLabel == "" {
		botLabel = bid
	}
	roleLabel := cmp.Or(strings.TrimSpace(fwd.Role), "chat")
	ts := strings.TrimSpace(fwd.CreatedAt)
	var b strings.Builder
	b.Grow(len(prompt) + len(fwd.Text) + len(fwd.Comment) + 192)
	b.WriteString("[Forwarded from bot \"")
	b.WriteString(botLabel)
	b.WriteByte('"')
	if bid != "" && bid != botLabel {
		b.WriteString(" (id: ")
		b.WriteString(bid)
		b.WriteByte(')')
	}
	b.WriteString(", original ")
	b.WriteString(roleLabel)
	b.WriteString(" message")
	if mid != "" {
		b.WriteByte(' ')
		b.WriteString(mid)
	}
	if ts != "" {
		b.WriteString(", at ")
		b.WriteString(ts)
	}
	b.WriteByte(']')
	if fwd.HasPayload {
		fwdText := strings.TrimSpace(fwd.Text)
		fwdComment := strings.TrimSpace(fwd.Comment)
		switch {
		case fwdText != "" && fwdComment != "":
			b.WriteString("\n\nForwarded content:\n")
			b.WriteString(fwdText)
			b.WriteString("\n\nUser comment:\n")
			b.WriteString(fwdComment)
		case fwdText != "":
			b.WriteString("\n\nForwarded content:\n")
			b.WriteString(fwdText)
		case fwdComment != "":
			b.WriteString("\n\nUser comment:\n")
			b.WriteString(fwdComment)
		default:
			if trimmed := strings.TrimSpace(prompt); trimmed != "" {
				b.WriteString("\n\n")
				b.WriteString(trimmed)
			}
		}
		return b.String()
	}
	if strings.TrimSpace(prompt) == "" {
		return b.String()
	}
	b.WriteString("\n\n")
	b.WriteString(prompt)
	return b.String()
}

func isForwardableMessageRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "user", "assistant":
		return true
	default:
		return false
	}
}

func extractMediaIDFromURL(rawURL string) string {
	const prefix = "/api/media/"
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, prefix) {
		return ""
	}
	rest := u[len(prefix):]
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		rest = rest[:q]
	}
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		rest = rest[:slash]
	}
	return strings.TrimSpace(rest)
}

func (h *Hub) findMessageForBot(botID, msgID string) (state.ChatMessage, bool, error) {
	botID = strings.TrimSpace(botID)
	msgID = strings.TrimSpace(msgID)
	if botID == "" || msgID == "" {
		return state.ChatMessage{}, false, nil
	}
	if h.store != nil {
		msg, ok, err := h.store.GetMessageByUID(msgID)
		if err != nil {
			return state.ChatMessage{}, false, err
		}
		if !ok || msg.BotID != botID {
			return state.ChatMessage{}, false, nil
		}
		return msg, true, nil
	}
	if h.messages != nil {
		if msg, ok := h.messages.FindByID(botID, msgID); ok {
			return msg, true, nil
		}
	}
	return state.ChatMessage{}, false, nil
}

func (h *Hub) resolveSourceMediaPath(ctx context.Context, m state.MessageMedia) (filePath string, cleanup func(), err error) {
	noop := func() {}
	candidates := make([]string, 0, 2)
	if id := strings.TrimSpace(m.ID); id != "" {
		candidates = append(candidates, id)
	}
	if urlID := extractMediaIDFromURL(m.URL); urlID != "" && (len(candidates) == 0 || candidates[0] != urlID) {
		candidates = append(candidates, urlID)
	}
	for _, cid := range candidates {
		if p, _, rerr := h.ResolveMediaFile(cid); rerr == nil && p != "" {
			return p, noop, nil
		}
	}
	blobHash := strings.TrimSpace(m.BlobHash)
	originPeer := ""
	if h.store != nil {
		for _, cid := range candidates {
			if rec, ok, gerr := h.store.GetAttachment(cid); gerr == nil && ok {
				if storageID := rec.StorageMediaID(); storageID != "" {
					if p, _, rerr := h.ResolveMediaFile(storageID); rerr == nil && p != "" {
						return p, noop, nil
					}
				}
				if blobHash == "" {
					blobHash = strings.TrimSpace(rec.BlobHash)
				}
				if originPeer == "" {
					originPeer = strings.TrimSpace(rec.OriginPeer)
				}
			}
		}
	}
	if blobHash != "" {
		stagingDir := h.uploadStagingDir()
		if mkErr := os.MkdirAll(stagingDir, 0o755); mkErr == nil {
			tmp, terr := os.CreateTemp(stagingDir, "fwd-blob-*")
			if terr == nil {
				tmpPath := tmp.Name()
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				if matPath, merr := h.materializeBlobToPath(ctx, originPeer, blobHash, tmpPath); merr == nil {
					return matPath, func() { _ = os.Remove(matPath) }, nil
				}
			}
		}
	}
	return "", noop, fmt.Errorf("%w: %s", ErrForwardAttachmentNotFound, cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.ID)))
}

func (h *Hub) copyMediaForForward(ctx context.Context, targetBotID string, media []state.MessageMedia) ([]string, error) {
	if len(media) == 0 {
		return nil, nil
	}
	mediaIDs := make([]string, 0, len(media))
	cleanupAll := func() {
		for _, id := range mediaIDs {
			_ = h.DeleteStagedAttachment(targetBotID, id)
		}
	}
	for _, m := range media {
		srcPath, cleanupTmp, err := h.resolveSourceMediaPath(ctx, m)
		if err != nil {
			cleanupAll()
			return nil, err
		}
		filename := strings.TrimSpace(m.Name)
		if filename == "" {
			filename = filepath.Base(srcPath)
		}
		f, err := os.Open(srcPath)
		if err != nil {
			cleanupTmp()
			cleanupAll()
			return nil, fmt.Errorf("%w: %v", ErrForwardAttachmentNotFound, err)
		}
		att, saveErr := h.SaveInboundAttachmentStream(ctx, targetBotID, filename, f)
		_ = f.Close()
		cleanupTmp()
		if saveErr != nil {
			cleanupAll()
			return nil, saveErr
		}
		mediaIDs = append(mediaIDs, att.Media.ID)
	}
	return mediaIDs, nil
}

func (h *Hub) PrepareForwardMessage(ctx context.Context, req ForwardMessageRequest) (*PreparedForwardMessage, error) {
	sourceBotID := strings.TrimSpace(req.SourceBotID)
	targetBotID := strings.TrimSpace(req.TargetBotID)
	messageID := strings.TrimSpace(req.MessageID)
	if sourceBotID == "" || targetBotID == "" || messageID == "" {
		return nil, errors.New("sourceBotId, targetBotId, and messageId are required")
	}
	if sourceBotID == targetBotID {
		return nil, ErrForwardSameBot
	}
	sourceBot, ok := h.GetBot(sourceBotID)
	if !ok {
		return nil, fmt.Errorf("source bot %q not found: %w", sourceBotID, ErrBotNotFound)
	}
	if _, ok := h.GetBot(targetBotID); !ok {
		return nil, fmt.Errorf("target bot %q not found: %w", targetBotID, ErrBotNotFound)
	}
	srcMsg, found, err := h.findMessageForBot(sourceBotID, messageID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrMessageNotFound
	}
	if !isForwardableMessageRole(srcMsg.Role) {
		return nil, ErrMessageNotForwardable
	}
	sourceText := strings.TrimSpace(srcMsg.Text)
	if sourceText == "" && len(srcMsg.Media) == 0 {
		return nil, ErrMessageNotForwardable
	}
	note := strings.TrimSpace(req.Note)
	if note != "" {
		note = truncateRunes(note, maxForwardNoteRunes)
	}
	clientMsgID, err := NormalizeClientMsgID(req.ClientMsgID)
	if err != nil {
		return nil, err
	}
	commentMediaIDs := normalizeDistinctMediaIDs(req.MediaIDs)
	if len(commentMediaIDs) > 0 {
		if h.store != nil {
			var forbiddenIDs []string
			for _, id := range commentMediaIDs {
				if rec, found, gerr := h.store.GetAttachment(id); gerr == nil && found && rec.BotID != "" && rec.BotID != targetBotID {
					forbiddenIDs = append(forbiddenIDs, id)
				}
			}
			if len(forbiddenIDs) > 0 {
				return nil, &AttachmentExpiredError{MissingIDs: forbiddenIDs}
			}
		}
		if _, _, err := h.resolveInboundAttachments(commentMediaIDs); err != nil {
			return nil, err
		}
	}
	forwardedMediaIDs, err := h.copyMediaForForward(ctx, targetBotID, srcMsg.Media)
	if err != nil {
		return nil, err
	}
	totalMedia := len(forwardedMediaIDs) + len(commentMediaIDs)
	var allMediaIDs []string
	if totalMedia > 0 {
		allMediaIDs = make([]string, 0, totalMedia)
		allMediaIDs = append(allMediaIDs, forwardedMediaIDs...)
		if len(commentMediaIDs) > 0 {
			if totalMedia <= 8 {
				for _, id := range commentMediaIDs {
					dup := false
					for _, prev := range forwardedMediaIDs {
						if prev == id {
							dup = true
							break
						}
					}
					if !dup {
						allMediaIDs = append(allMediaIDs, id)
					}
				}
			} else {
				seenMedia := make(map[string]struct{}, len(forwardedMediaIDs))
				for _, id := range forwardedMediaIDs {
					seenMedia[id] = struct{}{}
				}
				for _, id := range commentMediaIDs {
					if _, dup := seenMedia[id]; dup {
						continue
					}
					allMediaIDs = append(allMediaIDs, id)
				}
			}
		}
	}
	botName := cmp.Or(strings.TrimSpace(sourceBot.Name), sourceBotID)
	senderName := botName
	if strings.EqualFold(srcMsg.Role, "user") {
		senderName = "user"
	}
	fwdMeta := sanitizeForwardedFrom(&state.MessageForwardedFrom{
		BotID:      sourceBotID,
		BotName:    botName,
		MessageID:  srcMsg.ID,
		Role:       srcMsg.Role,
		SenderName: senderName,
		CreatedAt:  srcMsg.CreatedAt,
		Text:       sourceText,
		Comment:    note,
		HasPayload: true,
	})
	if fwdMeta != nil && len(forwardedMediaIDs) > 0 {
		fwdMeta.MediaIDs = append([]string(nil), forwardedMediaIDs...)
	}
	var displayText string
	switch {
	case note != "" && sourceText != "":
		displayText = note + "\n\n" + sourceText
	case note != "":
		displayText = note
	default:
		displayText = sourceText
	}
	src := cmp.Or(strings.TrimSpace(req.Source), "web")
	return &PreparedForwardMessage{
		TargetBotID:    targetBotID,
		Prompt:         displayText,
		DisplayText:    displayText,
		MediaIDs:       allMediaIDs,
		copiedMediaIDs: append([]string(nil), forwardedMediaIDs...),
		ForwardedFrom:  fwdMeta,
		Source:         src,
		Mode:           req.Mode,
		ClientMsgID:    clientMsgID,
	}, nil
}

func (h *Hub) ExecutePreparedForwardAsync(prep *PreparedForwardMessage) (*harness.TurnResult, SendReceipt, bool, error) {
	if prep == nil {
		return nil, SendReceipt{}, false, errors.New("prepared forward is nil")
	}
	res, receipt, accepted, err := h.HandleInputAsyncWithReceipt(prep.TargetBotID, prep.Prompt, prep.SendOptions())
	if err != nil {
		prep.CleanupStaged(h)
		return nil, SendReceipt{}, false, err
	}
	return res, receipt, accepted, nil
}

func (h *Hub) ExecutePreparedForward(ctx context.Context, prep *PreparedForwardMessage) (*harness.TurnResult, error) {
	if prep == nil {
		return nil, errors.New("prepared forward is nil")
	}
	res, err := h.HandleInput(ctx, prep.TargetBotID, prep.Prompt, prep.SendOptions())
	if err != nil {
		prep.CleanupStaged(h)
		return nil, err
	}
	return res, nil
}

func (h *Hub) ForwardMessageAsync(ctx context.Context, req ForwardMessageRequest) (*PreparedForwardMessage, *harness.TurnResult, SendReceipt, bool, error) {
	prep, err := h.PrepareForwardMessage(ctx, req)
	if err != nil {
		return nil, nil, SendReceipt{}, false, err
	}
	res, receipt, accepted, err := h.ExecutePreparedForwardAsync(prep)
	if err != nil {
		return nil, nil, SendReceipt{}, false, err
	}
	return prep, res, receipt, accepted, nil
}

func (h *Hub) ForwardMessage(ctx context.Context, req ForwardMessageRequest) (*PreparedForwardMessage, *harness.TurnResult, error) {
	prep, err := h.PrepareForwardMessage(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	res, err := h.ExecutePreparedForward(ctx, prep)
	if err != nil {
		return nil, nil, err
	}
	return prep, res, nil
}
