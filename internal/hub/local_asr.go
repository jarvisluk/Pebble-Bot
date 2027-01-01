package hub

import (
	"bot-hub/internal/config"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jarvisluk/pebble-kit/procutil"
)

const (
	localASRProgressThrottle    = 250 * time.Millisecond
	localASRDownloadTimeout     = 30 * time.Minute
	localASRServerStartupTO     = 45 * time.Second
	localASRServerStopGraceTO   = 3 * time.Second
	maxLocalASRModelDownloadCap = 4 << 30 // 4 GiB
)

var (
	ErrLocalASRBusy        = errors.New("local ASR model install already in progress")
	ErrLocalASRUnknown     = errors.New("unknown local ASR model preset")
	ErrLocalASRNotReady    = errors.New("local ASR model or runtime is not installed")
	ErrLocalASRUnsupported = errors.New("managed local ASR is not available on this host")
)

type LocalASRPreset struct {
	ID          string
	Name        string
	Repo        string
	Filename    string
	SizeBytes   int64
	SHA256      string
	Languages   string
	Recommended bool
}

type LocalASRModelInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"sizeBytes"`
	Languages   string `json:"languages,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active,omitempty"`
}

type LocalASRInstallState struct {
	Active     bool   `json:"active"`
	ModelID    string `json:"modelId,omitempty"`
	Stage      string `json:"stage,omitempty"`
	BytesDone  int64  `json:"bytesDone,omitempty"`
	BytesTotal int64  `json:"bytesTotal,omitempty"`
	Error      string `json:"error,omitempty"`
}

type LocalASRStatus struct {
	Supported        bool                  `json:"supported"`
	Platform         string                `json:"platform,omitempty"`
	RuntimeInstalled bool                  `json:"runtimeInstalled"`
	RuntimePath      string                `json:"runtimePath,omitempty"`
	Running          bool                  `json:"running"`
	RunningModel     string                `json:"runningModel,omitempty"`
	IdleTimeoutSec   int                   `json:"idleTimeoutSec"`
	Install          *LocalASRInstallState `json:"install,omitempty"`
	Models           []LocalASRModelInfo   `json:"models"`
}

var localASRPresetCatalog = []LocalASRPreset{
	{
		ID:          "whisper-large-v3-turbo-q5",
		Name:        "Whisper Large v3 Turbo (Q5_0)",
		Repo:        "ggerganov/whisper.cpp",
		Filename:    "ggml-large-v3-turbo-q5_0.bin",
		SizeBytes:   574041195,
		Languages:   "multilingual",
		Recommended: true,
	},
	{
		ID:          "whisper-medium-q5",
		Name:        "Whisper Medium (Q5_0)",
		Repo:        "ggerganov/whisper.cpp",
		Filename:    "ggml-medium-q5_0.bin",
		SizeBytes:   539212467,
		Languages:   "multilingual",
		Recommended: false,
	},
	{
		ID:          "whisper-small-q5",
		Name:        "Whisper Small (Q5_0)",
		Repo:        "ggerganov/whisper.cpp",
		Filename:    "ggml-small-q5_0.bin",
		SizeBytes:   190085487,
		Languages:   "multilingual",
		Recommended: false,
	},
}

func LocalASRPresets() []LocalASRPreset {
	out := make([]LocalASRPreset, len(localASRPresetCatalog))
	copy(out, localASRPresetCatalog)
	return out
}

func FindLocalASRPreset(id string) (LocalASRPreset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	id = cmp.Or(id, config.DefaultVoiceLocalModel)
	for _, p := range localASRPresetCatalog {
		if p.ID == id {
			return p, true
		}
	}
	return LocalASRPreset{}, false
}

type LocalWhisperManager struct {
	rootDir        string
	mu             sync.Mutex
	closed         bool
	closeCtx       context.Context
	closeCancel    context.CancelFunc
	idleTimeout    time.Duration
	onChange       func(LocalASRStatus)
	activeModelID  string
	procMu         sync.Mutex
	cmd            *exec.Cmd
	procDone       chan struct{}
	procGen        uint64
	activeReqs     int
	runningModel   string
	endpoint       string
	idleTimer      *time.Timer
	idleTimerGen   uint64
	lastUsedAt     time.Time
	installCancel  context.CancelFunc
	installWG      sync.WaitGroup
	installState   *LocalASRInstallState
	uninstalling   bool
	lastEmitAt     time.Time
	httpClient     *http.Client
	modelURLsFor   func(preset LocalASRPreset, mirrorURL string) []string
	transcribeHook func(ctx context.Context, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error)
	startupTimeout time.Duration
	pathLookupMu   sync.Mutex
	pathLookupEnv  string
	pathLookupBin  string
	pathLookupAt   time.Time
}

func NewLocalWhisperManager(rootDir string) *LocalWhisperManager {
	closeCtx, closeCancel := context.WithCancel(context.Background())
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &LocalWhisperManager{
		rootDir:     strings.TrimSpace(rootDir),
		closeCtx:    closeCtx,
		closeCancel: closeCancel,
		idleTimeout: config.DefaultVoiceASRIdleSec * time.Second,
		httpClient:  &http.Client{Transport: transport, Timeout: localASRDownloadTimeout},
	}
}

func (m *LocalWhisperManager) SetOnChange(fn func(LocalASRStatus)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

func (m *LocalWhisperManager) SetConfig(activeModelID string, idleTimeoutSec int) {
	if m == nil {
		return
	}
	d := config.DefaultVoiceASRIdleSec * time.Second
	if idleTimeoutSec > 0 {
		d = time.Duration(idleTimeoutSec) * time.Second
	}
	m.mu.Lock()
	m.activeModelID = strings.ToLower(strings.TrimSpace(activeModelID))
	m.idleTimeout = d
	if m.cmd != nil && m.procDone != nil && m.activeReqs == 0 {
		m.lastUsedAt = time.Now()
		m.armIdleTimerLocked()
	}
	m.mu.Unlock()
}

func (m *LocalWhisperManager) modelsDir() string {
	return filepath.Join(m.rootDir, "models")
}

func (m *LocalWhisperManager) modelFilePath(preset LocalASRPreset) string {
	return filepath.Join(m.modelsDir(), preset.Filename)
}

func (m *LocalWhisperManager) runtimeBinaryPath() string {
	if envBin := strings.TrimSpace(os.Getenv("PEBBLE_WHISPER_SERVER_BIN")); envBin != "" {
		return envBin
	}
	if m != nil && m.rootDir != "" {
		name := "whisper-server"
		if runtime.GOOS == "windows" {
			name = "whisper-server.exe"
		}
		managed := filepath.Join(m.rootDir, "runtime", name)
		if info, err := os.Stat(managed); err == nil && !info.IsDir() && info.Size() > 0 {
			return managed
		}
	}
	const pathLookupCacheTTL = 30 * time.Second
	pathEnv := os.Getenv("PATH")
	now := time.Now()
	if m != nil {
		m.pathLookupMu.Lock()
		if !m.pathLookupAt.IsZero() && m.pathLookupEnv == pathEnv && now.Sub(m.pathLookupAt) < pathLookupCacheTTL {
			cached := m.pathLookupBin
			m.pathLookupMu.Unlock()
			return cached
		}
		m.pathLookupMu.Unlock()
	}
	found := ""
	for _, cand := range []string{"whisper-server", "whisper-cpp-server"} {
		if p, err := exec.LookPath(cand); err == nil && strings.TrimSpace(p) != "" {
			found = p
			break
		}
	}
	if m != nil {
		m.pathLookupMu.Lock()
		m.pathLookupEnv = pathEnv
		m.pathLookupBin = found
		m.pathLookupAt = now
		m.pathLookupMu.Unlock()
	}
	return found
}

func (m *LocalWhisperManager) IsRuntimeInstalled() bool {
	if m == nil {
		return false
	}
	if m.transcribeHook != nil {
		return true
	}
	p := m.runtimeBinaryPath()
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}

func (m *LocalWhisperManager) isModelFilePresent(preset LocalASRPreset) bool {
	if m == nil || m.rootDir == "" {
		return false
	}
	info, err := os.Stat(m.modelFilePath(preset))
	return err == nil && !info.IsDir() && info.Size() > 0
}

func (m *LocalWhisperManager) IsModelInstalled(modelID string) bool {
	if m == nil {
		return false
	}
	preset, ok := FindLocalASRPreset(modelID)
	if !ok {
		return false
	}
	return m.isModelFilePresent(preset) && m.IsRuntimeInstalled()
}

func (m *LocalWhisperManager) SetTranscribeHook(fn func(ctx context.Context, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.transcribeHook = fn
	m.mu.Unlock()
}

func (m *LocalWhisperManager) InstalledModelIDs() []string {
	if m == nil || !m.IsRuntimeInstalled() {
		return nil
	}
	var out []string
	for _, p := range localASRPresetCatalog {
		if m.isModelFilePresent(p) {
			out = append(out, p.ID)
		}
	}
	return out
}

func (m *LocalWhisperManager) isProcAliveLocked() bool {
	if m.cmd == nil || m.procDone == nil {
		return false
	}
	select {
	case <-m.procDone:
		return false
	default:
		return true
	}
}

func (m *LocalWhisperManager) clearProcStateLocked() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	m.idleTimerGen++
	m.procGen++
	m.activeReqs = 0
	m.cmd = nil
	m.procDone = nil
	m.runningModel = ""
	m.endpoint = ""
}

func (m *LocalWhisperManager) IsWarm(modelID string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	running, runningModel := m.isProcAliveLocked(), m.runningModel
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

func (m *LocalWhisperManager) Status(activeModelID string) LocalASRStatus {
	if m == nil {
		return LocalASRStatus{
			IdleTimeoutSec: config.DefaultVoiceASRIdleSec,
			Models:         []LocalASRModelInfo{},
		}
	}
	m.mu.Lock()
	if strings.TrimSpace(activeModelID) == "" {
		activeModelID = m.activeModelID
	} else {
		activeModelID = strings.ToLower(strings.TrimSpace(activeModelID))
	}
	running := m.isProcAliveLocked()
	runningModel := ""
	if running {
		runningModel = m.runningModel
	}
	idleSec := int(m.idleTimeout / time.Second)
	var instCopy *LocalASRInstallState
	if m.installState != nil {
		cp := *m.installState
		instCopy = &cp
	}
	m.mu.Unlock()
	if idleSec <= 0 {
		idleSec = config.DefaultVoiceASRIdleSec
	}
	rtPath := m.runtimeBinaryPath()
	rtInstalled := m.IsRuntimeInstalled()
	models := make([]LocalASRModelInfo, 0, len(localASRPresetCatalog))
	for _, p := range localASRPresetCatalog {
		installed := m.isModelFilePresent(p)
		models = append(models, LocalASRModelInfo{
			ID:          p.ID,
			Name:        p.Name,
			Filename:    p.Filename,
			SizeBytes:   p.SizeBytes,
			Languages:   p.Languages,
			Recommended: p.Recommended,
			Installed:   installed,
			Active:      installed && activeModelID == p.ID,
		})
	}
	return LocalASRStatus{
		Supported:        m.rootDir != "",
		Platform:         runtime.GOOS + "-" + runtime.GOARCH,
		RuntimeInstalled: rtInstalled,
		RuntimePath:      rtPath,
		Running:          running,
		RunningModel:     runningModel,
		IdleTimeoutSec:   idleSec,
		Install:          instCopy,
		Models:           models,
	}
}

func (m *LocalWhisperManager) emitStatus(force bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	cb, now := m.onChange, time.Now()
	if cb == nil || (!force && now.Sub(m.lastEmitAt) < localASRProgressThrottle) {
		m.mu.Unlock()
		return
	}
	m.lastEmitAt = now
	m.mu.Unlock()
	cb(m.Status(""))
}

func (m *LocalWhisperManager) defaultModelURLs(preset LocalASRPreset, mirrorURL string) []string {
	if m.modelURLsFor != nil {
		return m.modelURLsFor(preset, mirrorURL)
	}
	var urls []string
	if mir := strings.TrimRight(strings.TrimSpace(mirrorURL), "/"); mir != "" {
		urls = append(urls, fmt.Sprintf("%s/%s/resolve/main/%s", mir, preset.Repo, preset.Filename))
	}
	urls = append(urls, fmt.Sprintf("https://huggingface.co/%s/resolve/main/%s", preset.Repo, preset.Filename))
	return urls
}

func (m *LocalWhisperManager) StartInstall(baseCtx context.Context, modelID, mirrorURL string, onDone func(modelID string, err error) error) (LocalASRStatus, error) {
	if m == nil || m.rootDir == "" {
		return LocalASRStatus{}, ErrLocalASRUnsupported
	}
	preset, ok := FindLocalASRPreset(modelID)
	if !ok {
		return LocalASRStatus{}, fmt.Errorf("%w: %q", ErrLocalASRUnknown, modelID)
	}
	if mirrorURL = strings.TrimSpace(mirrorURL); mirrorURL != "" {
		if u, err := url.ParseRequestURI(mirrorURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return LocalASRStatus{}, fmt.Errorf("invalid mirrorUrl %q", mirrorURL)
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return LocalASRStatus{}, errors.New("local ASR manager closed")
	}
	if (m.installState != nil && m.installState.Active) || m.uninstalling {
		m.mu.Unlock()
		return m.Status(""), ErrLocalASRBusy
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	var stopCloseWatch func() bool
	if m.closeCtx != nil {
		stopCloseWatch = context.AfterFunc(m.closeCtx, cancel)
	}
	m.installCancel = cancel
	m.installState = &LocalASRInstallState{
		Active:     true,
		ModelID:    preset.ID,
		Stage:      "model",
		BytesTotal: preset.SizeBytes,
	}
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
		err := m.runInstall(ctx, preset, mirrorURL)
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if onDone != nil {
			if actErr := onDone(preset.ID, err); err == nil && actErr != nil {
				err = fmt.Errorf("activate local ASR model %s: %w", preset.ID, actErr)
			}
		}
		m.mu.Lock()
		m.installCancel = nil
		if err != nil {
			if errors.Is(err, context.Canceled) {
				m.installState = nil
			} else {
				m.installState = &LocalASRInstallState{
					Active:  false,
					ModelID: preset.ID,
					Stage:   "error",
					Error:   err.Error(),
				}
			}
		} else {
			m.installState = nil
		}
		m.mu.Unlock()
		m.emitStatus(true)
	}()
	return m.Status(""), nil
}

func (m *LocalWhisperManager) runInstall(ctx context.Context, preset LocalASRPreset, mirrorURL string) error {
	if m.isModelFilePresent(preset) {
		return nil
	}
	if err := os.MkdirAll(m.modelsDir(), 0o755); err != nil {
		return fmt.Errorf("create local ASR models dir: %w", err)
	}
	dstPath := m.modelFilePath(preset)
	partPath := dstPath + ".part"
	urls := m.defaultModelURLs(preset, mirrorURL)
	var lastErr error
	for _, rawURL := range urls {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := m.downloadFile(ctx, rawURL, partPath, preset.SizeBytes, preset.SHA256); err != nil {
			_ = os.Remove(partPath)
			lastErr = err
			continue
		}
		if err := os.Rename(partPath, dstPath); err != nil {
			_ = os.Remove(partPath)
			return fmt.Errorf("finalize local ASR model: %w", err)
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	return errors.New("no download URLs available for local ASR model")
}

func isValidWhisperModelMagic(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	switch string(head[:4]) {
	case "lmgg", "ggml", "fmgg", "ggmf", "tjgg", "ggjt", "GGUF", "FUGG":
		return true
	default:
		return false
	}
}

func extractHeaderSHA256(hdr http.Header) string {
	for _, key := range []string{"X-Linked-Etag", "X-Checksum-Sha256", "ETag"} {
		raw := strings.TrimSpace(hdr.Get(key))
		raw = strings.TrimPrefix(raw, "W/")
		raw = strings.Trim(raw, "\"'")
		if len(raw) == 64 {
			if _, err := hex.DecodeString(raw); err == nil {
				return strings.ToLower(raw)
			}
		}
	}
	return ""
}

func (m *LocalWhisperManager) downloadFile(ctx context.Context, rawURL, dstPath string, fallbackTotal int64, expectedSHA string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download %s: HTTP %d", rawURL, resp.StatusCode)
	}
	wantSHA := strings.ToLower(strings.TrimSpace(expectedSHA))
	if wantSHA == "" {
		wantSHA = extractHeaderSHA256(resp.Header)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = fallbackTotal
	}
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	hasher := sha256.New()
	var magicBuf [4]byte
	magicLen := 0
	buf := make([]byte, 64*1024)
	var done int64
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if done+int64(n) > maxLocalASRModelDownloadCap {
				return errors.New("local ASR model exceeds maximum download size")
			}
			chunk := buf[:n]
			if magicLen < len(magicBuf) {
				copied := copy(magicBuf[magicLen:], chunk)
				magicLen += copied
			}
			if _, wErr := f.Write(chunk); wErr != nil {
				return wErr
			}
			_, _ = hasher.Write(chunk)
			done += int64(n)
			m.mu.Lock()
			if m.installState != nil && m.installState.Active {
				m.installState.BytesDone = done
				if total > 0 {
					m.installState.BytesTotal = total
				}
			}
			m.mu.Unlock()
			m.emitStatus(false)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	if done == 0 {
		return errors.New("downloaded local ASR model is empty")
	}
	if resp.ContentLength > 0 && done != resp.ContentLength {
		return fmt.Errorf("downloaded local ASR model truncated: got %d of %d bytes", done, resp.ContentLength)
	}
	if !isValidWhisperModelMagic(magicBuf[:magicLen]) {
		return errors.New("downloaded local ASR model failed integrity check: invalid GGML/GGUF header")
	}
	if wantSHA != "" {
		gotSHA := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(gotSHA, wantSHA) {
			return fmt.Errorf("downloaded local ASR model sha256 mismatch: got %s, want %s", gotSHA, wantSHA)
		}
	}
	return f.Sync()
}

func (m *LocalWhisperManager) CancelInstall() bool {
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

func (m *LocalWhisperManager) Uninstall(modelID string, removeRuntime bool) (LocalASRStatus, error) {
	if m == nil || m.rootDir == "" {
		return LocalASRStatus{}, ErrLocalASRUnsupported
	}
	m.mu.Lock()
	if (m.installState != nil && m.installState.Active) || m.uninstalling {
		m.mu.Unlock()
		return m.Status(""), ErrLocalASRBusy
	}
	m.uninstalling = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.uninstalling = false
		m.mu.Unlock()
		m.emitStatus(true)
	}()

	m.StopServer()
	if id := strings.TrimSpace(modelID); id != "" {
		preset, ok := FindLocalASRPreset(id)
		if !ok {
			return m.Status(""), fmt.Errorf("%w: %q", ErrLocalASRUnknown, modelID)
		}
		_ = os.Remove(m.modelFilePath(preset))
	} else {
		for _, p := range localASRPresetCatalog {
			_ = os.Remove(m.modelFilePath(p))
		}
	}
	if removeRuntime {
		_ = os.RemoveAll(filepath.Join(m.rootDir, "runtime"))
	}
	return m.Status(""), nil
}

func (m *LocalWhisperManager) armIdleTimerLocked() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	if m.idleTimeout <= 0 {
		return
	}
	m.idleTimerGen++
	gen := m.idleTimerGen
	m.idleTimer = time.AfterFunc(m.idleTimeout, func() {
		m.mu.Lock()
		shouldStop := !m.closed && m.idleTimerGen == gen && m.activeReqs == 0 && m.cmd != nil
		m.mu.Unlock()
		if shouldStop {
			m.StopServer()
		}
	})
}

func (m *LocalWhisperManager) StopServer() bool {
	if m == nil {
		return false
	}
	m.procMu.Lock()
	defer m.procMu.Unlock()
	m.mu.Lock()
	cmd := m.cmd
	done := m.procDone
	m.clearProcStateLocked()
	m.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return false
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if done != nil {
		select {
		case <-done:
		case <-time.After(localASRServerStopGraceTO):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	m.emitStatus(true)
	return true
}

func (m *LocalWhisperManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	cancel := m.installCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if m.closeCancel != nil {
		m.closeCancel()
	}
	m.installWG.Wait()
	m.StopServer()
}

func (m *LocalWhisperManager) acquireEndpoint(ctx context.Context, modelID string) (string, func(), error) {
	preset, ok := FindLocalASRPreset(modelID)
	if !ok {
		return "", nil, fmt.Errorf("%w: %q", ErrLocalASRUnknown, modelID)
	}
	if !m.isModelFilePresent(preset) {
		return "", nil, ErrLocalASRNotReady
	}
	bin := m.runtimeBinaryPath()
	if bin == "" {
		return "", nil, ErrLocalASRNotReady
	}

	m.procMu.Lock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.procMu.Unlock()
		return "", nil, errors.New("local ASR manager closed")
	}
	if m.cmd != nil && m.procDone != nil && m.runningModel == preset.ID && m.endpoint != "" {
		if m.isProcAliveLocked() {
			ep, gen := m.endpoint, m.procGen
			m.activeReqs++
			if m.idleTimer != nil {
				m.idleTimer.Stop()
				m.idleTimer = nil
			}
			m.mu.Unlock()
			m.procMu.Unlock()
			return ep, m.makeReleaseFunc(gen), nil
		}
		m.clearProcStateLocked()
	}
	hasOtherCmd := m.cmd != nil
	m.mu.Unlock()

	// Stop existing process if switching model.
	if hasOtherCmd {
		m.procMu.Unlock()
		m.StopServer()
		m.procMu.Lock()
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		m.procMu.Unlock()
		return "", nil, fmt.Errorf("allocate local ASR port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	args := []string{
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"-m", m.modelFilePath(preset),
	}
	cmd := exec.Command(bin, args...)
	procutil.HideWindow(cmd)
	done := make(chan struct{})
	if err := cmd.Start(); err != nil {
		m.procMu.Unlock()
		return "", nil, fmt.Errorf("start whisper-server: %w", err)
	}
	go func() {
		waitErr := cmd.Wait()
		m.mu.Lock()
		wasCurrent := m.cmd == cmd
		intentional := m.closed || !wasCurrent
		if wasCurrent {
			m.clearProcStateLocked()
		}
		close(done)
		m.mu.Unlock()
		if wasCurrent {
			if !intentional {
				log.Printf("[local-asr] whisper-server exited unexpectedly (model=%s): %v", preset.ID, waitErr)
			}
			m.emitStatus(true)
		}
	}()

	ep := fmt.Sprintf("http://127.0.0.1:%d", port)
	timeout := m.startupTimeout
	if timeout <= 0 {
		timeout = localASRServerStartupTO
	}
	if err := waitForLocalWhisperReady(ctx, ep, done, timeout); err != nil {
		_ = cmd.Process.Kill()
		<-done
		m.procMu.Unlock()
		return "", nil, err
	}

	m.mu.Lock()
	select {
	case <-done:
		m.mu.Unlock()
		m.procMu.Unlock()
		return "", nil, errors.New("whisper-server exited during startup")
	default:
	}
	if m.closed {
		m.mu.Unlock()
		_ = cmd.Process.Kill()
		<-done
		m.procMu.Unlock()
		return "", nil, errors.New("local ASR manager closed")
	}
	m.cmd = cmd
	m.procDone = done
	m.procGen++
	gen := m.procGen
	m.runningModel = preset.ID
	m.endpoint = ep
	m.activeReqs = 1
	m.lastUsedAt = time.Now()
	m.mu.Unlock()
	m.procMu.Unlock()
	m.emitStatus(true)
	return ep, m.makeReleaseFunc(gen), nil
}

func (m *LocalWhisperManager) makeReleaseFunc(gen uint64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			if m.procGen == gen {
				if m.activeReqs > 0 {
					m.activeReqs--
				}
				if m.activeReqs == 0 && m.isProcAliveLocked() {
					m.lastUsedAt = time.Now()
					m.armIdleTimerLocked()
				}
			}
			m.mu.Unlock()
		})
	}
}

func waitForLocalWhisperReady(ctx context.Context, baseURL string, done <-chan struct{}, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = localASRServerStartupTO
	}
	deadline := time.Now().Add(timeout)
	cli := &http.Client{Timeout: 2 * time.Second}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return errors.New("whisper-server exited before becoming ready")
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if time.Now().After(deadline) {
			return errors.New("whisper-server timed out waiting to become ready")
		}
		resp, err := cli.Get(baseURL + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 500 {
				return nil
			}
		}
		select {
		case <-done:
			return errors.New("whisper-server exited before becoming ready")
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *LocalWhisperManager) Transcribe(ctx context.Context, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error) {
	if m == nil {
		return nil, ErrLocalASRNotReady
	}
	preset, ok := FindLocalASRPreset(modelID)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrLocalASRUnknown, modelID)
	}
	if m.transcribeHook != nil {
		return m.transcribeHook(ctx, preset.ID, req)
	}
	base, release, err := m.acquireEndpoint(ctx, preset.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	return callLocalWhisperInference(ctx, base, preset.ID, req)
}

func callLocalWhisperInference(ctx context.Context, baseURL, modelID string, req VoiceTranscribeRequest) (*VoiceTranscribeResult, error) {
	filename := sanitizeVoiceASRFilename(req.Filename, req.ContentType)
	partContentType := normalizeVoiceASRContentType(req.ContentType, filename)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	h.Set("Content-Type", partContentType)
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(req.Audio); err != nil {
		return nil, err
	}
	_ = mw.WriteField("response_format", "json")
	if normLang := normalizeVoiceASRLanguage(req.Language); normLang != "" {
		_ = mw.WriteField("language", normLang)
	} else {
		_ = mw.WriteField("language", "auto")
	}
	if prompt := buildVoiceASRPrompt(req.Prompt, req.Hotwords); prompt != "" {
		_ = mw.WriteField("prompt", prompt)
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/inference", &body)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := voiceASRHTTPClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("local whisper-server request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxVoiceASRRespBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractVoiceASRErrorMessage(raw)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("local whisper-server HTTP %d: %s", resp.StatusCode, msg)
	}
	var parsed struct {
		Text     string `json:"text"`
		Language string `json:"language"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		return &VoiceTranscribeResult{
			Text:     strings.TrimSpace(parsed.Text),
			Model:    modelID,
			Language: strings.TrimSpace(parsed.Language),
		}, nil
	}
	text, lang, err := parseVoiceASRSuccessResponse(raw, resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	return &VoiceTranscribeResult{
		Text:     strings.TrimSpace(text),
		Model:    modelID,
		Language: lang,
	}, nil
}
