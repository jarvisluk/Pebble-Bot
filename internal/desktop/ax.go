package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type AXAppInfo struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundleId,omitempty"`
	Active   bool   `json:"active,omitempty"`
}
type AXWindowInfo struct {
	ID       string  `json:"id"`
	WindowID uint32  `json:"windowId"`
	PID      int     `json:"pid"`
	App      string  `json:"app"`
	Title    string  `json:"title,omitempty"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	Focused  bool    `json:"focused,omitempty"`
}
type AXNode struct {
	Path        []int     `json:"path"`
	Role        string    `json:"role"`
	Subrole     string    `json:"subrole,omitempty"`
	Title       string    `json:"title,omitempty"`
	Description string    `json:"description,omitempty"`
	Value       string    `json:"value,omitempty"`
	Enabled     bool      `json:"enabled"`
	Focused     bool      `json:"focused,omitempty"`
	Actions     []string  `json:"actions,omitempty"`
	X           float64   `json:"x,omitempty"`
	Y           float64   `json:"y,omitempty"`
	Width       float64   `json:"width,omitempty"`
	Height      float64   `json:"height,omitempty"`
	Children    []*AXNode `json:"children,omitempty"`
}
type AXRefEntry struct {
	Ref      string  `json:"ref"`
	PID      int     `json:"pid"`
	App      string  `json:"app,omitempty"`
	WindowID uint32  `json:"windowId,omitempty"`
	Path     []int   `json:"path"`
	Role     string  `json:"role"`
	Name     string  `json:"name,omitempty"`
	Value    string  `json:"value,omitempty"`
	X        float64 `json:"x,omitempty"`
	Y        float64 `json:"y,omitempty"`
	Width    float64 `json:"width,omitempty"`
	Height   float64 `json:"height,omitempty"`
}
type AXSnapshotOptions struct {
	App                      string
	PID                      int
	WindowID                 uint32
	InteractiveOnly, Compact bool
	MaxDepth, MaxNodes       int
	StateDir                 string
}
type AXSnapshotResult struct {
	Session  string                `json:"session"`
	App      string                `json:"app"`
	PID      int                   `json:"pid"`
	WindowID uint32                `json:"windowId,omitempty"`
	Tree     string                `json:"tree"`
	RefCount int                   `json:"refCount"`
	Refs     map[string]AXRefEntry `json:"refs"`
}
type AXState struct {
	Session   string                `json:"session"`
	App       string                `json:"app,omitempty"`
	PID       int                   `json:"pid,omitempty"`
	WindowID  uint32                `json:"windowId,omitempty"`
	Refs      map[string]AXRefEntry `json:"refs,omitempty"`
	UpdatedAt int64                 `json:"updatedAt"`
}
type AXScreenshotResult struct {
	Path     string `json:"path"`
	Bytes    int    `json:"bytes"`
	WindowID uint32 `json:"windowId,omitempty"`
	App      string `json:"app,omitempty"`
}

const axIndentSpaces = "            " // 6 levels * 2 spaces

var axRefTable [257]string

func init() {
	for i := 1; i < len(axRefTable); i++ {
		axRefTable[i] = "@e" + strconv.Itoa(i)
	}
}

func isSafeAXSessionByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

func sanitizeAXSession(s string) string {
	firstBad := -1
	for i := 0; i < len(s); i++ {
		if !isSafeAXSessionByte(s[i]) {
			firstBad = i
			break
		}
	}
	if firstBad < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:firstBad])
	inBad := true
	b.WriteByte('_')
	for i := firstBad + 1; i < len(s); i++ {
		if isSafeAXSessionByte(s[i]) {
			inBad = false
			b.WriteByte(s[i])
		} else if !inBad {
			inBad = true
			b.WriteByte('_')
		}
	}
	return b.String()
}

func resolveAXSession(session string) string {
	s := strings.TrimSpace(session)
	if s == "" {
		s = strings.TrimSpace(os.Getenv("PEBBLE_GUI_SESSION"))
	}
	s = cmp.Or(s, "default")
	return s
}
func axStateDir(override string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	if env := strings.TrimSpace(os.Getenv("PEBBLE_GUI_STATE_DIR")); env != "" {
		return env
	}
	return filepath.Join(os.TempDir(), "pebble-gui", "sessions")
}
func axStatePath(stateDir, session string) string {
	safe := sanitizeAXSession(resolveAXSession(session))
	safe = cmp.Or(safe, "default")
	return filepath.Join(axStateDir(stateDir), safe+".json")
}
func LoadAXState(stateDir, session string) (*AXState, error) {
	raw, err := os.ReadFile(axStatePath(stateDir, session))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var st AXState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, nil
	}
	return &st, nil
}
func SaveAXState(stateDir string, st *AXState) error {
	if st == nil {
		return nil
	}
	dir := axStateDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st.UpdatedAt = time.Now().UnixMilli()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	target := axStatePath(stateDir, st.Session)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

var interactiveNativeAXRoles = map[string]bool{"axbutton": true, "axlink": true, "axtextfield": true, "axtextarea": true, "axsearchfield": true, "axcheckbox": true, "axradiobutton": true, "axpopupbutton": true, "axcombobox": true, "axmenuitem": true, "axmenubutton": true, "axmenubaritem": true, "axtab": true, "axslider": true, "axincrementor": true, "axswitch": true, "axdisclosuretriangle": true, "axrow": true, "axcell": true, "axsegmentedcontrol": true, "button": true, "link": true, "textfield": true, "checkbox": true, "menuitem": true, "tab": true}
var structuralNativeAXRoles = map[string]bool{"axwindow": true, "axsheet": true, "axdialog": true, "axtoolbar": true, "axtabgroup": true, "axstatictext": true, "axheading": true, "axwebarea": true}

func asciiLowerAX(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func isInteractiveAXRoleTrimmed(roleTrim string) bool {
	if len(roleTrim) == 0 || len(roleTrim) > 32 {
		return interactiveNativeAXRoles[asciiLowerAX(roleTrim)]
	}
	var buf [32]byte
	for i := 0; i < len(roleTrim); i++ {
		c := roleTrim[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return interactiveNativeAXRoles[string(buf[:len(roleTrim)])]
}

func isStructuralAXRoleTrimmed(roleTrim string) bool {
	if len(roleTrim) == 0 || len(roleTrim) > 32 {
		return structuralNativeAXRoles[asciiLowerAX(roleTrim)]
	}
	var buf [32]byte
	for i := 0; i < len(roleTrim); i++ {
		c := roleTrim[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return structuralNativeAXRoles[string(buf[:len(roleTrim)])]
}

func isInteractiveAXNodeTrimmed(n *AXNode, roleTrim string) bool {
	if n == nil {
		return false
	}
	if isInteractiveAXRoleTrimmed(roleTrim) {
		return true
	}
	for _, act := range n.Actions {
		if act == "AXPress" || act == "AXConfirm" || act == "AXShowMenu" {
			return true
		}
	}
	return false
}

func isInteractiveAXNode(n *AXNode) bool {
	if n == nil {
		return false
	}
	return isInteractiveAXNodeTrimmed(n, strings.TrimSpace(n.Role))
}
func axNodeLabel(n *AXNode) string {
	if n == nil {
		return ""
	}
	if s := strings.TrimSpace(n.Title); s != "" {
		return s
	}
	if s := strings.TrimSpace(n.Description); s != "" {
		return s
	}
	return ""
}
func shortAXRole(role string) string {
	r := strings.TrimSpace(role)
	if strings.HasPrefix(r, "AX") && len(r) > 2 {
		return r[2:]
	}
	return r
}
func truncateAXText(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen || utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	cut := 0
	for count := 0; count < maxLen-1 && cut < len(s); count++ {
		_, sz := utf8.DecodeRuneInString(s[cut:])
		cut += sz
	}
	return s[:cut] + "…"
}
func FormatAXTree(root *AXNode, app string, pid int, windowID uint32, opts AXSnapshotOptions) (string, map[string]AXRefEntry) {
	maxNodes := opts.MaxNodes
	zzSet(maxNodes <= 0, &maxNodes, 250)
	var b strings.Builder
	b.Grow(len(app) + 64 + min(maxNodes, 64)*48)
	b.WriteString("App: ")
	b.WriteString(app)
	b.WriteString(" (pid=")
	var scratch [256]byte
	b.Write(strconv.AppendInt(scratch[:0], int64(pid), 10))
	if windowID > 0 {
		b.WriteString(", windowId=")
		b.Write(strconv.AppendUint(scratch[:0], uint64(windowID), 10))
	}
	b.WriteByte(')')
	refs := make(map[string]AXRefEntry, min(maxNodes, 64))
	if root == nil {
		return b.String(), refs
	}
	refSeq, emitted := 0, 0
	var walk func(n *AXNode, depth int)
	walk = func(n *AXNode, depth int) {
		if n == nil || emitted >= maxNodes {
			return
		}
		roleTrim := strings.TrimSpace(n.Role)
		label, val := axNodeLabel(n), strings.TrimSpace(n.Value)
		interactive := isInteractiveAXNodeTrimmed(n, roleTrim)
		structural, nextDepth := !interactive && !opts.InteractiveOnly && (label != "" || val != "") && isStructuralAXRoleTrimmed(roleTrim), depth
		if interactive {
			refSeq++
			var ref string
			if refSeq < len(axRefTable) {
				ref = axRefTable[refSeq]
			} else {
				refBuf := append(scratch[:0], '@', 'e')
				refBuf = strconv.AppendInt(refBuf, int64(refSeq), 10)
				ref = string(refBuf)
			}
			var pathCopy []int
			if len(n.Path) > 0 {
				pathCopy = make([]int, len(n.Path))
				copy(pathCopy, n.Path)
			}
			refs[ref] = AXRefEntry{Ref: ref, PID: pid, App: app, WindowID: windowID, Path: pathCopy, Role: n.Role, Name: label, Value: val, X: n.X, Y: n.Y, Width: n.Width, Height: n.Height}
			b.WriteByte('\n')
			if !opts.Compact && depth > 0 {
				b.WriteString(axIndentSpaces[:min(depth, 6)*2])
			}
			b.WriteString(ref)
			b.WriteString(" [")
			if strings.HasPrefix(roleTrim, "AX") && len(roleTrim) > 2 {
				b.WriteString(roleTrim[2:])
			} else {
				b.WriteString(roleTrim)
			}
			b.WriteByte(']')
			if label != "" {
				b.WriteByte(' ')
				b.Write(strconv.AppendQuote(scratch[:0], truncateAXText(label, 100)))
			}
			if val != "" && val != label {
				b.WriteString(" value=")
				b.Write(strconv.AppendQuote(scratch[:0], truncateAXText(val, 80)))
			}
			if !n.Enabled {
				b.WriteString(" (disabled)")
			}
			emitted++
			nextDepth = depth + 1
		} else if structural {
			b.WriteByte('\n')
			if !opts.Compact && depth > 0 {
				b.WriteString(axIndentSpaces[:min(depth, 6)*2])
			}
			text := label
			text = cmp.Or(text, val)
			b.WriteByte('[')
			if strings.HasPrefix(roleTrim, "AX") && len(roleTrim) > 2 {
				b.WriteString(roleTrim[2:])
			} else {
				b.WriteString(roleTrim)
			}
			b.WriteString("] ")
			b.Write(strconv.AppendQuote(scratch[:0], truncateAXText(text, 100)))
			emitted++
			nextDepth = depth + 1
		}
		for _, child := range n.Children {
			if emitted >= maxNodes {
				break
			}
			walk(child, nextDepth)
		}
	}
	walk(root, 0)
	return b.String(), refs
}
func resolveAXRef(stateDir, session, target string) (*AXRefEntry, error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return nil, errors.New("target ref is required")
	}
	st, err := LoadAXState(stateDir, session)
	if err != nil {
		return nil, err
	}
	if st == nil || len(st.Refs) == 0 {
		return nil, fmt.Errorf("no active gui snapshot for session %q (run 'pebble gui snapshot --app <App>' first)", resolveAXSession(session))
	}
	key := t
	if !strings.HasPrefix(key, "@") && strings.HasPrefix(key, "e") {
		if _, ok := st.Refs["@"+key]; ok {
			key = "@" + key
		}
	}
	entry, ok := st.Refs[key]
	if !ok {
		return nil, fmt.Errorf("unknown ref %q; run 'pebble gui snapshot' again", t)
	}
	cp := entry
	return &cp, nil
}
func parsePointTarget(target string) (float64, float64, bool) {
	s := strings.TrimSpace(target)
	left, right, ok := strings.Cut(s, ",")
	if !ok || strings.IndexByte(right, ',') >= 0 {
		return 0, 0, false
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(left), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(right), 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return x, y, true
}
func AXSnapshot(ctx context.Context, session string, opts AXSnapshotOptions) (*AXSnapshotResult, error) {
	sess := resolveAXSession(session)
	zzSet(opts.MaxDepth <= 0, &opts.MaxDepth, 10)
	zzSet(opts.MaxNodes <= 0, &opts.MaxNodes, 250)
	root, appName, pid, wid, err := platformAXSnapshotTree(ctx, opts)
	if err != nil {
		return nil, err
	}
	tree, refs := FormatAXTree(root, appName, pid, wid, opts)
	st := &AXState{Session: sess, App: appName, PID: pid, WindowID: wid, Refs: refs}
	if err := SaveAXState(opts.StateDir, st); err != nil {
		return nil, err
	}
	return &AXSnapshotResult{Session: sess, App: appName, PID: pid, WindowID: wid, Tree: tree, RefCount: len(refs), Refs: refs}, nil
}
func AXClick(ctx context.Context, stateDir, session, target string, clickCount int) error {
	zzSet(clickCount <= 0, &clickCount, 1)
	if x, y, ok := parsePointTarget(target); ok {
		return platformAXClickPoint(ctx, x, y, clickCount)
	}
	entry, err := resolveAXRef(stateDir, session, target)
	if err != nil {
		return err
	}
	if clickCount == 1 {
		if err := platformAXPerformAction(ctx, entry.PID, entry.Path, "AXPress"); err == nil {
			return nil
		}
	}
	if entry.Width > 0 || entry.Height > 0 {
		return platformAXClickPoint(ctx, entry.X+entry.Width/2, entry.Y+entry.Height/2, clickCount)
	}
	return fmt.Errorf("failed to click %s (%s): AXPress unsupported and element has no bounds", entry.Ref, entry.Role)
}
func AXSetValue(ctx context.Context, stateDir, session, target, value string) error {
	entry, err := resolveAXRef(stateDir, session, target)
	if err != nil {
		return err
	}
	return platformAXSetValue(ctx, entry.PID, entry.Path, value)
}
func AXTypeText(ctx context.Context, stateDir, session, target, text string) error {
	if strings.TrimSpace(target) != "" {
		entry, err := resolveAXRef(stateDir, session, target)
		if err != nil {
			return err
		}
		if err := platformAXFocusElement(ctx, entry.PID, entry.Path); err != nil {
			if entry.Width > 0 || entry.Height > 0 {
				_ = platformAXClickPoint(ctx, entry.X+entry.Width/2, entry.Y+entry.Height/2, 1)
			}
		}
	}
	return platformAXTypeText(ctx, text)
}
func AXPressKey(ctx context.Context, combo string) error { return platformAXPressKey(ctx, combo) }
func AXScroll(ctx context.Context, stateDir, session, target string, dx, dy int) error {
	x, y := 400.0, 400.0
	if strings.TrimSpace(target) != "" {
		if px, py, ok := parsePointTarget(target); ok {
			x, y = px, py
		} else {
			entry, err := resolveAXRef(stateDir, session, target)
			if err != nil {
				return err
			}
			if entry.Width > 0 || entry.Height > 0 {
				x, y = entry.X+entry.Width/2, entry.Y+entry.Height/2
			}
		}
	}
	return platformAXScrollPoint(ctx, x, y, dx, dy)
}
func AXListApps(ctx context.Context) ([]AXAppInfo, error) { return platformAXListApps(ctx) }
func AXListWindows(ctx context.Context, app string) ([]AXWindowInfo, error) {
	return platformAXListWindows(ctx, app)
}
func AXLaunchApp(ctx context.Context, app string, cdpPort int) error {
	if strings.TrimSpace(app) == "" {
		return errors.New("app name is required")
	}
	return platformAXLaunchApp(ctx, app, cdpPort)
}
func AXCloseApp(ctx context.Context, app string) error {
	if strings.TrimSpace(app) == "" {
		return errors.New("app name is required")
	}
	return platformAXCloseApp(ctx, app)
}
func AXScreenshot(ctx context.Context, app string, windowID uint32, outPath string) (*AXScreenshotResult, error) {
	return platformAXScreenshot(ctx, app, windowID, outPath)
}
