package harness

import (
	"bytes"
	"encoding/json"
)

var (
	codexMethodAgentDelta     = []byte("item/agentMessage/delta")
	codexMethodReasoningDelta = []byte("item/reasoning/")
)

type codexOutRequest struct {
	ID      any    `json:"id"`
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type codexOutResult struct {
	ID      json.RawMessage `json:"id"`
	JSONRPC string          `json:"jsonrpc"`
	Result  any             `json:"result"`
}

type codexInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// decodeCodexStreamLineFast parses high-frequency Codex JSON-RPC notification
// lines ("item/agentMessage/delta", "item/reasoning/summaryTextDelta",
// "item/reasoning/textDelta") directly from the raw line without invoking
// encoding/json reflection or allocating a json.RawMessage copy of params.
// Returns ok=false for server requests (non-null id), other methods, or any
// non-standard syntax so callers seamlessly fall back to json.Unmarshal.
func decodeCodexStreamLineFast(line []byte) (method, threadID, itemID, delta string, ok bool) {
	if !bytes.Contains(line, codexMethodAgentDelta) && !bytes.Contains(line, codexMethodReasoningDelta) {
		return "", "", "", "", false
	}
	i := skipJSONWS(line, 0)
	if i >= len(line) || line[i] != '{' {
		return "", "", "", "", false
	}
	i++
	var hasParams bool
	for {
		i = skipJSONWS(line, i)
		if i >= len(line) {
			return "", "", "", "", false
		}
		if line[i] == '}' {
			i = skipJSONWS(line, i+1)
			if i != len(line) {
				return "", "", "", "", false
			}
			break
		}
		key, next, keyOK := scanJSONKey(line, i)
		if !keyOK {
			return "", "", "", "", false
		}
		i = skipJSONWS(line, next)
		if i >= len(line) || line[i] != ':' {
			return "", "", "", "", false
		}
		i = skipJSONWS(line, i+1)
		switch string(key) {
		case "method":
			rawMethod, vNext, hasEsc, vOK := scanJSONStringRaw(line, i)
			if !vOK {
				return "", "", "", "", false
			}
			if !hasEsc {
				switch string(rawMethod) {
				case "item/agentMessage/delta":
					method = "item/agentMessage/delta"
				case "item/reasoning/summaryTextDelta":
					method = "item/reasoning/summaryTextDelta"
				case "item/reasoning/textDelta":
					method = "item/reasoning/textDelta"
				default:
					return "", "", "", "", false
				}
			} else {
				m, _, dOK := decodeFastJSONString(line, i)
				if !dOK {
					return "", "", "", "", false
				}
				switch m {
				case "item/agentMessage/delta", "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
					method = m
				default:
					return "", "", "", "", false
				}
			}
			i = vNext
		case "id":
			// Only notifications (no id or id:null) take the fast path.
			if i+4 <= len(line) && string(line[i:i+4]) == "null" {
				i += 4
			} else {
				return "", "", "", "", false
			}
		case "params":
			tid, iid, d, vNext, pOK := decodeCodexDeltaParamsAt(line, i)
			if !pOK {
				return "", "", "", "", false
			}
			threadID, itemID, delta, hasParams, i = tid, iid, d, true, vNext
		default:
			vNext, vOK := skipFastJSONValue(line, i)
			if !vOK {
				return "", "", "", "", false
			}
			i = vNext
		}
		i = skipJSONWS(line, i)
		if i >= len(line) {
			return "", "", "", "", false
		}
		if line[i] == ',' {
			i++
			continue
		}
		if line[i] == '}' {
			i = skipJSONWS(line, i+1)
			if i != len(line) {
				return "", "", "", "", false
			}
			break
		}
		return "", "", "", "", false
	}
	if method == "" || !hasParams {
		return "", "", "", "", false
	}
	return method, threadID, itemID, delta, true
}
