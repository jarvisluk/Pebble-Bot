package harness

import (
	"bot-hub/internal/config"
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaCapabilitiesAllRegisteredHarnesses(t *testing.T) {
	t.Parallel()
	reg := NewDefaultRegistry(&config.HubConfig{})
	for _, h := range reg.All() {
		caps := MediaCapabilitiesOf(h)
		tbLazyF(t, caps.ImageDelivery == "" || caps.ImageDelivery == ImageDeliveryNone, "harness %q missing ImageDelivery capability: %+v", func() []any { return []any{h.Kind(), caps} })
		tbLazyF(t, caps.effectiveMaxDimension() <= 0 || caps.effectiveMaxImages() <= 0, "harness %q invalid media limits: %+v", func() []any { return []any{h.Kind(), caps} })
	}
	claudeCaps := MediaCapabilitiesOf(NewClaudeHarness())
	tbFailIf(t, !claudeCaps.SupportsNativeDocument("application/pdf"), "expected Claude to support native PDF: %+v", claudeCaps)
}
func TestPrepareImageBytesResizesAndStripsEXIF(t *testing.T) {
	t.Parallel()
	dir, img := t.TempDir(), image.NewRGBA(image.Rect(0, 0, 640, 320))
	for y := 0; y < 320; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+640*4]
		gy := uint8(y % 256)
		for x := 0; x < 640; x++ {
			i := x * 4
			row[i], row[i+1], row[i+2], row[i+3] = uint8(x%256), gy, 120, 255
		}
	}
	var jpgBuf bytes.Buffer
	tbMustf(t, jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 92}), "jpeg.Encode: %v")
	raw, exifSegment := jpgBuf.Bytes(), []byte{0xff, 0xe1, 0x00, 0x0c, 'E', 'x', 'i', 'f', 0, 0, 'G', 'P', 'S', '!'}
	withEXIF := make([]byte, 0, len(raw)+len(exifSegment))
	withEXIF = append(withEXIF, raw[:2]...)
	withEXIF = append(withEXIF, exifSegment...)
	withEXIF = append(withEXIF, raw[2:]...)
	tbFailNowIf(t, !jpegHasEXIF(withEXIF), "expected test JPEG to contain EXIF segment")
	imgPath := filepath.Join(dir, "huge.jpg")
	tbMustf(t, os.WriteFile(imgPath, withEXIF, 0o644), "WriteFile: %v")
	derived, mt := tbVal2(PrepareImageBytesForModel(imgPath, "image/jpeg", 320, 512<<10))(t, "PrepareImageBytesForModel: %v")
	tbFailIf(t, mt != "image/jpeg", "mime = %q, want image/jpeg", mt)
	tbFailNowIf(t, jpegHasEXIF(derived), "expected EXIF segment to be stripped in derived image")
	cfg, _ := tbVal2(image.DecodeConfig(bytes.NewReader(derived)))(t, "DecodeConfig: %v")
	tbFailIf(t, cfg.Width > 320 || cfg.Height > 320, "derived dimensions = %dx%d, want <= 320", cfg.Width, cfg.Height)
	tbFailIf(t, int64(len(derived)) > 512<<10, "derived size = %d, want <= 512 KiB", len(derived))
}
func TestRenderThumbnailJPEG(t *testing.T) {
	t.Parallel()
	dir, img := t.TempDir(), image.NewRGBA(image.Rect(0, 0, 400, 200))
	p := filepath.Join(dir, "sample.png")
	var buf bytes.Buffer
	tbMustf(t, png.Encode(&buf, img), "png.Encode: %v")
	tbMustf(t, os.WriteFile(p, buf.Bytes(), 0o644), "WriteFile: %v")
	thumb, mt := tbVal2(RenderThumbnailJPEG(p, "image/png", 160))(t, "RenderThumbnailJPEG: %v")
	tbFailIf(t, mt != "image/jpeg", "mime = %q, want image/jpeg", mt)
	cfg, _ := tbVal2(image.DecodeConfig(bytes.NewReader(thumb)))(t, "DecodeConfig: %v")
	tbFailIf(t, cfg.Width != 160 || cfg.Height != 80, "thumb dims = %dx%d, want 160x80", cfg.Width, cfg.Height)
}
func TestAppendAttachmentContextWithCapsStructured(t *testing.T) {
	t.Parallel()
	caps := NewClaudeHarness().MediaCapabilities()
	out := AppendAttachmentContextWithCaps("Check these", []Attachment{{ID: "med_1.png", Kind: "image", Name: "shot.png", MimeType: "image/png", Path: "/tmp/att/med_1-shot.png", Size: 3 << 20, Width: 2560, Height: 1440}, {ID: "med_2.pdf", Kind: "file", Name: "report.pdf", MimeType: "application/pdf", Path: "/tmp/att/med_2-report.pdf", Size: 2 << 20, Summary: "12 pages"}}, caps)
	for _, want := range []string{"[Attached files]", "shot.png", "2560x1440", "image preview attached", "report.pdf", "12 pages", "native document attached", "/tmp/att/med_2-report.pdf"} {
		tbFailIf(t, !strings.Contains(out, want), "output missing %q:\n%s", want, out)
	}
}
func TestAppendAttachmentContextWithCapsAttachmentOnly(t *testing.T) {
	t.Parallel()
	out := AppendAttachmentContextWithCaps("", []Attachment{{ID: "med_1.md", Kind: "file", Name: "pasted.md", MimeType: "text/markdown; charset=utf-8", Path: "/tmp/att/med_1-pasted.md", Size: 2048, Summary: "42 lines"}}, MediaCapabilities{})
	for _, want := range []string{DefaultAttachmentOnlyPrompt, "[Attached files]", "pasted.md", "text/markdown; charset=utf-8", "42 lines", "/tmp/att/med_1-pasted.md"} {
		tbFailIf(t, !strings.Contains(out, want), "output missing %q:\n%s", want, out)
	}
}
func TestPoolEnvDigestIgnoresReadOnlyPaths(t *testing.T) {
	t.Parallel()
	base, withRO, withRODup := RunOptions{Bot: config.BotConfig{ID: "b1"}}, RunOptions{Bot: config.BotConfig{ID: "b1"}, ReadOnlyPaths: []string{"/tmp/run-att/b1"}}, RunOptions{Bot: config.BotConfig{ID: "b1"}, ReadOnlyPaths: []string{"/tmp/run-att/b1", "/tmp/run-att/b1"}}
	tbFailNowIf(t, poolEnvDigest(base) != poolEnvDigest(withRO), "expected poolEnvDigest to ignore ReadOnlyPaths so attachment turns do not thrash pooled processes")
	tbFailNowIf(t, poolEnvDigest(withRO) != poolEnvDigest(withRODup), "expected deduplicated ReadOnlyPaths to produce identical digest")
}
func TestClaudeProcCoversReadOnlyPaths(t *testing.T) {
	t.Parallel()
	p := &claudeProc{readOnlyPaths: map[string]struct{}{"/tmp/run-att/b1": {}, "/tmp/run-att/b2": {}}}
	tbFailNowIf(t, !p.coversReadOnlyPaths(nil), "expected empty ReadOnlyPaths to reuse existing claudeProc")
	tbFailNowIf(t, !p.coversReadOnlyPaths([]string{" /tmp/run-att/b1 ", ""}), "expected subset ReadOnlyPaths to reuse existing claudeProc")
	tbFailNowIf(t, p.coversReadOnlyPaths([]string{"/tmp/run-att/b1", "/tmp/run-att/b3"}), "expected ungranted ReadOnlyPath to require respawn")
}
func TestACPMCPServersDeterministicEnvOrder(t *testing.T) {
	t.Parallel()
	opts := RunOptions{MCPCommand: []string{"pebble-mcp", "--stdio"}, MCPEnv: map[string]string{"Z_KEY": "3", "A_KEY": "1", "M_KEY": "2"}}
	servers := acpMCPServers(opts)
	tbFailIf(t, len(servers) != 1, "servers len = %d, want 1", len(servers))
	srv, ok := servers[0].(map[string]any)
	tbLazyF(t, !ok, "unexpected server entry type: %T", func() []any { return []any{servers[0]} })
	env, ok := srv["env"].([]map[string]string)
	tbLazyF(t, !ok || len(env) != 3, "unexpected env slice: %#v", func() []any { return []any{srv["env"]} })
	want := []string{"A_KEY", "M_KEY", "Z_KEY"}
	for i, key := range want {
		tbFailIf(t, env[i]["name"] != key, "env[%d].name = %q, want %q (full=%v)", i, env[i]["name"], key, env)
	}
}
func TestSameACPModelID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		applied, requested string
		want               bool
	}{{"gemini-4-neon-high", "gemini-4-neon-high", true}, {"google/gemini-4-neon-high", "gemini-4-neon-high", true}, {"gemini-4-neon-high", "google/gemini-4-neon-high", true}, {"GOOGLE/Gemini-4-Neon-High", "gemini-4-neon-high", true}, {"gemini-4-neon-medium", "gemini-4-neon-high", false}, {"", "gemini-4-neon-high", false}, {"gemini-4-neon-high", "", false}}
	for _, tc := range cases {
		if got := sameACPModelID(tc.applied, tc.requested); got != tc.want {
			t.Fatalf("sameACPModelID(%q, %q) = %v, want %v", tc.applied, tc.requested, got, tc.want)
		}
	}
}
