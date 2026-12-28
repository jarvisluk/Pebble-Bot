package harness

import (
	"bytes"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	acpSessionUpdateBytes = []byte(`"session/update"`)
	acpAgentChunkBytes    = []byte(`"agent_`)
	piMessageUpdateBytes  = []byte(`"message_update"`)
)

func skipJSONWS(buf []byte, i int) int {
	n := len(buf)
	for i < n && (buf[i] == ' ' || buf[i] == '\t' || buf[i] == '\r' || buf[i] == '\n') {
		i++
	}
	return i
}

// scanJSONKey scans an unescaped JSON object key and returns the raw slice
// without allocating a string. Returns ok=false if escaped or malformed.
func scanJSONKey(buf []byte, i int) ([]byte, int, bool) {
	n := len(buf)
	if i >= n || buf[i] != '"' {
		return nil, i, false
	}
	i++
	start := i
	for i < n && buf[i] != '"' {
		if buf[i] == '\\' || buf[i] < 0x20 {
			return nil, i, false
		}
		i++
	}
	if i >= n {
		return nil, i, false
	}
	return buf[start:i], i + 1, true
}

func parseFastHex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for k := 0; k < 4; k++ {
		c := b[k]
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case c >= 'a' && c <= 'f':
			v = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = rune(c-'A') + 10
		default:
			return 0, false
		}
		r = (r << 4) | v
	}
	return r, true
}

// scanJSONStringRaw scans a JSON string without allocating when it has no escapes.
// Returns hasEscape=true when the caller needs unescaping. Supports \uXXXX
// escapes (including UTF-16 surrogate pairs) directly so streaming chunks with
// HTML-escaped <, >, & or Unicode escapes stay on the fast path.
func scanJSONStringRaw(buf []byte, i int) (raw []byte, next int, hasEscape bool, ok bool) {
	n := len(buf)
	if i >= n || buf[i] != '"' {
		return nil, i, false, false
	}
	i++
	start := i
	for i < n {
		c := buf[i]
		if c == '"' {
			return buf[start:i], i + 1, hasEscape, true
		}
		if c == '\\' {
			hasEscape = true
			if i+1 >= n {
				return nil, i, false, false
			}
			if buf[i+1] == 'u' {
				if i+6 > n {
					return nil, i, false, false
				}
				if _, hexOK := parseFastHex4(buf[i+2 : i+6]); !hexOK {
					return nil, i, false, false
				}
				i += 6
				continue
			}
			i += 2
			continue
		}
		if c < 0x20 {
			return nil, i, false, false
		}
		i++
	}
	return nil, i, false, false
}

func decodeFastJSONString(buf []byte, i int) (string, int, bool) {
	raw, next, hasEsc, ok := scanJSONStringRaw(buf, i)
	if !ok {
		return "", i, false
	}
	if !hasEsc {
		return string(raw), next, true
	}
	var stackBuf [256]byte
	var out []byte
	if len(raw) <= len(stackBuf) {
		out = stackBuf[:0]
	} else {
		out = make([]byte, 0, len(raw))
	}
	for j := 0; j < len(raw); {
		c := raw[j]
		if c != '\\' {
			out = append(out, c)
			j++
			continue
		}
		j++
		if j >= len(raw) {
			return "", i, false
		}
		switch raw[j] {
		case '"', '\\', '/':
			out = append(out, raw[j])
			j++
		case 'b':
			out = append(out, '\b')
			j++
		case 'f':
			out = append(out, '\f')
			j++
		case 'n':
			out = append(out, '\n')
			j++
		case 'r':
			out = append(out, '\r')
			j++
		case 't':
			out = append(out, '\t')
			j++
		case 'u':
			r1, hexOK := parseFastHex4(raw[j+1:])
			if !hexOK {
				return "", i, false
			}
			j += 5
			if utf16.IsSurrogate(r1) {
				if j+6 <= len(raw) && raw[j] == '\\' && raw[j+1] == 'u' {
					if r2, hexOK2 := parseFastHex4(raw[j+2:]); hexOK2 {
						if dec := utf16.DecodeRune(r1, r2); dec != utf8.RuneError {
							out = utf8.AppendRune(out, dec)
							j += 6
							continue
						}
					}
				}
				out = utf8.AppendRune(out, utf8.RuneError)
				continue
			}
			out = utf8.AppendRune(out, r1)
		default:
			return "", i, false
		}
	}
	return string(out), next, true
}

// skipFastJSONValue skips a single JSON value (string, number, bool, null, object, array).
func skipFastJSONValue(buf []byte, i int) (int, bool) {
	n := len(buf)
	i = skipJSONWS(buf, i)
	if i >= n {
		return i, false
	}
	switch buf[i] {
	case '"':
		i++
		for i < n {
			c := buf[i]
			if c == '"' {
				return i + 1, true
			}
			if c == '\\' {
				if i+1 >= n {
					return i, false
				}
				i += 2
				continue
			}
			if c < 0x20 {
				return i, false
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < n {
			c := buf[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return i, false
	case 't':
		if i+4 <= n && string(buf[i:i+4]) == "true" {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= n && string(buf[i:i+5]) == "false" {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= n && string(buf[i:i+4]) == "null" {
			return i + 4, true
		}
		return i, false
	default:
		// Number
		start := i
		for i < n {
			c := buf[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		return i, i > start
	}
}

// parseFastACPContentObjectAt parses a flat ACP content object starting at buf[i] == '{'
// and returns the text and index immediately after '}'.
func parseFastACPContentObjectAt(buf []byte, i int) (text string, next int, ok bool) {
	n := len(buf)
	if i >= n || buf[i] != '{' {
		return "", i, false
	}
	i++
	var typRaw []byte
	var hasType bool
	var txt string
	first := true
	for {
		i = skipJSONWS(buf, i)
		if i >= n {
			return "", i, false
		}
		if buf[i] == '}' {
			return func() (string, int, bool) {
				if hasType && len(typRaw) > 0 && string(typRaw) != "text" {
					return "", i + 1, true
				}
				return txt, i + 1, true
			}()
		}
		if !first {
			if buf[i] != ',' {
				return "", i, false
			}
			i = skipJSONWS(buf, i+1)
		}
		first = false
		key, nxt, keyOK := scanJSONKey(buf, i)
		if !keyOK {
			return "", i, false
		}
		i = skipJSONWS(buf, nxt)
		if i >= n || buf[i] != ':' {
			return "", i, false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "type":
			raw, n2, hasEsc, sOK := scanJSONStringRaw(buf, i)
			if !sOK || hasEsc {
				return "", i, false
			}
			typRaw, hasType, i = raw, true, n2
		case "text":
			val, n2, sOK := decodeFastJSONString(buf, i)
			if !sOK {
				return "", i, false
			}
			txt, i = val, n2
		default:
			n2, sOK := skipFastJSONValue(buf, i)
			if !sOK {
				return "", i, false
			}
			i = n2
		}
	}
}

func decodeFastACPContentObject(buf []byte) (text string, ok bool) {
	i := skipJSONWS(buf, 0)
	txt, next, ok := parseFastACPContentObjectAt(buf, i)
	if !ok || skipJSONWS(buf, next) != len(buf) {
		return "", false
	}
	return txt, true
}

func decodeFastACPContentArray(buf []byte) (text string, ok bool) {
	i := skipJSONWS(buf, 0)
	n := len(buf)
	if i >= n || buf[i] != '[' {
		return "", false
	}
	i = skipJSONWS(buf, i+1)
	if i < n && buf[i] == ']' {
		return "", skipJSONWS(buf, i+1) == n
	}
	var firstText string
	var sb strings.Builder
	usingBuilder := false
	for {
		txt, next, itemOK := parseFastACPContentObjectAt(buf, i)
		if !itemOK {
			return "", false
		}
		if txt != "" {
			if !usingBuilder {
				if firstText == "" {
					firstText = txt
				} else {
					sb.Grow(len(firstText) + len(txt))
					sb.WriteString(firstText)
					sb.WriteString(txt)
					usingBuilder = true
				}
			} else {
				sb.WriteString(txt)
			}
		}
		i = skipJSONWS(buf, next)
		if i >= n {
			return "", false
		}
		if buf[i] == ']' {
			if skipJSONWS(buf, i+1) != n {
				return "", false
			}
			if usingBuilder {
				return sb.String(), true
			}
			return firstText, true
		}
		if buf[i] != ',' {
			return "", false
		}
		i = skipJSONWS(buf, i+1)
	}
}

func parseFastACPUpdateAt(buf []byte, i int) (kind string, isThought bool, messageID string, text string, next int, ok bool) {
	n := len(buf)
	if i >= n || buf[i] != '{' {
		return "", false, "", "", i, false
	}
	i++
	first := true
	for {
		i = skipJSONWS(buf, i)
		if i >= n {
			return "", false, "", "", i, false
		}
		if buf[i] == '}' {
			if kind == "" {
				return "", false, "", "", i, false
			}
			return kind, isThought, messageID, text, i + 1, true
		}
		if !first {
			if buf[i] != ',' {
				return "", false, "", "", i, false
			}
			i = skipJSONWS(buf, i+1)
		}
		first = false
		key, nxt, keyOK := scanJSONKey(buf, i)
		if !keyOK {
			return "", false, "", "", i, false
		}
		i = skipJSONWS(buf, nxt)
		if i >= n || buf[i] != ':' {
			return "", false, "", "", i, false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "sessionUpdate":
			raw, n2, hasEsc, sOK := scanJSONStringRaw(buf, i)
			if !sOK || hasEsc {
				return "", false, "", "", i, false
			}
			switch string(raw) {
			case "agent_message_chunk":
				kind, isThought = "agent_message_chunk", false
			case "agent_message":
				kind, isThought = "agent_message", false
			case "agent_thought_chunk":
				kind, isThought = "agent_thought_chunk", true
			case "agent_thought":
				kind, isThought = "agent_thought", true
			default:
				return "", false, "", "", i, false
			}
			i = n2
		case "messageId":
			val, n2, sOK := decodeFastJSONString(buf, i)
			if !sOK {
				return "", false, "", "", i, false
			}
			messageID, i = val, n2
		case "content":
			if i >= n || buf[i] != '{' {
				return "", false, "", "", i, false
			}
			txt, n2, cOK := parseFastACPContentObjectAt(buf, i)
			if !cOK {
				return "", false, "", "", i, false
			}
			text, i = txt, n2
		default:
			n2, sOK := skipFastJSONValue(buf, i)
			if !sOK {
				return "", false, "", "", i, false
			}
			i = n2
		}
	}
}

func parseFastACPParamsAt(buf []byte, i int) (kind string, isThought bool, messageID string, text string, next int, ok bool) {
	n := len(buf)
	if i >= n || buf[i] != '{' {
		return "", false, "", "", i, false
	}
	i++
	foundUpdate := false
	first := true
	for {
		i = skipJSONWS(buf, i)
		if i >= n {
			return "", false, "", "", i, false
		}
		if buf[i] == '}' {
			if !foundUpdate {
				return "", false, "", "", i, false
			}
			return kind, isThought, messageID, text, i + 1, true
		}
		if !first {
			if buf[i] != ',' {
				return "", false, "", "", i, false
			}
			i = skipJSONWS(buf, i+1)
		}
		first = false
		key, nxt, keyOK := scanJSONKey(buf, i)
		if !keyOK {
			return "", false, "", "", i, false
		}
		i = skipJSONWS(buf, nxt)
		if i >= n || buf[i] != ':' {
			return "", false, "", "", i, false
		}
		i = skipJSONWS(buf, i+1)
		if string(key) == "update" {
			k, th, mid, txt, n2, uOK := parseFastACPUpdateAt(buf, i)
			if !uOK {
				return "", false, "", "", i, false
			}
			kind, isThought, messageID, text, foundUpdate, i = k, th, mid, txt, true, n2
		} else {
			n2, sOK := skipFastJSONValue(buf, i)
			if !sOK {
				return "", false, "", "", i, false
			}
			i = n2
		}
	}
}

// decodeACPStreamDelta parses a high-frequency ACP JSON-RPC notification line
// ("session/update" with "agent_message_chunk" or "agent_thought_chunk") in a
// single zero-reflection pass. Returns ok=false on requests (with "id"),
// non-chunk updates, array content, or \uXXXX escapes so callers fall back to
// standard json.Unmarshal.
func decodeACPStreamDelta(line []byte) (kind string, isThought bool, messageID string, text string, ok bool) {
	if !bytes.Contains(line, acpSessionUpdateBytes) || !bytes.Contains(line, acpAgentChunkBytes) {
		return "", false, "", "", false
	}
	n := len(line)
	i := skipJSONWS(line, 0)
	if i >= n || line[i] != '{' {
		return "", false, "", "", false
	}
	i++
	isSessionUpdate := false
	hasParams := false
	first := true
	for {
		i = skipJSONWS(line, i)
		if i >= n {
			return "", false, "", "", false
		}
		if line[i] == '}' {
			i++
			break
		}
		if !first {
			if line[i] != ',' {
				return "", false, "", "", false
			}
			i = skipJSONWS(line, i+1)
		}
		first = false
		key, next, keyOK := scanJSONKey(line, i)
		if !keyOK {
			return "", false, "", "", false
		}
		i = skipJSONWS(line, next)
		if i >= n || line[i] != ':' {
			return "", false, "", "", false
		}
		i = skipJSONWS(line, i+1)
		switch string(key) {
		case "id":
			return "", false, "", "", false
		case "method":
			raw, nxt, hasEsc, sOK := scanJSONStringRaw(line, i)
			if !sOK || hasEsc || string(raw) != "session/update" {
				return "", false, "", "", false
			}
			isSessionUpdate = true
			i = nxt
		case "params":
			k, th, mid, txt, nxt, pOK := parseFastACPParamsAt(line, i)
			if !pOK {
				return "", false, "", "", false
			}
			kind, isThought, messageID, text, hasParams, i = k, th, mid, txt, true, nxt
		default:
			nxt, sOK := skipFastJSONValue(line, i)
			if !sOK {
				return "", false, "", "", false
			}
			i = nxt
		}
	}
	if !isSessionUpdate || !hasParams || skipJSONWS(line, i) != n {
		return "", false, "", "", false
	}
	return kind, isThought, messageID, text, true
}

// decodePiStreamDelta parses a high-frequency Pi RPC message_update delta line
// (text_delta, thinking_delta, reasoning_delta) without encoding/json reflection.
func decodePiStreamDelta(line []byte) (isThought bool, delta string, ok bool) {
	if !bytes.Contains(line, piMessageUpdateBytes) {
		return false, "", false
	}
	n := len(line)
	i := skipJSONWS(line, 0)
	if i >= n || line[i] != '{' {
		return false, "", false
	}
	i++
	isMsgUpdate := false
	hasAME := false
	first := true
	for {
		i = skipJSONWS(line, i)
		if i >= n {
			return false, "", false
		}
		if line[i] == '}' {
			i++
			break
		}
		if !first {
			if line[i] != ',' {
				return false, "", false
			}
			i = skipJSONWS(line, i+1)
		}
		first = false
		key, next, keyOK := scanJSONKey(line, i)
		if !keyOK {
			return false, "", false
		}
		i = skipJSONWS(line, next)
		if i >= n || line[i] != ':' {
			return false, "", false
		}
		i = skipJSONWS(line, i+1)
		switch string(key) {
		case "type":
			raw, nxt, hasEsc, sOK := scanJSONStringRaw(line, i)
			if !sOK || hasEsc || string(raw) != "message_update" {
				return false, "", false
			}
			isMsgUpdate = true
			i = nxt
		case "assistantMessageEvent":
			th, d, nxt, pOK := decodePiAssistantMessageEventAt(line, i)
			if !pOK {
				return false, "", false
			}
			isThought, delta, hasAME, i = th, d, true, nxt
		default:
			nxt, sOK := skipFastJSONValue(line, i)
			if !sOK {
				return false, "", false
			}
			i = nxt
		}
	}
	if !isMsgUpdate || !hasAME || skipJSONWS(line, i) != n {
		return false, "", false
	}
	return isThought, delta, true
}

func decodePiAssistantMessageEventAt(buf []byte, i int) (isThought bool, delta string, next int, ok bool) {
	n := len(buf)
	ai := skipJSONWS(buf, i)
	if ai >= n || buf[ai] != '{' {
		return false, "", 0, false
	}
	ai++
	matchedKind := false
	first := true
	for {
		ai = skipJSONWS(buf, ai)
		if ai >= n {
			return false, "", 0, false
		}
		if buf[ai] == '}' {
			ai++
			break
		}
		if !first {
			if buf[ai] != ',' {
				return false, "", 0, false
			}
			ai = skipJSONWS(buf, ai+1)
		}
		first = false
		key, nxtKey, keyOK := scanJSONKey(buf, ai)
		if !keyOK {
			return false, "", 0, false
		}
		ai = skipJSONWS(buf, nxtKey)
		if ai >= n || buf[ai] != ':' {
			return false, "", 0, false
		}
		ai = skipJSONWS(buf, ai+1)
		switch string(key) {
		case "type":
			raw, nxt, hasEsc, sOK := scanJSONStringRaw(buf, ai)
			if !sOK || hasEsc {
				return false, "", 0, false
			}
			switch string(raw) {
			case "text_delta":
				isThought, matchedKind = false, true
			case "thinking_delta", "reasoning_delta":
				isThought, matchedKind = true, true
			default:
				return false, "", 0, false
			}
			ai = nxt
		case "delta":
			val, nxt, sOK := decodeFastJSONString(buf, ai)
			if !sOK {
				return false, "", 0, false
			}
			delta = val
			ai = nxt
		default:
			nxt, sOK := skipFastJSONValue(buf, ai)
			if !sOK {
				return false, "", 0, false
			}
			ai = nxt
		}
	}
	if !matchedKind {
		return false, "", 0, false
	}
	return isThought, delta, ai, true
}

// decodeCodexDeltaParams parses Codex app-server item/agentMessage/delta and
// item/reasoning/*Delta JSON params without encoding/json reflection.
func decodeCodexDeltaParams(buf []byte) (threadID, itemID, delta string, ok bool) {
	threadID, itemID, delta, next, ok := decodeCodexDeltaParamsAt(buf, 0)
	if !ok || skipJSONWS(buf, next) != len(buf) {
		return "", "", "", false
	}
	return threadID, itemID, delta, true
}

func decodeCodexDeltaParamsAt(buf []byte, i int) (threadID, itemID, delta string, next int, ok bool) {
	n := len(buf)
	i = skipJSONWS(buf, i)
	if i >= n || buf[i] != '{' {
		return "", "", "", 0, false
	}
	i++
	first := true
	for {
		i = skipJSONWS(buf, i)
		if i >= n {
			return "", "", "", 0, false
		}
		if buf[i] == '}' {
			i++
			break
		}
		if !first {
			if buf[i] != ',' {
				return "", "", "", 0, false
			}
			i = skipJSONWS(buf, i+1)
		}
		first = false
		key, nxtKey, keyOK := scanJSONKey(buf, i)
		if !keyOK {
			return "", "", "", 0, false
		}
		i = skipJSONWS(buf, nxtKey)
		if i >= n || buf[i] != ':' {
			return "", "", "", 0, false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "threadId":
			val, nxt, sOK := decodeFastJSONString(buf, i)
			if !sOK {
				return "", "", "", 0, false
			}
			threadID, i = val, nxt
		case "itemId":
			val, nxt, sOK := decodeFastJSONString(buf, i)
			if !sOK {
				return "", "", "", 0, false
			}
			itemID, i = val, nxt
		case "delta":
			val, nxt, sOK := decodeFastJSONString(buf, i)
			if !sOK {
				return "", "", "", 0, false
			}
			delta, i = val, nxt
		default:
			nxt, sOK := skipFastJSONValue(buf, i)
			if !sOK {
				return "", "", "", 0, false
			}
			i = nxt
		}
	}
	return threadID, itemID, delta, i, true
}
