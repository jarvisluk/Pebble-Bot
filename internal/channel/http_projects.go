package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/project"
	"bot-hub/internal/tunnel"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (s *HTTPServer) requireProjectAdmin(w http.ResponseWriter, r *http.Request) bool {
	if p := authPrincipalFromRequest(r); p.Kind != principalAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin privileges required", "code": "forbidden"})
		return false
	}
	return true
}
func (s *HTTPServer) requireProjectRegisterAccess(w http.ResponseWriter, r *http.Request) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind == principalAdmin {
		return true
	}
	if p.Kind == principalScoped && p.TaskID == "" && !strings.EqualFold(strings.TrimSpace(p.Role), "computer_use") {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin or coordinator bot privileges required", "code": "forbidden"})
	return false
}
func validateScopedProjectCreate(w http.ResponseWriter, req hub.ProjectCreateRequest) bool {
	if mode := strings.ToLower(strings.TrimSpace(req.Relay.Mode)); mode != "" && mode != project.RelayModeHubMirror {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots may only register projects using hub_mirror relay mode", "code": "forbidden"})
		return false
	}
	if strings.TrimSpace(req.Relay.URL) != "" || strings.TrimSpace(req.Relay.CredEnvVar) != "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot configure custom relay URLs or credential env vars", "code": "forbidden"})
		return false
	}
	if req.Upstream != nil {
		if strings.TrimSpace(req.Upstream.CredEnvVar) != "" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot configure upstream credential env vars", "code": "forbidden"})
			return false
		}
		if strings.TrimSpace(req.Upstream.URL) != "" && project.IsLocalOrFileRemoteURL(req.Upstream.URL) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot configure local or file:// upstream URLs", "code": "forbidden"})
			return false
		}
	}
	if strings.EqualFold(strings.TrimSpace(req.Sync.AutoFastForward), project.AutoFFCleanCurrent) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot enable clean_current auto fast-forward", "code": "forbidden"})
		return false
	}
	if req.InitialMount != nil && strings.EqualFold(strings.TrimSpace(req.InitialMount.AutoFastForward), project.AutoFFCleanCurrent) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot enable clean_current auto fast-forward", "code": "forbidden"})
		return false
	}
	return true
}
func (s *HTTPServer) projectRequestContext(r *http.Request) context.Context {
	ctx := scopedCallerContext(r)
	p := authPrincipalFromRequest(r)
	if p.Kind == principalScoped {
		ctx = hub.WithProjectAccessPolicy(ctx, hub.ProjectAccessPolicy{
			CallerBotID:  p.BotID,
			AllowProject: p.canAccessProject,
			AllowOp: func(op hub.ProjectOp) bool {
				switch op {
				case hub.ProjectOpUpdate, hub.ProjectOpDelete, hub.ProjectOpCheckout:
					return false
				case hub.ProjectOpCreate, hub.ProjectOpAttach:
					return p.TaskID == "" && !strings.EqualFold(strings.TrimSpace(p.Role), "computer_use")
				default:
					return true
				}
			},
		})
	}
	return ctx
}
func (s *HTTPServer) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	list, err := s.hub.ListProjects(s.projectRequestContext(r))
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if list == nil {
		list = []hub.ProjectView{}
	}
	includeMirror := false
	for _, inc := range r.URL.Query()["include"] {
		for _, tok := range strings.Split(inc, ",") {
			switch strings.ToLower(strings.TrimSpace(tok)) {
			case "mirror", "full":
				includeMirror = true
			}
		}
	}
	if !includeMirror {
		slim := make([]hub.ProjectView, len(list))
		for i, item := range list {
			item.Mirror = summarizeMirrorStatus(item.Mirror)
			slim[i] = item
		}
		list = slim
	}
	writeJSONWithETag(w, r, map[string]any{"projects": list})
}
func isPlainJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func (s *HTTPServer) handleProjectMirrorDigests(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	digests := s.hub.ProjectMirrorDigests()
	if digests == nil {
		digests = map[string]string{}
	}
	keys := make([]string, 0, len(digests))
	plain := true
	totalSize := 13 // `{"digests":{}}`
	for k, v := range digests {
		if !isPlainJSONString(k) || !isPlainJSONString(v) {
			plain = false
			break
		}
		keys = append(keys, k)
		totalSize += len(k) + len(v) + 6
	}
	if !plain {
		writeJSONWithETag(w, r, map[string]any{"digests": digests})
		return
	}
	slices.Sort(keys)
	buf := make([]byte, 0, totalSize)
	buf = append(buf, `{"digests":{`...)
	for i, k := range keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, '"')
		buf = append(buf, k...)
		buf = append(buf, `":"`...)
		buf = append(buf, digests[k]...)
		buf = append(buf, '"')
	}
	buf = append(buf, `}}`...)
	sum := sha256.Sum256(buf)
	var etagBuf [36]byte
	etagBuf[0], etagBuf[1], etagBuf[2] = 'W', '/', '"'
	hex.Encode(etagBuf[3:35], sum[:16])
	etagBuf[35] = '"'
	etag := string(etagBuf[:])
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(buf)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
}
func (s *HTTPServer) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectRegisterAccess(w, r) {
		return
	}
	var req hub.ProjectCreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	ctx := s.projectRequestContext(r)
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		if !validateScopedProjectCreate(w, req) {
			return
		}
		if strings.TrimSpace(req.Sync.AutoFastForward) == "" {
			req.Sync.AutoFastForward = project.AutoFFNonCurrent
		}
	}
	view, err := s.hub.AddProject(ctx, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	status := http.StatusCreated
	if view != nil && view.Deduplicated {
		status = http.StatusOK
	}
	writeJSON(w, status, view)
}
func (s *HTTPServer) handleGetProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	view, err := s.hub.GetProject(s.projectRequestContext(r), id)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
func (s *HTTPServer) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req hub.ProjectUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	view, err := s.hub.UpdateProject(s.projectRequestContext(r), id, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
func (s *HTTPServer) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	deleteMirror := queryBool(r, "deleteMirror")
	if err := s.hub.RemoveProject(s.projectRequestContext(r), id, deleteMirror); err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "deletedMirror": deleteMirror})
}
func (s *HTTPServer) handleAttachProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectRegisterAccess(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req hub.ProjectAttachRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped && strings.EqualFold(strings.TrimSpace(req.AutoFastForward), project.AutoFFCleanCurrent) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "bots cannot enable clean_current auto fast-forward", "code": "forbidden"})
		return
	}
	view, err := s.hub.AttachProject(s.projectRequestContext(r), id, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
func (s *HTTPServer) handleCheckoutProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req hub.ProjectCheckoutRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	res, err := s.hub.CheckoutProject(s.projectRequestContext(r), id, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleSyncProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req hub.ProjectSyncRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
			return
		}
	}
	res, err := s.hub.SyncProject(s.projectRequestContext(r), id, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
func (s *HTTPServer) handleProjectStatus(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	st, err := s.hub.GetProjectStatus(s.projectRequestContext(r), id)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
func (s *HTTPServer) handleProjectLog(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	limit := project.DefaultLogLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid limit parameter"})
			return
		}
		limit = n
	}
	commits, resolvedRef, err := s.hub.GetProjectLog(s.projectRequestContext(r), id, ref, limit)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if commits == nil {
		commits = []project.CommitInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projectId": id, "ref": resolvedRef, "commits": commits})
}
func (s *HTTPServer) handleProjectDiff(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	fromRef := strings.TrimSpace(r.URL.Query().Get("from"))
	toRef := strings.TrimSpace(r.URL.Query().Get("to"))
	if fromRef == "" || toRef == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "from and to query parameters are required", "code": project.ErrCodeInvalidRef})
		return
	}
	maxBytes := project.DefaultMaxDiffBytes
	if raw := strings.TrimSpace(r.URL.Query().Get("maxBytes")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid maxBytes parameter"})
			return
		}
		maxBytes = n
	}
	diff, err := s.hub.GetProjectDiff(s.projectRequestContext(r), id, fromRef, toRef, maxBytes)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}
func (s *HTTPServer) handleProjectContext(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	q := r.URL.Query()
	projectID := strings.TrimSpace(r.PathValue("id"))
	if projectID == "" {
		projectID = strings.TrimSpace(q.Get("projectId"))
	}
	maxChars := 0
	if raw := strings.TrimSpace(q.Get("maxChars")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid maxChars parameter"})
			return
		}
		maxChars = n
	}
	pctx, err := s.hub.GetProjectContext(s.projectRequestContext(r), hub.ProjectContextRequest{ProjectID: projectID, NodeID: strings.TrimSpace(q.Get("node")), WorkspaceID: strings.TrimSpace(q.Get("workspaceId")), Path: strings.TrimSpace(q.Get("path")), Ref: strings.TrimSpace(q.Get("ref")), MaxChars: maxChars})
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if strings.EqualFold(strings.TrimSpace(q.Get("format")), "markdown") {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, pctx.FormatForCoordinator())
		return
	}
	writeJSON(w, http.StatusOK, pctx)
}
func (s *HTTPServer) handleGetBotProjectFocus(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if botID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bot id is required"})
		return
	}
	focus, err := s.hub.GetBotProjectFocus(botID)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, focus)
}
func (s *HTTPServer) handleSetBotProjectFocus(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	botID := strings.TrimSpace(r.PathValue("id"))
	if botID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bot id is required"})
		return
	}
	var req hub.SetBotProjectFocusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	focus, err := s.hub.SetBotProjectFocus(s.projectRequestContext(r), botID, req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, focus)
}
func (s *HTTPServer) gitSmartHTTPHandler() *project.SmartHTTPHandler {
	s.gitHandlerOnce.Do(func() {
		var mirrors *project.MirrorManager
		if s.hub != nil {
			mirrors = s.hub.Mirrors()
		}
		s.gitHandler = project.NewSmartHTTPHandler(project.SmartHTTPOptions{
			Mirrors:    mirrors,
			PathPrefix: "/api/git/",
			AutoEnsure: false,
			Authorize: func(r *http.Request, projectID, service string) (project.SmartHTTPAuth, error) {
				p := authPrincipalFromRequest(r)
				refNS := project.DefaultRefNamespace
				if s.hub != nil {
					refNS = s.hub.ProjectRefNamespace(projectID)
				}
				switch p.Kind {
				case principalAdmin:
					if service == "git-receive-pack" && s.hub != nil {
						if _, ensured := s.ensuredProjectMirrors.Load(projectID); !ensured || mirrors == nil || !mirrors.MirrorExists(projectID) {
							if err := s.hub.EnsureKnownProjectMirror(r.Context(), projectID); err == nil {
								s.ensuredProjectMirrors.Store(projectID, struct{}{})
							}
						}
					}
					return project.SmartHTTPAuth{AuthorizedNodeID: "", RefNamespace: refNS, AllowWrite: true}, nil
				case principalDevice:
					boundNodeID := strings.TrimSpace(p.NodeID)
					regNodeID, hasReg := s.nodes().NodeIDForToken(p.TokenID)
					if boundNodeID != "" && hasReg && regNodeID != boundNodeID {
						return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "device token node binding mismatch", Err: project.ErrWriteForbidden}
					}
					if boundNodeID == "" && hasReg {
						boundNodeID = regNodeID
					}
					if boundNodeID == "" {
						return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "device token is not bound to a registered node", Err: project.ErrWriteForbidden}
					}
					return project.SmartHTTPAuth{AuthorizedNodeID: boundNodeID, RefNamespace: refNS, AllowWrite: true}, nil
				default:
					return project.SmartHTTPAuth{}, &project.Error{Code: project.ErrCodeWriteForbidden, Message: "git smart http access forbidden", Err: project.ErrWriteForbidden}
				}
			},
			OnPush: func(projectID, nodeID string, updatedRefs []project.RefUpdate) {
				if s.hub != nil {
					s.hub.OnMirrorPush(projectID, nodeID, updatedRefs)
				}
			},
		})
	})
	return s.gitHandler
}
func (s *HTTPServer) handleGitSmartHTTP(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil || s.hub.Mirrors() == nil {
		http.Error(w, "project mirrors unavailable", http.StatusServiceUnavailable)
		return
	}
	s.gitSmartHTTPHandler().ServeHTTP(w, r)
}
type gitProxyBufPool struct {
	pool sync.Pool
}

func (p *gitProxyBufPool) Get() []byte {
	if v := p.pool.Get(); v != nil {
		return *v.(*[]byte)
	}
	return make([]byte, 64*1024)
}

func (p *gitProxyBufPool) Put(b []byte) {
	if cap(b) >= 32*1024 && cap(b) <= 128*1024 {
		b = b[:cap(b)]
		p.pool.Put(&b)
	}
}

var sharedGitProxyBufPool = &gitProxyBufPool{}

type localGitProxyKey struct {
	peerKey string
	base    string
}

type swappableRoundTripper struct {
	mu sync.RWMutex
	rt http.RoundTripper
}

func (s *swappableRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	s.mu.RLock()
	rt := s.rt
	s.mu.RUnlock()
	if rt == nil {
		return nil, errors.New("local git proxy transport unavailable")
	}
	return rt.RoundTrip(req)
}

func (s *swappableRoundTripper) Set(rt http.RoundTripper) {
	s.mu.Lock()
	s.rt = rt
	s.mu.Unlock()
}

type cachedLocalGitProxy struct {
	addr string
	srv  *http.Server
	rt   *swappableRoundTripper
}

func canonicalLocalGitProxyPeerKey(peerURL, base string) string {
	clean, _ := tunnel.ExtractTokenFromLink(strings.TrimSpace(peerURL))
	clean = strings.TrimRight(strings.TrimSpace(clean), "/")
	if clean == "" {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(base), "/"))
	}
	if tunnel.IsMeshURL(clean) {
		if pid, _, err := tunnel.ParseMeshLink(clean); err == nil && pid != nil && !pid.IsZero() {
			return "mesh:" + pid.String()
		}
	}
	return strings.ToLower(clean)
}

func needsLocalGitProxy(peerURL, base string) bool {
	trimmed := strings.TrimSpace(peerURL)
	return strings.HasPrefix(strings.ToLower(trimmed), "tailcat://") ||
		tunnel.IsMeshURL(trimmed) ||
		strings.EqualFold(base, "http://tailcat.local") ||
		strings.EqualFold(base, "http://mesh.local")
}

func startLocalGitProxy(peerURL, base string, transport http.RoundTripper) (string, func(), error) {
	if !needsLocalGitProxy(peerURL, base) {
		return base, func() {}, nil
	}
	addr, srv, err := spawnLocalGitProxyServer(base, transport)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(sctx)
		cancel()
	}
	return addr, cleanup, nil
}

func spawnLocalGitProxyServer(base string, transport http.RoundTripper) (string, *http.Server, error) {
	upstream, uerr := url.Parse(base)
	if uerr != nil {
		return "", nil, uerr
	}
	ln, lerr := net.Listen("tcp", "127.0.0.1:0")
	if lerr != nil {
		return "", nil, lerr
	}
	rp := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		BufferPool:    sharedGitProxyBufPool,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = upstream.Scheme
			pr.Out.URL.Host = upstream.Host
			pr.Out.Host = upstream.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, proxyErr error) {
			if errors.Is(proxyErr, context.Canceled) || r.Context().Err() != nil {
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	srv := &http.Server{Handler: rp, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), srv, nil
}

func (s *HTTPServer) getOrStartLocalGitProxy(peerURL, base string, transport http.RoundTripper) (string, func(), error) {
	if !needsLocalGitProxy(peerURL, base) {
		return base, func() {}, nil
	}
	if s == nil {
		return startLocalGitProxy(peerURL, base, transport)
	}
	key := localGitProxyKey{peerKey: canonicalLocalGitProxyPeerKey(peerURL, base), base: base}
	s.localGitProxyMu.Lock()
	if ent, ok := s.localGitProxies[key]; ok {
		ent.rt.Set(transport)
		s.localGitProxyMu.Unlock()
		return ent.addr, func() {}, nil
	}
	s.localGitProxyMu.Unlock()

	rt := &swappableRoundTripper{rt: transport}
	addr, srv, err := spawnLocalGitProxyServer(base, rt)
	if err != nil {
		return "", nil, err
	}
	s.localGitProxyMu.Lock()
	if s.localGitProxies == nil {
		s.localGitProxies = make(map[localGitProxyKey]*cachedLocalGitProxy, 4)
	}
	if ent, ok := s.localGitProxies[key]; ok {
		ent.rt.Set(transport)
		s.localGitProxyMu.Unlock()
		_ = srv.Close()
		return ent.addr, func() {}, nil
	}
	s.localGitProxies[key] = &cachedLocalGitProxy{addr: addr, srv: srv, rt: rt}
	s.localGitProxyMu.Unlock()
	return addr, func() {}, nil
}

func (s *HTTPServer) closeLocalGitProxies() {
	if s == nil {
		return
	}
	s.localGitProxyMu.Lock()
	proxies := s.localGitProxies
	s.localGitProxies = nil
	s.localGitProxyMu.Unlock()
	for _, ent := range proxies {
		if ent == nil {
			continue
		}
		if ent.rt != nil {
			ent.rt.Set(nil)
		}
		if ent.srv != nil {
			_ = ent.srv.Close()
		}
	}
}
func (s *HTTPServer) pushProjectMirrorToPeers(ctx context.Context, projectID, refNamespace, sourceNodeID string) {
	if s.hub == nil {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	selfHostID := s.selfHostID()
	var wg sync.WaitGroup
	for _, peer := range peers {
		if strings.TrimSpace(peer.ID) == "" || peer.ID == selfHostID {
			continue
		}
		wg.Add(1)
		go func(p config.SyncPeerConfig) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			_ = s.pushPeerProjectMirror(ctx, p, projectID, refNamespace, sourceNodeID)
		}(peer)
	}
	wg.Wait()
}
func (s *HTTPServer) pushPeerProjectMirror(ctx context.Context, peer config.SyncPeerConfig, projectID, refNamespace, sourceNodeID string) error {
	if s.hub == nil {
		return nil
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 30*time.Second)
	if err != nil {
		return err
	}
	defer cleanup()
	gitBase, proxyCleanup, err := s.getOrStartLocalGitProxy(peer.URL, base, cli.Transport)
	if err != nil {
		return err
	}
	defer proxyCleanup()
	return s.hub.PushProjectMirrorToPeerID(ctx, peer.ID, gitBase, tok, projectID, refNamespace, sourceNodeID)
}

const (
	standbyMirrorPeerTimeout   = 3 * time.Minute
	standbyMirrorFirstBackoff  = 2 * time.Minute
	standbyMirrorSecondBackoff = 5 * time.Minute
	standbyMirrorMaxBackoff    = 15 * time.Minute
)

type standbyMirrorBackoffState struct {
	failures    int
	nextRetryAt time.Time
}

func compactStandbySyncErr(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(strings.TrimSpace(err.Error())), " ")
	if len(s) > 240 {
		return truncateUTF8Bytes(s, 240) + "..."
	}
	return s
}

func (s *HTTPServer) shouldSkipStandbyMirrorPeer(peerID string, now time.Time) bool {
	if s == nil || strings.TrimSpace(peerID) == "" {
		return false
	}
	s.standbyMirrorBackoffMu.Lock()
	defer s.standbyMirrorBackoffMu.Unlock()
	st := s.standbyMirrorBackoffs[peerID]
	return st != nil && !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt)
}

func (s *HTTPServer) recordStandbyMirrorPeerResult(peerID string, now time.Time, err error) {
	if s == nil || strings.TrimSpace(peerID) == "" {
		return
	}
	var (
		recoveredFrom int
		failures      int
		backoff       time.Duration
	)
	s.standbyMirrorBackoffMu.Lock()
	if err == nil {
		if prev := s.standbyMirrorBackoffs[peerID]; prev != nil {
			recoveredFrom = prev.failures
		}
		delete(s.standbyMirrorBackoffs, peerID)
		s.standbyMirrorBackoffMu.Unlock()
		if recoveredFrom > 0 {
			log.Printf("[projects] standby mirror sync peer=%s recovered after %d failure(s)", peerID, recoveredFrom)
		}
		return
	}
	if s.standbyMirrorBackoffs == nil {
		s.standbyMirrorBackoffs = make(map[string]*standbyMirrorBackoffState)
	}
	st := s.standbyMirrorBackoffs[peerID]
	if st == nil {
		st = &standbyMirrorBackoffState{}
		s.standbyMirrorBackoffs[peerID] = st
	}
	st.failures++
	failures = st.failures
	switch st.failures {
	case 1:
		backoff = standbyMirrorFirstBackoff
	case 2:
		backoff = standbyMirrorSecondBackoff
	default:
		backoff = standbyMirrorMaxBackoff
	}
	st.nextRetryAt = now.Add(backoff)
	s.standbyMirrorBackoffMu.Unlock()
	log.Printf("[projects] standby mirror sync peer=%s failed (failures=%d, backoff=%s): %s", peerID, failures, backoff, compactStandbySyncErr(err))
}

func (s *HTTPServer) syncStandbyProjectMirrors(ctx context.Context) {
	if s.hub == nil {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	selfHostID := s.selfHostID()
	now := time.Now()
	var wg sync.WaitGroup
	for _, peer := range peers {
		if strings.TrimSpace(peer.ID) == "" || peer.ID == selfHostID {
			continue
		}
		if s.shouldSkipStandbyMirrorPeer(peer.ID, now) {
			continue
		}
		wg.Add(1)
		go func(p config.SyncPeerConfig) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			pctx, pcancel := context.WithTimeout(ctx, standbyMirrorPeerTimeout)
			_, err := s.syncPeerProjectMirrors(pctx, p)
			pcancel()
			s.recordStandbyMirrorPeerResult(p.ID, time.Now(), err)
		}(peer)
	}
	wg.Wait()
}
func (s *HTTPServer) syncPeerProjectMirrors(ctx context.Context, peer config.SyncPeerConfig) (int, error) {
	if s.hub == nil {
		return 0, nil
	}
	cli, base, tok, cleanup, err := s.dialPeerHTTP(ctx, peer, 30*time.Second)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	return s.syncPeerProjectMirrorsWithClient(ctx, peer, cli, base, tok)
}
func (s *HTTPServer) syncPeerProjectMirrorsWithClient(ctx context.Context, peer config.SyncPeerConfig, cli *http.Client, base, tok string) (int, error) {
	if s.hub == nil {
		return 0, nil
	}
	peerDigests, hasDigests, needSync := s.hub.ProjectMirrorsNeedSync(ctx, cli, base, tok)
	if !needSync {
		return 0, nil
	}
	gitBase, proxyCleanup, err := s.getOrStartLocalGitProxy(peer.URL, base, cli.Transport)
	if err != nil {
		return 0, err
	}
	defer proxyCleanup()
	return s.hub.SyncProjectMirrorsFromPeerWithDigests(ctx, gitBase, tok, peerDigests, hasDigests)
}

func summarizeMirrorStatus(src *project.MirrorStatus) *project.MirrorStatus {
	if src == nil {
		return nil
	}
	out := &project.MirrorStatus{
		ProjectID:        src.ProjectID,
		Exists:           src.Exists,
		DefaultBranch:    src.DefaultBranch,
		RootCommit:       src.RootCommit,
		UpdatedAt:        src.UpdatedAt,
		DivergedBranches: src.DivergedBranches,
		WIPRefCount:      src.WIPRefCount,
	}
	if src.Upstream != nil && src.Upstream.UpdatedAt != "" {
		out.Upstream = &project.UpstreamMirrorState{
			UpdatedAt: src.Upstream.UpdatedAt,
		}
	}
	return out
}
