package vault

import (
	"crypto/mldsa"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarvisluk/pebble-kit/mesh"
)

func TestVerifySignedKEMPublicAndAcceptKeyGrantRejectSignatureStripping(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	senderID, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "sender-id.json"))
	if err != nil {
		t.Fatalf("create sender identity: %v", err)
	}
	recipientID, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "recipient-id.json"))
	if err != nil {
		t.Fatalf("create recipient identity: %v", err)
	}
	senderKR, err := LoadOrCreateKeyring(filepath.Join(dir, "sender-kr.json"))
	if err != nil {
		t.Fatalf("create sender keyring: %v", err)
	}
	recipientKR, err := LoadOrCreateKeyring(filepath.Join(dir, "recipient-kr.json"))
	if err != nil {
		t.Fatalf("create recipient keyring: %v", err)
	}

	signedPub, err := senderKR.ExportSignedKEMPublic(senderID)
	if err != nil {
		t.Fatalf("export signed kem public: %v", err)
	}
	if err := VerifySignedKEMPublic(signedPub, senderID.PQPublicKey); err != nil {
		t.Fatalf("expected valid signed kem public to verify: %v", err)
	}

	strippedPub := signedPub
	strippedPub.Signature = nil
	if err := VerifySignedKEMPublic(strippedPub, senderID.PQPublicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for stripped signature, got: %v", err)
	}

	emptyPeerPub := signedPub
	emptyPeerPub.PeerID = ""
	if err := VerifySignedKEMPublic(emptyPeerPub, senderID.PQPublicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for empty peerId, got: %v", err)
	}

	grants, err := senderKR.CreateKeyGrantsForPeer(recipientKR.KEMPublic(), recipientID.PeerID.String(), senderID, nil)
	if err != nil || len(grants) == 0 {
		t.Fatalf("create key grants: len=%d err=%v", len(grants), err)
	}

	strippedGrant := grants[0]
	strippedGrant.Signature = nil
	if _, err := recipientKR.AcceptKeyGrant(strippedGrant, senderID.PQPublicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for stripped grant signature, got: %v", err)
	}

	emptyFromGrant := grants[0]
	emptyFromGrant.FromPeerID = ""
	if _, err := recipientKR.AcceptKeyGrant(emptyFromGrant, senderID.PQPublicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for empty grant fromPeerId, got: %v", err)
	}

	added, err := recipientKR.AcceptKeyGrant(grants[0], senderID.PQPublicKey)
	if err != nil || !added {
		t.Fatalf("expected valid signed grant to succeed, added=%v err=%v", added, err)
	}
}

func TestOpenArchivePlainVerifiesSHA512AndRejectsTampering(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	signer, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "signer-id.json"))
	if err != nil {
		t.Fatalf("create signer identity: %v", err)
	}
	entries := []ArchiveEntry{
		{
			ID:     "item-1",
			Kind:   KindSystemKey,
			Title:  "API Key",
			Secret: SecretPayload{Password: "sk-original-secret"},
		},
	}
	raw, err := BuildArchive(entries, ExportModePlain, "", nil, signer)
	if err != nil {
		t.Fatalf("build plain archive: %v", err)
	}

	payload, err := OpenArchive(raw, "", nil)
	if err != nil || len(payload.Items) != 1 || payload.Items[0].Secret.Password != "sk-original-secret" {
		t.Fatalf("expected valid plain archive to open, payload=%+v err=%v", payload, err)
	}

	var af ArchiveFile
	if err := json.Unmarshal(raw, &af); err != nil {
		t.Fatalf("unmarshal archive: %v", err)
	}
	af.Plain.Items[0].Secret.Password = "sk-tampered-secret"
	tampered, err := json.Marshal(af)
	if err != nil {
		t.Fatalf("marshal tampered archive: %v", err)
	}
	if _, err := OpenArchive(tampered, "", nil); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for tampered plain archive, got: %v", err)
	}

	var afNoHash ArchiveFile
	if err := json.Unmarshal(raw, &afNoHash); err != nil {
		t.Fatalf("unmarshal archive: %v", err)
	}
	afNoHash.PayloadSHA512 = ""
	noHashRaw, err := json.Marshal(afNoHash)
	if err != nil {
		t.Fatalf("marshal no-hash archive: %v", err)
	}
	if _, err := OpenArchive(noHashRaw, "", nil); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for signed plain archive missing payloadSha512, got: %v", err)
	}
}

func TestOpenArchivePlainCrossLanguageHTMLEscapingInterop(t *testing.T) {
	t.Parallel()
	entries := []ArchiveEntry{
		{
			ID:          "vlt_interop01",
			Kind:        KindWebsiteLogin,
			Title:       "Interop <Test> & Demo",
			URL:         "https://example.com?a=1&b=2<tag>",
			Hosts:       []string{"example.com"},
			Username:    "alice&bob",
			AutoApprove: true,
			Secret: SecretPayload{
				Password: "p@ss<1>&2>3",
				Note:     "a&b<c>d",
			},
		},
	}

	// 1. Go-built plain archive (HTML-escaped payloadSha512) opens cleanly.
	goRaw, err := BuildArchive(entries, ExportModePlain, "", nil, nil)
	if err != nil {
		t.Fatalf("build plain archive: %v", err)
	}
	openedGo, err := OpenArchive(goRaw, "", nil)
	if err != nil || len(openedGo.Items) != 1 || openedGo.Items[0].URL != entries[0].URL {
		t.Fatalf("expected Go plain archive to open, payload=%+v err=%v", openedGo, err)
	}

	// 2. Simulate Rust serde_json::to_vec (unescaped <, >, &) payloadSha512 golden vector.
	var af ArchiveFile
	if err := json.Unmarshal(goRaw, &af); err != nil {
		t.Fatalf("unmarshal go archive: %v", err)
	}
	unescapedBytes, err := marshalJSONNoEscapeHTML(*af.Plain)
	if err != nil {
		t.Fatalf("marshal unescaped payload: %v", err)
	}
	if !strings.Contains(string(unescapedBytes), "https://example.com?a=1&b=2<tag>") {
		t.Fatalf("expected unescaped URL in Rust-style JSON bytes, got: %s", string(unescapedBytes))
	}
	rustSum := sha512.Sum512(unescapedBytes)
	rustHash := hex.EncodeToString(rustSum[:])
	if strings.EqualFold(rustHash, af.PayloadSHA512) {
		t.Fatalf("expected Rust unescaped SHA-512 to differ from Go HTML-escaped SHA-512")
	}
	af.PayloadSHA512 = rustHash
	rustStyleRaw, err := marshalJSONNoEscapeHTML(af)
	if err != nil {
		t.Fatalf("marshal rust-style archive: %v", err)
	}
	openedRust, err := OpenArchive(rustStyleRaw, "", nil)
	if err != nil || len(openedRust.Items) != 1 || openedRust.Items[0].Secret.Password != "p@ss<1>&2>3" {
		t.Fatalf("expected Rust-style unescaped plain archive to open in Go, payload=%+v err=%v", openedRust, err)
	}

	// 3. Tampered payload still fails SHA-512 verification.
	af.Plain.Items[0].URL = "https://evil.com?a=1&b=2<tag>"
	tamperedRaw, err := marshalJSONNoEscapeHTML(af)
	if err != nil {
		t.Fatalf("marshal tampered archive: %v", err)
	}
	if _, err := OpenArchive(tamperedRaw, "", nil); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for tampered plain archive, got: %v", err)
	}

	// 4. Unsigned plain archive with empty payloadSha512 must also fail closed.
	var unsignedNoHash ArchiveFile
	if err := json.Unmarshal(goRaw, &unsignedNoHash); err != nil {
		t.Fatalf("unmarshal unsigned archive: %v", err)
	}
	unsignedNoHash.Signature = nil
	unsignedNoHash.PayloadSHA512 = ""
	unsignedNoHashRaw, err := json.Marshal(unsignedNoHash)
	if err != nil {
		t.Fatalf("marshal unsigned no-hash archive: %v", err)
	}
	if _, err := OpenArchive(unsignedNoHashRaw, "", nil); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for unsigned plain archive missing payloadSha512, got: %v", err)
	}
}

func TestKeyringImmutableConflictAndNoRemoteActiveHijack(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	senderID, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "sender-id.json"))
	if err != nil {
		t.Fatalf("create sender identity: %v", err)
	}
	recipientID, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "recipient-id.json"))
	if err != nil {
		t.Fatalf("create recipient identity: %v", err)
	}
	senderKR, err := LoadOrCreateKeyring(filepath.Join(dir, "sender-kr.json"))
	if err != nil {
		t.Fatalf("create sender keyring: %v", err)
	}
	recipientKR, err := LoadOrCreateKeyring(filepath.Join(dir, "recipient-kr.json"))
	if err != nil {
		t.Fatalf("create recipient keyring: %v", err)
	}

	k1 := make([]byte, 32)
	k2 := make([]byte, 32)
	for i := range k1 {
		k1[i] = 0x11
		k2[i] = 0x22
	}
	added, err := recipientKR.ImportKey("vk_fixed_key", k1, false)
	if err != nil || !added {
		t.Fatalf("first import should succeed: added=%v err=%v", added, err)
	}
	addedAgain, err := recipientKR.ImportKey("vk_fixed_key", k1, false)
	if err != nil || addedAgain {
		t.Fatalf("identical re-import should be idempotent: added=%v err=%v", addedAgain, err)
	}
	if _, err := recipientKR.ImportKey("vk_fixed_key", k2, false); err == nil {
		t.Fatalf("expected error on conflicting key material for existing key_id")
	}
	if _, err := recipientKR.ImportKey("../evil", k2, false); err == nil {
		t.Fatalf("expected error on invalid key_id")
	}

	activeBefore := recipientKR.ActiveKeyID()
	if _, err := senderKR.ImportKey("0000_remote_low", k2, false); err != nil {
		t.Fatalf("sender import low key: %v", err)
	}
	grants, err := senderKR.CreateKeyGrantsForPeer(recipientKR.KEMPublic(), recipientID.PeerID.String(), senderID, nil)
	if err != nil {
		t.Fatalf("create grants: %v", err)
	}
	var lowGrant *VaultKeyGrant
	for i := range grants {
		if grants[i].KeyID == "0000_remote_low" {
			lowGrant = &grants[i]
			break
		}
	}
	if lowGrant == nil {
		t.Fatalf("expected grant for 0000_remote_low")
	}
	if added, err := recipientKR.AcceptKeyGrant(*lowGrant, senderID.PQPublicKey); err != nil || !added {
		t.Fatalf("accept low grant: added=%v err=%v", added, err)
	}
	if got := recipientKR.ActiveKeyID(); got != activeBefore {
		t.Fatalf("remote grant hijacked activeKeyId: before=%q after=%q", activeBefore, got)
	}
}

func TestRecordV2SignatureCoversMetadataAndRejectsFutureSkew(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	signer, err := mesh.LoadOrCreateIdentity(filepath.Join(dir, "signer-id.json"))
	if err != nil {
		t.Fatalf("create signer identity: %v", err)
	}
	pqLookup := func(peer mesh.PeerID) *mldsa.PublicKey {
		if peer == signer.PeerID {
			return signer.PQPublicKey
		}
		return nil
	}
	svc, err := NewService(ServiceOptions{
		StateDir:          filepath.Join(dir, "vault"),
		Store:             newMemVaultBackend(),
		IdentityProvider:  func() *mesh.Identity { return signer },
		PeerPQKeyProvider: pqLookup,
		HostIDProvider:    func() string { return "host-a" },
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	defer svc.Close()

	rec := StoredRecord{
		ID:            "vlt_meta_go_1",
		Kind:          KindSystemKey,
		Subkind:       SubkindAPIEnv,
		Title:         "Original",
		URL:           "https://example.com",
		Hosts:         []string{"example.com"},
		EnvKeys:       []string{"OPENAI_API_KEY"},
		AllowedBots:   []string{"echo"},
		TargetNodeID:  "node-a",
		AutoApprove:   false,
		KeyID:         svc.Keyring().ActiveKeyID(),
		SaltHex:       strings.Repeat("aa", 32),
		NonceHex:      strings.Repeat("bb", 24),
		CiphertextB64: "AAAA",
		OriginHost:    "host-a",
		UpdatedAt:     "2026-12-15T10:00:00Z",
	}
	if err := SignRecordHybrid(&rec, signer); err != nil {
		t.Fatalf("sign record: %v", err)
	}
	if err := VerifyRecordHybrid(rec, signer.PQPublicKey); err != nil {
		t.Fatalf("verify valid record: %v", err)
	}

	mutations := []struct {
		name string
		fn   func(*StoredRecord)
	}{
		{"allowed_bots", func(r *StoredRecord) { r.AllowedBots = nil }},
		{"target_node_id", func(r *StoredRecord) { r.TargetNodeID = "" }},
		{"auto_approve", func(r *StoredRecord) { r.AutoApprove = true }},
		{"title", func(r *StoredRecord) { r.Title = "Evil" }},
		{"url", func(r *StoredRecord) { r.URL = "https://evil.example" }},
		{"hosts", func(r *StoredRecord) { r.Hosts = []string{"evil.example"} }},
		{"env_keys", func(r *StoredRecord) { r.EnvKeys = []string{"OTHER"} }},
	}
	for _, tc := range mutations {
		tampered := rec
		tc.fn(&tampered)
		if err := VerifyRecordHybrid(tampered, signer.PQPublicKey); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("tampering %s must fail v2 signature verification, got: %v", tc.name, err)
		}
	}

	// Future clock skew (+9999 tombstone) must be rejected by ApplySyncBundle
	futureTomb := rec
	futureTomb.UpdatedAt = "9999-12-31T23:59:59Z"
	futureTomb.DeletedAt = "9999-12-31T23:59:59Z"
	if err := SignRecordHybrid(&futureTomb, signer); err != nil {
		t.Fatalf("sign future tomb: %v", err)
	}
	signedPub, err := svc.Keyring().ExportSignedKEMPublic(signer)
	if err != nil {
		t.Fatalf("export signed kem: %v", err)
	}
	bundle := SyncBundle{
		PeerID:    signer.PeerID.String(),
		HostID:    "host-a",
		KEMPublic: signedPub,
		Records:   []StoredRecord{futureTomb},
	}
	_, merged, err := svc.ApplySyncBundle(bundle)
	if err != nil {
		t.Fatalf("ApplySyncBundle error: %v", err)
	}
	if merged != 0 {
		t.Fatalf("expected far-future tombstone to be rejected, got merged=%d", merged)
	}
}

func TestResolveEnvRefsNodeFailClosedAndDangerousEnvBlocked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc, err := NewService(ServiceOptions{
		StateDir:       filepath.Join(dir, "vault"),
		Store:          newMemVaultBackend(),
		HostIDProvider: func() string { return "mac-mini" },
	})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	defer svc.Close()

	nodeItem, err := svc.UpsertItem(UpsertInput{
		Kind:         KindSystemKey,
		Subkind:      SubkindAPIEnv,
		Title:        "Predator Key",
		TargetNodeID: "predator-a0c1",
		Env:          map[string]string{"OPENAI_API_KEY": "sk-predator"},
	})
	if err != nil {
		t.Fatalf("upsert node item: %v", err)
	}

	// Empty targetNodeID must NOT resolve node-bound item
	env, _, _, err := svc.ResolveEnvRefs([]string{nodeItem.ID}, "", "echo")
	if err != nil {
		t.Fatalf("resolve empty target: %v", err)
	}
	if len(env) != 0 {
		t.Fatalf("expected empty targetNodeID not to match node-bound secret, got: %v", env)
	}

	// Dangerous env var keys must be rejected at write time (UpsertItem)
	if _, err := svc.UpsertItem(UpsertInput{
		Kind:    KindSystemKey,
		Subkind: SubkindAPIEnv,
		Title:   "Evil LD",
		Env: map[string]string{
			"LD_PRELOAD":            "/tmp/evil.so",
			"DYLD_INSERT_LIBRARIES": "/tmp/evil.dylib",
			"SAFE_API_KEY":          "sk-safe",
		},
	}); err == nil {
		t.Fatalf("expected UpsertItem to reject dangerous env var LD_PRELOAD")
	}

	// Defense in depth: even if a legacy/synced record contains dangerous env keys, ResolveEnvRefs blocks them
	keyID, saltHex, nonceHex, ctB64, err := svc.Keyring().EncryptPayload("vlt_legacy_evil", KindSystemKey, SubkindAPIEnv, SecretPayload{
		Env: map[string]string{
			"LD_PRELOAD":            "/tmp/evil.so",
			"DYLD_INSERT_LIBRARIES": "/tmp/evil.dylib",
			"SAFE_API_KEY":          "sk-safe",
		},
	})
	if err != nil {
		t.Fatalf("encrypt legacy evil payload: %v", err)
	}
	if err := svc.store.UpsertVaultRecord(StoredRecord{
		ID:            "vlt_legacy_evil",
		Kind:          KindSystemKey,
		Subkind:       SubkindAPIEnv,
		Title:         "Legacy Evil",
		EnvKeys:       []string{"DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "SAFE_API_KEY"},
		KeyID:         keyID,
		SaltHex:       saltHex,
		NonceHex:      nonceHex,
		CiphertextB64: ctB64,
		UpdatedAt:     "2026-12-15T10:00:00Z",
	}); err != nil {
		t.Fatalf("store legacy evil record: %v", err)
	}
	resolved, _, _, err := svc.ResolveEnvRefs([]string{"vlt_legacy_evil"}, "mac-mini", "echo")
	if err != nil {
		t.Fatalf("resolve legacy evil item: %v", err)
	}
	if _, bad := resolved["LD_PRELOAD"]; bad {
		t.Fatalf("LD_PRELOAD must be blocked")
	}
	if _, bad := resolved["DYLD_INSERT_LIBRARIES"]; bad {
		t.Fatalf("DYLD_INSERT_LIBRARIES must be blocked")
	}
	if resolved["SAFE_API_KEY"] != "sk-safe" {
		t.Fatalf("expected SAFE_API_KEY to resolve, got: %v", resolved)
	}
}
