package project

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxReceivePackHeaderBytes = 4 << 20  // 4 MiB cap on pkt-line command section
	maxReceivePackStatusBytes = 1 << 20  // 1 MiB cap for sniffing report-status stdout
	maxUploadPackBodyBytes    = 16 << 20 // 16 MiB cap on buffered upload-pack negotiation payload
	maxPktLineLen             = 65520
)

var validGitProtocolRe = regexp.MustCompile(`^version=[012](:version=[012])*$`)

// SmartHTTPAuth carries the caller-verified authorization context for a Git Smart HTTP request.
type SmartHTTPAuth struct {
	// AuthorizedNodeID restricts git-receive-pack ref updates strictly to
	// <RefNamespace>/<AuthorizedNodeID>/*. Empty means admin (may push any non-upstream ref).
	AuthorizedNodeID string
	// RefNamespace overrides the default "refs/nodes" ref prefix for namespace enforcement.
	RefNamespace string
	// AllowWrite must be true for git-receive-pack (info/refs advertisement and POST).
	AllowWrite bool
}

// RefUpdate represents a single ref transition requested in a git-receive-pack push.
type RefUpdate struct {
	OldSHA string `json:"oldSha"`
	NewSHA string `json:"newSha"`
	Ref    string `json:"ref"`
}

// SmartHTTPOptions configures a SmartHTTPHandler.
type SmartHTTPOptions struct {
	Mirrors      *MirrorManager
	PathPrefix   string // optional URL path prefix stripped before "<projectId>.git/<subpath>" (e.g. "/api/git/")
	MaxBodyBytes int64  // default: DefaultMaxHTTPBodyBytes (256 MiB)
	AutoEnsure   bool   // create bare mirror automatically if missing (default false)

	// Authorize validates and produces SmartHTTPAuth for each request.
	// When nil, requests run with admin privileges (AllowWrite=true, AuthorizedNodeID="").
	Authorize func(r *http.Request, projectID, service string) (SmartHTTPAuth, error)

	// OnPush is called synchronously after a successful git-receive-pack with confirmed updates.
	OnPush func(projectID, nodeID string, updatedRefs []RefUpdate)
}

// SmartHTTPHandler serves Git Smart HTTP v2 (and v0/v1 fallback) for bare mirrors
// managed by MirrorManager, enforcing strict per-node ref namespace isolation in Go.
type SmartHTTPHandler struct {
	mirrors      *MirrorManager
	pathPrefix   string
	maxBodyBytes int64
	autoEnsure   bool
	authorize    func(r *http.Request, projectID, service string) (SmartHTTPAuth, error)
	onPush       func(projectID, nodeID string, updatedRefs []RefUpdate)
}

// NewSmartHTTPHandler constructs a SmartHTTPHandler from opts.
func NewSmartHTTPHandler(opts SmartHTTPOptions) *SmartHTTPHandler {
	maxBytes := opts.MaxBodyBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxHTTPBodyBytes
	}
	prefix := strings.TrimSpace(opts.PathPrefix)
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return &SmartHTTPHandler{
		mirrors:      opts.Mirrors,
		pathPrefix:   prefix,
		maxBodyBytes: maxBytes,
		autoEnsure:   opts.AutoEnsure,
		authorize:    opts.Authorize,
		onPush:       opts.OnPush,
	}
}

// ServeHTTP parses "<prefix><projectId>.git/<subpath>", authorizes the request, and
// delegates to ServeProjectHTTP.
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

	auth := SmartHTTPAuth{
		RefNamespace: DefaultRefNamespace,
		AllowWrite:   true,
	}
	if h.authorize != nil {
		var authErr error
		auth, authErr = h.authorize(r, projectID, service)
		if authErr != nil {
			status := http.StatusForbidden
			if ErrorCode(authErr) == ErrCodeInvalidProjectID || ErrorCode(authErr) == ErrCodeInvalidRefNamespace {
				status = http.StatusBadRequest
			}
			http.Error(w, authErr.Error(), status)
			return
		}
	}

	h.ServeProjectHTTP(w, r, projectID, subPath, auth)
}

// ServeProjectHTTP handles a pre-routed and pre-authenticated Git Smart HTTP request
// for projectID and subPath ("info/refs", "git-upload-pack", or "git-receive-pack").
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
	auth.RefNamespace = ns

	subPath = strings.TrimPrefix(subPath, "/")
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
		h.handleInfoRefs(w, r, mirrorPath, service)
	case "git-upload-pack":
		h.handleUploadPack(w, r, mirrorPath)
	case "git-receive-pack":
		h.handleReceivePack(w, r, projectID, mirrorPath, auth)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// ParseSmartHTTPRoute extracts projectID and subPath ("info/refs", "git-upload-pack",
// or "git-receive-pack") from rawPath after stripping optional pathPrefix (e.g. "/api/git/").
func ParseSmartHTTPRoute(pathPrefix, rawPath string) (projectID, subPath string, ok bool) {
	p := rawPath
	prefix := strings.TrimSpace(pathPrefix)
	if prefix != "" {
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if !strings.HasPrefix(p, prefix) {
			return "", "", false
		}
		p = strings.TrimPrefix(p, prefix)
	} else {
		p = strings.TrimPrefix(p, "/")
	}
	repoSeg, rest, hasSlash := strings.Cut(p, "/")
	if !hasSlash || repoSeg == "" || rest == "" {
		return "", "", false
	}
	if !strings.HasSuffix(repoSeg, ".git") {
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
	if validGitProtocolRe.MatchString(s) {
		return s
	}
	return ""
}

func pktLine(s string) string {
	return fmt.Sprintf("%04x%s", len(s)+4, s)
}

func (h *SmartHTTPHandler) handleInfoRefs(w http.ResponseWriter, r *http.Request, mirrorPath, service string) {
	subcmd := strings.TrimPrefix(service, "git-")
	var extraEnv []string
	if proto := sanitizeGitProtocolHeader(r.Header.Get("Git-Protocol")); proto != "" {
		extraEnv = append(extraEnv, "GIT_PROTOCOL="+proto)
	}

	args := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-c", "uploadpack.allowFilter=true",
		"-c", "uploadpack.allowAnySHA1InWant=true",
		subcmd, "--stateless-rpc", "--advertise-refs", mirrorPath,
	}
	cmd := exec.CommandContext(r.Context(), "git", args...)
	cmd.Env = mergeGitEnv(extraEnv)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		http.Error(w, msg, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", fmt.Sprintf("application/x-%s-advertisement", service))
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, pktLine("# service="+service+"\n"))
	_, _ = io.WriteString(w, "0000")
	_, _ = w.Write(stdout.Bytes())
}

type limitedBodyReader struct {
	r         io.Reader
	remaining int64
	exceeded  bool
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
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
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
	if uploadLimit > maxUploadPackBodyBytes {
		uploadLimit = maxUploadPackBodyBytes
	}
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

	// Buffer upload-pack requests (bounded negotiation payloads <= 16 MiB) so size-limit
	// violations always return HTTP 413 cleanly before response headers are committed.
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

	args := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-c", "uploadpack.allowFilter=true",
		"-c", "uploadpack.allowAnySHA1InWant=true",
		"upload-pack", "--stateless-rpc", mirrorPath,
	}
	cmd := exec.CommandContext(r.Context(), "git", args...)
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
	_, _ = io.Copy(w, stdoutPipe)
	_ = cmd.Wait()
}

func (h *SmartHTTPHandler) handleReceivePack(w http.ResponseWriter, r *http.Request, projectID, mirrorPath string, auth SmartHTTPAuth) {
	bodyReader, rawLim, decompLim, closeBody, err := h.openRequestBody(r, h.maxBodyBytes)
	if err != nil {
		if errors.Is(err, ErrPayloadTooLarge) {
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
			http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Strictly enforce namespace isolation and upstream immutability BEFORE spawning git receive-pack.
	for _, upd := range commands {
		if err := validateRefUpdateAuth(upd.Ref, auth); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	}

	// Stream the verified command header + remaining PACK data directly to git receive-pack
	// without buffering the entire packfile in memory, while protecting against body limits.
	unlock := h.mirrors.lockProject(projectID)
	unlocked := false
	releaseLock := func() {
		if !unlocked {
			unlocked = true
			unlock()
		}
	}
	defer releaseLock()

	runCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var extraEnv []string
	if proto := sanitizeGitProtocolHeader(r.Header.Get("Git-Protocol")); proto != "" {
		extraEnv = append(extraEnv, "GIT_PROTOCOL="+proto)
	}

	args := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "protocol.ext.allow=never",
		"-c", "receive.denyNonFastForwards=false",
		"-c", "receive.denyDeletes=false",
		"receive-pack", "--stateless-rpc", mirrorPath,
	}
	cmd := exec.CommandContext(runCtx, "git", args...)
	cmd.Env = mergeGitEnv(extraEnv)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	stdoutWriter := &boundedGitWriter{limit: maxReceivePackStatusBytes}
	var stderrBuf bytes.Buffer
	// Capture git receive-pack stdout (small status report) in full up to limit before sending HTTP response
	// so payload-size errors mid-stream still return HTTP 413 cleanly.
	cmd.Stdout = stdoutWriter
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	copyErrCh := make(chan error, 1)
	go func() {
		_, cErr := io.Copy(stdinPipe, io.MultiReader(bytes.NewReader(rawHeader), bodyReader))
		_ = stdinPipe.Close()
		if errors.Is(cErr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
			cancel()
			copyErrCh <- ErrPayloadTooLarge
			return
		}
		copyErrCh <- cErr
	}()

	copyErr := <-copyErrCh
	waitErr := cmd.Wait()
	// Release per-project lock BEFORE writing the HTTP response or invoking OnPush so
	// callbacks touching MirrorManager on projectID cannot self-deadlock.
	releaseLock()

	if errors.Is(copyErr, ErrPayloadTooLarge) || rawLim.exceeded || (decompLim != nil && decompLim.exceeded) {
		http.Error(w, ErrPayloadTooLarge.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	stdoutWriter.mu.Lock()
	stdoutBytes := append([]byte(nil), stdoutWriter.buf.Bytes()...)
	stdoutWriter.mu.Unlock()
	if waitErr != nil && len(stdoutBytes) == 0 {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		http.Error(w, msg, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(stdoutBytes)

	if waitErr == nil && len(commands) > 0 && h.onPush != nil {
		confirmed := extractConfirmedRefUpdates(commands, stdoutBytes)
		if len(confirmed) > 0 {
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

// parseReceivePackCommands reads the pkt-line command section up to and including the
// terminating "0000" flush packet, returning both parsed RefUpdates and raw header bytes.
func parseReceivePackCommands(r io.Reader, maxHeaderBytes int) ([]RefUpdate, []byte, error) {
	var raw bytes.Buffer
	var updates []RefUpdate
	var lenBuf [4]byte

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

		if string(lenBuf[:]) == "0000" {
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
		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			if errors.Is(err, ErrPayloadTooLarge) {
				return nil, nil, ErrPayloadTooLarge
			}
			return nil, nil, newError(ErrCodeInvalidGitRequest, "truncated receive-pack pkt-line payload", err)
		}
		raw.Write(payload)

		// Match Git's packet_read: strip trailing LF before splitting capabilities on NUL.
		line := strings.TrimSuffix(string(payload), "\n")
		var cmdPart string
		if len(updates) == 0 {
			cmdPart, _, _ = strings.Cut(line, "\x00")
		} else {
			if strings.ContainsRune(line, '\x00') {
				return nil, nil, newError(ErrCodeInvalidGitRequest, "unexpected NUL byte in subsequent receive-pack command", nil)
			}
			cmdPart = line
		}

		// Reject push-cert or malformed directives; require strict "<old-sha> <new-sha> <ref>".
		fields := strings.Split(cmdPart, " ")
		if len(fields) != 3 {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "malformed receive-pack ref update command", nil)
		}
		oldSHA, newSHA, refName := fields[0], fields[1], fields[2]
		if err := ValidateRootCommit(oldSHA); err != nil {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "invalid old object id in receive-pack command", err)
		}
		if err := ValidateRootCommit(newSHA); err != nil {
			return nil, nil, newError(ErrCodeInvalidGitRequest, "invalid new object id in receive-pack command", err)
		}
		if err := ValidateRefName(refName); err != nil {
			return nil, nil, newError(ErrCodeInvalidRef, fmt.Sprintf("invalid ref name %q in push", refName), err)
		}

		updates = append(updates, RefUpdate{
			OldSHA: strings.ToLower(oldSHA),
			NewSHA: strings.ToLower(newSHA),
			Ref:    refName,
		})
	}
}

func validateRefUpdateAuth(ref string, auth SmartHTTPAuth) error {
	if err := ValidateRefName(ref); err != nil {
		return err
	}
	if !strings.HasPrefix(ref, "refs/") {
		return newError(ErrCodeRefForbidden, fmt.Sprintf("ref %q must be under refs/", ref), ErrRefForbidden)
	}
	// Case-insensitive check protects case-insensitive filesystems (macOS APFS / Windows NTFS)
	// from bypassing the read-only refs/upstream/* barrier via mixed-case ref names.
	lowerRef := strings.ToLower(ref)
	if lowerRef == UpstreamRefsPrefix || strings.HasPrefix(lowerRef, UpstreamRefsPrefix+"/") {
		return newError(ErrCodeRefForbidden, fmt.Sprintf("ref %q is read-only under %s/*", ref, UpstreamRefsPrefix), ErrRefForbidden)
	}

	if auth.AuthorizedNodeID == "" {
		return nil
	}

	ns, err := NormalizeRefNamespace(auth.RefNamespace)
	if err != nil {
		return err
	}
	allowedPrefix := ns + "/" + auth.AuthorizedNodeID + "/"
	if !strings.HasPrefix(ref, allowedPrefix) || len(ref) <= len(allowedPrefix) {
		return newError(
			ErrCodeRefForbidden,
			fmt.Sprintf("node %q is not authorized to update ref %q (allowed prefix: %s*)", auth.AuthorizedNodeID, ref, allowedPrefix),
			ErrRefForbidden,
		)
	}
	return nil
}

func resolvePushNodeID(auth SmartHTTPAuth, updates []RefUpdate) string {
	if auth.AuthorizedNodeID != "" {
		return auth.AuthorizedNodeID
	}
	ns := auth.RefNamespace
	if ns == "" {
		ns = DefaultRefNamespace
	}
	prefix := ns + "/"
	inferred := ""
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

// extractConfirmedRefUpdates parses git-receive-pack's report-status output (both plain
// pkt-lines and side-band-64k channel 1 packets) so OnPush only fires for refs that
// actually succeeded.
func extractConfirmedRefUpdates(requested []RefUpdate, rawResp []byte) []RefUpdate {
	if len(rawResp) == 0 {
		return requested
	}
	lines := collectStatusPktLines(rawResp)
	if len(lines) == 0 {
		return requested
	}

	sawReport := false
	unpackOK := false
	okRefs := make(map[string]bool, len(requested))
	for _, line := range lines {
		trimmed := strings.TrimSuffix(line, "\n")
		switch {
		case trimmed == "unpack ok":
			sawReport = true
			unpackOK = true
		case strings.HasPrefix(trimmed, "unpack "):
			sawReport = true
			unpackOK = false
		case strings.HasPrefix(trimmed, "ok "):
			sawReport = true
			okRefs[strings.TrimPrefix(trimmed, "ok ")] = true
		case strings.HasPrefix(trimmed, "ng "):
			sawReport = true
		}
	}
	if !sawReport {
		return requested
	}
	if !unpackOK {
		return nil
	}
	var confirmed []RefUpdate
	for _, u := range requested {
		if okRefs[u.Ref] {
			confirmed = append(confirmed, u)
		}
	}
	return confirmed
}

func collectStatusPktLines(raw []byte) []string {
	var sideband1 bytes.Buffer
	var direct []string

	pos := 0
	for pos+4 <= len(raw) {
		hexLen := string(raw[pos : pos+4])
		pos += 4
		if hexLen == "0000" || hexLen == "0001" || hexLen == "0002" {
			continue
		}
		n, err := strconv.ParseInt(hexLen, 16, 32)
		if err != nil || n < 4 || pos+int(n)-4 > len(raw) {
			break
		}
		payload := raw[pos : pos+int(n)-4]
		pos += int(n) - 4
		if len(payload) == 0 {
			continue
		}
		switch payload[0] {
		case 1:
			sideband1.Write(payload[1:])
		case 2, 3:
			// Progress or error sideband; ignore for status line parsing.
		default:
			direct = append(direct, string(payload))
		}
	}

	if sideband1.Len() > 0 {
		return parsePlainPktLines(sideband1.Bytes())
	}
	return direct
}

func parsePlainPktLines(raw []byte) []string {
	var out []string
	pos := 0
	for pos+4 <= len(raw) {
		hexLen := string(raw[pos : pos+4])
		pos += 4
		if hexLen == "0000" || hexLen == "0001" || hexLen == "0002" {
			continue
		}
		n, err := strconv.ParseInt(hexLen, 16, 32)
		if err != nil || n < 4 || pos+int(n)-4 > len(raw) {
			break
		}
		out = append(out, string(raw[pos:pos+int(n)-4]))
		pos += int(n) - 4
	}
	return out
}
