package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderSSHConfig_StrictSecurityAllowlist(t *testing.T) {
	_, validPub, _, _, err := GenerateEd25519SSHKey("test@pebble")
	if err != nil {
		t.Fatalf("GenerateEd25519SSHKey: %v", err)
	}

	items := []ItemSummary{
		{
			ID:           "vlt_1",
			Kind:         KindSSHKey,
			Title:        "SSH: predator",
			SSHHost:      "100.119.227.117",
			Username:     "acer",
			SSHPort:      22,
			SSHPublicKey: validPub,
		},
		{
			ID:           "vlt_2",
			Kind:         KindSSHKey,
			Title:        "SSH: bwg",
			SSHHost:      "100.122.78.4",
			Username:     "root",
			SSHPort:      52022,
			SSHPublicKey: validPub,
		},
		// Injection attempts that MUST be rejected:
		{
			ID:       "vlt_bad_host_nl",
			Kind:     KindSSHKey,
			Title:    "SSH: evil-nl",
			SSHHost:  "1.2.3.4\nProxyCommand sh -c id",
			Username: "root",
		},
		{
			ID:       "vlt_bad_host_flag",
			Kind:     KindSSHKey,
			Title:    "SSH: evil-flag",
			SSHHost:  "-oProxyCommand=id",
			Username: "root",
		},
		{
			ID:       "vlt_bad_user_pct",
			Kind:     KindSSHKey,
			Title:    "SSH: evil-user",
			SSHHost:  "10.0.0.1",
			Username: "root%h",
		},
		{
			ID:       "vlt_bad_port",
			Kind:     KindSSHKey,
			Title:    "SSH: evil-port",
			SSHHost:  "10.0.0.2",
			Username: "root",
			SSHPort:  70000,
		},
		{
			ID:           "vlt_bad_pub_opts",
			Kind:         KindSSHKey,
			Title:        "SSH: evil-pub",
			SSHHost:      "10.0.0.3",
			Username:     "root",
			SSHPublicKey: `command="id" ` + validPub,
		},
		// Missing host should be skipped (not rejected).
		{
			ID:       "vlt_no_host",
			Kind:     KindSSHKey,
			Title:    "SSH: no-host",
			Username: "root",
		},
	}

	res, err := RenderSSHConfig(items, SSHConfigRenderOptions{
		AgentSockPath: "/Users/test/.pebble/vault-ssh.sock",
		PubKeyDir:     "/Users/test/.ssh/pebble-vault-keys",
	})
	if err != nil {
		t.Fatalf("RenderSSHConfig: %v", err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("expected 2 valid entries, got %d (%+v)", len(res.Entries), res.Entries)
	}
	if len(res.Skipped) != 6 {
		t.Fatalf("expected 6 skipped/rejected entries, got %d (%+v)", len(res.Skipped), res.Skipped)
	}
	if strings.Contains(res.ConfigText, "ProxyCommand") || strings.Contains(res.ConfigText, "LocalCommand") || strings.Contains(res.ConfigText, "evil-") {
		t.Fatalf("unsafe directive leaked into ssh config:\n%s", res.ConfigText)
	}
	for _, want := range []string{
		"Host predator\n",
		"    HostName 100.119.227.117\n",
		"    User acer\n",
		`    IdentityAgent "/Users/test/.pebble/vault-ssh.sock"`,
		`    IdentityFile "/Users/test/.ssh/pebble-vault-keys/predator.pub"`,
		"    IdentitiesOnly yes\n",
		"Host bwg\n",
		"    Port 52022\n",
	} {
		if !strings.Contains(res.ConfigText, want) {
			t.Fatalf("expected %q in rendered config:\n%s", want, res.ConfigText)
		}
	}
}

func TestSyncSSHConfigFile_PreservesExistingAndPermissions(t *testing.T) {
	tmp := t.TempDir()
	sshDir := filepath.Join(tmp, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mainCfg := filepath.Join(sshDir, "config")
	existingContent := "Host mac-mini\n    HostName 192.168.31.86\n    User zippy\n"
	if err := os.WriteFile(mainCfg, []byte(existingContent), 0o600); err != nil {
		t.Fatal(err)
	}

	_, validPub, _, _, err := GenerateEd25519SSHKey("acer@predator")
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(sshDir, "config.d", "pebble-vault.conf")
	pubDir := filepath.Join(sshDir, "pebble-vault-keys")
	sockPath := filepath.Join(tmp, ".pebble", "vault-ssh.sock")

	items := []ItemSummary{{
		ID:           "vlt_pred",
		Kind:         KindSSHKey,
		Title:        "SSH: predator",
		SSHHost:      "100.119.227.117",
		Username:     "acer",
		SSHPort:      22,
		SSHPublicKey: validPub,
	}}

	res, err := SyncSSHConfigFile(items, SSHConfigSyncOptions{
		OutPath:       outPath,
		MainSSHConfig: mainCfg,
		AgentSockPath: sockPath,
		PubKeyDir:     pubDir,
	})
	if err != nil {
		t.Fatalf("SyncSSHConfigFile: %v", err)
	}
	if !res.OK || !res.IncludeAdded || res.EntryCount != 1 {
		t.Fatalf("unexpected sync result: %+v", res)
	}

	// Verify 0600 permissions on generated config and pubkey.
	st, err := os.Stat(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 on %s, got %o", outPath, perm)
	}
	pubFile := filepath.Join(pubDir, "predator.pub")
	if _, err := os.Stat(pubFile); err != nil {
		t.Fatalf("expected pubkey file %s: %v", pubFile, err)
	}

	// Verify main ~/.ssh/config kept existing entry AND added unconditional Match all + Include.
	mainRaw, err := os.ReadFile(mainCfg)
	if err != nil {
		t.Fatal(err)
	}
	mainText := string(mainRaw)
	if !strings.Contains(mainText, existingContent) {
		t.Fatalf("existing ssh config content lost:\n%s", mainText)
	}
	if !strings.Contains(mainText, "Match all\nInclude \""+outPath+"\"") {
		t.Fatalf("expected unconditional Match all Include block:\n%s", mainText)
	}

	// Idempotent re-sync must not duplicate Include block.
	res2, err := SyncSSHConfigFile(items, SSHConfigSyncOptions{
		OutPath:       outPath,
		MainSSHConfig: mainCfg,
		AgentSockPath: sockPath,
		PubKeyDir:     pubDir,
	})
	if err != nil {
		t.Fatalf("second SyncSSHConfigFile: %v", err)
	}
	if res2.IncludeAdded {
		t.Fatalf("expected idempotent second sync to report IncludeAdded=false")
	}
}

func TestFormatEnvExport_SecurityAndShellEscaping(t *testing.T) {
	// Blocked dangerous env vars must fail.
	for _, bad := range []string{"LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "PATH", "BASH_ENV", "1INVALID", "FOO;id", "FOO BAR"} {
		if err := ValidateEnvVarName(bad); err == nil {
			t.Fatalf("expected ValidateEnvVarName(%q) to fail", bad)
		}
	}

	// NUL byte value must fail.
	if _, err := FormatEnvExport(map[string]string{"API_KEY": "abc\x00def"}, "zsh"); err == nil {
		t.Fatal("expected NUL byte in env value to fail")
	}

	vars := map[string]string{
		"OPENAI_API_KEY": "sk-'$(id)`uname`$HOME",
		"MULTI_LINE":     "line1\nline2",
	}

	posix, err := FormatEnvExport(vars, "zsh")
	if err != nil {
		t.Fatalf("FormatEnvExport zsh: %v", err)
	}
	if !strings.Contains(posix, `export OPENAI_API_KEY='sk-'\''$(id)`+"`uname`"+`$HOME'`) {
		t.Fatalf("unexpected POSIX quoting:\n%s", posix)
	}

	fish, err := FormatEnvExport(vars, "fish")
	if err != nil {
		t.Fatalf("FormatEnvExport fish: %v", err)
	}
	if !strings.Contains(fish, `set -gx OPENAI_API_KEY 'sk-\'$(id)`) {
		t.Fatalf("unexpected fish quoting:\n%s", fish)
	}

	pwsh, err := FormatEnvExport(vars, "powershell")
	if err != nil {
		t.Fatalf("FormatEnvExport powershell: %v", err)
	}
	if !strings.Contains(pwsh, `$env:OPENAI_API_KEY = 'sk-''$(id)`) {
		t.Fatalf("unexpected powershell quoting:\n%s", pwsh)
	}

	unsetOut, err := FormatEnvUnset([]string{"OPENAI_API_KEY", "MULTI_LINE"}, "zsh")
	if err != nil {
		t.Fatalf("FormatEnvUnset: %v", err)
	}
	if unsetOut != "unset MULTI_LINE\nunset OPENAI_API_KEY\n" {
		t.Fatalf("unexpected unset output: %q", unsetOut)
	}
}
