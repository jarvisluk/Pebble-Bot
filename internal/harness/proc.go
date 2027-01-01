package harness

import (
	"bot-hub/internal/config"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/secretstore"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type lineProc struct {
	cmd                     *exec.Cmd
	stdin                   io.WriteCloser
	lines                   chan []byte
	done, stop              chan struct{}
	stderr                  *tailWriter
	stderrRedactor          *secretstore.RedactWriter
	redactSecrets           []string
	redactExpanded          []string
	wmu, killMu             sync.Mutex
	stopped, killed, reaped bool
	waitErr                 error
}

const maxLineProcBytes = 16 * 1024 * 1024

var (
	lineProcKillWait    = 3 * time.Second
	lineProcPostEOFWait = 5 * time.Second
)

func configureContextCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	configureProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second
}
func waitCmdBounded(cmd *exec.Cmd, timeout time.Duration) (error, bool) {
	if cmd == nil {
		return nil, true
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()
	if timeout <= 0 {
		return <-waitCh, true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-waitCh:
		return err, true
	case <-timer.C:
		return nil, false
	}
}

var errLineTooLong = errors.New("stdout line exceeded maximum allowed length")

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = maxLineProcBytes
	}
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if err == nil {
			if len(buf)+len(frag) > maxBytes {
				return nil, errLineTooLong
			}
			if len(buf) == 0 {
				out := make([]byte, len(frag))
				copy(out, frag)
				return out, nil
			}
			buf = append(buf, frag...)
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(buf)+len(frag) > maxBytes {
				return nil, errLineTooLong
			}
			buf = append(buf, frag...)
			continue
		}
		if len(frag) > 0 {
			if len(buf)+len(frag) > maxBytes {
				return nil, errLineTooLong
			}
			buf = append(buf, frag...)
		}
		return buf, err
	}
}
func startLineProc(cmd *exec.Cmd) (*lineProc, error) {
	return startLineProcWithLimitAndSecrets(cmd, maxLineProcBytes, nil)
}
func startLineProcWithSecrets(cmd *exec.Cmd, secrets []string) (*lineProc, error) {
	return startLineProcWithLimitAndSecrets(cmd, maxLineProcBytes, secrets)
}
func startLineProcWithLimit(cmd *exec.Cmd, maxLineBytes int) (*lineProc, error) {
	return startLineProcWithLimitAndSecrets(cmd, maxLineBytes, nil)
}
func validateCmdDir(dir string) error {
	d := strings.TrimSpace(dir)
	if d == "" {
		return nil
	}
	info, err := os.Stat(d)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("working directory %q does not exist", d)
		}
		return fmt.Errorf("working directory %q is not accessible: %w", d, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("working directory %q is not a directory", d)
	}
	return nil
}
func startLineProcWithLimitAndSecrets(cmd *exec.Cmd, maxLineBytes int, secrets []string) (*lineProc, error) {
	if err := validateCmdDir(cmd.Dir); err != nil {
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	if maxLineBytes <= 0 {
		maxLineBytes = maxLineProcBytes
	}
	normSecrets := NormalizeRedactSecrets(secrets)
	expandedSecrets := expandRedactSecrets(normSecrets)
	var (
		p      *lineProc
		stdout io.ReadCloser
		cur    = cmd
	)
	for attempt := 0; ; attempt++ {
		stdin, err := cur.StdinPipe()
		if err != nil {
			return nil, err
		}
		if stdout, err = cur.StdoutPipe(); err != nil {
			_ = stdin.Close()
			return nil, err
		}
		tw := &tailWriter{}
		var stderrRedactor *secretstore.RedactWriter
		if len(normSecrets) > 0 {
			stderrRedactor = secretstore.NewRedactWriter(tw, normSecrets)
			cur.Stderr = stderrRedactor
		} else {
			cur.Stderr = tw
		}
		p = &lineProc{cmd: cur, stdin: stdin, lines: make(chan []byte, 1024), done: make(chan struct{}), stop: make(chan struct{}), stderr: tw, stderrRedactor: stderrRedactor, redactSecrets: normSecrets, redactExpanded: expandedSecrets}
		configureProcessGroup(cur)
		if err = cur.Start(); err == nil {
			break
		}
		_ = stdin.Close()
		if _ = stdout.Close(); isTextFileBusy(err) && attempt < 5 {
			time.Sleep(time.Duration(10*(1<<attempt)) * time.Millisecond)
			var args []string
			if len(cur.Args) > 1 {
				args = append([]string(nil), cur.Args[1:]...)
			}
			next := exec.Command(cur.Path, args...)
			next.Dir, next.Env, cur = cur.Dir, cur.Env, next
			continue
		}
		return nil, fmt.Errorf("start %s: %w", cur.Path, err)
	}
	doneProc := func(error) {}
	if p.cmd != nil && p.cmd.Process != nil {
		doneProc = runtimeenv.RegisterManagedProcess("harness", filepath.Base(p.cmd.Path), p.cmd.Process.Pid)
	}
	go func() {
		r := bufio.NewReaderSize(stdout, 64*1024)
		for {
			select {
			case <-p.stop:
				goto finish
			default:
			}
			line, err := readBoundedLine(r, maxLineBytes)
			if errors.Is(err, errLineTooLong) {
				_, _ = fmt.Fprintf(p.stderr, "stdout line exceeded %d bytes limit\n", maxLineBytes)
				p.kill()
				goto finish
			}
			if len(bytes.TrimSpace(line)) > 0 {
				if len(p.redactExpanded) > 0 {
					line = redactBytesWithExpanded(line, p.redactExpanded)
				}
				select {
				case <-p.stop:
					goto finish
				default:
				}
				select {
				case p.lines <- line:
				case <-p.stop:
					goto finish
				}
			}
			if err != nil {
				break
			}
		}
	finish:
		_ = stdout.Close()
		p.killMu.Lock()
		wasKilled := p.killed
		p.killMu.Unlock()
		waitBudget := lineProcPostEOFWait
		if wasKilled {
			waitBudget = lineProcKillWait
		}
		waitErr, reaped := waitCmdBounded(p.cmd, waitBudget)
		if !reaped {
			if !wasKilled && p.cmd != nil && p.cmd.Process != nil {
				p.kill()
				waitErr, reaped = waitCmdBounded(p.cmd, lineProcKillWait)
			}
			if !reaped {
				pid := 0
				if p.cmd != nil && p.cmd.Process != nil {
					pid = p.cmd.Process.Pid
				}
				log.Printf("[harness] process pid=%d did not exit within %s after kill; abandoning wait", pid, lineProcKillWait)
			}
		}
		p.killMu.Lock()
		p.reaped, p.waitErr = reaped, waitErr
		killedNow := p.killed
		p.killMu.Unlock()
		if killedNow {
			doneProc(nil)
		} else {
			doneProc(waitErr)
		}
		if p.stderrRedactor != nil {
			_ = p.stderrRedactor.Flush()
		}
		close(p.lines)
		close(p.done)
	}()
	return p, nil
}
func (p *lineProc) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}
func (p *lineProc) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func (p *lineProc) kill() {
	p.killMu.Lock()
	firstStop := !p.stopped
	if firstStop {
		if p.stopped = true; p.stop != nil {
			close(p.stop)
		}
	}
	if !p.reaped && !p.killed && p.cmd != nil && p.cmd.Process != nil {
		p.killed = true
		_ = killProcessGroup(p.cmd)
	}
	p.killMu.Unlock()
	if firstStop && p.stdin != nil {
		_ = p.stdin.Close()
	}
}
func (p *lineProc) waitDone(timeout time.Duration) {
	if p == nil || p.done == nil {
		return
	}
	if timeout <= 0 {
		select {
		case <-p.done:
		default:
		}
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
	}
}
func (p *lineProc) exitDetail() string {
	p.killMu.Lock()
	waitErr := p.waitErr
	p.killMu.Unlock()
	stderr := redactACPLogText(strings.TrimSpace(p.stderr.String()), 2048)
	switch {
	case waitErr != nil && stderr != "":
		return fmt.Sprintf("%s: %s", waitErr.Error(), stderr)
	case stderr != "":
		return stderr
	case waitErr != nil:
		return waitErr.Error()
	default:
		return "process exited"
	}
}

type tailWriter struct {
	mu      sync.Mutex
	buf     []byte
	lineBuf []byte
	onLine  func(string)
}

func (w *tailWriter) setOnLine(fn func(string)) {
	w.mu.Lock()
	w.onLine = fn
	if fn == nil {
		w.lineBuf = nil
	}
	w.mu.Unlock()
}

func (w *tailWriter) Write(b []byte) (int, error) {
	const limit = 4096
	const maxLineBuf = 8192
	w.mu.Lock()
	if len(b) >= limit {
		if cap(w.buf) < limit {
			w.buf = make([]byte, limit)
		} else {
			w.buf = w.buf[:limit]
		}
		copy(w.buf, b[len(b)-limit:])
	} else {
		if total := len(w.buf) + len(b); total > limit {
			keep := limit - len(b)
			copy(w.buf, w.buf[len(w.buf)-keep:])
			w.buf = w.buf[:keep]
		}
		w.buf = append(w.buf, b...)
	}
	cb := w.onLine
	var lines []string
	if cb != nil {
		w.lineBuf = append(w.lineBuf, b...)
		for {
			idx := bytes.IndexByte(w.lineBuf, '\n')
			if idx < 0 {
				break
			}
			line := string(bytes.TrimRight(w.lineBuf[:idx], "\r"))
			lines = append(lines, line)
			w.lineBuf = w.lineBuf[idx+1:]
		}
		if len(w.lineBuf) > maxLineBuf {
			w.lineBuf = append(w.lineBuf[:0], w.lineBuf[len(w.lineBuf)-maxLineBuf:]...)
		}
	}
	w.mu.Unlock()
	if cb != nil {
		for _, line := range lines {
			cb(line)
		}
	}
	return len(b), nil
}
func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}
func splitModel(m string) (provider, id string) {
	provider, id, _ = strings.Cut(m, "/")
	return provider, id
}
func newUUID() string {
	h := randHex(16)
	b := []byte(h)
	b[12] = '4'
	b[16] = "89ab"[int(b[16])%4]
	return string(b[0:8]) + "-" + string(b[8:12]) + "-" + string(b[12:16]) + "-" + string(b[16:20]) + "-" + string(b[20:32])
}
func procEnv(cmd *exec.Cmd, opts RunOptions) []string {
	var env []string
	if cmd.Env != nil {
		env = append([]string(nil), cmd.Env...)
	} else {
		env = augmentedEnv(nil)
	}
	pooled := !opts.Ephemeral && !opts.NoPool
	if pooled {
		env = unsetEnvVar(env, "PEBBLE_HOP")
		env = unsetEnvVar(env, "BOT_HUB_HOP")
	}
	for k, v := range opts.Bot.Env {
		if pooled && isHopEnvKey(k) {
			continue
		}
		env = setEnvVar(env, k, v)
	}
	if opts.Ephemeral || opts.NoPool {
		for k, v := range opts.MCPEnv {
			env = setEnvVar(env, k, v)
		}
	}
	for k, v := range opts.ExtraEnv {
		if pooled && isHopEnvKey(k) {
			continue
		}
		env = setEnvVar(env, k, v)
	}
	wd := strings.TrimSpace(opts.Bot.Workspace)
	if wd == "" && cmd != nil {
		wd = strings.TrimSpace(cmd.Dir)
	}
	if dirs := runtimeenv.WorkspaceBinDirs(wd); len(dirs) > 0 {
		env = runtimeenv.PrependPathEnv(env, dirs)
	}
	return env
}
func effectiveMCPEnv(opts RunOptions) map[string]string {
	if opts.Ephemeral || opts.NoPool || len(opts.MCPEnv) == 0 {
		return opts.MCPEnv
	}
	_, hasPebbleHop := opts.MCPEnv["PEBBLE_HOP"]
	_, hasLegacyHop := opts.MCPEnv["BOT_HUB_HOP"]
	if !hasPebbleHop && !hasLegacyHop {
		return opts.MCPEnv
	}
	out := make(map[string]string, len(opts.MCPEnv))
	for k, v := range opts.MCPEnv {
		if isHopEnvKey(k) {
			continue
		}
		out[k] = v
	}
	return out
}
func unsetEnvVar(env []string, key string) []string {
	prefix := key + "="
	out := env[:0]
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}
func augmentedEnv(extra map[string]string) []string {
	env, pathVal := os.Environ(), os.Getenv("PATH")
	if _, joined := defaultExtraBinDirsCached(); joined != "" {
		if pathVal != "" {
			pathVal = pathVal + string(os.PathListSeparator) + joined
		} else {
			pathVal = joined
		}
		env = setEnvVar(env, "PATH", pathVal)
	}
	for k, v := range extra {
		env = setEnvVar(env, k, v)
	}
	return env
}
func setEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}
func mergedEnv(botEnv, extraEnv map[string]string) []string {
	env := augmentedEnv(nil)
	for k, v := range botEnv {
		env = setEnvVar(env, k, v)
	}
	for k, v := range extraEnv {
		env = setEnvVar(env, k, v)
	}
	return env
}
func withBotTimeout(ctx context.Context, timeoutSec int) (context.Context, context.CancelFunc) {
	return withTurnTimeout(ctx, timeoutSec, RunOptions{})
}

type imageAttachment struct {
	MimeType, DataB64 string
}

func readImageAttachments(atts []Attachment) []imageAttachment {
	var out []imageAttachment
	for _, att := range atts {
		if att.Kind != "image" || att.Path == "" {
			continue
		}
		raw, err := os.ReadFile(att.Path)
		if err != nil || len(raw) == 0 {
			continue
		}
		mt := att.MimeType
		mt = cmp.Or(mt, "image/png")
		out = append(out, imageAttachment{MimeType: mt, DataB64: base64.StdEncoding.EncodeToString(raw)})
	}
	return out
}

var mcpConfigMu sync.Mutex

func upsertMCPConfig(path string, opts RunOptions) error {
	return upsertMCPConfigWithTimeout(path, opts, 0)
}
func upsertMCPConfigWithTimeout(path string, opts RunOptions, timeoutSeconds int) error {
	if len(opts.MCPCommand) == 0 {
		return nil
	}
	mcpConfigMu.Lock()
	defer mcpConfigMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	delete(servers, config.LegacyMCPServerName)
	server := map[string]any{"command": opts.MCPCommand[0], "args": opts.MCPCommand[1:]}
	if mcpEnv := effectiveMCPEnv(opts); len(mcpEnv) > 0 {
		server["env"] = mcpEnv
	}
	if timeoutSeconds != 0 {
		server["timeoutSeconds"] = timeoutSeconds
	}
	servers[config.MCPServerName] = server
	doc["mcpServers"] = servers
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	want := append(b, '\n')
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, want) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, want, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
func removeMCPConfigServers(path string, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	mcpConfigMu.Lock()
	defer mcpConfigMu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok || len(servers) == 0 {
		return nil
	}
	changed := false
	for _, name := range names {
		if _, exists := servers[name]; exists {
			delete(servers, name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	doc["mcpServers"] = servers
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	want := append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, want, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

const (
	defaultProcIdleTTL      = 0
	defaultProcReapInterval = 5 * time.Minute
)

func configuredProcIdleTTL() time.Duration {
	if raw := config.LookupEnv("PEBBLE_HARNESS_IDLE_MINUTES", "BOT_HUB_HARNESS_IDLE_MINUTES"); raw != "" {
		if mins, err := strconv.Atoi(raw); err == nil && mins > 0 {
			return time.Duration(mins) * time.Minute
		}
	}
	return defaultProcIdleTTL
}

type poolProc interface {
	comparable
	alive() bool
	kill()
}
type waitableProc interface {
	waitDone(time.Duration)
}
type procEntry[P poolProc] struct {
	proc     P
	inUse    int
	lastUsed time.Time
	evicted  bool
}
type poolAcquireInfo struct {
	Reused         bool
	ColdReason     string
	EvictDetail    string
	AcquireSpawnMs int64
}
type procPool[P poolProc] struct {
	mu           sync.Mutex
	entries      map[string]*procEntry[P]
	unpooled     map[P]struct{}
	lastReapedAt map[string]time.Time
	idleTTL      *time.Duration
	reapInterval time.Duration
	stopReaper   chan struct{}
	closed       bool
}

func (p *procPool[P]) effectiveIdleTTL() time.Duration {
	if p.idleTTL != nil {
		return *p.idleTTL
	}
	return configuredProcIdleTTL()
}
func (p *procPool[P]) effectiveReapInterval() time.Duration {
	if p.reapInterval > 0 {
		return p.reapInterval
	}
	return defaultProcReapInterval
}
func (p *procPool[P]) ensureReaperLocked() {
	if p.stopReaper != nil || p.closed {
		return
	}
	if ttl := p.effectiveIdleTTL(); ttl <= 0 {
		return
	}
	interval, stop := p.effectiveReapInterval(), make(chan struct{})
	p.stopReaper = stop
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				p.reapIdle(now)
			}
		}
	}()
}
func (p *procPool[P]) trackUnpooledLocked(proc P) {
	if p.unpooled == nil {
		p.unpooled = make(map[P]struct{})
	}
	p.unpooled[proc] = struct{}{}
}
func (p *procPool[P]) unpooledReleaseFunc(proc P) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.unpooled, proc)
			p.mu.Unlock()
			proc.kill()
		})
	}
}
func (p *procPool[P]) acquireUnpooled(start func() (P, error)) (P, func(), error) {
	proc, rel, _, err := p.acquireUnpooledObserved(start)
	return proc, rel, err
}
func (p *procPool[P]) acquireUnpooledObserved(start func() (P, error)) (P, func(), poolAcquireInfo, error) {
	var info poolAcquireInfo
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		var zero P
		return zero, nil, info, errors.New("harness closed")
	}
	p.mu.Unlock()
	spawnStart := time.Now()
	proc, err := start()
	info.AcquireSpawnMs = time.Since(spawnStart).Milliseconds()
	if err != nil {
		var zero P
		return zero, nil, info, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		proc.kill()
		var zero P
		return zero, nil, info, errors.New("harness closed")
	}
	p.trackUnpooledLocked(proc)
	p.mu.Unlock()
	return proc, p.unpooledReleaseFunc(proc), info, nil
}
func (p *procPool[P]) has(botID string, match func(P) bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	e := p.entries[botID]
	if e == nil || !e.proc.alive() {
		return false
	}
	return match == nil || match(e.proc)
}
func (p *procPool[P]) acquire(botID string, reusable func(P) bool, start func() (P, error)) (P, func(), error) {
	var check func(P) (bool, string, string)
	if reusable != nil {
		check = func(proc P) (bool, string, string) {
			if reusable(proc) {
				return true, "", ""
			}
			return false, "pool_reusable_false", ""
		}
	}
	proc, rel, _, err := p.acquireObserved(botID, check, start)
	return proc, rel, err
}
func (p *procPool[P]) acquireObserved(botID string, check func(P) (ok bool, reason string, detail string), start func() (P, error)) (P, func(), poolAcquireInfo, error) {
	var old P
	var hasOld, forceUnpooled bool
	var info poolAcquireInfo
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		var zero P
		return zero, nil, info, errors.New("harness closed")
	}
	if e := p.entries[botID]; e != nil {
		if e.inUse > 0 {
			forceUnpooled = true
			info.ColdReason = "pool_busy_unpooled"
		} else if !e.proc.alive() {
			old, hasOld = e.proc, true
			delete(p.entries, botID)
			info.ColdReason = "proc_dead"
		} else {
			ok, reason, detail := true, "", ""
			if check != nil {
				ok, reason, detail = check(e.proc)
			}
			if ok {
				e.inUse++
				delete(p.lastReapedAt, botID)
				proc := e.proc
				p.mu.Unlock()
				return proc, p.releaseFunc(botID, e), poolAcquireInfo{Reused: true}, nil
			}
			old, hasOld = e.proc, true
			delete(p.entries, botID)
			info.ColdReason = cmp.Or(reason, "pool_evicted")
			info.EvictDetail = detail
		}
	} else if _, wasReaped := p.lastReapedAt[botID]; wasReaped {
		delete(p.lastReapedAt, botID)
		info.ColdReason = "proc_idle_reaped"
	}
	p.mu.Unlock()
	if hasOld {
		log.Printf("[harness] pool evict key=%s reason=%s detail=%s", botID, info.ColdReason, info.EvictDetail)
		old.kill()
	}
	spawnStart := time.Now()
	proc, err := start()
	info.AcquireSpawnMs = time.Since(spawnStart).Milliseconds()
	if err != nil {
		var zero P
		return zero, nil, info, err
	}
	var replaced P
	var hasReplaced bool
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		proc.kill()
		var zero P
		return zero, nil, info, errors.New("harness closed")
	}
	if forceUnpooled {
		p.trackUnpooledLocked(proc)
		p.mu.Unlock()
		return proc, p.unpooledReleaseFunc(proc), info, nil
	}
	if p.entries == nil {
		p.entries = make(map[string]*procEntry[P])
	}
	if prev := p.entries[botID]; prev != nil {
		if prev.inUse > 0 {
			info.ColdReason = cmp.Or(info.ColdReason, "pool_busy_unpooled")
			p.trackUnpooledLocked(proc)
			p.mu.Unlock()
			return proc, p.unpooledReleaseFunc(proc), info, nil
		}
		replaced, hasReplaced = prev.proc, true
	}
	entry := &procEntry[P]{proc: proc, inUse: 1, lastUsed: time.Now()}
	p.entries[botID] = entry
	delete(p.lastReapedAt, botID)
	p.ensureReaperLocked()
	p.mu.Unlock()
	if hasReplaced {
		replaced.kill()
	}
	return proc, p.releaseFunc(botID, entry), info, nil
}
func (p *procPool[P]) releaseFunc(botID string, entry *procEntry[P]) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			var killProc bool
			p.mu.Lock()
			if entry.inUse > 0 {
				entry.inUse--
			}
			if entry.lastUsed = time.Now(); entry.evicted && entry.inUse == 0 {
				delete(p.unpooled, entry.proc)
				killProc = true
			}
			p.mu.Unlock()
			if killProc {
				entry.proc.kill()
			}
		})
	}
}
func killAndWaitProcs[P poolProc](procs []P) {
	if len(procs) == 0 {
		return
	}
	for _, proc := range procs {
		proc.kill()
	}
	deadline := time.Now().Add(lineProcKillWait)
	for _, proc := range procs {
		wp, ok := any(proc).(waitableProc)
		if !ok {
			continue
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return
		}
		wp.waitDone(rem)
	}
}
func (p *procPool[P]) reapIdle(now time.Time) {
	ttl := p.effectiveIdleTTL()
	if ttl <= 0 {
		return
	}
	var toKill []P
	p.mu.Lock()
	for id, e := range p.entries {
		if e.inUse == 0 && now.Sub(e.lastUsed) >= ttl {
			toKill = append(toKill, e.proc)
			delete(p.entries, id)
			if p.lastReapedAt == nil {
				p.lastReapedAt = make(map[string]time.Time)
			}
			p.lastReapedAt[id] = now
		}
	}
	p.mu.Unlock()
	killAndWaitProcs(toKill)
}
func (p *procPool[P]) popMatching(match func(P) bool) []P {
	if match == nil {
		return nil
	}
	var popped []P
	p.mu.Lock()
	for id, e := range p.entries {
		if !match(e.proc) {
			continue
		}
		delete(p.entries, id)
		delete(p.lastReapedAt, id)
		if e.inUse > 0 {
			e.evicted = true
			p.trackUnpooledLocked(e.proc)
		} else {
			popped = append(popped, e.proc)
		}
	}
	p.mu.Unlock()
	return popped
}
func (p *procPool[P]) drop(botID string, target P) {
	p.mu.Lock()
	if e := p.entries[botID]; e != nil && e.proc == target {
		delete(p.entries, botID)
	}
	delete(p.lastReapedAt, botID)
	delete(p.unpooled, target)
	p.mu.Unlock()
	target.kill()
}
func (p *procPool[P]) clear() {
	var toKill []P
	p.mu.Lock()
	for id, e := range p.entries {
		delete(p.entries, id)
		if e.inUse > 0 {
			e.evicted = true
			p.trackUnpooledLocked(e.proc)
		} else {
			toKill = append(toKill, e.proc)
		}
	}
	clear(p.lastReapedAt)
	p.mu.Unlock()
	killAndWaitProcs(toKill)
}
func (p *procPool[P]) close() {
	var toKill []P
	p.mu.Lock()
	p.closed = true
	stop := p.stopReaper
	p.stopReaper = nil
	for id, e := range p.entries {
		toKill = append(toKill, e.proc)
		delete(p.entries, id)
	}
	for proc := range p.unpooled {
		toKill = append(toKill, proc)
		delete(p.unpooled, proc)
	}
	clear(p.lastReapedAt)
	p.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	killAndWaitProcs(toKill)
}
func combinedOutputRetryBusy(ctx context.Context, build func() *exec.Cmd) ([]byte, error) {
	var (
		out []byte
		err error
	)
	for attempt := 0; attempt < 5; attempt++ {
		out, err = build().CombinedOutput()
		if !isTextFileBusy(err) || attempt == 4 {
			return out, err
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(time.Duration(10*(1<<attempt)) * time.Millisecond):
		}
	}
	return out, err
}
func startCmdRetryBusy(build func() *exec.Cmd) (*exec.Cmd, error) {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		cmd := build()
		if err = validateCmdDir(cmd.Dir); err != nil {
			return nil, err
		}
		if err = cmd.Start(); err == nil {
			return cmd, nil
		}
		if !isTextFileBusy(err) || attempt == 4 {
			return nil, err
		}
		time.Sleep(time.Duration(10*(1<<attempt)) * time.Millisecond)
	}
	return nil, err
}
