package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
)

type sessionContextReceiptMeta struct {
	AgentsDigest              string   `json:"agentsDigest"`
	AgentsInstructionsChanged bool     `json:"agentsInstructionsChanged"`
	ProjectsDelta             bool     `json:"projectsDelta"`
	FocusedProject            bool     `json:"focusedProject"`
	Terminal                  bool     `json:"terminal"`
	ContextTokens             int      `json:"contextTokens"`
	FirstStepContextTokens    int      `json:"firstStepContextTokens"`
	PrefixHashCarriedForward  bool     `json:"prefixHashCarriedForward"`
	PrivateSession            bool     `json:"privateSession"`
	MemorySnapshot            bool     `json:"memorySnapshot"`
	MemSnapshotBytes          int      `json:"memSnapshotBytes"`
	Receipts                  bool     `json:"receipts"`
	Tasks                     bool     `json:"tasks"`
	SemanticRecall            bool     `json:"semanticRecall"`
	SysAppendBytes            int      `json:"sysAppendBytes"`
	ToolSchemaEstTokens       int      `json:"toolSchemaEstTokens"`
	LoadedSkillsCount         int      `json:"loadedSkillsCount"`
	CacheReadTokens           int      `json:"cacheReadTokens"`
	CacheWriteTokens          int      `json:"cacheWriteTokens"`
	TurnIdleSec               int      `json:"turnIdleSec"`
	PassiveRecorded           bool     `json:"passiveRecorded"`
	PassiveSkipReason         string   `json:"passiveSkipReason"`
	RotateDecision            string   `json:"rotateDecision"`
	CacheHitRate              *float64 `json:"cacheHitRate,omitempty"`
}

type taskContextReceiptMeta struct {
	TaskKind                 string `json:"taskKind"`
	ProjectID                string `json:"projectId"`
	RelatedProjectsCount     int    `json:"relatedProjectsCount"`
	SubagentContractIncluded bool   `json:"subagentContractIncluded"`
	ProjectMemoryInjected    bool   `json:"projectMemoryInjected"`
	ReusedFrozenSysPrompt    bool   `json:"reusedFrozenSysPrompt"`
	SysAppendBytes           int    `json:"sysAppendBytes"`
	PrivateSession           bool   `json:"privateSession"`
	RemoteBrain              bool   `json:"remoteBrain"`
	InputTokens              int    `json:"inputTokens"`
	OutputTokens             int    `json:"outputTokens"`
	CacheReadTokens          int    `json:"cacheReadTokens"`
	CacheWriteTokens         int    `json:"cacheWriteTokens"`
	ContextTokens            int    `json:"contextTokens"`
}

var hashSepNul = [1]byte{0}

func writeHashString(h hash.Hash, s string) {
	if len(s) == 0 {
		return
	}
	var buf [1024]byte
	for len(s) > 0 {
		n := copy(buf[:], s)
		_, _ = h.Write(buf[:n])
		s = s[n:]
	}
}

func computeContextPrefixHash(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			_, _ = h.Write(hashSepNul[:])
		}
		writeHashString(h, p)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	var out [16]byte
	hex.Encode(out[:], sum[:8])
	return string(out[:])
}
