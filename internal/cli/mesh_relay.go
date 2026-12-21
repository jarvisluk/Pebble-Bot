package cli

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

func runMeshRelay(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh relay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	udpAddr, httpAddr, tlsCert, tlsKey, token, peerTTL, maxPeers, maxPacketBytes := fs.String("udp", ":3478", "UDP listen address for stateless packet relay (empty disables UDP)"), fs.String("http", ":8443", "HTTP/WSS listen address for /relay and /healthz (empty disables HTTP/WSS)"), fs.String("tls-cert", "", "optional TLS certificate PEM path for HTTPS/WSS listener"), fs.String("tls-key", "", "optional TLS private key PEM path for HTTPS/WSS listener"), fs.String("token", "", "optional shared auth token (defaults to PEBBLE_RELAY_TOKEN)"), fs.Duration("peer-ttl", 2*time.Minute, "idle UDP peer registration expiry duration"), fs.Int("max-peers", 4096, "maximum concurrent peers per relay transport"), fs.Int("max-packet-bytes", 16384, "maximum relayed packet payload size in bytes")
	maxPPS, jsonOut := fs.Int("max-pps", 2000, "maximum UDP packets per second per source IP"), fs.Bool("json", false, "output relay listener metadata as JSON")
	tcpTLSAddr := fs.String("tcp-tls", "", "optional T2 TCP/TLS 1.3 mTLS + Yamux listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	udpListen, httpListen := strings.TrimSpace(*udpAddr), strings.TrimSpace(*httpAddr)
	if udpListen == "" && httpListen == "" {
		return errors.New("at least one of --udp or --http must be non-empty")
	}
	certPath, keyPath := strings.TrimSpace(*tlsCert), strings.TrimSpace(*tlsKey)
	if (certPath == "") != (keyPath == "") {
		return errors.New("--tls-cert and --tls-key must be specified together")
	}
	authToken := strings.TrimSpace(*token)
	zzIf(authToken == "", func() { authToken = strings.TrimSpace(os.Getenv("PEBBLE_RELAY_TOKEN")) })
	var udpSrv *mesh.UDPRelayServer
	boundUDP := ""
	if udpListen != "" {
		var err error
		udpSrv, err = mesh.StartUDPRelayServerWithConfig(mesh.UDPRelayConfig{ListenAddr: udpListen, PeerTTL: *peerTTL, MaxPeers: *maxPeers, MaxPacketBytes: *maxPacketBytes, MaxPacketsPerSec: *maxPPS, AuthToken: authToken})
		if err != nil {
			return err
		}
		boundUDP = udpSrv.Addr().String()
		defer func() { _ = udpSrv.Close() }()
	}
	var wssSrv *mesh.WSSRelayServer
	var httpSrv *http.Server
	var httpLn net.Listener
	var httpErrCh = make(chan error, 1)
	var boundHTTP string
	var hasTLS bool
	if httpListen != "" {
		var extraFn func() map[string]any
		if udpSrv != nil {
			extraFn = func() map[string]any { return map[string]any{"udp": udpSrv.Stats()} }
		}
		wssSrv = mesh.NewWSSRelayServer(mesh.WSSRelayConfig{AuthToken: authToken, MaxPeers: *maxPeers, MaxPacketBytes: *maxPacketBytes, ExtraHealthStats: extraFn})
		defer func() { _ = wssSrv.Close() }()
		ln, err := net.Listen("tcp", httpListen)
		if err != nil {
			return fmt.Errorf("listen http relay %q: %w", httpListen, err)
		}
		httpLn = ln
		boundHTTP = ln.Addr().String()
		relayMux := http.NewServeMux()
		relayMux.Handle("/", wssSrv.Handler())
		if relayID, idErr := mesh.GenerateIdentity(); idErr == nil {
			onSess := func(ds *mesh.DriverMuxSession) {
				if ds != nil {
					_ = ds.Close()
				}
			}
			if wh, werr := mesh.NewWSSDriverHandler(mesh.WSSDriverConfig{Identity: relayID}, onSess); werr == nil {
				defer func() { _ = wh.Close() }()
				relayMux.Handle(mesh.DefaultWSSMeshPath, wh)
			}
			l7Cfg := mesh.L7DriverConfig{Identity: relayID}
			if h2h, herr := mesh.NewH2StreamHandler(l7Cfg, onSess); herr == nil {
				defer func() { _ = h2h.Close() }()
				relayMux.Handle(mesh.DefaultH2StreamPath, h2h)
			}
			if ph, perr := mesh.NewPollHandler(l7Cfg, onSess); perr == nil {
				defer func() { _ = ph.Close() }()
				relayMux.Handle(mesh.DefaultPollPath, ph)
			}
			if t2Addr := strings.TrimSpace(*tcpTLSAddr); t2Addr != "" {
				if t2Ln, lerr := (&mesh.TCPTLSDriver{}).Listen(ctx, t2Addr, mesh.SessionAuthConfig{Identity: relayID}); lerr == nil {
					defer func() { _ = t2Ln.Close() }()
					go func() {
						for {
							sess, aerr := t2Ln.Accept(ctx)
							if aerr != nil {
								return
							}
							_ = sess.CloseWithError(0, "relay")
						}
					}()
				}
			}
		}
		httpSrv = &http.Server{Handler: relayMux, ReadHeaderTimeout: 10 * time.Second}
		if certPath != "" {
			cert, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err != nil {
				_ = ln.Close()
				return fmt.Errorf("load relay TLS certificate: %w", err)
			}
			httpSrv.TLSConfig, hasTLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, true
		}
		go func() {
			var serr error
			if hasTLS {
				serr = httpSrv.ServeTLS(httpLn, "", "")
			} else {
				serr = httpSrv.Serve(httpLn)
			}
			zzIf(serr != nil && !errors.Is(serr, http.ErrServerClosed) && !errors.Is(serr, net.ErrClosed), func() { httpErrCh <- serr })
		}()
	}
	if *jsonOut {
		info := struct {
			UDPAddr      string `json:"udpAddr,omitempty"`
			HTTPAddr     string `json:"httpAddr,omitempty"`
			WSSPath      string `json:"wssPath,omitempty"`
			HealthzPath  string `json:"healthzPath,omitempty"`
			TLS          bool   `json:"tls"`
			AuthRequired bool   `json:"authRequired"`
		}{UDPAddr: boundUDP, HTTPAddr: boundHTTP, TLS: hasTLS, AuthRequired: authToken != ""}
		zzIf(boundHTTP != "", func() { info.WSSPath, info.HealthzPath = "/relay", "/healthz" })
		if err := json.NewEncoder(stdout).Encode(info); err != nil {
			return err
		}
	} else {
		zzIf(boundUDP != "", func() { fmt.Fprintf(stdout, "udp:  %s\n", boundUDP) })
		if boundHTTP != "" {
			scheme, hscheme := "ws", "http"
			zzIf(hasTLS, func() { scheme, hscheme = "wss", "https" })
			fmt.Fprintf(stdout, "wss:  %s://%s/relay\n", scheme, boundHTTP)
			fmt.Fprintf(stdout, "healthz: %s://%s/healthz\n", hscheme, boundHTTP)
		}
		fmt.Fprintf(stdout, "auth: %t\n", authToken != "")
	}
	select {
	case err := <-httpErrCh:
		return err
	case <-ctx.Done():
	}
	if wssSrv != nil {
		_ = wssSrv.Close()
	}
	if httpSrv != nil {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := httpSrv.Shutdown(sctx); err != nil {
			_ = httpSrv.Close()
		}
		scancel()
	}
	return nil
}
func dialMeshRelayForCLI(ctx context.Context, localPeer mesh.PeerID, flagRelay, linkRelay, flagToken string, hasDirectAddr bool) (mesh.RelayTransport, error) {
	spec := strings.TrimSpace(flagRelay)
	zzIf(spec == "", func() { spec = strings.TrimSpace(linkRelay) })
	if spec == "" {
		return nil, nil
	}
	tok := strings.TrimSpace(flagToken)
	zzIf(tok == "", func() { tok = strings.TrimSpace(os.Getenv("PEBBLE_RELAY_TOKEN")) })
	rc, err := mesh.DialRelay(ctx, localPeer, spec, tok)
	if err != nil {
		if hasDirectAddr {
			return nil, nil
		}
		return nil, fmt.Errorf("connect mesh relay: %w", err)
	}
	return rc, nil
}
