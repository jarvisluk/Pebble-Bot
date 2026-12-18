package harness

import (
	"bytes"
	"encoding/json"
)

var (
	agyStepUpdateToken    = []byte(`"step_update"`)
	agyAgentResponseToken = []byte(`"agent_response"`)
)

func parseFastJSONBool(buf []byte, i int) (bool, int, bool) {
	n := len(buf)
	if i+4 <= n && string(buf[i:i+4]) == "true" {
		return true, i + 4, true
	}
	if i+5 <= n && string(buf[i:i+5]) == "false" {
		return false, i + 5, true
	}
	return false, i, false
}

func parseFastJSONInt(buf []byte, i int) (int, int, bool) {
	n := len(buf)
	if i >= n {
		return 0, i, false
	}
	neg := false
	if buf[i] == '-' {
		neg = true
		i++
		if i >= n {
			return 0, i, false
		}
	}
	if buf[i] < '0' || buf[i] > '9' {
		return 0, i, false
	}
	val := 0
	for i < n && buf[i] >= '0' && buf[i] <= '9' {
		val = val*10 + int(buf[i]-'0')
		i++
	}
	if i < n && (buf[i] == '.' || buf[i] == 'e' || buf[i] == 'E') {
		return 0, i, false
	}
	if neg {
		val = -val
	}
	return val, i, true
}

// decodeClaudeStreamDeltaFast parses Claude CLI stream_event/content_block_delta
// JSON lines without encoding/json reflection. Returns handled=false on \uXXXX
// escapes or unexpected syntax so callers fall back to json.Unmarshal.
func decodeClaudeStreamDeltaFast(line []byte) (claudeStreamDeltaFast, bool) {
	n := len(line)
	i := skipJSONWS(line, 0)
	if i >= n || line[i] != '{' {
		return claudeStreamDeltaFast{}, false
	}
	i = skipJSONWS(line, i+1)
	var out claudeStreamDeltaFast
	if i < n && line[i] == '}' {
		return out, true
	}
	for {
		key, next, ok := scanJSONKey(line, i)
		if !ok {
			return claudeStreamDeltaFast{}, false
		}
		i = skipJSONWS(line, next)
		if i >= n || line[i] != ':' {
			return claudeStreamDeltaFast{}, false
		}
		i = skipJSONWS(line, i+1)
		switch string(key) {
		case "type":
			s, nx, ok := decodeFastJSONString(line, i)
			if !ok {
				return claudeStreamDeltaFast{}, false
			}
			out.Type, i = s, nx
		case "session_id":
			s, nx, ok := decodeFastJSONString(line, i)
			if !ok {
				return claudeStreamDeltaFast{}, false
			}
			out.SessionID, i = s, nx
		case "parent_tool_use_id":
			if i+4 <= n && string(line[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(line, i)
				if !ok {
					return claudeStreamDeltaFast{}, false
				}
				out.ParentToolUseID, i = s, nx
			}
		case "isSidechain":
			b, nx, ok := parseFastJSONBool(line, i)
			if !ok {
				return claudeStreamDeltaFast{}, false
			}
			out.IsSidechain, i = b, nx
		case "event":
			if i >= n || line[i] != '{' {
				return claudeStreamDeltaFast{}, false
			}
			nx, ok := parseClaudeEventObjFast(line, i, &out)
			if !ok {
				return claudeStreamDeltaFast{}, false
			}
			i = nx
		default:
			nx, ok := skipFastJSONValue(line, i)
			if !ok {
				return claudeStreamDeltaFast{}, false
			}
			i = nx
		}
		i = skipJSONWS(line, i)
		if i >= n {
			return claudeStreamDeltaFast{}, false
		}
		if line[i] == '}' {
			i = skipJSONWS(line, i+1)
			return out, i == n
		}
		if line[i] != ',' {
			return claudeStreamDeltaFast{}, false
		}
		i = skipJSONWS(line, i+1)
	}
}

func parseClaudeEventObjFast(buf []byte, i int, out *claudeStreamDeltaFast) (int, bool) {
	n := len(buf)
	i = skipJSONWS(buf, i+1)
	if i < n && buf[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanJSONKey(buf, i)
		if !ok {
			return i, false
		}
		i = skipJSONWS(buf, next)
		if i >= n || buf[i] != ':' {
			return i, false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "type":
			s, nx, ok := decodeFastJSONString(buf, i)
			if !ok {
				return i, false
			}
			out.Event.Type, i = s, nx
		case "delta":
			if i >= n || buf[i] != '{' {
				return i, false
			}
			nx, ok := parseClaudeDeltaObjFast(buf, i, out)
			if !ok {
				return i, false
			}
			i = nx
		default:
			nx, ok := skipFastJSONValue(buf, i)
			if !ok {
				return i, false
			}
			i = nx
		}
		i = skipJSONWS(buf, i)
		if i >= n {
			return i, false
		}
		if buf[i] == '}' {
			return i + 1, true
		}
		if buf[i] != ',' {
			return i, false
		}
		i = skipJSONWS(buf, i+1)
	}
}

func parseClaudeDeltaObjFast(buf []byte, i int, out *claudeStreamDeltaFast) (int, bool) {
	n := len(buf)
	i = skipJSONWS(buf, i+1)
	if i < n && buf[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanJSONKey(buf, i)
		if !ok {
			return i, false
		}
		i = skipJSONWS(buf, next)
		if i >= n || buf[i] != ':' {
			return i, false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "type":
			s, nx, ok := decodeFastJSONString(buf, i)
			if !ok {
				return i, false
			}
			out.Event.Delta.Type, i = s, nx
		case "text":
			s, nx, ok := decodeFastJSONString(buf, i)
			if !ok {
				return i, false
			}
			out.Event.Delta.Text, i = s, nx
		case "thinking":
			s, nx, ok := decodeFastJSONString(buf, i)
			if !ok {
				return i, false
			}
			out.Event.Delta.Thinking, i = s, nx
		default:
			nx, ok := skipFastJSONValue(buf, i)
			if !ok {
				return i, false
			}
			i = nx
		}
		i = skipJSONWS(buf, i)
		if i >= n {
			return i, false
		}
		if buf[i] == '}' {
			return i + 1, true
		}
		if buf[i] != ',' {
			return i, false
		}
		i = skipJSONWS(buf, i+1)
	}
}

// decodeOpenCodeDeltaFast decodes OpenCode session.text.delta / session.reasoning.delta
// payloads without reflection. Returns handled=false on \uXXXX or non-standard JSON.
func decodeOpenCodeDeltaFast(raw []byte) (ocDeltaEvent, bool) {
	n := len(raw)
	i := skipJSONWS(raw, 0)
	if i >= n || raw[i] != '{' {
		return ocDeltaEvent{}, false
	}
	i = skipJSONWS(raw, i+1)
	var out ocDeltaEvent
	if i < n && raw[i] == '}' {
		i = skipJSONWS(raw, i+1)
		return out, i == n
	}
	for {
		key, next, ok := scanJSONKey(raw, i)
		if !ok {
			return ocDeltaEvent{}, false
		}
		i = skipJSONWS(raw, next)
		if i >= n || raw[i] != ':' {
			return ocDeltaEvent{}, false
		}
		i = skipJSONWS(raw, i+1)
		switch string(key) {
		case "executionID":
			if i+4 <= n && string(raw[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(raw, i)
				if !ok {
					return ocDeltaEvent{}, false
				}
				out.ExecutionID, i = s, nx
			}
		case "delta":
			if i+4 <= n && string(raw[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(raw, i)
				if !ok {
					return ocDeltaEvent{}, false
				}
				out.Delta, i = s, nx
			}
		default:
			nx, ok := skipFastJSONValue(raw, i)
			if !ok {
				return ocDeltaEvent{}, false
			}
			i = nx
		}
		i = skipJSONWS(raw, i)
		if i >= n {
			return ocDeltaEvent{}, false
		}
		if raw[i] == '}' {
			i = skipJSONWS(raw, i+1)
			return out, i == n
		}
		if raw[i] != ',' {
			return ocDeltaEvent{}, false
		}
		i = skipJSONWS(raw, i+1)
	}
}

type agyStepTextDeltaFast struct {
	ConversationID     string
	StepConversationID string
	StepIndex          int
	TextDelta          string
}

// decodeAgyStepTextDeltaFast decodes Agy stream-json step_update agent_response
// lines without reflection. Returns ok=true only when the line is a valid
// step_update with step_type=="agent_response".
func decodeAgyStepTextDeltaFast(line []byte) (agyStepTextDeltaFast, bool) {
	if !bytes.Contains(line, agyStepUpdateToken) || !bytes.Contains(line, agyAgentResponseToken) {
		return agyStepTextDeltaFast{}, false
	}
	n := len(line)
	i := skipJSONWS(line, 0)
	if i >= n || line[i] != '{' {
		return agyStepTextDeltaFast{}, false
	}
	i = skipJSONWS(line, i+1)
	var out agyStepTextDeltaFast
	var evName, stepType string
	var hasStepUpdate bool
	if i < n && line[i] == '}' {
		return agyStepTextDeltaFast{}, false
	}
	for {
		key, next, ok := scanJSONKey(line, i)
		if !ok {
			return agyStepTextDeltaFast{}, false
		}
		i = skipJSONWS(line, next)
		if i >= n || line[i] != ':' {
			return agyStepTextDeltaFast{}, false
		}
		i = skipJSONWS(line, i+1)
		switch string(key) {
		case "event":
			s, nx, ok := decodeFastJSONString(line, i)
			if !ok {
				return agyStepTextDeltaFast{}, false
			}
			evName, i = s, nx
		case "conversation_id":
			if i+4 <= n && string(line[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(line, i)
				if !ok {
					return agyStepTextDeltaFast{}, false
				}
				out.ConversationID, i = s, nx
			}
		case "step_update":
			if i >= n || line[i] != '{' {
				return agyStepTextDeltaFast{}, false
			}
			hasStepUpdate = true
			nx, st, ok := parseAgyStepUpdateObjFast(line, i, &out)
			if !ok {
				return agyStepTextDeltaFast{}, false
			}
			stepType, i = st, nx
		default:
			nx, ok := skipFastJSONValue(line, i)
			if !ok {
				return agyStepTextDeltaFast{}, false
			}
			i = nx
		}
		i = skipJSONWS(line, i)
		if i >= n {
			return agyStepTextDeltaFast{}, false
		}
		if line[i] == '}' {
			i = skipJSONWS(line, i+1)
			if i != n || evName != "step_update" || !hasStepUpdate || stepType != "agent_response" {
				return agyStepTextDeltaFast{}, false
			}
			return out, true
		}
		if line[i] != ',' {
			return agyStepTextDeltaFast{}, false
		}
		i = skipJSONWS(line, i+1)
	}
}

func parseAgyStepUpdateObjFast(buf []byte, i int, out *agyStepTextDeltaFast) (int, string, bool) {
	n := len(buf)
	i = skipJSONWS(buf, i+1)
	var stepType string
	if i < n && buf[i] == '}' {
		return i + 1, "", true
	}
	for {
		key, next, ok := scanJSONKey(buf, i)
		if !ok {
			return i, "", false
		}
		i = skipJSONWS(buf, next)
		if i >= n || buf[i] != ':' {
			return i, "", false
		}
		i = skipJSONWS(buf, i+1)
		switch string(key) {
		case "conversation_id":
			if i+4 <= n && string(buf[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(buf, i)
				if !ok {
					return i, "", false
				}
				out.StepConversationID, i = s, nx
			}
		case "step_index":
			v, nx, ok := parseFastJSONInt(buf, i)
			if !ok {
				return i, "", false
			}
			out.StepIndex, i = v, nx
		case "step_type":
			s, nx, ok := decodeFastJSONString(buf, i)
			if !ok {
				return i, "", false
			}
			stepType, i = s, nx
		case "text_delta":
			if i+4 <= n && string(buf[i:i+4]) == "null" {
				i += 4
			} else {
				s, nx, ok := decodeFastJSONString(buf, i)
				if !ok {
					return i, "", false
				}
				out.TextDelta, i = s, nx
			}
		default:
			nx, ok := skipFastJSONValue(buf, i)
			if !ok {
				return i, "", false
			}
			i = nx
		}
		i = skipJSONWS(buf, i)
		if i >= n {
			return i, "", false
		}
		if buf[i] == '}' {
			return i + 1, stepType, true
		}
		if buf[i] != ',' {
			return i, "", false
		}
		i = skipJSONWS(buf, i+1)
	}
}

// decodeAgyEventLine decodes an Agy stream-json line, using the zero-reflection
// fast path for step_update/agent_response text deltas and falling back to
// encoding/json for tools, results, or escaped unicode.
func decodeAgyEventLine(line []byte) (agyStepTextDeltaFast, bool, agyEvent, bool) {
	if fast, ok := decodeAgyStepTextDeltaFast(line); ok {
		return fast, true, agyEvent{}, true
	}
	var evt agyEvent
	if json.Unmarshal(line, &evt) != nil {
		return agyStepTextDeltaFast{}, false, agyEvent{}, false
	}
	return agyStepTextDeltaFast{}, false, evt, true
}
