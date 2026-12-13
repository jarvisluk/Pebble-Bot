package eventlog

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/blake2b"
)

func TestBlobPutGetHasAndAtomicLayout(t *testing.T) {
	ctx := context.Background()
	log := openTestLog(t, newTestKey(t))

	payload := make([]byte, 256*1024+13)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	wantHash := blake2b.Sum256(payload)

	ref, err := log.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if ref.Hash != wantHash {
		t.Fatalf("hash mismatch: got %x want %x", ref.Hash[:4], wantHash[:4])
	}
	if ref.Size != int64(len(payload)) || ref.Mime != "application/octet-stream" {
		t.Fatalf("unexpected BlobRef: %+v", ref)
	}

	// Verify exact sharded layout <blobDir>/<hex[:2]>/<hex>.
	hexStr := ref.Hex()
	wantPath := filepath.Join(log.BlobDir(), hexStr[:2], hexStr)
	if log.BlobPath(ref.Hash) != wantPath {
		t.Fatalf("BlobPath=%q, want %q", log.BlobPath(ref.Hash), wantPath)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected blob file at %s: %v", wantPath, err)
	}

	// Verify no leftover temp files.
	tmpEntries, _ := os.ReadDir(filepath.Join(log.BlobDir(), ".tmp"))
	if len(tmpEntries) != 0 {
		t.Fatalf("expected 0 leftover temp files, got %d", len(tmpEntries))
	}

	has, err := log.HasBlob(ctx, ref.Hash)
	if err != nil || !has {
		t.Fatalf("HasBlob: got (%v, %v), want (true, nil)", has, err)
	}

	rc, gotRef, err := log.GetBlob(ctx, ref.Hash)
	if err != nil {
		t.Fatalf("GetBlob: %v", err)
	}
	gotBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) || gotRef.Hash != ref.Hash {
		t.Fatal("blob content mismatch on GetBlob")
	}

	// Idempotent duplicate PutBlob succeeds cleanly.
	ref2, err := log.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	if err != nil || ref2.Hash != ref.Hash {
		t.Fatalf("duplicate PutBlob failed: ref=%+v err=%v", ref2, err)
	}

	// Empty 0-byte blob works cleanly.
	emptyRef, err := log.PutBlob(ctx, "text/plain", bytes.NewReader(nil))
	if err != nil || emptyRef.Size != 0 || emptyRef.Hash != blake2b.Sum256(nil) {
		t.Fatalf("empty blob failed: ref=%+v err=%v", emptyRef, err)
	}
}

func TestBlobStreamTransferAndIntegrityVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	serverLog := openTestLog(t, newTestKey(t))
	clientLog := openTestLog(t, newTestKey(t))

	content := bytes.Repeat([]byte("pebble-cas-blob-chunk-0123456789"), 2048)
	ref, err := serverLog.PutBlob(ctx, "image/png", bytes.NewReader(content))
	if err != nil {
		t.Fatalf("PutBlob server: %v", err)
	}

	// 1. Successful P2P stream transfer over net.Pipe().
	cServer, cClient := net.Pipe()
	var wg sync.WaitGroup
	var srvErr, cliErr error
	var fetched BlobRef
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cServer.Close()
		srvErr = serverLog.ServeBlobStream(ctx, cServer)
	}()
	go func() {
		defer wg.Done()
		defer cClient.Close()
		fetched, cliErr = clientLog.FetchBlobStream(ctx, cClient, ref.Hash)
	}()
	wg.Wait()

	if srvErr != nil || cliErr != nil {
		t.Fatalf("blob transfer failed: srvErr=%v cliErr=%v", srvErr, cliErr)
	}
	if fetched.Hash != ref.Hash || fetched.Mime != "image/png" || fetched.Size != int64(len(content)) {
		t.Fatalf("unexpected fetched BlobRef: %+v", fetched)
	}
	rc, _, err := clientLog.GetBlob(ctx, ref.Hash)
	if err != nil {
		t.Fatalf("GetBlob client: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, content) {
		t.Fatal("fetched blob bytes mismatch")
	}

	// 2. Missing blob returns ErrBlobNotFound cleanly.
	missingHash := blake2b.Sum256([]byte("does-not-exist"))
	cS2, cC2 := net.Pipe()
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cS2.Close()
		srvErr = serverLog.ServeBlobStream(ctx, cS2)
	}()
	go func() {
		defer wg.Done()
		defer cC2.Close()
		_, cliErr = clientLog.FetchBlobStream(ctx, cC2, missingHash)
	}()
	wg.Wait()
	if srvErr != nil {
		t.Fatalf("server should handle missing blob cleanly, got %v", srvErr)
	}
	if !errors.Is(cliErr, ErrBlobNotFound) {
		t.Fatalf("expected ErrBlobNotFound, got %v", cliErr)
	}

	// 3. Corrupt / malicious server sending mismatched bytes is rejected by hash verification.
	wantedHash := blake2b.Sum256([]byte("honest-data"))
	tamperedBytes := []byte("evil-tamper")
	cS3, cC3 := net.Pipe()
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cS3.Close()
		var req blobStreamRequest
		if err := readFramedCBOR(cS3, &req); err != nil {
			return
		}
		_ = writeFramedCBOR(cS3, blobStreamResponse{
			Found: true,
			Mime:  "text/plain",
			Size:  int64(len(tamperedBytes)),
		})
		_, _ = cS3.Write(tamperedBytes)
	}()
	go func() {
		defer wg.Done()
		defer cC3.Close()
		_, cliErr = clientLog.FetchBlobStream(ctx, cC3, wantedHash)
	}()
	wg.Wait()
	if !errors.Is(cliErr, ErrBlobHashMismatch) {
		t.Fatalf("expected ErrBlobHashMismatch on corrupted stream, got %v", cliErr)
	}
	if has, _ := clientLog.HasBlob(ctx, wantedHash); has {
		t.Fatal("corrupted blob must not be persisted locally")
	}
}

func TestBlobMaxSizeAndMemoryFallback(t *testing.T) {
	ctx := context.Background()
	log, err := Open(":memory:", newTestKey(t), WithMaxBlobSize(16))
	if err != nil {
		t.Fatalf("Open memory log: %v", err)
	}
	defer log.Close()

	if _, err := log.PutBlob(ctx, "text/plain", bytes.NewReader(bytes.Repeat([]byte("a"), 17))); !errors.Is(err, ErrBlobTooLarge) {
		t.Fatalf("expected ErrBlobTooLarge, got %v", err)
	}
	ref, err := log.PutBlob(ctx, "text/plain", bytes.NewReader([]byte("small-ok")))
	if err != nil {
		t.Fatalf("PutBlob small in-memory: %v", err)
	}
	rc, _, err := log.GetBlob(ctx, ref.Hash)
	if err != nil {
		t.Fatalf("GetBlob in-memory: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "small-ok" {
		t.Fatalf("unexpected in-memory blob content: %q", string(got))
	}
}
