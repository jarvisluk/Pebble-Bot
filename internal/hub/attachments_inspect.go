package hub

import (
	"archive/zip"
	"bot-hub/internal/state"
	"bytes"
	"encoding/csv"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxInspectTextBytes, maxInspectPDFBytes, maxInspectZipEntries, maxInspectCSVColHeader = 2 << 20, 8 << 20, 15, 12

var pdfPageTypeRe, pdfCountRe = regexp.MustCompile(`/Type\s*/Page\b`), regexp.MustCompile(`/Count\s+(\d+)`)

func inspectAttachmentFile(filePath, filename, mimeType, kind string) state.AttachmentMetadata {
	var meta state.AttachmentMetadata
	if kind == "image" {
		if f, err := os.Open(filePath); err == nil {
			if cfg, _, cerr := image.DecodeConfig(f); cerr == nil && cfg.Width > 0 && cfg.Height > 0 {
				meta.Width, meta.Height = cfg.Width, cfg.Height
			}
			_ = f.Close()
		}
		return meta
	}
	ext, baseMIME := strings.ToLower(filepath.Ext(filename)), strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if baseMIME == "application/pdf" || ext == ".pdf" {
		if pages := estimatePDFPages(filePath); pages > 0 {
			meta.PageCount, meta.Summary = pages, fmt.Sprintf("%d pages", pages)
		}
		return meta
	}
	if baseMIME == "application/zip" || ext == ".zip" {
		entries, total := inspectZipEntries(filePath)
		if total > 0 {
			meta.ArchiveEntries, meta.ArchiveCount = entries, total
			preview := strings.Join(entries[:min(len(entries), 5)], ", ")
			if total > 5 {
				meta.Summary = fmt.Sprintf("%d files (%s, ...)", total, preview)
			} else {
				meta.Summary = fmt.Sprintf("%d files (%s)", total, preview)
			}
		}
		return meta
	}
	if baseMIME == "text/csv" || ext == ".csv" || ext == ".tsv" {
		if cols, rows := inspectCSVFile(filePath, ext == ".tsv"); rows > 0 || len(cols) > 0 {
			meta.CSVColumns, meta.CSVRows = cols, rows
			var parts []string
			zzIf(rows > 0, func() { parts = append(parts, fmt.Sprintf("%d rows", rows)) })
			if len(cols) > 0 {
				shown, suffix := cols, ""
				zzIf(len(shown) > 6, func() { shown, suffix = shown[:6], ", ..." })
				parts = append(parts, "cols: "+strings.Join(shown, ", ")+suffix)
			}
			meta.Summary = strings.Join(parts, ", ")
			return meta
		}
	}
	if isLikelyTextAttachment(baseMIME, ext) {
		lines, truncated := countTextLines(filePath)
		if lines > 0 {
			meta.LineCount = lines
			if truncated {
				meta.Summary = fmt.Sprintf("%d+ lines", lines)
			} else {
				meta.Summary = fmt.Sprintf("%d lines", lines)
			}
		}
	}
	return meta
}
func isLikelyTextAttachment(baseMIME, ext string) bool {
	if strings.HasPrefix(baseMIME, "text/") {
		return true
	}
	switch baseMIME {
	case "application/json", "application/xml", "application/javascript", "application/x-yaml", "application/toml":
		return true
	}
	switch ext {
	case ".txt", ".md", ".markdown", ".log", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".js", ".jsx", ".ts", ".tsx", ".go", ".py", ".rs", ".java", ".kt", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp", ".sh", ".zsh", ".bash", ".sql", ".ini", ".conf", ".env", ".diff", ".patch":
		return true
	}
	return false
}
func countTextLines(filePath string) (int, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf := make([]byte, 32*1024)
	var readTotal int64
	lines, sawAny, lastByte, truncated := 0, false, byte(0), false
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if !sawAny {
				if bytes.IndexByte(chunk, 0) >= 0 || !utf8.Valid(trimIncompleteUTF8Tail(chunk)) {
					return 0, false
				}
				sawAny = true
			}
			lines += bytes.Count(chunk, []byte{'\n'})
			lastByte = chunk[n-1]
			readTotal += int64(n)
			if readTotal >= maxInspectTextBytes {
				truncated = true
				break
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			break
		}
	}
	zzIf(sawAny && lastByte != '\n', func() { lines++ })
	return lines, truncated
}
func inspectCSVFile(filePath string, isTSV bool) ([]string, int) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, 0
	}
	defer f.Close()
	lr := io.LimitReader(f, maxInspectTextBytes)
	cr := csv.NewReader(lr)
	cr.FieldsPerRecord, cr.LazyQuotes = -1, true
	zzIf(isTSV, func() { cr.Comma = '\t' })
	header, err := cr.Read()
	if err != nil {
		return nil, 0
	}
	cols := make([]string, 0, min(len(header), maxInspectCSVColHeader))
	for _, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		if h == "" {
			continue
		}
		zzIf(len(h) > 32, func() { h = h[:32] })
		cols = append(cols, h)
		if len(cols) >= maxInspectCSVColHeader {
			break
		}
	}
	rows := 0
	for {
		if _, rerr := cr.Read(); rerr != nil {
			break
		}
		rows++
	}
	return cols, rows
}
func estimatePDFPages(filePath string) int {
	f, err := os.Open(filePath)
	if err != nil {
		return 0
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxInspectPDFBytes))
	if err != nil || len(raw) == 0 {
		return 0
	}
	if matches := pdfPageTypeRe.FindAll(raw, -1); len(matches) > 0 {
		return len(matches)
	}
	best := 0
	for _, m := range pdfCountRe.FindAllSubmatch(raw, -1) {
		if len(m) == 2 {
			var n int
			_, _ = fmt.Sscanf(string(m[1]), "%d", &n)
			zzIf(n > best && n < 100000, func() { best = n })
		}
	}
	return best
}
func inspectZipEntries(filePath string) ([]string, int) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, 0
	}
	defer zr.Close()
	total, entries := 0, make([]string, 0, maxInspectZipEntries)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		total++
		if len(entries) < maxInspectZipEntries {
			name := filepath.ToSlash(strings.TrimSpace(f.Name))
			zzIf(name != "", func() { entries = append(entries, name) })
		}
	}
	return entries, total
}
