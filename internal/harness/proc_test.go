package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakePoolProc struct {
	aliveFlag atomic.Bool
	killed    atomic.Bool
}

func newFakePoolProc() *fakePoolProc {
	p := &fakePoolProc{}
	p.aliveFlag.Store(true)
	return p
}

func (p *fakePoolProc) alive() bool { return p.aliveFlag.Load() }
func (p *fakePoolProc) kill() {
	p.aliveFlag.Store(false)
	p.killed.Store(true)
}

func TestProcPoolDefaultNoIdleReap(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()

	if got := pool.effectiveIdleTTL(); got != 0 {
		t.Fatalf("expected default idleTTL=0 (no reaping), got %v", got)
	}
	proc, release, err := pool.acquire("b1", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	release()
	pool.reapIdle(time.Now().Add(24 * time.Hour))
	if proc.killed.Load() {
		t.Fatalf("process must not be reaped when idle reaping is disabled by default")
	}
}

func TestProcPoolIdleReapRespectsInUseAndTTL(t *testing.T) {
	t.Parallel()
	ttl := 50 * time.Millisecond
	pool := &procPool[*fakePoolProc]{
		idleTTL:      &ttl,
		reapInterval: 10 * time.Millisecond,
	}
	defer pool.close()

	pBusy, releaseBusy, err := pool.acquire("busy", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pIdle, releaseIdle, err := pool.acquire("idle", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	releaseIdle()

	deadline := time.Now().Add(time.Second)
	for !pIdle.killed.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if !pIdle.killed.Load() {
		t.Fatalf("expected idle process to be reaped after TTL")
	}
	if pBusy.killed.Load() {
		t.Fatalf("in-use process must never be reaped while active")
	}
	releaseBusy()
}

func TestUpsertMCPConfigAtomicAndIdempotent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "mcp.json")
	opts := RunOptions{
		MCPCommand: []string{"/usr/local/bin/pebble", "mcp"},
		MCPEnv:     map[string]string{"PEBBLE_API_TOKEN": "tok"},
	}

	if err := upsertMCPConfig(path, opts); err != nil {
		t.Fatal(err)
	}
	info1, err := os.Stat(path)
	if err != nil || info1.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms, got %v err=%v", info1.Mode().Perm(), err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := upsertMCPConfig(path, opts); err != nil {
		t.Fatal(err)
	}
	info2, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info2.ModTime().Equal(info1.ModTime()) {
		t.Fatalf("expected identical upsertMCPConfig call to skip rewriting file")
	}
}

func TestReadFrontmatterHead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "SKILL.md")
	content := "---\nname: my-skill\ndescription: short desc\n---\n" + strings.Repeat("x", 8192)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	head, err := readFrontmatterHead(p, frontmatterHeadBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(head) != frontmatterHeadBytes {
		t.Fatalf("expected %d bytes read, got %d", frontmatterHeadBytes, len(head))
	}
	name, desc := parseFrontmatter(head)
	if name != "my-skill" || desc != "short desc" {
		t.Fatalf("unexpected frontmatter: name=%q desc=%q", name, desc)
	}
}

func TestProcPoolConcurrentAcquireDoesNotKillOrShareInUse(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()

	p1, release1, err := pool.acquire("b1", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	p2, release2, err := pool.acquire("b1", func(*fakePoolProc) bool { return true }, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if p2 == p1 {
		t.Fatal("concurrent acquire must not hand out an in-use proc")
	}
	if p1.killed.Load() {
		t.Fatal("concurrent acquire must not kill an in-use proc")
	}

	p3, release3, err := pool.acquire("b1", func(*fakePoolProc) bool { return false }, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if p3 == p1 || p3 == p2 {
		t.Fatal("expected distinct isolated proc for concurrent non-reusable acquire")
	}
	if p1.killed.Load() {
		t.Fatal("non-reusable concurrent acquire must not kill active pooled proc")
	}

	pool.drop("b1", p3)
	if !p3.killed.Load() {
		t.Fatal("expected drop to kill unpooled proc p3")
	}
	release3()
	if p1.killed.Load() {
		t.Fatal("dropping unpooled proc must not kill pooled proc p1")
	}

	release2()
	if !p2.killed.Load() {
		t.Fatal("expected unpooled release to kill p2")
	}
	if p1.killed.Load() {
		t.Fatal("releasing unpooled proc p2 must not kill p1")
	}

	release1()
	if p1.killed.Load() {
		t.Fatal("releasing pooled proc p1 must keep it warm")
	}
	p4, release4, err := pool.acquire("b1", func(p *fakePoolProc) bool { return p == p1 }, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer release4()
	if p4 != p1 {
		t.Fatal("expected pooled proc p1 to remain cached and reusable after concurrent unpooled turns")
	}
}

func TestProcPoolConcurrentColdMissesDoNotKillEachOther(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}

	startEntered := make(chan int, 2)
	allowFinish1 := make(chan struct{})
	allowFinish2 := make(chan struct{})

	var (
		p1, p2   *fakePoolProc
		r1, r2   func()
		err1, e2 error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		p1, r1, err1 = pool.acquire("cold", nil, func() (*fakePoolProc, error) {
			startEntered <- 1
			<-allowFinish1
			return newFakePoolProc(), nil
		})
	}()
	go func() {
		defer wg.Done()
		p2, r2, e2 = pool.acquire("cold", nil, func() (*fakePoolProc, error) {
			startEntered <- 2
			<-allowFinish2
			return newFakePoolProc(), nil
		})
	}()

	<-startEntered
	<-startEntered
	close(allowFinish1)
	time.Sleep(25 * time.Millisecond)
	close(allowFinish2)
	wg.Wait()

	if err1 != nil || e2 != nil {
		t.Fatalf("acquire errors: err1=%v err2=%v", err1, e2)
	}
	if p1 == p2 {
		t.Fatal("expected distinct procs from concurrent cold misses")
	}
	if p1.killed.Load() || p2.killed.Load() {
		t.Fatalf("neither concurrent proc may be killed while in use: p1.killed=%v p2.killed=%v", p1.killed.Load(), p2.killed.Load())
	}

	pool.close()
	if !p1.killed.Load() || !p2.killed.Load() {
		t.Fatalf("expected pool.close to kill both pooled and unpooled procs: p1=%v p2=%v", p1.killed.Load(), p2.killed.Load())
	}
	r1()
	r2()
}

func TestStartLineProcKillUnblocksFullBufferAndReaps(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	cmd := exec.Command("/bin/sh", "-c", `i=0; while [ "$i" -lt 2500 ]; do echo "{\"n\":$i}"; i=$((i+1)); done; sleep 30`)
	lp, err := startLineProc(cmd)
	if err != nil {
		t.Fatalf("startLineProc: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(lp.lines) < cap(lp.lines) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(lp.lines) < cap(lp.lines) {
		lp.kill()
		t.Fatalf("expected p.lines buffer (%d) to fill, got %d", cap(lp.lines), len(lp.lines))
	}

	lp.kill()
	select {
	case <-lp.done:
	case <-time.After(3 * time.Second):
		t.Fatal("startLineProc reader deadlocked on full p.lines buffer after kill()")
	}
	if lp.alive() {
		t.Fatal("expected alive()==false after done closes")
	}
	lp.killMu.Lock()
	reaped := lp.reaped
	lp.killMu.Unlock()
	if !reaped {
		t.Fatal("expected process to be marked reaped after cmd.Wait()")
	}
}

func TestStartLineProcDoesNotSignalAfterReap(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	cmd := exec.Command("/bin/sh", "-c", `echo '{"ok":true}'`)
	lp, err := startLineProc(cmd)
	if err != nil {
		t.Fatalf("startLineProc: %v", err)
	}
	for range lp.lines {
	}
	select {
	case <-lp.done:
	case <-time.After(3 * time.Second):
		t.Fatal("expected done to close on normal exit")
	}

	lp.kill()
	lp.killMu.Lock()
	reaped := lp.reaped
	killed := lp.killed
	lp.killMu.Unlock()
	if !reaped {
		t.Fatal("expected reaped==true after natural exit")
	}
	if killed {
		t.Fatal("kill() must not send SIGKILL after process has already been reaped")
	}
}

func TestProcPoolClearPreservesActiveTurnsAndKillsOnReleaseOrClose(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()

	pIdle, relIdle, err := pool.acquire("idle-bot", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	relIdle()

	pActive, relActive, err := pool.acquire("active-bot", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	pool.clear()
	if !pIdle.killed.Load() {
		t.Fatal("expected idle proc to be killed by clear()")
	}
	if pActive.killed.Load() {
		t.Fatal("clear() must not kill an in-use proc while active")
	}

	pFresh, relFresh, err := pool.acquire("active-bot", nil, func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pFresh == pActive {
		t.Fatal("expected fresh proc after clear() evicted pActive")
	}

	relActive()
	if !pActive.killed.Load() {
		t.Fatal("expected evicted proc to be killed on release")
	}

	pool.clear()
	if pFresh.killed.Load() {
		t.Fatal("clear() must not kill active pFresh")
	}
	pool.close()
	if !pFresh.killed.Load() {
		t.Fatal("expected close() to kill evicted active proc tracked in unpooled")
	}
	relFresh()
}

func TestProcPoolAcquireUnpooledRespectsCloseAndKillsOnClose(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}

	pUnpooled, relUnpooled, err := pool.acquireUnpooled(func() (*fakePoolProc, error) {
		return newFakePoolProc(), nil
	})
	if err != nil {
		t.Fatalf("acquireUnpooled failed: %v", err)
	}

	pool.close()
	if !pUnpooled.killed.Load() {
		t.Fatal("expected close() to terminate active unpooled proc")
	}
	relUnpooled()

	startCalled := false
	if _, _, err := pool.acquireUnpooled(func() (*fakePoolProc, error) {
		startCalled = true
		return newFakePoolProc(), nil
	}); err == nil {
		t.Fatal("expected acquireUnpooled on closed pool to fail")
	}
	if startCalled {
		t.Fatal("acquireUnpooled on closed pool must not invoke start()")
	}
}

func TestStartLineProcEnforcesMaxLineBytesCap(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)

	cmd := exec.Command("/bin/sh", "-c", `awk 'BEGIN { for (i=0; i<16384; i++) printf "a"; printf "\n" }'`)
	lp, err := startLineProcWithLimit(cmd, 1024)
	if err != nil {
		t.Fatalf("startLineProcWithLimit: %v", err)
	}
	for range lp.lines {
	}
	select {
	case <-lp.done:
	case <-time.After(3 * time.Second):
		lp.kill()
		t.Fatal("startLineProcWithLimit hung on oversized stdout line")
	}
	if !strings.Contains(lp.stderr.String(), "stdout line exceeded") {
		t.Fatalf("expected stderr to record oversized line termination, got %q", lp.stderr.String())
	}
}
