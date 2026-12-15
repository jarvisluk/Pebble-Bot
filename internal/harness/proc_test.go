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
	aliveFlag, killed atomic.Bool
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
	tbGotEq(t, pool.effectiveIdleTTL(), 0, "expected default idleTTL=0 (no reaping), got %v")
	proc, release, err := pool.acquire("b1", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	release()
	pool.reapIdle(time.Now().Add(24 * time.Hour))
	tbFailIf(t, proc.killed.Load(), "process must not be reaped when idle reaping is disabled by default")
}
func TestProcPoolIdleReapRespectsInUseAndTTL(t *testing.T) {
	t.Parallel()
	ttl := 50 * time.Millisecond
	pool := &procPool[*fakePoolProc]{idleTTL: &ttl, reapInterval: 10 * time.Millisecond}
	defer pool.close()
	pBusy, releaseBusy, err := pool.acquire("busy", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	pIdle, releaseIdle, err := pool.acquire("idle", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	releaseIdle()
	deadline := time.Now().Add(time.Second)
	for !pIdle.killed.Load() && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	tbFailIf(t, !pIdle.killed.Load(), "expected idle process to be reaped after TTL")
	tbFailIf(t, pBusy.killed.Load(), "in-use process must never be reaped while active")
	releaseBusy()
}
func TestUpsertMCPConfigAtomicAndIdempotent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path, opts := filepath.Join(dir, "sub", "mcp.json"), RunOptions{MCPCommand: []string{"/usr/local/bin/pebble", "mcp"}, MCPEnv: map[string]string{"PEBBLE_API_TOKEN": "tok"}}
	tbMust(t, upsertMCPConfig(path, opts))
	info1, err := os.Stat(path)
	tbLazyF(t, err != nil || info1.Mode().Perm() != 0o600, "expected 0600 perms, got %v err=%v", func() []any { return []any{info1.Mode().Perm(), err} })
	time.Sleep(20 * time.Millisecond)
	tbMust(t, upsertMCPConfig(path, opts))
	info2 := tbVal(os.Stat(path))(t)
	tbFailIf(t, !info2.ModTime().Equal(info1.ModTime()), "expected identical upsertMCPConfig call to skip rewriting file")
}
func TestReadFrontmatterHead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p, content := filepath.Join(dir, "SKILL.md"), "---\nname: my-skill\ndescription: short desc\n---\n"+strings.Repeat("x", 8192)
	tbMust(t, os.WriteFile(p, []byte(content), 0o644))
	head := tbVal(readFrontmatterHead(p, frontmatterHeadBytes))(t)
	tbFailIf(t, len(head) != frontmatterHeadBytes, "expected %d bytes read, got %d", frontmatterHeadBytes, len(head))
	name, desc := parseFrontmatter(head)
	tbFailIf(t, name != "my-skill" || desc != "short desc", "unexpected frontmatter: name=%q desc=%q", name, desc)
}
func TestProcPoolConcurrentAcquireDoesNotKillOrShareInUse(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()
	p1, release1, err := pool.acquire("b1", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	p2, release2, err := pool.acquire("b1", func(*fakePoolProc) bool { return true }, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	tbFailNowIf(t, p2 == p1, "concurrent acquire must not hand out an in-use proc")
	tbFailNowIf(t, p1.killed.Load(), "concurrent acquire must not kill an in-use proc")
	p3, release3, err := pool.acquire("b1", func(*fakePoolProc) bool { return false }, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	tbFailNowIf(t, p3 == p1 || p3 == p2, "expected distinct isolated proc for concurrent non-reusable acquire")
	tbFailNowIf(t, p1.killed.Load(), "non-reusable concurrent acquire must not kill active pooled proc")
	pool.drop("b1", p3)
	tbFailNowIf(t, !p3.killed.Load(), "expected drop to kill unpooled proc p3")
	release3()
	tbFailNowIf(t, p1.killed.Load(), "dropping unpooled proc must not kill pooled proc p1")
	release2()
	tbFailNowIf(t, !p2.killed.Load(), "expected unpooled release to kill p2")
	tbFailNowIf(t, p1.killed.Load(), "releasing unpooled proc p2 must not kill p1")
	release1()
	tbFailNowIf(t, p1.killed.Load(), "releasing pooled proc p1 must keep it warm")
	p4, release4, err := pool.acquire("b1", func(p *fakePoolProc) bool { return p == p1 }, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	defer release4()
	tbFailNowIf(t, p4 != p1, "expected pooled proc p1 to remain cached and reusable after concurrent unpooled turns")
}
func TestProcPoolConcurrentColdMissesDoNotKillEachOther(t *testing.T) {
	t.Parallel()
	pool, startEntered, allowFinish1, allowFinish2 := &procPool[*fakePoolProc]{}, make(chan int, 2), make(chan struct{}), make(chan struct{})
	var p1, p2 *fakePoolProc
	var r1, r2 func()
	var err1, e2 error
	var wg sync.WaitGroup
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
	tbFailIf(t, err1 != nil || e2 != nil, "acquire errors: err1=%v err2=%v", err1, e2)
	tbFailNowIf(t, p1 == p2, "expected distinct procs from concurrent cold misses")
	tbLazyF(t, p1.killed.Load() || p2.killed.Load(), "neither concurrent proc may be killed while in use: p1.killed=%v p2.killed=%v", func() []any { return []any{p1.killed.Load(), p2.killed.Load()} })
	pool.close()
	tbLazyF(t, !p1.killed.Load() || !p2.killed.Load(), "expected pool.close to kill both pooled and unpooled procs: p1=%v p2=%v", func() []any { return []any{p1.killed.Load(), p2.killed.Load()} })
	r1()
	r2()
}
func TestStartLineProcKillUnblocksFullBufferAndReaps(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	cmd := exec.Command("/bin/sh", "-c", `i=0; while [ "$i" -lt 2500 ]; do echo "{\"n\":$i}"; i=$((i+1)); done; sleep 30`)
	lp, deadline := tbVal(startLineProc(cmd))(t, "startLineProc: %v"), time.Now().Add(5*time.Second)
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
	tbFailNowIf(t, lp.alive(), "expected alive()==false after done closes")
	lp.killMu.Lock()
	reaped := lp.reaped
	lp.killMu.Unlock()
	tbFailNowIf(t, !reaped, "expected process to be marked reaped after cmd.Wait()")
}
func TestStartLineProcDoesNotSignalAfterReap(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	cmd := exec.Command("/bin/sh", "-c", `echo '{"ok":true}'`)
	lp := tbVal(startLineProc(cmd))(t, "startLineProc: %v")
	for range lp.lines {
	}
	select {
	case <-lp.done:
	case <-time.After(3 * time.Second):
		t.Fatal("expected done to close on normal exit")
	}
	lp.kill()
	lp.killMu.Lock()
	reaped, killed := lp.reaped, lp.killed
	lp.killMu.Unlock()
	tbFailNowIf(t, !reaped, "expected reaped==true after natural exit")
	tbFailNowIf(t, killed, "kill() must not send SIGKILL after process has already been reaped")
}
func TestProcPoolClearPreservesActiveTurnsAndKillsOnReleaseOrClose(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	defer pool.close()
	pIdle, relIdle, err := pool.acquire("idle-bot", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	relIdle()
	pActive, relActive, err := pool.acquire("active-bot", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	pool.clear()
	tbFailNowIf(t, !pIdle.killed.Load(), "expected idle proc to be killed by clear()")
	tbFailNowIf(t, pActive.killed.Load(), "clear() must not kill an in-use proc while active")
	pFresh, relFresh, err := pool.acquire("active-bot", nil, func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbMust(t, err)
	tbFailNowIf(t, pFresh == pActive, "expected fresh proc after clear() evicted pActive")
	relActive()
	tbFailNowIf(t, !pActive.killed.Load(), "expected evicted proc to be killed on release")
	pool.clear()
	tbFailNowIf(t, pFresh.killed.Load(), "clear() must not kill active pFresh")
	pool.close()
	tbFailNowIf(t, !pFresh.killed.Load(), "expected close() to kill evicted active proc tracked in unpooled")
	relFresh()
}
func TestProcPoolAcquireUnpooledRespectsCloseAndKillsOnClose(t *testing.T) {
	t.Parallel()
	pool := &procPool[*fakePoolProc]{}
	pUnpooled, relUnpooled, err := pool.acquireUnpooled(func() (*fakePoolProc, error) { return newFakePoolProc(), nil })
	tbFailIf(t, err != nil, "acquireUnpooled failed: %v", err)
	pool.close()
	tbFailNowIf(t, !pUnpooled.killed.Load(), "expected close() to terminate active unpooled proc")
	relUnpooled()
	startCalled := false
	if _, _, err := pool.acquireUnpooled(func() (*fakePoolProc, error) {
		startCalled = true
		return newFakePoolProc(), nil
	}); err == nil {
		t.Fatal("expected acquireUnpooled on closed pool to fail")
	}
	tbFailNowIf(t, startCalled, "acquireUnpooled on closed pool must not invoke start()")
}
func TestStartLineProcEnforcesMaxLineBytesCap(t *testing.T) {
	t.Parallel()
	acquireShellSlot(t)
	cmd := exec.Command("/bin/sh", "-c", `awk 'BEGIN { for (i=0; i<16384; i++) printf "a"; printf "\n" }'`)
	lp := tbVal(startLineProcWithLimit(cmd, 1024))(t, "startLineProcWithLimit: %v")
	for range lp.lines {
	}
	select {
	case <-lp.done:
	case <-time.After(3 * time.Second):
		lp.kill()
		t.Fatal("startLineProcWithLimit hung on oversized stdout line")
	}
	tbLazyF(t, !strings.Contains(lp.stderr.String(), "stdout line exceeded"), "expected stderr to record oversized line termination, got %q", func() []any { return []any{lp.stderr.String()} })
}
