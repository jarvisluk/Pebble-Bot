package channel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/mcp"
	"bot-hub/internal/state"
)

func TestHTTPAttachmentEndpointsThumbnailsAndMCPRecall(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws-alpha")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&stubHTTPTestHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "stub", Workspace: ws},
			{ID: "secret", Name: "Secret", Harness: "stub", Workspace: ws, PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 800, 400)))
	pngBytes := pngBuf.Bytes()
	pngSum := sha256.Sum256(pngBytes)
	pngSHA := hex.EncodeToString(pngSum[:])

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	part, _ := mw.CreateFormFile("file", "diagram.png")
	_, _ = part.Write(pngBytes)
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/bots/alpha/attachments", &mp)
	req.Header.Set("Authorization", "Bearer admin-tok")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upload failed: resp=%v err=%v", resp, err)
	}
	var upOut hub.InboundAttachment
	_ = json.NewDecoder(resp.Body).Decode(&upOut)
	_ = resp.Body.Close()
	if upOut.Media.ID == "" || upOut.Meta == nil || upOut.Meta.Width != 800 {
		t.Fatalf("unexpected upload response: %+v", upOut)
	}

	thumbReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/media/"+upOut.Media.ID+"?thumb=320", nil)
	thumbReq.Header.Set("Authorization", "Bearer admin-tok")
	thumbResp, err := http.DefaultClient.Do(thumbReq)
	if err != nil || thumbResp.StatusCode != http.StatusOK {
		t.Fatalf("thumbnail request failed: resp=%v err=%v", thumbResp, err)
	}
	if ct := thumbResp.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("thumb content-type = %q, want image/jpeg", ct)
	}
	_ = thumbResp.Body.Close()

	checkBody, _ := json.Marshal(map[string]any{
		"sha256":   pngSHA,
		"filename": "diagram-dup.png",
		"size":     len(pngBytes),
	})
	checkReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/bots/alpha/attachments/check", bytes.NewReader(checkBody))
	checkReq.Header.Set("Authorization", "Bearer admin-tok")
	checkResp, err := http.DefaultClient.Do(checkReq)
	if err != nil || checkResp.StatusCode != http.StatusOK {
		t.Fatalf("check hash failed: resp=%v err=%v", checkResp, err)
	}
	var checkOut hub.AttachmentHashCheckResult
	_ = json.NewDecoder(checkResp.Body).Decode(&checkOut)
	_ = checkResp.Body.Close()
	if !checkOut.Hit || checkOut.Attachment == nil {
		t.Fatalf("expected dedup hit, got %+v", checkOut)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/bots/alpha/attachments/"+checkOut.Attachment.Media.ID, nil)
	delReq.Header.Set("Authorization", "Bearer admin-tok")
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete staged failed: resp=%v err=%v", delResp, err)
	}
	_ = delResp.Body.Close()

	msgBody, _ := json.Marshal(map[string]any{
		"text":     "look at diagram",
		"mediaIds": []string{upOut.Media.ID},
	})
	msgReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/bots/alpha/message", bytes.NewReader(msgBody))
	msgReq.Header.Set("Authorization", "Bearer admin-tok")
	msgResp, err := http.DefaultClient.Do(msgReq)
	if err != nil || msgResp.StatusCode != http.StatusOK {
		t.Fatalf("send message failed: resp=%v err=%v", msgResp, err)
	}
	_ = msgResp.Body.Close()

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "alpha"})
	if scopedTok == "" {
		t.Fatal("IssueScopedToken returned empty token")
	}
	mcpSrv := mcp.NewServerWithOptions(mcp.ServerOptions{
		HubURL:    ts.URL,
		SelfBotID: "alpha",
		Token:     scopedTok,
	})
	listOut := invokeMCPToolForTest(t, mcpSrv, "list_attachments", map[string]any{"limit": 10})
	if !strings.Contains(listOut, upOut.Media.ID) || !strings.Contains(listOut, "diagram.png") {
		t.Fatalf("list_attachments output missing uploaded file: %s", listOut)
	}
	matOut := invokeMCPToolForTest(t, mcpSrv, "materialize_attachment", map[string]any{"attachmentId": upOut.Media.ID})
	if !strings.Contains(matOut, `"readOnly": true`) || !strings.Contains(matOut, upOut.Media.ID) {
		t.Fatalf("materialize_attachment output unexpected: %s", matOut)
	}

	privReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/bots/secret/attachments", nil)
	privReq.Header.Set("Authorization", "Bearer "+scopedTok)
	privResp, err := http.DefaultClient.Do(privReq)
	if err != nil || privResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for private bot attachments, got status=%v err=%v", privResp.StatusCode, err)
	}
	_ = privResp.Body.Close()

	chunkData := []byte("chunk-one-and-chunk-two")
	chunkSum := sha256.Sum256(chunkData)
	initBody, _ := json.Marshal(map[string]any{
		"filename": "notes.txt",
		"size":     len(chunkData),
		"sha256":   hex.EncodeToString(chunkSum[:]),
	})
	initReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/bots/alpha/attachments/uploads", bytes.NewReader(initBody))
	initReq.Header.Set("Authorization", "Bearer admin-tok")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil || initResp.StatusCode != http.StatusOK {
		t.Fatalf("init chunked upload failed: resp=%v err=%v", initResp, err)
	}
	var chunkSess hub.ChunkedUploadSession
	_ = json.NewDecoder(initResp.Body).Decode(&chunkSess)
	_ = initResp.Body.Close()

	put1, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/bots/alpha/attachments/uploads/"+chunkSess.ID+"?offset=0", bytes.NewReader(chunkData[:10]))
	put1.Header.Set("Authorization", "Bearer admin-tok")
	p1Resp, err := http.DefaultClient.Do(put1)
	if err != nil || p1Resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk 1 failed: resp=%v err=%v", p1Resp, err)
	}
	_ = p1Resp.Body.Close()

	put2, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/bots/alpha/attachments/uploads/"+chunkSess.ID+"?offset=10", bytes.NewReader(chunkData[10:]))
	put2.Header.Set("Authorization", "Bearer admin-tok")
	p2Resp, err := http.DefaultClient.Do(put2)
	if err != nil || p2Resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk 2 failed: resp=%v err=%v", p2Resp, err)
	}
	_ = p2Resp.Body.Close()

	compReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/bots/alpha/attachments/uploads/"+chunkSess.ID+"/complete", nil)
	compReq.Header.Set("Authorization", "Bearer admin-tok")
	compResp, err := http.DefaultClient.Do(compReq)
	if err != nil || compResp.StatusCode != http.StatusOK {
		t.Fatalf("complete chunked upload failed: resp=%v err=%v", compResp, err)
	}
	var compOut hub.InboundAttachment
	_ = json.NewDecoder(compResp.Body).Decode(&compOut)
	_ = compResp.Body.Close()
	if compOut.Media.ID == "" || compOut.Media.Size != int64(len(chunkData)) {
		t.Fatalf("unexpected chunked complete output: %+v", compOut)
	}
}

func invokeMCPToolForTest(t *testing.T, srv *mcp.Server, name string, args map[string]any) string {
	t.Helper()
	rawArgs, _ := json.Marshal(args)
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": json.RawMessage(rawArgs),
		},
	}
	line, _ := json.Marshal(req)
	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), bytes.NewReader(append(line, '\n')), &out); err != nil {
		t.Fatalf("ServeStdio(%s): %v", name, err)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
		t.Fatalf("decode MCP response for %s: %v raw=%s", name, err, out.String())
	}
	if resp.Result.IsError || len(resp.Result.Content) == 0 {
		t.Fatalf("MCP tool %s returned error or empty: %s", name, out.String())
	}
	return resp.Result.Content[0].Text
}
