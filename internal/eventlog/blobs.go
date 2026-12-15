package eventlog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/crypto/blake2b"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const blobCopyBufSize = 256 * 1024

var blobCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, blobCopyBufSize)
		return &b
	},
}
var (
	ErrBlobNotFound     = errors.New("blob not found")
	ErrBlobHashMismatch = errors.New("blob integrity hash mismatch")
	ErrBlobTooLarge     = errors.New("blob exceeds maximum allowed size")
	ErrInvalidBlobHash  = errors.New("invalid blob hash")
)

type BlobRef struct {
	Hash      [32]byte `cbor:"1,keyasint" json:"hash"`
	Mime      string   `cbor:"2,keyasint,omitempty" json:"mime,omitempty"`
	Size      int64    `cbor:"3,keyasint" json:"size"`
	CreatedMs int64    `cbor:"4,keyasint,omitempty" json:"createdMs,omitempty"`
}

func (b BlobRef) Hex() string {
	return hex.EncodeToString(b.Hash[:])
}
func ParseBlobHash(s string) ([32]byte, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(raw) != 32 {
		return [32]byte{}, ErrInvalidBlobHash
	}
	var out [32]byte
	copy(out[:], raw)
	return out, nil
}
func (l *Log) BlobPath(hash [32]byte) string {
	if l == nil || l.blobDir == "" {
		return ""
	}
	h := hex.EncodeToString(hash[:])
	return filepath.Join(l.blobDir, h[:2], h)
}
func (l *Log) PutBlob(ctx context.Context, mime string, r io.Reader) (BlobRef, error) {
	if err := l.ensureOpen(); err != nil {
		return BlobRef{}, err
	}
	if r == nil {
		return BlobRef{}, errors.New("blob reader is nil")
	}
	return l.putBlobVerified(ctx, mime, r, nil, -1)
}
func (l *Log) putBlobVerified(ctx context.Context, mime string, r io.Reader, expectedHash *[32]byte, expectedSize int64) (BlobRef, error) {
	if err := ctx.Err(); err != nil {
		return BlobRef{}, err
	}
	mime = strings.TrimSpace(mime)
	hasher, err := blake2b.New256(nil)
	if err != nil {
		return BlobRef{}, fmt.Errorf("init blake2b hasher: %w", err)
	}
	var (
		tmpFile *os.File
		tmpPath string
		memBuf  bytes.Buffer
		dst     io.Writer
	)
	if l.blobDir != "" {
		tmpDir := filepath.Join(l.blobDir, ".tmp")
		if err := os.MkdirAll(tmpDir, 0o755); err != nil {
			return BlobRef{}, fmt.Errorf("create blob tmp dir: %w", err)
		}
		if tmpFile, err = os.CreateTemp(tmpDir, "blob-*"); err != nil {
			return BlobRef{}, fmt.Errorf("create blob temp file: %w", err)
		}
		tmpPath = tmpFile.Name()
		defer func() {
			if tmpFile != nil {
				_ = tmpFile.Close()
			}
			if tmpPath != "" {
				_ = os.Remove(tmpPath)
			}
		}()
		dst = io.MultiWriter(tmpFile, hasher)
	} else {
		dst = io.MultiWriter(&memBuf, hasher)
	}
	bufPtr := blobCopyBufPool.Get().(*[]byte)
	buf := *bufPtr
	defer blobCopyBufPool.Put(bufPtr)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return BlobRef{}, err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			written += int64(n)
			if l.maxBlobSize > 0 && written > l.maxBlobSize {
				return BlobRef{}, fmt.Errorf("%w: limit %d bytes", ErrBlobTooLarge, l.maxBlobSize)
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return BlobRef{}, fmt.Errorf("write blob temp data: %w", werr)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return BlobRef{}, fmt.Errorf("read blob data: %w", rerr)
		}
	}
	if expectedSize >= 0 && written != expectedSize {
		return BlobRef{}, fmt.Errorf("%w: got %d bytes, expected %d", io.ErrUnexpectedEOF, written, expectedSize)
	}
	var hash [32]byte
	copy(hash[:], hasher.Sum(nil))
	if expectedHash != nil && hash != *expectedHash {
		return BlobRef{}, fmt.Errorf("%w: got %x, expected %x", ErrBlobHashMismatch, hash[:4], expectedHash[:4])
	}
	if l.blobDir != "" {
		if err := tmpFile.Close(); err != nil {
			tmpFile = nil
			return BlobRef{}, fmt.Errorf("close blob temp file: %w", err)
		}
		tmpFile = nil
		targetPath := l.BlobPath(hash)
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return BlobRef{}, fmt.Errorf("create blob shard dir: %w", err)
		}
		if _, statErr := os.Stat(targetPath); statErr == nil {
			_ = os.Remove(tmpPath)
			tmpPath = ""
		} else {
			if err := os.Rename(tmpPath, targetPath); err != nil {
				return BlobRef{}, fmt.Errorf("atomic rename blob: %w", err)
			}
			tmpPath = ""
		}
	} else {
		dataCopy := make([]byte, memBuf.Len())
		copy(dataCopy, memBuf.Bytes())
		l.memBlobMu.Lock()
		l.memBlobs[hash] = dataCopy
		l.memBlobMu.Unlock()
	}
	nowMs := time.Now().UTC().UnixMilli()
	ref := BlobRef{Hash: hash}
	if err = l.db.QueryRowContext(ctx, `
		INSERT INTO blobs(hash, mime, size, created_ms)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(hash) DO UPDATE SET
			mime = CASE WHEN blobs.mime = '' THEN excluded.mime ELSE blobs.mime END
		RETURNING mime, size, created_ms
	`, hash[:], mime, written, nowMs).Scan(&ref.Mime, &ref.Size, &ref.CreatedMs); err != nil {
		return BlobRef{}, fmt.Errorf("record blob metadata: %w", err)
	}
	return ref, nil
}
func (l *Log) getBlobMeta(ctx context.Context, hash [32]byte) (BlobRef, bool, error) {
	var ref BlobRef
	var hashBytes []byte
	err := l.db.QueryRowContext(ctx, `
		SELECT hash, mime, size, created_ms
		FROM blobs
		WHERE hash = ?
	`, hash[:]).Scan(&hashBytes, &ref.Mime, &ref.Size, &ref.CreatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return BlobRef{}, false, nil
	}
	if err != nil {
		return BlobRef{}, false, err
	}
	if len(hashBytes) != 32 {
		return BlobRef{}, false, fmt.Errorf("corrupt blob hash length: %d", len(hashBytes))
	}
	copy(ref.Hash[:], hashBytes)
	return ref, true, nil
}
func (l *Log) HasBlob(ctx context.Context, hash [32]byte) (bool, error) {
	if err := l.ensureOpen(); err != nil {
		return false, err
	}
	_, ok, err := l.getBlobMeta(ctx, hash)
	if err != nil || !ok {
		return false, err
	}
	if l.blobDir != "" {
		if _, err := os.Stat(l.BlobPath(hash)); err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	l.memBlobMu.RLock()
	_, exists := l.memBlobs[hash]
	l.memBlobMu.RUnlock()
	return exists, nil
}
func (l *Log) GetBlob(ctx context.Context, hash [32]byte) (io.ReadCloser, BlobRef, error) {
	if err := l.ensureOpen(); err != nil {
		return nil, BlobRef{}, err
	}
	ref, ok, err := l.getBlobMeta(ctx, hash)
	if err != nil {
		return nil, BlobRef{}, err
	}
	if !ok {
		return nil, BlobRef{}, ErrBlobNotFound
	}
	if l.blobDir != "" {
		f, err := os.Open(l.BlobPath(hash))
		if err != nil {
			if os.IsNotExist(err) {
				return nil, BlobRef{}, ErrBlobNotFound
			}
			return nil, BlobRef{}, err
		}
		return f, ref, nil
	}
	l.memBlobMu.RLock()
	data, exists := l.memBlobs[hash]
	l.memBlobMu.RUnlock()
	if !exists {
		return nil, BlobRef{}, ErrBlobNotFound
	}
	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)
	return io.NopCloser(bytes.NewReader(dataCopy)), ref, nil
}

type blobStreamRequest struct {
	Hash [32]byte `cbor:"1,keyasint"`
}
type blobStreamResponse struct {
	Found bool   `cbor:"1,keyasint"`
	Mime  string `cbor:"2,keyasint,omitempty"`
	Size  int64  `cbor:"3,keyasint"`
	Error string `cbor:"4,keyasint,omitempty"`
}

func (l *Log) ServeBlobStream(ctx context.Context, rw io.ReadWriteCloser) error {
	if err := l.ensureOpen(); err != nil {
		return err
	}
	if rw == nil {
		return errors.New("blob stream is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stopWatch := watchContextDeadline(ctx, rw)
	defer stopWatch()
	var req blobStreamRequest
	if err := readFramedCBOR(rw, &req); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("read blob request: %w", err)
	}
	rc, ref, err := l.GetBlob(ctx, req.Hash)
	if err != nil {
		if errors.Is(err, ErrBlobNotFound) {
			return writeFramedCBOR(rw, blobStreamResponse{Found: false, Error: ErrBlobNotFound.Error()})
		}
		_ = writeFramedCBOR(rw, blobStreamResponse{Found: false, Error: err.Error()})
		return err
	}
	defer rc.Close()
	if err := writeFramedCBOR(rw, blobStreamResponse{Found: true, Mime: ref.Mime, Size: ref.Size}); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("write blob response header: %w", err)
	}
	if ref.Size > 0 {
		bufPtr := blobCopyBufPool.Get().(*[]byte)
		buf := *bufPtr
		_, err := io.CopyBuffer(rw, io.LimitReader(rc, ref.Size), buf)
		blobCopyBufPool.Put(bufPtr)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("stream blob payload: %w", err)
		}
	}
	return nil
}
func (l *Log) FetchBlobStream(ctx context.Context, rw io.ReadWriteCloser, hash [32]byte) (BlobRef, error) {
	if err := l.ensureOpen(); err != nil {
		return BlobRef{}, err
	}
	if rw == nil {
		return BlobRef{}, errors.New("blob stream is nil")
	}
	if err := ctx.Err(); err != nil {
		return BlobRef{}, err
	}
	stopWatch := watchContextDeadline(ctx, rw)
	defer stopWatch()
	if err := writeFramedCBOR(rw, blobStreamRequest{Hash: hash}); err != nil {
		if ctx.Err() != nil {
			return BlobRef{}, ctx.Err()
		}
		return BlobRef{}, fmt.Errorf("write blob request: %w", err)
	}
	var resp blobStreamResponse
	if err := readFramedCBOR(rw, &resp); err != nil {
		if ctx.Err() != nil {
			return BlobRef{}, ctx.Err()
		}
		return BlobRef{}, fmt.Errorf("read blob response header: %w", err)
	}
	if !resp.Found {
		if resp.Error == "" || resp.Error == ErrBlobNotFound.Error() {
			return BlobRef{}, ErrBlobNotFound
		}
		return BlobRef{}, fmt.Errorf("remote blob error: %s", resp.Error)
	}
	if resp.Size < 0 {
		return BlobRef{}, fmt.Errorf("%w: negative blob size %d", ErrInvalidReconcileFrame, resp.Size)
	}
	if l.maxBlobSize > 0 && resp.Size > l.maxBlobSize {
		return BlobRef{}, fmt.Errorf("%w: remote size %d exceeds limit %d", ErrBlobTooLarge, resp.Size, l.maxBlobSize)
	}
	ref, err := l.putBlobVerified(ctx, resp.Mime, io.LimitReader(rw, resp.Size), &hash, resp.Size)
	if err != nil {
		if ctx.Err() != nil {
			return BlobRef{}, ctx.Err()
		}
		return BlobRef{}, err
	}
	return ref, nil
}
