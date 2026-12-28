package channel

import (
	"bot-hub/internal/diaglog"
	"bot-hub/internal/hub"
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func (s *HTTPServer) diagLogs() *diaglog.Store {
	if s == nil {
		return nil
	}
	if s.hub != nil && s.hub.DiagLogs() != nil {
		return s.hub.DiagLogs()
	}
	s.diagLogsOnce.Do(func() {
		s.fallbackDiagLogs = diaglog.NewStore("", diaglog.DefaultCapacity)
	})
	return s.fallbackDiagLogs
}

func (s *HTTPServer) logDiag(level, category, msg string, fields map[string]string) {
	st := s.diagLogs()
	if st == nil {
		return
	}
	lvl, hostID := diaglog.NormalizeLevel(level), s.selfHostID()
	hostName := s.localDiagHostName()
	st.Append(diaglog.Entry{Level: lvl, Source: "peer", SourceID: hostID, SourceName: hostName, Category: category, Message: msg, Fields: fields})
	zzIf(lvl == "warn" || lvl == "error", func() { log.Printf("[diag/%s][%s] %s %v", category, lvl, msg, fields) })
}

func (s *HTTPServer) localDiagHostName() string {
	s.diagHostNameOnce.Do(func() {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			s.diagHostName = strings.TrimSpace(hn)
		}
	})
	if s.diagHostName != "" {
		return s.diagHostName
	}
	return s.selfHostID()
}

func (s *HTTPServer) diagLogHTTPHandler() *diaglog.HTTPHandler {
	s.diagHTTPHandlerOnce.Do(func() {
		s.diagHTTPHandler = diaglog.NewHTTPHandler(diaglog.HTTPHandlerConfig{
			Store: s.diagLogs,
			Mesh: &diaglog.MeshHooks{
				LocalHostName: s.localDiagHostName,
				QueryMesh: func(ctx context.Context, req diaglog.MeshQueryRequest) diaglog.MeshQueryResult {
					if s.hub == nil {
						return diaglog.MeshQueryResult{}
					}
					fanout := s.hub.QueryMeshPeerDiagLogs(ctx, hub.MeshDiagLogRequest{
						Source:   req.Source,
						SourceID: req.SourceID,
						Category: req.Category,
						Level:    req.Level,
						Query:    req.Query,
						SinceTS:  req.SinceTS,
						Limit:    req.Limit,
					})
					out := diaglog.MeshQueryResult{
						PeersQueried: fanout.PeersQueried,
						PeerErrors:   fanout.PeerErrors,
						Responses:    make([]*diaglog.MeshQueryResponse, 0, len(fanout.Responses)),
					}
					for _, pr := range fanout.Responses {
						if pr == nil {
							continue
						}
						out.Responses = append(out.Responses, &diaglog.MeshQueryResponse{
							Entries: pr.Entries,
							Sources: pr.Sources,
							Total:   pr.Total,
						})
					}
					return out
				},
				ClearMesh: func(ctx context.Context) diaglog.MeshClearResult {
					if s.hub == nil {
						return diaglog.MeshClearResult{}
					}
					res := s.hub.ClearMeshPeerDiagLogs(ctx)
					return diaglog.MeshClearResult{
						PeersCleared: res.PeersCleared,
						PeerErrors:   res.PeerErrors,
					}
				},
			},
		})
	})
	return s.diagHTTPHandler
}

func (s *HTTPServer) handleDebugLogsGet(w http.ResponseWriter, r *http.Request) {
	if rawPeer := s.extractTargetPeerID(r); rawPeer != "" {
		if s.tryProxyPeerRequest(w, r, PeerProxyOptions{OverrideQuery: url.Values{"scope": {"local"}}}) {
			return
		}
		// Targeting self with explicit ?peerId=<self>: constrain to local host logs.
		q := r.URL.Query()
		q.Del("peerId")
		q.Set("scope", "local")
		cloned := r.Clone(r.Context())
		u := *r.URL
		u.RawQuery = q.Encode()
		cloned.URL = &u
		r = cloned
	}
	if r.URL.Query().Get("fresh") == "1" {
		r = r.WithContext(hub.WithFreshMeshDiagLog(r.Context()))
	}
	s.diagLogHTTPHandler().HandleGet(w, r)
}

func (s *HTTPServer) handleDebugLogsPost(w http.ResponseWriter, r *http.Request) {
	s.diagLogHTTPHandler().HandlePost(w, r)
}

func (s *HTTPServer) handleDebugLogsClear(w http.ResponseWriter, r *http.Request) {
	if rawPeer := s.extractTargetPeerID(r); rawPeer != "" {
		if s.tryProxyPeerRequest(w, r, PeerProxyOptions{OverrideQuery: url.Values{"scope": {"local"}}}) {
			return
		}
		// Targeting self with explicit ?peerId=<self>: clear ONLY local host logs.
		q := r.URL.Query()
		q.Del("peerId")
		q.Set("scope", "local")
		cloned := r.Clone(r.Context())
		u := *r.URL
		u.RawQuery = q.Encode()
		cloned.URL = &u
		r = cloned
	}
	s.diagLogHTTPHandler().HandleClear(w, r)
}
