package update

import (
	"archive/zip"
	"bot-hub/internal/fetchutil"
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

var zipCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 256*1024)
		return &buf
	},
}

type zipPackEntry struct {
	absPath string
	zipName string
	mode    os.FileMode
	modTime int64
	isDir   bool
	isLink  bool
	linkDst string
	size    int64
}

type zipCompressedResult struct {
	entry     zipPackEntry
	header    zip.FileHeader
	data      []byte
	rawMethod uint16
	err       error
}

// packageMacOSAppZipFast packages a .app bundle into destZip using parallel
// multi-core flate.BestSpeed compression while computing SHA-256 on the fly
// in a single pass (no second disk read, no slow single-threaded ditto -c -k).
func packageMacOSAppZipFast(ctx context.Context, appPath, destZip string) (sha256Hex string, size int64, err error) {
	parentDir := filepath.Dir(filepath.Clean(appPath))
	var entries []zipPackEntry
	err = filepath.Walk(appPath, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, rerr := filepath.Rel(parentDir, p)
		if rerr != nil {
			return rerr
		}
		zipName := filepath.ToSlash(rel)
		linfo, lerr := os.Lstat(p)
		if lerr != nil {
			return lerr
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			dst, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entries = append(entries, zipPackEntry{
				absPath: p,
				zipName: zipName,
				mode:    linfo.Mode(),
				modTime: linfo.ModTime().Unix(),
				isLink:  true,
				linkDst: dst,
				size:    int64(len(dst)),
			})
			return nil
		}
		if linfo.IsDir() {
			if !strings.HasSuffix(zipName, "/") {
				zipName += "/"
			}
			entries = append(entries, zipPackEntry{
				absPath: p,
				zipName: zipName,
				mode:    linfo.Mode(),
				modTime: linfo.ModTime().Unix(),
				isDir:   true,
			})
			return nil
		}
		if !linfo.Mode().IsRegular() {
			return nil
		}
		entries = append(entries, zipPackEntry{
			absPath: p,
			zipName: zipName,
			mode:    linfo.Mode(),
			modTime: linfo.ModTime().Unix(),
			size:    linfo.Size(),
		})
		return nil
	})
	if err != nil {
		return "", 0, err
	}

	// Sort largest regular files first for optimal work-stealing balance across CPU cores.
	type workItem struct {
		idx   int
		entry zipPackEntry
	}
	results := make([]zipCompressedResult, len(entries))
	var work []workItem
	for i, e := range entries {
		if !e.isDir && !e.isLink {
			work = append(work, workItem{idx: i, entry: e})
		}
	}
	sort.Slice(work, func(i, j int) bool {
		return work[i].entry.size > work[j].entry.size
	})

	workers := runtime.NumCPU()
	if workers > len(work) && len(work) > 0 {
		workers = len(work)
	}
	if workers < 1 {
		workers = 1
	}

	workCh := make(chan workItem, len(work))
	for _, w := range work {
		workCh <- w
	}
	close(workCh)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fw, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
			bufPtr := zipCopyBufPool.Get().(*[]byte)
			defer zipCopyBufPool.Put(bufPtr)
			for item := range workCh {
				if ctx.Err() != nil {
					results[item.idx] = zipCompressedResult{err: ctx.Err()}
					continue
				}
				res := compressZipFileEntry(item.entry, fw, *bufPtr)
				results[item.idx] = res
			}
		}()
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			return "", 0, r.err
		}
	}

	out, err := os.OpenFile(destZip, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = out.Close()
			_ = os.Remove(destZip)
		}
	}()

	hasher := sha256.New()
	cw := &countingWriter{w: io.MultiWriter(out, hasher)}
	bw := bufio.NewWriterSize(cw, 512*1024)
	zw := zip.NewWriter(bw)

	for i, e := range entries {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		if e.isDir {
			hdr := &zip.FileHeader{Name: e.zipName, Method: zip.Store}
			hdr.SetMode(e.mode)
			if _, err := zw.CreateHeader(hdr); err != nil {
				return "", 0, err
			}
			continue
		}
		if e.isLink {
			hdr := &zip.FileHeader{Name: e.zipName, Method: zip.Store}
			hdr.SetMode(e.mode)
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				return "", 0, err
			}
			if _, err := io.WriteString(w, e.linkDst); err != nil {
				return "", 0, err
			}
			continue
		}
		r := results[i]
		w, err := zw.CreateRaw(&r.header)
		if err != nil {
			return "", 0, err
		}
		if _, err := w.Write(r.data); err != nil {
			return "", 0, err
		}
		results[i].data = nil // release memory immediately
	}

	if err := zw.Close(); err != nil {
		return "", 0, err
	}
	if err := bw.Flush(); err != nil {
		return "", 0, err
	}
	if err := out.Close(); err != nil {
		return "", 0, err
	}
	committed = true
	return hex.EncodeToString(hasher.Sum(nil)), cw.n, nil
}

func compressZipFileEntry(e zipPackEntry, fw *flate.Writer, copyBuf []byte) zipCompressedResult {
	f, err := os.Open(e.absPath)
	if err != nil {
		return zipCompressedResult{entry: e, err: err}
	}
	defer f.Close()

	var compBuf bytes.Buffer
	// Pre-size reasonably (typical binaries compress to ~35-50%).
	if e.size > 0 {
		est := int(e.size / 2)
		if est < 512 {
			est = 512
		}
		compBuf.Grow(est)
	}
	fw.Reset(&compBuf)
	crc := crc32.NewIEEE()
	var total int64
	for {
		n, rerr := f.Read(copyBuf)
		if n > 0 {
			total += int64(n)
			_, _ = crc.Write(copyBuf[:n])
			if _, werr := fw.Write(copyBuf[:n]); werr != nil {
				return zipCompressedResult{entry: e, err: werr}
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return zipCompressedResult{entry: e, err: rerr}
		}
	}
	if err := fw.Close(); err != nil {
		return zipCompressedResult{entry: e, err: err}
	}
	hdr := zip.FileHeader{
		Name:               e.zipName,
		Method:             zip.Deflate,
		CRC32:              crc.Sum32(),
		CompressedSize64:   uint64(compBuf.Len()),
		UncompressedSize64: uint64(total),
	}
	hdr.SetMode(e.mode)
	return zipCompressedResult{
		entry:     e,
		header:    hdr,
		data:      compBuf.Bytes(),
		rawMethod: zip.Deflate,
	}
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// extractMacOSAppZipParallel validates and extracts a macOS .app zip archive
// in a single pass using parallel multi-core workers, eliminating both the
// double-open overhead and single-threaded /usr/bin/ditto -x -k bottleneck.
// Returns (true, nil) when extracted directly, or (false, nil) if the archive
// contains AppleDouble __MACOSX metadata requiring ditto fallback.
func extractMacOSAppZipParallel(ctx context.Context, archivePath, stageDir string) (handled bool, err error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid release zip archive: %v", err), Err: err}
	}
	defer zr.Close()
	if len(zr.File) == 0 {
		return true, &CheckError{Code: ErrCodeVerifyFailed, Message: "release zip archive is empty"}
	}
	if len(zr.File) > maxAppZipEntries {
		return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release zip archive exceeds maximum entry count (%d)", maxAppZipEntries)}
	}

	type linkTask struct {
		dst    string
		target string
	}
	type fileTask struct {
		zf  *zip.File
		dst string
	}

	var totalUncompressed uint64
	hasAppleDouble := false
	hasLargeDeflate := false
	var dirs []struct {
		dst  string
		mode os.FileMode
	}
	var links []linkTask
	var files []fileTask

	for _, zf := range zr.File {
		cleaned, ok := fetchutil.CleanArchivePath(zf.Name)
		if !ok {
			return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe path %q in release zip archive", zf.Name)}
		}
		if cleaned == "__MACOSX" || strings.HasPrefix(cleaned, "__MACOSX/") {
			hasAppleDouble = true
			continue
		}
		if zf.Method == zip.Deflate && zf.UncompressedSize64 >= 4<<20 {
			hasLargeDeflate = true
		}
		totalUncompressed += zf.UncompressedSize64
		if totalUncompressed > maxAppZipUncompressed {
			return true, &CheckError{Code: ErrCodeVerifyFailed, Message: "release zip archive exceeds maximum uncompressed size"}
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(cleaned))
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 {
			rc, err := zf.Open()
			if err != nil {
				return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid symlink entry %q in release zip: %v", zf.Name, err), Err: err}
			}
			rawLink, readErr := io.ReadAll(io.LimitReader(rc, 4097))
			if _ = rc.Close(); readErr != nil || len(rawLink) > 4096 {
				return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid symlink target for %q in release zip", zf.Name)}
			}
			target := strings.TrimSpace(string(rawLink))
			if target == "" || strings.HasPrefix(target, "/") || strings.ContainsRune(target, '\x00') {
				return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe absolute symlink %q -> %q in release zip", zf.Name, target)}
			}
			if resolved := path.Clean(path.Join(path.Dir(cleaned), strings.ReplaceAll(target, "\\", "/"))); resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
				return true, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("escaping symlink %q -> %q in release zip", zf.Name, target)}
			}
			links = append(links, linkTask{dst: dst, target: target})
			continue
		}
		if zf.FileInfo().IsDir() {
			perm := mode.Perm()
			if perm == 0 {
				perm = 0o755
			}
			dirs = append(dirs, struct {
				dst  string
				mode os.FileMode
			}{dst: dst, mode: perm})
			continue
		}
		if mode&os.ModeType != 0 {
			continue
		}
		files = append(files, fileTask{zf: zf, dst: dst})
	}
	if hasAppleDouble || (runtime.GOOS == "darwin" && hasLargeDeflate) {
		return false, nil
	}

	// Create all directories first (fast, avoids races in parallel file workers).
	dirSet := make(map[string]struct{}, len(dirs)+len(files))
	for _, d := range dirs {
		if err := os.MkdirAll(d.dst, d.mode|0o700); err != nil {
			return true, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		dirSet[d.dst] = struct{}{}
	}
	for _, f := range files {
		p := filepath.Dir(f.dst)
		if _, ok := dirSet[p]; !ok {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return true, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
			}
			dirSet[p] = struct{}{}
		}
	}
	for _, l := range links {
		p := filepath.Dir(l.dst)
		if _, ok := dirSet[p]; !ok {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return true, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
			}
			dirSet[p] = struct{}{}
		}
	}

	// Sort largest files first so big Mach-O binaries run concurrently on separate cores.
	sort.Slice(files, func(i, j int) bool {
		return files[i].zf.UncompressedSize64 > files[j].zf.UncompressedSize64
	})

	workers := runtime.NumCPU()
	if workers > len(files) && len(files) > 0 {
		workers = len(files)
	}
	if workers < 1 {
		workers = 1
	}

	taskCh := make(chan fileTask, len(files))
	for _, f := range files {
		taskCh <- f
	}
	close(taskCh)

	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		errOnce.Do(func() { firstErr = e })
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bufPtr := zipCopyBufPool.Get().(*[]byte)
			defer zipCopyBufPool.Put(bufPtr)
			for task := range taskCh {
				if ctx.Err() != nil {
					setErr(ctx.Err())
					return
				}
				if err := extractSingleZipFile(task.zf, task.dst, *bufPtr); err != nil {
					setErr(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return true, firstErr
	}

	for _, l := range links {
		if err := os.Symlink(l.target, l.dst); err != nil {
			return true, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
	}
	return true, nil
}

func extractSingleZipFile(zf *zip.File, dst string, copyBuf []byte) error {
	rc, err := zf.Open()
	if err != nil {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("open zip entry %q: %v", zf.Name, err), Err: err}
	}
	defer rc.Close()
	perm := zf.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	limit := int64(zf.UncompressedSize64) + 1
	n, copyErr := io.CopyBuffer(out, io.LimitReader(rc, limit), copyBuf)
	closeErr := out.Close()
	if copyErr != nil {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("extract zip entry %q: %v", zf.Name, copyErr), Err: copyErr}
	}
	if uint64(n) > zf.UncompressedSize64 {
		return &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("zip entry %q exceeded declared size", zf.Name)}
	}
	if closeErr != nil {
		return &CheckError{Code: ErrCodeApplyFailed, Message: closeErr.Error(), Err: closeErr}
	}
	return nil
}
