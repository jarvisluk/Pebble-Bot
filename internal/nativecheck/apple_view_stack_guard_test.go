package nativecheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// appleViewStackBudget bounds the SwiftUI opaque Body type complexity of a single
// `struct ...: View` scope (including its `body` and inline `some View` / `@ViewBuilder`
// helper chain, plus any same-file `extension <ViewName>` helpers).
//
// Keeping each concrete `View` struct below these thresholds prevents Release `-Osize`
// stack frames from blowing past iOS's 1 MB main-thread stack limit. Extracting subtrees
// into separate concrete `private struct ...: View` types in the same file breaks the
// generic `Body` type tree and is evaluated independently per struct.
type appleViewStackBudget struct {
	maxBodyLines      int
	maxTotalViewLines int
	maxViewBranches   int
	maxViewModifiers  int
}

var defaultAppleViewStackBudget = appleViewStackBudget{
	maxBodyLines:      260,
	maxTotalViewLines: 420,
	maxViewBranches:   65,
	maxViewModifiers:  40,
}

const (
	defaultAppleMaxSheetsPerView             = 1
	defaultAppleMaxOnDisappearPerView        = 1
	defaultAppleMaxBubbleContextMenuPerView  = 4
	defaultAppleMaxInlineContextMenusPerView = 3
)

// legacyNonChatViewStackCeilings ratchets pre-existing oversized non-chat Apple views so
// they cannot regress further and no new view can exceed defaultAppleViewStackBudget,
// while keeping the chat main pipeline (ChatView.swift, Chat/*.swift) and already-flattened
// core shell views (PebbleApp.swift, DesktopView.swift) strictly at default thresholds with
// zero exemptions.
var legacyNonChatViewStackCeilings = map[string]appleViewStackBudget{
	"apps/apple/Pebble/BotListView.swift::BotListView": {
		maxBodyLines: 260, maxTotalViewLines: 510, maxViewBranches: 70, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Bots/BotInfoSheet.swift::BotInfoSheet": {
		maxBodyLines: 260, maxTotalViewLines: 540, maxViewBranches: 65, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Settings/SettingsNetworkTab.swift::SettingsNetworkTab": {
		maxBodyLines: 260, maxTotalViewLines: 650, maxViewBranches: 65, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Settings/SettingsQuotaTab.swift::SettingsQuotaTab": {
		maxBodyLines: 260, maxTotalViewLines: 440, maxViewBranches: 65, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Settings/SettingsVaultTab.swift::SettingsVaultTab": {
		maxBodyLines: 260, maxTotalViewLines: 580, maxViewBranches: 65, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Stage/RichFilePreviewContent.swift::RichFilePreviewContent": {
		maxBodyLines: 260, maxTotalViewLines: 670, maxViewBranches: 65, maxViewModifiers: 40,
	},
	"apps/apple/Pebble/Stage/StageDesktopCanvas.swift::StageDesktopCanvas": {
		maxBodyLines: 260, maxTotalViewLines: 1360, maxViewBranches: 125, maxViewModifiers: 50,
	},
}

// legacyNonChatSheetCeilings ratchets pre-existing non-chat multi-sheet views so no new
// view anywhere in apps/apple/Pebble/ can introduce sibling `.sheet(...)` chains and none
// of these legacy views can add more sheets. Chat main pipeline and core shell views have
// zero exemptions (strictly <= 1 `.sheet(...)` per View struct).
var legacyNonChatSheetCeilings = map[string]int{
	"apps/apple/Pebble/Settings/SettingsRoutinesTab.swift::SettingsRoutinesTab": 2,
}

type swiftViewMember struct {
	name      string
	isBody    bool
	startOff  int
	endOff    int // inclusive index of closing '}'
	startLine int
	endLine   int
	lineCount int
	text      string // comment-and-string-stripped slice of the member
}

type swiftViewScope struct {
	name      string
	startOff  int
	endOff    int // inclusive index of closing '}'
	startLine int
	body      *swiftViewMember
	members   []swiftViewMember // body + all `some View` / `@ViewBuilder` helpers (including same-file extensions)
	// ownBodyText has nested type declarations (struct/class/enum/actor) blanked out while preserving offsets.
	ownRanges [][2]int
}

var (
	reSwiftTypeDeclHeader = regexp.MustCompile(`\b(struct|class|enum|actor|extension)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reSwiftWordView       = regexp.MustCompile(`\bView\b`)
	reSwiftSomeView       = regexp.MustCompile(`\bsome\s+View\b`)
	reSwiftViewBranch     = regexp.MustCompile(`\b(?:if|switch|case)\b`)
	reSwiftHeavyModifier  = regexp.MustCompile(`\.(?:onChange|onDisappear|onAppear|task|sheet|fullScreenCover|popover|overlay|background|modifier|toolbar|contextMenu|environment|sensoryFeedback|onReceive|onKeyPress|hubMessageBubbleContextMenu)\b`)
	reSwiftSheetMod       = regexp.MustCompile(`\.sheet\s*\(`)
	reSwiftOnDisappearMod = regexp.MustCompile(`\.onDisappear\s*(?:\{|\(\s*perform\s*:)`)
	reSwiftOnChangeStart  = regexp.MustCompile(`\.onChange\s*\(\s*of\s*:`)
	reSwiftContextMenuMod = regexp.MustCompile(`\.contextMenu\s*(?:\{|\()`)
	reSwiftBubbleCtxCall  = regexp.MustCompile(`\.hubMessageBubbleContextMenu\s*\(`)
	reSwiftExtViewHeader  = regexp.MustCompile(`\bextension\s+(?:SwiftUI\.)?View\b`)
	reSwiftFuncDecl       = regexp.MustCompile(`\bfunc\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:<[^>]*>)?\s*\(`)
	reSwiftVarDecl        = regexp.MustCompile(`\bvar\s+([A-Za-z_][A-Za-z0-9_]*)\s*:`)
	reSwiftWhitespaceRun  = regexp.MustCompile(`\s+`)
)

// stripSwiftCommentsAndStrings replaces Swift comments and string literal payloads with
// spaces while strictly preserving byte length and newline positions.
func stripSwiftCommentsAndStrings(src string) string {
	b := []byte(src)
	n := len(b)
	out := make([]byte, n)
	copy(out, b)

	blank := func(i int) {
		if out[i] != '\n' {
			out[i] = ' '
		}
	}

	i := 0
	for i < n {
		// Line comment //
		if b[i] == '/' && i+1 < n && b[i+1] == '/' {
			for i < n && b[i] != '\n' {
				blank(i)
				i++
			}
			continue
		}
		// Nested block comment /* ... */
		if b[i] == '/' && i+1 < n && b[i+1] == '*' {
			depth := 1
			blank(i)
			blank(i + 1)
			i += 2
			for i < n && depth > 0 {
				if b[i] == '/' && i+1 < n && b[i+1] == '*' {
					depth++
					blank(i)
					blank(i + 1)
					i += 2
				} else if b[i] == '*' && i+1 < n && b[i+1] == '/' {
					depth--
					blank(i)
					blank(i + 1)
					i += 2
				} else {
					blank(i)
					i++
				}
			}
			continue
		}
		// Raw string prefix #"..."# or #"""..."""#
		if b[i] == '#' {
			hashes := 0
			j := i
			for j < n && b[j] == '#' {
				hashes++
				j++
			}
			if j < n && b[j] == '"' {
				multiline := j+2 < n && b[j+1] == '"' && b[j+2] == '"'
				delimLen := 1
				if multiline {
					delimLen = 3
				}
				for k := i; k < j+delimLen; k++ {
					blank(k)
				}
				i = j + delimLen
				for i < n {
					if b[i] == '"' {
						matchedQuotes := true
						for q := 0; q < delimLen; q++ {
							if i+q >= n || b[i+q] != '"' {
								matchedQuotes = false
								break
							}
						}
						if matchedQuotes {
							matchedHashes := true
							for h := 0; h < hashes; h++ {
								if i+delimLen+h >= n || b[i+delimLen+h] != '#' {
									matchedHashes = false
									break
								}
							}
							if matchedHashes {
								for k := i; k < i+delimLen+hashes; k++ {
									blank(k)
								}
								i += delimLen + hashes
								break
							}
						}
					}
					blank(i)
					i++
				}
				continue
			}
		}
		// Multiline string """..."""
		if b[i] == '"' && i+2 < n && b[i+1] == '"' && b[i+2] == '"' {
			blank(i)
			blank(i + 1)
			blank(i + 2)
			i += 3
			for i < n {
				if b[i] == '\\' && i+1 < n {
					if b[i+1] == '(' {
						blank(i)
						blank(i + 1)
						i += 2
						i = skipSwiftInterpolation(b, out, i)
						continue
					}
					blank(i)
					blank(i + 1)
					i += 2
					continue
				}
				if b[i] == '"' && i+2 < n && b[i+1] == '"' && b[i+2] == '"' {
					blank(i)
					blank(i + 1)
					blank(i + 2)
					i += 3
					break
				}
				blank(i)
				i++
			}
			continue
		}
		// Normal string "..."
		if b[i] == '"' {
			blank(i)
			i++
			for i < n {
				if b[i] == '\n' {
					break
				}
				if b[i] == '\\' && i+1 < n {
					if b[i+1] == '(' {
						blank(i)
						blank(i + 1)
						i += 2
						i = skipSwiftInterpolation(b, out, i)
						continue
					}
					blank(i)
					blank(i + 1)
					i += 2
					continue
				}
				if b[i] == '"' {
					blank(i)
					i++
					break
				}
				blank(i)
				i++
			}
			continue
		}
		i++
	}
	return string(out)
}

func skipSwiftInterpolation(b, out []byte, i int) int {
	n := len(b)
	depth := 1
	for i < n && depth > 0 {
		if b[i] == '"' {
			if out[i] != '\n' {
				out[i] = ' '
			}
			i++
			for i < n && b[i] != '\n' {
				if b[i] == '\\' && i+1 < n {
					if out[i] != '\n' {
						out[i] = ' '
					}
					if out[i+1] != '\n' {
						out[i+1] = ' '
					}
					i += 2
					continue
				}
				if b[i] == '"' {
					if out[i] != '\n' {
						out[i] = ' '
					}
					i++
					break
				}
				if out[i] != '\n' {
					out[i] = ' '
				}
				i++
			}
			continue
		}
		if b[i] == '(' {
			depth++
		} else if b[i] == ')' {
			depth--
		}
		if out[i] != '\n' {
			out[i] = ' '
		}
		i++
	}
	return i
}

func buildLineStarts(src string) []int {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func offsetToLine(lineStarts []int, off int) int {
	idx := sort.Search(len(lineStarts), func(i int) bool {
		return lineStarts[i] > off
	})
	if idx <= 0 {
		return 1
	}
	return idx
}

func buildAllowLines(raw string) map[int]bool {
	if !strings.Contains(raw, "nativecheck:allow") {
		return nil
	}
	allowed := make(map[int]bool)
	for i, line := range strings.Split(raw, "\n") {
		if strings.Contains(line, "nativecheck:allow") {
			allowed[i+1] = true
		}
	}
	return allowed
}

func findMatchingBrace(clean string, openIdx int) int {
	depth := 0
	for i := openIdx; i < len(clean); i++ {
		switch clean[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func findMatchingParen(clean string, openIdx int) int {
	depth := 0
	for i := openIdx; i < len(clean); i++ {
		switch clean[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

type swiftTypeBlock struct {
	kind       string // struct, class, enum, actor, extension
	name       string
	isView     bool
	declStart  int
	openBrace  int
	closeBrace int
}

// findSwiftTypeBlocks locates all struct/class/enum/actor/extension declarations and their
// brace spans in comment/string-stripped Swift source.
func findSwiftTypeBlocks(clean string) []swiftTypeBlock {
	matches := reSwiftTypeDeclHeader.FindAllStringSubmatchIndex(clean, -1)
	if len(matches) == 0 {
		return nil
	}
	blocks := make([]swiftTypeBlock, 0, len(matches))
	for _, m := range matches {
		declStart := m[0]
		kind := clean[m[2]:m[3]]
		name := clean[m[4]:m[5]]
		afterName := m[5]

		// Make sure keyword isn't preceded by '.' (e.g. `.struct` or member access).
		if declStart > 0 && clean[declStart-1] == '.' {
			continue
		}

		// Scan forward from afterName to the opening '{', skipping balanced `<...>`, `(...)`, `[...]`.
		openBrace := -1
		angleDepth := 0
		parenDepth := 0
		bracketDepth := 0
		valid := true
		for i := afterName; i < len(clean); i++ {
			ch := clean[i]
			switch ch {
			case '<':
				angleDepth++
			case '>':
				if angleDepth > 0 {
					angleDepth--
				}
			case '(':
				parenDepth++
			case ')':
				if parenDepth > 0 {
					parenDepth--
				}
			case '[':
				bracketDepth++
			case ']':
				if bracketDepth > 0 {
					bracketDepth--
				}
			case ';', '}':
				if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 {
					valid = false
				}
			case '{':
				if angleDepth == 0 && parenDepth == 0 && bracketDepth == 0 {
					openBrace = i
				}
			}
			if !valid || openBrace != -1 {
				break
			}
		}
		if !valid || openBrace == -1 {
			continue
		}
		closeBrace := findMatchingBrace(clean, openBrace)
		if closeBrace == -1 {
			continue
		}

		isView := false
		if kind == "struct" {
			headerTail := clean[afterName:openBrace]
			// Strip generic parameter clause <...> before checking conformance after ':'.
			colonIdx := findTopLevelColon(headerTail)
			if colonIdx != -1 {
				conformance := headerTail[colonIdx+1:]
				// Trim trailing `where ...` clause if any.
				if whereIdx := strings.Index(conformance, "where"); whereIdx != -1 {
					conformance = conformance[:whereIdx]
				}
				if reSwiftWordView.MatchString(conformance) {
					isView = true
				}
			}
		}
		blocks = append(blocks, swiftTypeBlock{
			kind:       kind,
			name:       name,
			isView:     isView,
			declStart:  declStart,
			openBrace:  openBrace,
			closeBrace: closeBrace,
		})
	}
	return blocks
}

func findTopLevelColon(s string) int {
	angle := 0
	paren := 0
	bracket := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ':':
			if angle == 0 && paren == 0 && bracket == 0 {
				return i
			}
		}
	}
	return -1
}

// blankNestedRanges blanks out nested type declaration spans inside [start, end] so the
// enclosing View struct does not double-count members of nested structs/enums/classes.
func blankNestedRanges(clean string, openBrace, closeBrace int, allBlocks []swiftTypeBlock) string {
	buf := []byte(clean[openBrace : closeBrace+1])
	for _, other := range allBlocks {
		if other.declStart > openBrace && other.closeBrace < closeBrace {
			relStart := other.declStart - openBrace
			relEnd := other.closeBrace - openBrace
			for i := relStart; i <= relEnd && i < len(buf); i++ {
				if buf[i] != '\n' {
					buf[i] = ' '
				}
			}
		}
	}
	return string(buf)
}

// parseSwiftViewScopes parses every `struct ...: View` in src into an independent scope,
// excluding nested types from outer structs and merging same-file `extension <ViewName>`
// blocks into their owning `View` scope.
func parseSwiftViewScopes(src string) (clean string, lineStarts []int, scopes []swiftViewScope) {
	clean = stripSwiftCommentsAndStrings(src)
	lineStarts = buildLineStarts(src)
	blocks := findSwiftTypeBlocks(clean)
	if len(blocks) == 0 {
		return clean, lineStarts, nil
	}

	viewIdxByName := make(map[string]int)
	for _, blk := range blocks {
		if !blk.isView {
			continue
		}
		sc := swiftViewScope{
			name:      blk.name,
			startOff:  blk.declStart,
			endOff:    blk.closeBrace,
			startLine: offsetToLine(lineStarts, blk.declStart),
			ownRanges: [][2]int{{blk.openBrace, blk.closeBrace}},
		}
		masked := blankNestedRanges(clean, blk.openBrace, blk.closeBrace, blocks)
		extractViewMembers(&sc, masked, blk.openBrace, lineStarts)
		viewIdxByName[blk.name] = len(scopes)
		scopes = append(scopes, sc)
	}

	// Merge same-file `extension <ViewName>` blocks (excluding `extension View`).
	for _, blk := range blocks {
		if blk.kind != "extension" || blk.name == "View" {
			continue
		}
		idx, ok := viewIdxByName[blk.name]
		if !ok {
			continue
		}
		sc := &scopes[idx]
		sc.ownRanges = append(sc.ownRanges, [2]int{blk.openBrace, blk.closeBrace})
		masked := blankNestedRanges(clean, blk.openBrace, blk.closeBrace, blocks)
		extractViewMembers(sc, masked, blk.openBrace, lineStarts)
	}

	return clean, lineStarts, scopes
}

// extractViewMembers scans top-level members (brace depth == 1 inside the struct/extension)
// and records `var body: some View` and all `some View` / `@ViewBuilder` helper funcs/vars.
func extractViewMembers(sc *swiftViewScope, masked string, baseOff int, lineStarts []int) {
	n := len(masked)
	depth := 0
	// Track top-level statements/declarations at depth == 1.
	i := 0
	for i < n {
		ch := masked[i]
		if ch == '{' {
			depth++
			i++
			continue
		}
		if ch == '}' {
			depth--
			i++
			continue
		}
		if depth != 1 {
			i++
			continue
		}

		// Look for `func` or `var` keyword at depth == 1.
		if isWordAt(masked, i, "func") {
			declEnd, member, ok := parseTopLevelFuncMember(masked, i, baseOff, lineStarts)
			if ok {
				sc.members = append(sc.members, member)
			}
			if declEnd > i {
				i = declEnd
				continue
			}
		} else if isWordAt(masked, i, "var") {
			declEnd, member, ok := parseTopLevelVarMember(masked, i, baseOff, lineStarts)
			if ok {
				sc.members = append(sc.members, member)
				if member.isBody {
					mCopy := member
					sc.body = &mCopy
				}
			}
			if declEnd > i {
				i = declEnd
				continue
			}
		}
		i++
	}
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isWordAt(s string, idx int, word string) bool {
	end := idx + len(word)
	if end > len(s) || s[idx:end] != word {
		return false
	}
	if idx > 0 && (isIdentByte(s[idx-1]) || s[idx-1] == '.') {
		return false
	}
	if end < len(s) && isIdentByte(s[end]) {
		return false
	}
	return true
}

func hasViewBuilderPrefix(masked string, kwIdx int) bool {
	// Look backward up to the previous ';' or '}' or '\n' (allowing one previous attribute line).
	start := kwIdx - 120
	if start < 0 {
		start = 0
	}
	prefix := masked[start:kwIdx]
	if lastSemi := strings.LastIndexAny(prefix, ";{}"); lastSemi != -1 {
		prefix = prefix[lastSemi+1:]
	}
	return strings.Contains(prefix, "@ViewBuilder")
}

func parseTopLevelFuncMember(masked string, kwIdx, baseOff int, lineStarts []int) (nextIdx int, member swiftViewMember, isViewHelper bool) {
	// Find function name
	m := reSwiftFuncDecl.FindStringSubmatchIndex(masked[kwIdx:])
	if m == nil || m[0] != 0 {
		return kwIdx + 4, swiftViewMember{}, false
	}
	name := masked[kwIdx+m[2] : kwIdx+m[3]]
	// Find matching ')' of parameter list.
	openParen := kwIdx + m[1] - 1
	closeParen := findMatchingParen(masked, openParen)
	if closeParen == -1 {
		return kwIdx + 4, swiftViewMember{}, false
	}
	// Scan return clause until opening '{' (skipping balanced parens/brackets/angles).
	openBrace := -1
	paren, bracket, angle := 0, 0, 0
	for j := closeParen + 1; j < len(masked); j++ {
		switch masked[j] {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case ';', '}':
			if paren == 0 && bracket == 0 && angle == 0 {
				return j, swiftViewMember{}, false
			}
		case '{':
			if paren == 0 && bracket == 0 && angle == 0 {
				openBrace = j
			}
		}
		if openBrace != -1 {
			break
		}
	}
	if openBrace == -1 {
		return closeParen + 1, swiftViewMember{}, false
	}
	closeBrace := findMatchingBrace(masked, openBrace)
	if closeBrace == -1 {
		return openBrace + 1, swiftViewMember{}, false
	}
	retClause := masked[closeParen+1 : openBrace]
	hasSomeView := reSwiftSomeView.MatchString(retClause)
	hasVB := hasViewBuilderPrefix(masked, kwIdx)
	if !hasSomeView && !hasVB {
		return closeBrace + 1, swiftViewMember{}, false
	}
	startLine := offsetToLine(lineStarts, baseOff+kwIdx)
	endLine := offsetToLine(lineStarts, baseOff+closeBrace)
	return closeBrace + 1, swiftViewMember{
		name:      name,
		isBody:    false,
		startOff:  baseOff + kwIdx,
		endOff:    baseOff + closeBrace,
		startLine: startLine,
		endLine:   endLine,
		lineCount: endLine - startLine + 1,
		text:      masked[kwIdx : closeBrace+1],
	}, true
}

func parseTopLevelVarMember(masked string, kwIdx, baseOff int, lineStarts []int) (nextIdx int, member swiftViewMember, isViewHelper bool) {
	m := reSwiftVarDecl.FindStringSubmatchIndex(masked[kwIdx:])
	if m == nil || m[0] != 0 {
		return kwIdx + 3, swiftViewMember{}, false
	}
	name := masked[kwIdx+m[2] : kwIdx+m[3]]
	colonIdx := kwIdx + m[1] - 1

	// Scan type annotation until '{' or '=' or ';' or '\n' (when stored property without '{').
	openBrace := -1
	paren, bracket, angle := 0, 0, 0
	for j := colonIdx + 1; j < len(masked); j++ {
		ch := masked[j]
		switch ch {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '<':
			angle++
		case '>':
			if angle > 0 {
				angle--
			}
		case '=', ';', '\n', '}':
			if paren == 0 && bracket == 0 && angle == 0 {
				return j, swiftViewMember{}, false
			}
		case '{':
			if paren == 0 && bracket == 0 && angle == 0 {
				openBrace = j
			}
		}
		if openBrace != -1 {
			break
		}
	}
	if openBrace == -1 {
		return colonIdx + 1, swiftViewMember{}, false
	}
	closeBrace := findMatchingBrace(masked, openBrace)
	if closeBrace == -1 {
		return openBrace + 1, swiftViewMember{}, false
	}
	typeClause := strings.TrimSpace(masked[colonIdx+1 : openBrace])
	hasSomeView := reSwiftSomeView.MatchString(typeClause)
	hasVB := hasViewBuilderPrefix(masked, kwIdx)
	if !hasSomeView && !hasVB {
		return closeBrace + 1, swiftViewMember{}, false
	}
	startLine := offsetToLine(lineStarts, baseOff+kwIdx)
	endLine := offsetToLine(lineStarts, baseOff+closeBrace)
	return closeBrace + 1, swiftViewMember{
		name:      name,
		isBody:    name == "body" && hasSomeView,
		startOff:  baseOff + kwIdx,
		endOff:    baseOff + closeBrace,
		startLine: startLine,
		endLine:   endLine,
		lineCount: endLine - startLine + 1,
		text:      masked[kwIdx : closeBrace+1],
	}, true
}

// checkAppleViewBodyStackBudget checks each `struct ...: View` independently for body line
// count, combined `body` + `some View` helper line count, branch count, and heavy modifier
// count. Multiple small `private struct ...: View` types in the same file are evaluated
// independently so flattening into concrete child views never triggers false positives.
func checkAppleViewBodyStackBudget(rel, src string, ceilingOverrides map[string]appleViewStackBudget) []string {
	_, _, scopes := parseSwiftViewScopes(src)
	if len(scopes) == 0 {
		return nil
	}
	allowLines := buildAllowLines(src)
	var violations []string
	for _, sc := range scopes {
		if allowLines[sc.startLine] {
			continue
		}
		budget := defaultAppleViewStackBudget
		if ov, ok := ceilingOverrides[rel+"::"+sc.name]; ok {
			budget = ov
		}
		bodyLines := 0
		if sc.body != nil {
			bodyLines = sc.body.lineCount
		}
		totalViewLines := 0
		totalBranches := 0
		totalModifiers := 0
		for _, m := range sc.members {
			totalViewLines += m.lineCount
			for _, loc := range reSwiftViewBranch.FindAllStringIndex(m.text, -1) {
				if loc[0] > 0 && m.text[loc[0]-1] == '#' {
					continue
				}
				totalBranches++
			}
			totalModifiers += len(reSwiftHeavyModifier.FindAllStringIndex(m.text, -1))
		}

		var reasons []string
		if bodyLines > budget.maxBodyLines {
			reasons = append(reasons, fmt.Sprintf("body=%d lines (max %d)", bodyLines, budget.maxBodyLines))
		}
		if totalViewLines > budget.maxTotalViewLines {
			reasons = append(reasons, fmt.Sprintf("viewChain=%d lines across %d members (max %d)", totalViewLines, len(sc.members), budget.maxTotalViewLines))
		}
		if totalBranches > budget.maxViewBranches {
			reasons = append(reasons, fmt.Sprintf("branches=%d (max %d)", totalBranches, budget.maxViewBranches))
		}
		if totalModifiers > budget.maxViewModifiers {
			reasons = append(reasons, fmt.Sprintf("modifiers=%d (max %d)", totalModifiers, budget.maxViewModifiers))
		}
		if len(reasons) > 0 {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: View %s exceeds iOS 1MB stack budget (%s) — extract subtrees into concrete `private struct ...: View` child structs",
				rel, sc.startLine, sc.name, strings.Join(reasons, ", "),
			))
		}
	}
	return violations
}

// checkAppleSingleSheetPerView enforces at most 1 `.sheet(...)` per `struct ...: View`
// scope (guiding callers to unify multiple sheets into a single `enum ...SheetRoute: Identifiable`
// with `.sheet(item:)`).
func checkAppleSingleSheetPerView(rel, src string, maxSheetsOverrides map[string]int) []string {
	if !strings.Contains(src, ".sheet") {
		return nil
	}
	_, lineStarts, scopes := parseSwiftViewScopes(src)
	allowLines := buildAllowLines(src)
	var violations []string
	for _, sc := range scopes {
		if allowLines[sc.startLine] {
			continue
		}
		limit := defaultAppleMaxSheetsPerView
		if ov, ok := maxSheetsOverrides[rel+"::"+sc.name]; ok {
			limit = ov
		}
		var sheetLines []int
		for _, m := range sc.members {
			for _, loc := range reSwiftSheetMod.FindAllStringIndex(m.text, -1) {
				ln := offsetToLine(lineStarts, m.startOff+loc[0])
				if allowLines[ln] {
					continue
				}
				sheetLines = append(sheetLines, ln)
			}
		}
		if len(sheetLines) > limit {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: View %s attaches %d `.sheet(...)` modifiers (max %d, lines %v) — unify into a single `.sheet(item:)` backed by an Identifiable route enum",
				rel, sc.startLine, sc.name, len(sheetLines), limit, sheetLines,
			))
		}
	}
	return violations
}

type onChangeOccurrence struct {
	expr       string
	memberName string
	isBody     bool
	line       int
}

// extractOnChangeOccurrences extracts all `.onChange(of: <expr>...)` calls from a
// comment/string-stripped member slice using balanced-delimiter parsing so complex
// expressions with commas/closures (e.g. `list.last.map { Key(a: $0.a, b: $0.b) }`)
// and trailing `initial: true` arguments are parsed accurately.
func extractOnChangeOccurrences(m swiftViewMember, lineStarts []int, allowLines map[int]bool) []onChangeOccurrence {
	locs := reSwiftOnChangeStart.FindAllStringIndex(m.text, -1)
	if len(locs) == 0 {
		return nil
	}
	out := make([]onChangeOccurrence, 0, len(locs))
	for _, loc := range locs {
		ln := offsetToLine(lineStarts, m.startOff+loc[0])
		if allowLines[ln] {
			continue
		}
		exprStart := loc[1]
		paren, brace, bracket := 0, 0, 0
		exprEnd := -1
		for i := exprStart; i < len(m.text); i++ {
			switch m.text[i] {
			case '(':
				paren++
			case ')':
				if paren == 0 && brace == 0 && bracket == 0 {
					exprEnd = i
				} else if paren > 0 {
					paren--
				}
			case '{':
				brace++
			case '}':
				if brace > 0 {
					brace--
				}
			case '[':
				bracket++
			case ']':
				if bracket > 0 {
					bracket--
				}
			case ',':
				if paren == 0 && brace == 0 && bracket == 0 {
					exprEnd = i
				}
			}
			if exprEnd != -1 {
				break
			}
		}
		if exprEnd == -1 {
			continue
		}
		rawExpr := strings.TrimSpace(m.text[exprStart:exprEnd])
		normExpr := reSwiftWhitespaceRun.ReplaceAllString(rawExpr, " ")
		if normExpr == "" {
			continue
		}
		out = append(out, onChangeOccurrence{
			expr:       normExpr,
			memberName: m.name,
			isBody:     m.isBody,
			line:       ln,
		})
	}
	return out
}

// areHelpersMutuallyExclusive returns true when every reference to helperA and helperB
// inside the same enclosing view member appears in strictly separated `if`/`else` or
// `switch` `case`/`default` arms (so the two helpers cannot be mounted simultaneously).
func areHelpersMutuallyExclusive(sc swiftViewScope, helperA, helperB string) bool {
	if helperA == helperB || helperA == "body" || helperB == "body" {
		return false
	}
	reA := regexp.MustCompile(`\b` + regexp.QuoteMeta(helperA) + `\b`)
	reB := regexp.MustCompile(`\b` + regexp.QuoteMeta(helperB) + `\b`)

	foundCommonCaller := false
	for _, m := range sc.members {
		if m.name == helperA || m.name == helperB {
			continue
		}
		locsA := reA.FindAllStringIndex(m.text, -1)
		locsB := reB.FindAllStringIndex(m.text, -1)
		if len(locsA) == 0 || len(locsB) == 0 {
			continue
		}
		foundCommonCaller = true
		for _, a := range locsA {
			for _, b := range locsB {
				if !positionsSeparatedByExclusiveBranch(m.text, a[0], b[0]) {
					return false
				}
			}
		}
	}
	return foundCommonCaller
}

// positionsSeparatedByExclusiveBranch checks whether pos1 and pos2 inside text lie in
// different `if`/`else` branches or different `case`/`default` arms of a `switch`.
func positionsSeparatedByExclusiveBranch(text string, pos1, pos2 int) bool {
	lo, hi := pos1, pos2
	if lo > hi {
		lo, hi = hi, lo
	}
	// Find enclosing brace blocks for lo and hi.
	// Case 1: different `if ... { ... } else ... { ... }` sibling blocks.
	// Walk up from lo to find a `{ ... }` that does NOT contain hi and is followed by `else`.
	if separatedByElse(text, lo, hi) {
		return true
	}
	// Case 2: inside a `switch ... { ... }` block, separated by a `case` or `default` label
	// at the switch body's brace depth.
	if separatedBySwitchCase(text, lo, hi) {
		return true
	}
	return false
}

func separatedByElse(text string, lo, hi int) bool {
	// Collect all brace pairs containing lo but not hi.
	depth := 0
	var stack []int
	for i := 0; i < len(text); i++ {
		if text[i] == '{' {
			stack = append(stack, i)
			depth++
		} else if text[i] == '}' {
			if len(stack) > 0 {
				open := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				depth--
				if open < lo && lo < i && i < hi {
					// Check if `else` immediately follows '}' (skipping whitespace).
					j := i + 1
					for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n' || text[j] == '\r') {
						j++
					}
					if isWordAt(text, j, "else") {
						// Verify hi lies inside the subsequent else / else-if chain.
						chainEnd := elseChainEnd(text, j)
						if chainEnd != -1 && hi < chainEnd {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func elseChainEnd(text string, elseIdx int) int {
	cur := elseIdx
	for cur < len(text) {
		if !isWordAt(text, cur, "else") {
			break
		}
		// Advance to the next '{' of this else / else-if arm.
		j := cur + 4
		open := -1
		for j < len(text) {
			if text[j] == '{' {
				open = j
				break
			}
			if text[j] == '}' {
				return -1
			}
			j++
		}
		if open == -1 {
			return -1
		}
		closeIdx := findMatchingBrace(text, open)
		if closeIdx == -1 {
			return -1
		}
		// Check if chained with another `else`.
		k := closeIdx + 1
		for k < len(text) && (text[k] == ' ' || text[k] == '\t' || text[k] == '\n' || text[k] == '\r') {
			k++
		}
		if isWordAt(text, k, "else") {
			cur = k
			continue
		}
		return closeIdx
	}
	return -1
}

func separatedBySwitchCase(text string, lo, hi int) bool {
	// Find innermost `switch ... { ... }` enclosing both lo and hi.
	reSwitch := regexp.MustCompile(`\bswitch\b`)
	switchLocs := reSwitch.FindAllStringIndex(text, -1)
	bestOpen, bestClose := -1, -1
	for _, sl := range switchLocs {
		if sl[0] >= lo {
			break
		}
		// Find opening '{' of switch.
		open := -1
		for j := sl[1]; j < len(text); j++ {
			if text[j] == '{' {
				open = j
				break
			}
			if text[j] == '}' || text[j] == ';' {
				break
			}
		}
		if open == -1 || open >= lo {
			continue
		}
		closeIdx := findMatchingBrace(text, open)
		if closeIdx > hi {
			if open > bestOpen {
				bestOpen = open
				bestClose = closeIdx
			}
		}
	}
	if bestOpen == -1 {
		return false
	}
	// Check whether a `case` or `default` keyword appears at depth == 1 inside [bestOpen, bestClose]
	// between lo and hi.
	depth := 0
	for i := bestOpen; i <= bestClose; i++ {
		if text[i] == '{' {
			depth++
			continue
		}
		if text[i] == '}' {
			depth--
			continue
		}
		if depth == 1 && i > lo && i < hi {
			if isWordAt(text, i, "case") || isWordAt(text, i, "default") {
				return true
			}
		}
	}
	return false
}

// checkAppleNoDuplicateLifecycleObservers detects duplicate `.onDisappear` modifiers and
// duplicate `.onChange(of: <expr>)` observers within the same `struct ...: View` scope.
func checkAppleNoDuplicateLifecycleObservers(rel, src string) []string {
	if !strings.Contains(src, ".onDisappear") && !strings.Contains(src, ".onChange") {
		return nil
	}
	_, lineStarts, scopes := parseSwiftViewScopes(src)
	allowLines := buildAllowLines(src)
	var violations []string

	for _, sc := range scopes {
		if allowLines[sc.startLine] {
			continue
		}

		// 1. Duplicate `.onDisappear` within the same View struct.
		var disappearLines []int
		for _, m := range sc.members {
			for _, loc := range reSwiftOnDisappearMod.FindAllStringIndex(m.text, -1) {
				ln := offsetToLine(lineStarts, m.startOff+loc[0])
				if allowLines[ln] {
					continue
				}
				disappearLines = append(disappearLines, ln)
			}
		}
		if len(disappearLines) > defaultAppleMaxOnDisappearPerView {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: View %s attaches %d `.onDisappear` modifiers (max %d, lines %v) — consolidate teardown into a single `.onDisappear` or a dedicated child View/ViewModifier",
				rel, sc.startLine, sc.name, len(disappearLines), defaultAppleMaxOnDisappearPerView, disappearLines,
			))
		}

		// 2. Duplicate `.onChange(of: <expr>)` within the same View struct.
		byExpr := make(map[string][]onChangeOccurrence)
		var exprOrder []string
		for _, m := range sc.members {
			for _, occ := range extractOnChangeOccurrences(m, lineStarts, allowLines) {
				if _, seen := byExpr[occ.expr]; !seen {
					exprOrder = append(exprOrder, occ.expr)
				}
				byExpr[occ.expr] = append(byExpr[occ.expr], occ)
			}
		}
		for _, expr := range exprOrder {
			occs := byExpr[expr]
			if len(occs) < 2 {
				continue
			}
			// Check if any pair of occurrences can be active simultaneously:
			// - same member (including body), OR
			// - one in body + one in a helper, OR
			// - two helpers that are NOT mutually exclusive in their caller.
			conflict := false
			for i := 0; i < len(occs) && !conflict; i++ {
				for j := i + 1; j < len(occs); j++ {
					a, b := occs[i], occs[j]
					if a.memberName == b.memberName || a.isBody || b.isBody {
						conflict = true
						break
					}
					if !areHelpersMutuallyExclusive(sc, a.memberName, b.memberName) {
						conflict = true
						break
					}
				}
			}
			if conflict {
				lines := make([]int, 0, len(occs))
				for _, o := range occs {
					lines = append(lines, o.line)
				}
				violations = append(violations, fmt.Sprintf(
					"%s:%d: View %s duplicates `.onChange(of: %s)` %d times (lines %v) — merge into a single observer to avoid stacked modifier frames and double-firing",
					rel, sc.startLine, sc.name, expr, len(occs), lines,
				))
			}
		}
	}
	return violations
}

// checkAppleNoViewBuilderContextMenuExpansion prevents large `@ViewBuilder` context-menu
// modifier extensions (such as `hubMessageBubbleContextMenu`) from expanding huge generic
// `TupleView` trees inline at every call site, requiring a `ViewModifier` boundary instead,
// and bounds repeated context-menu attachments inside any single `View` struct.
func checkAppleNoViewBuilderContextMenuExpansion(rel, src string) []string {
	if !strings.Contains(src, "contextMenu") && !strings.Contains(src, "hubMessageBubbleContextMenu") {
		return nil
	}
	clean, lineStarts, scopes := parseSwiftViewScopes(src)
	allowLines := buildAllowLines(src)
	var violations []string

	// 1. Check `extension View` blocks for `@ViewBuilder` / inline `.contextMenu` expansion.
	for _, loc := range reSwiftExtViewHeader.FindAllStringIndex(clean, -1) {
		openBrace := -1
		for j := loc[1]; j < len(clean); j++ {
			if clean[j] == '{' {
				openBrace = j
				break
			}
			if clean[j] == '}' || clean[j] == ';' {
				break
			}
		}
		if openBrace == -1 {
			continue
		}
		closeBrace := findMatchingBrace(clean, openBrace)
		if closeBrace == -1 {
			continue
		}
		extBody := clean[openBrace : closeBrace+1]
		// Scan top-level funcs inside `extension View`.
		depth := 0
		for i := 0; i < len(extBody); i++ {
			if extBody[i] == '{' {
				depth++
				continue
			}
			if extBody[i] == '}' {
				depth--
				continue
			}
			if depth != 1 || !isWordAt(extBody, i, "func") {
				continue
			}
			nextIdx, member, ok := parseTopLevelFuncMember(extBody, i, openBrace, lineStarts)
			if ok {
				if allowLines[member.startLine] {
					i = nextIdx - 1
					continue
				}
				hasVB := hasViewBuilderPrefix(extBody, i)
				hasInlineCtx := reSwiftContextMenuMod.MatchString(member.text)
				delegatesToModifier := strings.Contains(member.text, "modifier(") || strings.Contains(member.text, "ModifiedContent")
				if member.name == "hubMessageBubbleContextMenu" {
					if hasVB || (hasInlineCtx && !delegatesToModifier) {
						violations = append(violations, fmt.Sprintf(
							"%s:%d: extension View.%s must be encapsulated via a `ViewModifier` (`modifier(...)`) instead of `@ViewBuilder` inline `.contextMenu` expansion",
							rel, member.startLine, member.name,
						))
					}
				} else if hasVB && hasInlineCtx && !delegatesToModifier {
					violations = append(violations, fmt.Sprintf(
						"%s:%d: extension View.%s uses `@ViewBuilder` with inline `.contextMenu` (encapsulate in a `ViewModifier` to prevent call-site generic type explosion)",
						rel, member.startLine, member.name,
					))
				}
			}
			if nextIdx > i {
				i = nextIdx - 1
			}
		}
	}

	// 2. Check per-`struct ...: View` call counts for `.hubMessageBubbleContextMenu(...)`
	// and inline `.contextMenu { ... }` blocks.
	for _, sc := range scopes {
		if allowLines[sc.startLine] {
			continue
		}
		var bubbleCtxLines []int
		var inlineCtxLines []int
		for _, m := range sc.members {
			for _, loc := range reSwiftBubbleCtxCall.FindAllStringIndex(m.text, -1) {
				ln := offsetToLine(lineStarts, m.startOff+loc[0])
				if !allowLines[ln] {
					bubbleCtxLines = append(bubbleCtxLines, ln)
				}
			}
			for _, loc := range reSwiftContextMenuMod.FindAllStringIndex(m.text, -1) {
				ln := offsetToLine(lineStarts, m.startOff+loc[0])
				if !allowLines[ln] {
					inlineCtxLines = append(inlineCtxLines, ln)
				}
			}
		}
		if len(bubbleCtxLines) > defaultAppleMaxBubbleContextMenuPerView {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: View %s invokes `.hubMessageBubbleContextMenu(...)` %d times (max %d, lines %v) — split role/bubble subtrees into concrete child View structs",
				rel, sc.startLine, sc.name, len(bubbleCtxLines), defaultAppleMaxBubbleContextMenuPerView, bubbleCtxLines,
			))
		}
		if len(inlineCtxLines) > defaultAppleMaxInlineContextMenusPerView {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: View %s expands %d inline `.contextMenu` blocks (max %d, lines %v) — encapsulate in a `ViewModifier` or concrete child View structs",
				rel, sc.startLine, sc.name, len(inlineCtxLines), defaultAppleMaxInlineContextMenusPerView, inlineCtxLines,
			))
		}
	}
	return violations
}

func TestAppleViewBodyStackBudgetGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	if len(files) == 0 {
		t.Fatal("expected Apple Swift files under apps/apple/Pebble")
	}
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleViewBodyStackBudget(filepath.ToSlash(rel), string(raw), legacyNonChatViewStackCeilings)...)
	}
	if len(violations) > 0 {
		t.Fatalf("found Apple View structs exceeding iOS 1 MB stack budget:\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleSingleSheetPerViewGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleSingleSheetPerView(filepath.ToSlash(rel), string(raw), legacyNonChatSheetCeilings)...)
	}
	if len(violations) > 0 {
		t.Fatalf("found Apple View structs with multiple sibling `.sheet(...)` modifiers (unify into a single enum route `.sheet(item:)`):\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleNoDuplicateLifecycleObserversGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleNoDuplicateLifecycleObservers(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found duplicate `.onChange(of:)` or `.onDisappear` lifecycle modifiers in Apple View structs:\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleNoViewBuilderContextMenuExpansionGuard(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	files := walkSourceFiles(t, root, "apps/apple/Pebble", ".swift")
	var violations []string
	for _, abs := range files {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := readFileCached(abs)
		if err != nil {
			t.Fatal(err)
		}
		violations = append(violations, checkAppleNoViewBuilderContextMenuExpansion(filepath.ToSlash(rel), string(raw))...)
	}
	if len(violations) > 0 {
		t.Fatalf("found `@ViewBuilder` contextMenu inline expansion or excessive contextMenu fanout in Apple views:\n%s", strings.Join(violations, "\n"))
	}
}

func TestAppleViewStackAndSheetGuardMatchers(t *testing.T) {
	t.Parallel()

	t.Run("monolithic_body_caught_vs_same_file_concrete_child_structs_allowed", func(t *testing.T) {
		var mono strings.Builder
		mono.WriteString("import SwiftUI\nstruct GiantBubble: View {\n    var body: some View {\n        VStack {\n")
		for i := 0; i < 270; i++ {
			mono.WriteString("            Text(\"line\")\n")
		}
		mono.WriteString("        }\n    }\n}\n")
		if got := checkAppleViewBodyStackBudget("apps/apple/Pebble/Chat/MessageBubble.swift", mono.String(), nil); len(got) != 1 {
			t.Fatalf("expected 1 stack budget violation for monolithic body, got %v", got)
		}

		// Flattened: 6 concrete `private struct ...: View` types in the SAME file (>600 total file lines),
		// each small and well within budget.
		var flat strings.Builder
		flat.WriteString("import SwiftUI\nstruct MessageBubble: View {\n    var body: some View {\n        VStack { Child0(); Child1(); Child2(); Child3(); Child4() }\n    }\n}\n")
		for c := 0; c < 5; c++ {
			fmt.Fprintf(&flat, "private struct Child%d: View {\n    var body: some View {\n        VStack {\n", c)
			for i := 0; i < 120; i++ {
				flat.WriteString("            Text(\"ok\")\n")
			}
			flat.WriteString("        }\n    }\n}\n")
		}
		if got := checkAppleViewBodyStackBudget("apps/apple/Pebble/Chat/MessageBubble.swift", flat.String(), nil); len(got) != 0 {
			t.Fatalf("expected flattened multi-struct file to pass with 0 violations, got %v", got)
		}
	})

	t.Run("inline_viewbuilder_helper_chain_and_same_file_extension_caught", func(t *testing.T) {
		var bloated strings.Builder
		bloated.WriteString("import SwiftUI\nstruct BloatedChat: View {\n    var body: some View { VStack { partA; partB } }\n")
		bloated.WriteString("    @ViewBuilder private var partA: some View {\n        VStack {\n")
		for i := 0; i < 220; i++ {
			bloated.WriteString("            Text(\"a\")\n")
		}
		bloated.WriteString("        }\n    }\n}\n")
		bloated.WriteString("private extension BloatedChat {\n    @ViewBuilder var partB: some View {\n        VStack {\n")
		for i := 0; i < 220; i++ {
			bloated.WriteString("            Text(\"b\")\n")
		}
		bloated.WriteString("        }\n    }\n}\n")
		got := checkAppleViewBodyStackBudget("apps/apple/Pebble/ChatView.swift", bloated.String(), nil)
		if len(got) != 1 || !strings.Contains(got[0], "viewChain=") {
			t.Fatalf("expected viewChain violation spanning struct + same-file extension, got %v", got)
		}
	})

	t.Run("branch_and_modifier_complexity_caught_and_nested_non_view_ignored", func(t *testing.T) {
		var branchy strings.Builder
		branchy.WriteString("import SwiftUI\nstruct BranchyView: View {\n    private struct Key: Equatable { let id: Int }\n    var body: some View {\n        VStack {\n")
		for i := 0; i < 70; i++ {
			branchy.WriteString("            if cond { Text(\"x\") }\n")
		}
		branchy.WriteString("        }\n    }\n}\n")
		got := checkAppleViewBodyStackBudget("apps/apple/Pebble/ChatView.swift", branchy.String(), nil)
		if len(got) != 1 || !strings.Contains(got[0], "branches=") {
			t.Fatalf("expected branches violation, got %v", got)
		}
	})

	t.Run("multiple_sheets_caught_vs_single_enum_route_and_sibling_structs_allowed", func(t *testing.T) {
		multiSheet := `
import SwiftUI
struct ChatView: View {
    @State private var a: Item?
    @State private var b: Item?
    var body: some View {
        Text("hi")
            .sheet(item: $a) { _ in Text("a") }
            .sheet(item: $b) { _ in Text("b") }
    }
}
`
		if got := checkAppleSingleSheetPerView("apps/apple/Pebble/ChatView.swift", multiSheet, nil); len(got) != 1 {
			t.Fatalf("expected 1 multi-sheet violation, got %v", got)
		}

		unified := `
import SwiftUI
private enum ChatSheetRoute: Identifiable {
    case preview(String)
    case forward(String)
    var id: String { "" }
}
struct ChatView: View {
    @State private var sheetRoute: ChatSheetRoute?
    var body: some View {
        Text("hi")
            .sheet(item: $sheetRoute) { route in
                switch route {
                case .preview: Text("p")
                case .forward: Text("f")
                }
            }
    }
}
private struct ComposerSheetHost: View {
    @State private var open = false
    var body: some View {
        Text("c")
            .sheet(isPresented: $open) { Text("w") }
    }
}
`
		if got := checkAppleSingleSheetPerView("apps/apple/Pebble/ChatView.swift", unified, nil); len(got) != 0 {
			t.Fatalf("expected unified single .sheet(item:) + sibling struct with 1 .sheet to pass, got %v", got)
		}
	})

	t.Run("duplicate_onChange_and_onDisappear_caught_with_branch_and_struct_precision", func(t *testing.T) {
		bad := `
import SwiftUI
struct ChatView: View {
    @State private var botId = ""
    @State private var jump: Int?
    var body: some View {
        content
            .onChange(of: botId) { _, _ in }
            .onChange(of: router.pendingChatJump, initial: true) { _, _ in }
            .onDisappear { cleanupA() }
            .onDisappear { cleanupB() }
    }
    private var content: some View {
        Text("x")
            .onChange(of: botId) { _, _ in }
            .onChange(of: router.pendingChatJump) { _, _ in }
    }
}
`
		got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", bad)
		if len(got) != 3 {
			t.Fatalf("expected 3 violations (onDisappear + botId + router.pendingChatJump), got %d: %v", len(got), got)
		}

		// Two unconditional helpers observing the same complex expression must also be caught.
		uncondHelpers := `
import SwiftUI
struct UncondDup: View {
    var body: some View {
        applyB(to: applyA(to: Text("x")))
    }
    private func applyA<V: View>(to v: V) -> some View {
        v.onChange(of: list.last.map { Key(id: $0.id, len: $0.count) }) { _, _ in }
    }
    private func applyB<V: View>(to v: V) -> some View {
        v.onChange(of: list.last.map { Key(id: $0.id, len: $0.count) }) { _, _ in }
    }
}
`
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", uncondHelpers); len(got) != 1 {
			t.Fatalf("expected 1 duplicate onChange across chained helpers, got %v", got)
		}

		// Mutually exclusive if/else & switch helpers, plus separate sibling View structs in the same file, must pass.
		clean := `
import SwiftUI
struct CleanParent: View {
    @State private var mode = 0
    @State private var val = ""
    var body: some View {
        VStack {
            if mode == 0 {
                singleRow
            } else {
                multiRow
            }
            CleanChild()
        }
        .onChange(of: mode) { _, _ in }
        .onDisappear { cleanupParent() }
    }
    private var singleRow: some View {
        TextField("", text: $val).onChange(of: val) { _, _ in }
    }
    private var multiRow: some View {
        TextEditor(text: $val).onChange(of: val) { _, _ in }
    }
}
private struct CleanChild: View {
    @State private var mode = 0
    var body: some View {
        Text("child")
            .onChange(of: mode) { _, _ in }
            .onDisappear { cleanupChild() }
    }
}
`
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/Chat/ChatComposerView.swift", clean); len(got) != 0 {
			t.Fatalf("expected mutually exclusive helpers and sibling View structs to pass, got %v", got)
		}
		// `.onDisappear { handlers.onDisappear() }` invokes a closure property named `onDisappear`
		// inside a single `.onDisappear` modifier and must not false-positive as 2 modifiers,
		// whereas `.onDisappear(perform:)` + `.onDisappear { }` must still be caught.
		closureForward := `
import SwiftUI
struct ObserverHost: View {
    let handlers: Handlers
    var body: some View {
        Color.clear
            .onDisappear { handlers.onDisappear() }
    }
}
`
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", closureForward); len(got) != 0 {
			t.Fatalf("expected single .onDisappear forwarding to handlers.onDisappear() to pass, got %v", got)
		}
		dupPerform := `
import SwiftUI
struct DupPerformHost: View {
    var body: some View {
        Color.clear
            .onDisappear(perform: cleanupA)
            .onDisappear { cleanupB() }
    }
}
`
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", dupPerform); len(got) != 1 {
			t.Fatalf("expected .onDisappear(perform:) + .onDisappear { } to be caught, got %v", got)
		}
	})

	t.Run("viewbuilder_contextMenu_caught_vs_ViewModifier_allowed", func(t *testing.T) {
		badExt := `
import SwiftUI
extension View {
    @ViewBuilder func hubMessageBubbleContextMenu(onCopy: (() -> Void)?) -> some View {
        if let onCopy {
            self.contextMenu {
                Button("Copy") { onCopy() }
            }
        } else { self }
    }
}
`
		if got := checkAppleNoViewBuilderContextMenuExpansion("apps/apple/Pebble/PlatformMarkdownSelection.swift", badExt); len(got) != 1 {
			t.Fatalf("expected 1 violation for @ViewBuilder hubMessageBubbleContextMenu, got %v", got)
		}

		goodMod := `
import SwiftUI
private struct HubMessageBubbleContextMenuModifier: ViewModifier {
    let onCopy: (() -> Void)?
    func body(content: Content) -> some View {
        if let onCopy {
            content.contextMenu {
                Button("Copy") { onCopy() }
            }
        } else { content }
    }
}
extension View {
    func hubMessageBubbleContextMenu(onCopy: (() -> Void)?) -> some View {
        modifier(HubMessageBubbleContextMenuModifier(onCopy: onCopy))
    }
}
`
		if got := checkAppleNoViewBuilderContextMenuExpansion("apps/apple/Pebble/PlatformMarkdownSelection.swift", goodMod); len(got) != 0 {
			t.Fatalf("expected ViewModifier-backed hubMessageBubbleContextMenu to pass, got %v", got)
		}

		// Excessive call fanout in one View struct caught; split across child structs passes.
		badCalls := `
import SwiftUI
struct GiantBubble: View {
    var body: some View {
        VStack {
            Text("1").hubMessageBubbleContextMenu(onCopy: nil)
            Text("2").hubMessageBubbleContextMenu(onCopy: nil)
            Text("3").hubMessageBubbleContextMenu(onCopy: nil)
            Text("4").hubMessageBubbleContextMenu(onCopy: nil)
            Text("5").hubMessageBubbleContextMenu(onCopy: nil)
        }
    }
}
`
		if got := checkAppleNoViewBuilderContextMenuExpansion("apps/apple/Pebble/Chat/MessageBubble.swift", badCalls); len(got) != 1 {
			t.Fatalf("expected 1 violation for 5 .hubMessageBubbleContextMenu calls in one View, got %v", got)
		}

		splitCalls := `
import SwiftUI
private struct UserBubble: View {
    var body: some View {
        VStack {
            Text("img").hubMessageBubbleContextMenu(onCopy: nil)
            Text("body").hubMessageBubbleContextMenu(onCopy: nil)
        }
    }
}
private struct AssistantBubble: View {
    var body: some View {
        VStack {
            Text("body").hubMessageBubbleContextMenu(onCopy: nil)
            Text("img").hubMessageBubbleContextMenu(onCopy: nil)
        }
    }
}
`
		if got := checkAppleNoViewBuilderContextMenuExpansion("apps/apple/Pebble/Chat/MessageBubble.swift", splitCalls); len(got) != 0 {
			t.Fatalf("expected split child structs calling hubMessageBubbleContextMenu to pass, got %v", got)
		}
	})

	t.Run("comments_strings_and_allow_annotations_do_not_false_positive", func(t *testing.T) {
		tricky := `
import SwiftUI
struct SafeView: View {
    // .sheet(isPresented: $fake) { Text("{") }
    /* nested /* .onDisappear {} .onDisappear {} */ comment */
    var body: some View {
        let s = ".sheet(item: $x) { .onChange(of: a) {} .onChange(of: a) {} }"
        Text(s)
            .sheet(isPresented: $open) { Text("real") }
            .onDisappear { realCleanup() }
    }
}
`
		if got := checkAppleSingleSheetPerView("apps/apple/Pebble/ChatView.swift", tricky, nil); len(got) != 0 {
			t.Fatalf("expected comments/strings not to trigger sheet guard, got %v", got)
		}
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", tricky); len(got) != 0 {
			t.Fatalf("expected comments/strings not to trigger lifecycle guard, got %v", got)
		}

		// Nested View struct inside an outer View struct must be scoped independently (no double counting).
		nested := `
import SwiftUI
struct OuterView: View {
    private struct InnerView: View {
        @State private var innerSheet = false
        var body: some View {
            Text("inner")
                .sheet(isPresented: $innerSheet) { Text("i") }
                .onDisappear { innerCleanup() }
        }
    }
    @State private var outerSheet = false
    var body: some View {
        InnerView()
            .sheet(isPresented: $outerSheet) { Text("o") }
            .onDisappear { outerCleanup() }
    }
}
`
		if got := checkAppleSingleSheetPerView("apps/apple/Pebble/ChatView.swift", nested, nil); len(got) != 0 {
			t.Fatalf("expected nested View structs to be scoped independently for .sheet, got %v", got)
		}
		if got := checkAppleNoDuplicateLifecycleObservers("apps/apple/Pebble/ChatView.swift", nested); len(got) != 0 {
			t.Fatalf("expected nested View structs to be scoped independently for .onDisappear, got %v", got)
		}
	})
}
