package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

const (
	EnvVirtualDisplayID     = "PEBBLE_VIRTUAL_DISPLAY_ID"
	EnvVirtualDisplayBounds = "PEBBLE_VIRTUAL_DISPLAY_BOUNDS"
)

var ErrWindowBorrowUnsupported = errors.New("window borrowing is only supported on macOS virtual displays")

type BorrowedWindow struct {
	ID         string  `json:"id"`
	PID        int     `json:"pid"`
	WindowID   uint32  `json:"windowId"`
	App        string  `json:"app"`
	Title      string  `json:"title,omitempty"`
	DisplayID  uint32  `json:"displayId"`
	OrigX      float64 `json:"origX"`
	OrigY      float64 `json:"origY"`
	OrigWidth  float64 `json:"origWidth"`
	OrigHeight float64 `json:"origHeight"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
}

type windowBorrower interface {
	DisplayID() uint32
	BorrowWindow(ctx context.Context, app string, windowID uint32) (*BorrowedWindow, error)
	ReturnWindow(ctx context.Context, id string) error
	ReturnAllWindows(ctx context.Context) error
	BorrowedWindows() []BorrowedWindow
}

// ephemeralVirtualBackend is implemented by virtual display backends (such as
// macOS CGVirtualDisplay) that attach a virtual monitor to the user's live
// desktop session and should be destroyed immediately once all leases and
// borrowed windows are returned.
type ephemeralVirtualBackend interface {
	Ephemeral() bool
}

func envLookup(extraEnv []string, key string) string {
	prefix := key + "="
	for _, kv := range extraEnv {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(kv, prefix))
		}
	}
	return ""
}

func virtualDisplayIDFromEnv(extraEnv []string) uint32 {
	raw := envLookup(extraEnv, EnvVirtualDisplayID)
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

func parseWindowIDUint32(raw string) uint32 {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "w-")
	if s == "" {
		return 0
	}
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

type nativeDisplayIDKey struct{}

func withNativeDisplayID(ctx context.Context, displayID uint32) context.Context {
	if ctx == nil || displayID == 0 {
		return ctx
	}
	return context.WithValue(ctx, nativeDisplayIDKey{}, displayID)
}

func nativeDisplayIDFromContext(ctx context.Context) uint32 {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(nativeDisplayIDKey{}).(uint32); ok {
		return v
	}
	return 0
}
