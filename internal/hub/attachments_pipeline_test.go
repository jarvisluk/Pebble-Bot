package hub

import (
	"archive/zip"
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAttachmentPipelineDedupChunkedRestartGCAndInspect(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	var gotAtts []harness.Attachment
	var gotROPaths []string
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotAtts = append([]harness.Attachment(nil), opts.Attachments...)
			gotROPaths = append([]string(nil), opts.ReadOnlyPaths...)
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	})
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	cfg := &config.HubConfig{ProjectRoot: dir, StateFile: filepath.Join(dir, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	csvBytes := []byte("id,name,status\n1,alice,ok\n2,bob,warn\n")
	sum := sha256.Sum256(csvBytes)
	shaHex := hex.EncodeToString(sum[:])
	att1, err := h.SaveInboundAttachment("alpha", "metrics.csv", csvBytes)
	tbFailIf(t, err != nil, "SaveInboundAttachment csv: %v", err)
	tbFailIf(t, att1.Meta == nil || att1.Meta.CSVRows != 2 || len(att1.Meta.CSVColumns) != 3, "unexpected csv meta: %+v", att1.Meta)
	if _, err := os.Stat(filepath.Join(ws, ".uploads")); !os.IsNotExist(err) {
		t.Fatal("upload must not create workspace .uploads")
	}
	checkRes, err := h.CheckInboundAttachmentByHash(context.Background(), "alpha", shaHex, "metrics-copy.csv", int64(len(csvBytes)))
	tbFailIf(t, err != nil || !checkRes.Hit || checkRes.Attachment == nil || !checkRes.Attachment.Deduplicated, "CheckInboundAttachmentByHash failed: res=%+v err=%v", checkRes, err)
	tbMustf(t, h.DeleteStagedAttachment("alpha", checkRes.Attachment.Media.ID), "DeleteStagedAttachment dup: %v")
	tbMustf(t, tbDrop2(h.ResolveMediaFile(att1.Media.ID)), "original media should remain intact while referenced: %v")
	h.inboundAttsMu.Lock()
	h.inboundAtts = make(map[string]inboundAttEntry)
	h.inboundAttsMu.Unlock()
	tbMustf(t, tbDrop1(h.HandleInput(context.Background(), "alpha", "analyze", SendOptions{Source: "web", MediaIDs: []string{att1.Media.ID}})), "HandleInput after simulated restart: %v")
	tbFailIf(t, len(gotAtts) != 1 || gotAtts[0].ID != att1.Media.ID || !strings.Contains(gotAtts[0].Summary, "2 rows"), "expected DB-recovered attachment with summary, got %+v", gotAtts)
	tbFailIf(t, len(gotROPaths) != 1, "expected 1 ReadOnlyPaths entry, got %+v", gotROPaths)
	if info, err := os.Stat(gotAtts[0].Path); err != nil || info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("expected materialized attachment to be read-only, mode=%v err=%v", info.Mode().Perm(), err)
	}
	if err := h.DeleteStagedAttachment("alpha", att1.Media.ID); err != ErrAttachmentCommitted {
		t.Fatalf("deleting committed attachment err=%v, want ErrAttachmentCommitted", err)
	}
	listed, err := h.ListBotAttachments("alpha", "", 10)
	tbFailIf(t, err != nil || len(listed) != 1 || listed[0].ID != att1.Media.ID, "ListBotAttachments: %+v err=%v", listed, err)
	matRes, err := h.MaterializeAttachmentByID(context.Background(), "alpha", att1.Media.ID)
	tbFailIf(t, err != nil || matRes.Path == "" || !matRes.ReadOnly, "MaterializeAttachmentByID: %+v err=%v", matRes, err)
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, _ := zw.Create("dir/hello.txt")
	_, _ = fw.Write([]byte("zip content"))
	_ = zw.Close()
	zipRaw := zipBuf.Bytes()
	zipSum := sha256.Sum256(zipRaw)
	sess, err := h.InitChunkedUpload("alpha", "bundle.zip", int64(len(zipRaw)), hex.EncodeToString(zipSum[:]))
	tbFailIf(t, err != nil, "InitChunkedUpload: %v", err)
	half := len(zipRaw) / 2
	sess, err = h.AppendUploadChunk("alpha", sess.ID, 0, bytes.NewReader(zipRaw[:half]))
	tbFailIf(t, err != nil || sess.ReceivedBytes != int64(half), "AppendUploadChunk 1: sess=%+v err=%v", sess, err)
	tbFailNowIf(t, tbDrop1(h.AppendUploadChunk("alpha", sess.ID, 0, bytes.NewReader(zipRaw[half:]))) == nil, "expected offset mismatch error")
	sess, err = h.AppendUploadChunk("alpha", sess.ID, int64(half), bytes.NewReader(zipRaw[half:]))
	tbFailIf(t, err != nil || sess.ReceivedBytes != int64(len(zipRaw)), "AppendUploadChunk 2: sess=%+v err=%v", sess, err)
	zipAtt, err := h.CompleteChunkedUpload(context.Background(), "alpha", sess.ID)
	tbFailIf(t, err != nil, "CompleteChunkedUpload: %v", err)
	tbFailIf(t, zipAtt.Meta == nil || zipAtt.Meta.ArchiveCount != 1, "unexpected zip meta: %+v", zipAtt.Meta)
	cleaned := h.RunAttachmentGC(time.Now().UTC().Add(48 * time.Hour))
	tbFailIf(t, cleaned < 1, "expected GC to clean expired staged attachment, cleaned=%d", cleaned)
	tbFailNowIf(t, tbDrop2(h.ResolveMediaFile(zipAtt.Media.ID)) == nil, "expected expired staged media file to be removed by GC")
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 640, 320)))
	imgAtt, err := h.SaveInboundAttachment("alpha", "preview.png", pngBuf.Bytes())
	tbFailIf(t, err != nil, "SaveInboundAttachment png: %v", err)
	tbFailIf(t, imgAtt.Meta == nil || imgAtt.Meta.Width != 640 || imgAtt.Meta.Height != 320, "unexpected image dims: %+v", imgAtt.Meta)
	thumbPath, thumbMIME, err := h.ResolveMediaThumbnail(imgAtt.Media.ID, 320)
	tbFailIf(t, err != nil || thumbMIME != "image/jpeg" || thumbPath == "", "ResolveMediaThumbnail: path=%q mime=%q err=%v", thumbPath, thumbMIME, err)
}
func TestMeshRemoteTaskMaterializesAttachmentsOverBlobSync(t *testing.T) {
	t.Parallel()
	dirA, dirB := t.TempDir(), t.TempDir()
	wsA, wsB := filepath.Join(dirA, "ws"), filepath.Join(dirB, "ws")
	_ = os.MkdirAll(wsA, 0o755)
	_ = os.MkdirAll(wsB, 0o755)
	var (
		remoteMu       sync.Mutex
		remoteReceived []harness.Attachment
		remoteContent  []byte
		remoteRO       []string
	)
	regA := harness.NewRegistry()
	regA.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "local"}, nil
		},
	})
	regB := harness.NewRegistry()
	regB.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			var content []byte
			if len(opts.Attachments) > 0 && opts.Attachments[0].Path != "" {
				content, _ = os.ReadFile(opts.Attachments[0].Path)
			}
			remoteMu.Lock()
			remoteReceived = append([]harness.Attachment(nil), opts.Attachments...)
			remoteRO = append([]string(nil), opts.ReadOnlyPaths...)
			remoteContent = content
			remoteMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "remote-ok"}, nil
		},
	})
	storeA, err := state.NewStore(filepath.Join(dirA, "state", "hub.db"))
	tbMust(t, err)
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(dirB, "state", "hub.db"))
	tbMust(t, err)
	defer storeB.Close()
	enabled := true
	cfgA, cfgB := &config.HubConfig{ProjectRoot: dirA, StateFile: filepath.Join(dirA, "state", "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: wsA}}}, &config.HubConfig{ProjectRoot: dirB, StateFile: filepath.Join(dirB, "state", "hub.db"), Mesh: &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"}, Node: &config.NodeConfig{Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-b", Name: "ws-b", Path: wsB}}}, Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: wsB}}}
	hubA := New(cfgA, storeA, nil, regA)
	defer hubA.Close()
	hubB := New(cfgB, storeB, nil, regB)
	defer hubB.Close()
	mnA, mnB := hubA.MeshNode(), hubB.MeshNode()
	tbFailNowIf(t, mnA == nil || mnB == nil, "expected both mesh nodes to start")
	hubA.RegisterDeviceMeshPeer("hub-b", mnB.PeerID(), mnB.LocalAddr().String())
	hubB.RegisterDeviceMeshPeer("hub-a", mnA.PeerID(), mnA.LocalAddr().String())
	payload := []byte("secret-remote-attachment-bytes")
	att := tbVal(hubA.SaveInboundAttachment("alpha", "brief.txt", payload))(t, "SaveInboundAttachment on A: %v")
	_, resolvedAtts, err := hubA.resolveInboundAttachments([]string{att.Media.ID})
	tbMustf(t, err, "resolveInboundAttachments on A: %v")
	withBlobs := hubA.EnsureAttachmentBlobs(context.Background(), resolvedAtts)
	tbFailIf(t, len(withBlobs) != 1 || withBlobs[0].BlobHash == "", "EnsureAttachmentBlobs failed: %+v", withBlobs)
	remoteExec := execplane.NewMeshRemoteExecutor("peer-b", mnB.PeerID(), mnA, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res := tbVal(remoteExec.RunTurn(ctx, execplane.TurnRequest{TaskID: "tsk_remote_att_1", DispatchSeq: 1, Bot: config.BotConfig{ID: "alpha", Harness: "fake", Workspace: wsB}, Prompt: "read attached brief", Attachments: withBlobs, Workdir: wsB}))(t, "remoteExec.RunTurn: %v")
	tbFailIf(t, res.Text != "remote-ok", "remote result text = %q, want remote-ok", res.Text)
	remoteMu.Lock()
	gotAtts, gotContent, gotRO := append([]harness.Attachment(nil), remoteReceived...), append([]byte(nil), remoteContent...), append([]string(nil), remoteRO...)
	remoteMu.Unlock()
	tbFailIf(t, len(gotAtts) != 1 || !bytes.Equal(gotContent, payload), "remote did not receive materialized bytes: atts=%+v content=%q", gotAtts, string(gotContent))
	if len(gotRO) != 1 || !strings.HasPrefix(gotAtts[0].Path, gotRO[0]) {
		t.Fatalf("expected remote attachment materialized under ReadOnlyPaths: path=%q ro=%+v", gotAtts[0].Path, gotRO)
	}
}

type failingUploadReader struct {
	data []byte
	pos  int
	err  error
}

func (r *failingUploadReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, r.err
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, r.err
	}
	return n, nil
}

func TestChunkedUploadInterruptedTruncatesAndRetriesCleanly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{})
	cfg := &config.HubConfig{ProjectRoot: dir, StateFile: filepath.Join(dir, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	payload := bytes.Repeat([]byte("vpn-resilient-attachment-chunk-"), 4096) // ~128KB
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])

	sess, err := h.InitChunkedUpload("alpha", "report.bin", int64(len(payload)), shaHex)
	tbMust(t, err)
	if sess.ChunkSize != defaultUploadChunkBytes {
		t.Fatalf("unexpected chunk size: got %d want %d", sess.ChunkSize, defaultUploadChunkBytes)
	}

	firstHalf := len(payload) / 2
	// Simulate VPN drop halfway through chunk 1 (writes partial bytes then returns ErrUnexpectedEOF).
	partialReader := &failingUploadReader{data: payload[:firstHalf/2], err: io.ErrUnexpectedEOF}
	_, err = h.AppendUploadChunk("alpha", sess.ID, 0, partialReader)
	if !errors.Is(err, ErrUploadInterrupted) {
		t.Fatalf("expected ErrUploadInterrupted, got %v", err)
	}
	// Simulate truncated chunk where Content-Length promises more bytes than received.
	_, err = h.AppendUploadChunkWithLength("alpha", sess.ID, 0, int64(firstHalf), bytes.NewReader(payload[:firstHalf-10]))
	if !errors.Is(err, ErrUploadInterrupted) {
		t.Fatalf("expected ErrUploadInterrupted on truncated length, got %v", err)
	}

	// Retrying chunk 1 at offset 0 must succeed with no leftover partial garbage.
	sess, err = h.AppendUploadChunkWithLength("alpha", sess.ID, 0, int64(firstHalf), bytes.NewReader(payload[:firstHalf]))
	tbFailIf(t, err != nil || sess.ReceivedBytes != int64(firstHalf), "retry chunk 1 failed: sess=%+v err=%v", sess, err)

	// Concurrent append at the same offset (after chunk 1) must serialize cleanly and reject duplicate.
	var wg sync.WaitGroup
	var okCount, conflictCount int
	var mu sync.Mutex
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, aerr := h.AppendUploadChunkWithLength("alpha", sess.ID, int64(firstHalf), int64(len(payload)-firstHalf), bytes.NewReader(payload[firstHalf:]))
			mu.Lock()
			if aerr == nil {
				okCount++
			} else if errors.Is(aerr, ErrUploadOffsetInvalid) {
				conflictCount++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("expected 1 success and 1 offset conflict, got ok=%d conflict=%d", okCount, conflictCount)
	}

	// CompleteChunkedUpload must be idempotent across retries (e.g. lost HTTP 200 response over VPN).
	att1, err := h.CompleteChunkedUpload(context.Background(), "alpha", sess.ID)
	tbMust(t, err)
	att2, err := h.CompleteChunkedUpload(context.Background(), "alpha", sess.ID)
	tbMust(t, err)
	if att1.Media.ID == "" || att1.Media.ID != att2.Media.ID || att1.Media.Size != int64(len(payload)) {
		t.Fatalf("expected idempotent complete result, got att1=%+v att2=%+v", att1, att2)
	}
}

func TestSaveInboundAttachmentStreamClassifiesInterruptAndTimeout(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{})
	cfg := &config.HubConfig{ProjectRoot: dir, StateFile: filepath.Join(dir, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	_, err = h.SaveInboundAttachmentStream(context.Background(), "alpha", "drop.png", &failingUploadReader{data: []byte("partial"), err: io.ErrUnexpectedEOF})
	if !errors.Is(err, ErrUploadInterrupted) {
		t.Fatalf("expected ErrUploadInterrupted, got %v", err)
	}
	_, err = h.SaveInboundAttachmentStream(context.Background(), "alpha", "slow.png", &failingUploadReader{data: []byte("partial"), err: context.DeadlineExceeded})
	if !errors.Is(err, ErrUploadTimeout) {
		t.Fatalf("expected ErrUploadTimeout, got %v", err)
	}
}

func TestMaterializeRemoteMeshAttachmentsSanitizesIDAndBlocksTraversal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{})
	enabled := true
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	evLog := h.EventLog()
	tbFailNowIf(t, evLog == nil, "expected eventlog to be initialized")
	ref, err := evLog.PutBlob(context.Background(), "text/plain", bytes.NewReader([]byte("safe-content")))
	tbMust(t, err)

	atts, roPaths, err := h.MaterializeRemoteMeshAttachments(context.Background(), h.MeshNode().PeerID(), "tsk_1", []harness.Attachment{
		{
			ID:            "../../escape/evil",
			Name:          "../../report.txt",
			MimeType:      "text/plain",
			BlobHash:      ref.Hex(),
			Path:          "/Users/attacker/local.txt",
			WorkspacePath: "../escape",
		},
	})
	tbMust(t, err)
	if len(atts) != 1 || len(roPaths) != 1 {
		t.Fatalf("expected 1 materialized attachment and 1 roPath, got atts=%+v roPaths=%+v", atts, roPaths)
	}
	scopeDir := roPaths[0]
	tbFailIf(t, !isPathWithinDir(scopeDir, atts[0].Path), "materialized path %q escaped scopeDir %q", atts[0].Path, scopeDir)
	tbFailIf(t, atts[0].WorkspacePath != "", "expected WorkspacePath cleared, got %q", atts[0].WorkspacePath)
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(scopeDir), "report.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("traversal wrote outside scopeDir: statErr=%v", statErr)
	}
}

func TestMarkdownAndTextAttachmentMIMEAndLineCount(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{})
	cfg := &config.HubConfig{ProjectRoot: dir, StateFile: filepath.Join(dir, "state", "hub.db"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}}}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	cases := []struct {
		filename  string
		content   string
		wantMIME  string
		wantLines int
	}{
		{filename: "pasted-1.md", content: "# Title\n\n<html>snippet</html>\nline four", wantMIME: "text/markdown; charset=utf-8", wantLines: 4},
		{filename: "notes.markdown", content: "第一行\n第二行\n第三行\n", wantMIME: "text/markdown; charset=utf-8", wantLines: 3},
		{filename: "doc.mdx", content: "# MDX\n<Component />", wantMIME: "text/markdown; charset=utf-8", wantLines: 2},
		{filename: "pasted-2.txt", content: "<html>not html mime</html>\n中文测试第二行\n第三行", wantMIME: "text/plain; charset=utf-8", wantLines: 3},
		{filename: "app.log", content: "INFO start\nWARN retry\nERROR fail\n", wantMIME: "text/plain; charset=utf-8", wantLines: 3},
	}
	for _, tc := range cases {
		att, err := h.SaveInboundAttachment("alpha", tc.filename, []byte(tc.content))
		tbFailIf(t, err != nil, "SaveInboundAttachment %s: %v", tc.filename, err)
		tbFailIf(t, att.Media.Kind != "file", "%s: kind=%q, want file", tc.filename, att.Media.Kind)
		tbFailIf(t, att.Media.MimeType != tc.wantMIME, "%s: upload mime=%q, want %q", tc.filename, att.Media.MimeType, tc.wantMIME)
		tbFailIf(t, att.Meta == nil || att.Meta.LineCount != tc.wantLines, "%s: meta=%+v, want lineCount=%d", tc.filename, att.Meta, tc.wantLines)
		_, resolvedMIME, err := h.ResolveMediaFile(att.Media.ID)
		tbFailIf(t, err != nil || resolvedMIME != tc.wantMIME, "%s: ResolveMediaFile mime=%q err=%v, want %q", tc.filename, resolvedMIME, err, tc.wantMIME)
	}
}

func TestAttachmentOnlyPromptPreservesInstructionWithPrefixBlocks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	var gotPrompt string
	var gotAtts []harness.Attachment
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotPrompt = opts.Prompt
			gotAtts = append([]harness.Attachment(nil), opts.Attachments...)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_att_only", Text: "checked"}, nil
		},
	})
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Projects:    []project.ProjectConfig{{ID: "proj-a", Name: "Proj A"}},
		Bots: []config.BotConfig{{
			ID:              "alpha",
			Name:            "Alpha",
			Harness:         "fake",
			Workspace:       ws,
			AllowedProjects: []string{"proj-a"},
		}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	att, err := h.SaveInboundAttachment("alpha", "pasted-text.md", []byte("# Spec\nLong pasted content\n"))
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "alpha", "", SendOptions{Source: "web", MediaIDs: []string{att.Media.ID}})
	tbMust(t, err)

	tbFailIf(t, len(gotAtts) != 1 || gotAtts[0].ID != att.Media.ID, "expected 1 attachment, got %+v", gotAtts)
	tbFailIf(t, !strings.Contains(gotPrompt, "proj-a"), "expected prefix block with project context in prompt, got:\n%s", gotPrompt)
	tbFailIf(t, !strings.Contains(gotPrompt, harness.DefaultAttachmentOnlyPrompt), "expected prefix-bearing prompt to preserve attachment-only instruction %q, got:\n%s", harness.DefaultAttachmentOnlyPrompt, gotPrompt)
	assembled := harness.AppendAttachmentContextWithCaps(gotPrompt, gotAtts, harness.MediaCapabilities{})
	tbFailIf(t, strings.Count(assembled, harness.DefaultAttachmentOnlyPrompt) != 1, "expected exactly 1 attachment-only instruction in assembled prompt, got:\n%s", assembled)
	tbFailIf(t, !strings.Contains(assembled, "[Attached files]") || !strings.Contains(assembled, "pasted-text.md") || !strings.Contains(assembled, "text/markdown; charset=utf-8"), "assembled prompt missing attachment metadata:\n%s", assembled)

	msgs, _ := h.Messages("alpha", 10)
	var sawUser bool
	for _, m := range msgs {
		if m.Role == "user" && len(m.Media) == 1 && m.Media[0].ID == att.Media.ID {
			sawUser = true
			tbFailIf(t, m.Text != "", "persisted user message text should stay empty for attachment-only send, got %q", m.Text)
		}
	}
	tbFailIf(t, !sawUser, "expected persisted attachment-only user message in history: %+v", msgs)
}
