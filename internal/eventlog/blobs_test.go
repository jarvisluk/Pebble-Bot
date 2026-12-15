package eventlog

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"golang.org/x/crypto/blake2b"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestBlobPutGetHasAndAtomicLayout(t *testing.T) {
	ctx, log, payload := context.Background(), openTestLog(t, newTestKey(t)), make([]byte, 256*1024+13)
	tbMustf(t, tbDrop1(rand.Read(payload)), "rand.Read: %v")
	wantHash := blake2b.Sum256(payload)
	ref, err := log.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	tbFailIf(t, err != nil, "PutBlob: %v", err)
	tbLazyF(t, ref.Hash != wantHash, "hash mismatch: got %x want %x", func() []any { return []any{ref.Hash[:4], wantHash[:4]} })
	tbFailIf(t, ref.Size != int64(len(payload)) || ref.Mime != "application/octet-stream", "unexpected BlobRef: %+v", ref)
	hexStr := ref.Hex()
	wantPath := filepath.Join(log.BlobDir(), hexStr[:2], hexStr)
	tbLazyF(t, log.BlobPath(ref.Hash) != wantPath, "BlobPath=%q, want %q", func() []any { return []any{log.BlobPath(ref.Hash), wantPath} })
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected blob file at %s: %v", wantPath, err)
	}
	tmpEntries, _ := os.ReadDir(filepath.Join(log.BlobDir(), ".tmp"))
	tbFailIf(t, len(tmpEntries) != 0, "expected 0 leftover temp files, got %d", len(tmpEntries))
	has, err := log.HasBlob(ctx, ref.Hash)
	tbFailIf(t, err != nil || !has, "HasBlob: got (%v, %v), want (true, nil)", has, err)
	rc, gotRef, err := log.GetBlob(ctx, ref.Hash)
	tbFailIf(t, err != nil, "GetBlob: %v", err)
	gotBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	tbFailIf(t, err != nil, "ReadAll: %v", err)
	tbFailNowIf(t, !bytes.Equal(gotBytes, payload) || gotRef.Hash != ref.Hash, "blob content mismatch on GetBlob")
	ref2, err := log.PutBlob(ctx, "application/octet-stream", bytes.NewReader(payload))
	tbFailIf(t, err != nil || ref2.Hash != ref.Hash, "duplicate PutBlob failed: ref=%+v err=%v", ref2, err)
	emptyRef, err := log.PutBlob(ctx, "text/plain", bytes.NewReader(nil))
	tbFailIf(t, err != nil || emptyRef.Size != 0 || emptyRef.Hash != blake2b.Sum256(nil), "empty blob failed: ref=%+v err=%v", emptyRef, err)
}
func TestBlobStreamTransferAndIntegrityVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	serverLog, clientLog, content := openTestLog(t, newTestKey(t)), openTestLog(t, newTestKey(t)), bytes.Repeat([]byte("pebble-cas-blob-chunk-0123456789"), 2048)
	ref, err := serverLog.PutBlob(ctx, "image/png", bytes.NewReader(content))
	tbFailIf(t, err != nil, "PutBlob server: %v", err)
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
	tbFailIf(t, srvErr != nil || cliErr != nil, "blob transfer failed: srvErr=%v cliErr=%v", srvErr, cliErr)
	tbFailIf(t, fetched.Hash != ref.Hash || fetched.Mime != "image/png" || fetched.Size != int64(len(content)), "unexpected fetched BlobRef: %+v", fetched)
	rc, _, err := clientLog.GetBlob(ctx, ref.Hash)
	tbFailIf(t, err != nil, "GetBlob client: %v", err)
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	tbFailNowIf(t, !bytes.Equal(got, content), "fetched blob bytes mismatch")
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
	tbFailIf(t, srvErr != nil, "server should handle missing blob cleanly, got %v", srvErr)
	tbFailIf(t, !errors.Is(cliErr, ErrBlobNotFound), "expected ErrBlobNotFound, got %v", cliErr)
	wantedHash, tamperedBytes := blake2b.Sum256([]byte("honest-data")), []byte("evil-tamper")
	cS3, cC3 := net.Pipe()
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cS3.Close()
		var req blobStreamRequest
		if err := readFramedCBOR(cS3, &req); err != nil {
			return
		}
		_ = writeFramedCBOR(cS3, blobStreamResponse{Found: true, Mime: "text/plain", Size: int64(len(tamperedBytes))})
		_, _ = cS3.Write(tamperedBytes)
	}()
	go func() {
		defer wg.Done()
		defer cC3.Close()
		_, cliErr = clientLog.FetchBlobStream(ctx, cC3, wantedHash)
	}()
	wg.Wait()
	tbFailIf(t, !errors.Is(cliErr, ErrBlobHashMismatch), "expected ErrBlobHashMismatch on corrupted stream, got %v", cliErr)
	if has, _ := clientLog.HasBlob(ctx, wantedHash); has {
		t.Fatal("corrupted blob must not be persisted locally")
	}
}
func TestBlobMaxSizeAndMemoryFallback(t *testing.T) {
	ctx := context.Background()
	log, err := Open(":memory:", newTestKey(t), WithMaxBlobSize(16))
	tbFailIf(t, err != nil, "Open memory log: %v", err)
	defer log.Close()
	if _, err := log.PutBlob(ctx, "text/plain", bytes.NewReader(bytes.Repeat([]byte("a"), 17))); !errors.Is(err, ErrBlobTooLarge) {
		t.Fatalf("expected ErrBlobTooLarge, got %v", err)
	}
	ref := tbVal(log.PutBlob(ctx, "text/plain", bytes.NewReader([]byte("small-ok"))))(t, "PutBlob small in-memory: %v")
	rc, _ := tbVal2(log.GetBlob(ctx, ref.Hash))(t, "GetBlob in-memory: %v")
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	tbFailIf(t, string(got) != "small-ok", "unexpected in-memory blob content: %q", string(got))
}
