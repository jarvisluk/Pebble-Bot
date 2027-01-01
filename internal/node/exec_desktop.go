package node

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jarvisluk/pebble-kit/procutil"
)

func (a *Agent) execDesktop(ctx context.Context, action string, raw json.RawMessage) Result {
	var slotArgs struct {
		Slot string `json:"slot"`
	}
	zzIf(len(raw) > 0, func() { _ = json.Unmarshal(raw, &slotArgs) })
	a.deskMu.Lock()
	hooks := a.deskHooks
	a.deskMu.Unlock()
	jsonOut := func(v any, err error) Result {
		if err != nil {
			a.emitDiag("warn", "desktop", "node desktop action failed", map[string]string{"action": action, "slot": slotArgs.Slot, "err": err.Error()})
			return Result{OK: false, Error: err.Error()}
		}
		b, merr := json.Marshal(v)
		if merr != nil {
			return Result{OK: false, Error: merr.Error()}
		}
		return Result{OK: true, Output: string(b)}
	}
	if hooks != nil && hooks.Frame != nil {
		switch action {
		case "desktop_frame":
			var args struct {
				WindowID string `json:"windowId"`
				MaxDim   int    `json:"maxDim"`
				Quality  int    `json:"quality"`
			}
			_ = json.Unmarshal(raw, &args)
			fr, ferr := hooks.Frame(ctx, slotArgs.Slot, args.WindowID, args.MaxDim, args.Quality)
			return jsonOut(fr, ferr)
		case "desktop_thumb":
			var args struct {
				MaxDim          int    `json:"maxDim"`
				Quality         int    `json:"quality"`
				IfNoneMatchHash string `json:"ifNoneMatchHash"`
			}
			_ = json.Unmarshal(raw, &args)
			zzIf(args.MaxDim <= 0, func() { args.MaxDim = 640 })
			zzIf(args.Quality <= 0, func() { args.Quality = 62 })
			fr, ferr := hooks.Frame(ctx, slotArgs.Slot, "", args.MaxDim, args.Quality)
			if desktop.IsScreenLockedError(ferr) {
				return jsonOut(map[string]any{"locked": true, "asleep": false, "code": "screen_locked", "error": ferr.Error()}, nil)
			}
			if desktop.IsDisplayAsleepError(ferr) {
				return jsonOut(map[string]any{"asleep": true, "powerState": "asleep", "code": "display_asleep", "error": ferr.Error()}, nil)
			}
			if ferr != nil {
				return Result{OK: false, Error: ferr.Error()}
			}
			hash := desktop.FrameHash(fr.JPEGBase64)
			if args.IfNoneMatchHash != "" && hash == args.IfNoneMatchHash {
				return jsonOut(map[string]any{"unchanged": true, "hash": hash, "powerState": string(desktop.PowerRunning)}, nil)
			}
			return jsonOut(map[string]any{"jpegBase64": fr.JPEGBase64, "imageWidth": fr.ImageWidth, "imageHeight": fr.ImageHeight, "logicalX": fr.LogicalX, "logicalY": fr.LogicalY, "logicalWidth": fr.LogicalWidth, "logicalHeight": fr.LogicalHeight, "hash": hash, "powerState": string(desktop.PowerRunning), "timestamp": fr.Timestamp}, nil)
		}
	}
	if action == "desktop_virtual_slots" {
		slots := a.activeVirtualScreens()
		if slots == nil {
			slots = []NodeVirtualScreen{}
		}
		return jsonOut(map[string]any{"virtualScreens": slots}, nil)
	}
	var (
		eng *desktop.Engine
		err error
	)
	if strings.TrimSpace(slotArgs.Slot) == "" && (action == "desktop_status" || action == "desktop_permissions") {
		eng = a.desktopStatusEngine()
	} else {
		if strings.TrimSpace(slotArgs.Slot) != "" && action == "desktop_status" {
			if err := config.ValidateVirtualSlot(slotArgs.Slot); err != nil {
				return jsonOut(nil, err)
			}
			a.deskMu.Lock()
			pool := a.desk
			a.deskMu.Unlock()
			if pool == nil || pool.PeekSlot(slotArgs.Slot) == nil {
				statusEng := a.desktopStatusEngine()
				return jsonOut(&desktop.HostStatus{
					Platform:   runtime.GOOS,
					Supported:  statusEng != nil && statusEng.VirtualSupported(),
					Virtual:    true,
					PowerState: string(desktop.PowerStopped),
				}, nil)
			}
		}
		eng, err = a.desktopPool().ForSlot(slotArgs.Slot)
	}
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	switch action {
	case "desktop_status":
		st, err := eng.Status(ctx)
		return jsonOut(st, err)
	case "desktop_permissions":
		res, err := eng.Permissions(ctx)
		return jsonOut(res, err)
	case "desktop_permission_request":
		var args struct {
			Permission   string `json:"permission"`
			OpenSettings bool   `json:"openSettings"`
			Reset        bool   `json:"reset"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.Permission) == "" {
			return Result{OK: false, Error: "permission is required"}
		}
		res, err := eng.RequestPermissionWithOptions(ctx, desktop.PermissionRequestOptions{ID: args.Permission, OpenSettings: args.OpenSettings, Reset: args.Reset})
		return jsonOut(res, err)
	case "desktop_windows":
		wins, err := eng.Windows(ctx)
		zzIf(wins == nil, func() { wins = []desktop.WindowInfo{} })
		return jsonOut(map[string]any{"windows": wins}, err)
	case "desktop_focus":
		var args struct {
			App      string `json:"app"`
			WindowID string `json:"windowId"`
		}
		_ = json.Unmarshal(raw, &args)
		if err := eng.Focus(ctx, args.App, args.WindowID); err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		return Result{OK: true, Output: "focused"}
	case "desktop_frame":
		var args struct {
			WindowID string `json:"windowId"`
			MaxDim   int    `json:"maxDim"`
			Quality  int    `json:"quality"`
		}
		_ = json.Unmarshal(raw, &args)
		fr, err := eng.Frame(ctx, args.WindowID, args.MaxDim, args.Quality)
		return jsonOut(fr, err)
	case "desktop_thumb":
		var args struct {
			MaxDim          int    `json:"maxDim"`
			Quality         int    `json:"quality"`
			IfNoneMatchHash string `json:"ifNoneMatchHash"`
		}
		_ = json.Unmarshal(raw, &args)
		zzIf(args.MaxDim <= 0, func() { args.MaxDim = 640 })
		zzIf(args.Quality <= 0, func() { args.Quality = 62 })
		fr, hash, powerState, err := eng.FrameIfAwake(ctx, args.MaxDim, args.Quality)
		if errors.Is(err, desktop.ErrVirtualScreenAsleep) {
			return jsonOut(map[string]any{"asleep": true, "powerState": string(powerState)}, nil)
		}
		if desktop.IsScreenLockedError(err) {
			return jsonOut(map[string]any{"locked": true, "asleep": false, "code": "screen_locked", "error": err.Error()}, nil)
		}
		if desktop.IsDisplayAsleepError(err) {
			return jsonOut(map[string]any{"asleep": true, "powerState": "asleep", "code": "display_asleep", "error": err.Error()}, nil)
		}
		if err != nil {
			a.emitDiag("warn", "desktop", "node desktop_thumb failed", map[string]string{"slot": slotArgs.Slot, "err": err.Error()})
			return Result{OK: false, Error: err.Error()}
		}
		if args.IfNoneMatchHash != "" && hash == args.IfNoneMatchHash {
			return jsonOut(map[string]any{"unchanged": true, "hash": hash, "powerState": string(powerState)}, nil)
		}
		return jsonOut(map[string]any{"jpegBase64": fr.JPEGBase64, "imageWidth": fr.ImageWidth, "imageHeight": fr.ImageHeight, "logicalX": fr.LogicalX, "logicalY": fr.LogicalY, "logicalWidth": fr.LogicalWidth, "logicalHeight": fr.LogicalHeight, "hash": hash, "powerState": string(powerState), "timestamp": fr.Timestamp}, nil)
	case "desktop_input":
		var ev desktop.UnifiedInput
		if err := json.Unmarshal(raw, &ev); err != nil {
			return Result{OK: false, Error: "invalid input payload"}
		}
		if err := eng.SendInput(ctx, ev); err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		return Result{OK: true, Output: `{"ok":true}`}
	case "desktop_stream_set_input":
		var args struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.Unmarshal(raw, &args)
		if err := eng.SetStreamInput(ctx, args.Enabled); err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		return Result{OK: true, Output: `{"ok":true}`}
	case "desktop_setup":
		res, err := eng.Setup(ctx)
		return jsonOut(res, err)
	case "desktop_power":
		var args struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(raw, &args)
		st, err := eng.Power(ctx, args.Action)
		return jsonOut(st, err)
	default:
		return Result{OK: false, Error: "unknown desktop action"}
	}
}
func (a *Agent) takeScreenshot(ctx context.Context, raw json.RawMessage) Result {
	if !a.desktopEngine().VirtualActive() {
		if err := desktop.PhysicalDisplayUnavailableError(); err != nil {
			return Result{OK: false, Error: err.Error()}
		}
	}
	var args struct {
		MaxWidth int `json:"maxWidth"`
	}
	_ = json.Unmarshal(raw, &args)
	maxWidth := args.MaxWidth
	zzIf(maxWidth <= 0, func() { maxWidth = 1920 })
	tmpDir, err := os.MkdirTemp("", "pebble-shot-*")
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	defer os.RemoveAll(tmpDir)
	switch runtime.GOOS {
	case "darwin":
		pngPath := filepath.Join(tmpDir, "screen.png")
		capCmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-t", "png", pngPath)
		if out, err := capCmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			zzIf(msg == "", func() { msg = err.Error() })
			return Result{OK: false, Error: fmt.Sprintf("screencapture failed (check System Settings -> Privacy & Security -> Screen Recording for Pebble): %s", msg)}
		}
		jpgPath := filepath.Join(tmpDir, "screen.jpg")
		sipsCmd := exec.CommandContext(ctx, "/usr/bin/sips", "-Z", strconv.Itoa(maxWidth), "-s", "format", "jpeg", "-s", "formatOptions", "80", pngPath, "--out", jpgPath)
		if err := sipsCmd.Run(); err == nil {
			if data, rerr := os.ReadFile(jpgPath); rerr == nil && len(data) > 0 && len(data) <= maxScreenshotBytes {
				return Result{OK: true, MimeType: "image/jpeg", DataBase64: base64.StdEncoding.EncodeToString(data), Output: fmt.Sprintf("captured %d bytes (image/jpeg)", len(data))}
			}
		}
		data, err := os.ReadFile(pngPath)
		if err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		if len(data) > maxScreenshotBytes {
			return Result{OK: false, Error: fmt.Sprintf("screenshot too large (%d bytes)", len(data))}
		}
		return Result{OK: true, MimeType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(data), Output: fmt.Sprintf("captured %d bytes (image/png)", len(data))}
	case "windows":
		jpgPath := filepath.Join(tmpDir, "screen.jpg")
		ps := `
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$b = [System.Windows.Forms.SystemInformation]::VirtualScreen
$bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.CopyFromScreen($b.Left, $b.Top, 0, 0, $bmp.Size)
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
`
		c := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
		procutil.HideWindowNoConsole(c)
		c.Env = append(os.Environ(), "BOTHUB_SHOT_PATH="+jpgPath, "BOTHUB_SHOT_MAXW="+strconv.Itoa(maxWidth))
		if out, err := c.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			zzIf(msg == "", func() { msg = err.Error() })
			return Result{OK: false, Error: fmt.Sprintf("windows screenshot failed: %s", msg)}
		}
		data, err := os.ReadFile(jpgPath)
		if err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		if len(data) > maxScreenshotBytes {
			return Result{OK: false, Error: fmt.Sprintf("screenshot too large (%d bytes)", len(data))}
		}
		return Result{OK: true, MimeType: "image/jpeg", DataBase64: base64.StdEncoding.EncodeToString(data), Output: fmt.Sprintf("captured %d bytes (image/jpeg)", len(data))}
	case "linux":
		fr, err := a.desktopEngine().Frame(ctx, "", maxWidth, 80)
		if err != nil {
			return Result{OK: false, Error: fmt.Sprintf("linux screenshot failed: %v", err)}
		}
		return Result{OK: true, MimeType: "image/jpeg", DataBase64: fr.JPEGBase64, Output: fmt.Sprintf("captured %dx%d (image/jpeg)", fr.ImageWidth, fr.ImageHeight)}
	default:
		return Result{OK: false, Error: "screenshot is supported on macOS, Windows, and Linux nodes"}
	}
}
func (a *Agent) runOSAScript(ctx context.Context, raw json.RawMessage) Result {
	var args struct {
		Script   string `json:"script"`
		Language string `json:"language"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.Script) == "" {
		return Result{OK: false, Error: "script is required"}
	}
	out, err := RunOSAScript(ctx, args.Script, args.Language)
	if err != nil {
		return Result{OK: false, ExitCode: 1, Error: err.Error()}
	}
	return Result{OK: true, Output: out}
}
func RunOSAScript(ctx context.Context, script, language string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", errors.New("osascript is only supported on macOS")
	}
	var cmdArgs []string
	zzIf(strings.EqualFold(language, "JavaScript") || strings.EqualFold(language, "jxa"), func() { cmdArgs = append(cmdArgs, "-l", "JavaScript") })
	cmdArgs = append(cmdArgs, "-")
	c := exec.CommandContext(ctx, "/usr/bin/osascript", cmdArgs...)
	c.Stdin = strings.NewReader(script)
	buf := &limitedBuffer{limit: maxExecOutputBytes}
	c.Stdout, c.Stderr = buf, buf
	if err := c.Run(); err != nil {
		out := strings.TrimSpace(buf.String())
		zzIf(out == "", func() { out = err.Error() })
		return "", errors.New(out)
	}
	return strings.TrimRight(buf.String(), "\r\n"), nil
}
func (a *Agent) openTarget(ctx context.Context, raw json.RawMessage) Result {
	var args struct {
		Target string `json:"target"`
		App    string `json:"app"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid open args"}
	}
	if err := OpenTarget(ctx, args.Target, args.App, a.homeDir); err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	return Result{OK: true, Output: "opened"}
}
func isSafeDesktopOpenURL(target string) bool {
	if target = strings.TrimSpace(target); target == "" || strings.HasPrefix(target, "-") || strings.ContainsAny(target, "\x00\r\n\"") {
		return false
	}
	u, err := url.Parse(target)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https":
		return strings.HasPrefix(strings.ToLower(target), scheme+"://") && strings.TrimSpace(u.Host) != ""
	case "mailto":
		return strings.TrimSpace(u.Opaque) != "" || strings.TrimSpace(u.Path) != ""
	default:
		return false
	}
}
func hasBlockedOpenScheme(target string) (string, bool) {
	if len(target) >= 2 && ((target[0] >= 'a' && target[0] <= 'z') || (target[0] >= 'A' && target[0] <= 'Z')) && target[1] == ':' {
		if len(target) == 2 || target[2] == '\\' || target[2] == '/' {
			return "", false
		}
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme == "" {
		return "", false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https", "mailto":
		return "", false
	default:
		return scheme, true
	}
}
func OpenTarget(ctx context.Context, target, app, homeDir string) error {
	target, app = strings.TrimSpace(target), strings.TrimSpace(app)
	if target == "" && app == "" {
		return errors.New("target or app is required")
	}
	if strings.ContainsAny(target, "\x00\r\n") || strings.ContainsAny(app, "\x00\r\n") {
		return errors.New("control characters are not allowed in open arguments")
	}
	if strings.HasPrefix(app, "-") {
		return errors.New("app name must not start with '-'")
	}
	if target != "" {
		if strings.HasPrefix(target, "-") {
			return errors.New("target must not start with '-'")
		}
		if scheme, blocked := hasBlockedOpenScheme(target); blocked {
			return fmt.Errorf("unsupported URL scheme %q", scheme)
		}
		if !isSafeDesktopOpenURL(target) {
			if strings.Contains(target, "://") {
				return errors.New("invalid URL target")
			}
			target = expandHome(target, homeDir)
		}
	}
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		var cmdArgs []string
		zzIf(app != "", func() { cmdArgs = append(cmdArgs, "-a", app) })
		zzIf(target != "", func() { cmdArgs = append(cmdArgs, target) })
		c = exec.CommandContext(ctx, "/usr/bin/open", cmdArgs...)
	case "windows":
		if app != "" {
			var cmdArgs []string
			zzIf(target != "", func() { cmdArgs = append(cmdArgs, target) })
			c = exec.CommandContext(ctx, app, cmdArgs...)
		} else {
			if strings.ContainsRune(target, '"') {
				return errors.New("target contains invalid quote character")
			}
			c = exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", target)
			procutil.HideWindowNoConsole(c)
		}
	case "linux":
		if app != "" {
			var cmdArgs []string
			zzIf(target != "", func() { cmdArgs = append(cmdArgs, target) })
			c = exec.CommandContext(ctx, app, cmdArgs...)
		} else {
			c = exec.CommandContext(ctx, "xdg-open", target)
		}
	default:
		return errors.New("open is supported on macOS, Windows, and Linux")
	}
	if out, err := c.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		zzIf(msg == "", func() { msg = err.Error() })
		return errors.New(msg)
	}
	return nil
}
