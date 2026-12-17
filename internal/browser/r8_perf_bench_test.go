package browser

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func makeBenchAXTree(totalNodes int) []axNode {
	nodes := make([]axNode, totalNodes)
	nodes[0] = axNode{
		NodeID: "0",
		Role:   &axValue{Type: "role", Value: "RootWebArea"},
		Name:   &axValue{Type: "string", Value: "Pebble Dashboard"},
	}
	childIDs := make([]string, 0, totalNodes-1)
	for i := 1; i < totalNodes; i++ {
		id := strconv.Itoa(i)
		childIDs = append(childIDs, id)
		switch i % 4 {
		case 0:
			nodes[i] = axNode{
				NodeID:  id,
				Ignored: true,
				Role:    &axValue{Type: "role", Value: "generic"},
				Name:    &axValue{Type: "string", Value: "wrapper"},
			}
		case 1:
			nodes[i] = axNode{
				NodeID:           id,
				Role:             &axValue{Type: "role", Value: "button"},
				Name:             &axValue{Type: "string", Value: fmt.Sprintf("Action %d", i)},
				BackendDOMNodeID: int64(1000 + i),
			}
		case 2:
			nodes[i] = axNode{
				NodeID:           id,
				Role:             &axValue{Type: "role", Value: "textbox"},
				Name:             &axValue{Type: "string", Value: fmt.Sprintf("Field %d", i)},
				Value:            &axValue{Type: "string", Value: fmt.Sprintf("val-%d", i)},
				BackendDOMNodeID: int64(1000 + i),
			}
		default:
			nodes[i] = axNode{
				NodeID: id,
				Role:   &axValue{Type: "role", Value: "heading"},
				Name:   &axValue{Type: "string", Value: fmt.Sprintf("Section %d", i)},
			}
		}
	}
	nodes[0].ChildIDs = childIDs
	return nodes
}

func TestR8FormatAXTreeParity(t *testing.T) {
	t.Parallel()
	nodes := []axNode{
		{NodeID: "0", Role: &axValue{Value: "RootWebArea"}, ChildIDs: []string{"1", "2", "3"}},
		{NodeID: "1", Ignored: true, Role: &axValue{Value: "generic"}, ChildIDs: []string{"4"}},
		{NodeID: "2", Role: &axValue{Value: "Heading"}, Name: &axValue{Value: "Welcome"}},
		{NodeID: "3", Role: &axValue{Value: "textbox"}, Name: &axValue{Value: "Search"}, Value: &axValue{Value: "pebble"}, BackendDOMNodeID: 42},
		{NodeID: "4", Role: &axValue{Value: "button"}, Name: &axValue{Value: "Submit"}, BackendDOMNodeID: 99},
	}
	tree, refs := formatAXTree(nodes, "Home", "https://example.com", SnapshotOptions{MaxNodes: 50})
	want := strings.Join([]string{
		"Page: Home (https://example.com)",
		`@e1 [button] "Submit"`,
		`[heading] "Welcome"`,
		`@e2 [textbox] "Search" value="pebble"`,
	}, "\n")
	if tree != want {
		t.Fatalf("formatAXTree mismatch:\ngot:\n%s\nwant:\n%s", tree, want)
	}
	if len(refs) != 2 || refs["@e1"].BackendDOMNodeID != 99 || refs["@e2"].BackendDOMNodeID != 42 {
		t.Fatalf("unexpected refs: %+v", refs)
	}
	if got := loopbackHTTPBase(9222); got != "http://127.0.0.1:9222" {
		t.Fatalf("loopbackHTTPBase(9222) = %q", got)
	}
}

func BenchmarkR8FormatAXTree250Nodes(b *testing.B) {
	nodes := makeBenchAXTree(500)
	opts := SnapshotOptions{MaxNodes: 250}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tree, refs := formatAXTree(nodes, "Pebble Dashboard", "https://example.com/app", opts)
		if len(tree) == 0 || len(refs) == 0 {
			b.Fatal("empty tree")
		}
	}
}

func BenchmarkR8LoopbackHTTPBase(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if loopbackHTTPBase(9222) == "" {
			b.Fatal("empty")
		}
	}
}
