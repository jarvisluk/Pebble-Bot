package hub

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

type goldenLiveTurnVectorFile struct {
	SchemaVersion                  int                          `json:"schemaVersion"`
	CursorReconnectCases           []goldenCursorReconnectCase  `json:"cursorReconnectCases"`
	UTF16ChunkMergeCases           []goldenUTF16ChunkMergeCase  `json:"utf16ChunkMergeCases"`
	StaleStatusAntiResurrectCases  []goldenStaleStatusCase      `json:"staleStatusAntiResurrectionCases"`
}

type goldenCursorReconnectCase struct {
	Name            string                  `json:"name"`
	BootstrapCursor string                  `json:"bootstrapCursor"`
	BootstrapSeq    int64                   `json:"bootstrapSeq"`
	Events          []goldenCursorEventCase `json:"events"`
	WantFinalSeq    int64                   `json:"wantFinalSeq"`
	WantFinalEpoch  string                  `json:"wantFinalEpoch"`
}

type goldenCursorEventCase struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Seq        int64  `json:"seq"`
	WantAction string `json:"wantAction"`
}

type goldenUTF16ChunkMergeCase struct {
	Name                string              `json:"name"`
	BotID               string              `json:"botId"`
	TurnID              string              `json:"turnId"`
	SessionID           string              `json:"sessionId"`
	Turn                int                 `json:"turn"`
	Chunks              []goldenChunkVector `json:"chunks"`
	WantText            string              `json:"wantText"`
	WantTextUTF16Len    int                 `json:"wantTextUtf16Len"`
	WantInterimText     string              `json:"wantInterimText"`
	WantInterimUTF16Len int                 `json:"wantInterimUtf16Len"`
	Existing            string              `json:"existing"`
	ExistingOffset      int                 `json:"existingOffset"`
	Incoming            string              `json:"incoming"`
	IncomingOffset      int                 `json:"incomingOffset"`
	WantOffset          int                 `json:"wantOffset"`
	SliceSample         string              `json:"sliceSample"`
	SliceSkipUTF16      int                 `json:"sliceSkipUtf16"`
	WantSliceResult     string              `json:"wantSliceResult"`
}

type goldenChunkVector struct {
	Chunk         string `json:"chunk"`
	SegmentSeq    int    `json:"segmentSeq"`
	InterimKind   string `json:"interimKind"`
	InterimText   string `json:"interimText"`
	TextOffset    int    `json:"textOffset"`
	InterimOffset int    `json:"interimOffset"`
}

type goldenStaleStatusCase struct {
	Name                  string `json:"name"`
	BotID                 string `json:"botId"`
	SettledTurnID         string `json:"settledTurnId"`
	SettledAssistantMsgID string `json:"settledAssistantMsgId"`
	SettledAssistantText  string `json:"settledAssistantText"`
	SettledUpdatedAtMs    int64  `json:"settledUpdatedAtMs"`
	IncomingStaleStatus   struct {
		Busy        bool   `json:"busy"`
		TurnID      string `json:"turnId"`
		UpdatedAtMs int64  `json:"updatedAtMs"`
	} `json:"incomingStaleStatus"`
	WantBusy            bool `json:"wantBusy"`
	WantLiveTurnCleared bool `json:"wantLiveTurnCleared"`
}

func loadGoldenLiveTurnTraces(t *testing.T) goldenLiveTurnVectorFile {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "live_turn", "golden_traces.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var vec goldenLiveTurnVectorFile
	if err := json.Unmarshal(raw, &vec); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if vec.SchemaVersion != 1 {
		t.Fatalf("unsupported schemaVersion %d", vec.SchemaVersion)
	}
	return vec
}

func mergeChunkByUTF16OffsetRef(existing string, curOff int, chunk string, chunkOff int) (string, int) {
	if chunk == "" {
		return existing, curOff
	}
	curEnd := curOff
	if el := utf16Len(existing); el > curEnd {
		curEnd = el
	}
	chunkEnd := chunkOff + utf16Len(chunk)
	if chunkEnd <= curEnd {
		return existing, curEnd
	}
	if chunkOff <= curEnd {
		return existing + utf16SliceFrom(chunk, curEnd-chunkOff), chunkEnd
	}
	return existing + chunk, chunkEnd
}

func TestLiveTurnGoldenTraces(t *testing.T) {
	t.Parallel()
	vec := loadGoldenLiveTurnTraces(t)

	if len(vec.CursorReconnectCases) == 0 || len(vec.UTF16ChunkMergeCases) == 0 || len(vec.StaleStatusAntiResurrectCases) == 0 {
		t.Fatal("golden_traces.json must contain cursor, utf16, and stale status cases")
	}

	for _, tc := range vec.UTF16ChunkMergeCases {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.SliceSample != "" {
				got := utf16SliceFrom(tc.SliceSample, tc.SliceSkipUTF16)
				if !utf8.ValidString(got) {
					t.Fatalf("utf16SliceFrom produced invalid UTF-8: %q", got)
				}
				if got != tc.WantSliceResult {
					t.Fatalf("utf16SliceFrom(%q, %d) = %q, want %q", tc.SliceSample, tc.SliceSkipUTF16, got, tc.WantSliceResult)
				}
			}
			if tc.Incoming != "" {
				gotText, gotOff := mergeChunkByUTF16OffsetRef(tc.Existing, tc.ExistingOffset, tc.Incoming, tc.IncomingOffset)
				if gotText != tc.WantText || gotOff != tc.WantOffset {
					t.Fatalf("merge = (%q, %d), want (%q, %d)", gotText, gotOff, tc.WantText, tc.WantOffset)
				}
				return
			}

			var text, interim string
			var textOff, interimOff, lastSeg int
			for _, ch := range tc.Chunks {
				text, textOff = mergeChunkByUTF16OffsetRef(text, textOff, ch.Chunk, ch.TextOffset)
				if ch.SegmentSeq != lastSeg {
					lastSeg = ch.SegmentSeq
					if ch.InterimText != "" {
						interim = ch.InterimText
						interimOff = utf16Len(ch.InterimText)
					} else {
						interim = ""
						interimOff = 0
						interim, interimOff = mergeChunkByUTF16OffsetRef(interim, interimOff, ch.Chunk, ch.InterimOffset)
					}
				} else {
					interim, interimOff = mergeChunkByUTF16OffsetRef(interim, interimOff, ch.Chunk, ch.InterimOffset)
				}
			}
			if text != tc.WantText {
				t.Fatalf("final text = %q, want %q", text, tc.WantText)
			}
			if gotLen := utf16Len(text); gotLen != tc.WantTextUTF16Len {
				t.Fatalf("final utf16 len = %d, want %d", gotLen, tc.WantTextUTF16Len)
			}
			if interim != tc.WantInterimText {
				t.Fatalf("final interim = %q, want %q", interim, tc.WantInterimText)
			}
			if gotInterimLen := utf16Len(interim); gotInterimLen != tc.WantInterimUTF16Len {
				t.Fatalf("final interim utf16 len = %d, want %d", gotInterimLen, tc.WantInterimUTF16Len)
			}
			if textOff != tc.WantTextUTF16Len || interimOff != tc.WantInterimUTF16Len {
				t.Fatalf("final offsets = (%d, %d), want (%d, %d)", textOff, interimOff, tc.WantTextUTF16Len, tc.WantInterimUTF16Len)
			}
		})
	}
}
