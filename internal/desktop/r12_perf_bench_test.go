package desktop

import (
	"fmt"
	"testing"
)

func buildBenchAXTree(count int) *AXNode {
	root := &AXNode{
		Path:    []int{0},
		Role:    "AXWindow",
		Title:   "Pebble Studio",
		Enabled: true,
	}
	toolbar := &AXNode{
		Path:    []int{0, 0},
		Role:    "AXToolbar",
		Title:   "Main Toolbar",
		Enabled: true,
	}
	root.Children = append(root.Children, toolbar)
	for i := 0; i < count; i++ {
		role := "AXButton"
		val := ""
		if i%3 == 0 {
			role = "AXTextField"
			val = fmt.Sprintf("input-value-%d", i)
		} else if i%5 == 0 {
			role = "AXStaticText"
		}
		toolbar.Children = append(toolbar.Children, &AXNode{
			Path:    []int{0, 0, i},
			Role:    role,
			Title:   fmt.Sprintf("Control Item %d", i),
			Value:   val,
			Enabled: i%7 != 0,
			X:       float64(i * 10),
			Y:       20,
			Width:   80,
			Height:  24,
		})
	}
	return root
}

func BenchmarkR12_FormatAXTree(b *testing.B) {
	root := buildBenchAXTree(150)
	opts := AXSnapshotOptions{MaxNodes: 250}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = FormatAXTree(root, "Pebble", 1234, 42, opts)
	}
}

func BenchmarkR12_AXStatePathAndParsePoint(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = axStatePath("/tmp/pebble-ax", "bot-session_01.main")
		_ = axStatePath("/tmp/pebble-ax", "bot session/01:test")
		_, _, _ = parsePointTarget(" 1280.5 , 720.25 ")
	}
}

func BenchmarkR12_SubQueue_KeyframeAndDeltas(b *testing.B) {
	q := newSubQueue()
	cfg := VideoPacketV2{Kind: PacketCodecConfig, Epoch: 1, Codec: CodecWireH264, Payload: make([]byte, 32)}
	idr := VideoPacketV2{Kind: PacketVideoFrame, Epoch: 1, Flags: FlagIDR, Payload: make([]byte, 1024)}
	delta := VideoPacketV2{Kind: PacketVideoFrame, Epoch: 1, Payload: make([]byte, 256)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q.PushConfig(cfg)
		q.PushFrame(idr)
		q.PushFrame(delta)
		q.PushFrame(delta)
		for {
			if _, ok := q.Pop(); !ok {
				break
			}
		}
	}
}

func BenchmarkR12_EnginePool_ValidSlotAndPeek(b *testing.B) {
	pool := NewEnginePoolWithFactory(VirtualConfig{}, nil)
	defer pool.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = pool.PeekSlot("bot-slot_01")
		_, _ = pool.ForSlot("bad slot name!")
	}
}
