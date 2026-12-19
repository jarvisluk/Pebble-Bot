package channel

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsLongPollApprovalAPIPath(t *testing.T) {
	cases := []struct {
		name   string
		method string
		target string
		want   bool
	}{
		{"bot secret approval POST", http.MethodPost, "/api/bots/pebble/secrets", true},
		{"bot secret list GET not excluded", http.MethodGet, "/api/secrets", false},
		{"bot secret wrong method", http.MethodGet, "/api/bots/pebble/secrets", false},
		{"mesh join request wait=1", http.MethodGet, "/api/mesh/join-requests/abc123?wait=1", true},
		{"mesh join request wait=true", http.MethodGet, "/api/mesh/join-requests/abc123?foo=bar&wait=true", true},
		{"mesh join request wait=0", http.MethodGet, "/api/mesh/join-requests/abc123?wait=0", false},
		{"mesh join request no wait", http.MethodGet, "/api/mesh/join-requests/abc123", false},
		{"mesh join request POST not excluded", http.MethodPost, "/api/mesh/join-requests/abc123?wait=1", false},
		{"normal projects GET", http.MethodGet, "/api/projects", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			if got := isLongPollApprovalAPIPath(req); got != tc.want {
				t.Fatalf("isLongPollApprovalAPIPath(%s %s) = %v, want %v", tc.method, tc.target, got, tc.want)
			}
		})
	}
	if isLongPollApprovalAPIPath(nil) {
		t.Fatal("expected nil request to return false")
	}
}
