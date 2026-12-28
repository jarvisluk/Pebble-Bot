package syncer

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBuildJoinMergePlan_TrimmedLocalProjectID(t *testing.T) {
	localCfg := &config.HubConfig{
		Projects: []project.ProjectConfig{
			{ID: " proj-a ", Name: "Proj A", RootCommit: "deadbeef"},
		},
	}
	remoteBundle := config.PortableBundle{
		Projects: []project.ProjectConfig{
			{ID: "proj-a", Name: "Proj A", RootCommit: "deadbeef"},
			{ID: "proj-b", Name: "Proj B", RootCommit: "deadbeef"},
		},
	}
	plan := BuildJoinMergePlan(localCfg, remoteBundle, "local-host")
	var sameRepoCount, addRemoteCount, identicalCount int
	for _, it := range plan.Projects {
		switch it.Classification {
		case ProjectPlanSameRepoDiffID:
			sameRepoCount++
		case ProjectPlanAddFromRemote:
			addRemoteCount++
		case ProjectPlanIdentical:
			identicalCount++
		}
	}
	if identicalCount != 1 || sameRepoCount != 0 || addRemoteCount != 1 {
		t.Fatalf("unexpected project merge plan: identical=%d sameRepo=%d addRemote=%d items=%+v", identicalCount, sameRepoCount, addRemoteCount, plan.Projects)
	}
}

type r30RoundTripFunc func(*http.Request) (*http.Response, error)

func (f r30RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPullFromPeerWithOptions_CancelsSiblingOnError(t *testing.T) {
	portableStarted := make(chan struct{})
	portableCanceled := make(chan struct{})

	cli := &http.Client{
		Transport: r30RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/api/sync/manifest":
				<-portableStarted
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Header:     make(http.Header),
					Body:       http.NoBody,
				}, nil
			case "/api/sync/portable":
				close(portableStarted)
				select {
				case <-req.Context().Done():
					close(portableCanceled)
					return nil, req.Context().Err()
				case <-time.After(2 * time.Second):
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       http.NoBody,
					}, nil
				}
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       http.NoBody,
				}, nil
			}
		}),
	}

	s := &Syncer{
		cfg: &config.HubConfig{
			ProjectRoot: t.TempDir(),
		},
	}
	_, err := s.PullFromPeerWithOptions(t.Context(), cli, "http://peer.invalid", "tok", PullOptions{})
	if err == nil {
		t.Fatal("expected error from failing manifest fetch")
	}
	if strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("expected primary manifest error, got %v", err)
	}
	select {
	case <-portableCanceled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected sibling portable fetch to be cancelled on manifest error")
	}
}
