//go:build !windows

package terminal

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestSanitizeAndRedact(t *testing.T) {
	raw := "\x1b[32mhello\x1b[0m\r\nprogress 10%\rprogress 100%\r\nfoo\bbar\r\nBearer supersecrettoken12345\r\nPEBBLE_API_TOKEN=secretvalue999"
	got := CleanForBot(raw)
	tbFailIf(t, strings.Contains(got, "\x1b"), "expected ANSI stripped, got %q", got)
	tbFailIf(t, !strings.Contains(got, "progress 100%") || strings.Contains(got, "progress 10%"), "expected CR overwrite resolved, got %q", got)
	tbFailIf(t, !strings.Contains(got, "fobar"), "expected backspace applied, got %q", got)
	tbFailIf(t, strings.Contains(got, "supersecrettoken12345") || strings.Contains(got, "secretvalue999"), "expected secrets redacted, got %q", got)
}
func TestTailLinesAndBytes(t *testing.T) {
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line-content"
	}
	trimmed, trunc := TailLinesAndBytes(strings.Join(lines, "\n"), 5, 4096)
	tbFailNowIf(t, !trunc, "expected truncation")
	tbGotEq(t, len(strings.Split(trimmed, "\n")), 5, "expected 5 lines, got %d")
}
func TestPTYInteractiveSecondaryInputAndNoEchoPassword(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	cwd := t.TempDir()
	sess := tbVal(mgr.Create(CreateOptions{BotID: "slate", Cwd: cwd, Shell: "/bin/sh", Cols: 100, Rows: 30}))(t, "Create failed: %v")
	_, ch, _, unsub := sess.Subscribe()
	defer unsub()
	secret, cmd := "MyTopSecretPass_8472", `stty -echo; printf "PROMPT_%s: " "READY"; read pw; stty echo; printf "\nPW_LEN=%d\n" "${#pw}"`
	tbMustf(t, sess.ExecCommand(cmd), "ExecCommand failed: %v")
	waitForOutput(t, ch, "PROMPT_READY:", 5*time.Second)
	tbMustf(t, sess.WriteInput([]byte(secret+"\n")), "WriteInput password failed: %v")
	waitForOutput(t, ch, "PW_LEN=20", 5*time.Second)
	out, _, _ := sess.ReadOutput(100, 8192)
	tbFailIf(t, !strings.Contains(out, "PW_LEN=20"), "expected PW_LEN=20 in output, got %q", out)
	tbFailIf(t, strings.Contains(out, secret), "SECURITY FAILURE: no-echo password leaked into ReadOutput: %q", out)
	delta, cursors := mgr.PeekDeltas("slate", "", 4096)
	tbFailIf(t, !strings.Contains(delta, "PW_LEN=20"), "expected PW_LEN=20 in PeekDeltas, got %q", delta)
	tbFailIf(t, strings.Contains(delta, secret), "SECURITY FAILURE: no-echo password leaked into PeekDeltas: %q", delta)
	mgr.CommitDeltas(cursors)
	deltaAfter, _ := mgr.PeekDeltas("slate", "", 4096)
	tbFailIf(t, deltaAfter != "", "expected empty delta after commit, got %q", deltaAfter)
	tbMustf(t, sess.ExecCommand("echo SECOND_STEP_OK"), "second ExecCommand failed: %v")
	waitForOutput(t, ch, "SECOND_STEP_OK", 5*time.Second)
	hb, lines, _ := sess.ConsumeHandback("", 80, 4096)
	tbFailIf(t, !strings.Contains(hb, "SECOND_STEP_OK") || lines == 0, "expected SECOND_STEP_OK in handback, got lines=%d text=%q", lines, hb)
	tbFailIf(t, strings.Contains(hb, secret), "SECURITY FAILURE: no-echo password leaked into handback")
	tbMustf(t, mgr.Delete(sess.ID()), "Delete failed: %v")
	if _, ok := mgr.Get(sess.ID()); ok {
		t.Fatal("expected session deleted")
	}
}
func waitForOutput(t *testing.T, ch <-chan []byte, substr string, timeout time.Duration) {
	t.Helper()
	var buf strings.Builder
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case chunk, ok := <-ch:
			tbLazyF(t, !ok, "channel closed before %q appeared; got %q", func() []any { return []any{substr, buf.String()} })
			buf.Write(chunk)
			if strings.Contains(buf.String(), substr) {
				return
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %q; got %q", substr, buf.String())
		}
	}
}
func TestManagerFindReusableAndList(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()
	cwd := t.TempDir()
	s1 := tbVal(mgr.Create(CreateOptions{BotID: "b1", Cwd: cwd, Shell: "/bin/sh"}))(t, "create s1: %v")
	tbMustf(t, tbDrop1(os.Stat(cwd)), "cwd missing: %v")
	if found, ok := mgr.FindReusable("b1", "", "local"); !ok || found.ID() != s1.ID() {
		t.Fatalf("expected reusable %s, got %v", s1.ID(), found)
	}
	list := mgr.List("b1")
	tbFailIf(t, len(list) != 1 || list[0].ID != s1.ID(), "unexpected list: %#v", list)
}
