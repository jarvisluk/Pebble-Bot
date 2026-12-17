// GENERATED FROM pebble-kit/desktop/fallback.go
// DO NOT EDIT DIRECTLY — edit pebble-kit/desktop/fallback.go and run pebble-kit/scripts/sync-desktop.sh.

package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type displayBounds struct {
	X, Y, Width, Height float64
}

var macBoundsCache struct {
	mu       sync.Mutex
	bounds   displayBounds
	fetched  time.Time
	failedAt time.Time
}

func fallbackBounds(ctx context.Context) displayBounds {
	switch runtime.GOOS {
	case "darwin":
		if _, _, b, ok := mainDisplayMetrics(ctx); ok && b.Width > 0 && b.Height > 0 {
			return b
		}
		// On darwin+cgo, mainDisplayMetrics already queried CGDisplayBounds directly;
		// never shell out to /usr/bin/osascript if CoreGraphics returned no active display.
		if nativeCaptureAvailable() {
			return displayBounds{Width: 1440, Height: 900}
		}
		macBoundsCache.mu.Lock()
		if time.Since(macBoundsCache.fetched) < 5*time.Second && macBoundsCache.bounds.Width > 0 {
			b := macBoundsCache.bounds
			macBoundsCache.mu.Unlock()
			return b
		}
		if time.Since(macBoundsCache.failedAt) < 5*time.Second {
			macBoundsCache.mu.Unlock()
			return displayBounds{Width: 1440, Height: 900}
		}
		macBoundsCache.mu.Unlock()
		script := `ObjC.import('CoreGraphics');
var b = $.CGDisplayBounds($.CGMainDisplayID());
JSON.stringify({x: b.origin.x, y: b.origin.y, width: b.size.width, height: b.size.height});`
		osCtx, osCancel := context.WithTimeout(ctx, 400*time.Millisecond)
		defer osCancel()
		if out, err := exec.CommandContext(osCtx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).Output(); err == nil {
			var b displayBounds
			if json.Unmarshal(bytes.TrimSpace(out), &b) == nil && b.Width > 0 {
				macBoundsCache.mu.Lock()
				macBoundsCache.bounds, macBoundsCache.fetched, macBoundsCache.failedAt = b, time.Now(), time.Time{}
				macBoundsCache.mu.Unlock()
				return b
			}
		}
		macBoundsCache.mu.Lock()
		macBoundsCache.failedAt = time.Now()
		macBoundsCache.mu.Unlock()
		return displayBounds{Width: 1440, Height: 900}
	case "windows":
		ps := `try { Add-Type -TypeDefinition 'using System.Runtime.InteropServices; public static class Dpi { [DllImport("user32.dll")] public static extern bool SetProcessDPIAware(); }'; [void][Dpi]::SetProcessDPIAware() } catch {}; Add-Type -AssemblyName System.Windows.Forms; $b=[System.Windows.Forms.SystemInformation]::VirtualScreen; @{x=$b.Left;y=$b.Top;width=$b.Width;height=$b.Height} | ConvertTo-Json -Compress`
		if out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps).Output(); err == nil {
			var b displayBounds
			if json.Unmarshal(bytes.TrimSpace(out), &b) == nil && b.Width > 0 {
				return b
			}
		}
		return displayBounds{Width: 1920, Height: 1080}
	default:
		return displayBounds{Width: 1920, Height: 1080}
	}
}
func captureFallbackFrame(ctx context.Context, extraEnv []string, windowID string, maxDim, quality int) (*FrameResult, error) {
	if runtime.GOOS == "linux" {
		return captureLinuxFallbackFrame(ctx, extraEnv, windowID, maxDim, quality)
	}
	if runtime.GOOS == "darwin" {
		if granted, supported := screenRecordingGrantedFn(); supported && !granted {
			return nil, ErrScreenRecordingDenied
		}
	}
	zzSet(maxDim <= 0, &maxDim, 1440)
	zzSet(quality <= 0, &quality, 75)
	tmpDir, err := os.MkdirTemp("", "bothub-frame-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	switch runtime.GOOS {
	case "darwin":
		var bounds displayBounds
		if _, _, b, ok := mainDisplayMetricsWithEnv(ctx, extraEnv); ok && b.Width > 0 && b.Height > 0 {
			bounds = b
		} else {
			bounds = fallbackBounds(ctx)
		}
		wid := strings.TrimPrefix(strings.TrimSpace(windowID), "w-")
		// Fast zero-fork path: if an active ScreenCaptureKit session already holds
		// a live GPU CVPixelBuffer, encode JPEG in memory instead of spawning
		// /usr/sbin/screencapture + /usr/bin/sips (which takes 500ms+ and flashes
		// the macOS menu bar screen-recording indicator on every frame).
		if wid == "" && virtualDisplayIDFromEnv(extraEnv) == 0 {
			if data, imgW, imgH, ok := CaptureActiveNativeJPEG(maxDim, quality); ok && len(data) > 0 {
				if imgW <= 0 || imgH <= 0 {
					if cfg, decErr := jpeg.DecodeConfig(bytes.NewReader(data)); decErr == nil {
						imgW, imgH = cfg.Width, cfg.Height
					}
				}
				return &FrameResult{
					JPEGBase64:    base64.StdEncoding.EncodeToString(data),
					ImageWidth:    imgW,
					ImageHeight:   imgH,
					LogicalX:      bounds.X,
					LogicalY:      bounds.Y,
					LogicalWidth:  bounds.Width,
					LogicalHeight: bounds.Height,
					Backend:       "sck-active-jpeg",
					Timestamp:     time.Now().UnixMilli(),
				}, nil
			}
		}
		rawPath, args := filepath.Join(tmpDir, "raw.jpg"), []string{"-x", "-t", "jpg"}
		if n, err := strconv.Atoi(wid); err == nil && n > 0 {
			args = append(args, "-l", strconv.Itoa(n))
		} else if virtualDisplayIDFromEnv(extraEnv) != 0 && bounds.Width > 0 && bounds.Height > 0 {
			args = append(args, "-R", fmt.Sprintf("%d,%d,%d,%d", int(bounds.X), int(bounds.Y), int(bounds.Width), int(bounds.Height)))
		}
		args = append(args, rawPath)
		scCtx, scCancel := context.WithTimeout(ctx, 2*time.Second)
		defer scCancel()
		if out, err := exec.CommandContext(scCtx, "/usr/sbin/screencapture", args...).CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			timedOut := errors.Is(scCtx.Err(), context.DeadlineExceeded) || strings.Contains(strings.ToLower(msg), "signal: killed")
			if timedOut {
				if granted, supported := screenRecordingGrantedFn(); supported && granted {
					return nil, fmt.Errorf("%w: screencapture timed out (%s)", ErrCaptureStalled, msg)
				}
			}
			if IsScreenRecordingDeniedError(errors.New(msg)) {
				return nil, fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
			}
			if granted, supported := screenRecordingGrantedFn(); supported && !granted {
				return nil, fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
			}
			return nil, classifyScreencaptureError(msg)
		}
		finalPath := rawPath
		if maxDim > 0 {
			scaledPath := filepath.Join(tmpDir, "scaled.jpg")
			sips := exec.CommandContext(ctx, "/usr/bin/sips", "-Z", strconv.Itoa(maxDim), "-s", "format", "jpeg", "-s", "formatOptions", strconv.Itoa(quality), rawPath, "--out", scaledPath)
			zzSet(sips.Run() == nil, &finalPath, scaledPath)
		}
		data, err := os.ReadFile(finalPath)
		if err != nil {
			return nil, err
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return &FrameResult{JPEGBase64: base64.StdEncoding.EncodeToString(data), ImageWidth: cfg.Width, ImageHeight: cfg.Height, LogicalX: bounds.X, LogicalY: bounds.Y, LogicalWidth: bounds.Width, LogicalHeight: bounds.Height, Backend: "fallback-screencapture", Timestamp: time.Now().UnixMilli()}, nil
	case "windows":
		jpgPath := filepath.Join(tmpDir, "frame.jpg")
		ps := `
try { Add-Type -TypeDefinition 'using System.Runtime.InteropServices; public static class Dpi { [DllImport("user32.dll")] public static extern bool SetProcessDPIAware(); }'; [void][Dpi]::SetProcessDPIAware() } catch {}
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$b = [System.Windows.Forms.SystemInformation]::VirtualScreen
$left = $b.Left; $top = $b.Top; $width = $b.Width; $height = $b.Height
if ($env:BOTHUB_SHOT_BOUNDS) {
  $parts = $env:BOTHUB_SHOT_BOUNDS.Split(',')
  if ($parts.Length -eq 4) {
    $left = [int]$parts[0]; $top = [int]$parts[1]; $width = [int]$parts[2]; $height = [int]$parts[3]
  }
}
$bmp = New-Object System.Drawing.Bitmap $width, $height
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($left, $top, 0, 0, $bmp.Size)
$g.Dispose()
$maxW = [int]$env:BOTHUB_SHOT_MAXW
if ($maxW -gt 0 -and $bmp.Width -gt $maxW) {
  $h = [int]($bmp.Height * ($maxW / $bmp.Width))
  $scaled = New-Object System.Drawing.Bitmap $bmp, $maxW, $h
  $bmp.Dispose()
  $bmp = $scaled
}
$bmp.Save($env:BOTHUB_SHOT_PATH, [System.Drawing.Imaging.ImageFormat]::Jpeg)
$bmp.Dispose()
@{x=$left;y=$top;width=$width;height=$height} | ConvertTo-Json -Compress
`
		c, cmdEnv := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps), append(os.Environ(), "BOTHUB_SHOT_PATH="+jpgPath, "BOTHUB_SHOT_MAXW="+strconv.Itoa(maxDim))
		if vBounds := envLookup(extraEnv, EnvVirtualDisplayBounds); vBounds != "" {
			cmdEnv = append(cmdEnv, "BOTHUB_SHOT_BOUNDS="+vBounds)
		}
		c.Env = cmdEnv
		out, err := c.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("windows capture failed: %s", strings.TrimSpace(string(out)))
		}
		data, err := os.ReadFile(jpgPath)
		if err != nil {
			return nil, err
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		var b displayBounds
		if _ = json.Unmarshal(bytes.TrimSpace(out), &b); b.Width <= 0 {
			b = displayBounds{Width: float64(cfg.Width), Height: float64(cfg.Height)}
		}
		return &FrameResult{JPEGBase64: base64.StdEncoding.EncodeToString(data), ImageWidth: cfg.Width, ImageHeight: cfg.Height, LogicalX: b.X, LogicalY: b.Y, LogicalWidth: b.Width, LogicalHeight: b.Height, Backend: "fallback-win32", Timestamp: time.Now().UnixMilli()}, nil
	default:
		return nil, fmt.Errorf("desktop capture fallback unsupported on %s without bot-host", runtime.GOOS)
	}
}
func listFallbackWindows(ctx context.Context, extraEnv []string) ([]WindowInfo, error) {
	if runtime.GOOS == "linux" {
		return listLinuxFallbackWindows(ctx, extraEnv)
	}
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	script := `const se = Application('System Events');
const out = [];
for (const p of se.processes.whose({backgroundOnly: false})()) {
  const appName = p.name();
  const focused = !!p.frontmost();
  let wins = [];
  try { wins = p.windows(); } catch (e) { continue; }
  for (let i = 0; i < wins.length; i++) {
    try {
      const w = wins[i];
      const title = w.name() || '';
      const pos = w.position();
      const sz = w.size();
      out.push({ id: appName + '#' + i, app: appName, title: String(title), x: pos[0], y: pos[1], width: sz[0], height: sz[1], focused: focused && i === 0 });
    } catch (e) {}
  }
}
JSON.stringify(out);`
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).Output()
	if err != nil {
		return nil, err
	}
	var res []WindowInfo
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		return nil, err
	}
	return res, nil
}
func focusFallbackWindow(ctx context.Context, extraEnv []string, app, windowID string) error {
	if runtime.GOOS == "linux" {
		return focusLinuxFallbackWindow(ctx, extraEnv, app, windowID)
	}
	if app = strings.TrimSpace(app); app == "" {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		script := `function run(argv) { Application(argv[0]).activate(); }`
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, app).Run()
	default:
		return nil
	}
}
func injectFallbackInput(ctx context.Context, extraEnv []string, ev UnifiedInput) error {
	if runtime.GOOS == "linux" {
		return injectLinuxFallbackInput(ctx, extraEnv, ev)
	}
	if runtime.GOOS == "darwin" {
		return injectMacOSNativeInput(ctx, ev)
	}
	return errors.New("desktop input requires bot-host on this platform")
}
func injectMacOSInput(ctx context.Context, ev UnifiedInput) error {
	kind, x, y := strings.ToLower(strings.TrimSpace(ev.Kind)), 0.0, 0.0
	if ev.X != nil {
		x = *ev.X
	}
	if ev.Y != nil {
		y = *ev.Y
	}
	if ev.App != "" && kind != "move" {
		_ = focusFallbackWindow(ctx, nil, ev.App, ev.WindowID)
	}
	switch kind {
	case "move", "down", "up", "click", "double_click", "dblclick", "right_click", "rightclick":
		clicks, btn, mode := 1, strings.ToLower(strings.TrimSpace(ev.Button)), kind
		if kind == "right_click" || kind == "rightclick" {
			btn, mode = "right", "click"
		} else if kind == "double_click" || kind == "dblclick" {
			clicks, mode = 2, "click"
		}
		btn = cmp.Or(btn, "left")
		script := `ObjC.import('ApplicationServices');
function run(argv) {
  var mode = argv[0], x = parseFloat(argv[1]), y = parseFloat(argv[2]), btn = argv[3], clicks = parseInt(argv[4], 10) || 1;
  var src = $.CGEventSourceCreate($.kCGEventSourceStateHIDSystemState);
  var pt = $.CGPointMake(x, y);
  var cgBtn = btn === 'right' ? $.kCGMouseButtonRight : (btn === 'middle' ? $.kCGMouseButtonCenter : $.kCGMouseButtonLeft);
  var downT = btn === 'right' ? $.kCGEventRightMouseDown : (btn === 'middle' ? $.kCGEventOtherMouseDown : $.kCGEventLeftMouseDown);
  var upT = btn === 'right' ? $.kCGEventRightMouseUp : (btn === 'middle' ? $.kCGEventOtherMouseUp : $.kCGEventLeftMouseUp);
  function post(t, st) {
    var e = $.CGEventCreateMouseEvent(src, t, pt, cgBtn);
    if (st > 1) $.CGEventSetIntegerValueField(e, $.kCGMouseEventClickState, st);
    $.CGEventPost($.kCGHIDEventTap, e);
  }
  if (mode === 'move') { post($.kCGEventMouseMoved, 0); return; }
  if (mode === 'down') { post(downT, 1); return; }
  if (mode === 'up') { post(upT, 1); return; }
  for (var i = 1; i <= clicks; i++) { post(downT, i); post(upT, i); }
}`
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, mode, strconv.FormatFloat(x, 'f', 2, 64), strconv.FormatFloat(y, 'f', 2, 64), btn, strconv.Itoa(clicks)).Run()
	case "wheel", "scroll":
		dx, dy := int(-ev.DX), int(-ev.DY)
		zzSet(dx == 0 && ev.DeltaX != 0, &dx, int(ev.DeltaX*24))
		zzSet(dy == 0 && ev.DeltaY != 0, &dy, int(ev.DeltaY*24))
		script := `ObjC.import('ApplicationServices');
function run(argv) {
  var dy = parseInt(argv[0], 10) || 0, dx = parseInt(argv[1], 10) || 0;
  var e = $.CGEventCreateScrollWheelEvent(null, $.kCGScrollEventUnitPixel, 2, dy, dx);
  $.CGEventPost($.kCGHIDEventTap, e);
}`
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, strconv.Itoa(dy), strconv.Itoa(dx)).Run()
	case "type", "text":
		text := ev.Text
		if text == "" {
			return nil
		}
		script := `on run argv
  tell application "System Events" to keystroke (item 1 of argv)
end run`
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, text).Run()
	case "key", "keydown", "keyup":
		if kind == "keyup" {
			return nil
		}
		combo := ev.Key
		combo = cmp.Or(combo, ev.Code)
		_, keyName, mods := parseKeyCombo(combo)
		if ev.Shift {
			mods.Shift = true
		}
		if ev.Ctrl {
			mods.Ctrl = true
		}
		if ev.Alt {
			mods.Alt = true
		}
		if ev.Meta {
			mods.Meta = true
		}
		code, ok := macOSKeyCode(keyName, ev.Code)
		if !ok {
			if len([]rune(keyName)) == 1 && !mods.any() {
				return injectMacOSInput(ctx, UnifiedInput{Kind: "type", Text: keyName})
			}
			return fmt.Errorf("unsupported key %q", combo)
		}
		script := `ObjC.import('ApplicationServices');
function run(argv) {
  var kc = parseInt(argv[0], 10), flags = parseInt(argv[1], 10) || 0;
  var src = $.CGEventSourceCreate($.kCGEventSourceStateHIDSystemState);
  var d = $.CGEventCreateKeyboardEvent(src, kc, true);
  if (flags) $.CGEventSetFlags(d, flags);
  $.CGEventPost($.kCGHIDEventTap, d);
  var u = $.CGEventCreateKeyboardEvent(src, kc, false);
  if (flags) $.CGEventSetFlags(u, flags);
  $.CGEventPost($.kCGHIDEventTap, u);
}`
		var flags int64
		if mods.Shift {
			flags |= 1 << 17
		}
		if mods.Ctrl {
			flags |= 1 << 18
		}
		if mods.Alt {
			flags |= 1 << 19
		}
		if mods.Meta {
			flags |= 1 << 20
		}
		return exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, strconv.Itoa(code), strconv.FormatInt(flags, 10)).Run()
	default:
		return fmt.Errorf("unsupported input kind %q", ev.Kind)
	}
}
func macOSKeyCode(keyName, webCode string) (int, bool) {
	kc, _, ok := macOSKeyCodeDetailed(keyName, webCode)
	return kc, ok
}
func macOSKeyCodeDetailed(keyName, webCode string) (int, bool, bool) {
	if code := strings.TrimSpace(webCode); code != "" {
		if kc, ok := macOSKeyCodeByWebCode(code); ok {
			return kc, false, true
		}
	}
	trimmed := strings.TrimSpace(keyName)
	if keyName == " " {
		return 0x31, false, true
	}
	switch trimmed {
	case "!":
		return 0x12, true, true
	case "@":
		return 0x13, true, true
	case "#":
		return 0x14, true, true
	case "$":
		return 0x15, true, true
	case "%":
		return 0x17, true, true
	case "^":
		return 0x16, true, true
	case "&":
		return 0x1A, true, true
	case "*":
		return 0x1C, true, true
	case "(":
		return 0x19, true, true
	case ")":
		return 0x1D, true, true
	case "_":
		return 0x1B, true, true
	case "+":
		return 0x18, true, true
	case "{":
		return 0x21, true, true
	case "}":
		return 0x1E, true, true
	case "|":
		return 0x2A, true, true
	case ":":
		return 0x29, true, true
	case "\"":
		return 0x27, true, true
	case "<":
		return 0x2B, true, true
	case ">":
		return 0x2F, true, true
	case "?":
		return 0x2C, true, true
	case "~":
		return 0x32, true, true
	}
	if len(trimmed) == 1 && trimmed[0] >= 'A' && trimmed[0] <= 'Z' && webCode == "" {
		if kc, ok := macOSLetterKeyCode(trimmed[0] + ('a' - 'A')); ok {
			return kc, false, true
		}
	}
	switch strings.ToLower(trimmed) {
	case "return", "enter":
		return 0x24, false, true
	case "tab":
		return 0x30, false, true
	case " ", "space", "spacebar":
		return 0x31, false, true
	case "backspace":
		return 0x33, false, true
	case "escape", "esc":
		return 0x35, false, true
	case "delete", "del", "forwarddelete":
		return 0x75, false, true
	case "help", "insert":
		return 0x72, false, true
	case "left", "arrowleft":
		return 0x7B, false, true
	case "right", "arrowright":
		return 0x7C, false, true
	case "down", "arrowdown":
		return 0x7D, false, true
	case "up", "arrowup":
		return 0x7E, false, true
	case "home":
		return 0x73, false, true
	case "end":
		return 0x77, false, true
	case "pageup":
		return 0x74, false, true
	case "pagedown":
		return 0x79, false, true
	case "meta", "metaleft", "cmd", "command", "super", "os", "osleft":
		return 0x37, false, true
	case "metaright", "rightcommand", "osright":
		return 0x36, false, true
	case "shift", "shiftleft":
		return 0x38, false, true
	case "shiftright":
		return 0x3C, false, true
	case "capslock":
		return 0x39, false, true
	case "alt", "altleft", "option", "opt":
		return 0x3A, false, true
	case "altright", "rightoption":
		return 0x3D, false, true
	case "control", "controlleft", "ctrl":
		return 0x3B, false, true
	case "controlright", "rightcontrol":
		return 0x3E, false, true
	case "fn", "function":
		return 0x3F, false, true
	case "0":
		return 0x1D, false, true
	case "1":
		return 0x12, false, true
	case "2":
		return 0x13, false, true
	case "3":
		return 0x14, false, true
	case "4":
		return 0x15, false, true
	case "5":
		return 0x17, false, true
	case "6":
		return 0x16, false, true
	case "7":
		return 0x1A, false, true
	case "8":
		return 0x1C, false, true
	case "9":
		return 0x19, false, true
	case "=":
		return 0x18, false, true
	case "-":
		return 0x1B, false, true
	case "]":
		return 0x1E, false, true
	case "[":
		return 0x21, false, true
	case "'":
		return 0x27, false, true
	case ";":
		return 0x29, false, true
	case "\\":
		return 0x2A, false, true
	case ",":
		return 0x2B, false, true
	case "/":
		return 0x2C, false, true
	case ".":
		return 0x2F, false, true
	case "`":
		return 0x32, false, true
	case "f1":
		return 0x7A, false, true
	case "f2":
		return 0x78, false, true
	case "f3":
		return 0x63, false, true
	case "f4":
		return 0x76, false, true
	case "f5":
		return 0x60, false, true
	case "f6":
		return 0x61, false, true
	case "f7":
		return 0x62, false, true
	case "f8":
		return 0x64, false, true
	case "f9":
		return 0x65, false, true
	case "f10":
		return 0x6D, false, true
	case "f11":
		return 0x67, false, true
	case "f12":
		return 0x6F, false, true
	case "f13":
		return 0x69, false, true
	case "f14":
		return 0x6B, false, true
	case "f15":
		return 0x71, false, true
	case "f16":
		return 0x6A, false, true
	case "f17":
		return 0x40, false, true
	case "f18":
		return 0x4F, false, true
	case "f19":
		return 0x50, false, true
	case "f20":
		return 0x5A, false, true
	}
	if len(trimmed) == 1 {
		ch := trimmed[0]
		zzSet(ch >= 'A' && ch <= 'Z', &ch, ch+('a'-'A'))
		if kc, ok := macOSLetterKeyCode(ch); ok {
			return kc, false, true
		}
	}
	return 0, false, false
}
func macOSLetterKeyCode(lower byte) (int, bool) {
	switch lower {
	case 'a':
		return 0x00, true
	case 's':
		return 0x01, true
	case 'd':
		return 0x02, true
	case 'f':
		return 0x03, true
	case 'h':
		return 0x04, true
	case 'g':
		return 0x05, true
	case 'z':
		return 0x06, true
	case 'x':
		return 0x07, true
	case 'c':
		return 0x08, true
	case 'v':
		return 0x09, true
	case 'b':
		return 0x0B, true
	case 'q':
		return 0x0C, true
	case 'w':
		return 0x0D, true
	case 'e':
		return 0x0E, true
	case 'r':
		return 0x0F, true
	case 'y':
		return 0x10, true
	case 't':
		return 0x11, true
	case 'o':
		return 0x1F, true
	case 'u':
		return 0x20, true
	case 'i':
		return 0x22, true
	case 'p':
		return 0x23, true
	case 'l':
		return 0x25, true
	case 'j':
		return 0x26, true
	case 'k':
		return 0x28, true
	case 'n':
		return 0x2D, true
	case 'm':
		return 0x2E, true
	default:
		return 0, false
	}
}
func macOSKeyCodeByWebCode(code string) (int, bool) {
	if strings.HasPrefix(code, "Key") && len(code) == 4 {
		ch := code[3]
		zzSet(ch >= 'A' && ch <= 'Z', &ch, ch+('a'-'A'))
		return macOSLetterKeyCode(ch)
	}
	if strings.HasPrefix(code, "Digit") && len(code) == 6 {
		switch code[5] {
		case '0':
			return 0x1D, true
		case '1':
			return 0x12, true
		case '2':
			return 0x13, true
		case '3':
			return 0x14, true
		case '4':
			return 0x15, true
		case '5':
			return 0x17, true
		case '6':
			return 0x16, true
		case '7':
			return 0x1A, true
		case '8':
			return 0x1C, true
		case '9':
			return 0x19, true
		}
	}
	switch code {
	case "Minus":
		return 0x1B, true
	case "Equal":
		return 0x18, true
	case "BracketLeft":
		return 0x21, true
	case "BracketRight":
		return 0x1E, true
	case "Backslash":
		return 0x2A, true
	case "Semicolon":
		return 0x29, true
	case "Quote":
		return 0x27, true
	case "Backquote":
		return 0x32, true
	case "Comma":
		return 0x2B, true
	case "Period":
		return 0x2F, true
	case "Slash":
		return 0x2C, true
	case "Enter":
		return 0x24, true
	case "NumpadEnter":
		return 0x4C, true
	case "Tab":
		return 0x30, true
	case "Space":
		return 0x31, true
	case "Backspace":
		return 0x33, true
	case "Escape":
		return 0x35, true
	case "Delete":
		return 0x75, true
	case "ArrowLeft":
		return 0x7B, true
	case "ArrowRight":
		return 0x7C, true
	case "ArrowDown":
		return 0x7D, true
	case "ArrowUp":
		return 0x7E, true
	case "Home":
		return 0x73, true
	case "End":
		return 0x77, true
	case "PageUp":
		return 0x74, true
	case "PageDown":
		return 0x79, true
	case "MetaLeft", "OSLeft":
		return 0x37, true
	case "MetaRight", "OSRight":
		return 0x36, true
	case "ShiftLeft":
		return 0x38, true
	case "ShiftRight":
		return 0x3C, true
	case "CapsLock":
		return 0x39, true
	case "AltLeft":
		return 0x3A, true
	case "AltRight":
		return 0x3D, true
	case "ControlLeft":
		return 0x3B, true
	case "ControlRight":
		return 0x3E, true
	case "F1":
		return 0x7A, true
	case "F2":
		return 0x78, true
	case "F3":
		return 0x63, true
	case "F4":
		return 0x76, true
	case "F5":
		return 0x60, true
	case "F6":
		return 0x61, true
	case "F7":
		return 0x62, true
	case "F8":
		return 0x64, true
	case "F9":
		return 0x65, true
	case "F10":
		return 0x6D, true
	case "F11":
		return 0x67, true
	case "F12":
		return 0x6F, true
	case "F13":
		return 0x69, true
	case "F14":
		return 0x6B, true
	case "F15":
		return 0x71, true
	case "F16":
		return 0x6A, true
	case "F17":
		return 0x40, true
	case "F18":
		return 0x4F, true
	case "F19":
		return 0x50, true
	case "F20":
		return 0x5A, true
	case "Insert", "Help":
		return 0x72, true
	case "IntlBackslash":
		return 0x0A, true
	case "ContextMenu":
		return 0x6E, true
	case "Numpad0":
		return 0x52, true
	case "Numpad1":
		return 0x53, true
	case "Numpad2":
		return 0x54, true
	case "Numpad3":
		return 0x55, true
	case "Numpad4":
		return 0x56, true
	case "Numpad5":
		return 0x57, true
	case "Numpad6":
		return 0x58, true
	case "Numpad7":
		return 0x59, true
	case "Numpad8":
		return 0x5B, true
	case "Numpad9":
		return 0x5C, true
	case "NumpadDecimal":
		return 0x41, true
	case "NumpadMultiply":
		return 0x43, true
	case "NumpadAdd":
		return 0x45, true
	case "NumpadDivide":
		return 0x4B, true
	case "NumpadSubtract":
		return 0x4E, true
	case "NumpadEqual":
		return 0x51, true
	default:
		return 0, false
	}
}
func macOSMediaKeyType(keyName, webCode string) (int, bool) {
	for _, raw := range []string{keyName, webCode} {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "audiovolumeup", "volumeup":
			return 0, true // NX_KEYTYPE_SOUND_UP
		case "audiovolumedown", "volumedown":
			return 1, true // NX_KEYTYPE_SOUND_DOWN
		case "brightnessup":
			return 2, true // NX_KEYTYPE_BRIGHTNESS_UP
		case "brightnessdown":
			return 3, true // NX_KEYTYPE_BRIGHTNESS_DOWN
		case "audiovolumemute", "volumemute", "mute":
			return 7, true // NX_KEYTYPE_MUTE
		case "mediaplaypause", "playpause":
			return 16, true // NX_KEYTYPE_PLAY
		case "mediatracknext", "medianexttrack", "nexttrack":
			return 17, true // NX_KEYTYPE_NEXT
		case "mediatrackprevious", "mediaprevioustrack", "previoustrack":
			return 18, true // NX_KEYTYPE_PREVIOUS
		}
	}
	return 0, false
}
func classifyScreencaptureError(msg string) error {
	low := strings.ToLower(msg)
	if strings.Contains(low, "signal: killed") || strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timed out") {
		return fmt.Errorf("%w: screencapture timed out: %s", ErrCaptureStalled, msg)
	}
	if strings.Contains(low, "could not create image") || strings.Contains(low, "permission") || strings.Contains(low, "not permitted") {
		return fmt.Errorf("%w: %s", ErrScreenRecordingDenied, msg)
	}
	return fmt.Errorf("screencapture failed: %s", msg)
}
