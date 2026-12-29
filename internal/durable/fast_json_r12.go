package durable

import (
	"encoding/json"
	"strconv"
	"time"
	"unicode/utf8"
)

const durableHexDigits = "0123456789abcdef"

func appendJSONStringDurable(dst []byte, s string) []byte {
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
				dst = append(dst, '\\', 'u', '0', '0', durableHexDigits[b>>4], durableHexDigits[b&0x0f])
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
			dst = append(dst, '\\', 'u', '2', '0', '2', durableHexDigits[c&0xf])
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

func appendJSONTimeDurable(dst []byte, t time.Time) ([]byte, bool) {
	if y := t.Year(); y < 0 || y >= 10000 {
		return dst, false
	}
	dst = append(dst, '"')
	dst = t.AppendFormat(dst, time.RFC3339Nano)
	dst = append(dst, '"')
	return dst, true
}

func marshalLeaseEnvelopeFast(env leaseEnvelope) ([]byte, error) {
	dst := make([]byte, 0, 224)
	dst = append(dst, `{"lease":{"taskId":`...)
	dst = appendJSONStringDurable(dst, env.Lease.TaskID)
	dst = append(dst, `,"ownerPeer":`...)
	dst = appendJSONStringDurable(dst, env.Lease.OwnerPeer)
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendUint(dst, env.Lease.Epoch, 10)
	dst = append(dst, `,"acquiredAt":`...)
	var ok bool
	if dst, ok = appendJSONTimeDurable(dst, env.Lease.AcquiredAt); !ok {
		return json.Marshal(env)
	}
	dst = append(dst, `,"expiresAt":`...)
	if dst, ok = appendJSONTimeDurable(dst, env.Lease.ExpiresAt); !ok {
		return json.Marshal(env)
	}
	if env.Lease.Active {
		dst = append(dst, `,"active":true},"updatedAt":`...)
	} else {
		dst = append(dst, `,"active":false},"updatedAt":`...)
	}
	if dst, ok = appendJSONTimeDurable(dst, env.UpdatedAt); !ok {
		return json.Marshal(env)
	}
	dst = append(dst, '}')
	return dst, nil
}

// isCompactHTMLSafeJSON reports whether raw is already valid compact JSON
// with no characters that encoding/json would HTML-escape (<, >, &) or strip.
func isCompactHTMLSafeJSON(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	inStr := false
	escaped := false
	for _, b := range raw {
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inStr = false
				continue
			}
			if b < 0x20 || b == '<' || b == '>' || b == '&' || b >= 0x80 {
				return false
			}
			continue
		}
		if b == '"' {
			inStr = true
			continue
		}
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '<' || b == '>' || b == '&' {
			return false
		}
	}
	return !inStr && json.Valid(raw)
}

func marshalStepRecordFast(r StepRecord) ([]byte, error) {
	if len(r.Payload) > 0 && !isCompactHTMLSafeJSON(r.Payload) {
		return json.Marshal(r)
	}
	dst := make([]byte, 0, 256+len(r.Payload)+len(r.Error))
	dst = append(dst, '{')
	if r.LogSeq != 0 {
		dst = append(dst, `"logSeq":`...)
		dst = strconv.AppendUint(dst, r.LogSeq, 10)
		dst = append(dst, ',')
	}
	dst = append(dst, `"taskId":`...)
	dst = appendJSONStringDurable(dst, r.TaskID)
	if r.StepSeq != 0 {
		dst = append(dst, `,"stepSeq":`...)
		dst = strconv.AppendUint(dst, r.StepSeq, 10)
	}
	dst = append(dst, `,"eventKind":`...)
	dst = appendJSONStringDurable(dst, string(r.EventKind))
	if r.StepKind != "" {
		dst = append(dst, `,"stepKind":`...)
		dst = appendJSONStringDurable(dst, r.StepKind)
	}
	if r.State != "" {
		dst = append(dst, `,"state":`...)
		dst = appendJSONStringDurable(dst, string(r.State))
	}
	if r.Status != "" {
		dst = append(dst, `,"status":`...)
		dst = appendJSONStringDurable(dst, string(r.Status))
	}
	dst = append(dst, `,"leaseEpoch":`...)
	dst = strconv.AppendUint(dst, r.LeaseEpoch, 10)
	if r.OwnerPeer != "" {
		dst = append(dst, `,"ownerPeer":`...)
		dst = appendJSONStringDurable(dst, r.OwnerPeer)
	}
	if r.IdempotencyKey != "" {
		dst = append(dst, `,"idempotencyKey":`...)
		dst = appendJSONStringDurable(dst, r.IdempotencyKey)
	}
	if len(r.Payload) > 0 {
		dst = append(dst, `,"payload":`...)
		dst = append(dst, r.Payload...)
	}
	if r.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONStringDurable(dst, r.Error)
	}
	dst = append(dst, `,"createdAt":`...)
	var ok bool
	if dst, ok = appendJSONTimeDurable(dst, r.CreatedAt); !ok {
		return json.Marshal(r)
	}
	dst = append(dst, '}')
	return dst, nil
}

func skipDurableWS(b []byte, i int) int {
	if i < len(b) && b[i] > ' ' {
		return i
	}
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// scanSimpleJSONString scans a JSON string starting at b[i] == '"'.
// Returns the unescaped string content, next index after closing '"', and ok=false
// if an escape sequence or invalid syntax is encountered (caller falls back to encoding/json).
func scanSimpleJSONString(b []byte, i int) (string, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return string(b[start:i]), i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return "", i, false
		}
		i++
	}
	return "", i, false
}

func scanSimpleJSONKey(b []byte, i int) ([]byte, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return nil, i, false
	}
	i++
	start := i
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return b[start:i], i + 1, true
		}
		if c == '\\' || c < 0x20 {
			return nil, i, false
		}
		i++
	}
	return nil, i, false
}

func scanJSONUint64(b []byte, i int) (uint64, int, bool) {
	start := i
	var v uint64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		d := uint64(b[i] - '0')
		if v > (^uint64(0)-d)/10 {
			return 0, i, false
		}
		v = v*10 + d
		i++
	}
	if i == start {
		return 0, i, false
	}
	return v, i, true
}

func scanJSONBool(b []byte, i int) (bool, int, bool) {
	if i+4 <= len(b) && b[i] == 't' && b[i+1] == 'r' && b[i+2] == 'u' && b[i+3] == 'e' {
		return true, i + 4, true
	}
	if i+5 <= len(b) && b[i] == 'f' && b[i+1] == 'a' && b[i+2] == 'l' && b[i+3] == 's' && b[i+4] == 'e' {
		return false, i + 5, true
	}
	return false, i, false
}

func parse2DigitsBytes(b []byte) (int, bool) {
	d0, d1 := b[0]-'0', b[1]-'0'
	if d0 > 9 || d1 > 9 {
		return 0, false
	}
	return int(d0)*10 + int(d1), true
}

func parse4DigitsBytes(b []byte) (int, bool) {
	d0, d1, d2, d3 := b[0]-'0', b[1]-'0', b[2]-'0', b[3]-'0'
	if d0 > 9 || d1 > 9 || d2 > 9 || d3 > 9 {
		return 0, false
	}
	return int(d0)*1000 + int(d1)*100 + int(d2)*10 + int(d3), true
}

// parseRFC3339UTCBytes parses "YYYY-MM-DDTHH:MM:SS[.nnnnnnnnn]Z" with zero allocations.
func parseRFC3339UTCBytes(raw []byte) (time.Time, bool) {
	n := len(raw)
	if n < 20 || raw[n-1] != 'Z' || raw[4] != '-' || raw[7] != '-' || raw[10] != 'T' || raw[13] != ':' || raw[16] != ':' {
		return time.Time{}, false
	}
	year, ok := parse4DigitsBytes(raw[0:4])
	if !ok {
		return time.Time{}, false
	}
	month, ok := parse2DigitsBytes(raw[5:7])
	if !ok || month < 1 || month > 12 {
		return time.Time{}, false
	}
	day, ok := parse2DigitsBytes(raw[8:10])
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, ok := parse2DigitsBytes(raw[11:13])
	if !ok || hour > 23 {
		return time.Time{}, false
	}
	minute, ok := parse2DigitsBytes(raw[14:16])
	if !ok || minute > 59 {
		return time.Time{}, false
	}
	sec, ok := parse2DigitsBytes(raw[17:19])
	if !ok || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if raw[19] != '.' {
			return time.Time{}, false
		}
		frac := raw[20 : n-1]
		if len(frac) == 0 || len(frac) > 9 {
			return time.Time{}, false
		}
		mult := 100000000
		for _, ch := range frac {
			d := ch - '0'
			if d > 9 {
				return time.Time{}, false
			}
			nsec += int(d) * mult
			mult /= 10
		}
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, nsec, time.UTC)
	if t.Day() != day || int(t.Month()) != month {
		return time.Time{}, false
	}
	return t, true
}

func scanJSONTime(b []byte, i int) (time.Time, int, bool) {
	raw, next, ok := scanSimpleJSONKey(b, i)
	if !ok {
		return time.Time{}, i, false
	}
	if t, ok := parseRFC3339UTCBytes(raw); ok {
		return t, next, true
	}
	t, err := time.Parse(time.RFC3339Nano, string(raw))
	if err != nil {
		return time.Time{}, i, false
	}
	return t, next, true
}

func internEventKind(raw []byte) EventKind {
	switch string(raw) {
	case string(EventTaskCreated):
		return EventTaskCreated
	case string(EventTaskPlaced):
		return EventTaskPlaced
	case string(EventTaskStateChanged):
		return EventTaskStateChanged
	case string(EventStepStarted):
		return EventStepStarted
	case string(EventStepCompleted):
		return EventStepCompleted
	case string(EventApprovalRequested):
		return EventApprovalRequested
	case string(EventApprovalResolved):
		return EventApprovalResolved
	default:
		return EventKind(raw)
	}
}

func internTaskState(raw []byte) TaskState {
	switch string(raw) {
	case string(StateQueued):
		return StateQueued
	case string(StatePlaced):
		return StatePlaced
	case string(StateRunning):
		return StateRunning
	case string(StateAwaitingApproval):
		return StateAwaitingApproval
	case string(StateResuming):
		return StateResuming
	case string(StateCompleted):
		return StateCompleted
	case string(StateFailed):
		return StateFailed
	case string(StateCancelled):
		return StateCancelled
	default:
		return TaskState(raw)
	}
}

func internStepStatus(raw []byte) StepStatus {
	switch string(raw) {
	case string(StepStatusStarted):
		return StepStatusStarted
	case string(StepStatusDone):
		return StepStatusDone
	case string(StepStatusFailed):
		return StepStatusFailed
	default:
		return StepStatus(raw)
	}
}

// skipJSONValueFast skips a single JSON value and returns the index right after it.
func skipJSONValueFast(b []byte, i int) (int, bool) {
	i = skipDurableWS(b, i)
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			if b[i] == '\\' {
				i += 2
				continue
			}
			if b[i] == '"' {
				return i + 1, true
			}
			if b[i] < 0x20 {
				return i, false
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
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
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				break
			}
			i++
		}
		return i, i > start
	}
}

func parseLeaseObjectFast(b []byte, i int, out *Lease) (int, bool) {
	i = skipDurableWS(b, i)
	if i >= len(b) || b[i] != '{' {
		return i, false
	}
	i = skipDurableWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return i + 1, true
	}
	for i < len(b) {
		key, next, ok := scanSimpleJSONKey(b, i)
		if !ok {
			return i, false
		}
		i = skipDurableWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return i, false
		}
		i = skipDurableWS(b, i+1)
		switch string(key) {
		case "taskId":
			out.TaskID, i, ok = scanSimpleJSONString(b, i)
		case "ownerPeer":
			out.OwnerPeer, i, ok = scanSimpleJSONString(b, i)
		case "epoch":
			out.Epoch, i, ok = scanJSONUint64(b, i)
		case "acquiredAt":
			out.AcquiredAt, i, ok = scanJSONTime(b, i)
		case "expiresAt":
			out.ExpiresAt, i, ok = scanJSONTime(b, i)
		case "active":
			out.Active, i, ok = scanJSONBool(b, i)
		default:
			i, ok = skipJSONValueFast(b, i)
		}
		if !ok {
			return i, false
		}
		i = skipDurableWS(b, i)
		if i >= len(b) {
			return i, false
		}
		if b[i] == ',' {
			i = skipDurableWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
	return i, false
}

func unmarshalLeaseEnvelopeFast(raw []byte, out *leaseEnvelope) error {
	var env leaseEnvelope
	i := skipDurableWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return json.Unmarshal(raw, out)
	}
	i = skipDurableWS(raw, i+1)
	if i < len(raw) && raw[i] == '}' {
		if skipDurableWS(raw, i+1) == len(raw) {
			*out = env
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	for i < len(raw) {
		key, next, ok := scanSimpleJSONKey(raw, i)
		if !ok {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, i+1)
		switch string(key) {
		case "lease":
			i, ok = parseLeaseObjectFast(raw, i, &env.Lease)
		case "updatedAt":
			env.UpdatedAt, i, ok = scanJSONTime(raw, i)
		default:
			i, ok = skipJSONValueFast(raw, i)
		}
		if !ok {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, i)
		if i >= len(raw) {
			return json.Unmarshal(raw, out)
		}
		if raw[i] == ',' {
			i = skipDurableWS(raw, i+1)
			continue
		}
		if raw[i] == '}' {
			if skipDurableWS(raw, i+1) == len(raw) {
				*out = env
				return nil
			}
			return json.Unmarshal(raw, out)
		}
		return json.Unmarshal(raw, out)
	}
	return json.Unmarshal(raw, out)
}

func unmarshalStepRecordFast(raw []byte, out *StepRecord) error {
	return unmarshalStepRecordFastWithHints(raw, out, "", "", "", nil)
}

func unmarshalStepRecordFastWithHints(raw []byte, out *StepRecord, taskIDHint, ownerHint, stepKindHint string, payloadSlab *[]byte) error {
	var rec StepRecord
	i := skipDurableWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return json.Unmarshal(raw, out)
	}
	i = skipDurableWS(raw, i+1)
	if i < len(raw) && raw[i] == '}' {
		if skipDurableWS(raw, i+1) == len(raw) {
			*out = rec
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	for i < len(raw) {
		key, next, ok := scanSimpleJSONKey(raw, i)
		if !ok {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, i+1)
		switch string(key) {
		case "logSeq":
			rec.LogSeq, i, ok = scanJSONUint64(raw, i)
		case "taskId":
			if taskIDHint != "" {
				var rawVal []byte
				rawVal, i, ok = scanSimpleJSONKey(raw, i)
				if ok {
					if string(rawVal) == taskIDHint {
						rec.TaskID = taskIDHint
					} else {
						rec.TaskID = string(rawVal)
					}
				}
			} else {
				rec.TaskID, i, ok = scanSimpleJSONString(raw, i)
			}
		case "stepSeq":
			rec.StepSeq, i, ok = scanJSONUint64(raw, i)
		case "eventKind":
			var rawVal []byte
			rawVal, i, ok = scanSimpleJSONKey(raw, i)
			if ok {
				rec.EventKind = internEventKind(rawVal)
			}
		case "stepKind":
			if stepKindHint != "" {
				var rawVal []byte
				rawVal, i, ok = scanSimpleJSONKey(raw, i)
				if ok {
					if string(rawVal) == stepKindHint {
						rec.StepKind = stepKindHint
					} else {
						rec.StepKind = string(rawVal)
					}
				}
			} else {
				rec.StepKind, i, ok = scanSimpleJSONString(raw, i)
			}
		case "state":
			var rawVal []byte
			rawVal, i, ok = scanSimpleJSONKey(raw, i)
			if ok {
				rec.State = internTaskState(rawVal)
			}
		case "status":
			var rawVal []byte
			rawVal, i, ok = scanSimpleJSONKey(raw, i)
			if ok {
				rec.Status = internStepStatus(rawVal)
			}
		case "leaseEpoch":
			rec.LeaseEpoch, i, ok = scanJSONUint64(raw, i)
		case "ownerPeer":
			if ownerHint != "" {
				var rawVal []byte
				rawVal, i, ok = scanSimpleJSONKey(raw, i)
				if ok {
					if string(rawVal) == ownerHint {
						rec.OwnerPeer = ownerHint
					} else {
						rec.OwnerPeer = string(rawVal)
					}
				}
			} else {
				rec.OwnerPeer, i, ok = scanSimpleJSONString(raw, i)
			}
		case "idempotencyKey":
			rec.IdempotencyKey, i, ok = scanSimpleJSONString(raw, i)
		case "payload":
			valStart := i
			i, ok = skipJSONValueFast(raw, i)
			if ok {
				slice := raw[valStart:i]
				if payloadSlab != nil && len(slice) > 0 {
					slab := *payloadSlab
					if cap(slab)-len(slab) < len(slice) {
						allocCap := max(len(slice), 4096)
						slab = make([]byte, 0, allocCap)
					}
					off := len(slab)
					slab = append(slab, slice...)
					*payloadSlab = slab
					rec.Payload = slab[off : off+len(slice) : off+len(slice)]
				} else {
					cp := make([]byte, len(slice))
					copy(cp, slice)
					rec.Payload = cp
				}
			}
		case "error":
			rec.Error, i, ok = scanSimpleJSONString(raw, i)
		case "createdAt":
			rec.CreatedAt, i, ok = scanJSONTime(raw, i)
		default:
			i, ok = skipJSONValueFast(raw, i)
		}
		if !ok {
			return json.Unmarshal(raw, out)
		}
		i = skipDurableWS(raw, i)
		if i >= len(raw) {
			return json.Unmarshal(raw, out)
		}
		if raw[i] == ',' {
			i = skipDurableWS(raw, i+1)
			continue
		}
		if raw[i] == '}' {
			if skipDurableWS(raw, i+1) == len(raw) {
				*out = rec
				return nil
			}
			return json.Unmarshal(raw, out)
		}
		return json.Unmarshal(raw, out)
	}
	return json.Unmarshal(raw, out)
}
