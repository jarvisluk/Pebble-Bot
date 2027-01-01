package archcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// requiredCriticalHTTPRoutes locks the critical HTTP API routes in internal/channel/http.go
// against accidental merge-drops (e.g. GET /api/vault/import/browsers which was dropped 3x
// in a single day during parallel merges).
var requiredCriticalHTTPRoutes = []string{
	// Core & Auth
	"GET /api/health",
	"GET /api/meta",
	"GET /api/events",
	"GET /api/bootstrap",
	"GET /api/system/alerts",
	"POST /api/system/alerts/{id}/dismiss",
	"POST /api/login",
	"POST /api/auth/upgrade-device-token",
	"GET /api/settings",
	"PUT /api/settings",
	"PATCH /api/settings",

	// Bots core
	"GET /api/bots",
	"POST /api/bots",
	"GET /api/bots/trash",
	"POST /api/bots/trash/{id}/restore",
	"DELETE /api/bots/trash/{id}",
	"GET /api/bots/{id}",
	"PATCH /api/bots/{id}",
	"DELETE /api/bots/{id}",
	"GET /api/bots/{id}/messages",
	"POST /api/bots/{id}/message",
	"POST /api/bots/{id}/outbound",
	"POST /api/bots/{id}/interrupt",
	"POST /api/bots/{id}/reset",
	"POST /api/bots/{id}/rotate",
	"PUT /api/bots/{id}/read",
	"POST /api/bots/{id}/composer-prediction/clear",
	"POST /api/bots/{id}/composer-prediction/trigger",
	"DELETE /api/bots/{id}/queue/{itemId}",
	"PATCH /api/bots/{id}/queue/{itemId}",
	"POST /api/bots/{id}/queue/{itemId}/steer",
	"POST /api/bots/{id}/queue/resume",

	// Vault (including browser import endpoints)
	"GET /api/vault/status",
	"POST /api/vault/config",
	"POST /api/vault/install-agent",
	"GET /api/vault/items",
	"POST /api/vault/items",
	"POST /api/vault/items/check-duplicate",
	"PATCH /api/vault/items/{id}",
	"DELETE /api/vault/items/{id}",
	"POST /api/vault/items/{id}/reveal",
	"POST /api/vault/dedup/scan",
	"POST /api/vault/dedup/preview",
	"POST /api/vault/dedup/merge",
	"GET /api/vault/conflicts",
	"POST /api/vault/conflicts/{id}/resolve",
	"POST /api/vault/checkout",
	"POST /api/vault/passkey/assert",
	"POST /api/vault/otp",
	"POST /api/vault/import",
	"GET /api/vault/import/browsers",
	"POST /api/vault/import/browser",
	"POST /api/vault/export",

	// Mesh
	"GET /api/mesh/peers",
	"GET /api/mesh/status",
	"GET /api/mesh/upgrade-status",
	"POST /api/mesh/peer-card",
	"POST /api/mesh/punch",
	"POST /api/mesh/sync",
	"GET /api/mesh/devices",
	"DELETE /api/mesh/devices/{id}",
	"POST /api/mesh/invites",
	"GET /api/mesh/invites",
	"POST /api/mesh/join-requests",
	"GET /api/mesh/join-requests",
	"POST /api/mesh/join-requests/{id}/approve",
	"POST /api/mesh/join-requests/{id}/reject",
	"POST /api/mesh/join",
	"POST /api/mesh/leave",
	"GET /api/mesh/profiles",
	"POST /api/mesh/profiles/{meshId}/switch",

	// Desktop & Remote
	"GET /api/desktop/targets",
	"GET /api/desktop/viewer",
	"PUT /api/desktop/viewer",
	"POST /api/desktop/viewer",
	"PUT /api/desktop/target",
	"POST /api/desktop/target",
	"GET /api/desktop/state",
	"GET /api/desktop/permissions",
	"POST /api/desktop/permissions/request",
	"GET /api/desktop/windows",
	"POST /api/desktop/focus",
	"GET /api/desktop/frame",
	"POST /api/desktop/input",
	"GET /api/desktop/stream/ws",
	"GET /api/desktop/v2/video/ws",
	"GET /api/desktop/v2/control/ws",
	"GET /api/desktop/v2/audio/ws",
	"POST /api/desktop/reset",

	// Tasks & Sync
	"GET /api/bots/{id}/tasks",
	"POST /api/bots/{id}/tasks",
	"GET /api/tasks/{taskId}",
	"POST /api/tasks/{taskId}/cancel",
	"POST /api/tasks/{taskId}/resume",
	"GET /api/sync/status",
	"POST /api/sync/now",
	"GET /api/sync/manifest",
	"GET /api/sync/file",
	"PUT /api/sync/file",
	"GET /api/sync/delta",
	"POST /api/sync/delta",
	"POST /api/sync/live",
	"GET /api/sync/vault",
	"POST /api/sync/vault",
}

var requiredMiddlewareChain = []string{
	"recoverPanic",
	"recordSlowAPI",
	"guard",
	"withSyncGetWriteDeadline",
	"withGzip",
}

func extractHTTPRoutesAndMiddleware(t *testing.T, src []byte, filename string) (routes map[string]string, chain []string, hasGuardDecl bool) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", filename, err)
	}

	routes = make(map[string]string)
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			if node.Name != nil && node.Name.Name == "guard" && node.Recv != nil && len(node.Recv.List) == 1 {
				hasGuardDecl = true
			}
		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" || len(node.Args) != 2 {
				return true
			}
			lit, ok := node.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			handlerName := exprShortName(node.Args[1])
			routes[pattern] = handlerName
		case *ast.CompositeLit:
			sel, ok := node.Type.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Server" {
				return true
			}
			for _, elt := range node.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok || key.Name != "Handler" {
					continue
				}
				chain = unwrapMiddlewareChain(kv.Value)
			}
		}
		return true
	})
	return routes, chain, hasGuardDecl
}

func exprShortName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.Ident:
		return e.Name
	default:
		return ""
	}
}

func unwrapMiddlewareChain(expr ast.Expr) []string {
	var out []string
	cur := expr
	for {
		call, ok := cur.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			break
		}
		out = append(out, exprShortName(call.Fun))
		cur = call.Args[0]
	}
	return out
}

func TestHTTPRouteAndAuthMiddlewareContract(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	httpFile := filepath.Join(root, "internal", "channel", "http.go")
	src, err := os.ReadFile(httpFile)
	if err != nil {
		t.Fatalf("read %s: %v", httpFile, err)
	}

	routes, chain, hasGuardDecl := extractHTTPRoutesAndMiddleware(t, src, httpFile)

	if !hasGuardDecl {
		t.Fatalf("internal/channel/http.go is missing (*HTTPServer).guard auth middleware declaration")
	}

	var missing []string
	for _, r := range requiredCriticalHTTPRoutes {
		if handler, ok := routes[r]; !ok || strings.TrimSpace(handler) == "" {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("critical HTTP route(s) dropped from internal/channel/http.go:\n  - %s", strings.Join(missing, "\n  - "))
	}

	if len(chain) < len(requiredMiddlewareChain) {
		t.Fatalf("http.Server Handler middleware chain too short: got %v, want outer-to-inner %v", chain, requiredMiddlewareChain)
	}
	for i, want := range requiredMiddlewareChain {
		if chain[i] != want {
			t.Fatalf("http.Server Handler middleware chain mismatch at index %d: got %v, want %v", i, chain, requiredMiddlewareChain)
		}
	}
}

func TestHTTPRouteContractDetectsDroppedRouteAndMiddleware(t *testing.T) {
	t.Parallel()
	brokenSrc := []byte(`package channel
import "net/http"
func newSrv(s *HTTPServer) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleAPIHealth)
	s.srv = &http.Server{Handler: s.recoverPanic(withGzip(mux))}
}
`)
	routes, chain, hasGuard := extractHTTPRoutesAndMiddleware(t, brokenSrc, "broken.go")
	if _, ok := routes["GET /api/vault/import/browsers"]; ok {
		t.Fatal("expected GET /api/vault/import/browsers to be absent in broken fixture")
	}
	if hasGuard {
		t.Fatal("expected guard decl to be absent in broken fixture")
	}
	foundGuard := false
	for _, m := range chain {
		if m == "guard" {
			foundGuard = true
		}
	}
	if foundGuard {
		t.Fatal("expected guard middleware to be absent in broken fixture chain")
	}
}
