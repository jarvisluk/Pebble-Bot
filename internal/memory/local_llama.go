package memory

import (
	"bot-hub/internal/fetchutil"
	"bot-hub/internal/runtimeenv"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

const EmbedProviderCustom, EmbedProviderLocal, DefaultLocalEmbedModelID, DefaultLocalEmbedIdleSec, LlamaCppReleaseTag, llamaServerStartupTimeout, llamaServerStopGraceTimeout, minLocalEmbedColdStartBudget, localEmbedProgressThrottle, maxLocalEmbedArchiveFileBytes, maxLocalEmbedDownloadBytes, defaultLocalEmbedDownloadCap, localEmbedDownloadTimeout = "custom", "local", "embeddinggemma-300m", 300, "b12859", 45 * time.Second, 3 * time.Second, 2 * time.Second, 250 * time.Millisecond, 256 << 20, 2 << 30, 1 << 30, 30 * time.Minute

const (
	defaultLocalEmbedCircuitThreshold    = 3
	defaultLocalEmbedCircuitBaseCooldown = 60 * time.Second
	defaultLocalEmbedCircuitMaxCooldown  = 10 * time.Minute
	localEmbedQuickCrashWindow           = 10 * time.Second
)

var ErrLocalEmbedBusy, ErrLocalEmbedUnsupported, ErrLocalEmbedUnknown, ErrLocalEmbedNotReady, ErrLocalEmbedColdStartBudget, ErrLocalEmbedWarming, ErrLocalEmbedCircuitOpen = errors.New("local embedding install already in progress"), errors.New("managed local llama-server is not supported on this platform"), errors.New("unknown local embedding model preset"), errors.New("local embedding model or runtime is not installed"), errors.New("local embedding cold start exceeds remaining deadline"), errors.New("local embedding server warming up"), errors.New("local embedding server temporarily paused after repeated startup crashes")

type LocalEmbedPreset struct {
	ID, Name, Repo, Filename    string
	SizeBytes                   int64
	SHA256                      string
	Dims, ContextLen, BatchSize int
	Pooling                     string
	Recommended                 bool
}
type llamaRuntimeAsset struct {
	Platform, Archive, Format string
	Size                      int64
	SHA256                    string
}

var localEmbedPresetCatalog = []LocalEmbedPreset{{ID: "embeddinggemma-300m", Name: "EmbeddingGemma 300M (Q8_0)", Repo: "ggml-org/embeddinggemma-300M-GGUF", Filename: "embeddinggemma-300M-Q8_0.gguf", SizeBytes: 333590944, SHA256: "b5ce9d77a3fc4b3b39ccb5643c36777911cc4eb46a66962eadfa3f5f60490d63", Dims: 768, ContextLen: 2048, BatchSize: 2048, Pooling: "", Recommended: true}, {ID: "qwen3-embedding-0.6b", Name: "Qwen3-Embedding 0.6B (Q8_0)", Repo: "Qwen/Qwen3-Embedding-0.6B-GGUF", Filename: "Qwen3-Embedding-0.6B-Q8_0.gguf", SizeBytes: 639150592, SHA256: "06507c7b42688469c4e7298b0a1e16deff06caf291cf0a5b278c308249c3e439", Dims: 1024, ContextLen: 8192, BatchSize: 8192, Pooling: "last", Recommended: false}}
var llamaRuntimeAssets = map[string]llamaRuntimeAsset{"darwin/arm64": {Platform: "macos-arm64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-macos-arm64.tar.gz", Format: "tar.gz", Size: 16968100, SHA256: "9b707737264d11dc6dac579734dc69549a893783a478f0e18f799dc79a4be6c4"}, "darwin/amd64": {Platform: "macos-x64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-macos-x64.tar.gz", Format: "tar.gz", Size: 12700544, SHA256: "57a4c7863db018f51340f5e23ec59dfc47c9faf36ba096eae7c6208d272e6799"}, "linux/amd64": {Platform: "ubuntu-x64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-ubuntu-x64.tar.gz", Format: "tar.gz", Size: 23597407, SHA256: "a004673e64cf0a3233051fecad49189ae41d4448f47d80058aed58a675e63e84"}, "linux/arm64": {Platform: "ubuntu-arm64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-ubuntu-arm64.tar.gz", Format: "tar.gz", Size: 19137544, SHA256: "648f6f3b93323196db82eacd9739a323e85663f97fb5989d004589da1003477a"}, "windows/amd64": {Platform: "win-cpu-x64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-win-cpu-x64.zip", Format: "zip", Size: 25420861, SHA256: "d62318c961794b46b690470490a856397d242f65d1a9122ace0a1dcbc82b8cc4"}, "windows/arm64": {Platform: "win-cpu-arm64", Archive: "llama-" + LlamaCppReleaseTag + "-bin-win-cpu-arm64.zip", Format: "zip", Size: 13445418, SHA256: "764db5f7d44f7a3e65f499cee8b0b81f519c274ea87da2fc18ef28c78bce8bc9"}}

func LocalEmbedPresets() []LocalEmbedPreset {
	out := make([]LocalEmbedPreset, len(localEmbedPresetCatalog))
	copy(out, localEmbedPresetCatalog)
	return out
}
func FindLocalEmbedPreset(id string) (LocalEmbedPreset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	id = cmp.Or(id, DefaultLocalEmbedModelID)
	for _, p := range localEmbedPresetCatalog {
		if p.ID == id {
			return p, true
		}
	}
	return LocalEmbedPreset{}, false
}

type LocalLlamaManager struct {
	rootDir                      string
	mu                           sync.Mutex
	closed                       bool
	closeCtx                     context.Context
	closeCancel                  context.CancelFunc
	idleTimeout                  time.Duration
	onChange                     func(LocalEmbedStatus)
	activeModelID                string
	procMu                       sync.Mutex
	cmd                          *exec.Cmd
	procDone                     chan struct{}
	procGen                      uint64
	activeReqs                   int
	runningModel, endpoint       string
	warming                      bool
	idleTimer                    *time.Timer
	idleTimerGen                 uint64
	lastUsedAt                   time.Time
	startedAt                    time.Time
	consecFailures               int
	circuitTrips                 int
	circuitOpenUntil             time.Time
	lastStartErr                 string
	circuitThreshold             int
	circuitBaseCooldown          time.Duration
	circuitMaxCooldown           time.Duration
	nowFn                        func() time.Time
	installCancel                context.CancelFunc
	installWG                    sync.WaitGroup
	installState                 *LocalEmbedInstallState
	uninstalling                 bool
	lastEmitAt                   time.Time
	httpClient                   *http.Client
	maxDownloadBytes             int64
	allowPrivateHosts            bool
	platformKeyOverride          string
	runtimeURLsFor               func(asset llamaRuntimeAsset, mirrorURL string) []string
	modelURLsFor                 func(preset LocalEmbedPreset, mirrorURL string) []string
	skipRuntimeSHA, skipModelSHA bool
	startupTimeout               time.Duration
	afterHealthHook              func(done <-chan struct{})
	beforeRemoveHook             func()
}

func NewLocalLlamaManager(rootDir string) *LocalLlamaManager {
	closeCtx, closeCancel := context.WithCancel(context.Background())
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext, ForceAttemptHTTP2: true, MaxIdleConns: 10, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second, ExpectContinueTimeout: 1 * time.Second}
	return &LocalLlamaManager{rootDir: strings.TrimSpace(rootDir), closeCtx: closeCtx, closeCancel: closeCancel, idleTimeout: DefaultLocalEmbedIdleSec * time.Second, httpClient: &http.Client{Transport: transport, Timeout: localEmbedDownloadTimeout}}
}
func (m *LocalLlamaManager) SetOnChange(fn func(LocalEmbedStatus)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}
func (m *LocalLlamaManager) SetConfig(activeModelID string, idleTimeoutSec int) {
	if m == nil {
		return
	}
	d := DefaultLocalEmbedIdleSec * time.Second
	if idleTimeoutSec > 0 {
		d = time.Duration(idleTimeoutSec) * time.Second
	}
	m.mu.Lock()
	if nextModel := strings.ToLower(strings.TrimSpace(activeModelID)); nextModel != m.activeModelID {
		m.resetCircuitLocked()
	}
	m.activeModelID, m.idleTimeout = strings.ToLower(strings.TrimSpace(activeModelID)), d
	if m.cmd != nil && m.procDone != nil && m.activeReqs == 0 {
		m.lastUsedAt = time.Now()
		m.armIdleTimerLocked()
	}
	m.mu.Unlock()
}
func (m *LocalLlamaManager) platformKey() string {
	if m != nil && m.platformKeyOverride != "" {
		return m.platformKeyOverride
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}
func (m *LocalLlamaManager) runtimeAsset() (llamaRuntimeAsset, bool) {
	asset, ok := llamaRuntimeAssets[m.platformKey()]
	return asset, ok
}
func (m *LocalLlamaManager) runtimeDir() string {
	return filepath.Join(m.rootDir, "runtime", LlamaCppReleaseTag)
}
func (m *LocalLlamaManager) runtimeBinaryPath() string {
	if envBin := strings.TrimSpace(os.Getenv("PEBBLE_LLAMA_SERVER_BIN")); envBin != "" {
		return envBin
	}
	name := zzPick(strings.HasPrefix(m.platformKey(), "windows/"), "llama-server.exe", "llama-server")
	return filepath.Join(m.runtimeDir(), name)
}
func (m *LocalLlamaManager) modelsDir() string { return filepath.Join(m.rootDir, "models") }
func (m *LocalLlamaManager) modelFilePath(preset LocalEmbedPreset) string {
	return filepath.Join(m.modelsDir(), preset.Filename)
}
func (m *LocalLlamaManager) IsRuntimeInstalled() bool {
	if m == nil || m.rootDir == "" {
		return false
	}
	info, err := os.Stat(m.runtimeBinaryPath())
	return err == nil && !info.IsDir() && info.Size() > 0
}
func (m *LocalLlamaManager) IsModelInstalled(modelID string) bool {
	if m == nil || !m.IsRuntimeInstalled() {
		return false
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok {
		return false
	}
	info, err := os.Stat(m.modelFilePath(preset))
	return err == nil && !info.IsDir() && info.Size() > 0
}
func (m *LocalLlamaManager) InstalledModelIDs() []string {
	if m == nil || !m.IsRuntimeInstalled() {
		return nil
	}
	var out []string
	for _, p := range localEmbedPresetCatalog {
		if m.isModelFilePresent(p) {
			out = append(out, p.ID)
		}
	}
	return out
}
func (m *LocalLlamaManager) IsWarm(modelID string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	running, runningModel := m.cmd != nil && m.procDone != nil, m.runningModel
	m.mu.Unlock()
	if !running {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(modelID))
	if want == "" {
		return true
	}
	return strings.ToLower(strings.TrimSpace(runningModel)) == want
}
func (m *LocalLlamaManager) Embed(ctx context.Context, modelID string, inputs []string) ([][]float32, error) {
	if m == nil {
		return nil, ErrLocalEmbedNotReady
	}
	model := strings.TrimSpace(modelID)
	if model == "" {
		installed := m.InstalledModelIDs()
		if len(installed) == 0 {
			return nil, ErrLocalEmbedNotReady
		}
		model = installed[0]
	}
	client := NewLocalEmbeddingClient(m, EmbeddingConfig{Enabled: true, Provider: EmbedProviderLocal, LocalModel: model})
	return client.Embed(ctx, inputs)
}
func (m *LocalLlamaManager) isModelFilePresent(preset LocalEmbedPreset) bool {
	if m == nil || m.rootDir == "" {
		return false
	}
	info, err := os.Stat(m.modelFilePath(preset))
	return err == nil && !info.IsDir() && info.Size() > 0
}
func (m *LocalLlamaManager) Status(activeModelID string) LocalEmbedStatus {
	if m == nil {
		return LocalEmbedStatus{IdleTimeoutSec: DefaultLocalEmbedIdleSec, Models: []LocalEmbedModelInfo{}}
	}
	asset, supported := m.runtimeAsset()
	m.mu.Lock()
	if strings.TrimSpace(activeModelID) == "" {
		activeModelID = m.activeModelID
	} else {
		activeModelID = strings.ToLower(strings.TrimSpace(activeModelID))
	}
	running, runningModel, idleSec := m.cmd != nil && m.procDone != nil, m.runningModel, int(m.idleTimeout/time.Second)
	if running {
		select {
		case <-m.procDone:
			running = false
			runningModel = ""
		default:
		}
	}
	lastErr := m.lastStartErr
	consecFails := m.consecFailures
	circuitUntil := ""
	if !m.circuitOpenUntil.IsZero() && m.now().Before(m.circuitOpenUntil) {
		circuitUntil = m.circuitOpenUntil.UTC().Format(time.RFC3339)
	}
	var instCopy *LocalEmbedInstallState
	if m.installState != nil {
		cp := *m.installState
		instCopy = &cp
	}
	m.mu.Unlock()
	zzSet(idleSec <= 0, &idleSec, DefaultLocalEmbedIdleSec)
	rtInstalled, models := m.IsRuntimeInstalled(), make([]LocalEmbedModelInfo, 0, len(localEmbedPresetCatalog))
	modelsDirExists := false
	if m.rootDir != "" {
		if info, err := os.Stat(m.modelsDir()); err == nil && info.IsDir() {
			modelsDirExists = true
		}
	}
	for _, p := range localEmbedPresetCatalog {
		installed := modelsDirExists && m.isModelFilePresent(p)
		models = append(models, LocalEmbedModelInfo{ID: p.ID, Name: p.Name, Filename: p.Filename, SizeBytes: p.SizeBytes, Dims: p.Dims, ContextLen: p.ContextLen, Recommended: p.Recommended, Installed: installed, Active: installed && rtInstalled && activeModelID == p.ID})
	}
	return LocalEmbedStatus{Supported: supported || strings.TrimSpace(os.Getenv("PEBBLE_LLAMA_SERVER_BIN")) != "", Platform: asset.Platform, RuntimeTag: LlamaCppReleaseTag, RuntimeInstalled: rtInstalled, RuntimeBytes: asset.Size, Running: running, RunningModel: runningModel, IdleTimeoutSec: idleSec, LastError: lastErr, CircuitOpenUntil: circuitUntil, ConsecutiveFailures: consecFails, Install: instCopy, Models: models}
}
func (m *LocalLlamaManager) emitStatus(force bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	cb, now := m.onChange, time.Now()
	if cb == nil || (!force && now.Sub(m.lastEmitAt) < localEmbedProgressThrottle) {
		m.mu.Unlock()
		return
	}
	m.lastEmitAt = now
	m.mu.Unlock()
	cb(m.Status(""))
}
func (m *LocalLlamaManager) StartInstall(baseCtx context.Context, modelID, mirrorURL string, onDone func(modelID string, err error)) (LocalEmbedStatus, error) {
	if m == nil || m.rootDir == "" {
		return LocalEmbedStatus{}, ErrLocalEmbedUnsupported
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok {
		return LocalEmbedStatus{}, fmt.Errorf("%w: %q", ErrLocalEmbedUnknown, modelID)
	}
	asset, supported := m.runtimeAsset()
	if !supported && !m.IsRuntimeInstalled() {
		return LocalEmbedStatus{}, fmt.Errorf("%w (%s)", ErrLocalEmbedUnsupported, m.platformKey())
	}
	if mirrorURL = strings.TrimSpace(mirrorURL); mirrorURL != "" {
		if u, err := url.ParseRequestURI(mirrorURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return LocalEmbedStatus{}, fmt.Errorf("invalid mirrorUrl %q", mirrorURL)
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return LocalEmbedStatus{}, errors.New("local embedding manager closed")
	}
	if (m.installState != nil && m.installState.Active) || m.uninstalling {
		m.mu.Unlock()
		return m.Status(""), ErrLocalEmbedBusy
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	var stopCloseWatch func() bool
	if m.closeCtx != nil {
		stopCloseWatch = context.AfterFunc(m.closeCtx, cancel)
	}
	m.installCancel, m.installState = cancel, &LocalEmbedInstallState{Active: true, ModelID: preset.ID, Stage: "runtime"}
	m.installWG.Add(1)
	m.mu.Unlock()
	m.emitStatus(true)
	go func() {
		defer m.installWG.Done()
		defer func() {
			if stopCloseWatch != nil {
				stopCloseWatch()
			}
			cancel()
		}()
		err := m.runInstall(ctx, preset, asset, mirrorURL)
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err == nil && onDone != nil {
			m.setInstallStage(preset.ID, "indexing", 0, 0)
			onDone(preset.ID, nil)
		} else if err != nil && onDone != nil {
			onDone(preset.ID, err)
		}
		m.mu.Lock()
		if m.installCancel = nil; err != nil {
			if errors.Is(err, context.Canceled) {
				m.installState = nil
			} else {
				m.installState = &LocalEmbedInstallState{Active: false, ModelID: preset.ID, Stage: "error", Error: err.Error()}
			}
		} else {
			m.installState = nil
			m.resetCircuitLocked()
		}
		m.mu.Unlock()
		m.emitStatus(true)
	}()
	return m.Status(""), nil
}
func (m *LocalLlamaManager) CancelInstall() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	cancel := m.installCancel
	m.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}
func (m *LocalLlamaManager) setInstallStage(modelID, stage string, done, total int64) {
	m.mu.Lock()
	if m.installState != nil && m.installState.Active {
		m.installState.ModelID, m.installState.Stage, m.installState.BytesDone, m.installState.BytesTotal = modelID, stage, done, total
	}
	m.mu.Unlock()
	m.emitStatus(true)
}
func (m *LocalLlamaManager) setInstallProgress(done, total int64) {
	m.mu.Lock()
	if m.installState != nil && m.installState.Active {
		if m.installState.BytesDone = done; total > 0 {
			m.installState.BytesTotal = total
		}
	}
	m.mu.Unlock()
	m.emitStatus(false)
}
func (m *LocalLlamaManager) runInstall(ctx context.Context, preset LocalEmbedPreset, asset llamaRuntimeAsset, mirrorURL string) error {
	if err := os.MkdirAll(m.modelsDir(), 0o755); err != nil {
		return fmt.Errorf("create models dir: %w", err)
	}
	if !m.IsRuntimeInstalled() {
		m.setInstallStage(preset.ID, "runtime", 0, asset.Size)
		urls, archivePath := m.resolveRuntimeURLs(asset, mirrorURL), filepath.Join(m.rootDir, asset.Archive+".part")
		defer os.Remove(archivePath)
		expectedSHA := asset.SHA256
		zzSet(m.skipRuntimeSHA, &expectedSHA, "")
		if err := m.downloadWithFallback(ctx, urls, archivePath, asset.Size, expectedSHA); err != nil {
			return fmt.Errorf("download llama-server runtime: %w", err)
		}
		m.setInstallStage(preset.ID, "extracting", asset.Size, asset.Size)
		if err := m.extractRuntimeArchive(archivePath, asset.Format); err != nil {
			return fmt.Errorf("extract llama-server runtime: %w", err)
		}
		if !m.IsRuntimeInstalled() {
			return errors.New("extracted runtime archive did not contain llama-server binary")
		}
	}
	if !m.isModelFilePresent(preset) {
		m.setInstallStage(preset.ID, "model", 0, preset.SizeBytes)
		urls, finalPath := m.resolveModelURLs(preset, mirrorURL), m.modelFilePath(preset)
		partPath := finalPath + ".part"
		defer os.Remove(partPath)
		expectedSHA := preset.SHA256
		zzSet(m.skipModelSHA, &expectedSHA, "")
		if err := m.downloadWithFallback(ctx, urls, partPath, preset.SizeBytes, expectedSHA); err != nil {
			return fmt.Errorf("download %s: %w", preset.Name, err)
		}
		m.setInstallStage(preset.ID, "verifying", preset.SizeBytes, preset.SizeBytes)
		if err := os.Rename(partPath, finalPath); err != nil {
			return fmt.Errorf("commit model file: %w", err)
		}
	}
	return nil
}
func (m *LocalLlamaManager) resolveRuntimeURLs(asset llamaRuntimeAsset, mirrorURL string) []string {
	if m.runtimeURLsFor != nil {
		return m.runtimeURLsFor(asset, mirrorURL)
	}
	if override := strings.TrimSpace(os.Getenv("PEBBLE_LLAMA_DOWNLOAD_URL")); override != "" {
		return []string{override}
	}
	official := fmt.Sprintf("https://github.com/ggml-org/llama.cpp/releases/download/%s/%s", LlamaCppReleaseTag, asset.Archive)
	return []string{official}
}
func (m *LocalLlamaManager) resolveModelURLs(preset LocalEmbedPreset, mirrorURL string) []string {
	if m.modelURLsFor != nil {
		return m.modelURLsFor(preset, mirrorURL)
	}
	rel := fmt.Sprintf("/%s/resolve/main/%s", preset.Repo, preset.Filename)
	var out []string
	if custom := strings.TrimRight(strings.TrimSpace(mirrorURL), "/"); custom != "" {
		out = append(out, custom+rel)
	}
	out = append(out, "https://huggingface.co"+rel, "https://hf-mirror.com"+rel)
	return out
}
func (m *LocalLlamaManager) downloadWithFallback(ctx context.Context, urls []string, destPath string, expectedSize int64, expectedSHA string) error {
	var lastErr error
	for _, rawURL := range urls {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := m.downloadFile(ctx, rawURL, destPath, expectedSize, expectedSHA)
		if err == nil {
			return nil
		}
		if lastErr = err; errors.Is(err, context.Canceled) {
			return err
		}
	}
	if lastErr == nil {
		return errors.New("no download URLs available")
	}
	return lastErr
}
func (m *LocalLlamaManager) downloadMaxBytes(expectedSize int64) int64 {
	if m != nil && m.maxDownloadBytes > 0 {
		return m.maxDownloadBytes
	}
	if expectedSize > 0 {
		capBytes := expectedSize + expectedSize/10 + (16 << 20)
		return zzPick(capBytes > maxLocalEmbedDownloadBytes, maxLocalEmbedDownloadBytes, capBytes)
	}
	return defaultLocalEmbedDownloadCap
}
func (m *LocalLlamaManager) downloadFile(ctx context.Context, rawURL, destPath string, expectedSize int64, expectedSHA string) error {
	_, err := fetchutil.DownloadToFile(ctx, fetchutil.DownloadOptions{Client: m.httpClient, URL: rawURL, DestPath: destPath, UserAgent: "Pebble-LocalEmbed/1.0", ExpectedSize: expectedSize, ExpectedSHA256: expectedSHA, MaxBytes: m.downloadMaxBytes(expectedSize), AllowPrivateHosts: m.allowPrivateHosts, FileMode: 0o644, OnProgress: m.setInstallProgress})
	return err
}
func (m *LocalLlamaManager) extractRuntimeArchive(archivePath, format string) error {
	destDir := m.runtimeDir()
	stageDir := destDir + ".tmp"
	_ = os.RemoveAll(stageDir)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)
	extractOpts := fetchutil.ExtractOptions{
		MaxFileBytes: maxLocalEmbedArchiveFileBytes, AllowSymlinks: true, Filter: func(_, base string) bool { return shouldExtractRuntimeFile(base) },
		FileMode: func(base string, archiveMode os.FileMode) os.FileMode {
			return zzPick[os.FileMode](strings.EqualFold(base, "llama-server") || strings.EqualFold(base, "llama-server.exe") || (archiveMode&0o111) != 0, 0o755, 0o644)
		},
	}
	var err error
	switch format {
	case "tar.gz":
		err = fetchutil.ExtractFlatTarGz(archivePath, stageDir, extractOpts)
	case "zip":
		err = fetchutil.ExtractFlatZip(archivePath, stageDir, extractOpts)
	default:
		err = fmt.Errorf("unsupported archive format %q", format)
	}
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		_ = exec.Command("xattr", "-dr", "com.apple.quarantine", stageDir).Run()
	}
	if err := os.MkdirAll(filepath.Dir(destDir), 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(destDir)
	return os.Rename(stageDir, destDir)
}
func shouldExtractRuntimeFile(base string) bool {
	low := strings.ToLower(strings.TrimSpace(base))
	if low == "" || strings.HasPrefix(low, ".") {
		return false
	}
	return zzPick(low == "llama-server" || low == "llama-server.exe" || strings.HasSuffix(low, ".dylib") || strings.HasSuffix(low, ".dll") || strings.HasSuffix(low, ".metal") || strings.HasSuffix(low, ".so") || strings.Contains(low, ".so."), true, false)
}
func (m *LocalLlamaManager) Uninstall(modelID string, removeRuntime bool) (LocalEmbedStatus, error) {
	if m == nil || m.rootDir == "" {
		return LocalEmbedStatus{}, ErrLocalEmbedUnsupported
	}
	modelID = strings.ToLower(strings.TrimSpace(modelID))
	var targetPreset LocalEmbedPreset
	if modelID != "" {
		preset, ok := FindLocalEmbedPreset(modelID)
		if !ok {
			return m.Status(""), fmt.Errorf("%w: %q", ErrLocalEmbedUnknown, modelID)
		}
		targetPreset = preset
	}
	m.procMu.Lock()
	m.mu.Lock()
	if (m.installState != nil && m.installState.Active) || m.uninstalling {
		m.mu.Unlock()
		m.procMu.Unlock()
		return m.Status(""), ErrLocalEmbedBusy
	}
	m.uninstalling = true
	m.resetCircuitLocked()
	shouldStop, beforeRemove := removeRuntime || (modelID != "" && m.runningModel == targetPreset.ID), m.beforeRemoveHook
	m.mu.Unlock()
	func() {
		defer func() {
			m.mu.Lock()
			m.uninstalling = false
			m.mu.Unlock()
			m.procMu.Unlock()
		}()
		if beforeRemove != nil {
			beforeRemove()
		}
		if modelID != "" {
			if shouldStop {
				m.stopServerLocked()
			}
			_ = os.Remove(m.modelFilePath(targetPreset))
		} else if removeRuntime {
			m.stopServerLocked()
			for _, p := range localEmbedPresetCatalog {
				_ = os.Remove(m.modelFilePath(p))
			}
		}
		anyLeft := false
		for _, p := range localEmbedPresetCatalog {
			if m.isModelFilePresent(p) {
				anyLeft = true
				break
			}
		}
		if removeRuntime || !anyLeft {
			m.stopServerLocked()
			_ = os.RemoveAll(filepath.Join(m.rootDir, "runtime"))
		}
	}()
	m.emitStatus(true)
	return m.Status(""), nil
}
func (m *LocalLlamaManager) EnsureEndpoint(ctx context.Context, modelID string) (string, error) {
	ep, release, err := m.AcquireEndpoint(ctx, modelID)
	if err != nil {
		return "", err
	}
	release()
	return ep, nil
}
// IsModelRunning reports whether the managed llama-server process for modelID
// is currently warm and ready to serve requests without a cold start.
func (m *LocalLlamaManager) IsModelRunning(modelID string) bool {
	if m == nil {
		return false
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.cmd == nil || m.procDone == nil || m.runningModel != preset.ID || m.endpoint == "" {
		return false
	}
	select {
	case <-m.procDone:
		return false
	default:
		return true
	}
}

func (m *LocalLlamaManager) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *LocalLlamaManager) resetCircuitLocked() {
	m.consecFailures = 0
	m.circuitTrips = 0
	m.circuitOpenUntil = time.Time{}
	m.lastStartErr = ""
}

func (m *LocalLlamaManager) checkCircuitLocked(now time.Time) error {
	if m.circuitOpenUntil.IsZero() || !now.Before(m.circuitOpenUntil) {
		return nil
	}
	rem := m.circuitOpenUntil.Sub(now).Round(time.Second)
	if rem < time.Second {
		rem = time.Second
	}
	if m.lastStartErr != "" {
		return fmt.Errorf("%w (retry in %s; last error: %s)", ErrLocalEmbedCircuitOpen, rem, m.lastStartErr)
	}
	return fmt.Errorf("%w (retry in %s)", ErrLocalEmbedCircuitOpen, rem)
}

func (m *LocalLlamaManager) recordColdStartFailureLocked(modelID string, err error) bool {
	if err == nil {
		return false
	}
	now := m.now()
	m.consecFailures++
	m.lastStartErr = err.Error()
	threshold := m.circuitThreshold
	if threshold <= 0 {
		threshold = defaultLocalEmbedCircuitThreshold
	}
	if m.consecFailures < threshold {
		return false
	}
	m.circuitTrips++
	base := m.circuitBaseCooldown
	if base <= 0 {
		base = defaultLocalEmbedCircuitBaseCooldown
	}
	maxCooldown := m.circuitMaxCooldown
	if maxCooldown <= 0 {
		maxCooldown = defaultLocalEmbedCircuitMaxCooldown
	}
	shift := m.circuitTrips - 1
	if shift > 6 {
		shift = 6
	}
	cooldown := base << shift
	if cooldown <= 0 || cooldown > maxCooldown {
		cooldown = maxCooldown
	}
	m.circuitOpenUntil = now.Add(cooldown)
	log.Printf("[local-embed] circuit breaker opened after %d consecutive startup failures (model=%s, cooldown=%s): %v", m.consecFailures, modelID, cooldown, err)
	return true
}

func (m *LocalLlamaManager) recordColdStartFailure(modelID string, err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	opened := m.recordColdStartFailureLocked(modelID, err)
	m.mu.Unlock()
	if opened {
		m.emitStatus(true)
	}
}

// WarmAsync starts the managed llama-server for modelID in the background if it
// is not already running or warming, collapsing concurrent callers into one boot.
func (m *LocalLlamaManager) WarmAsync(modelID string) {
	if m == nil {
		return
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok || !m.IsModelInstalled(preset.ID) {
		return
	}
	m.mu.Lock()
	if m.closed || m.warming || m.checkCircuitLocked(m.now()) != nil {
		m.mu.Unlock()
		return
	}
	if m.cmd != nil && m.procDone != nil && m.runningModel == preset.ID && m.endpoint != "" {
		select {
		case <-m.procDone:
		default:
			m.mu.Unlock()
			return
		}
	}
	m.warming = true
	ctx := m.closeCtx
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			m.warming = false
			m.mu.Unlock()
		}()
		if _, release, err := m.AcquireEndpoint(ctx, preset.ID); err == nil && release != nil {
			release()
		}
	}()
}

func (m *LocalLlamaManager) AcquireEndpoint(ctx context.Context, modelID string) (string, func(), error) {
	if m == nil {
		return "", nil, ErrLocalEmbedNotReady
	}
	preset, ok := FindLocalEmbedPreset(modelID)
	if !ok {
		return "", nil, fmt.Errorf("%w: %q", ErrLocalEmbedUnknown, modelID)
	}
	if !m.IsModelInstalled(preset.ID) {
		return "", nil, ErrLocalEmbedNotReady
	}
	m.procMu.Lock()
	if !m.IsModelInstalled(preset.ID) {
		m.procMu.Unlock()
		return "", nil, ErrLocalEmbedNotReady
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.procMu.Unlock()
		return "", nil, errors.New("local embedding manager closed")
	}
	if m.cmd != nil && m.procDone != nil && m.runningModel == preset.ID && m.endpoint != "" {
		select {
		case <-m.procDone:
			m.clearProcStateLocked()
		default:
			gen, ep := m.procGen, m.endpoint
			m.activeReqs++
			m.lastUsedAt = m.now()
			m.cancelIdleTimerLocked()
			m.mu.Unlock()
			m.procMu.Unlock()
			return ep, m.makeReleaseFunc(gen), nil
		}
	}
	if cbErr := m.checkCircuitLocked(m.now()); cbErr != nil {
		m.mu.Unlock()
		m.procMu.Unlock()
		return "", nil, cbErr
	}
	afterHealth := m.afterHealthHook
	m.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < minLocalEmbedColdStartBudget {
		m.procMu.Unlock()
		return "", nil, ErrLocalEmbedColdStartBudget
	}
	m.stopServerLocked()
	port, err := reserveLoopbackPort()
	if err != nil {
		m.procMu.Unlock()
		return "", nil, fmt.Errorf("allocate local embed port: %w", err)
	}
	args := []string{"--model", m.modelFilePath(preset), "--host", "127.0.0.1", "--port", fmt.Sprintf("%d", port), "--embeddings", "-c", fmt.Sprintf("%d", preset.ContextLen), "-ub", fmt.Sprintf("%d", preset.BatchSize), "--no-webui", "--log-disable"}
	if preset.Pooling != "" {
		args = append(args, "--pooling", preset.Pooling)
	}
	binPath := m.runtimeBinaryPath()
	cmd := exec.Command(binPath, args...)
	var stderrBuf limitedBuffer
	stderrBuf.max = 4096
	cmd.Stderr = &stderrBuf
	cmd.Stdout = io.Discard
	rtDir, env := filepath.Dir(binPath), append([]string(nil), os.Environ()...)
	env = appendEnvPath(env, "DYLD_LIBRARY_PATH", rtDir)
	env = appendEnvPath(env, "LD_LIBRARY_PATH", rtDir)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		startErr := fmt.Errorf("start llama-server: %w", err)
		m.recordColdStartFailure(preset.ID, startErr)
		m.procMu.Unlock()
		return "", nil, startErr
	}
	doneProc := runtimeenv.RegisterManagedProcess("llama_server", preset.ID, cmd.Process.Pid)
	done := make(chan struct{})
	go func() {
		waitErr := cmd.Wait()
		m.mu.Lock()
		intentional := m.closed || m.cmd != cmd
		if m.cmd == cmd {
			startedAt := m.startedAt
			runningModel := m.runningModel
			m.clearProcStateLocked()
			if !intentional && !startedAt.IsZero() && m.now().Sub(startedAt) < localEmbedQuickCrashWindow {
				crashErr := waitErr
				if crashErr == nil {
					crashErr = errors.New("llama-server exited unexpectedly shortly after startup")
				}
				m.recordColdStartFailureLocked(runningModel, crashErr)
			}
			m.mu.Unlock()
			if intentional {
				doneProc(nil)
			} else {
				doneProc(waitErr)
			}
			close(done)
			m.emitStatus(true)
			return
		}
		m.mu.Unlock()
		if intentional {
			doneProc(nil)
		} else {
			doneProc(waitErr)
		}
		close(done)
	}()
	ep, timeout := fmt.Sprintf("http://127.0.0.1:%d", port), m.startupTimeout
	zzSet(timeout <= 0, &timeout, llamaServerStartupTimeout)
	if err := m.waitForHealth(ctx, ep, done, timeout); err != nil {
		procExited := false
		select {
		case <-done:
			procExited = true
		default:
		}
		killProcess(cmd, done)
		var readyErr error
		if tail := strings.TrimSpace(stderrBuf.String()); tail != "" {
			readyErr = fmt.Errorf("llama-server failed to become ready: %w (%s)", err, tail)
		} else {
			readyErr = fmt.Errorf("llama-server failed to become ready: %w", err)
		}
		if procExited || (!errors.Is(err, context.Canceled) && !m.isClosed()) {
			m.recordColdStartFailure(preset.ID, readyErr)
		}
		m.procMu.Unlock()
		return "", nil, readyErr
	}
	if afterHealth != nil {
		afterHealth(done)
	}
	m.mu.Lock()
	select {
	case <-done:
		m.mu.Unlock()
		var exitErr error
		if tail := strings.TrimSpace(stderrBuf.String()); tail != "" {
			exitErr = fmt.Errorf("llama-server exited during startup (%s)", tail)
		} else {
			exitErr = errors.New("llama-server exited during startup")
		}
		m.recordColdStartFailure(preset.ID, exitErr)
		m.procMu.Unlock()
		return "", nil, exitErr
	default:
	}
	if m.closed {
		m.mu.Unlock()
		killProcess(cmd, done)
		m.procMu.Unlock()
		return "", nil, errors.New("local embedding manager closed")
	}
	m.procGen++
	gen := m.procGen
	now := m.now()
	m.cmd, m.procDone, m.runningModel, m.endpoint, m.activeReqs, m.lastUsedAt, m.startedAt = cmd, done, preset.ID, ep, 1, now, now
	m.resetCircuitLocked()
	m.cancelIdleTimerLocked()
	m.mu.Unlock()
	m.procMu.Unlock()
	m.emitStatus(true)
	return ep, m.makeReleaseFunc(gen), nil
}
func (m *LocalLlamaManager) isClosed() bool {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	return closed
}
func (m *LocalLlamaManager) waitForHealth(ctx context.Context, baseURL string, done <-chan struct{}, timeout time.Duration) error {
	healthCtx, healthCancel := context.WithCancel(ctx)
	defer healthCancel()
	if m.closeCtx != nil {
		stopWatch := context.AfterFunc(m.closeCtx, healthCancel)
		defer stopWatch()
	}
	deadline, client, healthURL, ticker := time.Now().Add(timeout), &http.Client{Timeout: 2 * time.Second}, baseURL+"/health", time.NewTicker(120*time.Millisecond)
	defer ticker.Stop()
	for {
		if m.isClosed() {
			return errors.New("local embedding manager closed")
		}
		if err := healthCtx.Err(); err != nil {
			return err
		}
		reqCtx, cancel := context.WithTimeout(healthCtx, 1500*time.Millisecond)
		if req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, healthURL, nil); err == nil {
			resp, reqErr := client.Do(req)
			cancel()
			if reqErr == nil {
				if _ = resp.Body.Close(); resp.StatusCode == http.StatusOK {
					return nil
				}
			}
		} else {
			cancel()
		}
		select {
		case <-done:
			return errors.New("process exited before health check passed")
		case <-healthCtx.Done():
			if m.isClosed() {
				return errors.New("local embedding manager closed")
			}
			return healthCtx.Err()
		case <-ticker.C:
			if time.Now().After(deadline) {
				return errors.New("health check timed out")
			}
		}
	}
}
func (m *LocalLlamaManager) makeReleaseFunc(gen uint64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.procGen == gen {
				if m.activeReqs > 0 {
					m.activeReqs--
				}
				if m.lastUsedAt = time.Now(); m.cmd != nil && m.activeReqs == 0 {
					m.armIdleTimerLocked()
				}
			}
			m.mu.Unlock()
		})
	}
}
func (m *LocalLlamaManager) cancelIdleTimerLocked() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	m.idleTimerGen++
}
func (m *LocalLlamaManager) armIdleTimerLocked() {
	d := m.idleTimeout
	zzSet(d <= 0, &d, DefaultLocalEmbedIdleSec*time.Second)
	m.armIdleTimerAfterLocked(d)
}
func (m *LocalLlamaManager) armIdleTimerAfterLocked(d time.Duration) {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
	}
	m.idleTimerGen++
	procGen, timerGen := m.procGen, m.idleTimerGen
	m.idleTimer = time.AfterFunc(d, func() { m.onIdleTimerFired(procGen, timerGen) })
}
func (m *LocalLlamaManager) onIdleTimerFired(procGen, timerGen uint64) {
	m.procMu.Lock()
	m.mu.Lock()
	if m.cmd == nil || m.procGen != procGen || m.idleTimerGen != timerGen {
		m.mu.Unlock()
		m.procMu.Unlock()
		return
	}
	if m.activeReqs > 0 {
		m.idleTimer = nil
		m.mu.Unlock()
		m.procMu.Unlock()
		return
	}
	d := m.idleTimeout
	zzSet(d <= 0, &d, DefaultLocalEmbedIdleSec*time.Second)
	if elapsed := time.Since(m.lastUsedAt); elapsed < d {
		rem := d - elapsed
		zzSet(rem < time.Millisecond, &rem, time.Millisecond)
		m.armIdleTimerAfterLocked(rem)
		m.mu.Unlock()
		m.procMu.Unlock()
		return
	}
	m.mu.Unlock()
	stopped := m.stopServerLocked()
	m.procMu.Unlock()
	if stopped {
		m.emitStatus(true)
	}
}
func (m *LocalLlamaManager) clearProcStateLocked() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	m.idleTimerGen++
	m.procGen++
	m.activeReqs, m.cmd, m.procDone, m.runningModel, m.endpoint = 0, nil, nil, "", ""
}
func (m *LocalLlamaManager) StopServer() bool {
	if m == nil {
		return false
	}
	m.procMu.Lock()
	stopped := m.stopServerLocked()
	m.procMu.Unlock()
	if stopped {
		m.emitStatus(true)
	}
	return stopped
}
func (m *LocalLlamaManager) stopServerLocked() bool {
	m.mu.Lock()
	cmd, done := m.cmd, m.procDone
	m.clearProcStateLocked()
	m.mu.Unlock()
	if cmd == nil {
		return false
	}
	killProcess(cmd, done)
	return true
}
func (m *LocalLlamaManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	cancel, closeCancel := m.installCancel, m.closeCancel
	m.mu.Unlock()
	if closeCancel != nil {
		closeCancel()
	}
	if cancel != nil {
		cancel()
	}
	m.installWG.Wait()
	m.StopServer()
}
func killProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		if _ = cmd.Process.Kill(); done != nil {
			<-done
		}
		return
	}
	if done == nil {
		return
	}
	select {
	case <-done:
		return
	case <-time.After(llamaServerStopGraceTimeout):
		_ = cmd.Process.Kill()
		<-done
	}
}
func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address")
	}
	return addr.Port, nil
}
func appendEnvPath(env []string, key, dir string) []string {
	if dir == "" {
		return env
	}
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			if cur := strings.TrimPrefix(kv, prefix); cur == "" {
				env[i] = prefix + dir
			} else {
				env[i] = prefix + dir + string(os.PathListSeparator) + cur
			}
			return env
		}
	}
	return append(env, prefix+dir)
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 || b.buf.Len() < b.max {
		rem := len(p)
		if b.max > 0 && b.buf.Len()+rem > b.max {
			rem = b.max - b.buf.Len()
		}
		_, _ = b.buf.Write(p[:rem])
	}
	return len(p), nil
}
func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
