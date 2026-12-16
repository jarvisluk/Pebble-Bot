package vault

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/mesh"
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
