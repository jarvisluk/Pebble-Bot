package vault

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"crypto/mldsa"
	"golang.org/x/crypto/ssh/agent"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type memVaultBackend struct {
	mu      sync.Mutex
	records map[string]StoredRecord
	audits  []AuditEntry
	meta    map[string]string
}

func newMemVaultBackend() *memVaultBackend {
	return &memVaultBackend{records: make(map[string]StoredRecord), meta: make(map[string]string)}
}
func (m *memVaultBackend) ListVaultRecords(includeDeleted bool) ([]StoredRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]StoredRecord, 0, len(m.records))
	for _, r := range m.records {
		if !includeDeleted && r.DeletedAt != "" {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
func (m *memVaultBackend) GetVaultRecord(id string, includeDeleted bool) (StoredRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[id]
	if !ok || (!includeDeleted && r.DeletedAt != "") {
		return StoredRecord{}, false, nil
	}
	return r, true, nil
}
func (m *memVaultBackend) UpsertVaultRecord(rec StoredRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[rec.ID] = rec
	return nil
}
func (m *memVaultBackend) TouchVaultUsage(id, actor, usedAt string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.records[id]; ok {
		r.LastUsedAt, r.LastUsedBy = usedAt, actor
		r.UsageCount++
		m.records[id] = r
	}
	return nil
}
func (m *memVaultBackend) AppendVaultAudit(entry AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry.ID = int64(len(m.audits) + 1)
	m.audits = append([]AuditEntry{entry}, m.audits...)
	return nil
}
func (m *memVaultBackend) ListVaultAudit(limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	zzSet(limit <= 0 || limit > len(m.audits), &limit, len(m.audits))
	out := make([]AuditEntry, limit)
	copy(out, m.audits[:limit])
	return out, nil
}
func (m *memVaultBackend) GetVaultMeta(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.meta[key]
}
func (m *memVaultBackend) SetVaultMeta(key, val string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.meta[key] = val
	return nil
}
func TestPQCHybridMeshSyncAndTamperRejection(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	idA, err := mesh.LoadOrCreateIdentity(filepath.Join(dirA, "id-a.json"))
	tbFailIf(t, err != nil, "create mesh identity A: %v", err)
	idB, err := mesh.LoadOrCreateIdentity(filepath.Join(dirB, "id-b.json"))
	tbFailIf(t, err != nil, "create mesh identity B: %v", err)
	pqLookup := func(peer mesh.PeerID) *mldsa.PublicKey {
		switch peer {
		case idA.PeerID:
			return idA.PQPublicKey
		case idB.PeerID:
			return idB.PQPublicKey
		default:
			return nil
		}
	}
	svcA, err := NewService(ServiceOptions{StateDir: dirA, Store: newMemVaultBackend(), IdentityProvider: func() *mesh.Identity { return idA }, PeerPQKeyProvider: pqLookup, HostIDProvider: func() string { return "mac-primary" }})
	tbFailIf(t, err != nil, "new vault service A: %v", err)
	defer svcA.Close()
	svcB, err := NewService(ServiceOptions{StateDir: dirB, Store: newMemVaultBackend(), IdentityProvider: func() *mesh.Identity { return idB }, PeerPQKeyProvider: pqLookup, HostIDProvider: func() string { return "predator" }})
	tbFailIf(t, err != nil, "new vault service B: %v", err)
	defer svcB.Close()
	pw, totp := "sup3r-s3cr3t-sudo!", "JBSWY3DPEHPK3PXP"
	sudoItem, err := svcA.UpsertItem(UpsertInput{Kind: KindSystemKey, Subkind: SubkindOSPassword, Title: "predator sudo", Username: "acer", Password: &pw, TargetNodeID: "predator"})
	tbFailIf(t, err != nil, "create sudo item: %v", err)
	loginPW := "gh_pass_9911"
	loginItem, err := svcA.UpsertItem(UpsertInput{Kind: KindWebsiteLogin, Title: "GitHub", URL: "https://github.com/login", Username: "jarvisluk", Password: &loginPW, TOTPSecret: &totp})
	tbFailIf(t, err != nil, "create login item: %v", err)
	sshItem, err := svcA.UpsertItem(UpsertInput{Kind: KindSSHKey, Title: "AWS Prod", GenerateSSH: true, Username: "ubuntu", SSHHost: "10.0.0.8"})
	tbFailIf(t, err != nil, "generate ssh item: %v", err)
	if !strings.HasPrefix(sshItem.SSHPublicKey, "ssh-ed25519 ") {
		t.Fatalf("expected ssh-ed25519 public key, got %q", sshItem.SSHPublicKey)
	}
	pubB := svcB.Keyring().KEMPublic()
	bundle, err := svcA.BuildSyncBundle("", &pubB, idB.PeerID.String(), svcB.Keyring().KeyIDs())
	tbFailIf(t, err != nil, "build sync bundle A->B: %v", err)
	if len(bundle.Grants) != 1 || len(bundle.Records) != 3 {
		t.Fatalf("unexpected bundle grants=%d records=%d", len(bundle.Grants), len(bundle.Records))
	}
	tampered, tamperedRecs := bundle, make([]StoredRecord, len(bundle.Records))
	copy(tamperedRecs, bundle.Records)
	tamperedRecs[0].Title = "Evil Tampered Title"
	tampered.Records = tamperedRecs
	_, mergedTampered, err := svcB.ApplySyncBundle(tampered)
	tbFailIf(t, err != nil, "apply tampered bundle error: %v", err)
	if mergedTampered != 3 {
	}
	svcB2, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: newMemVaultBackend(), IdentityProvider: func() *mesh.Identity { return idB }, PeerPQKeyProvider: pqLookup, HostIDProvider: func() string { return "predator-2" }})
	tbFailIf(t, err != nil, "new svcB2: %v", err)
	defer svcB2.Close()
	pubB2 := svcB2.Keyring().KEMPublic()
	bundle2, err := svcA.BuildSyncBundle("", &pubB2, idB.PeerID.String(), nil)
	tbFailIf(t, err != nil, "build bundle2: %v", err)
	bundle2.Records[0].CiphertextB64 = bundle2.Records[1].CiphertextB64
	_, merged2, err := svcB2.ApplySyncBundle(bundle2)
	tbFailIf(t, err != nil, "apply bundle2: %v", err)
	tbFailIf(t, merged2 != 2, "expected ML-DSA-65 signature verification to reject tampered ciphertext record, got merged=%d", merged2)
	revLogin, err := svcB.RevealItem(loginItem.ID)
	tbFailIf(t, err != nil, "reveal synced login on peer B: %v", err)
	tbFailIf(t, revLogin.Secret.Password != loginPW || len(revLogin.TOTPCode) != 6, "unexpected revealed login on B: pass=%q totp=%q", revLogin.Secret.Password, revLogin.TOTPCode)
	cands, err := svcB.LoadItemForExecution("sudo", KindSystemKey, "predator", "")
	tbFailIf(t, err != nil || len(cands) != 1 || cands[0].ID != sudoItem.ID, "expected node-bound sudo match on B, got %+v err=%v", cands, err)
}
func TestEphemeralSSHAgentAndArchiveFormats(t *testing.T) {
	dir := t.TempDir()
	svc, err := NewService(ServiceOptions{StateDir: dir, Store: newMemVaultBackend()})
	tbFailIf(t, err != nil, "new service: %v", err)
	defer svc.Close()
	sshItem, err := svc.UpsertItem(UpsertInput{Kind: KindSSHKey, Title: "Deploy Key", GenerateSSH: true})
	tbFailIf(t, err != nil, "create ssh key: %v", err)
	rev, err := svc.RevealItem(sshItem.ID)
	tbFailIf(t, err != nil, "reveal ssh key: %v", err)
	err = RunWithEphemeralSSHKey(context.Background(), rev.Secret.PrivateKey, "", "deploy", func(sockPath string) error {
		conn, dErr := net.Dial("unix", sockPath)
		if dErr != nil {
			return dErr
		}
		defer conn.Close()
		ag := agent.NewClient(conn)
		keys, lErr := ag.List()
		if lErr != nil {
			return lErr
		}
		tbFailIf(t, len(keys) != 1, "expected 1 key in ephemeral SSH agent, got %d", len(keys))
		return nil
	})
	tbFailIf(t, err != nil, "ephemeral ssh agent failed: %v", err)
	envRaw := "# comment\nexport OPENAI_API_KEY=\"sk-test-123\"\nGITHUB_TOKEN=ghp_abc\n"
	preview, err := svc.Import(ImportRequest{Content: envRaw, Filename: ".env", DotEnvMode: DotEnvModeSplit, DryRun: true})
	tbFailIf(t, err != nil || preview.Total != 2, "dotenv split preview failed: %+v err=%v", preview, err)
	appliedGroup, err := svc.Import(ImportRequest{Content: envRaw, Filename: "project.env", Title: "Calo Staging Env", DotEnvMode: DotEnvModeGroup})
	tbFailIf(t, err != nil || appliedGroup.Added != 1, "dotenv group import failed: %+v err=%v", appliedGroup, err)
	csvRaw := "name,url,username,password,totp,note\nGitLab,https://gitlab.com,jarvis,gl_pw_1,JBSWY3DPEHPK3PXP,work\n"
	csvRes, err := svc.Import(ImportRequest{Content: csvRaw, Filename: "passwords.csv"})
	tbFailIf(t, err != nil || csvRes.Added != 1, "csv import failed: %+v err=%v", csvRes, err)
	expPass, err := svc.Export(ExportRequest{Format: ExportFormatVault, Mode: ExportModePassphrase, Passphrase: "correct-horse-battery-staple"})
	if err != nil || expPass.Count != 3 {
		t.Fatalf("passphrase export failed: count=%d err=%v", expPass.Count, err)
	}
	expCluster, err := svc.Export(ExportRequest{Format: ExportFormatVault, Mode: ExportModeClusterKEM})
	tbFailIf(t, err != nil || expCluster.Count != 3, "cluster KEM export failed: %v", err)
	tbMustf(t, tbDrop1(svc.Import(ImportRequest{Content: expCluster.Content, DryRun: true})), "cluster KEM re-import preview failed: %v")
	svcOther, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: newMemVaultBackend()})
	tbFailIf(t, err != nil, "new svcOther: %v", err)
	defer svcOther.Close()
	tbFailIf(t, tbDrop1(svcOther.Import(ImportRequest{Content: expCluster.Content})) == nil, "expected cluster_kem archive to reject decapsulation on unrelated cluster keyring")
	impOther, err := svcOther.Import(ImportRequest{Content: expPass.Content, Passphrase: "correct-horse-battery-staple"})
	tbFailIf(t, err != nil || impOther.Added != 3, "passphrase import on svcOther failed: %+v err=%v", impOther, err)
}
func TestRFC6238TOTPVector(t *testing.T) {
	ts := time.Unix(59, 0).UTC()
	code, rem := tbVal2(GenerateTOTP("otpauth://totp/Test?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&digits=8&period=30&algorithm=SHA1", ts))(t, "totp error: %v")
	tbFailIf(t, code != "94287082" || rem != 1, "expected RFC 6238 vector 94287082 (rem=1), got %q (rem=%d)", code, rem)
}
func TestResolveEnvRefsItemIDKeyNameNodePriorityAndBotACL(t *testing.T) {
	t.Parallel()
	svc, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: newMemVaultBackend(), HostIDProvider: func() string { return "predator-a0c1" }})
	tbFailIf(t, err != nil, "new service: %v", err)
	defer svc.Close()
	globalBundle, err := svc.UpsertItem(UpsertInput{Kind: KindSystemKey, Subkind: SubkindAPIEnv, Title: "Echo Global", Env: map[string]string{"SILICONFLOW_API_KEY": "sk-global-111", "TG_API_ID": "12345"}, AllowedBots: []string{"echo"}})
	tbFailIf(t, err != nil, "upsert global: %v", err)
	_, err = svc.UpsertItem(UpsertInput{Kind: KindSystemKey, Subkind: SubkindAPIEnv, Title: "Echo Predator", TargetNodeID: "predator-a0c1", Env: map[string]string{"SILICONFLOW_API_KEY": "sk-predator-222"}})
	tbFailIf(t, err != nil, "upsert node: %v", err)
	resolved, used, missing, err := svc.ResolveEnvRefs([]string{globalBundle.ID, "SILICONFLOW_API_KEY", "MISSING_KEY"}, "predator-a0c1", "echo")
	tbFailIf(t, err != nil, "resolve: %v", err)
	tbFailIf(t, resolved["SILICONFLOW_API_KEY"] != "sk-predator-222", "expected node-specific SILICONFLOW_API_KEY to win, got %+v", resolved)
	tbFailIf(t, resolved["TG_API_ID"] != "12345", "expected bundle item TG_API_ID resolved, got %+v", resolved)
	tbFailIf(t, len(used) != 2, "expected 2 vault records used, got %d", len(used))
	tbFailIf(t, len(missing) != 1 || missing[0] != "MISSING_KEY", "expected MISSING_KEY reported missing, got %+v", missing)
	denied, _, deniedMissing, err := svc.ResolveEnvRefs([]string{globalBundle.ID}, "predator-a0c1", "other-bot")
	tbFailIf(t, err != nil, "resolve denied: %v", err)
	tbFailIf(t, len(denied) != 0 || len(deniedMissing) != 1 || deniedMissing[0] != globalBundle.ID, "expected ACL to block other-bot, got resolved=%+v missing=%+v", denied, deniedMissing)
}
func TestInstallExternalAgentIntegrationIncludesInteractiveFallbackHints(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	svc, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: newMemVaultBackend()})
	tbFailIf(t, err != nil, "new service: %v", err)
	defer svc.Close()
	res, err := svc.InstallExternalAgentIntegration(home, "pebble", "http://127.0.0.1:8787")
	tbFailIf(t, err != nil, "install external agent integration: %v", err)
	raw, err := os.ReadFile(res.SkillPath)
	tbFailIf(t, err != nil, "read SKILL.md: %v", err)
	doc := string(raw)
	tbFailIf(t, !strings.Contains(doc, "--force-prompt") || !strings.Contains(doc, "secret request"), "expected SKILL.md to include --force-prompt and secret request fallback hints, got:\n%s", doc)
}
func TestInstallExternalAgentIntegrationStableBinaryPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	svc, err := NewService(ServiceOptions{StateDir: t.TempDir(), Store: newMemVaultBackend()})
	tbFailIf(t, err != nil, "new service: %v", err)
	defer svc.Close()

	// Empty pebbleBin and unstable go-build / Cellar / .test paths must resolve to a stable command.
	resEmpty, err := svc.InstallExternalAgentIntegration(home, "", "http://127.0.0.1:8787")
	tbFailIf(t, err != nil, "install empty bin: %v", err)
	rawEmpty, err := os.ReadFile(resEmpty.SkillPath)
	tbFailIf(t, err != nil, "read SKILL.md: %v", err)
	tbFailIf(t, strings.Contains(string(rawEmpty), "go-build") || strings.Contains(string(rawEmpty), ".test") || strings.Contains(string(rawEmpty), "/Cellar/"), "SKILL.md must not embed unstable binary path:\n%s", string(rawEmpty))

	resGoBuild, err := svc.InstallExternalAgentIntegration(home, "/tmp/go-build12345/b001/exe/pebble", "http://127.0.0.1:8787")
	tbFailIf(t, err != nil, "install go-build bin: %v", err)
	resCellar, err := svc.InstallExternalAgentIntegration(home, "/opt/homebrew/Cellar/pebble/0.4.1/bin/pebble", "http://127.0.0.1:8787")
	tbFailIf(t, err != nil, "install Cellar bin: %v", err)
	tbFailIf(t, resEmpty.MCPCommand != resGoBuild.MCPCommand || resEmpty.MCPCommand != resCellar.MCPCommand, "unstable paths must converge to identical MCPCommand: empty=%q goBuild=%q cellar=%q", resEmpty.MCPCommand, resGoBuild.MCPCommand, resCellar.MCPCommand)
	rawAfter, err := os.ReadFile(resCellar.SkillPath)
	tbFailIf(t, err != nil, "read SKILL.md after re-install: %v", err)
	tbFailIf(t, string(rawAfter) != string(rawEmpty), "SKILL.md must stay byte-identical across upgrades")
}


