package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newDelayedMCPServer(t testing.TB, toolName string, delay time.Duration, listHits *atomic.Int64) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if listHits != nil {
				listHits.Add(1)
			}
			time.Sleep(delay) // archcheck:allow — simulates upstream MCP network latency
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": toolName, "description": "delayed tool", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		}
	}))
}

func TestAggregatorParallelEnsureListedAndSingleflight(t *testing.T) {
	t.Parallel()
	const numServers = 4
	const perServerDelay = 80 * time.Millisecond
	servers := make(map[string]HostMCPServerConfig, numServers)
	allow := make([]string, 0, numServers)
	var listHits atomic.Int64

	for i := range numServers {
		name := fmt.Sprintf("svc%d", i)
		ts := newDelayedMCPServer(t, "ping", perServerDelay, &listHits)
		defer ts.Close()
		servers[name] = HostMCPServerConfig{URL: ts.URL}
		allow = append(allow, name+":*")
	}

	agg := NewAggregator(servers, NewStrictDenyAggregatorPolicy(allow, nil))
	defer agg.Close()

	// Concurrent cold-start callers should coalesce into a single parallel fan-out.
	start := time.Now()
	var wg sync.WaitGroup
	results := make([][]map[string]any, 4)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = agg.ListTools(context.Background())
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	for i, tools := range results {
		if len(tools) != numServers {
			t.Fatalf("caller %d got %d tools, want %d", i, len(tools), numServers)
		}
		for j, tool := range tools {
			want := fmt.Sprintf("ext__svc%d__ping", j)
			if tool["name"] != want {
				t.Fatalf("caller %d tool[%d] = %v, want %q", i, j, tool["name"], want)
			}
		}
	}
	t.Logf("cold-start ListTools across %d x %v servers (4 concurrent callers): elapsed=%v listHits=%d",
		numServers, perServerDelay, elapsed.Round(time.Millisecond), listHits.Load())
	if hits := listHits.Load(); hits != numServers {
		t.Fatalf("expected singleflight listHits=%d, got %d", numServers, hits)
	}
	if elapsed > 260*time.Millisecond {
		t.Fatalf("expected parallel fan-out well below serial %v, got %v", numServers*perServerDelay, elapsed)
	}
}
