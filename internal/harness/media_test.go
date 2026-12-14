package harness

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
)

func TestMediaCapabilitiesAllRegisteredHarnesses(t *testing.T) {
	t.Parallel()
	reg := NewDefaultRegistry(&config.HubConfig{})
	for _, h := range reg.All() {
		caps := MediaCapabilitiesOf(h)
		if caps.ImageDelivery == "" || caps.ImageDelivery == ImageDeliveryNone {
			t.Fatalf("harness %q missing ImageDelivery capability: %+v", h.Kind(), caps)
		}
		if caps.effectiveMaxDimension() <= 0 || caps.effectiveMaxImages() <= 0 {
			t.Fatalf("harness %q invalid media limits: %+v", h.Kind(), caps)
		}
	}

	claudeCaps := MediaCapabilitiesOf(NewClaudeHarness())
	if !claudeCaps.SupportsNativeDocument("application/pdf") {
		t.Fatalf("expected Claude to support native PDF: %+v", claudeCaps)
	}
}

func TestPrepareImageBytesResizesAndStripsEXIF(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	img := image.NewRGBA(image.Rect(0, 0, 2400, 1200))
	for y := 0; y < 1200; y++ {
		for x := 0; x < 2400; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	raw := jpgBuf.Bytes()
	exifSegment := []byte{0xff, 0xe1, 0x00, 0x0c, 'E', 'x', 'i', 'f', 0, 0, 'G', 'P', 'S', '!'}
	withEXIF := make([]byte, 0, len(raw)+len(exifSegment))
	withEXIF = append(withEXIF, raw[:2]...)
	withEXIF = append(withEXIF, exifSegment...)
	withEXIF = append(withEXIF, raw[2:]...)
	if !jpegHasEXIF(withEXIF) {
		t.Fatal("expected test JPEG to contain EXIF segment")
	}

	imgPath := filepath.Join(dir, "huge.jpg")
	if err := os.WriteFile(imgPath, withEXIF, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	derived, mt, err := PrepareImageBytesForModel(imgPath, "image/jpeg", 800, 512<<10)
	if err != nil {
		t.Fatalf("PrepareImageBytesForModel: %v", err)
	}
	if mt != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", mt)
	}
	if jpegHasEXIF(derived) {
		t.Fatal("expected EXIF segment to be stripped in derived image")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(derived))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width > 800 || cfg.Height > 800 {
		t.Fatalf("derived dimensions = %dx%d, want <= 800", cfg.Width, cfg.Height)
	}
	if int64(len(derived)) > 512<<10 {
		t.Fatalf("derived size = %d, want <= 512 KiB", len(derived))
	}
}

func TestRenderThumbnailJPEG(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	p := filepath.Join(dir, "sample.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	thumb, mt, err := RenderThumbnailJPEG(p, "image/png", 320)
	if err != nil {
		t.Fatalf("RenderThumbnailJPEG: %v", err)
	}
	if mt != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", mt)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(thumb))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 160 {
		t.Fatalf("thumb dims = %dx%d, want 320x160", cfg.Width, cfg.Height)
	}
}

func TestAppendAttachmentContextWithCapsStructured(t *testing.T) {
	t.Parallel()
	caps := NewClaudeHarness().MediaCapabilities()
	out := AppendAttachmentContextWithCaps("Check these", []Attachment{
		{
			ID:       "med_1.png",
			Kind:     "image",
			Name:     "shot.png",
			MimeType: "image/png",
			Path:     "/tmp/att/med_1-shot.png",
			Size:     3 << 20,
			Width:    2560,
			Height:   1440,
		},
		{
			ID:       "med_2.pdf",
			Kind:     "file",
			Name:     "report.pdf",
			MimeType: "application/pdf",
			Path:     "/tmp/att/med_2-report.pdf",
			Size:     2 << 20,
			Summary:  "12 pages",
		},
	}, caps)
	for _, want := range []string{
		"[Attached files]",
		"shot.png",
		"2560x1440",
		"image preview attached",
		"report.pdf",
		"12 pages",
		"native document attached",
		"/tmp/att/med_2-report.pdf",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestPoolEnvDigestIgnoresReadOnlyPaths(t *testing.T) {
	t.Parallel()
	base := RunOptions{Bot: config.BotConfig{ID: "b1"}}
	withRO := RunOptions{Bot: config.BotConfig{ID: "b1"}, ReadOnlyPaths: []string{"/tmp/run-att/b1"}}
	withRODup := RunOptions{Bot: config.BotConfig{ID: "b1"}, ReadOnlyPaths: []string{"/tmp/run-att/b1", "/tmp/run-att/b1"}}
	if poolEnvDigest(base) != poolEnvDigest(withRO) {
		t.Fatal("expected poolEnvDigest to ignore ReadOnlyPaths so attachment turns do not thrash pooled processes")
	}
	if poolEnvDigest(withRO) != poolEnvDigest(withRODup) {
		t.Fatal("expected deduplicated ReadOnlyPaths to produce identical digest")
	}
}

func TestClaudeProcCoversReadOnlyPaths(t *testing.T) {
	t.Parallel()
	p := &claudeProc{
		readOnlyPaths: map[string]struct{}{
			"/tmp/run-att/b1": {},
			"/tmp/run-att/b2": {},
		},
	}
	if !p.coversReadOnlyPaths(nil) {
		t.Fatal("expected empty ReadOnlyPaths to reuse existing claudeProc")
	}
	if !p.coversReadOnlyPaths([]string{" /tmp/run-att/b1 ", ""}) {
		t.Fatal("expected subset ReadOnlyPaths to reuse existing claudeProc")
	}
	if p.coversReadOnlyPaths([]string{"/tmp/run-att/b1", "/tmp/run-att/b3"}) {
		t.Fatal("expected ungranted ReadOnlyPath to require respawn")
	}
}

func TestACPMCPServersDeterministicEnvOrder(t *testing.T) {
	t.Parallel()
	opts := RunOptions{
		MCPCommand: []string{"pebble-mcp", "--stdio"},
		MCPEnv: map[string]string{
			"Z_KEY": "3",
			"A_KEY": "1",
			"M_KEY": "2",
		},
	}
	servers := acpMCPServers(opts)
	if len(servers) != 1 {
		t.Fatalf("servers len = %d, want 1", len(servers))
	}
	srv, ok := servers[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected server entry type: %T", servers[0])
	}
	env, ok := srv["env"].([]map[string]string)
	if !ok || len(env) != 3 {
		t.Fatalf("unexpected env slice: %#v", srv["env"])
	}
	want := []string{"A_KEY", "M_KEY", "Z_KEY"}
	for i, key := range want {
		if env[i]["name"] != key {
			t.Fatalf("env[%d].name = %q, want %q (full=%v)", i, env[i]["name"], key, env)
		}
	}
}

func TestSameACPModelID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		applied   string
		requested string
		want      bool
	}{
		{"gemini-4-neon-high", "gemini-4-neon-high", true},
		{"google/gemini-4-neon-high", "gemini-4-neon-high", true},
		{"gemini-4-neon-high", "google/gemini-4-neon-high", true},
		{"GOOGLE/Gemini-4-Neon-High", "gemini-4-neon-high", true},
		{"gemini-4-neon-medium", "gemini-4-neon-high", false},
		{"", "gemini-4-neon-high", false},
		{"gemini-4-neon-high", "", false},
	}
	for _, tc := range cases {
		if got := sameACPModelID(tc.applied, tc.requested); got != tc.want {
			t.Fatalf("sameACPModelID(%q, %q) = %v, want %v", tc.applied, tc.requested, got, tc.want)
		}
	}
}
