package project

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxReceivePackHeaderBytes     = 4 << 20
	maxReceivePackStatusBytes     = 1 << 20
	maxUploadPackBodyBytes        = 16 << 20
	maxPktLineLen                 = 65520
	receivePack413FastRejectTTL   = 5 * time.Minute
	maxReceivePack413CacheSize    = 256
	receivePackEOFGraceBeforeKill = 1 * time.Second
)

type receivePack413Key struct {
	projectID   string
	commandsHex string
	mirrorEpoch uint64
}

var (
	validGitProtocolRe   = regexp.MustCompile(`^version=[012](:version=[012])*$`)
	smartHTTPCopyBufPool = sync.Pool{New: func() any { b := make([]byte, 32*1024); return &b }}
)

type SmartHTTPAuth struct {
	AuthorizedNodeID, RefNamespace string
	AllowWrite                     bool
}
type RefUpdate struct {
	OldSHA string `json:"oldSha"`
	NewSHA string `json:"newSha"`
	Ref    string `json:"ref"`
}
type SmartHTTPOptions struct {
	Mirrors      *MirrorManager
	PathPrefix   string
	MaxBodyBytes int64
	AutoEnsure   bool
	Authorize    func(r *http.Request, projectID, service string) (SmartHTTPAuth, error)
	OnPush       func(projectID, nodeID string, updatedRefs []RefUpdate)
}
type SmartHTTPHandler struct {
	mirrors       *MirrorManager
	pathPrefix    string
	maxBodyBytes  int64
	autoEnsure    bool
	authorize     func(r *http.Request, projectID, service string) (SmartHTTPAuth, error)
	onPush        func(projectID, nodeID string, updatedRefs []RefUpdate)
	infoRefsCache *infoRefsCache
	recent413Mu   sync.Mutex
	recent413     map[receivePack413Key]time.Time
}

func NewSmartHTTPHandler(opts SmartHTTPOptions) *SmartHTTPHandler {
	maxBytes := opts.MaxBodyBytes
	zzIf(maxBytes <= 0, func() { maxBytes = DefaultMaxHTTPBodyBytes })
	prefix := strings.TrimSpace(opts.PathPrefix)
	zzIf(prefix != "" && !strings.HasSuffix(prefix, "/"), func() { prefix += "/" })
	return &SmartHTTPHandler{
		mirrors:       opts.Mirrors,
		pathPrefix:    prefix,
		maxBodyBytes:  maxBytes,
		autoEnsure:    opts.AutoEnsure,
		authorize:     opts.Authorize,
		onPush:        opts.OnPush,
		infoRefsCache: newInfoRefsCache(defaultInfoRefsCacheMaxEntries),
		recent413:     make(map[receivePack413Key]time.Time),
	}
}

func fingerprintReceivePackCommands(commands []RefUpdate) string {
	if len(commands) == 0 {
		return ""
	}
	lines := make([]string, len(commands))
	for i, c := range commands {
		lines[i] = c.OldSHA + " " + c.NewSHA + " " + c.Ref
	}
	sort.Strings(lines)
	sum := sha256.New()
	for _, l := range lines {
		_, _ = sum.Write([]byte(l))
		_, _ = sum.Write([]byte{'\n'})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func (h *SmartHTTPHandler) shouldFastReject413(projectID, cmdFP string, epoch uint64, now time.Time) bool {
	if h == nil || cmdFP == "" {
		return false
	}
	key := receivePack413Key{projectID: projectID, commandsHex: cmdFP, mirrorEpoch: epoch}
	h.recent413Mu.Lock()
	defer h.recent413Mu.Unlock()
	if h.recent413 == nil {
		return false
	}
	exp, ok := h.recent413[key]
	if !ok {
		return false
	}
	if now.After(exp) {
		delete(h.recent413, key)
		return false
	}
	return true
}

func (h *SmartHTTPHandler) recordRecent413(projectID, cmdFP string, epoch uint64, now time.Time) {
	if h == nil || cmdFP == "" {
		return
	}
	key := receivePack413Key{projectID: projectID, commandsHex: cmdFP, mirrorEpoch: epoch}
	h.recent413Mu.Lock()
	if h.recent413 == nil {
		h.recent413 = make(map[receivePack413Key]time.Time)
	}
	if len(h.recent413) >= maxReceivePack413CacheSize {
		for k, exp := range h.recent413 {
			if now.After(exp) {
				delete(h.recent413, k)
			}
		}
		if len(h.recent413) >= maxReceivePack413CacheSize {
			clear(h.recent413)
		}
	}
	h.recent413[key] = now.Add(receivePack413FastRejectTTL)
	h.recent413Mu.Unlock()
}

func (h *SmartHTTPHandler) clearRecent413ForProject(projectID string) {
	if h == nil {
		return
	}
	h.recent413Mu.Lock()
	for k := range h.recent413 {
		if k.projectID == projectID {
			delete(h.recent413, k)
		}
	}
	h.recent413Mu.Unlock()
}
func (h *SmartHTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	projectID, subPath, ok := h.parseRoute(r.URL.Path)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := ValidateProjectID(projectID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	service, err := resolveRequestedService(r.Method, subPath, r.URL.Query().Get("service"))
	if err != nil {
		http.Error(w, err.Error(), httpStatusForGitRouteErr(err))
		return
	}
	auth := SmartHTTPAuth{RefNamespace: DefaultRefNamespace, AllowWrite: true}
	if h.authorize != nil {
		var authErr error
		if auth, authErr = h.authorize(r, projectID, service); authErr != nil {
			status := http.StatusForbidden
			zzIf(ErrorCode(authErr) == ErrCodeInvalidProjectID || ErrorCode(authErr) == ErrCodeInvalidRefNamespace, func() { status = http.StatusBadRequest })
			http.Error(w, authErr.Error(), status)
			return
		}
	}
	h.ServeProjectHTTP(w, r, projectID, subPath, auth)
}
func (h *SmartHTTPHandler) ServeProjectHTTP(w http.ResponseWriter, r *http.Request, projectID, subPath string, auth SmartHTTPAuth) {
	if h.mirrors == nil {
		http.Error(w, "mirror manager unavailable", http.StatusInternalServerError)
		return
	}
	if err := ValidateProjectID(projectID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if auth.AuthorizedNodeID != "" {
		if err := ValidateNodeID(auth.AuthorizedNodeID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	ns, err := NormalizeRefNamespace(auth.RefNamespace)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	auth.RefNamespace, subPath = ns, strings.TrimPrefix(subPath, "/")
	service, err := resolveRequestedService(r.Method, subPath, r.URL.Query().Get("service"))
	if err != nil {
		http.Error(w, err.Error(), httpStatusForGitRouteErr(err))
		return
	}
	if service == "git-receive-pack" && !auth.AllowWrite {
		http.Error(w, "write access forbidden", http.StatusForbidden)
		return
	}
	var mirrorPath string
	if h.mirrors.MirrorExists(projectID) {
		mirrorPath, err = h.mirrors.MirrorPath(projectID)
	} else if h.autoEnsure {
		mirrorPath, err = h.mirrors.EnsureMirror(r.Context(), projectID)
	} else {
		http.Error(w, "project mirror not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	switch subPath {
	case "info/refs":
		h.handleInfoRefs(w, r, projectID, mirrorPath, service)
	case "git-upload-pack":
		h.handleUploadPack(w, r, mirrorPath)
	case "git-receive-pack":
		h.handleReceivePack(w, r, projectID, mirrorPath, auth)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}
func ParseSmartHTTPRoute(pathPrefix, rawPath string) (projectID, subPath string, ok bool) {
	p, prefix := rawPath, strings.TrimSpace(pathPrefix)
	if prefix != "" {
		zzIf(!strings.HasSuffix(prefix, "/"), func() { prefix += "/" })
		if !strings.HasPrefix(p, prefix) {
			return "", "", false
		}
		p = strings.TrimPrefix(p, prefix)
	} else {
		p = strings.TrimPrefix(p, "/")
	}
	repoSeg, rest, hasSlash := strings.Cut(p, "/")
	if !hasSlash || repoSeg == "" || rest == "" || !strings.HasSuffix(repoSeg, ".git") {
		return "", "", false
	}
	projectID = strings.TrimSuffix(repoSeg, ".git")
	return projectID, rest, true
}
func (h *SmartHTTPHandler) parseRoute(rawPath string) (projectID, subPath string, ok bool) {
	return ParseSmartHTTPRoute(h.pathPrefix, rawPath)
}
func resolveRequestedService(method, subPath, queryService string) (string, error) {
	switch subPath {
	case "info/refs":
		if method != http.MethodGet {
			return "", newError(ErrCodeInvalidGitRequest, "method not allowed", nil)
		}
		switch queryService {
		case "git-upload-pack", "git-receive-pack":
			return queryService, nil
		default:
			return "", newError(ErrCodeInvalidGitRequest, "unsupported or missing git service", nil)
		}
	case "git-upload-pack":
		if method != http.MethodPost {
			return "", newError(ErrCodeInvalidGitRequest, "method not allowed", nil)
		}
		return "git-upload-pack", nil
	case "git-receive-pack":
		if method != http.MethodPost {
			return "", newError(ErrCodeInvalidGitRequest, "method not allowed", nil)
		}
		return "git-receive-pack", nil
	default:
		return "", newError(ErrCodeMirrorNotFound, "not found", nil)
	}
}
func httpStatusForGitRouteErr(err error) int {
	if ErrorCode(err) == ErrCodeMirrorNotFound {
		return http.StatusNotFound
	}
	if strings.Contains(err.Error(), "method not allowed") {
		return http.StatusMethodNotAllowed
	}
	return http.StatusBadRequest
}
func sanitizeGitProtocolHeader(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	return zzPick(validGitProtocolRe.MatchString(s), s, "")
}
func pktLine(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
const gitInfoRefsTimeout = 15 * time.Second

func (h *SmartHTTPHandler) handleInfoRefs(w http.ResponseWriter, r *http.Request, projectID, mirrorPath, service string) {
	ctx, cancel := context.WithTimeout(r.Context(), gitInfoRefsTimeout)
	defer cancel()
	subcmd := strings.TrimPrefix(service, "git-")
	proto := sanitizeGitProtocolHeader(r.Header.Get("Git-Protocol"))
	var extraEnv []string
	if proto != "" {
		extraEnv = append(extraEnv, "GIT_PROTOCOL="+proto)
	}
	loadWirePayload := func(loadCtx context.Context) ([]byte, error) {
		args := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-c", "transfer.hideRefs=refs/pebble-staging", "-c", "uploadpack.allowFilter=true", "-c", "uploadpack.allowAnySHA1InWant=true", subcmd, "--stateless-rpc", "--advertise-refs", mirrorPath}
		cmd := exec.CommandContext(loadCtx, "git", args...)
		cmd.Env = mergeGitEnv(extraEnv)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			zzIf(msg == "", func() { msg = err.Error() })
			return nil, errors.New(msg)
		}
		header := pktLine("# service="+service+"\n") + "0000"
		out := make([]byte, len(header)+stdout.Len())
		copy(out, header)
		copy(out[len(header):], stdout.Bytes())
		return out, nil
	}

	if service == "git-upload-pack" && h.infoRefsCache != nil {
		entry, err := h.infoRefsCache.GetOrLoad(
			ctx,
			mirrorPath,
			service,
			proto,
			func() uint64 { return h.mirrors.mirrorCacheEpoch(projectID) },
			loadWirePayload,
		)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeInfoRefsResponse(w, r, service, entry)
		return
	}

	payload, err := loadWirePayload(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", fmt.Sprintf("application/x-%s-advertisement", service))
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

type limitedBodyReader struct {
	r         io.Reader
	remaining int64
	exceeded  bool
}

type readErrRecorder struct {
	r   io.Reader
	err error
}

func (rr *readErrRecorder) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && rr.err == nil {
		rr.err = err
	}
	return n, err
}

func (l *limitedBodyReader) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		var probe [1]byte
		n, err := l.r.Read(probe[:])
		if n > 0 {
			l.exceeded = true
			return 0, ErrPayloadTooLarge
		}
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	zzIf(int64(len(p)) > l.remaining, func() { p = p[:l.remaining] })
	n, err := l.r.Read(p)
	l.remaining -= int64(n)
	return n, err
}
func (h *SmartHTTPHandler) openRequestBody(r *http.Request, maxBytes int64) (io.Reader, *limitedBodyReader, *limitedBodyReader, func(), error) {
	if r.ContentLength > maxBytes {
		return nil, nil, nil, nil, newError(ErrCodePayloadTooLarge, "request body exceeds maximum allowed size", ErrPayloadTooLarge)
	}
	rawLim := &limitedBodyReader{r: r.Body, remaining: maxBytes}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		gz, err := gzip.NewReader(rawLim)
		if err != nil {
			return nil, rawLim, nil, nil, newError(ErrCodeInvalidGitRequest, "invalid gzip request body", err)
		}
		decompLim := &limitedBodyReader{r: gz, remaining: maxBytes}
		return decompLim, rawLim, decompLim, func() { _ = gz.Close() }, nil
	}
	return rawLim, rawLim, nil, func() {}, nil
}
func (h *SmartHTTPHandler) handleUploadPack(w http.ResponseWriter, r *http.Request, mirrorPath string) {
	uploadLimit := h.maxBodyBytes
	uploadLimit = min(uploadLimit, maxUploadPackBodyBytes)
	bodyReader, rawLim, decompLim, closeBody, err := h.openRequestBody(r, uploadLimit)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer closeBody()
	reqBytes, err := io.ReadAll(bodyReader)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	var extraEnv []string
	if proto := sanitizeGitProtocolHeader(r.Header.Get("Git-Protocol")); proto != "" {
		extraEnv = append(extraEnv, "GIT_PROTOCOL="+proto)
	}
	args := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-c", "transfer.hideRefs=refs/pebble-staging", "-c", "uploadpack.allowFilter=true", "-c", "uploadpack.allowAnySHA1InWant=true", "upload-pack", "--stateless-rpc", mirrorPath}
	cmd := exec.CommandContext(r.Context(), "git", args...)
	ConfigureGitProcessGroup(cmd)
	cmd.Env = mergeGitEnv(extraEnv)
	cmd.Stdin = bytes.NewReader(reqBytes)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	bufPtr := smartHTTPCopyBufPool.Get().(*[]byte)
	_, _ = io.CopyBuffer(w, stdoutPipe, *bufPtr)
	smartHTTPCopyBufPool.Put(bufPtr)
	_ = cmd.Wait()
}
func (h *SmartHTTPHandler) handleReceivePack(w http.ResponseWriter, r *http.Request, projectID, mirrorPath string, auth SmartHTTPAuth) {
	bodyReader, rawLim, decompLim, closeBody, err := h.openRequestBody(r, h.maxBodyBytes)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) {
			_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	defer closeBody()
	commands, rawHeader, err := parseReceivePackCommands(bodyReader, maxReceivePackHeaderBytes)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
			http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// If command header parsing exhausted the byte budget exactly, probe one more
	// byte before spawning git-receive-pack so an early exit/EPIPE from git (e.g.
	// on a "0000..." gzip bomb) cannot mask a 413 with 200 OK.
	if len(commands) == 0 {
		// Flush-only payloads ("0000") make git-receive-pack exit immediately,
		// which can EPIPE before stdin copying detects an oversized trailing/gzip body.
		if _, derr := io.Copy(io.Discard, bodyReader); errors.Is(derr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
			http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
	} else if rawLim.remaining == 0 || (decompLim != nil && decompLim.remaining == 0) {
		var probe [1]byte
		if _, perr := bodyReader.Read(probe[:]); errors.Is(perr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
			http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
	}
	for _, upd := range commands {
		if err := validateRefUpdateAuth(upd.Ref, auth); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	}
	cmdFP := fingerprintReceivePackCommands(commands)
	mirrorEpoch := h.mirrors.mirrorCacheEpoch(projectID)
	if h.shouldFastReject413(projectID, cmdFP, mirrorEpoch, time.Now()) {
		_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
		http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	unlock, unlocked := h.mirrors.lockProject(projectID), false
	releaseLock := func() {
		if !unlocked {
			unlocked = true
			unlock()
		}
	}
	defer releaseLock()
	allowBackfill := strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pebble-Allow-Backfill")), "1") || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Pebble-Allow-Backfill")), "true")
	if !allowBackfill && len(commands) > 0 {
		if err := checkReceivePackAntiBackfill(r.Context(), mirrorPath, commands); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	}
	runCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var extraEnv []string
	if proto := sanitizeGitProtocolHeader(r.Header.Get("Git-Protocol")); proto != "" {
		extraEnv = append(extraEnv, "GIT_PROTOCOL="+proto)
	}
	args := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never", "-c", "transfer.hideRefs=refs/pebble-staging", "-c", "receive.denyNonFastForwards=false", "-c", "receive.denyDeletes=false", "receive-pack", "--stateless-rpc", mirrorPath}
	cmd := exec.CommandContext(runCtx, "git", args...)
	ConfigureGitProcessGroup(cmd)
	cmd.Env = mergeGitEnv(extraEnv)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stdoutWriter := &boundedGitWriter{limit: maxReceivePackStatusBytes}
	var stderrBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdoutWriter, &stderrBuf
	preTmp := SnapshotMirrorTmpArtifacts(mirrorPath)
	if err := cmd.Start(); err != nil {
		_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	bodyReadErr := &readErrRecorder{r: bodyReader}
	copyErrCh := make(chan error, 1)
	var killTimerMu sync.Mutex
	var killTimer *time.Timer
	go func() {
		bufPtr := smartHTTPCopyBufPool.Get().(*[]byte)
		_, cErr := io.CopyBuffer(stdinPipe, io.MultiReader(bytes.NewReader(rawHeader), bodyReadErr), *bufPtr)
		smartHTTPCopyBufPool.Put(bufPtr)
		_ = stdinPipe.Close()
		if errors.Is(cErr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			// Give git-receive-pack a brief window after stdin EOF to reap its
			// child git-index-pack and clean its quarantine directory before SIGKILL.
			killTimerMu.Lock()
			killTimer = time.AfterFunc(receivePackEOFGraceBeforeKill, cancel)
			killTimerMu.Unlock()
			copyErrCh <- ErrPayloadTooLarge
			return
		}
		if bodyReadErr.err != nil {
			cancel()
		}
		copyErrCh <- cErr
	}()
	copyErr, waitErr := <-copyErrCh, cmd.Wait()
	killTimerMu.Lock()
	if killTimer != nil {
		killTimer.Stop()
	}
	killTimerMu.Unlock()
	payloadExceeded := errors.Is(copyErr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded)
	clientAborted := !payloadExceeded && (r.Context().Err() != nil || bodyReadErr.err != nil)
	if waitErr == nil && !payloadExceeded && !clientAborted {
		h.mirrors.InvalidateInspectCache(projectID)
		h.infoRefsCache.Invalidate(mirrorPath)
		h.clearRecent413ForProject(projectID)
	}
	if payloadExceeded {
		h.recordRecent413(projectID, cmdFP, mirrorEpoch, time.Now())
	}
	if payloadExceeded || clientAborted || copyErr != nil || waitErr != nil {
		// Kill any remaining process-group children (e.g. git index-pack) before
		// removing tmp_objdir-* quarantine dirs or tmp_pack_* files created
		// during this aborted receive-pack run (still holding per-project lock).
		cancel()
		if cmd.Process != nil {
			WaitGitProcessGroupExit(cmd.Process.Pid, 2*time.Second)
		}
		removed, reclaimed := CleanOrphanMirrorTmpArtifacts(mirrorPath, preTmp)
		staleRemoved, staleReclaimed := CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
		if totalRemoved := removed + staleRemoved; totalRemoved > 0 {
			log.Printf("[projects] receive-pack aborted for %q (413=%v); cleaned %d orphan mirror tmp artifact(s) (%d bytes)", projectID, payloadExceeded, totalRemoved, reclaimed+staleReclaimed)
		}
	}
	releaseLock()
	if payloadExceeded {
		http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	if clientAborted {
		msg := "client aborted git-receive-pack upload"
		if bodyReadErr.err != nil {
			msg = bodyReadErr.err.Error()
		} else if ctxErr := r.Context().Err(); ctxErr != nil {
			msg = ctxErr.Error()
		}
		http.Error(w, msg, http.StatusRequestTimeout)
		return
	}
	stdoutWriter.mu.Lock()
	stdoutBytes := stdoutWriter.buf.Bytes()
	stdoutWriter.mu.Unlock()
	if waitErr != nil && len(stdoutBytes) == 0 {
		msg := strings.TrimSpace(stderrBuf.String())
		zzIf(msg == "", func() { msg = waitErr.Error() })
		http.Error(w, msg, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if _, _ = w.Write(stdoutBytes); waitErr == nil && len(commands) > 0 && h.onPush != nil {
		if confirmed := extractConfirmedRefUpdates(commands, stdoutBytes); len(confirmed) > 0 {
			nodeID := resolvePushNodeID(auth, confirmed)
			h.onPush(projectID, nodeID, confirmed)
		}
	}
}
func parseStrictPktLineLen(lenBuf [4]byte) (int, bool) {
	var val int
	for _, b := range lenBuf {
		var d int
		switch {
		case b >= '0' && b <= '9':
			d = int(b - '0')
		case b >= 'a' && b <= 'f':
			d = int(b-'a') + 10
		case b >= 'A' && b <= 'F':
			d = int(b-'A') + 10
		default:
			return 0, false
		}
		val = (val << 4) | d
	}
	return val, true
}
func toLowerASCIIIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func parseReceivePackCommands(r io.Reader, maxHeaderBytes int) ([]RefUpdate, []byte, error) {
	var raw bytes.Buffer
	var updates []RefUpdate
	var lenBuf [4]byte
	var payloadScratch [512]byte
	for {
		if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
			if errors.Is(err, ErrPayloadTooLarge) {
				return nil, nil, ErrPayloadTooLarge
			}
			if errors.Is(err, io.EOF) && raw.Len() == 0 {
				return nil, nil, newError(ErrCodeInvalidGitRequest, "empty receive-pack request body", nil)
			}
			return nil, nil, newError(ErrCodeInvalidGitRequest, "truncated receive-pack pkt-line header", err)
		}
		if raw.Len()+4 > maxHeaderBytes {
			return nil, nil, newError(ErrCodePayloadTooLarge, "receive-pack command header exceeds limit", ErrPayloadTooLarge)
		}
		raw.Write(lenBuf[:])
		if lenBuf == [4]byte{'0', '0', '0', '0'} {
			return updates, raw.Bytes(), nil
		}
		pktLen, ok := parseStrictPktLineLen(lenBuf)
		if !ok || pktLen < 4 || pktLen > maxPktLineLen {
			return nil, nil, newError(ErrCodeInvalidGitRequest, fmt.Sprintf("invalid receive-pack pkt-line length %q", string(lenBuf[:])), nil)
		}
		payloadLen := pktLen - 4
		if raw.Len()+payloadLen > maxHeaderBytes {
			return nil, nil, newError(ErrCodePayloadTooLarge, "receive-pack command header exceeds limit", ErrPayloadTooLarge)
		}
		var payload []byte
		if payloadLen <= len(payloadScratch) {
			payload = payloadScratch[:payloadLen]
		} else {
			payload = make([]byte, payloadLen)
		}
		if _, err := io.ReadFull(r, payload); err != nil {
			if errors.Is(err, ErrPayloadTooLarge) {
				return nil, nil, ErrPayloadTooLarge
			}
			return nil, nil, newError(ErrCodeInvalidGitRequest, "truncated receive-pack pkt-line payload", err)
		}
		raw.Write(payload)
		if len(payload) > 0 && payload[len(payload)-1] == '\n' {
			payload = payload[:len(payload)-1]
		}
		var cmdBytes []byte
		if len(updates) == 0 {
			if nulIdx := bytes.IndexByte(payload, 0); nulIdx >= 0 {
				cmdBytes = payload[:nulIdx]
			} else {
				cmdBytes = payload
			}
		} else {
			if bytes.IndexByte(payload, 0) >= 0 {
				return nil, nil, newError(ErrCodeInvalidGitRequest, "unexpected NUL byte in subsequent receive-pack command", nil)
			}
			cmdBytes = payload
		}
		cmdStr := string(cmdBytes)
		oldSHA, rest1, ok1 := strings.Cut(cmdStr, " ")
		if !ok1 {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "malformed receive-pack ref update command", nil)
		}
		newSHA, refName, ok2 := strings.Cut(rest1, " ")
		if !ok2 || strings.IndexByte(refName, ' ') >= 0 {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "malformed receive-pack ref update command", nil)
		}
		if err := ValidateRootCommit(oldSHA); err != nil {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "invalid old object id in receive-pack command", err)
		}
		if err := ValidateRootCommit(newSHA); err != nil {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "invalid new object id in receive-pack command", err)
		}
		if err := ValidateRefName(refName); err != nil {
			return nil, nil, newError(ErrCodeInvalidRef, fmt.Sprintf("invalid ref name %q in push", refName), err)
		}
		updates = append(updates, RefUpdate{OldSHA: toLowerASCIIIfNeeded(oldSHA), NewSHA: toLowerASCIIIfNeeded(newSHA), Ref: refName})
	}
}
func validateRefUpdateAuth(ref string, auth SmartHTTPAuth) error {
	if err := ValidateRefName(ref); err != nil {
		return err
	}
	if !strings.HasPrefix(ref, "refs/") {
		return newError(ErrCodeRefForbidden, fmt.Sprintf("ref %q must be under refs/", ref), ErrRefForbidden)
	}
	if lowerRef := strings.ToLower(ref); lowerRef == UpstreamRefsPrefix || strings.HasPrefix(lowerRef, UpstreamRefsPrefix+"/") {
		return newError(ErrCodeRefForbidden, fmt.Sprintf("ref %q is read-only under %s/*", ref, UpstreamRefsPrefix), ErrRefForbidden)
	}
	if auth.AuthorizedNodeID == "" {
		return nil
	}
	ns, err := NormalizeRefNamespace(auth.RefNamespace)
	if err != nil {
		return err
	}
	if allowedPrefix := ns + "/" + auth.AuthorizedNodeID + "/"; !strings.HasPrefix(ref, allowedPrefix) || len(ref) <= len(allowedPrefix) {
		return newError(ErrCodeRefForbidden, fmt.Sprintf("node %q is not authorized to update ref %q (allowed prefix: %s*)", auth.AuthorizedNodeID, ref, allowedPrefix), ErrRefForbidden)
	}
	return nil
}
func resolvePushNodeID(auth SmartHTTPAuth, updates []RefUpdate) string {
	if auth.AuthorizedNodeID != "" {
		return auth.AuthorizedNodeID
	}
	ns := auth.RefNamespace
	ns = cmp.Or(ns, DefaultRefNamespace)
	prefix, inferred := ns+"/", ""
	for _, u := range updates {
		if !strings.HasPrefix(u.Ref, prefix) {
			return ""
		}
		seg, _, ok := strings.Cut(strings.TrimPrefix(u.Ref, prefix), "/")
		if !ok || seg == "" {
			return ""
		}
		if inferred == "" {
			inferred = seg
		} else if inferred != seg {
			return ""
		}
	}
	return inferred
}
func extractConfirmedRefUpdates(requested []RefUpdate, rawResp []byte) []RefUpdate {
	if len(rawResp) == 0 {
		return requested
	}
	sawAny, sawReport, unpackOK := false, false, false
	okRefs := make(map[string]bool, len(requested))
	processLine := func(line []byte) {
		sawAny = true
		if len(line) > 0 && line[len(line)-1] == '\n' {
			line = line[:len(line)-1]
		}
		switch {
		case string(line) == "unpack ok":
			sawReport, unpackOK = true, true
		case bytes.HasPrefix(line, []byte("unpack ")):
			sawReport, unpackOK = true, false
		case bytes.HasPrefix(line, []byte("ok ")):
			sawReport = true
			okRefs[string(line[3:])] = true
		case bytes.HasPrefix(line, []byte("ng ")):
			sawReport = true
		}
	}
	forEachStatusPktLine(rawResp, processLine)
	if !sawAny || !sawReport {
		return requested
	}
	if !unpackOK {
		return nil
	}
	confirmed := make([]RefUpdate, 0, len(requested))
	for _, u := range requested {
		if okRefs[u.Ref] {
			confirmed = append(confirmed, u)
		}
	}
	return confirmed
}
func forEachStatusPktLine(raw []byte, fn func([]byte)) {
	var sideband1 []byte
	var direct [][]byte
	pos := 0
	for pos+4 <= len(raw) {
		n, ok := parseStrictPktLineLen([4]byte(raw[pos : pos+4]))
		pos += 4
		if !ok {
			break
		}
		if n <= 2 {
			continue
		}
		if n < 4 || pos+n-4 > len(raw) {
			break
		}
		payload := raw[pos : pos+n-4]
		pos += n - 4
		if len(payload) == 0 {
			continue
		}
		switch payload[0] {
		case 1:
			if sideband1 == nil {
				sideband1 = make([]byte, 0, len(raw))
			}
			sideband1 = append(sideband1, payload[1:]...)
		case 2, 3:
		default:
			direct = append(direct, payload)
		}
	}
	if len(sideband1) > 0 {
		forEachPlainPktLine(sideband1, fn)
		return
	}
	for _, line := range direct {
		fn(line)
	}
}
func forEachPlainPktLine(raw []byte, fn func([]byte)) {
	pos := 0
	for pos+4 <= len(raw) {
		n, ok := parseStrictPktLineLen([4]byte(raw[pos : pos+4]))
		pos += 4
		if !ok {
			break
		}
		if n <= 2 {
			continue
		}
		if n < 4 || pos+n-4 > len(raw) {
			break
		}
		fn(raw[pos : pos+n-4])
		pos += n - 4
	}
}

const zeroGitOID = "0000000000000000000000000000000000000000"

func isGuardedBranchHeadRef(ref string) bool {
	if strings.HasPrefix(ref, UpstreamRefsPrefix+"/heads/") {
		return true
	}
	if strings.Contains(ref, "/heads/") && strings.HasPrefix(ref, "refs/") {
		return true
	}
	return false
}

// checkReceivePackAntiBackfill rejects stale branch-head pushes where the
// incoming commit is a strict ancestor of the mirror's current commit for that
// ref (preventing an offline-reconnected node from backfilling older commits
// over newer cluster state). Diverged amends/rebases are unaffected because
// the new commit is not an ancestor of the existing commit.
func checkReceivePackAntiBackfill(ctx context.Context, mirrorPath string, commands []RefUpdate) error {
	for _, upd := range commands {
		if !isGuardedBranchHeadRef(upd.Ref) {
			continue
		}
		newSHA := strings.TrimSpace(upd.NewSHA)
		if newSHA == "" || newSHA == zeroGitOID {
			continue
		}
		curOut, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", "--quiet", upd.Ref)
		if err != nil {
			continue
		}
		curSHA := strings.TrimSpace(curOut)
		if curSHA == "" || strings.EqualFold(curSHA, newSHA) {
			continue
		}
		if _, ancErr := runGitReadOnly(ctx, mirrorPath, "merge-base", "--is-ancestor", newSHA, curSHA); ancErr == nil {
			return fmt.Errorf("stale_backfill_rejected: ref %s incoming %s is strictly older than mirror %s", upd.Ref, shortSHAForErr(newSHA), shortSHAForErr(curSHA))
		}
	}
	return nil
}

func shortSHAForErr(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
