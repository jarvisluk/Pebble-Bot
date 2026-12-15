package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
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

var safeAXSessionRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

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
	safe := safeAXSessionRe.ReplaceAllString(resolveAXSession(session), "_")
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

func isInteractiveAXNode(n *AXNode) bool {
	if n == nil {
		return false
	}
	if role := strings.ToLower(strings.TrimSpace(n.Role)); interactiveNativeAXRoles[role] {
		return true
	}
	for _, act := range n.Actions {
		if act == "AXPress" || act == "AXConfirm" || act == "AXShowMenu" {
			return true
		}
	}
	return false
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
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen-1]) + "…"
}
func FormatAXTree(root *AXNode, app string, pid int, windowID uint32, opts AXSnapshotOptions) (string, map[string]AXRefEntry) {
	maxNodes := opts.MaxNodes
	zzSet(maxNodes <= 0, &maxNodes, 250)
	refs := make(map[string]AXRefEntry)
	var lines []string
	header := fmt.Sprintf("App: %s (pid=%d", app, pid)
	if windowID > 0 {
		header += fmt.Sprintf(", windowId=%d", windowID)
	}
	header += ")"
	if lines = append(lines, header); root == nil {
		return strings.Join(lines, "\n"), refs
	}
	refSeq, emitted := 0, 0
	var walk func(n *AXNode, depth int)
	walk = func(n *AXNode, depth int) {
		if n == nil || emitted >= maxNodes {
			return
		}
		roleLower, label, val, interactive := strings.ToLower(strings.TrimSpace(n.Role)), axNodeLabel(n), strings.TrimSpace(n.Value), isInteractiveAXNode(n)
		structural, nextDepth := !opts.InteractiveOnly && structuralNativeAXRoles[roleLower] && (label != "" || val != ""), depth
		if interactive {
			refSeq++
			ref, pathCopy := fmt.Sprintf("@e%d", refSeq), append([]int(nil), n.Path...)
			refs[ref] = AXRefEntry{Ref: ref, PID: pid, App: app, WindowID: windowID, Path: pathCopy, Role: n.Role, Name: label, Value: val, X: n.X, Y: n.Y, Width: n.Width, Height: n.Height}
			indent := ""
			if !opts.Compact && depth > 0 {
				d := depth
				d = min(d, 6)
				indent = strings.Repeat("  ", d)
			}
			line := fmt.Sprintf("%s%s [%s]", indent, ref, shortAXRole(n.Role))
			if label != "" {
				line += fmt.Sprintf(" %q", truncateAXText(label, 100))
			}
			if val != "" && val != label {
				line += fmt.Sprintf(" value=%q", truncateAXText(val, 80))
			}
			if !n.Enabled {
				line += " (disabled)"
			}
			lines = append(lines, line)
			emitted++
			nextDepth = depth + 1
		} else if structural {
			indent := ""
			if !opts.Compact && depth > 0 {
				d := depth
				d = min(d, 6)
				indent = strings.Repeat("  ", d)
			}
			text := label
			text = cmp.Or(text, val)
			lines = append(lines, fmt.Sprintf("%s[%s] %q", indent, shortAXRole(n.Role), truncateAXText(text, 100)))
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
	return strings.Join(lines, "\n"), refs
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
	parts := strings.Split(strings.TrimSpace(target), ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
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
