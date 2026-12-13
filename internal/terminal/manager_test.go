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
	if strings.Contains(got, "\x1b") {
		t.Fatalf("expected ANSI stripped, got %q", got)
	}
	if !strings.Contains(got, "progress 100%") || strings.Contains(got, "progress 10%") {
		t.Fatalf("expected CR overwrite resolved, got %q", got)
	}
	if !strings.Contains(got, "fobar") {
		t.Fatalf("expected backspace applied, got %q", got)
	}
	if strings.Contains(got, "supersecrettoken12345") || strings.Contains(got, "secretvalue999") {
		t.Fatalf("expected secrets redacted, got %q", got)
	}
}

func TestTailLinesAndBytes(t *testing.T) {
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line-content"
	}
	trimmed, trunc := TailLinesAndBytes(strings.Join(lines, "\n"), 5, 4096)
	if !trunc {
		t.Fatal("expected truncation")
	}
	if got := len(strings.Split(trimmed, "\n")); got != 5 {
		t.Fatalf("expected 5 lines, got %d", got)
	}
}

func TestPTYInteractiveSecondaryInputAndNoEchoPassword(t *testing.T) {
	mgr := NewManager(nil)
	defer mgr.Close()

	cwd := t.TempDir()
	sess, err := mgr.Create(CreateOptions{
		BotID: "slate",
		Cwd:   cwd,
		Shell: "/bin/sh",
		Cols:  100,
		Rows:  30,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	_, ch, _, unsub := sess.Subscribe()
	defer unsub()

	secret := "MyTopSecretPass_8472"
	cmd := `stty -echo; printf "PROMPT_%s: " "READY"; read pw; stty echo; printf "\nPW_LEN=%d\n" "${#pw}"`
	if err := sess.ExecCommand(cmd); err != nil {
		t.Fatalf("ExecCommand failed: %v", err)
	}

	waitForOutput(t, ch, "PROMPT_READY:", 5*time.Second)

	if err := sess.WriteInput([]byte(secret + "\n")); err != nil {
		t.Fatalf("WriteInput password failed: %v", err)
	}

	waitForOutput(t, ch, "PW_LEN=20", 5*time.Second)

	out, _, _ := sess.ReadOutput(100, 8192)
	if !strings.Contains(out, "PW_LEN=20") {
		t.Fatalf("expected PW_LEN=20 in output, got %q", out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("SECURITY FAILURE: no-echo password leaked into ReadOutput: %q", out)
	}

	delta, cursors := mgr.PeekDeltas("slate", "", 4096)
	if !strings.Contains(delta, "PW_LEN=20") {
		t.Fatalf("expected PW_LEN=20 in PeekDeltas, got %q", delta)
	}
	if strings.Contains(delta, secret) {
		t.Fatalf("SECURITY FAILURE: no-echo password leaked into PeekDeltas: %q", delta)
	}

	mgr.CommitDeltas(cursors)

	deltaAfter, _ := mgr.PeekDeltas("slate", "", 4096)
	if deltaAfter != "" {
		t.Fatalf("expected empty delta after commit, got %q", deltaAfter)
	}

	if err := sess.ExecCommand("echo SECOND_STEP_OK"); err != nil {
		t.Fatalf("second ExecCommand failed: %v", err)
	}
	waitForOutput(t, ch, "SECOND_STEP_OK", 5*time.Second)

	hb, lines, _ := sess.ConsumeHandback("", 80, 4096)
	if !strings.Contains(hb, "SECOND_STEP_OK") || lines == 0 {
		t.Fatalf("expected SECOND_STEP_OK in handback, got lines=%d text=%q", lines, hb)
	}
	if strings.Contains(hb, secret) {
		t.Fatalf("SECURITY FAILURE: no-echo password leaked into handback")
	}

	if err := mgr.Delete(sess.ID()); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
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
			if !ok {
				t.Fatalf("channel closed before %q appeared; got %q", substr, buf.String())
			}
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
	s1, err := mgr.Create(CreateOptions{BotID: "b1", Cwd: cwd, Shell: "/bin/sh"})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	if _, err := os.Stat(cwd); err != nil {
		t.Fatalf("cwd missing: %v", err)
	}
	found, ok := mgr.FindReusable("b1", "", "local")
	if !ok || found.ID() != s1.ID() {
		t.Fatalf("expected reusable %s, got %v", s1.ID(), found)
	}
	list := mgr.List("b1")
	if len(list) != 1 || list[0].ID != s1.ID() {
		t.Fatalf("unexpected list: %#v", list)
	}
}
