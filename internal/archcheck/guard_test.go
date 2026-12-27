package archcheck

import (
	"bot-hub/internal/pebbleapi"
	"bot-hub/internal/state"
	"bot-hub/internal/syncer"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"github.com/jarvisluk/pebble-kit/checkkit"
	"testing"
)

var (
	repoRootOnce  sync.Once
	repoRootVal   string
	repoRootErr   error
	walkGoCache   sync.Map
	archFileCache sync.Map
)

type cachedGoWalk struct {
	once  sync.Once
	files []string
	err   error
}

type cachedArchFile struct {
	once sync.Once
	data []byte
	err  error
}

func repoRoot(t *testing.T) string {
	t.Helper()
	repoRootOnce.Do(func() {
		repoRootVal, repoRootErr = checkkit.FindRepoRoot(".")
	})
	if repoRootErr != nil {
		t.Fatal(repoRootErr)
	}
	return repoRootVal
}

func readArchFileCached(path string) ([]byte, error) {
	v, _ := archFileCache.LoadOrStore(path, &cachedArchFile{})
	cf := v.(*cachedArchFile)
	cf.once.Do(func() {
		cf.data, cf.err = os.ReadFile(path)
	})
	return cf.data, cf.err
}

func walkGoFiles(t *testing.T, root, relDir string) []string {
	t.Helper()
	key := root + "\x00" + relDir
	v, _ := walkGoCache.LoadOrStore(key, &cachedGoWalk{})
	cw := v.(*cachedGoWalk)
	cw.once.Do(func() {
		absDir := filepath.Join(root, relDir)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			return
		}
		var files []string
		err := filepath.WalkDir(absDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if base := d.Name(); base == ".git" || base == "vendor" || base == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files = append(files, path)
			return nil
		})
		cw.files = files
		cw.err = err
	})
	if cw.err != nil {
		t.Fatalf("walk %s: %v", relDir, cw.err)
	}
	return cw.files[:len(cw.files):len(cw.files)]
}
func hasArchCheckAllow(rawLines []string, startLine, endLine int) bool {
	if len(rawLines) == 0 {
		return false
	}
	from := startLine - 1
	if from < 1 {
		from = 1
	}
	to := endLine
	if to > len(rawLines) {
		to = len(rawLines)
	}
	for line := from; line <= to; line++ {
		if strings.Contains(rawLines[line-1], "archcheck:allow") {
			return true
		}
	}
	return false
}
func funcHasArchCheckAllow(fset *token.FileSet, rawLines []string, fn *ast.FuncDecl) bool {
	if fn == nil {
		return false
	}
	if fn.Doc != nil {
		for _, c := range fn.Doc.List {
			if strings.Contains(c.Text, "archcheck:allow") {
				return true
			}
		}
	}
	declLine := fset.Position(fn.Pos()).Line
	return hasArchCheckAllow(rawLines, declLine, declLine)
}
func collectFileStringConsts(file *ast.File) map[string]string {
	consts := make(map[string]string)
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if val, err := strconv.Unquote(lit.Value); err == nil {
						consts[name.Name] = val
					}
				}
			}
		}
	}
	return consts
}
func flattenStringExpr(expr ast.Expr, consts map[string]string) (string, bool) {
	switch n := expr.(type) {
	case *ast.BasicLit:
		if n.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(n.Value)
		if err != nil {
			return "", false
		}
		return s, true
	case *ast.Ident:
		if val, ok := consts[n.Name]; ok {
			return val, true
		}
		return " ", false
	case *ast.BinaryExpr:
		if n.Op != token.ADD {
			return "", false
		}
		left, lok := flattenStringExpr(n.X, consts)
		right, rok := flattenStringExpr(n.Y, consts)
		if !lok && !rok {
			return "", false
		}
		return left + right, true
	case *ast.ParenExpr:
		return flattenStringExpr(n.X, consts)
	default:
		return " ", false
	}
}

var (
	reFromMessages       = regexp.MustCompile(`(?i)\bFROM\s+messages\b`)
	reFromSessions       = regexp.MustCompile(`(?i)\bFROM\s+sessions\b`)
	reOrderByLocalID     = regexp.MustCompile(`(?i)\bORDER\s+BY\s+(?:[a-zA-Z_][a-zA-Z0-9_]*\.)?(?:id|_row_id|rowid)\b`)
	reOrderByRowID       = regexp.MustCompile(`(?i)\bORDER\s+BY\s+[^;]*\b(?:[a-zA-Z_][a-zA-Z0-9_]*\.)?rowid\b`)
	reSharedMediaPathSym = regexp.MustCompile(`(?i)(?:media(?:rel|sync|sub)?(?:dir|path|root|prefix)|syncmedia(?:dir|path|root|prefix))`)
)
var allowedMessagesLocalIDOrderFuncs = map[string]bool{"ExportMessagesSince": true}

func checkMessagesQueriesNotOrderedByLocalIDOnly(rel, src string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	consts := collectFileStringConsts(file)
	var violations []string
	var walkNode func(n ast.Node, curFunc *ast.FuncDecl, inAddParent bool)
	walkNode = func(n ast.Node, curFunc *ast.FuncDecl, inAddParent bool) {
		if n == nil {
			return
		}
		if fn, ok := n.(*ast.FuncDecl); ok {
			if allowedMessagesLocalIDOrderFuncs[fn.Name.Name] || funcHasArchCheckAllow(fset, rawLines, fn) {
				return
			}
			curFunc = fn
		}
		isStringRoot := false
		switch e := n.(type) {
		case *ast.BinaryExpr:
			if e.Op == token.ADD && !inAddParent {
				isStringRoot = true
			}
		case *ast.BasicLit:
			if e.Kind == token.STRING && !inAddParent {
				isStringRoot = true
			}
		}
		if isStringRoot {
			expr := n.(ast.Expr)
			if sqlText, ok := flattenStringExpr(expr, consts); ok &&
				reFromMessages.MatchString(sqlText) &&
				reOrderByLocalID.MatchString(sqlText) {
				startLine := fset.Position(expr.Pos()).Line
				if endLine := fset.Position(expr.End()).Line; !hasArchCheckAllow(rawLines, startLine, endLine) {
					reportLine := startLine
					for ln := startLine; ln <= endLine && ln <= len(rawLines); ln++ {
						if reOrderByLocalID.MatchString(rawLines[ln-1]) {
							reportLine = ln
							break
						}
					}
					fnName := "<package>"
					if curFunc != nil {
						fnName = curFunc.Name.Name
					}
					snippet := strings.TrimSpace(rawLines[reportLine-1])
					violations = append(violations, fmt.Sprintf("%s:%d (%s): SQL query on messages orders primarily by local id (order chronologically by created_at with id tie-breaker, or annotate cursor-only query with archcheck:allow): %s", rel, reportLine, fnName, snippet))
				}
			}
			if bin, isBin := n.(*ast.BinaryExpr); isBin {
				// Still inspect non-string-chain child expressions (e.g. calls embedded in +) without re-evaluating the same + chain.
				var walkNonAddChildren func(e ast.Expr)
				walkNonAddChildren = func(e ast.Expr) {
					switch c := e.(type) {
					case *ast.BinaryExpr:
						if c.Op == token.ADD {
							walkNonAddChildren(c.X)
							walkNonAddChildren(c.Y)
							return
						}
					case *ast.ParenExpr:
						walkNonAddChildren(c.X)
						return
					case *ast.BasicLit:
						if c.Kind == token.STRING {
							return
						}
					case *ast.Ident:
						return
					}
					walkNode(e, curFunc, false)
				}
				walkNonAddChildren(bin)
				return
			}
			return
		}
		nextInAdd := false
		if bin, ok := n.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
			nextInAdd = true
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walkNode(child, curFunc, nextInAdd)
			return false
		})
	}
	for _, decl := range file.Decls {
		walkNode(decl, nil, false)
	}
	return violations
}
func checkSessionsQueriesNotOrderedByRowID(rel, src string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	consts := collectFileStringConsts(file)

	var violations []string
	var walkNode func(n ast.Node, curFunc *ast.FuncDecl, inAddParent bool)
	walkNode = func(n ast.Node, curFunc *ast.FuncDecl, inAddParent bool) {
		if n == nil {
			return
		}
		if fn, ok := n.(*ast.FuncDecl); ok {
			if funcHasArchCheckAllow(fset, rawLines, fn) {
				return
			}
			curFunc = fn
		}

		isStringRoot := false
		switch e := n.(type) {
		case *ast.BinaryExpr:
			if e.Op == token.ADD && !inAddParent {
				isStringRoot = true
			}
		case *ast.BasicLit:
			if e.Kind == token.STRING && !inAddParent {
				isStringRoot = true
			}
		}

		if isStringRoot {
			expr := n.(ast.Expr)
			if sqlText, ok := flattenStringExpr(expr, consts); ok &&
				reFromSessions.MatchString(sqlText) &&
				reOrderByRowID.MatchString(sqlText) {
				startLine := fset.Position(expr.Pos()).Line
				endLine := fset.Position(expr.End()).Line
				if !hasArchCheckAllow(rawLines, startLine, endLine) {
					reportLine := startLine
					for ln := startLine; ln <= endLine && ln <= len(rawLines); ln++ {
						if reOrderByRowID.MatchString(rawLines[ln-1]) {
							reportLine = ln
							break
						}
					}
					fnName := "<package>"
					if curFunc != nil {
						fnName = curFunc.Name.Name
					}
					snippet := strings.TrimSpace(rawLines[reportLine-1])
					violations = append(violations, fmt.Sprintf(
						"%s:%d (%s): SQL query on sessions orders by host-local rowid (must use deterministic cross-host ordering): %s",
						rel, reportLine, fnName, snippet,
					))
				}
			}
			return
		}

		nextInAdd := false
		if bin, ok := n.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
			nextInAdd = true
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walkNode(child, curFunc, nextInAdd)
			return false
		})
	}

	for _, decl := range file.Decls {
		walkNode(decl, nil, false)
	}
	return violations
}
func checkSyncerManifestMediaRoot(rel, src string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	hasCanonicalMediaRef := false
	type bareMediaHit struct {
		line int
		val  string
	}
	var bareMediaHits []bareMediaHit
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if reSharedMediaPathSym.MatchString(node.Name) {
				hasCanonicalMediaRef = true
			}
		case *ast.SelectorExpr:
			if reSharedMediaPathSym.MatchString(node.Sel.Name) {
				hasCanonicalMediaRef = true
			}
		case *ast.BasicLit:
			if node.Kind != token.STRING {
				return true
			}
			s, unqErr := strconv.Unquote(node.Value)
			if unqErr != nil {
				return true
			}
			lower := strings.ToLower(strings.TrimSpace(s))
			if strings.Contains(lower, "state/media") {
				hasCanonicalMediaRef = true
				return true
			}
			if lower == "media" || lower == "media/" {
				if line := fset.Position(node.Pos()).Line; !hasArchCheckAllow(rawLines, line, line) {
					bareMediaHits = append(bareMediaHits, bareMediaHit{line: line, val: s})
				}
			}
		}
		return true
	})
	if hasCanonicalMediaRef {
		return nil
	}
	if len(bareMediaHits) > 0 {
		var violations []string
		for _, h := range bareMediaHits {
			violations = append(violations, fmt.Sprintf("%s:%d: syncer manifest uses bare root %q without syncing Hub's canonical state/media root (use shared media path helper or state/media)", rel, h.line, h.val))
		}
		return violations
	}
	if hasArchCheckAllow(rawLines, 1, len(rawLines)) {
		return nil
	}
	return []string{fmt.Sprintf("%s: syncer manifest does not reference canonical state/media or a shared media path helper", rel)}
}

var forbiddenExactQuotaKeywords = map[string]bool{"insufficient_quota": true, "too many requests": true, "resource_exhausted": true, "overloaded_error": true, "credit balance": true, "credit balance is too low": true, "quota exceeded": true, "exceeded your current quota": true, "hit your limit": true, "rate_limit": true, "usage_limit": true}
var forbiddenSubstrQuotaKeywords = []string{"insufficient_quota", "too many requests", "resource_exhausted", "overloaded_error", "exceeded your current quota", "credit balance is too low"}

func isForbiddenQuotaKeywordLiteral(s string) bool {
	norm := strings.ToLower(strings.TrimSpace(s))
	if norm == "" {
		return false
	}
	if forbiddenExactQuotaKeywords[norm] {
		return true
	}
	for _, tok := range forbiddenSubstrQuotaKeywords {
		if strings.Contains(norm, tok) {
			return true
		}
	}
	return false
}
func callsHarnessClassifyError(body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ClassifyError" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "harness" {
			found = true
			return false
		}
		return true
	})
	return found
}
func checkNoHandRolledQuotaMatchers(rel, src string) []string {
	if !strings.Contains(src, "isRippleQuotaError") {
		lower := strings.ToLower(src)
		maybeHit := false
		for tok := range forbiddenExactQuotaKeywords {
			if strings.Contains(lower, tok) {
				maybeHit = true
				break
			}
		}
		if !maybeHit {
			return nil
		}
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	var violations []string
	var walkNode func(n ast.Node)
	walkNode = func(n ast.Node) {
		if n == nil {
			return
		}
		if fn, ok := n.(*ast.FuncDecl); ok {
			if funcHasArchCheckAllow(fset, rawLines, fn) {
				return
			}
			if fn.Name.Name == "isRippleQuotaError" && !callsHarnessClassifyError(fn.Body) {
				line := fset.Position(fn.Pos()).Line
				violations = append(violations, fmt.Sprintf("%s:%d: isRippleQuotaError must delegate to harness.ClassifyError instead of hand-rolled quota string matching", rel, line))
			}
		}
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil && isForbiddenQuotaKeywordLiteral(s) {
				startLine := fset.Position(lit.Pos()).Line
				if endLine := fset.Position(lit.End()).Line; !hasArchCheckAllow(rawLines, startLine, endLine) {
					violations = append(violations, fmt.Sprintf("%s:%d: hand-rolled quota/rate-limit keyword literal %q outside internal/harness/errors.go (delegate to harness.ClassifyError)", rel, startLine, s))
				}
			}
			return
		}
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			walkNode(child)
			return false
		})
	}
	for _, decl := range file.Decls {
		walkNode(decl)
	}
	return violations
}

var requiredArchRuleDocs = []string{"docs/rules/orchestration-and-context.md", "docs/rules/distributed-and-desktop.md"}

func checkArchRuleDocs(agentsMD string, docs map[string]string) []string {
	var violations []string
	for _, relDoc := range requiredArchRuleDocs {
		if linkRe := regexp.MustCompile(`\]\(\.?/?` + regexp.QuoteMeta(relDoc) + `(?:#[^)]*)?\)`); !linkRe.MatchString(agentsMD) {
			violations = append(violations, fmt.Sprintf("AGENTS.md does not contain a markdown link to %q", relDoc))
		}
		if content, ok := docs[relDoc]; !ok || strings.TrimSpace(content) == "" {
			violations = append(violations, fmt.Sprintf("required architecture rule doc %q is missing or empty", relDoc))
		}
	}
	return violations
}
func exprReferencesHandoffNote(expr ast.Expr, handoffVars map[string]bool) bool {
	if expr == nil {
		return false
	}
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if found {
			return false
		}
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if node.Sel.Name == "HandoffNote" {
				found = true
				return false
			}
		case *ast.Ident:
			if handoffVars[node.Name] || strings.Contains(strings.ToLower(node.Name), "handoffnote") {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
func isFirstLineSummaryCall(call *ast.CallExpr) bool {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name == "firstLineSummary"
	case *ast.SelectorExpr:
		return fn.Sel.Name == "firstLineSummary"
	default:
		return false
	}
}
func checkHandoffNoteNotTruncated(rel, src string) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	var violations []string
	inspectScope := func(root ast.Node) {
		handoffVars := make(map[string]bool)
		ast.Inspect(root, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.AssignStmt:
				for i, rhs := range node.Rhs {
					if i >= len(node.Lhs) {
						continue
					}
					id, ok := node.Lhs[i].(*ast.Ident)
					if !ok || id.Name == "_" {
						continue
					}
					if exprReferencesHandoffNote(rhs, handoffVars) {
						handoffVars[id.Name] = true
					} else if node.Tok == token.ASSIGN {
						delete(handoffVars, id.Name)
					}
				}
			case *ast.ValueSpec:
				for i, rhs := range node.Values {
					if i < len(node.Names) && exprReferencesHandoffNote(rhs, handoffVars) {
						if node.Names[i].Name != "_" {
							handoffVars[node.Names[i].Name] = true
						}
					}
				}
			case *ast.CallExpr:
				if !isFirstLineSummaryCall(node) || len(node.Args) == 0 {
					return true
				}
				if !exprReferencesHandoffNote(node.Args[0], handoffVars) {
					return true
				}
				startLine := fset.Position(node.Pos()).Line
				if endLine := fset.Position(node.End()).Line; !hasArchCheckAllow(rawLines, startLine, endLine) {
					violations = append(violations, fmt.Sprintf("%s:%d: HandoffNote must not be passed to firstLineSummary (preserves multi-line handoff notes without 120-rune truncation): %s", rel, startLine, strings.TrimSpace(rawLines[startLine-1])))
				}
			}
			return true
		})
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if funcHasArchCheckAllow(fset, rawLines, fn) {
				continue
			}
			inspectScope(fn)
			continue
		}
		inspectScope(decl)
	}
	return violations
}
func fileCallsSymbol(rel, src, symbol string) (bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return false, fmt.Errorf("%s: failed to parse Go source: %w", rel, err)
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == symbol {
				found = true
				return false
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == symbol {
				found = true
				return false
			}
		}
		return true
	})
	return found, nil
}
func fileReferencesSymbolInFuncBody(rel, src, symbol string) (bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return false, fmt.Errorf("%s: failed to parse Go source: %w", rel, err)
	}
	found := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if found {
				return false
			}
			switch node := n.(type) {
			case *ast.SelectorExpr:
				if node.Sel.Name == symbol {
					found = true
					return false
				}
			case *ast.Ident:
				if node.Name == symbol {
					found = true
					return false
				}
			}
			return true
		})
		if found {
			break
		}
	}
	return found, nil
}

// ---------------------------------------------------------------------------
// Live repository architecture guards
// ---------------------------------------------------------------------------
func TestMessagesQueriesNotOrderedByLocalIDOnly(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	targets := []string{"internal/state/store_messages.go", "internal/state/sync_cursor.go", "internal/state/recall.go", "internal/state/harness_bindings.go"}
	var violations []string
	for _, rel := range targets {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		violations = append(violations, checkMessagesQueriesNotOrderedByLocalIDOnly(rel, string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found messages queries ordered primarily by local SQLite id (corrupts cross-host chronological ordering; order by created_at with id tie-breaker):\n%s", strings.Join(violations, "\n"))
	}
}
func TestSessionsQueriesNotOrderedByRowID(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	targets := []string{
		"internal/state/sessions.go",
		"internal/state/sessions_reconcile.go",
		"internal/state/recall.go",
	}
	var violations []string
	for _, rel := range targets {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		violations = append(violations, checkSessionsQueriesNotOrderedByRowID(rel, string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found sessions queries ordered by host-local SQLite rowid (causes cross-host active session split; use deterministic cache-priority ordering):\n%s", strings.Join(violations, "\n"))
	}
}
func TestMediaDirSingleSource(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	manifestRel := "internal/syncer/manifest.go"
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifestRel)))
	if err != nil {
		t.Fatalf("read %s: %v", manifestRel, err)
	}
	if violations := checkSyncerManifestMediaRoot(manifestRel, string(raw)); len(violations) > 0 {
		t.Errorf("syncer media root mismatch:\n%s", strings.Join(violations, "\n"))
	}
	if !syncer.ShouldSyncPath("state/media/med_test.png") {
		t.Errorf("expected syncer.ShouldSyncPath(%q) == true (must match Hub's <stateDir>/media storage root)", "state/media/med_test.png")
	}
	if !syncer.ShouldSyncPath("state/media/sub/photo.jpg") {
		t.Errorf("expected syncer.ShouldSyncPath(%q) == true", "state/media/sub/photo.jpg")
	}
	for _, forbidden := range []string{"state/media", "state/hub.db", "state/hub.db-wal", "state/tailcat-identity.json", "state/mirrors/repo.git/HEAD", "state/self-app.zip", "state/update.json", "state/secrets", "state/secrets/s_deadbeef", "state/media/.env", "state/media/../hub.db"} {
		if syncer.ShouldSyncPath(forbidden) {
			t.Errorf("expected syncer.ShouldSyncPath(%q) == false (must never sync non-media state or secrets)", forbidden)
		}
	}
	tmpRoot := t.TempDir()
	mustWrite := func(relPath, content string) {
		t.Helper()
		abs := filepath.Join(tmpRoot, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", relPath, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", relPath, err)
		}
	}
	mustWrite("state/media/med_test.png", "png-bytes")
	mustWrite("state/hub.db", "sqlite-db")
	mustWrite("state/tailcat-identity.json", `{"secret":"nope"}`)
	mustWrite("workspaces/assistant/AGENTS.md", "# Assistant")
	withMedia, err := syncer.BuildManifest(tmpRoot, "host-a", true)
	if err != nil {
		t.Fatalf("BuildManifest(includeMedia=true): %v", err)
	}
	withPaths := make(map[string]bool, len(withMedia.Files))
	for _, f := range withMedia.Files {
		withPaths[f.Path] = true
	}
	if !withPaths["state/media/med_test.png"] {
		t.Errorf("expected BuildManifest(includeMedia=true) to include state/media/med_test.png; got files=%v", withPaths)
	}
	if withPaths["state/hub.db"] || withPaths["state/tailcat-identity.json"] {
		t.Errorf("BuildManifest(includeMedia=true) leaked sensitive state files: %v", withPaths)
	}
	withoutMedia, err := syncer.BuildManifest(tmpRoot, "host-a", false)
	if err != nil {
		t.Fatalf("BuildManifest(includeMedia=false): %v", err)
	}
	for _, f := range withoutMedia.Files {
		if f.Path == "state/media/med_test.png" {
			t.Errorf("expected BuildManifest(includeMedia=false) to exclude state/media/med_test.png")
		}
	}
}
func TestReadTaskExcludesChunksByDefault(t *testing.T) {
	t.Parallel()
	var (
		mu             sync.Mutex
		sawTaskRequest bool
		eventsQuery    url.Values
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tasks/tsk_1":
			mu.Lock()
			sawTaskRequest = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"tsk_1","status":"running"}`))
		case "/api/tasks/tsk_1/events":
			mu.Lock()
			eventsQuery = r.URL.Query()
			mu.Unlock()
			_, _ = w.Write([]byte(`{"events":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := pebbleapi.NewClient(pebbleapi.Options{HubURL: srv.URL, BotID: "ops", Token: "test-token", Role: "default"})
	if _, err := client.ReadTask(context.Background(), pebbleapi.TaskReadRequest{TaskID: "tsk_1"}); err != nil {
		t.Fatalf("ReadTask returned unexpected error: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !sawTaskRequest {
		t.Fatal("expected ReadTask to request /api/tasks/tsk_1")
	}
	if eventsQuery == nil {
		t.Fatal("expected ReadTask to request /api/tasks/tsk_1/events")
	}
	if got := eventsQuery.Get("excludeChunks"); got != "1" {
		t.Fatalf("expected ReadTask default request to /api/tasks/tsk_1/events to include excludeChunks=1, got query %q", eventsQuery.Encode())
	}
}
func TestNoHandRolledQuotaMatchersOutsideHarness(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkGoFiles(t, root, "internal/hub")
	if len(files) == 0 {
		t.Fatal("expected Go files under internal/hub")
	}
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkNoHandRolledQuotaMatchers(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found hand-rolled quota/rate-limit error matching in internal/hub (delegate to harness.ClassifyError):\n%s", strings.Join(violations, "\n"))
	}
}
func TestArchRuleDocsExistAndLinkedFromAgentsMD(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	agentsBytes, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	docs := make(map[string]string, len(requiredArchRuleDocs))
	for _, relDoc := range requiredArchRuleDocs {
		if raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relDoc))); err == nil {
			docs[relDoc] = string(raw)
		}
	}
	if violations := checkArchRuleDocs(string(agentsBytes), docs); len(violations) > 0 {
		t.Fatalf("architecture rule documentation guard failed:\n%s", strings.Join(violations, "\n"))
	}
}
func TestHandoffNoteNotTruncatedTo120InTurnPrompt(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	rel := "internal/hub/turn.go"
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if violations := checkHandoffNoteNotTruncated(rel, string(raw)); len(violations) > 0 {
		t.Fatalf("found truncated HandoffNote in turn prompt:\n%s", strings.Join(violations, "\n"))
	}
}
func TestP1ProductionWiringNotDeadCode(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	requiredCalls := []struct {
		rel,
		symbol string
	}{
		{rel: "internal/hub/desktop.go", symbol: "WaitHumanYield"},
		{rel: "internal/channel/desktop_stream.go", symbol: "AllowManualInput"},
		{rel: "internal/channel/desktop_v2_control.go", symbol: "AllowManualInput"},
	}
	for _, req := range requiredCalls {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(req.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", req.rel, err)
		}
		called, err := fileCallsSymbol(req.rel, string(raw), req.symbol)
		if err != nil {
			t.Fatal(err)
		}
		if !called {
			t.Errorf("%s must call %s in production code (dead-code regression guard)", req.rel, req.symbol)
		}
	}
	channelFiles := walkGoFiles(t, root, "internal/channel")
	if len(channelFiles) == 0 {
		t.Fatal("expected Go files under internal/channel")
	}
	autoSyncCalled := false
	for _, abs := range channelFiles {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		called, err := fileCallsSymbol(filepath.ToSlash(rel), string(raw), "runAutoSyncLoop")
		if err != nil {
			t.Fatal(err)
		}
		if called {
			autoSyncCalled = true
			break
		}
	}
	if !autoSyncCalled {
		t.Errorf("internal/channel/ must call runAutoSyncLoop in production code (dead-code regression guard)")
	}
	requiredRefs := []struct {
		rel,
		symbol string
	}{
		{rel: "internal/harness/opencode.go", symbol: "SystemPromptAppend"},
		{rel: "internal/harness/acp.go", symbol: "SystemPromptAppend"},
	}
	for _, req := range requiredRefs {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(req.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", req.rel, err)
		}
		referenced, err := fileReferencesSymbolInFuncBody(req.rel, string(raw), req.symbol)
		if err != nil {
			t.Fatal(err)
		}
		if !referenced {
			t.Errorf("%s must reference %s in production code (harness contract regression guard)", req.rel, req.symbol)
		}
	}
}
func TestMeshRound1ProductionWiringNotDeadCode(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	requiredCalls := []struct {
		rel,
		symbol string
	}{
		{rel: "internal/channel/mesh_http.go", symbol: "NewMeshTransport"},
		{rel: "internal/channel/mesh_sync.go", symbol: "SyncEventLog"},
		{rel: "internal/channel/mesh_sync.go", symbol: "FetchBlob"},
		{rel: "internal/hub/messaging.go", symbol: "RecordMessage"},
		{rel: "internal/state/eventlog_bridge.go", symbol: "PutBlob"},
		{rel: "internal/state/eventlog_bridge.go", symbol: "GetBlob"},
	}
	for _, req := range requiredCalls {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(req.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", req.rel, err)
		}
		called, err := fileCallsSymbol(req.rel, string(raw), req.symbol)
		if err != nil {
			t.Fatal(err)
		}
		if !called {
			t.Errorf("%s must call %s in production code", req.rel, req.symbol)
		}
	}
	if !state.IsSafeMediaBlobID("med_100_aabbcc.png") {
		t.Fatal("expected state.IsSafeMediaBlobID to accept med_100_aabbcc.png")
	}
	for _, forbidden := range []string{"../hub.db", "state/hub.db", ".env", "state/media/../hub.db", "med_1_a/evil.png"} {
		if state.IsSafeMediaBlobID(forbidden) {
			t.Errorf("expected state.IsSafeMediaBlobID(%q) == false", forbidden)
		}
	}
}
func TestMeshRound2ProductionWiringNotDeadCode(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	requiredCalls := []struct {
		rel,
		symbol string
	}{
		{rel: "internal/hub/mesh_runtime.go", symbol: "NewMeshTurnServer"},
		{rel: "internal/execplane/mesh_executor.go", symbol: "DialSSH"},
		{rel: "internal/hub/mesh_exec.go", symbol: "FetchGitSnapshotToDir"},
		{rel: "internal/channel/desktop_peer_mesh.go", symbol: "StartVideoStream"},
		{rel: "internal/channel/desktop_peer_mesh.go", symbol: "SendInputEvent"},
		{rel: "internal/channel/desktop_peer_mesh.go", symbol: "SendVideoPLI"},
	}
	for _, req := range requiredCalls {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(req.rel)))
		if err != nil {
			t.Fatalf("read %s: %v", req.rel, err)
		}
		called, err := fileCallsSymbol(req.rel, string(raw), req.symbol)
		if err != nil {
			t.Fatal(err)
		}
		if !called {
			t.Errorf("%s must call %s in production code", req.rel, req.symbol)
		}
	}
}

func TestPendingInteractiveEventsCrossNodeSynced(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("internal/hub/remote_live.go")))
	if err != nil {
		t.Fatalf("read remote_live.go: %v", err)
	}
	src := string(raw)
	for _, ev := range []string{`"secret_requests"`, `"questions"`, `"approvals"`, `"takeover"`} {
		if !strings.Contains(src, ev) {
			t.Errorf("internal/hub/remote_live.go must handle cross-node pending interactive event %s", ev)
		}
	}
	syncRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash("internal/channel/sync_live.go")))
	if err != nil {
		t.Fatalf("read sync_live.go: %v", err)
	}
	syncSrc := string(syncRaw)
	for _, field := range []string{"ActiveSecrets", "ActiveQuestions", "ActiveApprovals", "ActiveTakeovers"} {
		if !strings.Contains(syncSrc, field) {
			t.Errorf("internal/channel/sync_live.go must reconcile %s across mesh peers", field)
		}
	}
}

// ---------------------------------------------------------------------------
// Matcher self-tests
// ---------------------------------------------------------------------------
func TestArchCheckMatchersCatchRegressions(t *testing.T) {
	t.Parallel()
	// 1. SQL messages chronological ordering guard.
	badListMessages := `package state
const cols = "msg_uid, text"
func (s *Store) ListMessages() {
	_ = "SELECT " + cols + " FROM (SELECT " + cols + ", id AS _row_id FROM messages WHERE bot_id = ? ORDER BY id DESC LIMIT ?) sub ORDER BY _row_id ASC"
}
`
	if got := checkMessagesQueriesNotOrderedByLocalIDOnly("internal/state/store_messages.go", badListMessages); len(got) != 1 {
		t.Fatalf("expected 1 local-id ordering violation in ListMessages, got %v", got)
	}
	badOuterRowID := `package state
func (s *Store) ListCollabMessages() {
	_ = "SELECT * FROM (SELECT *, id AS _row_id FROM messages WHERE bot_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) sub ORDER BY _row_id ASC"
}
`
	if got := checkMessagesQueriesNotOrderedByLocalIDOnly("internal/state/store_messages.go", badOuterRowID); len(got) != 1 {
		t.Fatalf("expected 1 violation when outer query reorders by _row_id only, got %v", got)
	}
	badIDBeforeCreatedAt := `package state
func (s *Store) RecentMessagesForHandoff() {
	_ = "SELECT * FROM messages m WHERE m.bot_id = ? ORDER BY m.id DESC, m.created_at DESC LIMIT ?"
}
`
	if got := checkMessagesQueriesNotOrderedByLocalIDOnly("internal/state/sync_cursor.go", badIDBeforeCreatedAt); len(got) != 1 {
		t.Fatalf("expected 1 violation when ORDER BY leads with m.id before created_at, got %v", got)
	}
	goodMessagesQueries := `package state
const cols = "msg_uid, text, created_at"
func (s *Store) ListMessages() {
	_ = "SELECT " + cols + " FROM (SELECT " + cols + ", id AS _row_id FROM messages WHERE bot_id = ? ORDER BY created_at DESC, id DESC LIMIT ?) sub ORDER BY created_at ASC, _row_id ASC"
}
func (s *Store) ExportMessagesSince() {
	_ = "SELECT id, msg_uid FROM messages WHERE id > ? ORDER BY id ASC LIMIT ?"
}
func (s *Store) ExportRoutineRunsSince() {
	_ = "SELECT id FROM routine_runs WHERE id > ? ORDER BY id ASC LIMIT ?"
}
func (s *Store) CustomCursorQuery() {
	// archcheck:allow
	_ = "SELECT id FROM messages WHERE id > ? ORDER BY id ASC LIMIT ?"
}
`
	if got := checkMessagesQueriesNotOrderedByLocalIDOnly("internal/state/store_messages.go", goodMessagesQueries); len(got) != 0 {
		t.Fatalf("expected 0 violations for chronological ordering + ExportMessagesSince + archcheck:allow, got %v", got)
	}
	badSessionsRowID := `package state
func (s *Store) Get() {
	_ = "SELECT id FROM sessions WHERE bot_id = ? AND status = 'active' ORDER BY rowid DESC LIMIT 1"
}
`
	if got := checkSessionsQueriesNotOrderedByRowID("internal/state/sessions.go", badSessionsRowID); len(got) != 1 {
		t.Fatalf("expected 1 sessions rowid ordering violation, got %v", got)
	}

	goodSessionsOrder := `package state
const activeOrder = "CASE WHEN turn_count > 0 THEN 1 ELSE 0 END DESC, last_active_at DESC, turn_count DESC, created_at DESC, id DESC"
func (s *Store) Get() {
	_ = "SELECT id FROM sessions WHERE bot_id = ? AND status = 'active' ORDER BY " + activeOrder + " LIMIT 1"
}
`
	if got := checkSessionsQueriesNotOrderedByRowID("internal/state/sessions.go", goodSessionsOrder); len(got) != 0 {
		t.Fatalf("expected 0 violations for deterministic active session ordering, got %v", got)
	}
	// 2. Syncer manifest media directory single-source guard.
	badManifest := `package syncer
import "strings"
func ShouldSyncPath(clean string) bool {
	return strings.HasPrefix(clean, "workspaces/") || strings.HasPrefix(clean, "media/")
}
func BuildManifest(includeMedia bool) []string {
	roots := []string{"workspaces"}
	if includeMedia {
		roots = append(roots, "media")
	}
	return roots
}
`
	if got := checkSyncerManifestMediaRoot("internal/syncer/manifest.go", badManifest); len(got) != 2 {
		t.Fatalf("expected 2 mismatched bare media root violations, got %v", got)
	}
	goodManifestLiteral := `package syncer
import "strings"
func ShouldSyncPath(clean string) bool {
	return strings.HasPrefix(clean, "workspaces/") || strings.HasPrefix(clean, "state/media/")
}
func BuildManifest(includeMedia bool) []string {
	roots := []string{"workspaces"}
	if includeMedia {
		roots = append(roots, "state/media")
	}
	return roots
}
`
	if got := checkSyncerManifestMediaRoot("internal/syncer/manifest.go", goodManifestLiteral); len(got) != 0 {
		t.Fatalf("expected 0 violations when manifest syncs state/media, got %v", got)
	}
	goodManifestHelper := `package syncer
func BuildManifest(includeMedia bool) []string {
	roots := []string{"workspaces"}
	if includeMedia {
		roots = append(roots, config.DefaultMediaRelDir)
	}
	return roots
}
`
	if got := checkSyncerManifestMediaRoot("internal/syncer/manifest.go", goodManifestHelper); len(got) != 0 {
		t.Fatalf("expected 0 violations when manifest uses shared config.DefaultMediaRelDir helper, got %v", got)
	}
	goodManifestAllow := `package syncer
func BuildManifest() []string {
	return []string{"media"} // archcheck:allow
}
`
	if got := checkSyncerManifestMediaRoot("internal/syncer/manifest.go", goodManifestAllow); len(got) != 0 {
		t.Fatalf("expected 0 violations with archcheck:allow opt-out, got %v", got)
	}
	// 3. No hand-rolled quota matchers outside internal/harness/errors.go.
	badRippleQuota := `package hub
import "strings"
func isRippleQuotaError(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"insufficient_quota", "too many requests"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}
`
	if got := checkNoHandRolledQuotaMatchers("internal/hub/ripples.go", badRippleQuota); len(got) != 3 {
		t.Fatalf("expected 3 violations (missing ClassifyError + 2 raw quota keywords), got %v", got)
	}
	badRippleQuotaNoKeywords := `package hub
import "strings"
func isRippleQuotaError(err error) bool {
	return strings.Contains(err.Error(), "429")
}
`
	if got := checkNoHandRolledQuotaMatchers("internal/hub/ripples.go", badRippleQuotaNoKeywords); len(got) != 1 {
		t.Fatalf("expected 1 violation when isRippleQuotaError skips harness.ClassifyError, got %v", got)
	}
	badOtherFileMatcher := `package hub
import "strings"
func checkErr(msg string) bool {
	return strings.Contains(msg, "resource_exhausted") || strings.Contains(msg, "overloaded_error")
}
`
	if got := checkNoHandRolledQuotaMatchers("internal/hub/tasks.go", badOtherFileMatcher); len(got) != 2 {
		t.Fatalf("expected 2 violations for raw quota error tokens in tasks.go, got %v", got)
	}
	goodRippleQuota := `package hub
import "fmt"
func isRippleQuotaError(err error) bool {
	if err == nil {
		return false
	}
	return harness.ClassifyError(err, "").Kind == harness.ErrorKindUsageLimit
}
func formatPauseNotice(alias string) string {
	return fmt.Sprintf("Member @%s paused due to model quota/rate limit", alias)
}
func legacyAllowed() string {
	return "insufficient_quota" // archcheck:allow
}
`
	if got := checkNoHandRolledQuotaMatchers("internal/hub/ripples.go", goodRippleQuota); len(got) != 0 {
		t.Fatalf("expected 0 violations when delegating to harness.ClassifyError + human notice + archcheck:allow, got %v", got)
	}
	// 4. Architecture rule docs exist and are linked from AGENTS.md.
	if got := checkArchRuleDocs("# Rules\n", map[string]string{}); len(got) != 4 {
		t.Fatalf("expected 4 violations (2 missing links + 2 missing docs), got %v", got)
	}
	proseOnlyAgents := "See `docs/rules/orchestration-and-context.md` and `docs/rules/distributed-and-desktop.md`."
	validDocs := map[string]string{"docs/rules/orchestration-and-context.md": "# Orchestration\ncontent\n", "docs/rules/distributed-and-desktop.md": "# Distributed\ncontent\n"}
	if got := checkArchRuleDocs(proseOnlyAgents, validDocs); len(got) != 2 {
		t.Fatalf("expected 2 missing markdown-link violations for prose-only mentions, got %v", got)
	}
	validAgents := "- [Orch](docs/rules/orchestration-and-context.md)\n- [Dist](./docs/rules/distributed-and-desktop.md)\n"
	if got := checkArchRuleDocs(validAgents, map[string]string{"docs/rules/orchestration-and-context.md": "# Orchestration\n", "docs/rules/distributed-and-desktop.md": " \n"}); len(got) != 1 {
		t.Fatalf("expected 1 violation for whitespace-only doc, got %v", got)
	}
	if got := checkArchRuleDocs(validAgents, validDocs); len(got) != 0 {
		t.Fatalf("expected 0 violations when both rule docs exist and are linked, got %v", got)
	}
	// 5. HandoffNote not truncated via firstLineSummary in turn prompt.
	badTurnDirect := `package hub
import "fmt"
func buildTurnPromptForSession(prev session) string {
	return fmt.Sprintf("handoff=%q", firstLineSummary(prev.HandoffNote, 120))
}
`
	if got := checkHandoffNoteNotTruncated("internal/hub/turn.go", badTurnDirect); len(got) != 1 {
		t.Fatalf("expected 1 violation for direct firstLineSummary(prev.HandoffNote, 120), got %v", got)
	}
	badTurnAlias := `package hub
import "strings"
func buildTurnPromptForSession(prev session) string {
	note := strings.TrimSpace(prev.HandoffNote)
	return firstLineSummary(note, 120)
}
`
	if got := checkHandoffNoteNotTruncated("internal/hub/turn.go", badTurnAlias); len(got) != 1 {
		t.Fatalf("expected 1 violation for aliased HandoffNote passed to firstLineSummary, got %v", got)
	}
	goodTurn := `package hub
import "strings"
func buildTurnPromptForSession(prev session) string {
	// firstLineSummary(prev.HandoffNote, 120)
	_ = firstLineSummary(prev.LastError, 120)
	_ = firstLineSummary(prev.HandoffNote, 120) // archcheck:allow
	return truncateRunes(strings.TrimSpace(prev.HandoffNote), 4000)
}
`
	if got := checkHandoffNoteNotTruncated("internal/hub/turn.go", goodTurn); len(got) != 0 {
		t.Fatalf("expected 0 violations for LastError summary + truncateRunes + comment + archcheck:allow, got %v", got)
	}
	// 6. Production wiring dead-code guards.
	deadDeclOnly := `package channel
// go s.runAutoSyncLoop(ctx)
func (s *HTTPServer) runAutoSyncLoop() {}
`
	if called, err := fileCallsSymbol("internal/channel/sync.go", deadDeclOnly, "runAutoSyncLoop"); err != nil || called {
		t.Fatalf("expected fileCallsSymbol to reject unused declaration/comment, got called=%v err=%v", called, err)
	}
	liveGoCall := `package channel
func (s *HTTPServer) start() {
	go s.runAutoSyncLoop()
}
`
	if called, err := fileCallsSymbol("internal/channel/sync.go", liveGoCall, "runAutoSyncLoop"); err != nil || !called {
		t.Fatalf("expected fileCallsSymbol to detect goroutine call, got called=%v err=%v", called, err)
	}
	structFieldOnly := `package harness
// opts.SystemPromptAppend
type opts struct { SystemPromptAppend string }
func run() {}
`
	if ref, err := fileReferencesSymbolInFuncBody("internal/harness/acp.go", structFieldOnly, "SystemPromptAppend"); err != nil || ref {
		t.Fatalf("expected fileReferencesSymbolInFuncBody to reject struct-field/comment only, got ref=%v err=%v", ref, err)
	}
	liveFieldRef := `package harness
func run(o opts) string {
	return o.SystemPromptAppend
}
`
	if ref, err := fileReferencesSymbolInFuncBody("internal/harness/acp.go", liveFieldRef, "SystemPromptAppend"); err != nil || !ref {
		t.Fatalf("expected fileReferencesSymbolInFuncBody to detect live selector reference, got ref=%v err=%v", ref, err)
	}
	// 7. No three-track project mount enumeration outside project_node_executor.go.
	badThreeTrack := `package hub
func (h *Hub) badMounts() {
	_ = h.snapshotLocalWorkspaces()
	_ = h.nodes.List()
	_ = h.snapshotMeshPeerWorkspaces()
}
`
	if got := checkNoProjectThreeTrackEnumerationOutsideExecutor("internal/hub/project_crud.go", badThreeTrack); len(got) != 1 {
		t.Fatalf("expected 1 violation for three-track enumeration outside project_node_executor.go, got %v", got)
	}
	badRemoteDualTrack := `package hub
func (h *Hub) badRemoteMounts() {
	_ = h.nodes.List()
	_ = h.snapshotMeshPeerWorkspaces()
}
`
	if got := checkNoProjectThreeTrackEnumerationOutsideExecutor("internal/hub/project_context.go", badRemoteDualTrack); len(got) != 1 {
		t.Fatalf("expected 1 violation for WS+Mesh mount enumeration outside project_node_executor.go, got %v", got)
	}
	goodInExecutor := `package hub
func (h *Hub) listAllProjectMounts() {
	_ = h.snapshotLocalWorkspaces()
	_ = h.nodes.List()
	_ = h.snapshotMeshPeerWorkspaces()
}
`
	if got := checkNoProjectThreeTrackEnumerationOutsideExecutor("internal/hub/project_node_executor.go", goodInExecutor); len(got) != 0 {
		t.Fatalf("expected 0 violations inside project_node_executor.go, got %v", got)
	}
	goodDelegated := `package hub
func (h *Hub) buildProjectMounts() {
	_ = h.listProjectMounts("demo")
}
// archcheck:allow
func (h *Hub) explicitAllow() {
	_ = h.snapshotLocalWorkspaces()
	_ = h.nodes.List()
	_ = h.snapshotMeshPeerWorkspaces()
}
`
	if got := checkNoProjectThreeTrackEnumerationOutsideExecutor("internal/hub/project_crud.go", goodDelegated); len(got) != 0 {
		t.Fatalf("expected 0 violations when delegating to listProjectMounts or archcheck:allow, got %v", got)
	}
}

func TestClassifyTransportClassDelegatesToPebbleKit(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	rel := "internal/channel/desktop_v2_control.go"
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	src := string(raw)
	if !strings.Contains(src, "desktopv2.ClassifyTransportClassWithBase(") {
		t.Fatalf("%s must delegate transport class clamping to desktopv2.ClassifyTransportClassWithBase", rel)
	}
	if strings.Contains(src, `const headerClientTransportClass =`) {
		t.Fatalf("%s must not redeclare headerClientTransportClass; use pebble-kit/desktop/v2 SSOT", rel)
	}
	if strings.Contains(src, "ip4[0] == 100 && ip4[1] >= 64") {
		t.Fatalf("%s must not duplicate Tailscale CGNAT IP classification; use pebble-kit/desktop/v2 SSOT", rel)
	}
}

func TestRuntimeTestEnvIsolationGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	pkgs := []string{
		"cmd/libbothub",
		"internal/browser",
		"internal/channel",
		"internal/cli",
		"internal/config",
		"internal/desktophost",
		"internal/execplane",
		"internal/fetchutil",
		"internal/harness",
		"internal/hub",
		"internal/intranet",
		"internal/mcp",
		"internal/memory",
		"internal/node",
		"internal/pebbleapi",
		"internal/project",
		"internal/scheduler",
		"internal/state",
		"internal/terminal",
		"internal/tunnel",
		"internal/update",
	}
	for _, pkg := range pkgs {
		rel := filepath.Join(pkg, "test_env_test.go")
		if pkg == "internal/tunnel" {
			rel = filepath.Join(pkg, "tailcat_mesh_test.go")
		}
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("missing %s: package tests must scrub inherited live PEBBLE_* env via testenv.ScrubHostEnv()", rel)
		}
		src := string(raw)
		if !strings.Contains(src, "func TestMain(") || !strings.Contains(src, "testenv.ScrubHostEnv()") {
			t.Fatalf("%s must call testenv.ScrubHostEnv() inside TestMain", rel)
		}
	}
}

func checkNoProjectThreeTrackEnumerationOutsideExecutor(rel, src string) []string {
	norm := filepath.ToSlash(rel)
	if norm == "internal/hub/project_node_executor.go" {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, parser.ParseComments)
	if err != nil {
		return []string{fmt.Sprintf("%s: failed to parse Go source: %v", rel, err)}
	}
	rawLines := strings.Split(src, "\n")
	var violations []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || funcHasArchCheckAllow(fset, rawLines, fn) {
			continue
		}
		var hasLocalWS, hasNodesList, hasMeshWSSnapshot, hasMeshWSField bool
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					switch sel.Sel.Name {
					case "snapshotLocalWorkspaces":
						hasLocalWS = true
					case "snapshotMeshPeerWorkspaces":
						hasMeshWSSnapshot = true
					case "List":
						if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "nodes" {
							hasNodesList = true
						}
					}
				}
			case *ast.SelectorExpr:
				if x.Sel.Name == "meshPeerWorkspaces" {
					hasMeshWSField = true
				}
			}
			return true
		})
		if (hasMeshWSSnapshot && (hasLocalWS || hasNodesList)) || (hasLocalWS && hasNodesList && hasMeshWSField) {
			line := fset.Position(fn.Pos()).Line
			violations = append(violations, fmt.Sprintf("%s:%d (%s): parallel Local/WS/Mesh workspace enumeration is forbidden outside internal/hub/project_node_executor.go; use listProjectMounts / listAllProjectMounts (or annotate with archcheck:allow)", norm, line, fn.Name.Name))
		}
	}
	return violations
}

func TestNoProjectThreeTrackEnumerationOutsideExecutor(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	execPath := filepath.Join(root, "internal", "hub", "project_node_executor.go")
	execRaw, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("missing internal/hub/project_node_executor.go: %v", err)
	}
	execSrc := string(execRaw)
	if !strings.Contains(execSrc, "type ProjectNodeExecutor interface") || !strings.Contains(execSrc, "func (h *Hub) listProjectMounts(") {
		t.Fatalf("internal/hub/project_node_executor.go must define ProjectNodeExecutor and listProjectMounts")
	}
	if _, err := os.Stat(filepath.Join(root, "internal", "hub", "projects.go")); err == nil {
		t.Fatalf("legacy monolithic internal/hub/projects.go must stay split into project_node_executor.go / project_crud.go / project_mirror_sync.go / project_handoff.go")
	}
	var violations []string
	for _, abs := range walkGoFiles(t, root, "internal/hub") {
		rel, rerr := filepath.Rel(root, abs)
		if rerr != nil {
			t.Fatal(rerr)
		}
		raw, rerr := os.ReadFile(abs)
		if rerr != nil {
			t.Fatal(rerr)
		}
		violations = append(violations, checkNoProjectThreeTrackEnumerationOutsideExecutor(rel, string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("three-track project mount enumeration guard failed:\n- %s", strings.Join(violations, "\n- "))
	}
}
