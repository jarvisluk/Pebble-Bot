package hub

import (
	"archive/zip"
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

	"bot-hub/internal/state"
)

const (
	maxInspectTextBytes    = 2 << 20
	maxInspectPDFBytes     = 8 << 20
	maxInspectZipEntries   = 15
	maxInspectCSVColHeader = 12
)

var (
	pdfPageTypeRe = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfCountRe    = regexp.MustCompile(`/Count\s+(\d+)`)
)

func inspectAttachmentFile(filePath, filename, mimeType, kind string) state.AttachmentMetadata {
	var meta state.AttachmentMetadata
	if kind == "image" {
		if f, err := os.Open(filePath); err == nil {
			if cfg, _, cerr := image.DecodeConfig(f); cerr == nil && cfg.Width > 0 && cfg.Height > 0 {
				meta.Width = cfg.Width
				meta.Height = cfg.Height
			}
			_ = f.Close()
		}
		return meta
	}

	ext := strings.ToLower(filepath.Ext(filename))
	baseMIME := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))

	if baseMIME == "application/pdf" || ext == ".pdf" {
		if pages := estimatePDFPages(filePath); pages > 0 {
			meta.PageCount = pages
			meta.Summary = fmt.Sprintf("%d pages", pages)
		}
		return meta
	}

	if baseMIME == "application/zip" || ext == ".zip" {
		entries, total := inspectZipEntries(filePath)
		if total > 0 {
			meta.ArchiveEntries = entries
			meta.ArchiveCount = total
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
		cols, rows := inspectCSVFile(filePath, ext == ".tsv")
		if rows > 0 || len(cols) > 0 {
			meta.CSVColumns = cols
			meta.CSVRows = rows
			var parts []string
			if rows > 0 {
				parts = append(parts, fmt.Sprintf("%d rows", rows))
			}
			if len(cols) > 0 {
				shown := cols
				suffix := ""
				if len(shown) > 6 {
					shown = shown[:6]
					suffix = ", ..."
				}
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
	case ".txt", ".md", ".markdown", ".log", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".xml", ".html", ".css",
		".js", ".jsx", ".ts", ".tsx", ".go", ".py", ".rs", ".java", ".kt", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp",
		".sh", ".zsh", ".bash", ".sql", ".ini", ".conf", ".env", ".diff", ".patch":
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
	lines := 0
	sawAny := false
	lastByte := byte(0)
	truncated := false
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
	if sawAny && lastByte != '\n' {
		lines++
	}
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
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	if isTSV {
		cr.Comma = '\t'
	}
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
		if len(h) > 32 {
			h = h[:32]
		}
		cols = append(cols, h)
		if len(cols) >= maxInspectCSVColHeader {
			break
		}
	}
	rows := 0
	for {
		_, rerr := cr.Read()
		if rerr != nil {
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
			if n > best && n < 100000 {
				best = n
			}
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
	total := 0
	entries := make([]string, 0, maxInspectZipEntries)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		total++
		if len(entries) < maxInspectZipEntries {
			name := filepath.ToSlash(strings.TrimSpace(f.Name))
			if name != "" {
				entries = append(entries, name)
			}
		}
	}
	return entries, total
}
