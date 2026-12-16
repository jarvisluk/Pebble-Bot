package vault

import (
	"encoding/json"
	"errors"
	"path/filepath"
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
