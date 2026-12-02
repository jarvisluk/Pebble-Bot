package harness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// SetupTask represents an active or recent install/login background task.
type SetupTask struct {
	Target     string   `json:"target"`
	Kind       string   `json:"kind"`  // "install" | "login"
	State      string   `json:"state"` // "idle" | "running" | "done" | "error"
	Logs       []string `json:"logs,omitempty"`
	Error      string   `json:"error,omitempty"`
	LoginURL   string   `json:"loginUrl,omitempty"`
	AuthStatus string   `json:"authStatus,omitempty"`
	AuthDetail string   `json:"authDetail,omitempty"`
	UpdatedAt  int64    `json:"updatedAt,omitempty"`
}

type setupEntry struct {
	task   SetupTask
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan struct{}
}

var (
	setupMu    sync.Mutex
	setupTasks = make(map[string]*setupEntry)
	urlRegex   = regexp.MustCompile(`https?://[^\s"'<>]+`)

	openBrowserFunc    = defaultOpenBrowser
	installCommandFunc = installCommandForTarget
)

const maxSetupLineBytes = 16 * 1024

func defaultOpenBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "linux":
		cmd = exec.Command("xdg-open", u)
	case "windows":
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return errors.New("unsupported browser URL scheme")
		}
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		return errors.New("unsupported OS for opening browser")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

// drainSetupPipe reads r to EOF splitting on LF or CR while bounding memory per
// line to maxSetupLineBytes, so long installer/progress lines never trigger a
// bufio.Scanner ErrTooLong deadlock.
func drainSetupPipe(r io.Reader, onLine func(string)) {
	br := bufio.NewReaderSize(r, 16*1024)
	var (
		line      []byte
		truncated bool
		chunk     [8192]byte
	)
	flush := func() {
		if len(line) > 0 {
			onLine(string(line))
			line = line[:0]
		}
		truncated = false
	}
	for {
		n, err := br.Read(chunk[:])
		for i := 0; i < n; i++ {
			b := chunk[i]
			if b == '\n' || b == '\r' {
				flush()
				continue
			}
			if !truncated {
				if len(line) < maxSetupLineBytes {
					line = append(line, b)
				} else {
					truncated = true
				}
			}
		}
		if err != nil {
			break
		}
	}
	flush()
}

func taskKey(target, kind string) string {
	return kind + ":" + target
}

func installCommandForTarget(target string) ([]string, error) {
	switch target {
	case "opencode":
		return []string{"bash", "-lc", "curl -fsSL https://opencode.ai/install | bash"}, nil
	case "qoder":
		return []string{"bash", "-lc", "curl -fsSL https://qoder.com.cn/install | bash"}, nil
	case "claude":
		return []string{"bash", "-lc", "curl -fsSL https://claude.ai/install.sh | bash"}, nil
	case "grok":
		return []string{"bash", "-lc", "curl -fsSL https://x.ai/cli/install.sh | bash"}, nil
	case "codebuddy":
		npmPath, ok := findBinary("npm")
		if !ok {
			return nil, errors.New("npm not found; install Node.js and retry")
		}
		return []string{npmPath, "install", "-g", "@tencent-ai/codebuddy-code"}, nil
	case "codex":
		if npmPath, ok := findBinary("npm"); ok {
			return []string{npmPath, "install", "-g", "@openai/codex"}, nil
		}
		if runtime.GOOS == "darwin" {
			if brewPath, ok := findBinary("brew"); ok {
				return []string{brewPath, "install", "--cask", "codex"}, nil
			}
		}
		return nil, errors.New("npm or brew not found; please install Node.js first")
	case "pi":
		npmPath, ok := findBinary("npm")
		if !ok {
			return nil, errors.New("npm not found; please install Node.js first")
		}
		return []string{npmPath, "install", "-g", "@mariozechner/pi-coding-agent"}, nil
	default:
		return nil, fmt.Errorf("auto-install is not supported for %q", target)
	}
}

func loginCommandForTarget(kind string) ([]string, error) {
	installed, binPath := DetectHarness(kind)
	if !installed {
		return nil, fmt.Errorf("%s is not installed", kind)
	}
	switch kind {
	case "claude":
		return []string{binPath, "auth", "login"}, nil
	case "codex":
		return []string{binPath, "login"}, nil
	case "codebuddy":
		return []string{binPath, "login"}, nil
	case "qoder":
		return []string{binPath, "login"}, nil
	case "grok":
		return []string{binPath, "login"}, nil
	default:
		return nil, fmt.Errorf("%s does not require or support automatic login", kind)
	}
}

func cloneTask(t SetupTask) SetupTask {
	t.Logs = append([]string(nil), t.Logs...)
	return t
}

func appendTaskLog(key, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	// Redact potential bearer/api tokens in output.
	if strings.Contains(strings.ToLower(line), "sk-") || strings.Contains(strings.ToLower(line), "bearer ") {
		line = "[redacted]"
	}
	setupMu.Lock()
	defer setupMu.Unlock()
	ent, ok := setupTasks[key]
	if !ok {
		return
	}
	ent.task.Logs = append(ent.task.Logs, line)
	if len(ent.task.Logs) > 40 {
		ent.task.Logs = ent.task.Logs[len(ent.task.Logs)-40:]
	}
	ent.task.UpdatedAt = time.Now().UnixMilli()
}

// StartInstall launches a whitelisted one-click installation for target.
func StartInstall(target string) (SetupTask, error) {
	argv, err := installCommandFunc(target)
	if err != nil {
		return SetupTask{}, err
	}
	key := taskKey(target, "install")

	setupMu.Lock()
	if ent, ok := setupTasks[key]; ok && ent.task.State == "running" {
		res := cloneTask(ent.task)
		setupMu.Unlock()
		return res, nil
	}
	ent := &setupEntry{
		task: SetupTask{
			Target:    target,
			Kind:      "install",
			State:     "running",
			UpdatedAt: time.Now().UnixMilli(),
		},
	}
	setupTasks[key] = ent
	setupMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = augmentedEnv(nil)
	configureProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}

	done := make(chan struct{})
	setupMu.Lock()
	ent.cmd = cmd
	ent.cancel = cancel
	ent.done = done
	alreadyStopped := setupTasks[key] != ent || ent.task.State != "running"
	initial := cloneTask(ent.task)
	setupMu.Unlock()
	if alreadyStopped {
		cancel()
	}

	go func() {
		defer close(done)
		defer cancel()
		var wg sync.WaitGroup
		readPipe := func(r io.Reader) {
			defer wg.Done()
			drainSetupPipe(r, func(line string) {
				appendTaskLog(key, line)
			})
		}
		wg.Add(2)
		go readPipe(stdout)
		go readPipe(stderr)
		wg.Wait()

		waitErr := cmd.Wait()
		InvalidateAuthCache()

		setupMu.Lock()
		defer setupMu.Unlock()
		cur, ok := setupTasks[key]
		if !ok || cur != ent {
			return
		}
		cur.cmd = nil
		cur.cancel = nil
		cur.task.UpdatedAt = time.Now().UnixMilli()
		if cur.task.State == "done" {
			return
		}
		if ctx.Err() == context.DeadlineExceeded {
			cur.task.State = "error"
			cur.task.Error = "installation timed out"
			return
		}
		if waitErr != nil {
			cur.task.State = "error"
			cur.task.Error = waitErr.Error()
			return
		}
		if okInstalled, _ := DetectHarness(target); !okInstalled {
			cur.task.State = "error"
			cur.task.Error = fmt.Sprintf("installer finished but %s binary was not found in PATH", target)
			return
		}
		cur.task.State = "done"
	}()

	return initial, nil
}

// GetInstallStatus returns the current installation task state for target.
func GetInstallStatus(target string) SetupTask {
	key := taskKey(target, "install")
	setupMu.Lock()
	defer setupMu.Unlock()
	if ent, ok := setupTasks[key]; ok {
		return cloneTask(ent.task)
	}
	return SetupTask{Target: target, Kind: "install", State: "idle"}
}

// StartLogin launches the CLI login flow for kind and attempts to open the browser URL.
func StartLogin(kind string) (SetupTask, error) {
	argv, err := loginCommandForTarget(kind)
	if err != nil {
		return SetupTask{}, err
	}
	key := taskKey(kind, "login")

	setupMu.Lock()
	if ent, ok := setupTasks[key]; ok && ent.task.State == "running" {
		res := cloneTask(ent.task)
		setupMu.Unlock()
		return res, nil
	}
	ent := &setupEntry{
		task: SetupTask{
			Target:     kind,
			Kind:       "login",
			State:      "running",
			AuthStatus: "needs_login",
			UpdatedAt:  time.Now().UnixMilli(),
		},
	}
	setupTasks[key] = ent
	setupMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = augmentedEnv(nil)
	configureProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return setTaskError(key, ent, err), err
	}

	done := make(chan struct{})
	setupMu.Lock()
	ent.cmd = cmd
	ent.cancel = cancel
	ent.done = done
	// Guard against GetLoginStatus marking this task done while cmd.Start() was in flight
	// (before ent.cancel/ent.cmd were published).
	alreadyStopped := setupTasks[key] != ent || ent.task.State != "running"
	initial := cloneTask(ent.task)
	setupMu.Unlock()
	if alreadyStopped {
		cancel()
	}

	go func() {
		defer close(done)
		defer cancel()
		var wg sync.WaitGroup
		var openedOnce sync.Once
		readPipe := func(r io.Reader) {
			defer wg.Done()
			drainSetupPipe(r, func(line string) {
				appendTaskLog(key, line)
				if u := urlRegex.FindString(line); u != "" {
					u = strings.TrimRight(u, ".,;)")
					shouldOpen := false
					setupMu.Lock()
					if cur, ok := setupTasks[key]; ok && cur == ent && cur.task.State == "running" {
						if cur.task.LoginURL == "" {
							cur.task.LoginURL = u
							cur.task.UpdatedAt = time.Now().UnixMilli()
						}
						shouldOpen = true
					}
					setupMu.Unlock()
					if shouldOpen {
						openedOnce.Do(func() {
							_ = openBrowserFunc(u)
						})
					}
				}
			})
		}
		wg.Add(2)
		go readPipe(stdout)
		go readPipe(stderr)
		wg.Wait()

		waitErr := cmd.Wait()
		status, detail := DetectHarnessAuth(context.Background(), kind)

		setupMu.Lock()
		defer setupMu.Unlock()
		cur, ok := setupTasks[key]
		if !ok || cur != ent {
			return
		}
		cur.cmd = nil
		cur.cancel = nil
		cur.task.AuthStatus = status
		cur.task.AuthDetail = detail
		cur.task.UpdatedAt = time.Now().UnixMilli()
		if cur.task.State == "done" {
			return
		}
		if status == "ready" {
			cur.task.State = "done"
			return
		}
		if ctx.Err() == context.DeadlineExceeded {
			cur.task.State = "error"
			cur.task.Error = "login timed out"
			return
		}
		if waitErr != nil {
			cur.task.State = "error"
			cur.task.Error = waitErr.Error()
			return
		}
		cur.task.State = "error"
		cur.task.Error = "login exited without valid credentials"
	}()

	return initial, nil
}

// GetLoginStatus verifies real-time auth status for kind and updates the login task accordingly.
func GetLoginStatus(ctx context.Context, kind string) SetupTask {
	key := taskKey(kind, "login")
	authStatus, authDetail := DetectHarnessAuth(ctx, kind)

	setupMu.Lock()
	defer setupMu.Unlock()
	ent, ok := setupTasks[key]
	if !ok {
		state := "idle"
		if authStatus == "ready" {
			state = "done"
		}
		return SetupTask{
			Target:     kind,
			Kind:       "login",
			State:      state,
			AuthStatus: authStatus,
			AuthDetail: authDetail,
		}
	}
	ent.task.AuthStatus = authStatus
	ent.task.AuthDetail = authDetail
	if authStatus == "ready" && ent.task.State == "running" {
		ent.task.State = "done"
		ent.task.UpdatedAt = time.Now().UnixMilli()
		InvalidateAuthCache()
		if ent.cancel != nil {
			ent.cancel()
		} else if ent.cmd != nil && ent.cmd.Process != nil {
			_ = killProcessGroup(ent.cmd)
		}
	}
	return cloneTask(ent.task)
}

func setTaskError(key string, ent *setupEntry, err error) SetupTask {
	setupMu.Lock()
	defer setupMu.Unlock()
	if cur, ok := setupTasks[key]; ok && cur == ent && cur.task.State == "running" {
		cur.task.State = "error"
		cur.task.Error = err.Error()
		cur.task.UpdatedAt = time.Now().UnixMilli()
		return cloneTask(cur.task)
	}
	if cur, ok := setupTasks[key]; ok && cur == ent {
		return cloneTask(cur.task)
	}
	return SetupTask{State: "error", Error: err.Error()}
}
