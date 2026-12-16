//go:build linux

package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func resolveLinuxX11Env(extraEnv []string) (display, xauthPath string, effectiveExtra []string) {
	effectiveExtra = append([]string(nil), extraEnv...)
	if display = strings.TrimSpace(envValue(extraEnv, "DISPLAY")); display == "" {
		display = strings.TrimSpace(os.Getenv("DISPLAY"))
	}
	if display == "" {
		display = detectLinuxX11Display()
	}
	if envValue(effectiveExtra, "DISPLAY") == "" && display != "" {
		effectiveExtra = append(effectiveExtra, "DISPLAY="+display)
	}
	if xauthPath = strings.TrimSpace(envValue(extraEnv, "XAUTHORITY")); xauthPath == "" {
		xauthPath = strings.TrimSpace(os.Getenv("XAUTHORITY"))
	}
	if xauthPath == "" && envValue(extraEnv, "DISPLAY") == "" {
		xauthPath = detectLinuxXAuthority()
	}
	if envValue(effectiveExtra, "XAUTHORITY") == "" && xauthPath != "" {
		effectiveExtra = append(effectiveExtra, "XAUTHORITY="+xauthPath)
	}
	return display, xauthPath, effectiveExtra
}
func detectLinuxX11Display() string {
	entries, err := os.ReadDir("/tmp/.X11-unix")
	if err != nil {
		return ":0"
	}
	var nums []int
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "X") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(name, "X")); err == nil && n >= 0 {
			nums = append(nums, n)
		}
	}
	if len(nums) == 0 {
		return ":0"
	}
	sort.Ints(nums)
	return fmt.Sprintf(":%d", nums[0])
}
func detectLinuxXAuthority() string {
	readable := func(p string) bool {
		if p == "" {
			return false
		}
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			return false
		}
		f, err := os.Open(p)
		if err != nil {
			return false
		}
		_ = f.Close()
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p := filepath.Join(home, ".Xauthority"); readable(p) {
			return p
		}
	}
	uid, runtimeDir := os.Getuid(), strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	zzSet(runtimeDir == "", &runtimeDir, fmt.Sprintf("/run/user/%d", uid))
	candidates := []string{filepath.Join(runtimeDir, "gdm", "Xauthority"), filepath.Join(runtimeDir, "Xauthority")}
	for _, p := range candidates {
		if readable(p) {
			return p
		}
	}
	for _, pattern := range []string{filepath.Join(runtimeDir, ".mutter-Xwaylandauth.*"), filepath.Join(runtimeDir, "xauth_*")} {
		if matches, err := filepath.Glob(pattern); err == nil {
			sort.Strings(matches)
			for _, m := range matches {
				if readable(m) {
					return m
				}
			}
		}
	}
	return ""
}

type linuxX11Pool struct {
	mu       sync.Mutex
	sessions map[string]*x11Session
}

var globalLinuxX11Pool = &linuxX11Pool{sessions: make(map[string]*x11Session)}

func dialLinuxX11(ctx context.Context, target x11DisplayTarget) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, target.Network, target.Address)
	if err == nil {
		return conn, nil
	}
	if target.Network == "unix" && strings.HasPrefix(target.Address, "/") {
		if absConn, absErr := dialer.DialContext(ctx, "unix", "\x00"+target.Address); absErr == nil {
			return absConn, nil
		}
	}
	return nil, err
}
func (p *linuxX11Pool) get(ctx context.Context, display, xauthPath string) (*x11Session, error) {
	key := display + "\x00" + xauthPath
	p.mu.Lock()
	if existing := p.sessions[key]; existing != nil {
		p.mu.Unlock()
		return existing, nil
	}
	p.mu.Unlock()
	target, err := parseX11Display(display)
	if err != nil {
		return nil, err
	}
	conn, err := dialLinuxX11(ctx, target)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	authProto, authData := readXAuthorityFileCookie(xauthPath, host, target.DisplayNum)
	sess, err := newX11Session(ctx, conn, authProto, authData, target.ScreenNum)
	if err != nil {
		if authProto != "" {
			if conn2, derr := dialLinuxX11(ctx, target); derr == nil {
				if sess2, serr := newX11Session(ctx, conn2, "", nil, target.ScreenNum); serr == nil {
					sess, err = sess2, nil
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	p.mu.Lock()
	if existing := p.sessions[key]; existing != nil {
		p.mu.Unlock()
		_ = sess.Close()
		return existing, nil
	}
	p.sessions[key] = sess
	p.mu.Unlock()
	return sess, nil
}
func (p *linuxX11Pool) evict(display, xauthPath string, sess *x11Session) {
	key := display + "\x00" + xauthPath
	p.mu.Lock()
	if p.sessions[key] == sess {
		delete(p.sessions, key)
	}
	p.mu.Unlock()
	if sess != nil {
		_ = sess.Close()
	}
}
func x11DisplayDimensions(ctx context.Context, extraEnv []string) (int, int, bool) {
	display, xauthPath, _ := resolveLinuxX11Env(extraEnv)
	sess, err := globalLinuxX11Pool.get(ctx, display, xauthPath)
	if err != nil {
		return 0, 0, false
	}
	w, h, err := sess.Dimensions(ctx)
	if err != nil {
		globalLinuxX11Pool.evict(display, xauthPath, sess)
		if sess, err = globalLinuxX11Pool.get(ctx, display, xauthPath); err != nil {
			return 0, 0, false
		}
		if w, h, err = sess.Dimensions(ctx); err != nil {
			globalLinuxX11Pool.evict(display, xauthPath, sess)
			return 0, 0, false
		}
	}
	return w, h, w > 0 && h > 0
}
func injectLinuxNativeX11Input(ctx context.Context, extraEnv []string, ev UnifiedInput) error {
	display, xauthPath, effEnv := resolveLinuxX11Env(extraEnv)
	tryOnce := func() (*x11Session, error) {
		sess, err := globalLinuxX11Pool.get(ctx, display, xauthPath)
		if err != nil {
			return nil, err
		}
		if err = sess.InjectInput(ctx, ev); errors.Is(err, errX11NeedsClipboard) {
			if cerr := setLinuxClipboard(ctx, effEnv, ev.Text); cerr != nil {
				return sess, cerr
			}
			err = sess.PasteCtrlV(ctx)
		}
		return sess, err
	}
	sess, err := tryOnce()
	if err == nil {
		return nil
	}
	if sess == nil {
		return err
	}
	if strings.Contains(err.Error(), "unsupported ") {
		return err
	}
	globalLinuxX11Pool.evict(display, xauthPath, sess)
	sess2, err2 := tryOnce()
	if err2 != nil && sess2 != nil {
		globalLinuxX11Pool.evict(display, xauthPath, sess2)
	}
	return err2
}
func setLinuxClipboard(ctx context.Context, extraEnv []string, text string) error {
	env := mergeEnv(os.Environ(), extraEnv)
	runStdin := func(detachOutput bool, bin string, args ...string) error {
		path, err := exec.LookPath(bin)
		if err != nil {
			return err
		}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, path, args...)
		cmd.Env, cmd.Stdin = env, strings.NewReader(text)
		if detachOutput {
			if devNull, nerr := os.OpenFile(os.DevNull, os.O_WRONLY, 0); nerr == nil {
				defer devNull.Close()
				cmd.Stdout, cmd.Stderr = devNull, devNull
			}
			return cmd.Run()
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("%s failed: %s", bin, msg)
		}
		return nil
	}
	if envValue(env, "WAYLAND_DISPLAY") != "" {
		if err := runStdin(true, "wl-copy"); err == nil {
			return nil
		}
	}
	if err := runStdin(true, "xsel", "--clipboard", "--input"); err == nil {
		return nil
	}
	if err := runStdin(true, "xclip", "-selection", "clipboard", "-in"); err == nil {
		return nil
	}
	return errors.New("no clipboard tool available (install xclip, xsel, or wl-copy)")
}
func injectLinuxXdotoolInput(ctx context.Context, extraEnv []string, ev UnifiedInput) error {
	bin, err := exec.LookPath("xdotool")
	if err != nil {
		return err
	}
	_, _, effEnv := resolveLinuxX11Env(extraEnv)
	env := mergeEnv(os.Environ(), effEnv)
	run := func(args ...string) error {
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, bin, args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return errors.New(msg)
		}
		return nil
	}
	kind, x, y, hasXY := normalizeInputKind(ev.Kind), 0, 0, ev.X != nil && ev.Y != nil
	if hasXY {
		x, y = int(math.Round(*ev.X)), int(math.Round(*ev.Y))
	}
	btnStr := func(b string) (string, error) {
		switch normalizeMouseButton(b) {
		case "left":
			return "1", nil
		case "middle":
			return "2", nil
		case "right":
			return "3", nil
		case "back":
			return "8", nil
		case "forward":
			return "9", nil
		default:
			return "", fmt.Errorf("unsupported mouse button %q", b)
		}
	}
	switch kind {
	case "blur", "release_all":
		return nil
	case "move":
		if ev.Relative {
			dx, dy := int(math.Round(ev.DX)), int(math.Round(ev.DY))
			if dx == 0 && ev.DeltaX != 0 {
				dx = int(math.Round(ev.DeltaX))
			}
			if dy == 0 && ev.DeltaY != 0 {
				dy = int(math.Round(ev.DeltaY))
			}
			return run("mousemove_relative", "--", strconv.Itoa(dx), strconv.Itoa(dy))
		}
		if !hasXY {
			return nil
		}
		return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y))
	case "down":
		btn, err := btnStr(ev.Button)
		if err != nil {
			return err
		}
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "mousedown", btn)
		}
		return run("mousedown", btn)
	case "up":
		btn, err := btnStr(ev.Button)
		if err != nil {
			return err
		}
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "mouseup", btn)
		}
		return run("mouseup", btn)
	case "click":
		btn, err := btnStr(ev.Button)
		if err != nil {
			return err
		}
		repeat := ev.ClickCount
		zzSet(repeat <= 0, &repeat, 1)
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "click", "--repeat", strconv.Itoa(repeat), btn)
		}
		return run("click", "--repeat", strconv.Itoa(repeat), btn)
	case "double_click":
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "click", "--repeat", "2", "1")
		}
		return run("click", "--repeat", "2", "1")
	case "triple_click":
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "click", "--repeat", "3", "1")
		}
		return run("click", "--repeat", "3", "1")
	case "right_click":
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "click", "3")
		}
		return run("click", "3")
	case "middle_click":
		if hasXY {
			return run("mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y), "click", "2")
		}
		return run("click", "2")
	case "drag":
		btn, err := btnStr(ev.Button)
		if err != nil {
			return err
		}
		var args []string
		if ev.FromX != nil && ev.FromY != nil {
			args = append(args, "mousemove", "--sync", strconv.Itoa(int(math.Round(*ev.FromX))), strconv.Itoa(int(math.Round(*ev.FromY))))
		}
		args = append(args, "mousedown", btn)
		ex, ey := ev.ToX, ev.ToY
		if ex == nil || ey == nil {
			ex, ey = ev.X, ev.Y
		}
		if ex != nil && ey != nil {
			args = append(args, "mousemove", "--sync", strconv.Itoa(int(math.Round(*ex))), strconv.Itoa(int(math.Round(*ey))))
		}
		args = append(args, "mouseup", btn)
		return run(args...)
	case "wheel", "scroll":
		dy := ev.DY
		zzSet(dy == 0 && ev.DeltaY != 0, &dy, -ev.DeltaY*40)
		dx := ev.DX
		zzSet(dx == 0 && ev.DeltaX != 0, &dx, -ev.DeltaX*40)
		var args []string
		if hasXY {
			args = append(args, "mousemove", "--sync", strconv.Itoa(x), strconv.Itoa(y))
		}
		if dy != 0 {
			btn := "5"
			zzSet(dy < 0, &btn, "4")
			steps := int(math.Round(math.Abs(dy) / 40))
			steps = max(steps, 1)
			args = append(args, "click", "--repeat", strconv.Itoa(steps), btn)
		}
		if dx != 0 {
			btn := "7"
			zzSet(dx < 0, &btn, "6")
			steps := int(math.Round(math.Abs(dx) / 40))
			steps = max(steps, 1)
			args = append(args, "click", "--repeat", strconv.Itoa(steps), btn)
		}
		if len(args) == 0 {
			return nil
		}
		return run(args...)
	case "type", "text":
		if ev.Text == "" {
			return nil
		}
		return run("type", "--clearmodifiers", "--delay", "0", "--", ev.Text)
	case "key", "keydown", "shortcut":
		combo := buildXdotoolKeyCombo(ev)
		if combo == "" {
			return nil
		}
		if kind == "keydown" {
			return run("keydown", combo)
		}
		return run("key", "--clearmodifiers", combo)
	case "keyup":
		combo := buildXdotoolKeyCombo(ev)
		if combo == "" {
			return nil
		}
		return run("keyup", combo)
	case "gesture":
		switch strings.ToLower(strings.TrimSpace(ev.Gesture)) {
		case "pinch":
			if ev.Scale > 1.0 {
				return run("key", "ctrl+plus")
			}
			if ev.Scale > 0 && ev.Scale < 1.0 {
				return run("key", "ctrl+minus")
			}
			return nil
		case "rotate":
			if ev.Rotation > 0 {
				return run("key", "ctrl+r")
			}
			if ev.Rotation < 0 {
				return run("key", "ctrl+shift+r")
			}
			return nil
		case "swipe_left":
			return run("key", "alt+Left")
		case "swipe_right":
			return run("key", "alt+Right")
		case "mission_control", "app_expose":
			return run("key", "Super_L")
		default:
			return fmt.Errorf("unsupported gesture %q", ev.Gesture)
		}
	default:
		return fmt.Errorf("unsupported input event kind %q", ev.Kind)
	}
}
func buildLinuxKeyCombo(ev UnifiedInput) string {
	_, mainKey, mods := parseKeyCombo(ev.Key)
	zzSet(mainKey == "", &mainKey, strings.TrimSpace(ev.Code))
	evMods := effectiveInputModifiers(ev)
	ctrl, alt, shift, meta := mods.Ctrl || evMods.Ctrl, mods.Alt || evMods.Alt, mods.Shift || evMods.Shift, mods.Meta || evMods.Meta
	var parts []string
	if ctrl {
		parts = append(parts, "ctrl")
	}
	if alt {
		parts = append(parts, "alt")
	}
	if shift {
		parts = append(parts, "shift")
	}
	if meta {
		parts = append(parts, "super")
	}
	if mainKey != "" {
		parts = append(parts, mainKey)
	}
	return strings.Join(parts, "+")
}
func buildXdotoolKeyCombo(ev UnifiedInput) string {
	combo := buildLinuxKeyCombo(ev)
	if combo == "" {
		return ""
	}
	parts := strings.Split(combo, "+")
	for i, p := range parts {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			parts[i] = "ctrl"
		case "alt", "option":
			parts[i] = "alt"
		case "shift":
			parts[i] = "shift"
		case "super", "meta", "cmd", "command":
			parts[i] = "super"
		case "return", "enter":
			parts[i] = "Return"
		case "escape", "esc":
			parts[i] = "Escape"
		case "backspace":
			parts[i] = "BackSpace"
		case "delete", "del", "forwarddelete":
			parts[i] = "Delete"
		case "insert", "ins":
			parts[i] = "Insert"
		case "capslock":
			parts[i] = "Caps_Lock"
		case "printscreen":
			parts[i] = "Print"
		case "audiovolumeup", "volumeup":
			parts[i] = "XF86AudioRaiseVolume"
		case "audiovolumedown", "volumedown":
			parts[i] = "XF86AudioLowerVolume"
		case "audiovolumemute", "volumemute", "mute":
			parts[i] = "XF86AudioMute"
		case "mediaplaypause", "playpause":
			parts[i] = "XF86AudioPlay"
		case "mediatracknext", "medianexttrack", "nexttrack":
			parts[i] = "XF86AudioNext"
		case "mediatrackprevious", "mediaprevioustrack", "previoustrack":
			parts[i] = "XF86AudioPrev"
		case "tab":
			parts[i] = "Tab"
		case "space":
			parts[i] = "space"
		case "up", "arrowup":
			parts[i] = "Up"
		case "down", "arrowdown":
			parts[i] = "Down"
		case "left", "arrowleft":
			parts[i] = "Left"
		case "right", "arrowright":
			parts[i] = "Right"
		case "home":
			parts[i] = "Home"
		case "end":
			parts[i] = "End"
		case "pageup":
			parts[i] = "Page_Up"
		case "pagedown":
			parts[i] = "Page_Down"
		default:
			parts[i] = strings.TrimSpace(p)
		}
	}
	return strings.Join(parts, "+")
}
