package node

import (
	"bot-hub/internal/desktop"
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestNodeDesktopErrorCodeLockedAndAsleep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		want string
	}{
		{err: desktop.ErrScreenLocked, want: "screen_locked"},
		{err: fmt.Errorf("display unavailable: %w", desktop.ErrScreenLocked), want: "screen_locked"},
		{err: desktop.ErrDisplayAsleep, want: "display_asleep"},
		{err: fmt.Errorf("display unavailable: %w", desktop.ErrDisplayAsleep), want: "display_asleep"},
		{err: desktop.ErrScreenRecordingDenied, want: "screen_recording_denied"},
	}
	for _, tc := range cases {
		if got := nodeDesktopErrorCode(tc.err); got != tc.want {
			t.Fatalf("nodeDesktopErrorCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestExecDesktopThumbStructuredLockedAndAsleep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		err        error
		wantCode   string
		wantLocked bool
		wantAsleep bool
	}{
		{
			name:       "screen_locked",
			err:        desktop.ErrScreenLocked,
			wantCode:   "screen_locked",
			wantLocked: true,
			wantAsleep: false,
		},
		{
			name:       "display_asleep",
			err:        desktop.ErrDisplayAsleep,
			wantCode:   "display_asleep",
			wantLocked: false,
			wantAsleep: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &Agent{}
			a.SetDesktopTestHooks(&NodeDesktopTestHooks{
				Frame: func(context.Context, string, string, int, int) (*desktop.FrameResult, error) {
					return nil, tc.err
				},
			})
			res := a.execDesktop(t.Context(), "desktop_thumb", json.RawMessage(`{"maxDim":640,"quality":62}`))
			if !res.OK {
				t.Fatalf("expected structured OK result for %s, got err=%q", tc.name, res.Error)
			}
			var payload struct {
				Locked bool   `json:"locked"`
				Asleep bool   `json:"asleep"`
				Code   string `json:"code"`
				Error  string `json:"error"`
			}
			if err := json.Unmarshal([]byte(res.Output), &payload); err != nil {
				t.Fatalf("unmarshal output %q: %v", res.Output, err)
			}
			if payload.Code != tc.wantCode || payload.Locked != tc.wantLocked || payload.Asleep != tc.wantAsleep {
				t.Fatalf("got payload=%+v, want code=%q locked=%v asleep=%v", payload, tc.wantCode, tc.wantLocked, tc.wantAsleep)
			}
		})
	}
}
