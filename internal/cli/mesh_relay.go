package cli

import (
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

	"bot-hub/internal/mesh"
)

func runMeshRelay(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh relay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	udpAddr := fs.String("udp", ":3478", "UDP listen address for stateless packet relay (empty disables UDP)")
	httpAddr := fs.String("http", ":8443", "HTTP/WSS listen address for /relay and /healthz (empty disables HTTP/WSS)")
	tlsCert := fs.String("tls-cert", "", "optional TLS certificate PEM path for HTTPS/WSS listener")
	tlsKey := fs.String("tls-key", "", "optional TLS private key PEM path for HTTPS/WSS listener")
	token := fs.String("token", "", "optional shared auth token (defaults to PEBBLE_RELAY_TOKEN)")
	peerTTL := fs.Duration("peer-ttl", 2*time.Minute, "idle UDP peer registration expiry duration")
	maxPeers := fs.Int("max-peers", 4096, "maximum concurrent peers per relay transport")
	maxPacketBytes := fs.Int("max-packet-bytes", 16384, "maximum relayed packet payload size in bytes")
	maxPPS := fs.Int("max-pps", 2000, "maximum UDP packets per second per source IP")
	jsonOut := fs.Bool("json", false, "output relay listener metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	udpListen := strings.TrimSpace(*udpAddr)
	httpListen := strings.TrimSpace(*httpAddr)
	if udpListen == "" && httpListen == "" {
		return errors.New("at least one of --udp or --http must be non-empty")
	}

	certPath := strings.TrimSpace(*tlsCert)
	keyPath := strings.TrimSpace(*tlsKey)
	if (certPath == "") != (keyPath == "") {
		return errors.New("--tls-cert and --tls-key must be specified together")
	}

	authToken := strings.TrimSpace(*token)
	if authToken == "" {
		authToken = strings.TrimSpace(os.Getenv("PEBBLE_RELAY_TOKEN"))
	}

	var udpSrv *mesh.UDPRelayServer
	boundUDP := ""
	if udpListen != "" {
		var err error
		udpSrv, err = mesh.StartUDPRelayServerWithConfig(mesh.UDPRelayConfig{
			ListenAddr:       udpListen,
			PeerTTL:          *peerTTL,
			MaxPeers:         *maxPeers,
			MaxPacketBytes:   *maxPacketBytes,
			MaxPacketsPerSec: *maxPPS,
			AuthToken:        authToken,
		})
		if err != nil {
			return err
		}
		boundUDP = udpSrv.Addr().String()
		defer func() { _ = udpSrv.Close() }()
	}

	var (
		wssSrv    *mesh.WSSRelayServer
		httpSrv   *http.Server
		httpLn    net.Listener
		httpErrCh = make(chan error, 1)
		boundHTTP string
		hasTLS    bool
	)
	if httpListen != "" {
		var extraFn func() map[string]any
		if udpSrv != nil {
			extraFn = func() map[string]any {
				return map[string]any{
					"udp": udpSrv.Stats(),
				}
			}
		}
		wssSrv = mesh.NewWSSRelayServer(mesh.WSSRelayConfig{
			AuthToken:        authToken,
			MaxPeers:         *maxPeers,
			MaxPacketBytes:   *maxPacketBytes,
			ExtraHealthStats: extraFn,
		})
		defer func() { _ = wssSrv.Close() }()

		ln, err := net.Listen("tcp", httpListen)
		if err != nil {
			return fmt.Errorf("listen http relay %q: %w", httpListen, err)
		}
		httpLn = ln
		boundHTTP = ln.Addr().String()

		httpSrv = &http.Server{
			Handler:           wssSrv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		if certPath != "" {
			cert, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err != nil {
				_ = ln.Close()
				return fmt.Errorf("load relay TLS certificate: %w", err)
			}
			httpSrv.TLSConfig = &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
			}
			hasTLS = true
		}

		go func() {
			var serr error
			if hasTLS {
				serr = httpSrv.ServeTLS(httpLn, "", "")
			} else {
				serr = httpSrv.Serve(httpLn)
			}
			if serr != nil && !errors.Is(serr, http.ErrServerClosed) && !errors.Is(serr, net.ErrClosed) {
				httpErrCh <- serr
			}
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
		}{
			UDPAddr:      boundUDP,
			HTTPAddr:     boundHTTP,
			TLS:          hasTLS,
			AuthRequired: authToken != "",
		}
		if boundHTTP != "" {
			info.WSSPath = "/relay"
			info.HealthzPath = "/healthz"
		}
		if err := json.NewEncoder(stdout).Encode(info); err != nil {
			return err
		}
	} else {
		if boundUDP != "" {
			fmt.Fprintf(stdout, "udp:  %s\n", boundUDP)
		}
		if boundHTTP != "" {
			scheme := "ws"
			hscheme := "http"
			if hasTLS {
				scheme = "wss"
				hscheme = "https"
			}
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

	if httpSrv != nil {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := httpSrv.Shutdown(sctx); err != nil {
			_ = httpSrv.Close()
		}
		scancel()
	}
	return nil
}

func dialMeshRelayForCLI(ctx context.Context, localPeer mesh.PeerID, flagRelay, linkRelay, flagToken string, hasDirectAddr bool) (mesh.RelayTransport, error) {
	spec := strings.TrimSpace(flagRelay)
	if spec == "" {
		spec = strings.TrimSpace(linkRelay)
	}
	if spec == "" {
		return nil, nil
	}
	tok := strings.TrimSpace(flagToken)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("PEBBLE_RELAY_TOKEN"))
	}
	rc, err := mesh.DialRelay(ctx, localPeer, spec, tok)
	if err != nil {
		if hasDirectAddr {
			return nil, nil
		}
		return nil, fmt.Errorf("connect mesh relay: %w", err)
	}
	return rc, nil
}
