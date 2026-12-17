package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type rpcRequest struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}
type rpcResponse struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

var resolveBotHostCache struct {
	mu      sync.Mutex
	envVal  string
	path    string
	checked time.Time
}

const resolveBotHostCacheTTL = 30 * time.Second

func ResolveBotHost() string {
	envVal := strings.TrimSpace(os.Getenv("BOT_HOST_BIN"))
	resolveBotHostCache.mu.Lock()
	if !resolveBotHostCache.checked.IsZero() &&
		resolveBotHostCache.envVal == envVal &&
		time.Since(resolveBotHostCache.checked) < resolveBotHostCacheTTL {
		cached := resolveBotHostCache.path
		resolveBotHostCache.mu.Unlock()
		return cached
	}
	resolveBotHostCache.mu.Unlock()

	resolved := resolveBotHostUncached(envVal)
	resolveBotHostCache.mu.Lock()
	resolveBotHostCache.envVal = envVal
	resolveBotHostCache.path = resolved
	resolveBotHostCache.checked = time.Now()
	resolveBotHostCache.mu.Unlock()
	return resolved
}

func resolveBotHostUncached(envVal string) string {
	if envVal != "" {
		if info, err := os.Stat(envVal); err == nil && !info.IsDir() {
			return envVal
		}
	}
	exeName := zzPick(runtime.GOOS == "windows", "bot-host.exe", "bot-host")
	if exe, err := os.Executable(); err == nil {
		for _, cand := range []string{filepath.Join(filepath.Dir(exe), exeName), filepath.Join(filepath.Dir(exe), "..", "Resources", "bin", exeName)} {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	if p, err := exec.LookPath("bot-host"); err == nil {
		return p
	}
	asset := botHostAssetName()
	if asset == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates := []string{filepath.Join(home, ".cache", "opencode-bot", "bin", asset)}
		for _, cand := range candidates {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	return ""
}
func botHostAssetName() string {
	plat, arch := map[string]string{"darwin": "darwin", "linux": "linux", "windows": "win32"}[runtime.GOOS], map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	if plat == "" || arch == "" {
		return ""
	}
	ext := zzPick(plat == "win32", ".exe", "")
	return fmt.Sprintf("bot-host-%s-%s%s", plat, arch, ext)
}

type botHostClient struct {
	mu      sync.Mutex
	writeMu sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	done    chan struct{}
	pending map[int64]chan rpcResponse
	nextID  atomic.Int64
	closed  bool
	envFn   func() []string
}

func newBotHostClient() *botHostClient {
	return &botHostClient{pending: make(map[int64]chan rpcResponse)}
}
func (c *botHostClient) Available() bool { return ResolveBotHost() != "" }
func (c *botHostClient) Close() {
	c.mu.Lock()
	c.closed = true
	cmd, stdin, done := c.cmd, c.stdin, c.done
	c.cmd, c.stdin, c.done = nil, nil, nil
	c.failAllLocked("desktop host closed")
	c.mu.Unlock()
	zzIf(stdin != nil, func() { _ = stdin.Close() })
	if cmd != nil && cmd.Process != nil {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
		}
	}
	zzIf(done != nil, func() { <-done })
}
func (c *botHostClient) ensureStarted() (io.WriteCloser, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("desktop host closed")
	}
	if c.stdin != nil && c.cmd != nil {
		return c.stdin, nil
	}
	bin := ResolveBotHost()
	if bin == "" {
		return nil, errors.New("bot-host unavailable")
	}
	cmd := exec.Command(bin, "--stdio")
	if c.envFn != nil {
		if extra := c.envFn(); len(extra) > 0 {
			cmd.Env = mergeEnv(os.Environ(), extra)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}
	done := make(chan struct{})
	c.cmd, c.stdin, c.done = cmd, stdin, done
	go c.readLoop(cmd, stdout, done)
	return stdin, nil
}
func (c *botHostClient) readLoop(cmd *exec.Cmd, stdout io.Reader, done chan struct{}) {
	defer close(done)
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 32*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if json.Unmarshal(line, &resp) != nil || resp.ID == 0 {
			continue
		}
		c.mu.Lock()
		ch := c.pending[resp.ID]
		delete(c.pending, resp.ID)
		c.mu.Unlock()
		zzIf(ch != nil, func() { ch <- resp })
	}
	_ = cmd.Wait()
	c.mu.Lock()
	if c.cmd == cmd {
		if c.cmd = nil; c.stdin != nil {
			_ = c.stdin.Close()
			c.stdin = nil
		}
		c.done = nil
		c.failAllLocked("bot-host exited")
	}
	c.mu.Unlock()
}
func (c *botHostClient) failAllLocked(msg string) {
	for id, ch := range c.pending {
		delete(c.pending, id)
		ch <- rpcResponse{
			ID: id,
			Error: &struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}{Code: -32000, Message: msg},
		}
	}
}
func (c *botHostClient) Request(ctx context.Context, method string, params, out any) error {
	stdin, err := c.ensureStarted()
	if err != nil {
		return err
	}
	id, ch := c.nextID.Add(1), make(chan rpcResponse, 1)
	payload, err := json.Marshal(rpcRequest{ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	c.mu.Lock()
	if c.closed || c.stdin != stdin {
		c.mu.Unlock()
		return errors.New("bot-host disconnected")
	}
	c.pending[id] = ch
	c.mu.Unlock()
	c.writeMu.Lock()
	_, werr := stdin.Write(payload)
	c.writeMu.Unlock()
	if werr != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return werr
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return errors.New(resp.Error.Message)
		}
		if out != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}
