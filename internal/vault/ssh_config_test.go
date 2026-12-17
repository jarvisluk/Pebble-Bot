package vault

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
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

func TestHardening_ExpandedBlockedEnvKeysAndPowerShellUnicode(t *testing.T) {
	for _, bad := range []string{
		"GIT_SSH_COMMAND", "GIT_EXEC_PATH", "SSH_AUTH_SOCK", "SSH_ASKPASS",
		"PYTHONPATH", "NODE_EXTRA_CA_CERTS", "JAVA_TOOL_OPTIONS",
		"SSL_CERT_FILE", "OPENSSL_CONF", "GCONV_PATH", "HOME", "TMPDIR",
		"BASH_FUNC_myfunc%%", "BASH_FUNC_evil",
	} {
		if err := ValidateEnvVarName(bad); err == nil {
			t.Fatalf("expected ValidateEnvVarName(%q) to fail", bad)
		}
		if !isDangerousEnvKey(bad) {
			t.Fatalf("expected isDangerousEnvKey(%q) to be true", bad)
		}
	}

	// PowerShell smart quotes (U+2018..U+201B) and newlines must be Base64-encoded.
	pwsh, err := FormatEnvExport(map[string]string{
		"SMART_QUOTE": "a\u2019;whoami;\u2018b",
		"NEWLINE_VAL": "line1\nwhoami",
	}, "powershell")
	if err != nil {
		t.Fatalf("FormatEnvExport powershell: %v", err)
	}
	if strings.Contains(pwsh, "whoami") {
		t.Fatalf("expected PowerShell smart-quote/newline values to be Base64-encoded, got:\n%s", pwsh)
	}
	if !strings.Contains(pwsh, "FromBase64String") {
		t.Fatalf("expected FromBase64String encoding in PowerShell output, got:\n%s", pwsh)
	}
}

func TestHardening_ValidateSSHPathAndSymlinkRejection(t *testing.T) {
	for _, bad := range []string{
		"/tmp/foo*.sock",
		"/tmp/foo?.sock",
		"/tmp/foo[0].sock",
		"/tmp/foo\x01bar",
		"/tmp/foo\\bar",
	} {
		if err := ValidateSSHPath(bad); err == nil {
			t.Fatalf("expected ValidateSSHPath(%q) to fail", bad)
		}
	}

	tmp := t.TempDir()
	target := filepath.Join(tmp, "victim.txt")
	if err := os.WriteFile(target, []byte("do-not-overwrite"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkOut := filepath.Join(tmp, "pebble-vault.conf")
	if err := os.Symlink(target, linkOut); err != nil {
		t.Fatal(err)
	}
	_, validPub, _, _, err := GenerateEd25519SSHKey("test@pebble")
	if err != nil {
		t.Fatal(err)
	}
	_, err = SyncSSHConfigFile([]ItemSummary{{
		ID:           "vlt_1",
		Kind:         KindSSHKey,
		Title:        "SSH: host1",
		SSHHost:      "10.0.0.1",
		Username:     "root",
		SSHPublicKey: validPub,
	}}, SSHConfigSyncOptions{
		OutPath:       linkOut,
		MainSSHConfig: filepath.Join(tmp, "config"),
		AgentSockPath: filepath.Join(tmp, "vault-ssh.sock"),
		PubKeyDir:     filepath.Join(tmp, "pubkeys"),
		NoInclude:     true,
	})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink target to be rejected, got err=%v", err)
	}
	raw, _ := os.ReadFile(target)
	if string(raw) != "do-not-overwrite" {
		t.Fatalf("symlink target was modified: %q", string(raw))
	}
}

func TestHardening_ReadOnlyAuditedSSHAgent(t *testing.T) {
	tmp, err := os.MkdirTemp("/tmp", "pbl-ro-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	sockPath := filepath.Join(tmp, "v.sock")
	var signedCount atomic.Int32
	var lastFP string

	ag, err := StartReadOnlySSHAgent(sockPath, func(fp string) {
		lastFP = fp
		signedCount.Add(1)
	})
	if err != nil {
		t.Fatalf("StartReadOnlySSHAgent: %v", err)
	}
	defer ag.Close()

	st, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 socket perm, got %o", perm)
	}

	privPEM, _, _, _, err := GenerateEd25519SSHKey("ro-test@pebble")
	if err != nil {
		t.Fatal(err)
	}
	if err := ag.AddPrivateKey(privPEM, "", "ro-test", 0); err != nil {
		t.Fatalf("AddPrivateKey: %v", err)
	}

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial socket: %v", err)
	}
	defer conn.Close()
	client := agent.NewClient(conn)

	// Mutating RPCs must be rejected over the socket.
	_, rawPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Add(agent.AddedKey{PrivateKey: rawPriv, Comment: "injected"}); err == nil {
		t.Fatal("expected client.Add to be rejected by read-only agent")
	}
	if err := client.RemoveAll(); err == nil {
		t.Fatal("expected client.RemoveAll to be rejected by read-only agent")
	}
	if err := client.Lock([]byte("pw")); err == nil {
		t.Fatal("expected client.Lock to be rejected by read-only agent")
	}

	// List & Sign must work and invoke the audit callback.
	keys, err := client.List()
	if err != nil {
		t.Fatalf("client.List: %v", err)
	}
	if len(keys) != 1 {
		t.Fatalf("expected 1 key in agent, got %d", len(keys))
	}
	pubKey, err := ssh.ParsePublicKey(keys[0].Marshal())
	if err != nil {
		t.Fatal(err)
	}
	sig, err := client.Sign(pubKey, []byte("challenge-payload"))
	if err != nil {
		t.Fatalf("client.Sign: %v", err)
	}
	if err := pubKey.Verify([]byte("challenge-payload"), sig); err != nil {
		t.Fatalf("signature verify failed: %v", err)
	}
	if signedCount.Load() != 1 || lastFP != ssh.FingerprintSHA256(pubKey) {
		t.Fatalf("expected audit callback with fp=%s, got count=%d fp=%s", ssh.FingerprintSHA256(pubKey), signedCount.Load(), lastFP)
	}
}

func TestHardening_PQCSignatureV3CoversSSHMetadataAndRejectsStripping(t *testing.T) {
	id, err := mesh.LoadOrCreateIdentity(filepath.Join(t.TempDir(), "id.json"))
	if err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}
	rec := StoredRecord{
		ID:           "vlt_ssh_1",
		Kind:         KindSSHKey,
		Title:        "SSH: prod",
		SSHHost:      "10.0.0.10",
		SSHPort:      22,
		Username:     "deploy",
		SSHPublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKey test@pebble",
		Tags:         []string{"prod"},
		OriginPeerID: id.PeerID.String(),
	}
	if err := SignRecordHybrid(&rec, id); err != nil {
		t.Fatalf("SignRecordHybrid: %v", err)
	}
	if err := VerifyRecordHybrid(rec, id.PQPublicKey); err != nil {
		t.Fatalf("VerifyRecordHybrid valid record: %v", err)
	}

	// Tampering with SSHHost must invalidate V3 signature.
	tampered := rec
	tampered.SSHHost = "attacker.example.com"
	if err := VerifyRecordHybrid(tampered, id.PQPublicKey); err == nil {
		t.Fatal("expected tampered SSHHost to fail VerifyRecordHybrid")
	}

	// Tampering with Username must invalidate V3 signature.
	tamperedUser := rec
	tamperedUser.Username = "root"
	if err := VerifyRecordHybrid(tamperedUser, id.PQPublicKey); err == nil {
		t.Fatal("expected tampered Username to fail VerifyRecordHybrid")
	}

	// Stripping PQSigJSON on a peer-originated record must fail closed.
	stripped := rec
	stripped.PQSigJSON = ""
	if err := VerifyRecordHybrid(stripped, id.PQPublicKey); err == nil {
		t.Fatal("expected stripped PQSigJSON to fail closed in VerifyRecordHybrid")
	}
}

func TestHardening_PersistentAgentRespectsAutoApproveAndAllowedBots(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "pbl-pa-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sockPath := filepath.Join(dir, "v.sock")
	svc, err := NewService(ServiceOptions{
		StateDir:      dir,
		Store:         newMemVaultBackend(),
		SSHSocketPath: sockPath,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()
	enableSock := true
	if _, err := svc.SetConfig(nil, &enableSock); err != nil {
		t.Fatalf("SetConfig sshAgentSockEnabled: %v", err)
	}

	priv1, _, _, _, _ := GenerateEd25519SSHKey("auto@pebble")
	priv2, _, _, _, _ := GenerateEd25519SSHKey("manual@pebble")
	priv3, _, _, _, _ := GenerateEd25519SSHKey("scoped@pebble")
	tTrue, tFalse := true, false

	if _, err := svc.UpsertItem(UpsertInput{
		Kind: KindSSHKey, Title: "SSH: auto-ok", SSHHost: "10.0.0.1", Username: "u1",
		AutoApprove: &tTrue,
		PrivateKey:  &priv1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertItem(UpsertInput{
		Kind: KindSSHKey, Title: "SSH: needs-approval", SSHHost: "10.0.0.2", Username: "u2",
		AutoApprove: &tFalse,
		PrivateKey:  &priv2,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertItem(UpsertInput{
		Kind: KindSSHKey, Title: "SSH: bot-scoped", SSHHost: "10.0.0.3", Username: "u3",
		AutoApprove: &tTrue, AllowedBots: []string{"bot-only"},
		PrivateKey: &priv3,
	}); err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial persistent agent: %v", err)
	}
	defer conn.Close()
	keys, err := agent.NewClient(conn).List()
	if err != nil {
		t.Fatalf("list keys: %v", err)
	}
	if len(keys) != 1 {
		t.Fatalf("expected only 1 auto-approved unrestricted key in persistent agent, got %d", len(keys))
	}
	if keys[0].Comment != "SSH: auto-ok" {
		t.Fatalf("expected SSH: auto-ok, got %q", keys[0].Comment)
	}
}
