package hub

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	xlsxMIMEType           = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	maxXlsxFileBytes       = 20 << 20 // 20 MiB compressed .xlsx archive cap
	maxXlsxEntryBytes      = 32 << 20 // 32 MiB per decompressed XML entry cap (zip bomb guard)
	maxXlsxSheets          = 50
	defaultXlsxMaxRows     = 500
	fullXlsxMaxRows        = 2000
	maxXlsxCols            = 100
	maxXlsxCellRunes       = 1000
	maxXlsxSharedStrings   = 200000
)

// XlsxWorkbook is the lightweight parsed JSON representation of an .xlsx file
// consumed directly by Web, Apple, and Android previewers.
type XlsxWorkbook struct {
	Sheets     []XlsxSheet `json:"sheets"`
	SheetCount int         `json:"sheetCount"`
	Truncated  bool        `json:"truncated,omitempty"`
}

// XlsxSheet represents a single worksheet grid inside an XlsxWorkbook.
type XlsxSheet struct {
	Name      string     `json:"name"`
	Rows      [][]string `json:"rows"`
	TotalRows int        `json:"totalRows"`
	TotalCols int        `json:"totalCols"`
	Truncated bool       `json:"truncated,omitempty"`
}

func isXlsxExt(ext string) bool {
	return strings.EqualFold(strings.TrimSpace(ext), ".xlsx")
}

func isXlsxFile(name, mimeType string) bool {
	if isXlsxExt(filepath.Ext(name)) {
		return true
	}
	base := mimeBaseType(mimeType)
	return base == xlsxMIMEType || base == "application/vnd.ms-excel.sheet.macroenabled.12"
}

// ParseXlsxFile parses an .xlsx archive from disk into a bounded XlsxWorkbook.
func ParseXlsxFile(filePath string, maxRows, maxCols int) (*XlsxWorkbook, error) {
	if maxRows <= 0 {
		maxRows = defaultXlsxMaxRows
	}
	if maxRows > fullXlsxMaxRows {
		maxRows = fullXlsxMaxRows
	}
	if maxCols <= 0 || maxCols > maxXlsxCols {
		maxCols = maxXlsxCols
	}
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, fmt.Errorf("open xlsx archive: %w", err)
	}
	defer zr.Close()
	return parseXlsxZip(&zr.Reader, maxRows, maxCols)
}

func parseXlsxZip(zr *zip.Reader, maxRows, maxCols int) (*XlsxWorkbook, error) {
	filesByPath := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		norm := normalizeZipEntryPath(f.Name)
		if norm != "" {
			filesByPath[norm] = f
		}
	}

	sharedStrings, err := readXlsxSharedStrings(filesByPath["xl/sharedstrings.xml"])
	if err != nil {
		return nil, err
	}
	dateStyles := readXlsxDateStyles(filesByPath["xl/styles.xml"])
	sheetSpecs := resolveXlsxSheetSpecs(filesByPath)
	if len(sheetSpecs) == 0 {
		return nil, errors.New("xlsx archive contains no worksheets")
	}

	wb := &XlsxWorkbook{
		SheetCount: len(sheetSpecs),
	}
	limitSheets := len(sheetSpecs)
	if limitSheets > maxXlsxSheets {
		limitSheets = maxXlsxSheets
		wb.Truncated = true
	}
	wb.Sheets = make([]XlsxSheet, 0, limitSheets)
	for i := 0; i < limitSheets; i++ {
		spec := sheetSpecs[i]
		zf := filesByPath[spec.zipPath]
		if zf == nil {
			continue
		}
		sh, serr := parseXlsxWorksheet(zf, spec.name, sharedStrings, dateStyles, maxRows, maxCols)
		if serr != nil {
			return nil, serr
		}
		if sh.Truncated {
			wb.Truncated = true
		}
		wb.Sheets = append(wb.Sheets, sh)
	}
	if len(wb.Sheets) == 0 {
		return nil, errors.New("xlsx archive contains no readable worksheets")
	}
	return wb, nil
}

func normalizeZipEntryPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	s = strings.TrimPrefix(s, "/")
	if s == "" {
		return ""
	}
	clean := path.Clean(s)
	if clean == "." || strings.HasPrefix(clean, "../") {
		return ""
	}
	return strings.ToLower(clean)
}

type xlsxSheetSpec struct {
	name    string
	zipPath string
}

type xlsxWorkbookXML struct {
	Sheets []struct {
		Name  string `xml:"name,attr"`
		RelID string `xml:"id,attr"`
	} `xml:"sheets>sheet"`
}

type xlsxRelsXML struct {
	Relationships []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
		Type   string `xml:"Type,attr"`
	} `xml:"Relationship"`
}

func openZipEntryBounded(zf *zip.File) (io.ReadCloser, error) {
	if zf == nil {
		return nil, nil
	}
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	return &boundedReadCloser{rc: rc, lr: io.LimitReader(rc, maxXlsxEntryBytes+1)}, nil
}

type boundedReadCloser struct {
	rc   io.ReadCloser
	lr   io.Reader
	read int64
}

func (b *boundedReadCloser) Read(p []byte) (int, error) {
	n, err := b.lr.Read(p)
	b.read += int64(n)
	if b.read > maxXlsxEntryBytes {
		return 0, errors.New("xlsx xml entry exceeds size limit")
	}
	return n, err
}

func (b *boundedReadCloser) Close() error {
	return b.rc.Close()
}

func resolveXlsxSheetSpecs(files map[string]*zip.File) []xlsxSheetSpec {
	relTargets := make(map[string]string)
	if relFile := files["xl/_rels/workbook.xml.rels"]; relFile != nil {
		if rc, err := openZipEntryBounded(relFile); err == nil && rc != nil {
			var rels xlsxRelsXML
			if xml.NewDecoder(rc).Decode(&rels) == nil {
				for _, r := range rels.Relationships {
					target := strings.TrimSpace(r.Target)
					if target == "" {
						continue
					}
					if strings.HasPrefix(target, "/") {
						relTargets[r.ID] = normalizeZipEntryPath(target)
					} else {
						relTargets[r.ID] = normalizeZipEntryPath("xl/" + target)
					}
				}
			}
			_ = rc.Close()
		}
	}

	var specs []xlsxSheetSpec
	if wbFile := files["xl/workbook.xml"]; wbFile != nil {
		if rc, err := openZipEntryBounded(wbFile); err == nil && rc != nil {
			var wb xlsxWorkbookXML
			if xml.NewDecoder(rc).Decode(&wb) == nil {
				for idx, sh := range wb.Sheets {
					target := relTargets[sh.RelID]
					if target == "" {
						target = fmt.Sprintf("xl/worksheets/sheet%d.xml", idx+1)
					}
					if files[target] == nil {
						continue
					}
					name := strings.TrimSpace(sh.Name)
					if name == "" {
						name = fmt.Sprintf("Sheet%d", idx+1)
					}
					specs = append(specs, xlsxSheetSpec{name: name, zipPath: target})
				}
			}
			_ = rc.Close()
		}
	}
	if len(specs) > 0 {
		return specs
	}

	// Fallback: discover xl/worksheets/sheet*.xml directly.
	var paths []string
	for p := range files {
		if strings.HasPrefix(p, "xl/worksheets/") && strings.HasSuffix(p, ".xml") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for idx, p := range paths {
		specs = append(specs, xlsxSheetSpec{
			name:    fmt.Sprintf("Sheet%d", idx+1),
			zipPath: p,
		})
	}
	return specs
}

func readXlsxSharedStrings(zf *zip.File) ([]string, error) {
	if zf == nil {
		return nil, nil
	}
	rc, err := openZipEntryBounded(zf)
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var out []string
	inSI := false
	inT := false
	var cur strings.Builder
	for {
		tok, derr := dec.Token()
		if errors.Is(derr, io.EOF) {
			break
		}
		if derr != nil {
			return nil, fmt.Errorf("parse xlsx sharedStrings: %w", derr)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				if inSI {
					if len(out) < maxXlsxSharedStrings {
						out = append(out, truncateXlsxCell(cur.String()))
					}
					inSI = false
				}
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return out, nil
}

// readXlsxDateStyles returns a map of cellXfs style index -> true if the style
// represents an Excel date/time number format.
func readXlsxDateStyles(zf *zip.File) map[int]bool {
	if zf == nil {
		return nil
	}
	rc, err := openZipEntryBounded(zf)
	if err != nil {
		return nil
	}
	defer rc.Close()

	type numFmt struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	}
	type xf struct {
		NumFmtID int `xml:"numFmtId,attr"`
	}
	type stylesXML struct {
		NumFmts []numFmt `xml:"numFmts>numFmt"`
		CellXfs []xf     `xml:"cellXfs>xf"`
	}
	var st stylesXML
	if xml.NewDecoder(rc).Decode(&st) != nil {
		return nil
	}
	customDateFmt := make(map[int]bool, len(st.NumFmts))
	for _, nf := range st.NumFmts {
		if looksLikeExcelDateFormat(nf.Code) {
			customDateFmt[nf.ID] = true
		}
	}
	dateStyles := make(map[int]bool)
	for idx, x := range st.CellXfs {
		if isBuiltinExcelDateFmtID(x.NumFmtID) || customDateFmt[x.NumFmtID] {
			dateStyles[idx] = true
		}
	}
	return dateStyles
}

func isBuiltinExcelDateFmtID(id int) bool {
	return (id >= 14 && id <= 22) || (id >= 27 && id <= 36) || (id >= 45 && id <= 47) || (id >= 50 && id <= 58)
}

func looksLikeExcelDateFormat(code string) bool {
	if code == "" {
		return false
	}
	// Strip quoted literals and bracketed locale/color tokens before checking date specifiers.
	var b strings.Builder
	inQuote := false
	inBracket := false
	for i := 0; i < len(code); i++ {
		c := code[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if inQuote {
			continue
		}
		if c == '[' {
			inBracket = true
			continue
		}
		if c == ']' {
			inBracket = false
			continue
		}
		if inBracket {
			continue
		}
		if c == '\\' && i+1 < len(code) {
			i++
			continue
		}
		b.WriteByte(c)
	}
	s := strings.ToLower(b.String())
	return strings.ContainsAny(s, "ydh") && (strings.Contains(s, "yy") || strings.Contains(s, "mm") || strings.Contains(s, "dd") || strings.Contains(s, "hh") || strings.Contains(s, "ss"))
}

func formatExcelSerialDate(raw string) (string, bool) {
	val, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 1 || val > 2958465 {
		return "", false
	}
	// Excel 1900 date system (with the historic 1900-02-29 leap year bug offset).
	days := int(math.Floor(val))
	frac := val - float64(days)
	if days >= 60 {
		days-- // adjust for non-existent 1900-02-29
	}
	base := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
	secs := int(math.Round(frac * 86400))
	if secs <= 0 {
		return base.Format("2006-01-02"), true
	}
	t := base.Add(time.Duration(secs) * time.Second)
	return t.Format("2006-01-02 15:04:05"), true
}

func parseExcelColIndex(cellRef string) int {
	col := 0
	seen := false
	for i := 0; i < len(cellRef); i++ {
		c := cellRef[i]
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
			seen = true
		} else if c >= 'a' && c <= 'z' {
			col = col*26 + int(c-'a'+1)
			seen = true
		} else {
			break
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

func truncateXlsxCell(s string) string {
	if len(s) <= maxXlsxCellRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxXlsxCellRunes {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

func parseXlsxWorksheet(zf *zip.File, name string, sharedStrings []string, dateStyles map[int]bool, maxRows, maxCols int) (XlsxSheet, error) {
	rc, err := openZipEntryBounded(zf)
	if err != nil {
		return XlsxSheet{}, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var (
		rows        [][]string
		totalRows   int
		totalCols   int
		truncated   bool
		inRow       bool
		rowCells    map[int]string
		rowMaxCol   int
		nextAutoCol int
		inCell      bool
		cellType    string
		cellStyle   int
		cellCol     int
		inV         bool
		inIS        bool
		inT         bool
		valBuf      strings.Builder
	)

	for {
		tok, derr := dec.Token()
		if errors.Is(derr, io.EOF) {
			break
		}
		if derr != nil {
			return XlsxSheet{}, fmt.Errorf("parse xlsx sheet %q: %w", name, derr)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow = true
				totalRows++
				rowCells = nil
				rowMaxCol = -1
				nextAutoCol = 0
				if len(rows) < maxRows {
					rowCells = make(map[int]string, 8)
				} else {
					truncated = true
				}
			case "c":
				if !inRow {
					continue
				}
				inCell = true
				cellType = ""
				cellStyle = -1
				cellCol = -1
				valBuf.Reset()
				for _, attr := range t.Attr {
					switch attr.Name.Local {
					case "r":
						cellCol = parseExcelColIndex(attr.Value)
					case "t":
						cellType = attr.Value
					case "s":
						if idx, perr := strconv.Atoi(attr.Value); perr == nil {
							cellStyle = idx
						}
					}
				}
				if cellCol < 0 {
					cellCol = nextAutoCol
				}
				nextAutoCol = cellCol + 1
				if cellCol+1 > totalCols {
					totalCols = cellCol + 1
				}
				if cellCol >= maxCols {
					truncated = true
				}
			case "v":
				if inCell {
					inV = true
				}
			case "is":
				if inCell {
					inIS = true
				}
			case "t":
				if inCell && inIS {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "is":
				inIS = false
			case "c":
				if inCell {
					if rowCells != nil && cellCol >= 0 && cellCol < maxCols {
						raw := valBuf.String()
						text := decodeXlsxCellValue(raw, cellType, cellStyle, sharedStrings, dateStyles)
						if text != "" {
							rowCells[cellCol] = text
							if cellCol > rowMaxCol {
								rowMaxCol = cellCol
							}
						}
					}
					inCell = false
				}
			case "row":
				if inRow {
					if rowCells != nil {
						if rowMaxCol >= 0 {
							line := make([]string, rowMaxCol+1)
							for cIdx, v := range rowCells {
								line[cIdx] = v
							}
							rows = append(rows, line)
						} else {
							rows = append(rows, []string{})
						}
					}
					inRow = false
				}
			}
		case xml.CharData:
			if inCell && (inV || (inIS && inT)) {
				valBuf.Write(t)
			}
		}
	}

	// Trim trailing completely empty rows.
	for len(rows) > 0 && len(rows[len(rows)-1]) == 0 {
		rows = rows[:len(rows)-1]
	}
	if totalCols > maxCols {
		truncated = true
	}
	return XlsxSheet{
		Name:      name,
		Rows:      rows,
		TotalRows: totalRows,
		TotalCols: totalCols,
		Truncated: truncated,
	}, nil
}

func decodeXlsxCellValue(raw, cellType string, cellStyle int, sharedStrings []string, dateStyles map[int]bool) string {
	switch cellType {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || idx < 0 || idx >= len(sharedStrings) {
			return ""
		}
		return sharedStrings[idx]
	case "inlineStr", "str", "e":
		return truncateXlsxCell(raw)
	case "b":
		if strings.TrimSpace(raw) == "1" {
			return "TRUE"
		}
		return "FALSE"
	default:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		if cellStyle >= 0 && dateStyles[cellStyle] {
			if formatted, ok := formatExcelSerialDate(trimmed); ok {
				return formatted
			}
		}
		return truncateXlsxCell(trimmed)
	}
}
