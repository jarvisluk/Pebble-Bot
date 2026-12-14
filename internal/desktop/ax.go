package desktop

import (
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

// AXAppInfo describes a running GUI application.
type AXAppInfo struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	BundleID string `json:"bundleId,omitempty"`
	Active   bool   `json:"active,omitempty"`
}

// AXWindowInfo describes a visible desktop window.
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

// AXNode is a single node in a native OS accessibility tree.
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

// AXRefEntry maps a compact handle (@e1, @e2, ...) to a native AX element.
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

// AXSnapshotOptions controls how a native accessibility snapshot is collected and formatted.
type AXSnapshotOptions struct {
	App             string
	PID             int
	WindowID        uint32
	InteractiveOnly bool
	Compact         bool
	MaxDepth        int
	MaxNodes        int
	StateDir        string
}

// AXSnapshotResult holds the formatted compact accessibility tree and refs.
type AXSnapshotResult struct {
	Session  string                `json:"session"`
	App      string                `json:"app"`
	PID      int                   `json:"pid"`
	WindowID uint32                `json:"windowId,omitempty"`
	Tree     string                `json:"tree"`
	RefCount int                   `json:"refCount"`
	Refs     map[string]AXRefEntry `json:"refs"`
}

// AXState persists the latest snapshot refs for a named GUI session.
type AXState struct {
	Session   string                `json:"session"`
	App       string                `json:"app,omitempty"`
	PID       int                   `json:"pid,omitempty"`
	WindowID  uint32                `json:"windowId,omitempty"`
	Refs      map[string]AXRefEntry `json:"refs,omitempty"`
	UpdatedAt int64                 `json:"updatedAt"`
}

// AXScreenshotResult holds metadata for a captured desktop/window PNG.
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
	if s == "" {
		s = "default"
	}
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
	if safe == "" {
		safe = "default"
	}
	return filepath.Join(axStateDir(stateDir), safe+".json")
}

// LoadAXState loads persisted refs for a GUI session, or nil if absent.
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

// SaveAXState atomically persists GUI session refs with 0600 permissions.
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

var interactiveNativeAXRoles = map[string]bool{
	"axbutton":             true,
	"axlink":               true,
	"axtextfield":          true,
	"axtextarea":           true,
	"axsearchfield":        true,
	"axcheckbox":           true,
	"axradiobutton":        true,
	"axpopupbutton":        true,
	"axcombobox":           true,
	"axmenuitem":           true,
	"axmenubutton":         true,
	"axmenubaritem":        true,
	"axtab":                true,
	"axslider":             true,
	"axincrementor":        true,
	"axswitch":             true,
	"axdisclosuretriangle": true,
	"axrow":                true,
	"axcell":               true,
	"axsegmentedcontrol":   true,
	"button":               true,
	"link":                 true,
	"textfield":            true,
	"checkbox":             true,
	"menuitem":             true,
	"tab":                  true,
}

var structuralNativeAXRoles = map[string]bool{
	"axwindow":     true,
	"axsheet":      true,
	"axdialog":     true,
	"axtoolbar":    true,
	"axtabgroup":   true,
	"axstatictext": true,
	"axheading":    true,
	"axwebarea":    true,
}

func isInteractiveAXNode(n *AXNode) bool {
	if n == nil {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(n.Role))
	if interactiveNativeAXRoles[role] {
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

// FormatAXTree renders an AXNode hierarchy into a compact, token-efficient text tree
// and returns the @e1/@e2/... ref map.
func FormatAXTree(root *AXNode, app string, pid int, windowID uint32, opts AXSnapshotOptions) (string, map[string]AXRefEntry) {
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 250
	}
	refs := make(map[string]AXRefEntry)
	var lines []string

	header := fmt.Sprintf("App: %s (pid=%d", app, pid)
	if windowID > 0 {
		header += fmt.Sprintf(", windowId=%d", windowID)
	}
	header += ")"
	lines = append(lines, header)

	if root == nil {
		return strings.Join(lines, "\n"), refs
	}

	refSeq := 0
	emitted := 0

	var walk func(n *AXNode, depth int)
	walk = func(n *AXNode, depth int) {
		if n == nil || emitted >= maxNodes {
			return
		}
		roleLower := strings.ToLower(strings.TrimSpace(n.Role))
		label := axNodeLabel(n)
		val := strings.TrimSpace(n.Value)

		interactive := isInteractiveAXNode(n)
		structural := !opts.InteractiveOnly && structuralNativeAXRoles[roleLower] && (label != "" || val != "")

		nextDepth := depth
		if interactive {
			refSeq++
			ref := fmt.Sprintf("@e%d", refSeq)
			pathCopy := append([]int(nil), n.Path...)
			refs[ref] = AXRefEntry{
				Ref:      ref,
				PID:      pid,
				App:      app,
				WindowID: windowID,
				Path:     pathCopy,
				Role:     n.Role,
				Name:     label,
				Value:    val,
				X:        n.X,
				Y:        n.Y,
				Width:    n.Width,
				Height:   n.Height,
			}
			indent := ""
			if !opts.Compact && depth > 0 {
				d := depth
				if d > 6 {
					d = 6
				}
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
				if d > 6 {
					d = 6
				}
				indent = strings.Repeat("  ", d)
			}
			text := label
			if text == "" {
				text = val
			}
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

// parsePointTarget parses "x,y" coordinate strings for direct pointer actions.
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

// AXSnapshot captures a native accessibility snapshot for an app/window and persists refs.
func AXSnapshot(ctx context.Context, session string, opts AXSnapshotOptions) (*AXSnapshotResult, error) {
	sess := resolveAXSession(session)
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = 10
	}
	if opts.MaxNodes <= 0 {
		opts.MaxNodes = 250
	}
	root, appName, pid, wid, err := platformAXSnapshotTree(ctx, opts)
	if err != nil {
		return nil, err
	}
	tree, refs := FormatAXTree(root, appName, pid, wid, opts)
	st := &AXState{
		Session:  sess,
		App:      appName,
		PID:      pid,
		WindowID: wid,
		Refs:     refs,
	}
	if err := SaveAXState(opts.StateDir, st); err != nil {
		return nil, err
	}
	return &AXSnapshotResult{
		Session:  sess,
		App:      appName,
		PID:      pid,
		WindowID: wid,
		Tree:     tree,
		RefCount: len(refs),
		Refs:     refs,
	}, nil
}

// AXClick performs a headless AXPress on @eN (falling back to native pointer click)
// or clicks an explicit "x,y" coordinate.
func AXClick(ctx context.Context, stateDir, session, target string, clickCount int) error {
	if clickCount <= 0 {
		clickCount = 1
	}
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

// AXSetValue sets the native AXValue attribute on @eN without stealing focus.
func AXSetValue(ctx context.Context, stateDir, session, target, value string) error {
	entry, err := resolveAXRef(stateDir, session, target)
	if err != nil {
		return err
	}
	return platformAXSetValue(ctx, entry.PID, entry.Path, value)
}

// AXTypeText focuses target (if provided) and types Unicode text via native keyboard events.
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

// AXPressKey dispatches a native OS key or modifier combo (e.g. "Enter", "Command+c").
func AXPressKey(ctx context.Context, combo string) error {
	return platformAXPressKey(ctx, combo)
}

// AXScroll scrolls at a target @eN center, an explicit "x,y" coordinate, or (400, 400).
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
				x = entry.X + entry.Width/2
				y = entry.Y + entry.Height/2
			}
		}
	}
	return platformAXScrollPoint(ctx, x, y, dx, dy)
}

// AXListApps returns running GUI applications.
func AXListApps(ctx context.Context) ([]AXAppInfo, error) {
	return platformAXListApps(ctx)
}

// AXListWindows returns visible desktop windows, optionally filtered by app name.
func AXListWindows(ctx context.Context, app string) ([]AXWindowInfo, error) {
	return platformAXListWindows(ctx, app)
}

// AXLaunchApp launches an application (optionally with --remote-debugging-port for Electron/Chromium).
func AXLaunchApp(ctx context.Context, app string, cdpPort int) error {
	if strings.TrimSpace(app) == "" {
		return errors.New("app name is required")
	}
	return platformAXLaunchApp(ctx, app, cdpPort)
}

// AXCloseApp gracefully closes a running application.
func AXCloseApp(ctx context.Context, app string) error {
	if strings.TrimSpace(app) == "" {
		return errors.New("app name is required")
	}
	return platformAXCloseApp(ctx, app)
}

// AXScreenshot captures a window or screen PNG to outPath.
func AXScreenshot(ctx context.Context, app string, windowID uint32, outPath string) (*AXScreenshotResult, error) {
	return platformAXScreenshot(ctx, app, windowID, outPath)
}
