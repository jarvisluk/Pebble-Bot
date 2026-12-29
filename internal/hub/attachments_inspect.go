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
	"strings"
	"unicode/utf8"
)

const maxInspectTextBytes, maxInspectPDFBytes, maxInspectZipEntries, maxInspectCSVColHeader = 2 << 20, 8 << 20, 15, 12

var (
	pdfTypeTokenBytes  = []byte("/Type")
	pdfPageTokenBytes  = []byte("/Page")
	pdfCountTokenBytes = []byte("/Count")
)

func isPDFRegexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isPDFWordByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

// countPDFPageTypeTokens matches `/Type\s*/Page\b` without regexp overhead or allocations.
func countPDFPageTypeTokens(raw []byte) int {
	count := 0
	for off := 0; off < len(raw); {
		idx := bytes.Index(raw[off:], pdfTypeTokenBytes)
		if idx < 0 {
			break
		}
		p := off + idx + len(pdfTypeTokenBytes)
		for p < len(raw) && isPDFRegexSpace(raw[p]) {
			p++
		}
		if p+len(pdfPageTokenBytes) <= len(raw) && bytes.Equal(raw[p:p+len(pdfPageTokenBytes)], pdfPageTokenBytes) {
			after := p + len(pdfPageTokenBytes)
			if after == len(raw) || !isPDFWordByte(raw[after]) {
				count++
				off = after
				continue
			}
		}
		off = off + idx + len(pdfTypeTokenBytes)
	}
	return count
}

// maxPDFCountToken matches `/Count\s+(\d+)` and returns the maximum valid count (< 100000).
func maxPDFCountToken(raw []byte) int {
	best := 0
	for off := 0; off < len(raw); {
		idx := bytes.Index(raw[off:], pdfCountTokenBytes)
		if idx < 0 {
			break
		}
		p := off + idx + len(pdfCountTokenBytes)
		wsStart := p
		for p < len(raw) && isPDFRegexSpace(raw[p]) {
			p++
		}
		if p > wsStart && p < len(raw) && raw[p] >= '0' && raw[p] <= '9' {
			n := 0
			overflow := false
			for p < len(raw) && raw[p] >= '0' && raw[p] <= '9' {
				if !overflow {
					n = n*10 + int(raw[p]-'0')
					if n >= 100000 {
						overflow = true
					}
				}
				p++
			}
			if !overflow && n > best && n < 100000 {
				best = n
			}
			off = p
			continue
		}
		off = off + idx + len(pdfCountTokenBytes)
	}
	return best
}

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
	rawBaseMIME, _, _ := strings.Cut(mimeType, ";")
	ext, baseMIME := strings.ToLower(filepath.Ext(filename)), strings.ToLower(strings.TrimSpace(rawBaseMIME))
	if baseMIME == "application/pdf" || ext == ".pdf" {
		if pages := estimatePDFPages(filePath); pages > 0 {
			meta.PageCount, meta.Summary = pages, fmt.Sprintf("%d pages", pages)
		}
		return meta
	}
	if baseMIME == "application/zip" || ext == ".zip" {
		if entries, total := inspectZipEntries(filePath); total > 0 {
			meta.ArchiveEntries, meta.ArchiveCount = entries, total
			if preview := strings.Join(entries[:min(len(entries), 5)], ", "); total > 5 {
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
		if lines, truncated := countTextLines(filePath); lines > 0 {
			if meta.LineCount = lines; truncated {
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
	case ".txt", ".md", ".markdown", ".mdx", ".log", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".xml", ".html", ".css", ".js", ".jsx", ".ts", ".tsx", ".go", ".py", ".rs", ".java", ".kt", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp", ".sh", ".zsh", ".bash", ".sql", ".ini", ".conf", ".env", ".diff", ".patch":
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
		if h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")); h == "" {
			continue
		}
		zzIf(len(h) > 32, func() { h = h[:32] })
		if cols = append(cols, h); len(cols) >= maxInspectCSVColHeader {
			break
		}
	}
	cr.ReuseRecord = true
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
	if n := countPDFPageTypeTokens(raw); n > 0 {
		return n
	}
	return maxPDFCountToken(raw)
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
