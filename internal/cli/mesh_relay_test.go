package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeshRelayCLIAndPingOverUDPAndWSS(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	relayCtx, relayCancel := context.WithCancel(ctx)
	defer relayCancel()

	pr, pw := io.Pipe()
	var relayErr bytes.Buffer
	relayDone := make(chan int, 1)
	go func() {
		relayDone <- runMeshMain(
			relayCtx,
			[]string{"relay", "--udp", "127.0.0.1:0", "--http", "127.0.0.1:0", "--token", "cli-relay-secret", "--json"},
			t.TempDir(),
			pw,
			&relayErr,
		)
		_ = pw.Close()
	}()

	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatalf("read mesh relay output: %v (stderr=%q)", err, relayErr.String())
	}
	if strings.Contains(line, "cli-relay-secret") {
		t.Fatalf("relay JSON output leaked auth token: %s", line)
	}

	var relayInfo struct {
		UDPAddr      string `json:"udpAddr"`
		HTTPAddr     string `json:"httpAddr"`
		WSSPath      string `json:"wssPath"`
		HealthzPath  string `json:"healthzPath"`
		TLS          bool   `json:"tls"`
		AuthRequired bool   `json:"authRequired"`
	}
	if err := json.Unmarshal([]byte(line), &relayInfo); err != nil {
		t.Fatalf("parse mesh relay json %q: %v", line, err)
	}
	if relayInfo.UDPAddr == "" || relayInfo.HTTPAddr == "" || !relayInfo.AuthRequired || relayInfo.WSSPath != "/relay" {
		t.Fatalf("unexpected relay info: %+v", relayInfo)
	}

	hresp, err := http.Get("http://" + relayInfo.HTTPAddr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	hraw, _ := io.ReadAll(hresp.Body)
	_ = hresp.Body.Close()
	if hresp.StatusCode != http.StatusOK || strings.Contains(string(hraw), "cli-relay-secret") {
		t.Fatalf("unexpected /healthz status=%d body=%s", hresp.StatusCode, string(hraw))
	}
	var hdoc map[string]any
	if err := json.Unmarshal(hraw, &hdoc); err != nil || hdoc["udp"] == nil || hdoc["wss"] == nil {
		t.Fatalf("unexpected /healthz payload: %s", string(hraw))
	}

	runRelayPingCase := func(name, relayTarget string) {
		t.Run(name, func(t *testing.T) {
			serverDir := t.TempDir()
			stateDir := filepath.Join(serverDir, "state")
			lctx, lcancel := context.WithCancel(ctx)
			defer lcancel()

			lpr, lpw := io.Pipe()
			var lerr bytes.Buffer
			ldone := make(chan int, 1)
			go func() {
				ldone <- runMeshMain(
					lctx,
					[]string{"listen", "--listen", "127.0.0.1:0", "--state-dir", stateDir, "--relay", relayTarget, "--relay-token", "cli-relay-secret", "--json"},
					serverDir,
					lpw,
					&lerr,
				)
				_ = lpw.Close()
			}()

			lline, lreadErr := bufio.NewReader(lpr).ReadString('\n')
			if lreadErr != nil {
				t.Fatalf("read listen json: %v (stderr=%q)", lreadErr, lerr.String())
			}
			var linfo struct {
				PeerID string `json:"peerId"`
				Link   string `json:"link"`
			}
			if err := json.Unmarshal([]byte(lline), &linfo); err != nil {
				t.Fatalf("decode listen json: %v", err)
			}
			if !strings.Contains(linfo.Link, "relay=") {
				t.Fatalf("expected relay= in listen link, got %q", linfo.Link)
			}

			var pOut, pErr bytes.Buffer
			if code := runMeshMain(
				ctx,
				[]string{"ping", "--relay", relayTarget, "--relay-token", "cli-relay-secret", "--json", linfo.PeerID},
				t.TempDir(),
				&pOut,
				&pErr,
			); code != 0 {
				t.Fatalf("mesh ping via %s failed (%d): %s", name, code, pErr.String())
			}

			lcancel()
			<-ldone
		})
	}

	runRelayPingCase("udp_relay", relayInfo.UDPAddr)
	runRelayPingCase("wss_relay", "ws://"+relayInfo.HTTPAddr+"/relay")

	relayCancel()
	select {
	case rcode := <-relayDone:
		if rcode != 0 {
			t.Fatalf("mesh relay exit code = %d, want 0 (stderr=%q)", rcode, relayErr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mesh relay did not exit cleanly after cancellation")
	}
}
