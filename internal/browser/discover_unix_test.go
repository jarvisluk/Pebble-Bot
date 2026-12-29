//go:build !windows

package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListLinuxProcFSProcesses(t *testing.T) {
	t.Parallel()
	procRoot := t.TempDir()
	pidDir := filepath.Join(procRoot, "4242")
	tbMustf(t, os.MkdirAll(pidDir, 0o755), "mkdir pidDir: %v")
	cmdline := strings.Join([]string{
		"/usr/bin/microsoft-edge",
		"--remote-debugging-port=0",
		"--user-data-dir=/home/alice/Edge Profile",
	}, "\x00") + "\x00"
	tbMustf(t, os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte(cmdline), 0o600), "write cmdline: %v")
	tbMustf(t, os.MkdirAll(filepath.Join(procRoot, "not-a-pid"), 0o755), "mkdir non-pid: %v")

	procs, ok := listLinuxProcFSProcesses(procRoot)
	tbFailIf(t, !ok || len(procs) != 1, "expected 1 proc from fake procfs, got ok=%v len=%d", ok, len(procs))
	info, parsed := parseProcessBrowserFlags(procs[0])
	tbFailIf(t, !parsed || info.browser != "Microsoft Edge" || info.userDataDir != "/home/alice/Edge Profile", "procfs parse mismatch: %+v ok=%v", info, parsed)
}
