package intranet

import (
	"testing"
)

func TestEvaluateHTTPProbeResponse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		wantOK    bool
		wantTitle string
	}{
		{
			name:      "html_200_with_title",
			raw:       "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<!doctype html><html><head><title>T3 Code</title></head><body>ok</body></html>",
			wantOK:    true,
			wantTitle: "T3 Code",
		},
		{
			name:      "html_200_without_title_spa",
			raw:       "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\n\r\n<!doctype html><html><body><div id='root'></div></body></html>",
			wantOK:    true,
			wantTitle: "",
		},
		{
			name:      "xhtml_200_allowed",
			raw:       "HTTP/1.1 200 OK\r\nContent-Type: application/xhtml+xml\r\n\r\n<html><head><title>XHTML App</title></head></html>",
			wantOK:    true,
			wantTitle: "XHTML App",
		},
		{
			name:      "redirect_302_with_location",
			raw:       "HTTP/1.1 302 Found\r\nLocation: /login\r\nContent-Length: 0\r\n\r\n",
			wantOK:    true,
			wantTitle: "",
		},
		{
			name:   "redirect_302_without_location",
			raw:    "HTTP/1.1 302 Found\r\nContent-Length: 0\r\n\r\n",
			wantOK: false,
		},
		{
			name:      "no_content_type_sniff_doctype",
			raw:       "HTTP/1.1 200 OK\r\n\r\n<!DOCTYPE html><html><head><title>Sniffed</title></head></html>",
			wantOK:    true,
			wantTitle: "Sniffed",
		},
		{
			name:   "json_200_rejected",
			raw:    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n{\"status\":\"ok\"}",
			wantOK: false,
		},
		{
			name:   "plain_text_rejected",
			raw:    "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\nhello world",
			wantOK: false,
		},
		{
			name:   "grpc_rejected",
			raw:    "HTTP/1.1 200 OK\r\nContent-Type: application/grpc\r\n\r\n",
			wantOK: false,
		},
		{
			name:   "status_404_rejected",
			raw:    "HTTP/1.1 404 Not Found\r\nContent-Type: text/html\r\n\r\n<html><title>404</title></html>",
			wantOK: false,
		},
		{
			name:   "status_401_rejected",
			raw:    "HTTP/1.1 401 Unauthorized\r\nContent-Type: text/html\r\n\r\n<html><body>Unauthorized</body></html>",
			wantOK: false,
		},
		{
			name:   "express_cannot_get_root_rejected",
			raw:    "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<!DOCTYPE html><html lang=\"en\"><head><title>Error</title></head><body><pre>Cannot GET /</pre></body></html>",
			wantOK: false,
		},
		{
			name:   "empty_body_content_length_zero_rejected",
			raw:    "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: 0\r\n\r\n",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			title, _, ok := evaluateHTTPProbeResponse([]byte(tc.raw))
			if ok != tc.wantOK || title != tc.wantTitle {
				t.Fatalf("evaluateHTTPProbeResponse(%s) = (%q, %v), want (%q, %v)", tc.name, title, ok, tc.wantTitle, tc.wantOK)
			}
		})
	}
}

func TestIsNoisePortOrProcess(t *testing.T) {
	t.Parallel()
	blocked := []string{
		"cupsd",
		"tailscaled",
		"PebbleRemoteDesktop",
		"pebblerem",
		"pebble-remote-desktop",
		"pebble-re",
		"language_server",
		"language_server_macos_arm",
		"language_",
		"agy",
		"agy.exe",
		"cloudflared",
		"cloudflar",
		"clash-verge",
		"clash-ver",
		"apfel",
		"figma_agent",
		"figma_age",
	}
	for _, proc := range blocked {
		if !IsNoisePortOrProcess(8080, proc) {
			t.Fatalf("expected process %q to be blocked as noise", proc)
		}
	}

	allowed := []string{
		"node",
		"Python",
		"T3 Code (Beta)",
		"vite",
		"",
	}
	for _, proc := range allowed {
		if IsNoisePortOrProcess(8080, proc) {
			t.Fatalf("expected process %q to be allowed", proc)
		}
	}
}

func TestDedupeDiscoveredByPID(t *testing.T) {
	t.Parallel()
	cands := []discoveredCandidate{
		{pid: 100, fingerprint: "title:my app", svc: DiscoveredService{Port: 3001, Title: "My App", Process: "node", Scheme: "http"}},
		{pid: 100, fingerprint: "title:my app", svc: DiscoveredService{Port: 3000, Title: "My App", Process: "node", Scheme: "http"}},
		{pid: 100, fingerprint: "body:abcd", svc: DiscoveredService{Port: 3002, Title: "", Process: "node", Scheme: "http"}},
		{pid: 200, fingerprint: "title:my app", svc: DiscoveredService{Port: 4000, Title: "My App", Process: "node", Scheme: "http"}},
		{pid: 0, fingerprint: "title:unknown", svc: DiscoveredService{Port: 5001, Title: "Unknown", Process: "python", Scheme: "http"}},
		{pid: 0, fingerprint: "title:unknown", svc: DiscoveredService{Port: 5002, Title: "Unknown", Process: "python", Scheme: "http"}},
	}
	got := dedupeDiscoveredByPID(cands)
	if len(got) != 4 {
		t.Fatalf("expected 4 deduplicated services, got %d: %+v", len(got), got)
	}
	wantPorts := []int{3000, 4000, 5001, 5002}
	for i, wp := range wantPorts {
		if got[i].Port != wp {
			t.Fatalf("got[%d].Port = %d, want %d (%+v)", i, got[i].Port, wp, got)
		}
	}
}

func TestParseWindowsNetstatAndTasklist(t *testing.T) {
	t.Parallel()
	netstatOut := []byte(`
Active Connections

  Proto  Local Address          Foreign Address        State           PID
  TCP    0.0.0.0:3000           0.0.0.0:0              LISTENING       1234
  TCP    127.0.0.1:5173         0.0.0.0:0              LISTENING       5678
  TCP    192.168.1.10:8080      0.0.0.0:0              LISTENING       9999
  TCP    [::1]:8000             [::]:0                 LISTENING       4321
  TCP    127.0.0.1:9000         127.0.0.1:50123        ESTABLISHED     1111
`)
	ports := parseWindowsNetstatOutput(netstatOut)
	if len(ports) != 3 {
		t.Fatalf("expected 3 local listening ports, got %d: %+v", len(ports), ports)
	}
	if ports[0].Port != 3000 || ports[0].PID != 1234 ||
		ports[1].Port != 5173 || ports[1].PID != 5678 ||
		ports[2].Port != 8000 || ports[2].PID != 4321 {
		t.Fatalf("unexpected parsed netstat ports: %+v", ports)
	}

	tasklistOut := []byte(`"node.exe","1234","Console","1","45,120 K"
"vite.EXE","5678","Console","1","12,340 K"
"python","4321","Services","0","20,000 K"
`)
	procs := parseWindowsTasklistCSV(tasklistOut)
	if procs[1234] != "node" || procs[5678] != "vite" || procs[4321] != "python" {
		t.Fatalf("unexpected parsed tasklist map: %+v", procs)
	}
}
