//go:build cgo && !purego && (arm64 || amd64)

package terminal

import (
	"strings"
	"testing"
)

func TestCXXTerminalSanitizeSIMDParity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
	}{
		{"clean_large_ascii", strings.TrimSuffix(strings.Repeat("[INFO] compiling package bot-hub/internal/desktop/stream_hub.go (elapsed=12ms)\n", 120), "\n")},
		{"clean_large_utf8_cjk", strings.TrimSuffix(strings.Repeat("构建成功：正在同步多端快照与远程桌面帧缓冲区（耗时 12ms）\n\n", 80), "\n\n")},
		{"clean_with_tabs", strings.TrimSuffix(strings.Repeat("col1\tcol2\tcol3\tvalue_1234567890\n", 100), "\n")},
		{"dirty_trailing_space", strings.Repeat("clean line content without ansi", 25) + " \nnext line"},
		{"dirty_triple_newline", strings.Repeat("clean line content without ansi\n", 20) + "\n\nfinal line"},
		{"dirty_del_0x7f", strings.Repeat("clean line content without ansi\n", 20) + "abc\x7fdef"},
		{"dirty_csi_crlf_spaces", strings.Repeat("\x1b[32m[OK]\x1b[0m \x1b[1mbot-hub/internal/desktop/stream_hub.go\x1b[0m: compiled in 12ms   \r\n\r\n\r\n", 80)},
		{"dirty_cr_overwrite_progress", strings.Repeat("Downloading 10%\rDownloading 55%\rDownloading 100%   \r\n", 60)},
		{"dirty_utf8_backspaces_no_esc", strings.Repeat("测试中文ABC\b\b\b\b\b新内容   \r\n", 60)},
		{"dirty_utf8_backspaces_with_esc", strings.Repeat("\x1b[36m测试中文\x1b[0mABC\b\b\b\b\b新内容   \r\n", 60)},
		{"dirty_osc_bel_and_st", strings.Repeat("\x1b]0;Window Title\x07line body \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\\n", 50)},
		{"dirty_multiline_osc_fallback", strings.Repeat("header line\n", 60) + "before\x1b]0;multi\nline title\x07after\n" + strings.Repeat("footer line\n", 20)},
		{"dirty_dcs_and_charset", strings.Repeat("\x1bP1$r0m\x1b\\\x1b(B\x1b#8normal text\x01\x02\tkept tab   \n", 50)},
		{"dirty_long_single_line_over_4kb", "\x1b[33m" + strings.Repeat("A", 6000) + "\x1b[0m   \r\nsecond line"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotClean := isAlreadyCleanANSI(tc.in)
			wantClean := isAlreadyCleanANSIGo(tc.in)
			if gotClean != wantClean {
				t.Fatalf("isAlreadyCleanANSI mismatch: got %v, want %v (len=%d)", gotClean, wantClean, len(tc.in))
			}

			gotOut, gotOK := stripANSISinglePass(tc.in)
			wantOut, wantOK := stripANSISinglePassGo(tc.in)
			if gotOK != wantOK || gotOut != wantOut {
				t.Fatalf("stripANSISinglePass mismatch:\ngotOK=%v wantOK=%v\ngotLen=%d wantLen=%d", gotOK, wantOK, len(gotOut), len(wantOut))
			}

			// Full StripANSI end-to-end check (including fallback path).
			fullGot := StripANSI(tc.in)
			var fullWant string
			if wantClean {
				fullWant = tc.in
			} else if wantOK {
				fullWant = wantOut
			} else {
				fullWant = stripANSIFallback(tc.in)
			}
			if fullGot != fullWant {
				t.Fatalf("StripANSI full mismatch: len got=%d want=%d", len(fullGot), len(fullWant))
			}
		})
	}
}

func BenchmarkStripANSI256KB_Compare(b *testing.B) {
	cleanLine := "[INFO] compiling package bot-hub/internal/desktop/stream_hub.go (elapsed=12ms)\n"
	cleanRaw := strings.TrimSuffix(strings.Repeat(cleanLine, (256*1024)/len(cleanLine)), "\n")

	dirtyLine := "\x1b[32m[OK]\x1b[0m \x1b[1mbot-hub/internal/desktop/stream_hub.go\x1b[0m: compiled in 12ms   \r\n"
	dirtyRaw := strings.Repeat(dirtyLine, (256*1024)/len(dirtyLine))

	b.Run("Clean256KB_PureGo", func(b *testing.B) {
		b.SetBytes(int64(len(cleanRaw)))
		for i := 0; i < b.N; i++ {
			if !isAlreadyCleanANSIGo(cleanRaw) {
				b.Fatal("expected clean")
			}
		}
	})
	b.Run("Clean256KB_CXX20_SIMD", func(b *testing.B) {
		b.SetBytes(int64(len(cleanRaw)))
		for i := 0; i < b.N; i++ {
			if !isAlreadyCleanANSI(cleanRaw) {
				b.Fatal("expected clean")
			}
		}
	})
	b.Run("Dirty256KB_PureGo", func(b *testing.B) {
		b.SetBytes(int64(len(dirtyRaw)))
		for i := 0; i < b.N; i++ {
			out, ok := stripANSISinglePassGo(dirtyRaw)
			if !ok || out == "" {
				b.Fatal("unexpected fail")
			}
		}
	})
	b.Run("Dirty256KB_CXX20_SIMD", func(b *testing.B) {
		b.SetBytes(int64(len(dirtyRaw)))
		for i := 0; i < b.N; i++ {
			out, ok := stripANSISinglePass(dirtyRaw)
			if !ok || out == "" {
				b.Fatal("unexpected fail")
			}
		}
	})
}
