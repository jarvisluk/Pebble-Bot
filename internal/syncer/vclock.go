package syncer

import (
	"encoding/json"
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
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return vc
	}
	_ = json.Unmarshal([]byte(raw), &vc)
	return vc
}

func (vc VectorClock) MarshalJSONString() string {
	if len(vc) == 0 {
		return "{}"
	}
	b, err := json.Marshal(vc)
	if err != nil {
		return "{}"
	}
	return string(b)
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
	if hostID == "" {
		hostID = "local"
	}
	vc[hostID] = vc[hostID] + 1
	return vc
}

func (vc VectorClock) Compare(other VectorClock) VCOrder {
	var less, greater bool
	for k, v := range vc {
		if v == 0 {
			continue
		}
		ov := other[k]
		if v < ov {
			less = true
		} else if v > ov {
			greater = true
		}
	}
	for k, ov := range other {
		if ov == 0 {
			continue
		}
		v := vc[k]
		if v < ov {
			less = true
		} else if v > ov {
			greater = true
		}
	}
	switch {
	case !less && !greater:
		return VCEqual
	case less && !greater:
		return VCBefore
	case !less && greater:
		return VCAfter
	default:
		return VCConcurrent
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
