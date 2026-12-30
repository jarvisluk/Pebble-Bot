package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func writeMemoryErr(w http.ResponseWriter, err error) {
	var secErr *memory.SecretError
	if errors.As(err, &secErr) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": secErr.Error(), "code": secErr.Code, "kind": secErr.Kind, "field": secErr.Field})
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, hub.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, hub.ErrBotNotFound), errors.Is(err, memory.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, memory.ErrLocalEmbedBusy):
		status = http.StatusConflict
	case errors.Is(err, memory.ErrSecretDetected), errors.Is(err, memory.ErrInvalidScope), errors.Is(err, memory.ErrInvalidRequest), errors.Is(err, memory.ErrPathOutsideJail), errors.Is(err, memory.ErrProtectedFile), errors.Is(err, memory.ErrIndexTooLarge), errors.Is(err, memory.ErrLocalEmbedUnknown), errors.Is(err, memory.ErrLocalEmbedUnsupported), errors.Is(err, memory.ErrLocalEmbedNotReady):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{"error": err.Error()})
}
func parseTagsQuery(raw []string) []string {
	var out []string
	for _, entry := range raw {
		for part := range strings.SplitSeq(entry, ",") {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}
func parseTagsFromRawQuery(rawQuery string) []string {
	if rawQuery == "" || !strings.Contains(rawQuery, "tags=") {
		return nil
	}
	var out []string
	q := rawQuery
	for q != "" {
		var part string
		if idx := strings.IndexByte(q, '&'); idx >= 0 {
			part, q = q[:idx], q[idx+1:]
		} else {
			part, q = q, ""
		}
		if !strings.HasPrefix(part, "tags=") {
			continue
		}
		val := part[5:]
		if strings.IndexByte(val, '%') >= 0 || strings.IndexByte(val, '+') >= 0 {
			if unesc, err := url.QueryUnescape(val); err == nil {
				val = unesc
			}
		}
		for seg := range strings.SplitSeq(val, ",") {
			if t := strings.TrimSpace(seg); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}
func (s *HTTPServer) handleMemorySearch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	rawQ, limit := r.URL.RawQuery, 30
	if raw := queryParamFast(rawQ, "limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	res, err := s.hub.MemorySearch(ctx, callerBotID, memory.SearchOpts{Scope: queryParamFast(rawQ, "scope"), BotID: queryParamFast(rawQ, "botId"), ProjectID: queryParamFast(rawQ, "projectId"), Query: queryParamFast(rawQ, "query"), Kind: queryParamFast(rawQ, "kind"), Tags: parseTagsFromRawQuery(rawQ), Status: queryParamFast(rawQ, "status"), IncludeSessions: queryBool(r, "includeSessions"), IncludeDaily: queryBool(r, "includeDaily"), Compact: queryBool(r, "compact"), Limit: limit})
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleMemoryGet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	rawQ, id := r.URL.RawQuery, strings.TrimSpace(r.PathValue("id"))
	rawPath := strings.TrimSpace(queryParamFast(rawQ, "path"))
	zzIf(rawPath != "" && (id == "_" || id == "_file" || id == "by-path"), func() { id = "" })
	startLine, _ := strconv.Atoi(queryParamFast(rawQ, "startLine"))
	endLine, _ := strconv.Atoi(queryParamFast(rawQ, "endLine"))
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	res, err := s.hub.MemoryGet(ctx, callerBotID, memory.GetOpts{ID: id, Path: rawPath, Scope: queryParamFast(rawQ, "scope"), BotID: queryParamFast(rawQ, "botId"), ProjectID: queryParamFast(rawQ, "projectId"), StartLine: startLine, EndLine: endLine})
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleMemorySave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID            string   `json:"id,omitempty"`
		Scope         string   `json:"scope,omitempty"`
		BotID         string   `json:"botId,omitempty"`
		ProjectID     string   `json:"projectId,omitempty"`
		CallerBotID   string   `json:"callerBotId,omitempty"`
		Kind          string   `json:"kind,omitempty"`
		Title         string   `json:"title,omitempty"`
		Text          string   `json:"text"`
		Why           string   `json:"why,omitempty"`
		Tags          []string `json:"tags,omitempty"`
		Pin           *bool    `json:"pin,omitempty"`
		Status        string   `json:"status,omitempty"`
		Confidence    *float64 `json:"confidence,omitempty"`
		ValidFrom     string   `json:"validFrom,omitempty"`
		ValidUntil    string   `json:"validUntil,omitempty"`
		Supersedes    string   `json:"supersedes,omitempty"`
		Daily         bool     `json:"daily,omitempty"`
		Date          string   `json:"date,omitempty"`
		SourceSession string   `json:"sourceSession,omitempty"`
		SourceAuthor  string   `json:"sourceAuthor,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	callerBotID := strings.TrimSpace(body.CallerBotID)
	zzIf(callerBotID == "", func() { callerBotID = strings.TrimSpace(r.URL.Query().Get("callerBotId")) })
	callerBotID = s.effectiveCallerBotID(r, callerBotID)
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		targets := make([]string, 0, 3)
		addTarget := func(tb string) {
			tb = strings.TrimSpace(tb)
			if tb == "" || tb == p.BotID {
				return
			}
			for _, ex := range targets {
				if ex == tb {
					return
				}
			}
			targets = append(targets, tb)
		}
		addTarget(body.BotID)
		if id := strings.TrimSpace(body.ID); id != "" {
			addTarget(s.hub.MemoryItemOwnerBot(r.Context(), id))
		}
		if sup := strings.TrimSpace(body.Supersedes); sup != "" {
			addTarget(s.hub.MemoryItemOwnerBot(r.Context(), sup))
		}
		for _, targetBotID := range targets {
			if s.hub.IsPrivateFor(targetBotID, p.BotID) {
				writeMemoryErr(w, fmt.Errorf("%w: bot %q memory is private", hub.ErrForbidden, targetBotID))
				return
			}
			if _, ok := s.hub.GetBot(targetBotID); !ok {
				writeMemoryErr(w, fmt.Errorf("bot %q not found: %w", targetBotID, hub.ErrBotNotFound))
				return
			}
			if !s.requireCrossBotApproval(w, r, p, targetBotID, "save_memory", fmt.Sprintf("Modify memory of %q", targetBotID), fmt.Sprintf("Bot %q requests permission to save memory on bot %q.", p.BotID, targetBotID), map[string]any{"title": body.Title, "id": body.ID, "supersedes": body.Supersedes}, true) {
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := s.hub.MemorySave(ctx, callerBotID, hub.MemorySaveRequest{SaveReq: memory.SaveReq{ID: body.ID, Scope: body.Scope, BotID: body.BotID, ProjectID: body.ProjectID, Kind: body.Kind, Title: body.Title, Text: body.Text, Why: body.Why, Tags: body.Tags, Pin: body.Pin, Status: body.Status, Confidence: body.Confidence, ValidFrom: body.ValidFrom, ValidUntil: body.ValidUntil, Daily: body.Daily, Date: body.Date, SourceSession: body.SourceSession, SourceAuthor: body.SourceAuthor}, Supersedes: body.Supersedes})
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	s.invalidateManifestAndTriggerFileSync()
	msg := fmt.Sprintf("Saved memory %s", res.Item.ID)
	zzIf(!res.Created, func() { msg = fmt.Sprintf("Updated memory %s", res.Item.ID) })
	payload := map[string]any{"ok": true, "id": res.Item.ID, "path": res.Path, "message": msg, "item": res.Item}
	zzIf(len(res.SimilarExisting) > 0, func() { payload["similarExisting"] = res.SimilarExisting })
	writeJSON(w, http.StatusOK, payload)
}
func (s *HTTPServer) handleMemoryPatch(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		CallerBotID string `json:"callerBotId,omitempty"`
		memory.PatchReq
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	callerBotID := strings.TrimSpace(body.CallerBotID)
	zzIf(callerBotID == "", func() { callerBotID = strings.TrimSpace(r.URL.Query().Get("callerBotId")) })
	callerBotID = s.effectiveCallerBotID(r, callerBotID)
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		if ownerBot := s.hub.MemoryItemOwnerBot(r.Context(), id); ownerBot != "" && ownerBot != p.BotID {
			if s.hub.IsPrivateFor(ownerBot, p.BotID) {
				writeMemoryErr(w, fmt.Errorf("%w: bot %q memory is private", hub.ErrForbidden, ownerBot))
				return
			}
			if !s.requireCrossBotApproval(w, r, p, ownerBot, "patch_memory", fmt.Sprintf("Update memory of %q", ownerBot), fmt.Sprintf("Bot %q requests permission to update memory %q on bot %q.", p.BotID, id, ownerBot), map[string]any{"memoryId": id}, true) {
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	item, err := s.hub.MemoryPatch(ctx, callerBotID, id, body.PatchReq)
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	s.invalidateManifestAndTriggerFileSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
}
func (s *HTTPServer) handleMemoryDelete(w http.ResponseWriter, r *http.Request) {
	id, rawQ := strings.TrimSpace(r.PathValue("id")), r.URL.RawQuery
	callerBotID := s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId"))
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		if ownerBot := s.hub.MemoryItemOwnerBot(r.Context(), id); ownerBot != "" && ownerBot != p.BotID {
			if s.hub.IsPrivateFor(ownerBot, p.BotID) {
				writeMemoryErr(w, fmt.Errorf("%w: bot %q memory is private", hub.ErrForbidden, ownerBot))
				return
			}
			if !s.requireCrossBotApproval(w, r, p, ownerBot, "forget_memory", fmt.Sprintf("Delete memory of %q", ownerBot), fmt.Sprintf("Bot %q requests permission to delete memory %q on bot %q.", p.BotID, id, ownerBot), map[string]any{"memoryId": id, "hard": queryBool(r, "hard")}, true) {
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := s.hub.MemoryForget(ctx, callerBotID, id, memory.ForgetOpts{HardDelete: queryBool(r, "hard"), Dismiss: queryBool(r, "dismiss"), Reason: queryParamFast(rawQ, "reason")})
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	s.invalidateManifestAndTriggerFileSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": res.ID, "action": res.Action, "dismissed": res.Dismissed, "message": fmt.Sprintf("Memory %s %s", res.ID, res.Action)})
}
func (s *HTTPServer) handleMemoryIndexGet(w http.ResponseWriter, r *http.Request) {
	rawQ := r.URL.RawQuery
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	doc, err := s.hub.MemoryReadIndexFor(ctx, s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId")), queryParamFast(rawQ, "scope"), queryParamFast(rawQ, "botId"), queryParamFast(rawQ, "projectId"))
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
func (s *HTTPServer) handleMemoryIndexPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope       string `json:"scope,omitempty"`
		BotID       string `json:"botId,omitempty"`
		ProjectID   string `json:"projectId,omitempty"`
		CallerBotID string `json:"callerBotId,omitempty"`
		Content     string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	callerBotID := strings.TrimSpace(body.CallerBotID)
	zzIf(callerBotID == "", func() { callerBotID = strings.TrimSpace(r.URL.Query().Get("callerBotId")) })
	callerBotID = s.effectiveCallerBotID(r, callerBotID)
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && p.BotID != "" {
		if targetBot := strings.TrimSpace(body.BotID); targetBot != "" && targetBot != p.BotID {
			if s.hub.IsPrivateFor(targetBot, p.BotID) {
				writeMemoryErr(w, fmt.Errorf("%w: bot %q memory is private", hub.ErrForbidden, targetBot))
				return
			}
			if _, ok := s.hub.GetBot(targetBot); !ok {
				writeMemoryErr(w, fmt.Errorf("bot %q not found: %w", targetBot, hub.ErrBotNotFound))
				return
			}
			if !s.requireCrossBotApproval(w, r, p, targetBot, "write_memory_index", fmt.Sprintf("Update MEMORY.md of %q", targetBot), fmt.Sprintf("Bot %q requests permission to overwrite MEMORY.md on bot %q.", p.BotID, targetBot), nil, true) {
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	doc, err := s.hub.MemoryWriteIndexFor(ctx, callerBotID, body.Scope, body.BotID, body.ProjectID, body.Content)
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	s.invalidateManifestAndTriggerFileSync()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": doc.Path, "content": doc.Content, "lines": doc.Lines, "maxLines": doc.MaxLines})
}
func (s *HTTPServer) handleMemoryStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	rawQ := r.URL.RawQuery
	st, err := s.hub.MemoryStatus(ctx, s.effectiveCallerBotID(r, queryParamFast(rawQ, "callerBotId")), queryParamFast(rawQ, "botId"))
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleMemoryDream(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BotID           string `json:"botId,omitempty"`
		ProjectID       string `json:"projectId,omitempty"`
		Force           *bool  `json:"force,omitempty"`
		Days            int    `json:"days,omitempty"`
		ClearCandidates bool   `json:"clearCandidates,omitempty"`
		FlushNotices    bool   `json:"flushNotices,omitempty"`
		DryRun          bool   `json:"dryRun,omitempty"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	force := true
	zzIf(body.Force != nil, func() { force = *body.Force })
	report, err, disconnected := runDetachedWithTimeout(s.hub, r.Context(), s.hub.TurnContext(), 10*time.Minute, func(ctx context.Context) (*hub.DreamRunReport, error) {
		return s.hub.RunMemoryDreamWithOptions(ctx, hub.DreamRunOptions{
			BotID:           body.BotID,
			ProjectID:       body.ProjectID,
			Force:           force,
			LookbackDays:    body.Days,
			ClearCandidates: body.ClearCandidates,
			FlushNoticesNow: body.FlushNotices,
			DryRun:          body.DryRun,
		})
	})
	if disconnected {
		return
	}
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	if !body.DryRun {
		s.invalidateManifestAndTriggerFileSync()
	}
	results := report.Results
	resp := map[string]any{"ok": true, "results": results}
	if report.DryRun {
		resp["dryRun"] = true
	}
	if report.Preview != nil {
		resp["preview"] = report.Preview
	}
	if report.CandidateCleanup != nil {
		resp["candidateCleanup"] = report.CandidateCleanup
	}
	if report.NoticesQueued > 0 {
		resp["noticesQueued"] = report.NoticesQueued
	}
	if report.NoticesFlushed > 0 {
		resp["noticesFlushed"] = report.NoticesFlushed
	}
	if len(results) == 1 {
		resp["botId"], resp["path"], resp["summary"] = results[0].BotID, results[0].DiaryPath, results[0].Summary
		zzIf(results[0].Error != "", func() { resp["error"] = results[0].Error })
	}
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleMemoryReindex(w http.ResponseWriter, r *http.Request) {
	stats, err, disconnected := runDetachedWithTimeout(s.hub, r.Context(), s.hub.TurnContext(), 2*time.Minute, func(ctx context.Context) (memory.SyncStats, error) { return s.hub.MemoryReindex(ctx) })
	if disconnected {
		return
	}
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "docsIndexed": stats.Indexed, "chunksIndexed": stats.Chunks, "scanned": stats.Scanned, "deleted": stats.Deleted})
}
func (s *HTTPServer) handleMemoryImportMagpie(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode   string `json:"mode,omitempty"`
		BotID  string `json:"botId,omitempty"`
		DryRun bool   `json:"dryRun,omitempty"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	res, err, disconnected := runDetachedWithTimeout(s.hub, r.Context(), s.hub.TurnContext(), 1*time.Minute, func(ctx context.Context) (*memory.ImportResult, error) {
		return s.hub.MemoryImportMagpie(ctx, memory.ImportOpts{Mode: body.Mode, BotID: body.BotID, DryRun: body.DryRun})
	})
	if disconnected {
		return
	}
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	resp := map[string]any{"ok": true, "imported": res.Imported, "skipped": res.Skipped, "failed": res.Failed, "globalCount": res.GlobalCount}
	zzIf(len(res.BotCounts) > 0, func() { resp["botCounts"] = res.BotCounts })
	zzIf(len(res.Errors) > 0, func() { resp["errors"] = res.Errors })
	writeJSON(w, http.StatusOK, resp)
}
func (s *HTTPServer) handleMemoryLocalEmbedStatus(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	writeJSON(w, http.StatusOK, s.hub.LocalEmbedStatus())
}
func validateLocalEmbedMirrorURL(raw string) error {
	mirror := strings.TrimSpace(raw)
	if mirror == "" {
		return nil
	}
	if config.ContainsEnvRef(mirror) {
		return errors.New("mirrorUrl must be a literal https:// URL")
	}
	if err := config.ValidateMemoryConfig(&config.MemoryConfig{Embedding: &config.MemoryEmbedConfig{MirrorURL: mirror}}); err != nil {
		return err
	}
	u, err := url.Parse(mirror)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return errors.New("mirrorUrl must use https:// with a valid host")
	}
	if u.User != nil {
		return errors.New("mirrorUrl must not include user credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || strings.Contains(host, "%") || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("mirrorUrl host must not target local or internal addresses")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return errors.New("mirrorUrl must not target private or loopback IP addresses")
		}
		if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return errors.New("mirrorUrl must not target shared address space")
		}
	}
	return nil
}
func (s *HTTPServer) handleMemoryLocalEmbedInstall(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body struct {
		ModelID   string `json:"modelId,omitempty"`
		MirrorURL string `json:"mirrorUrl,omitempty"`
		Activate  *bool  `json:"activate,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !strings.Contains(err.Error(), "EOF") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	if err := validateLocalEmbedMirrorURL(body.MirrorURL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	activate := true
	zzIf(body.Activate != nil, func() { activate = *body.Activate })
	st, err := s.hub.StartLocalEmbedInstall(body.ModelID, strings.TrimSpace(body.MirrorURL), activate)
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}
func (s *HTTPServer) handleMemoryLocalEmbedCancel(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	cancelled := s.hub.CancelLocalEmbedInstall()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled": cancelled, "status": s.hub.LocalEmbedStatus()})
}
func (s *HTTPServer) handleMemoryLocalEmbedUninstall(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	var body struct {
		ModelID       string `json:"modelId,omitempty"`
		RemoveRuntime bool   `json:"removeRuntime,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !strings.Contains(err.Error(), "EOF") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	st, err := s.hub.UninstallLocalEmbed(body.ModelID, body.RemoveRuntime)
	if err != nil {
		writeMemoryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleMemoryLocalEmbedStop(w http.ResponseWriter, r *http.Request) {
	if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
		return
	}
	stopped := s.hub.StopLocalEmbedServer()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped, "status": s.hub.LocalEmbedStatus()})
}
