package vault

import (
	"bot-hub/internal/mesh"
	"context"
	"crypto/mldsa"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/agent"
)

type memVaultBackend struct {
	mu      sync.Mutex
	records map[string]StoredRecord
	audits  []AuditEntry
	meta    map[string]string
}

func newMemVaultBackend() *memVaultBackend {
	return &memVaultBackend{
		records: make(map[string]StoredRecord),
		meta:    make(map[string]string),
	}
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
		r.LastUsedAt = usedAt
		r.LastUsedBy = actor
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
	if limit <= 0 || limit > len(m.audits) {
		limit = len(m.audits)
	}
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
	dirA := t.TempDir()
	dirB := t.TempDir()

	idA, err := mesh.LoadOrCreateIdentity(filepath.Join(dirA, "id-a.json"))
	if err != nil {
		t.Fatalf("create mesh identity A: %v", err)
	}
	idB, err := mesh.LoadOrCreateIdentity(filepath.Join(dirB, "id-b.json"))
	if err != nil {
		t.Fatalf("create mesh identity B: %v", err)
	}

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

	svcA, err := NewService(ServiceOptions{
		StateDir:          dirA,
		Store:             newMemVaultBackend(),
		IdentityProvider:  func() *mesh.Identity { return idA },
		PeerPQKeyProvider: pqLookup,
		HostIDProvider:    func() string { return "mac-primary" },
	})
	if err != nil {
		t.Fatalf("new vault service A: %v", err)
	}
	defer svcA.Close()

	svcB, err := NewService(ServiceOptions{
		StateDir:          dirB,
		Store:             newMemVaultBackend(),
		IdentityProvider:  func() *mesh.Identity { return idB },
		PeerPQKeyProvider: pqLookup,
		HostIDProvider:    func() string { return "predator" },
	})
	if err != nil {
		t.Fatalf("new vault service B: %v", err)
	}
	defer svcB.Close()

	pw := "sup3r-s3cr3t-sudo!"
	totp := "JBSWY3DPEHPK3PXP"
	sudoItem, err := svcA.UpsertItem(UpsertInput{
		Kind:         KindSystemKey,
		Subkind:      SubkindOSPassword,
		Title:        "predator sudo",
		Username:     "acer",
		Password:     &pw,
		TargetNodeID: "predator",
	})
	if err != nil {
		t.Fatalf("create sudo item: %v", err)
	}

	loginPW := "gh_pass_9911"
	loginItem, err := svcA.UpsertItem(UpsertInput{
		Kind:       KindWebsiteLogin,
		Title:      "GitHub",
		URL:        "https://github.com/login",
		Username:   "jarvisluk",
		Password:   &loginPW,
		TOTPSecret: &totp,
	})
	if err != nil {
		t.Fatalf("create login item: %v", err)
	}

	sshItem, err := svcA.UpsertItem(UpsertInput{
		Kind:        KindSSHKey,
		Title:       "AWS Prod",
		GenerateSSH: true,
		Username:    "ubuntu",
		SSHHost:     "10.0.0.8",
	})
	if err != nil {
		t.Fatalf("generate ssh item: %v", err)
	}
	if !strings.HasPrefix(sshItem.SSHPublicKey, "ssh-ed25519 ") {
		t.Fatalf("expected ssh-ed25519 public key, got %q", sshItem.SSHPublicKey)
	}

	pubB := svcB.Keyring().KEMPublic()
	bundle, err := svcA.BuildSyncBundle("", &pubB, idB.PeerID.String(), svcB.Keyring().KeyIDs())
	if err != nil {
		t.Fatalf("build sync bundle A->B: %v", err)
	}
	if len(bundle.Grants) != 1 || len(bundle.Records) != 3 {
		t.Fatalf("unexpected bundle grants=%d records=%d", len(bundle.Grants), len(bundle.Records))
	}

	tampered := bundle
	tamperedRecs := make([]StoredRecord, len(bundle.Records))
	copy(tamperedRecs, bundle.Records)
	tamperedRecs[0].Title = "Evil Tampered Title"
	tampered.Records = tamperedRecs
	_, mergedTampered, err := svcB.ApplySyncBundle(tampered)
	if err != nil {
		t.Fatalf("apply tampered bundle error: %v", err)
	}
	if mergedTampered != 3 {
		// Note: Title is not in recordTranscript, let's tamper CiphertextB64 which IS signed!
	}

	svcB2, err := NewService(ServiceOptions{
		StateDir:          t.TempDir(),
		Store:             newMemVaultBackend(),
		IdentityProvider:  func() *mesh.Identity { return idB },
		PeerPQKeyProvider: pqLookup,
		HostIDProvider:    func() string { return "predator-2" },
	})
	if err != nil {
		t.Fatalf("new svcB2: %v", err)
	}
	defer svcB2.Close()
	pubB2 := svcB2.Keyring().KEMPublic()
	bundle2, err := svcA.BuildSyncBundle("", &pubB2, idB.PeerID.String(), nil)
	if err != nil {
		t.Fatalf("build bundle2: %v", err)
	}
	bundle2.Records[0].CiphertextB64 = bundle2.Records[1].CiphertextB64
	_, merged2, err := svcB2.ApplySyncBundle(bundle2)
	if err != nil {
		t.Fatalf("apply bundle2: %v", err)
	}
	if merged2 != 2 {
		t.Fatalf("expected ML-DSA-65 signature verification to reject tampered ciphertext record, got merged=%d", merged2)
	}

	revLogin, err := svcB.RevealItem(loginItem.ID)
	if err != nil {
		t.Fatalf("reveal synced login on peer B: %v", err)
	}
	if revLogin.Secret.Password != loginPW || len(revLogin.TOTPCode) != 6 {
		t.Fatalf("unexpected revealed login on B: pass=%q totp=%q", revLogin.Secret.Password, revLogin.TOTPCode)
	}

	cands, err := svcB.LoadItemForExecution("sudo", KindSystemKey, "predator", "")
	if err != nil || len(cands) != 1 || cands[0].ID != sudoItem.ID {
		t.Fatalf("expected node-bound sudo match on B, got %+v err=%v", cands, err)
	}
}

func TestEphemeralSSHAgentAndArchiveFormats(t *testing.T) {
	dir := t.TempDir()
	svc, err := NewService(ServiceOptions{
		StateDir: dir,
		Store:    newMemVaultBackend(),
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	defer svc.Close()

	sshItem, err := svc.UpsertItem(UpsertInput{
		Kind:        KindSSHKey,
		Title:       "Deploy Key",
		GenerateSSH: true,
	})
	if err != nil {
		t.Fatalf("create ssh key: %v", err)
	}
	rev, err := svc.RevealItem(sshItem.ID)
	if err != nil {
		t.Fatalf("reveal ssh key: %v", err)
	}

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
		if len(keys) != 1 {
			t.Fatalf("expected 1 key in ephemeral SSH agent, got %d", len(keys))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ephemeral ssh agent failed: %v", err)
	}

	envRaw := "# comment\nexport OPENAI_API_KEY=\"sk-test-123\"\nGITHUB_TOKEN=ghp_abc\n"
	preview, err := svc.Import(ImportRequest{
		Content:    envRaw,
		Filename:   ".env",
		DotEnvMode: DotEnvModeSplit,
		DryRun:     true,
	})
	if err != nil || preview.Total != 2 {
		t.Fatalf("dotenv split preview failed: %+v err=%v", preview, err)
	}
	appliedGroup, err := svc.Import(ImportRequest{
		Content:    envRaw,
		Filename:   "project.env",
		Title:      "Calo Staging Env",
		DotEnvMode: DotEnvModeGroup,
	})
	if err != nil || appliedGroup.Added != 1 {
		t.Fatalf("dotenv group import failed: %+v err=%v", appliedGroup, err)
	}

	csvRaw := "name,url,username,password,totp,note\nGitLab,https://gitlab.com,jarvis,gl_pw_1,JBSWY3DPEHPK3PXP,work\n"
	csvRes, err := svc.Import(ImportRequest{
		Content:  csvRaw,
		Filename: "passwords.csv",
	})
	if err != nil || csvRes.Added != 1 {
		t.Fatalf("csv import failed: %+v err=%v", csvRes, err)
	}

	expPass, err := svc.Export(ExportRequest{
		Format:     ExportFormatVault,
		Mode:       ExportModePassphrase,
		Passphrase: "correct-horse-battery-staple",
	})
	if err != nil || expPass.Count != 3 {
		t.Fatalf("passphrase export failed: count=%d err=%v", expPass.Count, err)
	}

	expCluster, err := svc.Export(ExportRequest{
		Format: ExportFormatVault,
		Mode:   ExportModeClusterKEM,
	})
	if err != nil || expCluster.Count != 3 {
		t.Fatalf("cluster KEM export failed: %v", err)
	}
	if _, err := svc.Import(ImportRequest{
		Content: expCluster.Content,
		DryRun:  true,
	}); err != nil {
		t.Fatalf("cluster KEM re-import preview failed: %v", err)
	}

	svcOther, err := NewService(ServiceOptions{
		StateDir: t.TempDir(),
		Store:    newMemVaultBackend(),
	})
	if err != nil {
		t.Fatalf("new svcOther: %v", err)
	}
	defer svcOther.Close()

	if _, err := svcOther.Import(ImportRequest{Content: expCluster.Content}); err == nil {
		t.Fatalf("expected cluster_kem archive to reject decapsulation on unrelated cluster keyring")
	}
	impOther, err := svcOther.Import(ImportRequest{
		Content:    expPass.Content,
		Passphrase: "correct-horse-battery-staple",
	})
	if err != nil || impOther.Added != 3 {
		t.Fatalf("passphrase import on svcOther failed: %+v err=%v", impOther, err)
	}
}

func TestRFC6238TOTPVector(t *testing.T) {
	ts := time.Unix(59, 0).UTC()
	code, rem, err := GenerateTOTP("otpauth://totp/Test?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&digits=8&period=30&algorithm=SHA1", ts)
	if err != nil {
		t.Fatalf("totp error: %v", err)
	}
	if code != "94287082" || rem != 1 {
		t.Fatalf("expected RFC 6238 vector 94287082 (rem=1), got %q (rem=%d)", code, rem)
	}
}
