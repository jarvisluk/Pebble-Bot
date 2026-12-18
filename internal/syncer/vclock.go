package syncer

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

type VCOrder int

const (
	VCEqual VCOrder = iota
	VCBefore
	VCAfter
	VCConcurrent
)

type VectorClock map[string]uint64

func ParseVectorClock(raw string) VectorClock {
	vc := make(VectorClock)
	if raw = strings.TrimSpace(raw); raw == "" || raw == "{}" {
		return vc
	}
	if parseSimpleVectorClock(raw, vc) {
		return vc
	}
	clear(vc)
	_ = json.Unmarshal([]byte(raw), &vc)
	return vc
}

// parseSimpleVectorClock parses flat unescaped JSON objects like {"host-a":3,"host-b":1}
// without reflection overhead. Returns false to fall back to encoding/json on any escape
// or non-standard syntax.
func parseSimpleVectorClock(s string, dst VectorClock) bool {
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return false
	}
	i := 1
	end := len(s) - 1
	skipWS := func() {
		for i < end && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
	}
	skipWS()
	if i == end {
		return true
	}
	for {
		skipWS()
		if i >= end || s[i] != '"' {
			return false
		}
		i++
		keyStart := i
		for i < end && s[i] != '"' {
			if s[i] == '\\' || s[i] < 0x20 {
				return false
			}
			i++
		}
		if i >= end {
			return false
		}
		key := s[keyStart:i]
		i++ // skip closing '"'
		skipWS()
		if i >= end || s[i] != ':' {
			return false
		}
		i++ // skip ':'
		skipWS()
		valStart := i
		for i < end && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == valStart {
			return false
		}
		val, err := strconv.ParseUint(s[valStart:i], 10, 64)
		if err != nil {
			return false
		}
		dst[key] = val
		skipWS()
		if i == end {
			return true
		}
		if s[i] != ',' {
			return false
		}
		i++
	}
}
func isSimpleJSONKey(k string) bool {
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func (vc VectorClock) appendJSON(dst []byte) []byte {
	n := len(vc)
	if n == 0 {
		return append(dst, '{', '}')
	}
	if n == 1 {
		for k, v := range vc {
			if !isSimpleJSONKey(k) {
				if b, err := json.Marshal(vc); err == nil {
					return append(dst, b...)
				}
				return append(dst, '{', '}')
			}
			dst = append(dst, '{', '"')
			dst = append(dst, k...)
			dst = append(dst, '"', ':')
			dst = strconv.AppendUint(dst, v, 10)
			dst = append(dst, '}')
			return dst
		}
	}
	var stackKeys [8]string
	var keys []string
	if n <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, n)
	}
	for k := range vc {
		if !isSimpleJSONKey(k) {
			if b, err := json.Marshal(vc); err == nil {
				return append(dst, b...)
			}
			return append(dst, '{', '}')
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	dst = append(dst, '{')
	for i, k := range keys {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, '"')
		dst = append(dst, k...)
		dst = append(dst, '"', ':')
		dst = strconv.AppendUint(dst, vc[k], 10)
	}
	dst = append(dst, '}')
	return dst
}

func (vc VectorClock) MarshalJSONString() string {
	if len(vc) == 0 {
		return "{}"
	}
	var buf [128]byte
	return string(vc.appendJSON(buf[:0]))
}
func (vc VectorClock) Clone() VectorClock {
	out := make(VectorClock, len(vc))
	for k, v := range vc {
		if v > 0 {
			out[k] = v
		}
	}
	return out
}
func (vc VectorClock) Increment(hostID string) VectorClock {
	hostID = cmp.Or(hostID, "local")
	vc[hostID] = vc[hostID] + 1
	return vc
}
func (vc VectorClock) Compare(other VectorClock) VCOrder {
	if len(vc) == 0 && len(other) == 0 {
		return VCEqual
	}
	var less, greater bool
	seenInOther := 0
	for k, v := range vc {
		if v == 0 {
			continue
		}
		ov := other[k]
		if ov > 0 {
			seenInOther++
		}
		if v < ov {
			if greater {
				return VCConcurrent
			}
			less = true
		} else if v > ov {
			if less {
				return VCConcurrent
			}
			greater = true
		}
	}
	if !less && seenInOther < len(other) {
		for k, ov := range other {
			if ov == 0 {
				continue
			}
			if vc[k] == 0 {
				if greater {
					return VCConcurrent
				}
				return VCBefore
			}
		}
	}
	switch {
	case less:
		return VCBefore
	case greater:
		return VCAfter
	default:
		return VCEqual
	}
}
func (vc VectorClock) Merge(other VectorClock) VectorClock {
	out := vc.Clone()
	for k, ov := range other {
		if ov > out[k] {
			out[k] = ov
		}
	}
	return out
}
func (vc VectorClock) MaxClock() uint64 {
	var max uint64
	for _, v := range vc {
		if v > max {
			max = v
		}
	}
	return max
}
