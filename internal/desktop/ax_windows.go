//go:build windows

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
	"unicode/utf16"
	"unsafe"
)

var (
	axUser32                       = syscall.NewLazyDLL("user32.dll")
	axProcSendInput                = axUser32.NewProc("SendInput")
	axProcSetCursorPos             = axUser32.NewProc("SetCursorPos")
	axProcPostMessageW             = axUser32.NewProc("PostMessageW")
	axProcGetForeWnd               = axUser32.NewProc("GetForegroundWindow")
	axProcGetWindowTextW           = axUser32.NewProc("GetWindowTextW")
	axProcGetWindowThreadProcessId = axUser32.NewProc("GetWindowThreadProcessId")

	axKernel32                       = syscall.NewLazyDLL("kernel32.dll")
	axProcOpenProcess                = axKernel32.NewProc("OpenProcess")
	axProcQueryFullProcessImageNameW = axKernel32.NewProc("QueryFullProcessImageNameW")
	axProcCloseHandle                = axKernel32.NewProc("CloseHandle")
)

const (
	winInputMouse    = 0
	winInputKeyboard = 1

	winMouseEventFLeftDown = 0x0002
	winMouseEventFLeftUp   = 0x0004
	winMouseEventFWheel    = 0x0800
	winMouseEventFHWheel   = 0x1000

	winKeyEventFKeyUp   = 0x0002
	winKeyEventFUnicode = 0x0004

	winWMClose = 0x0010
)

type winMouseInput struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type winKeybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type winInput struct {
	typ   uint32
	_pad  uint32
	union [32]byte
}

func sendWinInputs(inputs []winInput) error {
	if len(inputs) == 0 {
		return nil
	}
	ret, _, err := axProcSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winInput{}),
	)
	if ret == 0 {
		return fmt.Errorf("SendInput failed: %w", err)
	}
	return nil
}

func makeMouseInput(flags uint32, data uint32) winInput {
	var in winInput
	in.typ = winInputMouse
	mi := (*winMouseInput)(unsafe.Pointer(&in.union[0]))
	mi.dwFlags = flags
	mi.mouseData = data
	return in
}

func makeKeyInput(vk, scan uint16, flags uint32) winInput {
	var in winInput
	in.typ = winInputKeyboard
	ki := (*winKeybdInput)(unsafe.Pointer(&in.union[0]))
	ki.wVk = vk
	ki.wScan = scan
	ki.dwFlags = flags
	return in
}

func platformAXListApps(_ context.Context) ([]AXAppInfo, error) {
	wins, err := platformAXListWindows(context.Background(), "")
	if err != nil {
		return nil, err
	}
	seen := make(map[int]bool)
	var out []AXAppInfo
	for _, w := range wins {
		if w.PID <= 0 || seen[w.PID] {
			continue
		}
		seen[w.PID] = true
		out = append(out, AXAppInfo{
			PID:    w.PID,
			Name:   w.App,
			Active: w.Focused,
		})
	}
	return out, nil
}

func platformAXListWindows(_ context.Context, app string) ([]AXWindowInfo, error) {
	fg, _, _ := axProcGetForeWnd.Call()
	filter := strings.ToLower(strings.TrimSpace(app))
	rawWins := enumerateWin32Windows()
	var out []AXWindowInfo
	for _, w := range rawWins {
		if filter != "" && !strings.Contains(strings.ToLower(w.App), filter) && !strings.Contains(strings.ToLower(w.Title), filter) {
			continue
		}
		out = append(out, AXWindowInfo{
			ID:       fmt.Sprintf("w-%d", w.HWND),
			WindowID: uint32(w.HWND),
			PID:      w.PID,
			App:      w.App,
			Title:    w.Title,
			X:        float64(w.X),
			Y:        float64(w.Y),
			Width:    float64(w.Width),
			Height:   float64(w.Height),
			Focused:  uintptr(w.HWND) == fg,
		})
	}
	return out, nil
}

type win32WindowEntry struct {
	HWND   uintptr
	PID    int
	App    string
	Title  string
	X      int32
	Y      int32
	Width  int32
	Height int32
}

func enumerateWin32Windows() []win32WindowEntry {
	var out []win32WindowEntry
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var r winRect
		ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if ok == 0 {
			return 1
		}
		w := r.Right - r.Left
		h := r.Bottom - r.Top
		if w < 10 || h < 10 {
			return 1
		}
		title := axWinGetWindowText(hwnd)
		if title == "" {
			return 1
		}
		var pid uint32
		axProcGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		appName := axWinProcessName(pid)
		out = append(out, win32WindowEntry{
			HWND:   hwnd,
			PID:    int(pid),
			App:    appName,
			Title:  title,
			X:      r.Left,
			Y:      r.Top,
			Width:  w,
			Height: h,
		})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return out
}

func axWinGetWindowText(hwnd uintptr) string {
	var buf [512]uint16
	n, _, _ := axProcGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func axWinProcessName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	const processQueryLimitedInformation = 0x1000
	h, _, _ := axProcOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer axProcCloseHandle.Call(h)
	var buf [512]uint16
	size := uint32(len(buf))
	ok, _, _ := axProcQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size == 0 {
		return ""
	}
	full := syscall.UTF16ToString(buf[:size])
	base := filepath.Base(full)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

const winUIASnapshotPS = `
param([string]$AppQuery, [int]$PidReq, [int]$MaxDepth, [int]$MaxNodes)
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$root = [System.Windows.Automation.AutomationElement]::RootElement
$walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker

$target = $null
$child = $walker.GetFirstChild($root)
while ($child -ne $null) {
  $p = $child.Current.ProcessId
  $n = $child.Current.Name
  $pname = ""
  try { $pname = (Get-Process -Id $p -ErrorAction SilentlyContinue).ProcessName } catch {}
  if ($PidReq -gt 0 -and $p -eq $PidReq) { $target = $child; break }
  if ($AppQuery -ne "" -and ($pname -like "*$AppQuery*" -or $n -like "*$AppQuery*")) { $target = $child; break }
  if ($AppQuery -eq "" -and $PidReq -le 0 -and $target -eq $null -and $n -ne "") { $target = $child }
  $child = $walker.GetNextSibling($child)
}
if ($target -eq $null) { Write-Error "application window not found in UIAutomation"; exit 1 }

$script:visited = 0
function Walk-Node($el, [int[]]$path, [int]$depth) {
  if ($el -eq $null -or $depth -gt $MaxDepth -or $script:visited -ge $MaxNodes) { return $null }
  $script:visited++
  $cur = $el.Current
  $role = $cur.ControlType.ProgrammaticName -replace '^ControlType\.', 'AX'
  $rect = $cur.BoundingRectangle
  $node = [ordered]@{
    path = $path
    role = $role
    title = $cur.Name
    enabled = [bool]$cur.IsEnabled
    focused = [bool]$cur.HasKeyboardFocus
  }
  if (-not [double]::IsInfinity($rect.X) -and -not [double]::IsNaN($rect.X)) {
    $node.x = [double]$rect.X
    $node.y = [double]$rect.Y
    $node.width = [double]$rect.Width
    $node.height = [double]$rect.Height
  }
  try {
    $vp = $null
    if ($el.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
      $node.value = $vp.Current.Value
    }
  } catch {}
  $acts = @()
  try {
    $ip = $null
    if ($el.TryGetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern, [ref]$ip)) { $acts += "AXPress" }
  } catch {}
  if ($acts.Count -gt 0) { $node.actions = $acts }
  if ($depth -lt $MaxDepth -and $script:visited -lt $MaxNodes) {
    $kids = @()
    $c = $walker.GetFirstChild($el)
    $idx = 0
    while ($c -ne $null -and $script:visited -lt $MaxNodes) {
      $cn = Walk-Node $c ($path + $idx) ($depth + 1)
      if ($cn -ne $null) { $kids += $cn }
      $c = $walker.GetNextSibling($c)
      $idx++
    }
    if ($kids.Count -gt 0) { $node.children = $kids }
  }
  return $node
}
$tp = $target.Current.ProcessId
$tname = ""
try { $tname = (Get-Process -Id $tp -ErrorAction SilentlyContinue).ProcessName } catch {}
if (-not $tname) { $tname = $target.Current.Name }
$tree = Walk-Node $target @() 0
[ordered]@{ app = $tname; pid = $tp; windowId = [int]$target.Current.NativeWindowHandle; root = $tree } | ConvertTo-Json -Depth 20 -Compress
`

const winUIAActionPS = `
param([int]$PidReq, [string]$PathJson, [string]$Mode, [string]$Arg)
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$root = [System.Windows.Automation.AutomationElement]::RootElement
$walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
$cur = $null
$c = $walker.GetFirstChild($root)
while ($c -ne $null) {
  if ($c.Current.ProcessId -eq $PidReq) { $cur = $c; break }
  $c = $walker.GetNextSibling($c)
}
if ($cur -eq $null) { Write-Error "process window not found in UIAutomation"; exit 1 }
$path = ConvertFrom-Json $PathJson
foreach ($idx in $path) {
  $child = $walker.GetFirstChild($cur)
  for ($i = 0; $i -lt $idx -and $child -ne $null; $i++) { $child = $walker.GetNextSibling($child) }
  if ($child -eq $null) { Write-Error "element path is stale; run 'pebble gui snapshot' again"; exit 1 }
  $cur = $child
}
if ($Mode -eq "action") {
  $ip = $null
  if ($cur.TryGetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern, [ref]$ip)) { $ip.Invoke() }
  else { Write-Error "element does not support InvokePattern"; exit 1 }
} elseif ($Mode -eq "set-value") {
  $vp = $null
  if ($cur.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) { $vp.SetValue($Arg) }
  else { Write-Error "element does not support ValuePattern"; exit 1 }
} elseif ($Mode -eq "focus") {
  $cur.SetFocus()
}
`

func platformAXSnapshotTree(ctx context.Context, opts AXSnapshotOptions) (*AXNode, string, int, uint32, error) {
	maxNodes := opts.MaxNodes
	if maxNodes <= 0 {
		maxNodes = 250
	}
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", winUIASnapshotPS,
		"-AppQuery", opts.App,
		"-PidReq", strconv.Itoa(opts.PID),
		"-MaxDepth", strconv.Itoa(opts.MaxDepth),
		"-MaxNodes", strconv.Itoa(maxNodes*3),
	)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, "", 0, 0, fmt.Errorf("windows UIAutomation snapshot failed: %s", msg)
	}
	var env struct {
		App      string  `json:"app"`
		PID      int     `json:"pid"`
		WindowID uint32  `json:"windowId"`
		Root     *AXNode `json:"root"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &env); err != nil {
		return nil, "", 0, 0, fmt.Errorf("parse UIAutomation snapshot: %w", err)
	}
	return env.Root, env.App, env.PID, env.WindowID, nil
}

func runWinUIAAction(ctx context.Context, pid int, path []int, mode, arg string) error {
	pathJSON, _ := json.Marshal(path)
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-Command", winUIAActionPS,
		"-PidReq", strconv.Itoa(pid),
		"-PathJson", string(pathJSON),
		"-Mode", mode,
		"-Arg", arg,
	)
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
	return runWinUIAAction(ctx, pid, path, "action", action)
}

func platformAXSetValue(ctx context.Context, pid int, path []int, value string) error {
	return runWinUIAAction(ctx, pid, path, "set-value", value)
}

func platformAXFocusElement(ctx context.Context, pid int, path []int) error {
	return runWinUIAAction(ctx, pid, path, "focus", "")
}

func platformAXClickPoint(_ context.Context, x, y float64, clickCount int) error {
	if clickCount <= 0 {
		clickCount = 1
	}
	axProcSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	var inputs []winInput
	for i := 0; i < clickCount; i++ {
		inputs = append(inputs,
			makeMouseInput(winMouseEventFLeftDown, 0),
			makeMouseInput(winMouseEventFLeftUp, 0),
		)
	}
	return sendWinInputs(inputs)
}

func platformAXTypeText(_ context.Context, text string) error {
	if text == "" {
		return nil
	}
	units := utf16.Encode([]rune(text))
	inputs := make([]winInput, 0, len(units)*2)
	for _, u := range units {
		inputs = append(inputs,
			makeKeyInput(0, u, winKeyEventFUnicode),
			makeKeyInput(0, u, winKeyEventFUnicode|winKeyEventFKeyUp),
		)
	}
	return sendWinInputs(inputs)
}

func platformAXPressKey(_ context.Context, combo string) error {
	parts := strings.Split(combo, "+")
	var mods []uint16
	mainKey := ""
	for _, raw := range parts {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		switch p {
		case "ctrl", "control":
			mods = append(mods, 0x11)
		case "shift":
			mods = append(mods, 0x10)
		case "alt", "opt", "option":
			mods = append(mods, 0x12)
		case "meta", "win", "super", "cmd", "command":
			mods = append(mods, 0x5B)
		default:
			mainKey = p
		}
	}
	vk, ok := winVKForKey(mainKey)
	if !ok {
		return fmt.Errorf("unsupported windows key %q", combo)
	}
	var inputs []winInput
	for _, m := range mods {
		inputs = append(inputs, makeKeyInput(m, 0, 0))
	}
	inputs = append(inputs,
		makeKeyInput(vk, 0, 0),
		makeKeyInput(vk, 0, winKeyEventFKeyUp),
	)
	for i := len(mods) - 1; i >= 0; i-- {
		inputs = append(inputs, makeKeyInput(mods[i], 0, winKeyEventFKeyUp))
	}
	return sendWinInputs(inputs)
}

func winVKForKey(k string) (uint16, bool) {
	switch k {
	case "enter", "return":
		return 0x0D, true
	case "tab":
		return 0x09, true
	case "escape", "esc":
		return 0x1B, true
	case "backspace":
		return 0x08, true
	case "delete", "del":
		return 0x2E, true
	case "space", "spacebar", " ":
		return 0x20, true
	case "left", "arrowleft":
		return 0x25, true
	case "up", "arrowup":
		return 0x26, true
	case "right", "arrowright":
		return 0x27, true
	case "down", "arrowdown":
		return 0x28, true
	case "home":
		return 0x24, true
	case "end":
		return 0x23, true
	case "pageup":
		return 0x21, true
	case "pagedown":
		return 0x22, true
	}
	if len(k) == 1 {
		ch := strings.ToUpper(k)[0]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			return uint16(ch), true
		}
	}
	return 0, false
}

func platformAXScrollPoint(_ context.Context, x, y float64, dx, dy int) error {
	axProcSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	var inputs []winInput
	if dy != 0 {
		inputs = append(inputs, makeMouseInput(winMouseEventFWheel, uint32(int32(-dy))))
	}
	if dx != 0 {
		inputs = append(inputs, makeMouseInput(winMouseEventFHWheel, uint32(int32(dx))))
	}
	return sendWinInputs(inputs)
}

func platformAXLaunchApp(_ context.Context, app string, cdpPort int) error {
	var args []string
	if cdpPort > 0 {
		args = append(args, fmt.Sprintf("--remote-debugging-port=%d", cdpPort))
	}
	cmd := exec.Command(app, args...)
	if err := cmd.Start(); err != nil {
		// Fallback to cmd /c start for registered app aliases.
		startArgs := []string{"/c", "start", "", app}
		startArgs = append(startArgs, args...)
		if err2 := exec.Command("cmd.exe", startArgs...).Start(); err2 != nil {
			return fmt.Errorf("launch %s: %w", app, err)
		}
	}
	return nil
}

func platformAXCloseApp(_ context.Context, app string) error {
	filter := strings.ToLower(strings.TrimSpace(app))
	for _, w := range enumerateWin32Windows() {
		if strings.Contains(strings.ToLower(w.App), filter) || strings.Contains(strings.ToLower(w.Title), filter) {
			axProcPostMessageW.Call(w.HWND, winWMClose, 0, 0)
		}
	}
	return nil
}

func platformAXScreenshot(ctx context.Context, app string, windowID uint32, outPath string) (*AXScreenshotResult, error) {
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

	x, y, w, h := 0, 0, 0, 0
	resolvedApp := strings.TrimSpace(app)
	wid := windowID
	if wid > 0 || resolvedApp != "" {
		wins, _ := platformAXListWindows(ctx, resolvedApp)
		for _, win := range wins {
			if wid == 0 || win.WindowID == wid {
				x, y, w, h = int(win.X), int(win.Y), int(win.Width), int(win.Height)
				wid = win.WindowID
				resolvedApp = win.App
				break
			}
		}
	}

	ps := fmt.Sprintf(`
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$x=%d; $y=%d; $w=%d; $h=%d
if ($w -le 0 -or $h -le 0) {
  $b = [System.Windows.Forms.SystemInformation]::VirtualScreen
  $x=$b.X; $y=$b.Y; $w=$b.Width; $h=$b.Height
}
$bmp = New-Object System.Drawing.Bitmap($w, $h)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($x, $y, 0, 0, $bmp.Size)
$bmp.Save('%s', [System.Drawing.Imaging.ImageFormat]::Png)
$g.Dispose(); $bmp.Dispose()
`, x, y, w, h, strings.ReplaceAll(abs, "'", "''"))

	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("windows screenshot failed: %s", strings.TrimSpace(string(out)))
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	return &AXScreenshotResult{
		Path:     abs,
		Bytes:    int(info.Size()),
		WindowID: wid,
		App:      resolvedApp,
	}, nil
}
