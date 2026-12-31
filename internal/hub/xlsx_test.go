package hub

import (
	"archive/zip"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newWorkspaceFilesTestHub(t *testing.T) (*Hub, string) {
	t.Helper()
	root := t.TempDir()
	wsDir := filepath.Join(root, "workspaces", "alpha")
	sharedDir := filepath.Join(root, "workspaces", "_shared")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatalf("mkdir shared: %v", err)
	}
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	msgStore, err := state.NewMessageStore(filepath.Join(root, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   sharedDir,
		StateFile:   filepath.Join(root, "state", "hub.db"),
		MessagesDir: filepath.Join(root, "messages"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: wsDir, Harness: "opencode"},
		},
	}
	h := New(cfg, st, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h, wsDir
}

func buildTestXlsx(t *testing.T, outPath string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create xlsx: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func sampleMultiSheetEntries() map[string]string {
	return map[string]string{
		"xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Summary" sheetId="1" r:id="rId1"/>
    <sheet name="Details" sheetId="2" r:id="rId2"/>
  </sheets>
</workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml"/>
</Relationships>`,
		"xl/sharedStrings.xml": `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="4" uniqueCount="4">
  <si><t>Metric</t></si>
  <si><t>Value</t></si>
  <si><r><t>Q4 </t></r><r><t>Revenue</t></r></si>
  <si><t>Date</t></si>
</sst>`,
		"xl/styles.xml": `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="1">
    <numFmt numFmtId="164" formatCode="yyyy-mm-dd"/>
  </numFmts>
  <cellXfs count="2">
    <xf numFmtId="0"/>
    <xf numFmtId="164"/>
  </cellXfs>
</styleSheet>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="s"><v>0</v></c>
      <c r="B1" t="s"><v>1</v></c>
      <c r="C1" t="s"><v>3</v></c>
      <c r="D1" t="inlineStr"><is><t>Active</t></is></c>
    </row>
    <row r="2">
      <c r="A2" t="s"><v>2</v></c>
      <c r="B2"><v>125000</v></c>
      <c r="C2" s="1"><v>46022</v></c>
      <c r="D2" t="b"><v>1</v></c>
    </row>
    <row r="3">
      <c r="A3" t="inlineStr"><is><t>Sparse</t></is></c>
      <c r="D3" t="str"><v>OK</v></c>
    </row>
  </sheetData>
</worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="inlineStr"><is><t>Region</t></is></c>
      <c r="B1" t="inlineStr"><is><t>Count</t></is></c>
    </row>
    <row r="2">
      <c r="A2" t="inlineStr"><is><t>APAC</t></is></c>
      <c r="B2"><v>42</v></c>
    </row>
  </sheetData>
</worksheet>`,
	}
}

func TestParseXlsxFileMultiSheetTypesAndDates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	xlsxPath := filepath.Join(dir, "report.xlsx")
	buildTestXlsx(t, xlsxPath, sampleMultiSheetEntries())

	wb, err := ParseXlsxFile(xlsxPath, 100, 50)
	if err != nil {
		t.Fatalf("ParseXlsxFile: %v", err)
	}
	if wb.SheetCount != 2 || len(wb.Sheets) != 2 {
		t.Fatalf("expected 2 sheets, got count=%d len=%d", wb.SheetCount, len(wb.Sheets))
	}
	s1 := wb.Sheets[0]
	if s1.Name != "Summary" || len(s1.Rows) != 3 {
		t.Fatalf("sheet 1 unexpected: %+v", s1)
	}
	if got := strings.Join(s1.Rows[0], "|"); got != "Metric|Value|Date|Active" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := strings.Join(s1.Rows[1], "|"); got != "Q4 Revenue|125000|2025-12-31|TRUE" {
		t.Fatalf("row 1 = %q", got)
	}
	if got := strings.Join(s1.Rows[2], "|"); got != "Sparse|||OK" {
		t.Fatalf("row 2 = %q", got)
	}
	s2 := wb.Sheets[1]
	if s2.Name != "Details" || len(s2.Rows) != 2 || s2.Rows[1][0] != "APAC" || s2.Rows[1][1] != "42" {
		t.Fatalf("sheet 2 unexpected: %+v", s2)
	}
}

func TestParseXlsxFileTruncationAndInvalidZip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	xlsxPath := filepath.Join(dir, "trunc.xlsx")
	buildTestXlsx(t, xlsxPath, sampleMultiSheetEntries())

	wb, err := ParseXlsxFile(xlsxPath, 2, 2)
	if err != nil {
		t.Fatalf("ParseXlsxFile truncated: %v", err)
	}
	if !wb.Truncated || !wb.Sheets[0].Truncated {
		t.Fatalf("expected truncated flag, got %+v", wb)
	}
	if len(wb.Sheets[0].Rows) != 2 || len(wb.Sheets[0].Rows[0]) != 2 {
		t.Fatalf("expected 2x2 capped grid, got %+v", wb.Sheets[0].Rows)
	}

	badPath := filepath.Join(dir, "corrupt.xlsx")
	if err := os.WriteFile(badPath, []byte("not-a-zip"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	if _, err := ParseXlsxFile(badPath, 100, 50); err == nil {
		t.Fatalf("expected error on corrupt xlsx")
	}
}

func TestReadWorkspaceFileAndMediaPreviewXlsx(t *testing.T) {
	t.Parallel()
	h, ws := newWorkspaceFilesTestHub(t)
	xlsxPath := filepath.Join(ws, "budget.xlsx")
	buildTestXlsx(t, xlsxPath, sampleMultiSheetEntries())

	doc, err := h.ReadWorkspaceFile("alpha", "budget.xlsx", 0)
	if err != nil {
		t.Fatalf("ReadWorkspaceFile xlsx: %v", err)
	}
	if doc.Kind != "xlsx" || doc.MimeType != xlsxMIMEType {
		t.Fatalf("unexpected kind=%q mime=%q", doc.Kind, doc.MimeType)
	}
	var wb XlsxWorkbook
	if err := json.Unmarshal([]byte(doc.Content), &wb); err != nil {
		t.Fatalf("unmarshal xlsx content: %v", err)
	}
	if len(wb.Sheets) != 2 || wb.Sheets[0].Name != "Summary" {
		t.Fatalf("unexpected workbook: %+v", wb)
	}

	rawBytes, err := os.ReadFile(xlsxPath)
	if err != nil {
		t.Fatalf("read xlsx bytes: %v", err)
	}
	att, err := h.SaveInboundAttachment("alpha", "budget.xlsx", rawBytes)
	if err != nil {
		t.Fatalf("SaveInboundAttachment xlsx: %v", err)
	}
	mDoc, err := h.ReadMediaPreview(att.Media.ID, "budget.xlsx", false)
	if err != nil {
		t.Fatalf("ReadMediaPreview xlsx: %v", err)
	}
	if mDoc.Kind != "xlsx" || !strings.Contains(mDoc.Content, "Q4 Revenue") {
		t.Fatalf("unexpected media preview: %+v", mDoc)
	}
}
