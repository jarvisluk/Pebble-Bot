package hub

import (
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"
)

const sseFastHex = "0123456789abcdef"

var sseSuffixBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512)
		return &b
	},
}

// appendJSONStringSSE appends a JSON-encoded string to dst matching Go's
// encoding/json escaping rules (including HTML-safe <, >, & and U+2028/U+2029).
func appendJSONStringSSE(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if b := s[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', sseFastHex[b>>4], sseFastHex[b&0x0f])
			}
			i++
			start = i
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, `\ufffd`...)
			i += size
			start = i
			continue
		}
		if c == '\u2028' || c == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, '\\', 'u', '2', '0', '2', sseFastHex[c&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	dst = append(dst, '"')
	return dst
}

func appendLiveTurnSegmentsJSON(dst []byte, segs []LiveTurnSegment) []byte {
	dst = append(dst, '[')
	for i := range segs {
		if i > 0 {
			dst = append(dst, ',')
		}
		seg := &segs[i]
		dst = append(dst, `{"seq":`...)
		dst = strconv.AppendInt(dst, seg.Seq, 10)
		if seg.Order != 0 {
			dst = append(dst, `,"order":`...)
			dst = strconv.AppendInt(dst, seg.Order, 10)
		}
		dst = append(dst, `,"kind":`...)
		dst = appendJSONStringSSE(dst, seg.Kind)
		dst = append(dst, `,"text":`...)
		dst = appendJSONStringSSE(dst, seg.Text)
		dst = append(dst, `,"createdAt":`...)
		dst = strconv.AppendInt(dst, seg.CreatedAt, 10)
		dst = append(dst, '}')
	}
	dst = append(dst, ']')
	return dst
}

func appendLiveTurnPlanJSON(dst []byte, p *LiveTurnPlan) []byte {
	if p == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, `{"done":`...)
	dst = strconv.AppendInt(dst, int64(p.Done), 10)
	dst = append(dst, `,"total":`...)
	dst = strconv.AppendInt(dst, int64(p.Total), 10)
	if p.Current != "" {
		dst = append(dst, `,"current":`...)
		dst = appendJSONStringSSE(dst, p.Current)
	}
	dst = append(dst, '}')
	return dst
}

func appendStringSliceJSON(dst []byte, ss []string) []byte {
	if ss == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i, s := range ss {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONStringSSE(dst, s)
	}
	dst = append(dst, ']')
	return dst
}

func appendSimpleMapJSON(dst []byte, m map[string]any) ([]byte, bool) {
	if m == nil {
		return append(dst, "null"...), true
	}
	n := len(m)
	if n == 0 {
		return append(dst, '{', '}'), true
	}
	var stackKeys [12]string
	var keys []string
	if n <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, n)
	}
	for k := range m {
		keys = append(keys, k)
	}
	if n <= 12 {
		// Insertion sort avoids generic slices.Sort overhead on small maps.
		for i := 1; i < len(keys); i++ {
			k := keys[i]
			j := i - 1
			for j >= 0 && keys[j] > k {
				keys[j+1] = keys[j]
				j--
			}
			keys[j+1] = k
		}
	} else {
		slices.Sort(keys)
	}
	dst = append(dst, '{')
	for i, k := range keys {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONStringSSE(dst, k)
		dst = append(dst, ':')
		switch v := m[k].(type) {
		case string:
			dst = appendJSONStringSSE(dst, v)
		case int:
			dst = strconv.AppendInt(dst, int64(v), 10)
		case int64:
			dst = strconv.AppendInt(dst, v, 10)
		case uint64:
			dst = strconv.AppendUint(dst, v, 10)
		case bool:
			dst = strconv.AppendBool(dst, v)
		case []string:
			dst = appendStringSliceJSON(dst, v)
		case nil:
			dst = append(dst, "null"...)
		default:
			return nil, false
		}
	}
	dst = append(dst, '}')
	return dst, true
}

// appendEventSuffixFast encodes the JSON suffix of Event (omitting leading '{'
// and "seq") without encoding/json reflection for hot streaming payloads.
func appendEventSuffixFast(dst []byte, evt Event) ([]byte, bool) {
	baseLen := len(dst)
	dst = append(dst, `"type":`...)
	dst = appendJSONStringSSE(dst, evt.Type)
	if evt.BotID != "" {
		dst = append(dst, `,"botId":`...)
		dst = appendJSONStringSSE(dst, evt.BotID)
	}
	dst = append(dst, `,"payload":`...)
	switch p := evt.Payload.(type) {
	case liveTurnChunkPayload:
		dst = appendLiveTurnChunkPayloadJSON(dst, &p)
	case *liveTurnChunkPayload:
		if p == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendLiveTurnChunkPayloadJSON(dst, p)
		}
	case liveToolUseMinimalPayload:
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"tool":`...)
		dst = appendJSONStringSSE(dst, p.Tool)
		dst = append(dst, '}')
	case liveToolUseDetailPayload:
		dst = appendLiveToolUseDetailPayloadJSON(dst, &p)
	case *liveToolUseDetailPayload:
		if p == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendLiveToolUseDetailPayloadJSON(dst, p)
		}
	case liveTurnPlanPayload:
		dst = append(dst, `{"botId":`...)
		dst = appendJSONStringSSE(dst, p.BotID)
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONStringSSE(dst, p.TurnID)
		dst = append(dst, `,"sessionId":`...)
		dst = appendJSONStringSSE(dst, p.SessionID)
		dst = append(dst, `,"turn":`...)
		dst = strconv.AppendInt(dst, int64(p.Turn), 10)
		dst = append(dst, `,"startedAt":`...)
		dst = strconv.AppendInt(dst, p.StartedAt, 10)
		if p.AfterMessageID != "" {
			dst = append(dst, `,"afterMessageId":`...)
			dst = appendJSONStringSSE(dst, p.AfterMessageID)
		}
		dst = append(dst, `,"plan":`...)
		dst = appendLiveTurnPlanJSON(dst, p.Plan)
		dst = append(dst, '}')
	case ResyncRequiredPayload:
		dst = append(dst, `{"epoch":`...)
		dst = appendJSONStringSSE(dst, p.Epoch)
		dst = append(dst, `,"latestSeq":`...)
		dst = strconv.AppendUint(dst, p.LatestSeq, 10)
		dst = append(dst, `,"reason":`...)
		dst = appendJSONStringSSE(dst, p.Reason)
		dst = append(dst, '}')
	case liveUsagePayload:
		dst = appendLiveUsagePayloadJSON(dst, &p)
	case *liveUsagePayload:
		if p == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendLiveUsagePayloadJSON(dst, p)
		}
	case taskChunkPayload:
		dst = appendTaskChunkPayloadJSON(dst, &p)
	case *taskChunkPayload:
		if p == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendTaskChunkPayloadJSON(dst, p)
		}
	case taskToolUsePayload:
		dst = appendTaskToolUsePayloadJSON(dst, &p)
	case *taskToolUsePayload:
		if p == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendTaskToolUsePayloadJSON(dst, p)
		}
	case nil:
		dst = append(dst, "null"...)
	case map[string]any:
		var ok bool
		dst, ok = appendSimpleMapJSON(dst, p)
		if !ok {
			return dst[:baseLen], false
		}
	default:
		return dst[:baseLen], false
	}
	dst = append(dst, '}')
	return dst, true
}

func appendLiveTurnChunkPayloadJSON(dst []byte, p *liveTurnChunkPayload) []byte {
	dst = append(dst, `{"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	dst = append(dst, `,"turnId":`...)
	dst = appendJSONStringSSE(dst, p.TurnID)
	dst = append(dst, `,"sessionId":`...)
	dst = appendJSONStringSSE(dst, p.SessionID)
	dst = append(dst, `,"turn":`...)
	dst = strconv.AppendInt(dst, int64(p.Turn), 10)
	dst = append(dst, `,"chunk":`...)
	dst = appendJSONStringSSE(dst, p.Chunk)
	dst = append(dst, `,"startedAt":`...)
	dst = strconv.AppendInt(dst, p.StartedAt, 10)
	if p.AfterMessageID != "" {
		dst = append(dst, `,"afterMessageId":`...)
		dst = appendJSONStringSSE(dst, p.AfterMessageID)
	}
	if p.SegmentSeq != 0 {
		dst = append(dst, `,"segmentSeq":`...)
		dst = strconv.AppendInt(dst, p.SegmentSeq, 10)
	}
	if p.InterimOrder != 0 {
		dst = append(dst, `,"interimOrder":`...)
		dst = strconv.AppendInt(dst, p.InterimOrder, 10)
	}
	if p.InterimKind != "" {
		dst = append(dst, `,"interimKind":`...)
		dst = appendJSONStringSSE(dst, p.InterimKind)
	}
	if p.InterimText != "" {
		dst = append(dst, `,"interimText":`...)
		dst = appendJSONStringSSE(dst, p.InterimText)
	}
	if len(p.Segments) > 0 {
		dst = append(dst, `,"segments":`...)
		dst = appendLiveTurnSegmentsJSON(dst, p.Segments)
	}
	dst = append(dst, '}')
	return dst
}

func appendLiveToolUseDetailPayloadJSON(dst []byte, p *liveToolUseDetailPayload) []byte {
	dst = append(dst, `{"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	dst = append(dst, `,"tool":`...)
	dst = appendJSONStringSSE(dst, p.Tool)
	dst = append(dst, `,"turnId":`...)
	dst = appendJSONStringSSE(dst, p.TurnID)
	dst = append(dst, `,"sessionId":`...)
	dst = appendJSONStringSSE(dst, p.SessionID)
	dst = append(dst, `,"turn":`...)
	dst = strconv.AppendInt(dst, int64(p.Turn), 10)
	if p.Seq != 0 {
		dst = append(dst, `,"seq":`...)
		dst = strconv.AppendInt(dst, p.Seq, 10)
	}
	if p.CreatedAt != 0 {
		dst = append(dst, `,"createdAt":`...)
		dst = strconv.AppendInt(dst, p.CreatedAt, 10)
	}
	if p.Order != 0 {
		dst = append(dst, `,"order":`...)
		dst = strconv.AppendInt(dst, p.Order, 10)
	}
	dst = append(dst, `,"startedAt":`...)
	dst = strconv.AppendInt(dst, p.StartedAt, 10)
	if p.AfterMessageID != "" {
		dst = append(dst, `,"afterMessageId":`...)
		dst = appendJSONStringSSE(dst, p.AfterMessageID)
	}
	dst = append(dst, `,"tools":`...)
	dst = appendStringSliceJSON(dst, p.Tools)
	dst = append(dst, `,"toolCount":`...)
	dst = strconv.AppendInt(dst, int64(p.ToolCount), 10)
	if p.SegmentSeq != 0 {
		dst = append(dst, `,"segmentSeq":`...)
		dst = strconv.AppendInt(dst, p.SegmentSeq, 10)
	}
	if p.InterimOrder != 0 {
		dst = append(dst, `,"interimOrder":`...)
		dst = strconv.AppendInt(dst, p.InterimOrder, 10)
	}
	if p.InterimKind != "" {
		dst = append(dst, `,"interimKind":`...)
		dst = appendJSONStringSSE(dst, p.InterimKind)
	}
	if p.InterimText != "" {
		dst = append(dst, `,"interimText":`...)
		dst = appendJSONStringSSE(dst, p.InterimText)
	}
	if len(p.Segments) > 0 {
		dst = append(dst, `,"segments":`...)
		dst = appendLiveTurnSegmentsJSON(dst, p.Segments)
	}
	if p.Plan != nil {
		dst = append(dst, `,"plan":`...)
		dst = appendLiveTurnPlanJSON(dst, p.Plan)
	}
	dst = append(dst, '}')
	return dst
}

func appendLiveUsagePayloadJSON(dst []byte, p *liveUsagePayload) []byte {
	dst = append(dst, `{"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	if p.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONStringSSE(dst, p.TurnID)
	}
	if p.SessionID != "" {
		dst = append(dst, `,"sessionId":`...)
		dst = appendJSONStringSSE(dst, p.SessionID)
	}
	if p.Turn != 0 {
		dst = append(dst, `,"turn":`...)
		dst = strconv.AppendInt(dst, int64(p.Turn), 10)
	}
	dst = append(dst, `,"contextTokens":`...)
	dst = strconv.AppendInt(dst, int64(p.ContextTokens), 10)
	if p.ContextWindowTokens != 0 {
		dst = append(dst, `,"contextWindowTokens":`...)
		dst = strconv.AppendInt(dst, int64(p.ContextWindowTokens), 10)
	}
	dst = append(dst, '}')
	return dst
}

func appendTaskChunkPayloadJSON(dst []byte, p *taskChunkPayload) []byte {
	dst = append(dst, `{"taskId":`...)
	dst = appendJSONStringSSE(dst, p.TaskID)
	dst = append(dst, `,"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	dst = append(dst, `,"kind":`...)
	dst = appendJSONStringSSE(dst, p.Kind)
	dst = append(dst, `,"chunk":`...)
	dst = appendJSONStringSSE(dst, p.Chunk)
	dst = append(dst, `,"seq":`...)
	dst = strconv.AppendInt(dst, p.Seq, 10)
	dst = append(dst, `,"createdAt":`...)
	dst = strconv.AppendInt(dst, p.CreatedAt, 10)
	dst = append(dst, `,"startedAt":`...)
	dst = strconv.AppendInt(dst, p.StartedAt, 10)
	if p.DeviceID != "" {
		dst = append(dst, `,"deviceId":`...)
		dst = appendJSONStringSSE(dst, p.DeviceID)
	}
	dst = append(dst, '}')
	return dst
}

func appendTaskToolUsePayloadJSON(dst []byte, p *taskToolUsePayload) []byte {
	dst = append(dst, `{"taskId":`...)
	dst = appendJSONStringSSE(dst, p.TaskID)
	dst = append(dst, `,"botId":`...)
	dst = appendJSONStringSSE(dst, p.BotID)
	dst = append(dst, `,"kind":`...)
	dst = appendJSONStringSSE(dst, p.Kind)
	dst = append(dst, `,"tool":`...)
	dst = appendJSONStringSSE(dst, p.Tool)
	dst = append(dst, `,"seq":`...)
	dst = strconv.AppendInt(dst, p.Seq, 10)
	dst = append(dst, `,"createdAt":`...)
	dst = strconv.AppendInt(dst, p.CreatedAt, 10)
	dst = append(dst, `,"startedAt":`...)
	dst = strconv.AppendInt(dst, p.StartedAt, 10)
	dst = append(dst, `,"tools":`...)
	dst = appendStringSliceJSON(dst, p.Tools)
	dst = append(dst, `,"toolCount":`...)
	dst = strconv.AppendInt(dst, int64(p.ToolCount), 10)
	if p.DeviceID != "" {
		dst = append(dst, `,"deviceId":`...)
		dst = appendJSONStringSSE(dst, p.DeviceID)
	}
	dst = append(dst, '}')
	return dst
}
