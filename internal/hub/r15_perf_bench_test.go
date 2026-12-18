package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

var (
	r15BaselinePDFPageTypeRe = regexp.MustCompile(`/Type\s*/Page\b`)
	r15BaselinePDFCountRe    = regexp.MustCompile(`/Count\s+(\d+)`)
)

func r15BaselineEstimatePDFPagesRaw(raw []byte) int {
	if matches := r15BaselinePDFPageTypeRe.FindAll(raw, -1); len(matches) > 0 {
		return len(matches)
	}
	best := 0
	for _, m := range r15BaselinePDFCountRe.FindAllSubmatch(raw, -1) {
		if len(m) == 2 {
			var n int
			_, _ = fmt.Sscanf(string(m[1]), "%d", &n)
			if n > best && n < 100000 {
				best = n
			}
		}
	}
	return best
}

func makeR15SampleConfig() (*config.HubConfig, *config.HubConfig) {
	tVal, fVal := true, false
	ten := 10
	build := func() *config.HubConfig {
		projs := make([]project.ProjectConfig, 12)
		for i := range projs {
			projs[i] = project.ProjectConfig{
				ID:              fmt.Sprintf("proj-%02d", i),
				Name:            fmt.Sprintf("Project %02d", i),
				Description:     "Sample project for portable sync diffing",
				DefaultBranch:   "main",
				RootCommit:      "0123456789abcdef0123456789abcdef01234567",
				CanonicalOrigin: "https://github.com/example/repo.git",
				BackupPeers:     []string{"mac-mini", "macbook"},
				Relay:           project.RelayConfig{Mode: "hub-mirror", RefNamespace: "refs/pebble"},
				Upstream:        &project.UpstreamConfig{URL: "https://github.com/example/repo.git", MirrorFetch: &tVal, IntervalSec: 300},
				Sync:            project.SyncPolicy{AutoPush: &tVal, AutoFetch: &tVal, IntervalSec: 60, ShadowWIP: true, ShadowWIPUntracked: &fVal, AutoFastForward: "clean-current"},
				UpdatedAt:       "2026-12-18T00:00:00Z",
			}
		}
		return &config.HubConfig{
			CustomHarnesses: []config.CustomHarnessConfig{
				{ID: "custom-1", Label: "Custom 1", Command: "my-cli", Args: []string{"--json", "--stream"}, Env: map[string]string{"FOO": "bar", "BAZ": "qux"}, DefaultModels: []string{"m1", "m2"}},
			},
			SessionContext: &config.SessionContextConfig{
				AutoRotate:              &tVal,
				HarnessAutoRotate:       map[string]bool{"claude": true, "codex": false},
				PreExpiryWarmCompact:    &tVal,
				PreExpiryWarmHarnesses:  []string{"claude", "codex"},
				RecentMessages:          &ten,
				MinRotateTokens:         8000,
				SeedMaxChars:            4000,
				FallbackTTLSec:          300,
				HarnessDefaultTTLSec:    map[string]int{"claude": 300, "codex": 600},
				ShowContextStats:        &tVal,
				ContextWindowTokens:     200000,
				AutoCompactThresholdPct: 80,
				CompactionMode:          "auto",
			},
			BackgroundModel: &config.BackgroundModelConfig{Provider: "harness", Harness: "claude", Model: "haiku"},
			Projects:        projs,
			Mesh:            &config.MeshConfig{Enabled: &tVal, ListenAddr: ":9090", DeviceOrder: []string{"mac-mini", "macbook"}, OnDemandDevices: []string{"iphone"}},
			Memory: &config.MemoryConfig{
				Enabled:                 &tVal,
				Coexistence:             "auto",
				SnapshotMaxChars:        8000,
				DisableClaudeAutoMemory: &tVal,
				Dream:                   &config.MemoryDreamConfig{Enabled: &tVal, DailyAt: "03:00", MinNewMessages: 20},
				Embedding:               &config.MemoryEmbedConfig{Enabled: true, Provider: "local", LocalModel: "bge-m3", IdleTimeoutSec: 300},
			},
		}
	}
	return build(), build()
}

func TestR15TypedEqualParity(t *testing.T) {
	a, b := makeR15SampleConfig()
	if !customHarnessesEqualHub(a.CustomHarnesses, b.CustomHarnesses) || !reflect.DeepEqual(a.CustomHarnesses, b.CustomHarnesses) {
		t.Fatal("customHarnessesEqualHub mismatch on equal")
	}
	if !sessionContextEqualHub(a.SessionContext, b.SessionContext) || !reflect.DeepEqual(a.SessionContext, b.SessionContext) {
		t.Fatal("sessionContextEqualHub mismatch on equal")
	}
	if !backgroundModelEqualHub(a.BackgroundModel, b.BackgroundModel) || !reflect.DeepEqual(a.BackgroundModel, b.BackgroundModel) {
		t.Fatal("backgroundModelEqualHub mismatch on equal")
	}
	if !projectsSliceEqualHub(a.Projects, b.Projects) || !reflect.DeepEqual(a.Projects, b.Projects) {
		t.Fatal("projectsSliceEqualHub mismatch on equal")
	}
	if !meshConfigEqualHub(a.Mesh, b.Mesh) || !reflect.DeepEqual(a.Mesh, b.Mesh) {
		t.Fatal("meshConfigEqualHub mismatch on equal")
	}
	if !memoryConfigEqualHub(a.Memory, b.Memory) || !reflect.DeepEqual(a.Memory, b.Memory) {
		t.Fatal("memoryConfigEqualHub mismatch on equal")
	}
	b.Projects[11].UpdatedAt = "2026-12-18T01:00:00Z"
	if projectsSliceEqualHub(a.Projects, b.Projects) {
		t.Fatal("projectsSliceEqualHub failed to detect mutation")
	}
	b.Memory.Dream.MinNewMessages = 99
	if memoryConfigEqualHub(a.Memory, b.Memory) {
		t.Fatal("memoryConfigEqualHub failed to detect mutation")
	}
}

func TestR15PDFPageScanParity(t *testing.T) {
	cases := [][]byte{
		[]byte("%PDF-1.7\n1 0 obj << /Type /Pages /Count 3 >> endobj\n2 0 obj << /Type /Page >> endobj\n3 0 obj << /Type\n /Page >> endobj\n4 0 obj << /Type /Pages >> endobj\n"),
		[]byte("%PDF-1.7\n1 0 obj << /Type /Pages /Count 42 >> endobj\n2 0 obj << /Count\t 128 /Kids [] >> endobj\n"),
		[]byte("%PDF-1.7\n/Type/Page/Type /PageX /Type /Page_2 /Type /Page\n"),
	}
	for i, raw := range cases {
		want := r15BaselineEstimatePDFPagesRaw(raw)
		got := countPDFPageTypeTokens(raw)
		if got == 0 {
			got = maxPDFCountToken(raw)
		}
		if got != want {
			t.Fatalf("case %d: got %d, want %d", i, got, want)
		}
	}
}

func BenchmarkR15PortableConfigDiff_BaselineReflect(b *testing.B) {
	a, c := makeR15SampleConfig()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = reflect.DeepEqual(a.CustomHarnesses, c.CustomHarnesses)
		_ = reflect.DeepEqual(a.SessionContext, c.SessionContext)
		_ = reflect.DeepEqual(a.BackgroundModel, c.BackgroundModel)
		_ = reflect.DeepEqual(a.Projects, c.Projects)
		_ = reflect.DeepEqual(a.Mesh, c.Mesh)
		_ = reflect.DeepEqual(a.Memory, c.Memory)
	}
}

func BenchmarkR15PortableConfigDiff_OptimizedTyped(b *testing.B) {
	a, c := makeR15SampleConfig()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = customHarnessesEqualHub(a.CustomHarnesses, c.CustomHarnesses)
		_ = sessionContextEqualHub(a.SessionContext, c.SessionContext)
		_ = backgroundModelEqualHub(a.BackgroundModel, c.BackgroundModel)
		_ = projectsSliceEqualHub(a.Projects, c.Projects)
		_ = meshConfigEqualHub(a.Mesh, c.Mesh)
		_ = memoryConfigEqualHub(a.Memory, c.Memory)
	}
}

func makeR15SyntheticPDF(pages int) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	pad := bytes.Repeat([]byte("0123456789abcdef "), 64)
	for i := 0; i < pages; i++ {
		fmt.Fprintf(&buf, "%d 0 obj << /Type /Page /Parent 1 0 R /Contents %d 0 R >>\nstream\n", i+2, i+1000)
		buf.Write(pad)
		buf.WriteString("\nendstream\nendobj\n")
	}
	return buf.Bytes()
}

func BenchmarkR15EstimatePDFPages_BaselineRegex(b *testing.B) {
	raw := makeR15SyntheticPDF(120)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if n := r15BaselineEstimatePDFPagesRaw(raw); n != 120 {
			b.Fatalf("got %d", n)
		}
	}
}

func BenchmarkR15EstimatePDFPages_OptimizedBytes(b *testing.B) {
	raw := makeR15SyntheticPDF(120)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n := countPDFPageTypeTokens(raw)
		if n == 0 {
			n = maxPDFCountToken(raw)
		}
		if n != 120 {
			b.Fatalf("got %d", n)
		}
	}
}

func BenchmarkR15InspectCSVFile_OptimizedReuseRecord(b *testing.B) {
	dir := b.TempDir()
	p := filepath.Join(dir, "sample.csv")
	var buf bytes.Buffer
	buf.WriteString("id,name,email,status,score,notes\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&buf, "%d,user-%d,user%d@example.com,active,99.5,ok\n", i, i, i)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cols, rows := inspectCSVFile(p, false)
		if len(cols) != 6 || rows != 2000 {
			b.Fatalf("cols=%d rows=%d", len(cols), rows)
		}
	}
}
