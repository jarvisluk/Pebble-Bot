package fetchutil

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	defaultMaxExtractTotalBytes = 1 << 30
	defaultMaxDecompressedBytes = 2 << 30
	defaultMaxExtractFiles      = 4096
	minMaxScannedEntries        = 65536
)

var (
	ErrUnsafePath           = errors.New("unsafe archive path")
	ErrArchiveEntryNotFound = errors.New("archive entry not found")
	ErrTooManyFiles         = errors.New("archive entry limit exceeded")
)

type ExtractOptions struct {
	MaxFileBytes         int64
	MaxTotalBytes        int64
	MaxFiles             int
	MaxDecompressedBytes int64
	RejectUnsafePaths    bool
	RequireNonEmpty      bool
	AllowSymlinks        bool
	SyncFiles            bool
	Exclusive            bool
	Filter               func(entryPath, baseName string) bool
	FileMode             func(baseName string, archiveMode os.FileMode) os.FileMode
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
	if m < minMaxScannedEntries {
		return minMaxScannedEntries
	}
	return m
}

func minPositiveLimit(a, b int64) int64 {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

type limitedStreamReader struct {
	r         io.Reader
	remaining int64
	limit     int64
	exceeded  bool
}

func (l *limitedStreamReader) Read(p []byte) (int, error) {
	if l.exceeded {
		return 0, fmt.Errorf("%w: decompressed archive exceeds %d bytes", ErrSizeExceeded, l.limit)
	}
	if int64(len(p)) > l.remaining+1 {
		p = p[:l.remaining+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.remaining {
		l.remaining = 0
		l.exceeded = true
		return 0, fmt.Errorf("%w: decompressed archive exceeds %d bytes", ErrSizeExceeded, l.limit)
	}
	l.remaining -= int64(n)
	return n, err
}

func CleanArchivePath(rawName string) (string, bool) {
	trimmed := strings.TrimSpace(rawName)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return "", false
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(norm, "/") || filepath.IsAbs(trimmed) || (len(norm) >= 2 && norm[1] == ':') {
		return "", false
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "" || strings.HasPrefix(cleaned, "/") || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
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
	rel, err := filepath.Rel(destDir, target)
	if err != nil || rel != base || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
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
	if archiveMode&0o111 != 0 {
		return 0o755
	}
	return 0o644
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

func walkTarGz(archivePath string, opts ExtractOptions, fn func(hdr *tar.Header, r io.Reader, cleaned string) (stop bool, err error)) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return &FileOpError{Op: "open", Err: err}
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("invalid gzip archive: %w", err)
	}
	defer gz.Close()

	maxDecomp := opts.effectiveMaxDecompressedBytes()
	lim := &limitedStreamReader{r: gz, remaining: maxDecomp, limit: maxDecomp}
	tr := tar.NewReader(lim)
	maxScanned := opts.effectiveMaxScannedEntries()
	scanned := 0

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
		stop, err := fn(hdr, tr, cleaned)
		if err != nil || stop {
			return err
		}
	}
}

func ExtractSingleFromTarGz(archivePath, destPath string, opts ExtractOptions) error {
	found := false
	err := walkTarGz(archivePath, opts, func(hdr *tar.Header, r io.Reader, cleaned string) (bool, error) {
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return false, nil
		}
		base := path.Base(cleaned)
		if base == "" || base == "." || base == ".." || base == "/" {
			return false, nil
		}
		if opts.Filter != nil && !opts.Filter(cleaned, base) {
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
	})
	if err != nil {
		return err
	}
	if !found {
		return ErrArchiveEntryNotFound
	}
	return nil
}

func ExtractFlatTarGz(archivePath, destDir string, opts ExtractOptions) error {
	maxTotal := opts.effectiveMaxTotalBytes()
	maxFiles := opts.effectiveMaxFiles()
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

	maxScanned := opts.effectiveMaxScannedEntries()
	if len(zr.File) > maxScanned {
		return fmt.Errorf("%w (%d entries)", ErrTooManyFiles, maxScanned)
	}
	maxTotal := opts.effectiveMaxTotalBytes()
	maxFiles := opts.effectiveMaxFiles()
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
			_ = rc.Close()
			if readErr != nil {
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
			_ = rc.Close()
			if pn > 0 {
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
		_ = rc.Close()
		if writeErr != nil {
			return writeErr
		}
		totalWritten += n
	}
	return nil
}
