//go:build linux

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func platformAXListApps(ctx context.Context) ([]AXAppInfo, error) {
	wins, err := listLinuxFallbackWindows(ctx, nil)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var out []AXAppInfo
	for _, w := range wins {
		name := strings.TrimSpace(w.App)
		if name == "" {
			name = strings.TrimSpace(w.Title)
		}
		key := strings.ToLower(name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, AXAppInfo{
			Name:   name,
			Active: w.Focused,
		})
	}
	return out, nil
}

func platformAXListWindows(ctx context.Context, app string) ([]AXWindowInfo, error) {
	wins, err := listLinuxFallbackWindows(ctx, nil)
	if err != nil {
		return nil, err
	}
	filter := strings.ToLower(strings.TrimSpace(app))
	var out []AXWindowInfo
	for _, w := range wins {
		if filter != "" && !strings.Contains(strings.ToLower(w.App), filter) && !strings.Contains(strings.ToLower(w.Title), filter) {
			continue
		}
		wid := parseWindowIDUint32(w.ID)
		out = append(out, AXWindowInfo{
			ID:       w.ID,
			WindowID: wid,
			App:      w.App,
			Title:    w.Title,
			X:        w.X,
			Y:        w.Y,
			Width:    w.Width,
			Height:   w.Height,
			Focused:  w.Focused,
		})
	}
	return out, nil
}

const linuxATSPISnapshotScript = `
import json, sys
try:
    import pyatspi
except Exception as e:
    sys.stderr.write("pyatspi_unavailable: " + str(e))
    sys.exit(2)

app_query = (sys.argv[1] or "").strip().lower()
pid_req = int(sys.argv[2]) if len(sys.argv) > 2 and sys.argv[2] else 0
max_depth = int(sys.argv[3]) if len(sys.argv) > 3 and sys.argv[3] else 10
max_nodes = int(sys.argv[4]) if len(sys.argv) > 4 and sys.argv[4] else 400

desktop = pyatspi.Registry.getDesktop(0)
target_app = None
for i in range(desktop.childCount):
    a = desktop.getChildAtIndex(i)
    if a is None:
        continue
    name = (a.name or "").strip()
    apid = 0
    try:
        apid = int(a.get_process_id())
    except Exception:
        pass
    if pid_req > 0 and apid == pid_req:
        target_app = a
        break
    if app_query and app_query in name.lower():
        target_app = a
        break
    if not app_query and pid_req <= 0 and target_app is None and a.childCount > 0:
        target_app = a

if target_app is None:
    sys.stderr.write("application not found in AT-SPI2 registry")
    sys.exit(1)

visited = [0]
def walk(acc, path, depth):
    if acc is None or depth > max_depth or visited[0] >= max_nodes:
        return None
    visited[0] += 1
    role = ""
    try:
        role = acc.getRoleName() or ""
    except Exception:
        pass
    node = {"path": path, "role": role, "enabled": True}
    if acc.name:
        node["title"] = acc.name
    if acc.description:
        node["description"] = acc.description
    try:
        st = acc.getState()
        node["enabled"] = bool(st.contains(pyatspi.STATE_ENABLED))
        if st.contains(pyatspi.STATE_FOCUSED):
            node["focused"] = True
    except Exception:
        pass
    try:
        txt = acc.queryText()
        if txt and txt.characterCount > 0:
            node["value"] = txt.getText(0, min(txt.characterCount, 256))
    except Exception:
        pass
    try:
        act = acc.queryAction()
        if act and act.nActions > 0:
            node["actions"] = [act.getName(i) for i in range(act.nActions)]
    except Exception:
        pass
    try:
        comp = acc.queryComponent()
        ext = comp.getExtents(pyatspi.DESKTOP_COORDS)
        node["x"] = float(ext.x)
        node["y"] = float(ext.y)
        node["width"] = float(ext.width)
        node["height"] = float(ext.height)
    except Exception:
        pass
    if depth < max_depth and visited[0] < max_nodes:
        children = []
        for idx in range(acc.childCount):
            if visited[0] >= max_nodes:
                break
            try:
                ch = acc.getChildAtIndex(idx)
            except Exception:
                continue
            cd = walk(ch, path + [idx], depth + 1)
            if cd is not None:
                children.append(cd)
        if children:
            node["children"] = children
    return node

apid = 0
try:
    apid = int(target_app.get_process_id())
except Exception:
    pass
root = walk(target_app, [], 0)
print(json.dumps({"app": target_app.name or app_query, "pid": apid, "windowId": 0, "root": root}))
`

const linuxATSPIActionScript = `
import json, sys
import pyatspi

pid_req = int(sys.argv[1])
path = json.loads(sys.argv[2])
mode = sys.argv[3]
arg = sys.argv[4] if len(sys.argv) > 4 else ""

desktop = pyatspi.Registry.getDesktop(0)
cur = None
for i in range(desktop.childCount):
    a = desktop.getChildAtIndex(i)
    if a is None:
        continue
    try:
        if int(a.get_process_id()) == pid_req:
            cur = a
            break
    except Exception:
        pass
if cur is None:
    sys.stderr.write("application pid not found in AT-SPI2")
    sys.exit(1)

for idx in path:
    if idx < 0 or idx >= cur.childCount:
        sys.stderr.write("element path is stale; run 'pebble gui snapshot' again")
        sys.exit(1)
    cur = cur.getChildAtIndex(idx)

if mode == "action":
    act = cur.queryAction()
    if act.nActions <= 0:
        sys.stderr.write("element exposes no AT-SPI2 actions")
        sys.exit(1)
    act.doAction(0)
elif mode == "set-value":
    et = cur.queryEditableText()
    txt = cur.queryText()
    if txt.characterCount > 0:
        et.deleteText(0, txt.characterCount)
    et.insertText(0, arg, len(arg))
elif mode == "focus":
    comp = cur.queryComponent()
    comp.grabFocus()
`

func platformAXSnapshotTree(ctx context.Context, opts AXSnapshotOptions) (*AXNode, string, int, uint32, error) {
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 250
	}
	if py, err := exec.LookPath("python3"); err == nil {
		cmd := exec.CommandContext(ctx, py, "-c", linuxATSPISnapshotScript,
			opts.App,
			strconv.Itoa(opts.PID),
			strconv.Itoa(opts.MaxDepth),
			strconv.Itoa(maxNodes*3),
		)
		var out, errBuf bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err == nil && out.Len() > 0 {
			var env struct {
				App      string  `json:"app"`
				PID      int     `json:"pid"`
				WindowID uint32  `json:"windowId"`
				Root     *AXNode `json:"root"`
			}
			if jerr := json.Unmarshal(out.Bytes(), &env); jerr == nil && env.Root != nil {
				return env.Root, env.App, env.PID, env.WindowID, nil
			}
		}
	}

	// Fallback when pyatspi is unavailable: synthesize window node from native X11 window list.
	wins, err := platformAXListWindows(ctx, opts.App)
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("linux AT-SPI2 snapshot unavailable and X11 window list failed: %w", err)
	}
	if len(wins) == 0 {
		return nil, "", 0, 0, fmt.Errorf("no visible window found for %q (install python3-pyatspi for full AT-SPI2 trees)", opts.App)
	}
	w := wins[0]
	root := &AXNode{
		Path:    []int{0},
		Role:    "AXWindow",
		Title:   w.Title,
		Enabled: true,
		Focused: w.Focused,
		X:       w.X,
		Y:       w.Y,
		Width:   w.Width,
		Height:  w.Height,
	}
	return root, w.App, w.PID, w.WindowID, nil
}

func runLinuxATSPIAction(ctx context.Context, pid int, path []int, mode, arg string) error {
	py, err := exec.LookPath("python3")
	if err != nil {
		return errors.New("python3 with pyatspi is required for headless Linux AX actions")
	}
	pathJSON, _ := json.Marshal(path)
	cmd := exec.CommandContext(ctx, py, "-c", linuxATSPIActionScript, strconv.Itoa(pid), string(pathJSON), mode, arg)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func platformAXPerformAction(ctx context.Context, pid int, path []int, action string) error {
	return runLinuxATSPIAction(ctx, pid, path, "action", action)
}

func platformAXSetValue(ctx context.Context, pid int, path []int, value string) error {
	return runLinuxATSPIAction(ctx, pid, path, "set-value", value)
}

func platformAXFocusElement(ctx context.Context, pid int, path []int) error {
	return runLinuxATSPIAction(ctx, pid, path, "focus", "")
}

func platformAXClickPoint(ctx context.Context, x, y float64, clickCount int) error {
	kind := "click"
	if clickCount >= 2 {
		kind = "double_click"
	}
	return injectLinuxFallbackInput(ctx, nil, UnifiedInput{
		Kind:       kind,
		X:          &x,
		Y:          &y,
		Button:     "left",
		ClickCount: clickCount,
	})
}

func platformAXTypeText(ctx context.Context, text string) error {
	return injectLinuxFallbackInput(ctx, nil, UnifiedInput{
		Kind: "type",
		Text: text,
	})
}

func platformAXPressKey(ctx context.Context, combo string) error {
	return injectLinuxFallbackInput(ctx, nil, UnifiedInput{
		Kind: "key",
		Key:  combo,
	})
}

func platformAXScrollPoint(ctx context.Context, x, y float64, dx, dy int) error {
	return injectLinuxFallbackInput(ctx, nil, UnifiedInput{
		Kind: "scroll",
		X:    &x,
		Y:    &y,
		DX:   float64(dx),
		DY:   float64(dy),
	})
}

func platformAXLaunchApp(_ context.Context, app string, cdpPort int) error {
	var args []string
	if cdpPort > 0 {
		args = append(args, fmt.Sprintf("--remote-debugging-port=%d", cdpPort))
	}
	cmd := exec.Command(app, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		if cdpPort == 0 {
			if gl, gerr := exec.LookPath("gtk-launch"); gerr == nil {
				c2 := exec.Command(gl, app)
				c2.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				if err2 := c2.Start(); err2 == nil {
					return nil
				}
			}
		}
		return fmt.Errorf("launch %s: %w", app, err)
	}
	return nil
}

func platformAXCloseApp(ctx context.Context, app string) error {
	if wmctrl, err := exec.LookPath("wmctrl"); err == nil {
		if err := exec.CommandContext(ctx, wmctrl, "-c", app).Run(); err == nil {
			return nil
		}
	}
	if pkill, err := exec.LookPath("pkill"); err == nil {
		_ = exec.CommandContext(ctx, pkill, "-TERM", "-f", app).Run()
		return nil
	}
	return fmt.Errorf("failed to close %s: neither wmctrl nor pkill is available", app)
}

func platformAXScreenshot(ctx context.Context, app string, windowID uint32, outPath string) (*AXScreenshotResult, error) {
	wid := windowID
	resolvedApp := strings.TrimSpace(app)
	if wid == 0 && resolvedApp != "" {
		if wins, err := platformAXListWindows(ctx, resolvedApp); err == nil && len(wins) > 0 {
			wid = wins[0].WindowID
			resolvedApp = wins[0].App
		}
	}
	target := strings.TrimSpace(outPath)
	if target == "" {
		target = filepath.Join(os.TempDir(), fmt.Sprintf("pebble-gui-%d.png", os.Getpid()))
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		abs = target
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}

	raw, err := captureLinuxPNGBytes(ctx, nil, wid)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(abs, raw, 0o644); err != nil {
		return nil, err
	}
	return &AXScreenshotResult{
		Path:     abs,
		Bytes:    len(raw),
		WindowID: wid,
		App:      resolvedApp,
	}, nil
}
