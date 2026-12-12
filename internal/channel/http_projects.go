package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/project"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (s *HTTPServer) requireProjectAdmin(w http.ResponseWriter, r *http.Request) bool {
	p := authPrincipalFromRequest(r)
	if p.Kind != principalAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "admin privileges required",
			"code":  "forbidden",
		})
		return false
	}
	return true
}

func (s *HTTPServer) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	list, err := s.hub.ListProjects(r.Context())
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if list == nil {
		list = []hub.ProjectView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": list})
}

func (s *HTTPServer) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	var req hub.ProjectCreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	view, err := s.hub.AddProject(r.Context(), req)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *HTTPServer) handleGetProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	view, err := s.hub.GetProject(r.Context(), id)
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
	view, err := s.hub.UpdateProject(r.Context(), id, req)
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
	if err := s.hub.RemoveProject(r.Context(), id, deleteMirror); err != nil {
		writeHubErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"id":            id,
		"deletedMirror": deleteMirror,
	})
}

func (s *HTTPServer) handleAttachProject(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	if !s.requireProjectAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req hub.ProjectAttachRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json body"})
		return
	}
	view, err := s.hub.AttachProject(r.Context(), id, req)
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
	res, err := s.hub.CheckoutProject(r.Context(), id, req)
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
	res, err := s.hub.SyncProject(r.Context(), id, req)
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
	st, err := s.hub.GetProjectStatus(r.Context(), id)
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
	commits, resolvedRef, err := s.hub.GetProjectLog(r.Context(), id, ref, limit)
	if err != nil {
		writeHubErr(w, err)
		return
	}
	if commits == nil {
		commits = []project.CommitInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projectId": id,
		"ref":       resolvedRef,
		"commits":   commits,
	})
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
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "from and to query parameters are required",
			"code":  project.ErrCodeInvalidRef,
		})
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
	diff, err := s.hub.GetProjectDiff(r.Context(), id, fromRef, toRef, maxBytes)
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
	pctx, err := s.hub.GetProjectContext(scopedCallerContext(r), hub.ProjectContextRequest{
		ProjectID:   projectID,
		NodeID:      strings.TrimSpace(q.Get("node")),
		WorkspaceID: strings.TrimSpace(q.Get("workspaceId")),
		Path:        strings.TrimSpace(q.Get("path")),
		Ref:         strings.TrimSpace(q.Get("ref")),
		MaxChars:    maxChars,
	})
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
					return project.SmartHTTPAuth{
						AuthorizedNodeID: "",
						RefNamespace:     refNS,
						AllowWrite:       true,
					}, nil
				case principalDevice:
					boundNodeID := strings.TrimSpace(p.NodeID)
					regNodeID, hasReg := s.nodes().NodeIDForToken(p.TokenID)
					if boundNodeID != "" && hasReg && regNodeID != boundNodeID {
						return project.SmartHTTPAuth{}, &project.Error{
							Code:    project.ErrCodeWriteForbidden,
							Message: "device token node binding mismatch",
							Err:     project.ErrWriteForbidden,
						}
					}
					if boundNodeID == "" && hasReg {
						boundNodeID = regNodeID
					}
					if boundNodeID == "" {
						return project.SmartHTTPAuth{}, &project.Error{
							Code:    project.ErrCodeWriteForbidden,
							Message: "device token is not bound to a registered node",
							Err:     project.ErrWriteForbidden,
						}
					}
					return project.SmartHTTPAuth{
						AuthorizedNodeID: boundNodeID,
						RefNamespace:     refNS,
						AllowWrite:       true,
					}, nil
				default:
					return project.SmartHTTPAuth{}, &project.Error{
						Code:    project.ErrCodeWriteForbidden,
						Message: "git smart http access forbidden",
						Err:     project.ErrWriteForbidden,
					}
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

func (s *HTTPServer) syncStandbyProjectMirrors(ctx context.Context) {
	if s.hub == nil {
		return
	}
	peers := s.configuredPeerHosts()
	if len(peers) == 0 {
		return
	}
	rt := s.fleetRuntime()
	roleState, activeHostID, _, _ := rt.Snapshot()
	selfHostID := s.selfHostID()
	if roleState != cluster.RoleStandby || activeHostID == "" || activeHostID == selfHostID {
		return
	}
	peer, ok := s.findPeerHost(activeHostID)
	if !ok {
		return
	}
	_, _ = s.syncPeerProjectMirrors(ctx, peer)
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

	gitBase := base
	var closeProxy func()
	if strings.HasPrefix(strings.TrimSpace(peer.URL), "tailcat://") || strings.EqualFold(base, "http://tailcat.local") {
		upstream, uerr := url.Parse(base)
		if uerr != nil {
			return 0, uerr
		}
		ln, lerr := net.Listen("tcp", "127.0.0.1:0")
		if lerr != nil {
			return 0, lerr
		}
		rp := &httputil.ReverseProxy{
			Transport:     cli.Transport,
			FlushInterval: -1,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Scheme = upstream.Scheme
				pr.Out.URL.Host = upstream.Host
				pr.Out.Host = upstream.Host
			},
		}
		srv := &http.Server{Handler: rp, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
		closeProxy = func() {
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = srv.Shutdown(sctx)
			cancel()
		}
		defer closeProxy()
		gitBase = "http://" + ln.Addr().String()
	}

	return s.hub.SyncProjectMirrorsFromPeer(ctx, gitBase, tok)
}
