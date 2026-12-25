package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	desktopWindowDefaultWidth  = 1100
	desktopWindowDefaultHeight = 760
	desktopWindowMinWidth      = 680
	desktopWindowMinHeight     = 520
	desktopWindowStateFileName = "window-state.json"
	defaultWindowStateSaveWait = 250 * time.Millisecond
)

type desktopWindowState struct {
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	HasPosition bool   `json:"hasPosition,omitempty"`
	Maximised   bool   `json:"maximised,omitempty"`
	ScreenID    string `json:"screenId,omitempty"`
}

type windowGeometrySnapshot struct {
	X          int
	Y          int
	Width      int
	Height     int
	Minimised  bool
	Maximised  bool
	Fullscreen bool
	ScreenID   string
}

type desktopWindowStateStore struct {
	mu        sync.Mutex
	dir       string
	state     desktopWindowState
	hasSaved  bool
	loaded    bool
	dirty     bool
	saveWait  time.Duration
	saveTimer *time.Timer
	stopped   bool
}

func newDesktopWindowStateStore(dir string) *desktopWindowStateStore {
	return &desktopWindowStateStore{
		dir:      dir,
		saveWait: defaultWindowStateSaveWait,
	}
}

func (s *desktopWindowStateStore) filePath() string {
	if s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, desktopWindowStateFileName)
}

func (s *desktopWindowStateStore) Load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return
	}
	s.loaded = true
	p := s.filePath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var st desktopWindowState
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	if !isValidWindowSize(st.Width, st.Height) {
		return
	}
	s.state = st
	s.hasSaved = true
}

func isValidWindowSize(w, h int) bool {
	return w >= 320 && h >= 240 && w <= 16384 && h <= 16384
}

func isReasonableWindowCoord(x, y int) bool {
	return x > -16384 && y > -16384 && x < 32768 && y < 32768
}

// Capture updates the remembered window geometry from a live window snapshot.
// Minimised and fullscreen states are ignored so normal bounds are never clobbered
// by iconic (-32000,-32000) or fullscreen coordinates. Maximised windows retain
// their last known normal (restored) bounds while updating Maximised=true.
func (s *desktopWindowStateStore) Capture(snap windowGeometrySnapshot, flushNow bool) bool {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return false
	}
	if !s.loaded {
		s.mu.Unlock()
		s.Load()
		s.mu.Lock()
		if s.stopped {
			s.mu.Unlock()
			return false
		}
	}
	if snap.Minimised || snap.Fullscreen {
		s.mu.Unlock()
		return false
	}

	next := s.state
	changed := false
	if snap.Maximised {
		if !s.hasSaved || !isValidWindowSize(next.Width, next.Height) {
			next.Width = desktopWindowDefaultWidth
			next.Height = desktopWindowDefaultHeight
		}
		if !next.Maximised || !s.hasSaved {
			next.Maximised = true
			changed = true
		}
		if snap.ScreenID != "" && next.ScreenID != snap.ScreenID {
			next.ScreenID = snap.ScreenID
			changed = true
		}
	} else {
		if !isValidWindowSize(snap.Width, snap.Height) {
			s.mu.Unlock()
			return false
		}
		if next.Width != snap.Width || next.Height != snap.Height || next.Maximised || !s.hasSaved {
			next.Width = snap.Width
			next.Height = snap.Height
			next.Maximised = false
			changed = true
		}
		if isReasonableWindowCoord(snap.X, snap.Y) {
			if !next.HasPosition || next.X != snap.X || next.Y != snap.Y {
				next.X = snap.X
				next.Y = snap.Y
				next.HasPosition = true
				changed = true
			}
		}
		if snap.ScreenID != "" && next.ScreenID != snap.ScreenID {
			next.ScreenID = snap.ScreenID
			changed = true
		}
	}

	if changed {
		s.state = next
		s.hasSaved = true
		s.dirty = true
	}

	if flushNow {
		if s.saveTimer != nil {
			s.saveTimer.Stop()
			s.saveTimer = nil
		}
		needWrite := s.dirty && s.hasSaved
		snapshot := s.state
		s.dirty = false
		s.mu.Unlock()
		if needWrite {
			_ = s.writeLockedSnapshot(snapshot)
		}
		return changed
	}

	if changed && s.filePath() != "" {
		if s.saveTimer != nil {
			s.saveTimer.Stop()
		}
		wait := s.saveWait
		if wait <= 0 {
			snapshot := s.state
			s.dirty = false
			s.mu.Unlock()
			_ = s.writeLockedSnapshot(snapshot)
			return true
		}
		s.saveTimer = time.AfterFunc(wait, func() {
			s.Flush()
		})
	}
	s.mu.Unlock()
	return changed
}

func (s *desktopWindowStateStore) Flush() {
	s.mu.Lock()
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	if !s.dirty || !s.hasSaved {
		s.mu.Unlock()
		return
	}
	snapshot := s.state
	s.dirty = false
	s.mu.Unlock()
	_ = s.writeLockedSnapshot(snapshot)
}

func (s *desktopWindowStateStore) Stop() {
	s.Flush()
	s.mu.Lock()
	s.stopped = true
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
	s.mu.Unlock()
}

func (s *desktopWindowStateStore) State() (desktopWindowState, bool) {
	s.Load()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.hasSaved
}

func (s *desktopWindowStateStore) writeLockedSnapshot(st desktopWindowState) error {
	p := s.filePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func screenWorkArea(sc *application.Screen) application.Rect {
	if sc == nil {
		return application.Rect{}
	}
	if !sc.WorkArea.IsEmpty() {
		return sc.WorkArea
	}
	if !sc.Bounds.IsEmpty() {
		return sc.Bounds
	}
	if sc.Size.Width > 0 && sc.Size.Height > 0 {
		return application.Rect{X: sc.X, Y: sc.Y, Width: sc.Size.Width, Height: sc.Size.Height}
	}
	return application.Rect{}
}

func rectIntersectionArea(a, b application.Rect) int64 {
	left := max(a.X, b.X)
	top := max(a.Y, b.Y)
	right := min(a.X+a.Width, b.X+b.Width)
	bottom := min(a.Y+a.Height, b.Y+b.Height)
	if right <= left || bottom <= top {
		return 0
	}
	return int64(right-left) * int64(bottom-top)
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ApplyToOptions applies the saved window size, position, and monitor placement
// onto Wails WebviewWindowOptions with multi-monitor / unplugged-display clamping.
// Returns whether the caller should call win.Maximise() right after win.Show().
// (Keeping StartStateNormal here avoids Wails v3 Windows ordering where StartStateMaximised
// runs before setPosition and breaks restore bounds / monitor placement.)
func (s *desktopWindowStateStore) ApplyToOptions(opts *application.WebviewWindowOptions, screens []*application.Screen) bool {
	if opts == nil {
		return false
	}
	st, ok := s.State()
	if !ok {
		return false
	}

	minW := opts.MinWidth
	if minW <= 0 {
		minW = desktopWindowMinWidth
	}
	minH := opts.MinHeight
	if minH <= 0 {
		minH = desktopWindowMinHeight
	}

	validScreens := make([]*application.Screen, 0, len(screens))
	for _, sc := range screens {
		if sc != nil && !screenWorkArea(sc).IsEmpty() {
			validScreens = append(validScreens, sc)
		}
	}

	var primaryScreen *application.Screen
	for _, sc := range validScreens {
		if sc.IsPrimary {
			primaryScreen = sc
			break
		}
	}
	if primaryScreen == nil && len(validScreens) > 0 {
		primaryScreen = validScreens[0]
	}

	savedRect := application.Rect{
		X:      st.X,
		Y:      st.Y,
		Width:  st.Width,
		Height: st.Height,
	}

	var matchedScreen *application.Screen
	var bestArea int64
	if st.HasPosition {
		for _, sc := range validScreens {
			area := rectIntersectionArea(savedRect, screenWorkArea(sc))
			if area > bestArea {
				bestArea = area
				matchedScreen = sc
			}
		}
	}

	targetScreen := matchedScreen
	if targetScreen == nil && st.ScreenID != "" {
		for _, sc := range validScreens {
			if sc.ID == st.ScreenID {
				targetScreen = sc
				break
			}
		}
	}
	if targetScreen == nil {
		targetScreen = primaryScreen
	}

	width := st.Width
	height := st.Height
	if !isValidWindowSize(width, height) {
		width = desktopWindowDefaultWidth
		height = desktopWindowDefaultHeight
	}

	opts.StartState = application.WindowStateNormal

	if targetScreen != nil {
		wa := screenWorkArea(targetScreen)
		effMinW := min(minW, wa.Width)
		effMinH := min(minH, wa.Height)
		width = clampInt(width, effMinW, wa.Width)
		height = clampInt(height, effMinH, wa.Height)
		opts.Width = width
		opts.Height = height
		opts.Screen = targetScreen
		if matchedScreen != nil && st.HasPosition {
			clampedX := clampInt(st.X, wa.X, max(wa.X, wa.X+wa.Width-width))
			clampedY := clampInt(st.Y, wa.Y, max(wa.Y, wa.Y+wa.Height-height))
			opts.InitialPosition = application.WindowXY
			// Wails v3 interprets X/Y as relative to Screen.WorkArea origin across Windows, Linux, and macOS.
			opts.X = clampedX - wa.X
			opts.Y = clampedY - wa.Y
		} else {
			opts.InitialPosition = application.WindowCentered
			opts.X = 0
			opts.Y = 0
		}
		return st.Maximised
	}

	// Headless / unavailable screen list fallback.
	if width < minW {
		width = minW
	}
	if height < minH {
		height = minH
	}
	opts.Width = width
	opts.Height = height
	if st.HasPosition && isReasonableWindowCoord(st.X, st.Y) {
		opts.InitialPosition = application.WindowXY
		opts.X = st.X
		opts.Y = st.Y
	} else {
		opts.InitialPosition = application.WindowCentered
	}
	return st.Maximised
}

func snapshotFromWebviewWindow(win *application.WebviewWindow) windowGeometrySnapshot {
	if win == nil {
		return windowGeometrySnapshot{}
	}
	bounds := win.Bounds()
	var screenID string
	if sc, err := win.GetScreen(); err == nil && sc != nil {
		screenID = sc.ID
	}
	return windowGeometrySnapshot{
		X:          bounds.X,
		Y:          bounds.Y,
		Width:      bounds.Width,
		Height:     bounds.Height,
		Minimised:  win.IsMinimised(),
		Maximised:  win.IsMaximised(),
		Fullscreen: win.IsFullscreen(),
		ScreenID:   screenID,
	}
}
