package hub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
)

func TestAttachmentPipelineDedupChunkedRestartGCAndInspect(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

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
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	csvBytes := []byte("id,name,status\n1,alice,ok\n2,bob,warn\n")
	sum := sha256.Sum256(csvBytes)
	shaHex := hex.EncodeToString(sum[:])

	att1, err := h.SaveInboundAttachment("alpha", "metrics.csv", csvBytes)
	if err != nil {
		t.Fatalf("SaveInboundAttachment csv: %v", err)
	}
	if att1.Meta == nil || att1.Meta.CSVRows != 2 || len(att1.Meta.CSVColumns) != 3 {
		t.Fatalf("unexpected csv meta: %+v", att1.Meta)
	}
	if _, err := os.Stat(filepath.Join(ws, ".uploads")); !os.IsNotExist(err) {
		t.Fatal("upload must not create workspace .uploads")
	}

	checkRes, err := h.CheckInboundAttachmentByHash(context.Background(), "alpha", shaHex, "metrics-copy.csv", int64(len(csvBytes)))
	if err != nil || !checkRes.Hit || checkRes.Attachment == nil || !checkRes.Attachment.Deduplicated {
		t.Fatalf("CheckInboundAttachmentByHash failed: res=%+v err=%v", checkRes, err)
	}

	if err := h.DeleteStagedAttachment("alpha", checkRes.Attachment.Media.ID); err != nil {
		t.Fatalf("DeleteStagedAttachment dup: %v", err)
	}
	if _, _, err := h.ResolveMediaFile(att1.Media.ID); err != nil {
		t.Fatalf("original media should remain intact while referenced: %v", err)
	}

	h.inboundAttsMu.Lock()
	h.inboundAtts = make(map[string]inboundAttEntry)
	h.inboundAttsMu.Unlock()

	if _, err := h.HandleInput(context.Background(), "alpha", "analyze", SendOptions{Source: "web", MediaIDs: []string{att1.Media.ID}}); err != nil {
		t.Fatalf("HandleInput after simulated restart: %v", err)
	}
	if len(gotAtts) != 1 || gotAtts[0].ID != att1.Media.ID || !strings.Contains(gotAtts[0].Summary, "2 rows") {
		t.Fatalf("expected DB-recovered attachment with summary, got %+v", gotAtts)
	}
	if len(gotROPaths) != 1 {
		t.Fatalf("expected 1 ReadOnlyPaths entry, got %+v", gotROPaths)
	}
	if info, err := os.Stat(gotAtts[0].Path); err != nil || info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("expected materialized attachment to be read-only, mode=%v err=%v", info.Mode().Perm(), err)
	}

	if err := h.DeleteStagedAttachment("alpha", att1.Media.ID); err != ErrAttachmentCommitted {
		t.Fatalf("deleting committed attachment err=%v, want ErrAttachmentCommitted", err)
	}

	listed, err := h.ListBotAttachments("alpha", "", 10)
	if err != nil || len(listed) != 1 || listed[0].ID != att1.Media.ID {
		t.Fatalf("ListBotAttachments: %+v err=%v", listed, err)
	}
	matRes, err := h.MaterializeAttachmentByID(context.Background(), "alpha", att1.Media.ID)
	if err != nil || matRes.Path == "" || !matRes.ReadOnly {
		t.Fatalf("MaterializeAttachmentByID: %+v err=%v", matRes, err)
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, _ := zw.Create("dir/hello.txt")
	_, _ = fw.Write([]byte("zip content"))
	_ = zw.Close()
	zipRaw := zipBuf.Bytes()
	zipSum := sha256.Sum256(zipRaw)

	sess, err := h.InitChunkedUpload("alpha", "bundle.zip", int64(len(zipRaw)), hex.EncodeToString(zipSum[:]))
	if err != nil {
		t.Fatalf("InitChunkedUpload: %v", err)
	}
	half := len(zipRaw) / 2
	sess, err = h.AppendUploadChunk("alpha", sess.ID, 0, bytes.NewReader(zipRaw[:half]))
	if err != nil || sess.ReceivedBytes != int64(half) {
		t.Fatalf("AppendUploadChunk 1: sess=%+v err=%v", sess, err)
	}
	if _, err := h.AppendUploadChunk("alpha", sess.ID, 0, bytes.NewReader(zipRaw[half:])); err == nil {
		t.Fatal("expected offset mismatch error")
	}
	sess, err = h.AppendUploadChunk("alpha", sess.ID, int64(half), bytes.NewReader(zipRaw[half:]))
	if err != nil || sess.ReceivedBytes != int64(len(zipRaw)) {
		t.Fatalf("AppendUploadChunk 2: sess=%+v err=%v", sess, err)
	}
	zipAtt, err := h.CompleteChunkedUpload(context.Background(), "alpha", sess.ID)
	if err != nil {
		t.Fatalf("CompleteChunkedUpload: %v", err)
	}
	if zipAtt.Meta == nil || zipAtt.Meta.ArchiveCount != 1 {
		t.Fatalf("unexpected zip meta: %+v", zipAtt.Meta)
	}

	cleaned := h.RunAttachmentGC(time.Now().UTC().Add(48 * time.Hour))
	if cleaned < 1 {
		t.Fatalf("expected GC to clean expired staged attachment, cleaned=%d", cleaned)
	}
	if _, _, err := h.ResolveMediaFile(zipAtt.Media.ID); err == nil {
		t.Fatal("expected expired staged media file to be removed by GC")
	}

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 640, 320)))
	imgAtt, err := h.SaveInboundAttachment("alpha", "preview.png", pngBuf.Bytes())
	if err != nil {
		t.Fatalf("SaveInboundAttachment png: %v", err)
	}
	if imgAtt.Meta == nil || imgAtt.Meta.Width != 640 || imgAtt.Meta.Height != 320 {
		t.Fatalf("unexpected image dims: %+v", imgAtt.Meta)
	}
	thumbPath, thumbMIME, err := h.ResolveMediaThumbnail(imgAtt.Media.ID, 320)
	if err != nil || thumbMIME != "image/jpeg" || thumbPath == "" {
		t.Fatalf("ResolveMediaThumbnail: path=%q mime=%q err=%v", thumbPath, thumbMIME, err)
	}
}

func TestMeshRemoteTaskMaterializesAttachmentsOverBlobSync(t *testing.T) {
	t.Parallel()
	dirA := t.TempDir()
	dirB := t.TempDir()
	wsA := filepath.Join(dirA, "ws")
	wsB := filepath.Join(dirB, "ws")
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
	if err != nil {
		t.Fatal(err)
	}
	defer storeA.Close()
	storeB, err := state.NewStore(filepath.Join(dirB, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer storeB.Close()

	enabled := true
	cfgA := &config.HubConfig{
		ProjectRoot: dirA,
		StateFile:   filepath.Join(dirA, "state", "hub.db"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: wsA}},
	}
	cfgB := &config.HubConfig{
		ProjectRoot: dirB,
		StateFile:   filepath.Join(dirB, "state", "hub.db"),
		Mesh:        &config.MeshConfig{Enabled: &enabled, ListenAddr: "127.0.0.1:0"},
		Node: &config.NodeConfig{
			Workspaces: []config.NodeWorkspaceConfig{{ID: "ws-b", Name: "ws-b", Path: wsB}},
		},
		Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: wsB}},
	}
	hubA := New(cfgA, storeA, nil, regA)
	defer hubA.Close()
	hubB := New(cfgB, storeB, nil, regB)
	defer hubB.Close()

	mnA := hubA.MeshNode()
	mnB := hubB.MeshNode()
	if mnA == nil || mnB == nil {
		t.Fatal("expected both mesh nodes to start")
	}
	mnA.AddPeer(mnB.PeerID(), mnB.LocalAddr().String())
	mnB.AddPeer(mnA.PeerID(), mnA.LocalAddr().String())

	payload := []byte("secret-remote-attachment-bytes")
	att, err := hubA.SaveInboundAttachment("alpha", "brief.txt", payload)
	if err != nil {
		t.Fatalf("SaveInboundAttachment on A: %v", err)
	}
	_, resolvedAtts := hubA.resolveInboundAttachments([]string{att.Media.ID})
	withBlobs := hubA.EnsureAttachmentBlobs(context.Background(), resolvedAtts)
	if len(withBlobs) != 1 || withBlobs[0].BlobHash == "" {
		t.Fatalf("EnsureAttachmentBlobs failed: %+v", withBlobs)
	}

	remoteExec := execplane.NewMeshRemoteExecutor("peer-b", mnB.PeerID(), mnA, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := remoteExec.RunTurn(ctx, execplane.TurnRequest{
		TaskID:      "tsk_remote_att_1",
		DispatchSeq: 1,
		Bot:         config.BotConfig{ID: "alpha", Harness: "fake", Workspace: wsB},
		Prompt:      "read attached brief",
		Attachments: withBlobs,
		Workdir:     wsB,
	})
	if err != nil {
		t.Fatalf("remoteExec.RunTurn: %v", err)
	}
	if res.Text != "remote-ok" {
		t.Fatalf("remote result text = %q, want remote-ok", res.Text)
	}
	remoteMu.Lock()
	gotAtts := append([]harness.Attachment(nil), remoteReceived...)
	gotContent := append([]byte(nil), remoteContent...)
	gotRO := append([]string(nil), remoteRO...)
	remoteMu.Unlock()
	if len(gotAtts) != 1 || !bytes.Equal(gotContent, payload) {
		t.Fatalf("remote did not receive materialized bytes: atts=%+v content=%q", gotAtts, string(gotContent))
	}
	if len(gotRO) != 1 || !strings.HasPrefix(gotAtts[0].Path, gotRO[0]) {
		t.Fatalf("expected remote attachment materialized under ReadOnlyPaths: path=%q ro=%+v", gotAtts[0].Path, gotRO)
	}
}
