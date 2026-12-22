package channel

import (
	"slices"
	"testing"
)

func TestLocalDesktopVideoCaps(t *testing.T) {
	cases := []struct {
		name      string
		goos      string
		hasFFmpeg bool
		want      []string
	}{
		{name: "darwin_without_ffmpeg", goos: "darwin", hasFFmpeg: false, want: []string{"ws_h264", "ws_hevc", "grid_thumb"}},
		{name: "windows_without_ffmpeg", goos: "windows", hasFFmpeg: false, want: []string{"grid_thumb"}},
		{name: "windows_with_ffmpeg", goos: "windows", hasFFmpeg: true, want: []string{"ws_h264", "ws_hevc", "grid_thumb"}},
		{name: "linux_without_ffmpeg", goos: "linux", hasFFmpeg: false, want: []string{"grid_thumb"}},
		{name: "linux_with_ffmpeg", goos: "linux", hasFFmpeg: true, want: []string{"ws_h264", "ws_hevc", "grid_thumb"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := localDesktopVideoCaps(tc.goos, func() bool { return tc.hasFFmpeg })
			if !slices.Equal(got, tc.want) {
				t.Fatalf("localDesktopVideoCaps(%q, %v) = %v, want %v", tc.goos, tc.hasFFmpeg, got, tc.want)
			}
		})
	}
}
