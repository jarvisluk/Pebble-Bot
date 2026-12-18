package fetchutil

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

const defaultMaxExtractTotalBytes, defaultMaxDecompressedBytes, defaultMaxExtractFiles, minMaxScannedEntries = 1 << 30, 2 << 30, 4096, 65536

var ErrUnsafePath, ErrArchiveEntryNotFound, ErrTooManyFiles = errors.New("unsafe archive path"), errors.New("archive entry not found"), errors.New("archive entry limit exceeded")

type ExtractOptions struct {
	MaxFileBytes, MaxTotalBytes                                             int64
	MaxFiles                                                                int
	MaxDecompressedBytes                                                    int64
	RejectUnsafePaths, RequireNonEmpty, AllowSymlinks, SyncFiles, Exclusive bool
	Filter                                                                  func(entryPath, baseName string) bool
	FileMode                                                                func(baseName string, archiveMode os.FileMode) os.FileMode
}

func (o ExtractOptions) effectiveMaxTotalBytes() int64 {
	if o.MaxTotalBytes > 0 {
		return o.MaxTotalBytes
	}
	return defaultMaxExtractTotalBytes
}
func (o ExtractOptions) effectiveMaxFiles() int {
	if o.MaxFiles > 0 {
		return o.MaxFiles
	}
	return defaultMaxExtractFiles
}
func (o ExtractOptions) effectiveMaxDecompressedBytes() int64 {
	if o.MaxDecompressedBytes > 0 {
		return o.MaxDecompressedBytes
	}
	if o.MaxTotalBytes > 0 && o.MaxTotalBytes > defaultMaxDecompressedBytes {
		return o.MaxTotalBytes * 2
	}
	return defaultMaxDecompressedBytes
}
func (o ExtractOptions) effectiveMaxScannedEntries() int {
	m := o.effectiveMaxFiles() * 16
	return zzPick(m < minMaxScannedEntries, minMaxScannedEntries, m)
}
func minPositiveLimit(a, b int64) int64 {
	if a <= 0 {
		return b
	}
	return zzPick(b <= 0 || a < b, a, b)
}

type limitedStreamReader struct {
	r                io.Reader
	remaining, limit int64
	exceeded         bool
}

func (l *limitedStreamReader) Read(p []byte) (int, error) {
	if l.exceeded {
		return 0, fmt.Errorf("%w: decompressed archive exceeds %d bytes", ErrSizeExceeded, l.limit)
	}
	zzIf(int64(len(p)) > l.remaining+1, func() { p = p[:l.remaining+1] })
	n, err := l.r.Read(p)
	if int64(n) > l.remaining {
		l.remaining, l.exceeded = 0, true
		return 0, fmt.Errorf("%w: decompressed archive exceeds %d bytes", ErrSizeExceeded, l.limit)
	}
	l.remaining -= int64(n)
	return n, err
}
func CleanArchivePath(rawName string) (string, bool) {
	trimmed := strings.TrimSpace(rawName)
	if trimmed == "" || strings.IndexByte(trimmed, 0) >= 0 {
		return "", false
	}
	norm := trimmed
	if strings.IndexByte(trimmed, '\\') >= 0 {
		norm = strings.ReplaceAll(trimmed, "\\", "/")
	}
	if norm[0] == '/' || filepath.IsAbs(trimmed) || (len(norm) >= 2 && norm[1] == ':') {
		return "", false
	}
	needsClean := norm[len(norm)-1] == '/'
	for start := 0; start < len(norm); {
		end := strings.IndexByte(norm[start:], '/')
		var seg string
		if end < 0 {
			seg = norm[start:]
			start = len(norm)
		} else {
			seg = norm[start : start+end]
			start += end + 1
		}
		if seg == ".." {
			return "", false
		}
		if seg == "" || seg == "." {
			needsClean = true
		}
	}
	if !needsClean {
		return norm, true
	}
	cleaned := path.Clean(norm)
	if cleaned == "" || cleaned[0] == '/' || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}
func SafeFlatDest(destDir, rawName string) (targetPath, baseName string, ok bool) {
	cleaned, valid := CleanArchivePath(rawName)
	if !valid {
		return "", "", false
	}
	base := path.Base(cleaned)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", "", false
	}
	target := filepath.Join(destDir, base)
	if rel, err := filepath.Rel(destDir, target); err != nil || rel != base || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
		return "", "", false
	}
	return target, base, true
}
func SafeFlatSymlinkTarget(rawLink string) (string, bool) {
	cleaned, ok := CleanArchivePath(rawLink)
	if !ok {
		return "", false
	}
	base := path.Base(cleaned)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", false
	}
	return base, true
}
func resolveExtractMode(opts ExtractOptions, base string, archiveMode os.FileMode) os.FileMode {
	if opts.FileMode != nil {
		return opts.FileMode(base, archiveMode)
	}
	return zzPick[os.FileMode](archiveMode&0o111 != 0, 0o755, 0o644)
}
func createSafeFlatSymlink(target, rawLink string, rejectUnsafe bool) error {
	linkTarget, ok := SafeFlatSymlinkTarget(rawLink)
	if !ok {
		if rejectUnsafe {
			return fmt.Errorf("%w %q", ErrUnsafePath, rawLink)
		}
		return nil
	}
	_ = os.Remove(target)
	if err := os.Symlink(linkTarget, target); err != nil {
		return &FileOpError{Op: "symlink", Err: err}
	}
	return nil
}
var tarGzBufReaderPool = sync.Pool{
	New: func() any {
		return bufio.NewReaderSize(nil, 256*1024)
	},
}
var tarGzGzipReaderPool sync.Pool

func walkTarGz(archivePath string, opts ExtractOptions, fn func(hdr *tar.Header, r io.Reader, cleaned string) (stop bool, err error)) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return &FileOpError{Op: "open", Err: err}
	}
	defer f.Close()
	br := tarGzBufReaderPool.Get().(*bufio.Reader)
	br.Reset(f)
	defer func() {
		br.Reset(nil)
		tarGzBufReaderPool.Put(br)
	}()
	var gz *gzip.Reader
	if pooled := tarGzGzipReaderPool.Get(); pooled != nil {
		gz = pooled.(*gzip.Reader)
		err = gz.Reset(br)
	} else {
		gz, err = gzip.NewReader(br)
	}
	if err != nil {
		if gz != nil {
			tarGzGzipReaderPool.Put(gz)
		}
		return fmt.Errorf("invalid gzip archive: %w", err)
	}
	defer func() {
		_ = gz.Close()
		tarGzGzipReaderPool.Put(gz)
	}()
	maxDecomp := opts.effectiveMaxDecompressedBytes()
	lim := &limitedStreamReader{r: gz, remaining: maxDecomp, limit: maxDecomp}
	tr, maxScanned, scanned := tar.NewReader(lim), opts.effectiveMaxScannedEntries(), 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if errors.Is(err, ErrSizeExceeded) {
				return err
			}
			return fmt.Errorf("invalid tar archive: %w", err)
		}
		scanned++
		if scanned > maxScanned {
			return fmt.Errorf("%w (%d entries)", ErrTooManyFiles, maxScanned)
		}
		cleaned, ok := CleanArchivePath(hdr.Name)
		if !ok {
			if opts.RejectUnsafePaths {
				return fmt.Errorf("%w %q", ErrUnsafePath, hdr.Name)
			}
			continue
		}
		if stop, err := fn(hdr, tr, cleaned); err != nil || stop {
			return err
		}
	}
}
func ExtractSingleFromTarGz(archivePath, destPath string, opts ExtractOptions) error {
	found := false
	if err := walkTarGz(archivePath, opts, func(hdr *tar.Header, r io.Reader, cleaned string) (bool, error) {
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return false, nil
		}
		base := path.Base(cleaned)
		if base == "" || base == "." || base == ".." || base == "/" || opts.Filter != nil && !opts.Filter(cleaned, base) {
			return false, nil
		}
		if opts.RequireNonEmpty && hdr.Size <= 0 {
			return false, fmt.Errorf("invalid archive entry size %d", hdr.Size)
		}
		if opts.MaxFileBytes > 0 && hdr.Size > opts.MaxFileBytes {
			return false, fmt.Errorf("%w: invalid archive entry size %d", ErrSizeExceeded, hdr.Size)
		}
		mode := resolveExtractMode(opts, base, os.FileMode(hdr.Mode))
		n, err := WriteFileLimited(destPath, r, opts.MaxFileBytes, mode, opts.Exclusive, opts.SyncFiles)
		if err != nil {
			return false, err
		}
		if opts.RequireNonEmpty && n <= 0 {
			_ = os.Remove(destPath)
			return false, fmt.Errorf("invalid archive entry size %d", n)
		}
		found = true
		return true, nil
	}); err != nil {
		return err
	}
	if !found {
		return ErrArchiveEntryNotFound
	}
	return nil
}
func ExtractFlatTarGz(archivePath, destDir string, opts ExtractOptions) error {
	maxTotal, maxFiles := opts.effectiveMaxTotalBytes(), opts.effectiveMaxFiles()
	var totalWritten int64
	extractedFiles := 0
	return walkTarGz(archivePath, opts, func(hdr *tar.Header, r io.Reader, cleaned string) (bool, error) {
		target, base, ok := SafeFlatDest(destDir, cleaned)
		if !ok || (opts.Filter != nil && !opts.Filter(cleaned, base)) {
			return false, nil
		}
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
			extractedFiles++
			if extractedFiles > maxFiles {
				return false, fmt.Errorf("%w (%d files)", ErrTooManyFiles, maxFiles)
			}
			remaining := maxTotal - totalWritten
			if remaining < 0 {
				return false, fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
			}
			if opts.MaxFileBytes > 0 && hdr.Size > opts.MaxFileBytes {
				return false, fmt.Errorf("%w (%d bytes)", ErrSizeExceeded, opts.MaxFileBytes)
			}
			if hdr.Size > remaining {
				return false, fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
			}
			limit := minPositiveLimit(opts.MaxFileBytes, remaining)
			if remaining == 0 {
				limit = 0
				var probe [1]byte
				pn, perr := r.Read(probe[:])
				if pn > 0 {
					return false, fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
				}
				if perr != nil && !errors.Is(perr, io.EOF) {
					return false, perr
				}
				mode := resolveExtractMode(opts, base, os.FileMode(hdr.Mode))
				_, err := WriteFileLimited(target, strings.NewReader(""), 0, mode, false, opts.SyncFiles)
				return false, err
			}
			mode := resolveExtractMode(opts, base, os.FileMode(hdr.Mode))
			n, err := WriteFileLimited(target, r, limit, mode, false, opts.SyncFiles)
			if err != nil {
				return false, err
			}
			totalWritten += n
			return false, nil
		case tar.TypeSymlink:
			if !opts.AllowSymlinks {
				return false, nil
			}
			extractedFiles++
			if extractedFiles > maxFiles {
				return false, fmt.Errorf("%w (%d files)", ErrTooManyFiles, maxFiles)
			}
			return false, createSafeFlatSymlink(target, hdr.Linkname, opts.RejectUnsafePaths)
		}
		return false, nil
	})
}
func ExtractFlatZip(archivePath, destDir string, opts ExtractOptions) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("invalid zip archive: %w", err)
	}
	defer zr.Close()
	if maxScanned := opts.effectiveMaxScannedEntries(); len(zr.File) > maxScanned {
		return fmt.Errorf("%w (%d entries)", ErrTooManyFiles, maxScanned)
	}
	maxTotal, maxFiles := opts.effectiveMaxTotalBytes(), opts.effectiveMaxFiles()
	var totalWritten int64
	extractedFiles := 0
	for _, zf := range zr.File {
		cleaned, ok := CleanArchivePath(zf.Name)
		if !ok {
			if opts.RejectUnsafePaths {
				return fmt.Errorf("%w %q", ErrUnsafePath, zf.Name)
			}
			continue
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		target, base, ok := SafeFlatDest(destDir, cleaned)
		if !ok || (opts.Filter != nil && !opts.Filter(cleaned, base)) {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			if !opts.AllowSymlinks {
				continue
			}
			extractedFiles++
			if extractedFiles > maxFiles {
				return fmt.Errorf("%w (%d files)", ErrTooManyFiles, maxFiles)
			}
			rc, err := zf.Open()
			if err != nil {
				return fmt.Errorf("invalid zip archive: %w", err)
			}
			rawLink, readErr := io.ReadAll(io.LimitReader(rc, 4097))
			if _ = rc.Close(); readErr != nil {
				return fmt.Errorf("invalid zip archive: %w", readErr)
			}
			if len(rawLink) > 4096 {
				if opts.RejectUnsafePaths {
					return fmt.Errorf("%w %q", ErrUnsafePath, zf.Name)
				}
				continue
			}
			if err := createSafeFlatSymlink(target, string(rawLink), opts.RejectUnsafePaths); err != nil {
				return err
			}
			continue
		}
		if zf.Mode()&os.ModeType != 0 {
			continue
		}
		extractedFiles++
		if extractedFiles > maxFiles {
			return fmt.Errorf("%w (%d files)", ErrTooManyFiles, maxFiles)
		}
		remaining := maxTotal - totalWritten
		if remaining < 0 {
			return fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
		}
		if opts.MaxFileBytes > 0 && zf.UncompressedSize64 > uint64(opts.MaxFileBytes) {
			return fmt.Errorf("%w (%d bytes)", ErrSizeExceeded, opts.MaxFileBytes)
		}
		if zf.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
		}
		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("invalid zip archive: %w", err)
		}
		mode := resolveExtractMode(opts, base, zf.Mode())
		if remaining == 0 {
			var probe [1]byte
			pn, perr := rc.Read(probe[:])
			if _ = rc.Close(); pn > 0 {
				return fmt.Errorf("%w (%d total bytes)", ErrSizeExceeded, maxTotal)
			}
			if perr != nil && !errors.Is(perr, io.EOF) {
				return perr
			}
			if _, writeErr := WriteFileLimited(target, strings.NewReader(""), 0, mode, false, opts.SyncFiles); writeErr != nil {
				return writeErr
			}
			continue
		}
		limit := minPositiveLimit(opts.MaxFileBytes, remaining)
		n, writeErr := WriteFileLimited(target, rc, limit, mode, false, opts.SyncFiles)
		if _ = rc.Close(); writeErr != nil {
			return writeErr
		}
		totalWritten += n
	}
	return nil
}
