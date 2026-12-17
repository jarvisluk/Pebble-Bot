package eventlog

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMeshSyncRejectsUntrustedPeerOnEventSyncAndBlobCAS(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	idTrusted := tbVal(mesh.GenerateIdentity())(t)
	idUntrusted := tbVal(mesh.GenerateIdentity())(t)
	idHost := tbVal(mesh.GenerateIdentity())(t)

	nodeTrusted := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idTrusted, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = nodeTrusted.Close() }()
	nodeUntrusted := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idUntrusted, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = nodeUntrusted.Close() }()
	nodeHost := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: idHost, ListenAddr: "127.0.0.1:0"}))(t)
	defer func() { _ = nodeHost.Close() }()

	nodeTrusted.AddPeer(idHost.PeerID, nodeHost.LocalAddr().String())
	nodeUntrusted.AddPeer(idHost.PeerID, nodeHost.LocalAddr().String())

	dir := t.TempDir()
	logTrusted := tbVal(Open(filepath.Join(dir, "trusted.db"), idTrusted.PrivateKey))(t)
	defer func() { _ = logTrusted.Close() }()
	logUntrusted := tbVal(Open(filepath.Join(dir, "untrusted.db"), idUntrusted.PrivateKey))(t)
	defer func() { _ = logUntrusted.Close() }()
	logHost := tbVal(Open(filepath.Join(dir, "host.db"), idHost.PrivateKey))(t)
	defer func() { _ = logHost.Close() }()

	blobRef, err := logHost.PutBlob(ctx, "text/plain", bytes.NewReader([]byte("confidential-blob-payload")))
	tbMust(t, err)
	tbMustf(t, tbDrop1(logHost.AppendLocal(ctx, "chat:bot1", "msg.created", []byte("secret-event"))), "append host event: %v")

	syncTrusted := tbVal(NewMeshSync(nodeTrusted, logTrusted))(t)
	defer syncTrusted.Close()
	syncUntrusted := tbVal(NewMeshSync(nodeUntrusted, logUntrusted))(t)
	defer syncUntrusted.Close()
	syncHost := tbVal(NewMeshSync(nodeHost, logHost,
		WithPeerAuthorizer(func(p mesh.PeerID) bool { return p == idTrusted.PeerID }),
	))(t)
	defer syncHost.Close()

	// Untrusted peer must be rejected on both StreamEventSync and StreamBlobCAS.
	if _, err := syncUntrusted.SyncEventLog(ctx, idHost.PeerID); err == nil {
		t.Fatal("expected SyncEventLog from untrusted peer to fail")
	}
	if _, err := syncUntrusted.FetchBlob(ctx, idHost.PeerID, blobRef.Hash); err == nil {
		t.Fatal("expected FetchBlob from untrusted peer to fail")
	}

	// Trusted peer succeeds on both EventSync and BlobCAS.
	stats, err := syncTrusted.SyncEventLog(ctx, idHost.PeerID)
	tbMust(t, err)
	if stats.Received != 1 {
		t.Fatalf("expected 1 received event for trusted peer, got %+v", stats)
	}
	gotBlob, err := syncTrusted.FetchBlob(ctx, idHost.PeerID, blobRef.Hash)
	tbMust(t, err)
	if gotBlob.Hash != blobRef.Hash {
		t.Fatalf("unexpected blob hash: got %q want %q", gotBlob.Hash, blobRef.Hash)
	}
}
