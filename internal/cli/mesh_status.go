package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type meshStatusReport struct {
	PeerID             string   `json:"peerId,omitempty"`
	StateDir           string   `json:"stateDir"`
	DaemonURL          string   `json:"daemonUrl"`
	DaemonReachable    bool     `json:"daemonReachable"`
	SupportedProtocols []string `json:"supportedProtocols"`
	ClusterStatusCode  int      `json:"clusterStatusCode,omitempty"`
	Note               string   `json:"note,omitempty"`
}

func runMeshStatus(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", "", "directory storing mesh-identity.json (defaults to <cwd>/state)")
	daemonAddr := fs.String("addr", "http://127.0.0.1:3789", "local Pebble daemon base URL")
	jsonOut := fs.Bool("json", false, "output status as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	dir := resolveMeshStateDir(*stateDir, cwd)
	report := meshStatusReport{
		StateDir:           dir,
		DaemonURL:          strings.TrimRight(strings.TrimSpace(*daemonAddr), "/"),
		SupportedProtocols: []string{"quic", "tcp_tls", "wss", "h2stream", "poll"},
	}
	if id, err := mesh.LoadIdentity(mesh.IdentityPath(dir)); err == nil && id != nil {
		report.PeerID = id.PeerID.String()
	}

	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, report.DaemonURL+"/api/cluster/status", nil)
	if err == nil {
		if resp, derr := http.DefaultClient.Do(req); derr == nil {
			report.DaemonReachable = true
			report.ClusterStatusCode = resp.StatusCode
			_ = resp.Body.Close()
		} else {
			report.Note = derr.Error()
		}
	}

	if *jsonOut {
		return json.NewEncoder(stdout).Encode(report)
	}
	if report.PeerID != "" {
		fmt.Fprintf(stdout, "peer:      %s\n", report.PeerID)
	} else {
		fmt.Fprintf(stdout, "peer:      (no identity found at %s)\n", mesh.IdentityPath(dir))
	}
	fmt.Fprintf(stdout, "daemon:    %s (reachable=%t", report.DaemonURL, report.DaemonReachable)
	if report.ClusterStatusCode > 0 {
		fmt.Fprintf(stdout, ", http=%d", report.ClusterStatusCode)
	}
	fmt.Fprintln(stdout, ")")
	fmt.Fprintf(stdout, "protocols: %s\n", strings.Join(report.SupportedProtocols, ", "))
	if report.Note != "" {
		fmt.Fprintf(stdout, "note:      %s\n", report.Note)
	}
	return nil
}
