package desktop

import (
	"strings"
	"testing"
)

func TestFormatAXTreeAndRefs(t *testing.T) {
	root := &AXNode{
		Path:    []int{-1},
		Role:    "AXWindow",
		Title:   "Calculator",
		Enabled: true,
		Children: []*AXNode{
			{
				Path:    []int{-1, 0},
				Role:    "AXStaticText",
				Value:   "42",
				Enabled: true,
			},
			{
				Path:    []int{-1, 1},
				Role:    "AXButton",
				Title:   "7",
				Enabled: true,
				Actions: []string{"AXPress"},
				X:       100,
				Y:       200,
				Width:   40,
				Height:  30,
			},
			{
				Path:    []int{-1, 2},
				Role:    "AXTextField",
				Title:   "Expression",
				Value:   "6*7",
				Enabled: true,
				X:       10,
				Y:       20,
				Width:   200,
				Height:  24,
			},
		},
	}

	tree, refs := FormatAXTree(root, "Calculator", 1234, 88, AXSnapshotOptions{
		InteractiveOnly: true,
		Compact:         true,
	})
	if len(refs) != 2 {
		t.Fatalf("expected 2 interactive refs, got %d (%+v)", len(refs), refs)
	}
	if refs["@e1"].Role != "AXButton" || refs["@e1"].Name != "7" || len(refs["@e1"].Path) != 2 {
		t.Fatalf("unexpected @e1: %+v", refs["@e1"])
	}
	if refs["@e2"].Role != "AXTextField" || refs["@e2"].Value != "6*7" {
		t.Fatalf("unexpected @e2: %+v", refs["@e2"])
	}
	if strings.Contains(tree, "[StaticText]") {
		t.Fatalf("interactive-only tree should omit StaticText:\n%s", tree)
	}
	if !strings.Contains(tree, `@e1 [Button] "7"`) || !strings.Contains(tree, `@e2 [TextField] "Expression" value="6*7"`) {
		t.Fatalf("unexpected tree:\n%s", tree)
	}

	fullTree, _ := FormatAXTree(root, "Calculator", 1234, 88, AXSnapshotOptions{})
	if !strings.Contains(fullTree, `[StaticText] "42"`) {
		t.Fatalf("full tree should include StaticText:\n%s", fullTree)
	}
}

func TestAXStatePersistenceAndResolveRef(t *testing.T) {
	dir := t.TempDir()
	st := &AXState{
		Session:  "bot-gui",
		App:      "Notes",
		PID:      555,
		WindowID: 99,
		Refs: map[string]AXRefEntry{
			"@e1": {Ref: "@e1", PID: 555, App: "Notes", Path: []int{-1, 0, 2}, Role: "AXButton", Name: "New Note"},
		},
	}
	if err := SaveAXState(dir, st); err != nil {
		t.Fatalf("SaveAXState: %v", err)
	}

	loaded, err := LoadAXState(dir, "bot-gui")
	if err != nil || loaded == nil {
		t.Fatalf("LoadAXState: err=%v loaded=%v", err, loaded)
	}
	if loaded.PID != 555 || loaded.Refs["@e1"].Name != "New Note" {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}

	ref, err := resolveAXRef(dir, "bot-gui", "e1")
	if err != nil || ref.Ref != "@e1" || len(ref.Path) != 3 {
		t.Fatalf("resolveAXRef(e1): err=%v ref=%+v", err, ref)
	}
}

func TestParsePointTarget(t *testing.T) {
	x, y, ok := parsePointTarget(" 120.5 , 340 ")
	if !ok || x != 120.5 || y != 340 {
		t.Fatalf("parsePointTarget failed: (%v, %v, %v)", x, y, ok)
	}
	if _, _, ok := parsePointTarget("@e1"); ok {
		t.Fatal("expected @e1 not to parse as point")
	}
}
