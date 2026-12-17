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
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

const (
	parallelFlateMinSize   = 1 << 20 // 1 MiB threshold for multi-core chunked DEFLATE
	parallelFlateChunkSize = 1 << 20 // 1 MiB per independent sync-flushed DEFLATE block
	minDeflateSize         = 256     // tiny files are faster & often smaller as zip.Store
	maxPooledCompBufCap    = 2 << 20 // cap pooled compressed output buffers at 2 MiB
)

var zipFlateWriterPool = sync.Pool{
	New: func() any {
		fw, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
		return fw
	},
}

var zipCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 256*1024)
		return &buf
	},
}

var zipChunkBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, parallelFlateChunkSize)
		return &buf
	},
}

var zipCompBufPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

func getZipCompBuf(est int) *bytes.Buffer {
	b := zipCompBufPool.Get().(*bytes.Buffer)
	b.Reset()
	if est > 0 && b.Cap() < est {
		b.Grow(est)
	}
	return b
}

func putZipCompBuf(b *bytes.Buffer) {
	if b == nil || b.Cap() > maxPooledCompBufCap {
		return
	}
	b.Reset()
	zipCompBufPool.Put(b)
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
	buf       *bytes.Buffer
	chunks    [][]byte
	chunkBufs []*bytes.Buffer
	rawMethod uint16
	err       error
}

func isIncompressibleExt(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".gz", ".zip", ".car", ".icns",
		".woff2", ".mp4", ".mp3", ".m4a", ".aac", ".ogg", ".pdf", ".br", ".zst", ".xz", ".bz2", ".dmg":
		return true
	default:
		return false
	}
}

func gf2MatrixTimes(mat *[32]uint32, vec uint32) uint32 {
	var sum uint32
	for i := 0; vec != 0; i++ {
		if vec&1 != 0 {
			sum ^= mat[i]
		}
		vec >>= 1
	}
	return sum
}

func gf2MatrixSquare(square, mat *[32]uint32) {
	for n := 0; n < 32; n++ {
		square[n] = gf2MatrixTimes(mat, mat[n])
	}
}

func crc32CombineIEEE(crc1, crc2 uint32, len2 int64) uint32 {
	if len2 <= 0 {
		return crc1
	}
	var even, odd [32]uint32
	odd[0] = crc32.IEEE
	row := uint32(1)
	for n := 1; n < 32; n++ {
		odd[n] = row
		row <<= 1
	}
	gf2MatrixSquare(&even, &odd)
	gf2MatrixSquare(&odd, &even)
	for len2 > 0 {
		gf2MatrixSquare(&even, &odd)
		if len2&1 != 0 {
			crc1 = gf2MatrixTimes(&even, crc1)
		}
		len2 >>= 1
		if len2 == 0 {
			break
		}
		gf2MatrixSquare(&odd, &even)
		if len2&1 != 0 {
			crc1 = gf2MatrixTimes(&odd, crc1)
		}
		len2 >>= 1
	}
	return crc1 ^ crc2
}

// packageMacOSAppZipFast packages a .app bundle into destZip using parallel
// multi-core flate.BestSpeed compression (including intra-file chunked RFC 1951
// DEFLATE for large binaries) while computing SHA-256 on the fly in a single
// pass (no second disk read, no slow single-threaded ditto -c -k).
func packageMacOSAppZipFast(ctx context.Context, appPath, destZip string) (sha256Hex string, size int64, err error) {
	parentDir := filepath.Dir(filepath.Clean(appPath))
	entries := make([]zipPackEntry, 0, 128)
	err = filepath.WalkDir(appPath, func(p string, d fs.DirEntry, werr error) error {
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
		typ := d.Type()
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if typ&os.ModeSymlink != 0 {
			dst, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entries = append(entries, zipPackEntry{
				absPath: p,
				zipName: zipName,
				mode:    info.Mode(),
				modTime: info.ModTime().Unix(),
				isLink:  true,
				linkDst: dst,
				size:    int64(len(dst)),
			})
			return nil
		}
		if d.IsDir() {
			if !strings.HasSuffix(zipName, "/") {
				zipName += "/"
			}
			entries = append(entries, zipPackEntry{
				absPath: p,
				zipName: zipName,
				mode:    info.Mode(),
				modTime: info.ModTime().Unix(),
				isDir:   true,
			})
			return nil
		}
		if !typ.IsRegular() {
			return nil
		}
		entries = append(entries, zipPackEntry{
			absPath: p,
			zipName: zipName,
			mode:    info.Mode(),
			modTime: info.ModTime().Unix(),
			size:    info.Size(),
		})
		return nil
	})
	if err != nil {
		return "", 0, err
	}

	type chunkWork struct {
		entryIdx int
		chunkIdx int
		offset   int64
		length   int64
		isLast   bool
		file     *os.File
	}
	type chunkOut struct {
		buf *bytes.Buffer
		crc uint32
		n   int64
		err error
	}
	type smallWork struct {
		idx   int
		entry zipPackEntry
	}

	results := make([]zipCompressedResult, len(entries))
	var (
		smallItems []smallWork
		chunkItems []chunkWork
		openFiles  []*os.File
		largeOuts  = make(map[int][]chunkOut)
	)
	defer func() {
		for _, f := range openFiles {
			_ = f.Close()
		}
		for i := range results {
			if results[i].buf != nil {
				putZipCompBuf(results[i].buf)
				results[i].buf = nil
			}
			for ci, cb := range results[i].chunkBufs {
				if cb != nil {
					putZipCompBuf(cb)
					results[i].chunkBufs[ci] = nil
				}
			}
		}
		for _, outs := range largeOuts {
			for i := range outs {
				if outs[i].buf != nil {
					putZipCompBuf(outs[i].buf)
					outs[i].buf = nil
				}
			}
		}
	}()

	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}

	for i, e := range entries {
		if e.isDir || e.isLink {
			continue
		}
		if workers > 1 && e.size >= parallelFlateMinSize && !isIncompressibleExt(e.zipName) {
			f, oerr := os.Open(e.absPath)
			if oerr != nil {
				return "", 0, oerr
			}
			openFiles = append(openFiles, f)
			numChunks := int((e.size + parallelFlateChunkSize - 1) / parallelFlateChunkSize)
			largeOuts[i] = make([]chunkOut, numChunks)
			for c := 0; c < numChunks; c++ {
				off := int64(c) * parallelFlateChunkSize
				length := int64(parallelFlateChunkSize)
				if off+length > e.size {
					length = e.size - off
				}
				chunkItems = append(chunkItems, chunkWork{
					entryIdx: i,
					chunkIdx: c,
					offset:   off,
					length:   length,
					isLast:   c == numChunks-1,
					file:     f,
				})
			}
		} else {
			smallItems = append(smallItems, smallWork{idx: i, entry: e})
		}
	}

	sort.Slice(smallItems, func(i, j int) bool {
		return smallItems[i].entry.size > smallItems[j].entry.size
	})

	totalTasks := len(chunkItems) + len(smallItems)
	if workers > totalTasks && totalTasks > 0 {
		workers = totalTasks
	}

	type unifiedTask struct {
		isChunk bool
		chunk   chunkWork
		small   smallWork
	}
	taskCh := make(chan unifiedTask, totalTasks)
	for _, cw := range chunkItems {
		taskCh <- unifiedTask{isChunk: true, chunk: cw}
	}
	for _, sw := range smallItems {
		taskCh <- unifiedTask{isChunk: false, small: sw}
	}
	close(taskCh)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fw := zipFlateWriterPool.Get().(*flate.Writer)
			defer func() {
				fw.Reset(io.Discard)
				zipFlateWriterPool.Put(fw)
			}()
			copyBufPtr := zipCopyBufPool.Get().(*[]byte)
			defer zipCopyBufPool.Put(copyBufPtr)
			var chunkBufPtr *[]byte
			defer func() {
				if chunkBufPtr != nil {
					zipChunkBufPool.Put(chunkBufPtr)
				}
			}()
			for task := range taskCh {
				if ctx.Err() != nil {
					if task.isChunk {
						largeOuts[task.chunk.entryIdx][task.chunk.chunkIdx] = chunkOut{err: ctx.Err()}
					} else {
						results[task.small.idx] = zipCompressedResult{err: ctx.Err()}
					}
					continue
				}
				if task.isChunk {
					if chunkBufPtr == nil {
						chunkBufPtr = zipChunkBufPool.Get().(*[]byte)
					}
					raw := (*chunkBufPtr)[:task.chunk.length]
					n, rerr := task.chunk.file.ReadAt(raw, task.chunk.offset)
					if rerr != nil && !errors.Is(rerr, io.EOF) {
						largeOuts[task.chunk.entryIdx][task.chunk.chunkIdx] = chunkOut{err: rerr}
						continue
					}
					raw = raw[:n]
					crc := crc32.ChecksumIEEE(raw)
					compBuf := getZipCompBuf(n/2 + 64)
					fw.Reset(compBuf)
					if _, werr := fw.Write(raw); werr != nil {
						putZipCompBuf(compBuf)
						largeOuts[task.chunk.entryIdx][task.chunk.chunkIdx] = chunkOut{err: werr}
						continue
					}
					var ferr error
					if task.chunk.isLast {
						ferr = fw.Close()
					} else {
						ferr = fw.Flush()
					}
					if ferr != nil {
						putZipCompBuf(compBuf)
						largeOuts[task.chunk.entryIdx][task.chunk.chunkIdx] = chunkOut{err: ferr}
						continue
					}
					largeOuts[task.chunk.entryIdx][task.chunk.chunkIdx] = chunkOut{
						buf: compBuf,
						crc: crc,
						n:   int64(n),
					}
				} else {
					results[task.small.idx] = compressZipFileEntry(task.small.entry, fw, *copyBufPtr)
				}
			}
		}()
	}
	wg.Wait()

	// Assemble chunked results into zipCompressedResult entries.
	for entryIdx, outs := range largeOuts {
		e := entries[entryIdx]
		chunks := make([][]byte, len(outs))
		chunkBufs := make([]*bytes.Buffer, len(outs))
		var (
			combinedCRC uint32
			totalUncomp int64
			totalComp   uint64
		)
		for ci := range outs {
			o := &outs[ci]
			if o.err != nil {
				return "", 0, o.err
			}
			if ci == 0 {
				combinedCRC = o.crc
			} else {
				combinedCRC = crc32CombineIEEE(combinedCRC, o.crc, o.n)
			}
			totalUncomp += o.n
			data := o.buf.Bytes()
			totalComp += uint64(len(data))
			chunks[ci] = data
			chunkBufs[ci] = o.buf
			o.buf = nil
		}
		hdr := zip.FileHeader{
			Name:               e.zipName,
			Method:             zip.Deflate,
			CRC32:              combinedCRC,
			CompressedSize64:   totalComp,
			UncompressedSize64: uint64(totalUncomp),
		}
		hdr.SetMode(e.mode)
		results[entryIdx] = zipCompressedResult{
			entry:     e,
			header:    hdr,
			chunks:    chunks,
			chunkBufs: chunkBufs,
			rawMethod: zip.Deflate,
		}
	}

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
		if len(r.chunks) > 0 {
			for ci, ch := range r.chunks {
				if _, err := w.Write(ch); err != nil {
					return "", 0, err
				}
				r.chunks[ci] = nil
				if ci < len(r.chunkBufs) && r.chunkBufs[ci] != nil {
					putZipCompBuf(r.chunkBufs[ci])
					r.chunkBufs[ci] = nil
				}
			}
			results[i].chunks = nil
			results[i].chunkBufs = nil
		} else {
			if len(r.data) > 0 {
				if _, err := w.Write(r.data); err != nil {
					return "", 0, err
				}
			}
			results[i].data = nil // release memory immediately
			if results[i].buf != nil {
				putZipCompBuf(results[i].buf)
				results[i].buf = nil
			}
		}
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
	if e.size == 0 {
		hdr := zip.FileHeader{
			Name:   e.zipName,
			Method: zip.Store,
		}
		hdr.SetMode(e.mode)
		return zipCompressedResult{
			entry:     e,
			header:    hdr,
			rawMethod: zip.Store,
		}
	}
	if e.size <= minDeflateSize || isIncompressibleExt(e.zipName) {
		raw, err := os.ReadFile(e.absPath)
		if err != nil {
			return zipCompressedResult{entry: e, err: err}
		}
		hdr := zip.FileHeader{
			Name:               e.zipName,
			Method:             zip.Store,
			CRC32:              crc32.ChecksumIEEE(raw),
			CompressedSize64:   uint64(len(raw)),
			UncompressedSize64: uint64(len(raw)),
		}
		hdr.SetMode(e.mode)
		return zipCompressedResult{
			entry:     e,
			header:    hdr,
			data:      raw,
			rawMethod: zip.Store,
		}
	}

	f, err := os.Open(e.absPath)
	if err != nil {
		return zipCompressedResult{entry: e, err: err}
	}
	defer f.Close()

	// Fast path for small compressible files fitting in copyBuf (<= 256 KiB):
	// single read, zero crc32.NewIEEE() heap alloc, and automatic zip.Store
	// fallback if DEFLATE expands the payload.
	if e.size <= int64(len(copyBuf)) {
		total := 0
		for total < len(copyBuf) {
			n, rerr := f.Read(copyBuf[total:])
			total += n
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				return zipCompressedResult{entry: e, err: rerr}
			}
		}
		// Only take single-shot path if we reached EOF within copyBuf.
		var extra [1]byte
		en, eerr := f.Read(extra[:])
		if en == 0 && errors.Is(eerr, io.EOF) {
			raw := copyBuf[:total]
			sum := crc32.ChecksumIEEE(raw)
			est := total/2 + 64
			if est < 512 {
				est = 512
			}
			compBuf := getZipCompBuf(est)
			fw.Reset(compBuf)
			if _, werr := fw.Write(raw); werr != nil {
				putZipCompBuf(compBuf)
				return zipCompressedResult{entry: e, err: werr}
			}
			if cerr := fw.Close(); cerr != nil {
				putZipCompBuf(compBuf)
				return zipCompressedResult{entry: e, err: cerr}
			}
			if compBuf.Len() >= total {
				putZipCompBuf(compBuf)
				stored := make([]byte, total)
				copy(stored, raw)
				hdr := zip.FileHeader{
					Name:               e.zipName,
					Method:             zip.Store,
					CRC32:              sum,
					CompressedSize64:   uint64(total),
					UncompressedSize64: uint64(total),
				}
				hdr.SetMode(e.mode)
				return zipCompressedResult{
					entry:     e,
					header:    hdr,
					data:      stored,
					rawMethod: zip.Store,
				}
			}
			hdr := zip.FileHeader{
				Name:               e.zipName,
				Method:             zip.Deflate,
				CRC32:              sum,
				CompressedSize64:   uint64(compBuf.Len()),
				UncompressedSize64: uint64(total),
			}
			hdr.SetMode(e.mode)
			return zipCompressedResult{
				entry:     e,
				header:    hdr,
				data:      compBuf.Bytes(),
				buf:       compBuf,
				rawMethod: zip.Deflate,
			}
		}
		if _, serr := f.Seek(0, io.SeekStart); serr != nil {
			return zipCompressedResult{entry: e, err: serr}
		}
	}

	est := int(e.size / 2)
	if est < 512 {
		est = 512
	}
	compBuf := getZipCompBuf(est)
	fw.Reset(compBuf)
	crc := crc32.NewIEEE()
	var total int64
	for {
		n, rerr := f.Read(copyBuf)
		if n > 0 {
			total += int64(n)
			_, _ = crc.Write(copyBuf[:n])
			if _, werr := fw.Write(copyBuf[:n]); werr != nil {
				putZipCompBuf(compBuf)
				return zipCompressedResult{entry: e, err: werr}
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			putZipCompBuf(compBuf)
			return zipCompressedResult{entry: e, err: rerr}
		}
	}
	if err := fw.Close(); err != nil {
		putZipCompBuf(compBuf)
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
		buf:       compBuf,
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
