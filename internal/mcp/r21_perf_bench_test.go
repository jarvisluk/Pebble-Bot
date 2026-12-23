package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func BenchmarkR21SearchRuleDocs(b *testing.B) {
	root, err := filepath.Abs("../..")
	if err != nil {
		b.Fatal(err)
	}
	invalidateDocSearchCache()
	out, err := searchRuleDocs(root, "harness streaming permission", "all", "", 1000, 5)
	if err != nil || out == "" {
		b.Fatalf("searchRuleDocs warmup failed: err=%v outLen=%d", err, len(out))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := searchRuleDocs(root, "harness streaming permission", "all", "", 1000, 5)
		if err != nil || len(res) == 0 {
			b.Fatalf("searchRuleDocs failed: err=%v", err)
		}
	}
}

func BenchmarkR21AggregatorPolicyAllowsTool(b *testing.B) {
	allow := make([]string, 0, 24)
	deny := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		deny = append(deny, fmt.Sprintf("restricted-%02d:delete_all", i))
	}
	for i := 0; i < 23; i++ {
		allow = append(allow, fmt.Sprintf("server-%02d:tool_%02d", i, i))
	}
	allow = append(allow, "github-prod:create_issue")
	policy := NewStrictDenyAggregatorPolicy(allow, deny)
	if !policy.AllowsTool("github-prod", "create_issue") {
		b.Fatal("expected github-prod:create_issue to be allowed")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !policy.AllowsTool("github-prod", "create_issue") {
			b.Fatal("unexpected deny")
		}
	}
}

func TestR21_SearchRuleDocs_InvalidationAndRace(t *testing.T) {
	invalidateDocSearchCache()
	root := t.TempDir()
	rulesDir := filepath.Join(root, "docs", "rules")
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	docPath := filepath.Join(rulesDir, "alpha.md")
	if err := os.WriteFile(docPath, []byte("# Alpha\ninitial alpha token\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got1, err := searchRuleDocs(root, "initial alpha", "rules", "", 1000, 5)
	if err != nil || !strings.Contains(got1, "initial alpha token") {
		t.Fatalf("unexpected first result: err=%v got=%q", err, got1)
	}
	got2, err := searchRuleDocs(root, "initial alpha", "rules", "", 1000, 5)
	if err != nil || got2 != got1 {
		t.Fatalf("cache hit mismatch: err=%v got=%q", err, got2)
	}

	// Update file content and bump mtime explicitly to avoid filesystem coarse timestamp flakiness.
	updated := []byte("# Alpha\nupdated beta token payload\n")
	if err := os.WriteFile(docPath, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(docPath, future, future); err != nil {
		t.Fatal(err)
	}

	got3, err := searchRuleDocs(root, "updated beta", "rules", "", 1000, 5)
	if err != nil || !strings.Contains(got3, "updated beta token payload") {
		t.Fatalf("expected cache invalidation on edit: err=%v got=%q", err, got3)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if id == 0 && i%10 == 0 {
					invalidateDocSearchCache()
				}
				res, err := searchRuleDocs(root, "updated beta", "rules", "", 1000, 5)
				if err != nil || !strings.Contains(res, "updated beta token payload") {
					t.Errorf("concurrent search failed: err=%v res=%q", err, res)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestR21_AggregatorPolicyAllowsTool_Parity(t *testing.T) {
	allow := []string{"*", "github-prod:create_issue", "slack__post_message", "ext__jira__search"}
	deny := []string{"restricted:*", "github-prod:delete_repo", "slack__delete_message", "ext__jira__delete"}
	compiled := NewStrictDenyAggregatorPolicy(allow, deny)
	uncompiled := AggregatorPolicy{Allow: compiled.Allow, Deny: compiled.Deny}

	cases := [][2]string{
		{"github-prod", "create_issue"},
		{"github-prod", "delete_repo"},
		{"github-prod", "list_issues"},
		{"restricted", "read"},
		{"slack", "post_message"},
		{"slack", "delete_message"},
		{"jira", "search"},
		{"jira", "delete"},
		{"pebble", "any_tool"},
		{"GITHUB-PROD", "CREATE_ISSUE"},
		{"  slack  ", "post_message"},
		{"server.with.dots", "tool.name"},
	}
	for _, tc := range cases {
		got := compiled.AllowsTool(tc[0], tc[1])
		want := uncompiled.AllowsTool(tc[0], tc[1])
		if got != want {
			t.Errorf("AllowsTool(%q, %q): compiled=%v uncompiled=%v", tc[0], tc[1], got, want)
		}
	}
}
