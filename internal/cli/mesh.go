package cli

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runMeshMain(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) int {
	if err := runMeshCmd(ctx, args, cwd, stdout, stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}
func runMeshCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pebble mesh <id|listen|ping|relay> [flags]")
	}
	action, rest := args[0], args[1:]
	switch action {
	case "id":
		return runMeshID(rest, cwd, stdout, stderr)
	case "listen":
		return runMeshListen(ctx, rest, cwd, stdout, stderr)
	case "ping":
		return runMeshPing(ctx, rest, cwd, stdout, stderr)
	case "relay":
		return runMeshRelay(ctx, rest, stdout, stderr)
	case "discover":
		return runMeshDiscover(ctx, rest, cwd, stdout, stderr)
	case "status":
		return runMeshStatus(ctx, rest, cwd, stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, meshUsageText())
		return nil
	default:
		return fmt.Errorf("unknown mesh subcommand %q (expected id|listen|ping|relay|discover|status)", action)
	}
}
func meshUsageText() string {
	return `Usage:
  pebble mesh id     [--state-dir dir] [--json]
  pebble mesh listen [--listen addr] [--state-dir dir] [--root dir] [--relay addr-or-url] [--relay-token tok] [--allow-peers ids] [--no-exec] [--no-shell] [--no-sftp] [--read-only-sftp] [--json]
  pebble mesh ping   [--state-dir dir] [--peer id] [--relay addr-or-url] [--relay-token tok] [--timeout dur] [--count N] [--json] <peer-addr-or-id>
  pebble mesh relay  [--udp addr] [--http addr] [--tls-cert cert] [--tls-key key] [--token tok] [--peer-ttl dur] [--max-peers N] [--max-packet-bytes N] [--max-pps N] [--json]
  pebble mesh discover [--timeout dur] [--state-dir dir] [--json]
  pebble mesh status [--state-dir dir] [--addr url] [--json]`
}
func resolveMeshStateDir(flagDir, cwd string) string {
	if d := strings.TrimSpace(flagDir); d != "" {
		if !filepath.IsAbs(d) && cwd != "" {
			return filepath.Join(cwd, d)
		}
		return d
	}
	if cwd != "" {
		return filepath.Join(cwd, "state")
	}
	return "state"
}
func loadMeshClientIdentity(stateDirFlag, cwd string) (*mesh.Identity, error) {
	if d := strings.TrimSpace(stateDirFlag); d != "" {
		return mesh.LoadOrCreateIdentity(resolveMeshStateDir(d, cwd))
	}
	if cwd != "" {
		existing := mesh.IdentityPath(filepath.Join(cwd, "state"))
		if id, err := mesh.LoadIdentity(existing); err == nil {
			return id, nil
		}
	}
	return mesh.GenerateIdentity()
}
func runMeshID(args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh id", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir, jsonOut := fs.String("state-dir", "", "directory storing mesh-identity.json (defaults to <cwd>/state)"), fs.Bool("json", false, "output identity as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := resolveMeshStateDir(*stateDir, cwd)
	id, err := mesh.LoadOrCreateIdentity(dir)
	if err != nil {
		return err
	}
	if *jsonOut {
		payload := struct {
			PeerID       string `json:"peerId"`
			IdentityPath string `json:"identityPath"`
		}{PeerID: id.PeerID.String(), IdentityPath: mesh.IdentityPath(dir)}
		return json.NewEncoder(stdout).Encode(payload)
	}
	_, err = fmt.Fprintln(stdout, id.PeerID.String())
	return err
}
func runMeshListen(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh listen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listenAddr, stateDir, rootDir, relayAddr, relayToken, allowPeers := fs.String("listen", "127.0.0.1:4433", "UDP listen address for the QUIC mesh node"), fs.String("state-dir", "", "directory storing mesh-identity.json (defaults to <cwd>/state)"), fs.String("root", "", "allowed workspace root for embedded SSH and SFTP (defaults to cwd)"), fs.String("relay", "", "optional stateless UDP/WSS relay address or URL"), fs.String("relay-token", "", "optional relay auth token (defaults to PEBBLE_RELAY_TOKEN)"), fs.String("allow-peers", "", "optional comma-separated list of authorized peer IDs for SSH")
	noExec, noShell, noSFTP, readOnlySFTP, jsonOut := fs.Bool("no-exec", false, "disable SSH exec requests"), fs.Bool("no-shell", false, "disable interactive and persistent SSH shells"), fs.Bool("no-sftp", false, "disable SFTP subsystem"), fs.Bool("read-only-sftp", false, "restrict SFTP access to read-only operations"), fs.Bool("json", false, "output listener metadata as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := resolveMeshStateDir(*stateDir, cwd)
	id, err := mesh.LoadOrCreateIdentity(dir)
	if err != nil {
		return err
	}
	wsRoot := cmp.Or(strings.TrimSpace(*rootDir), cwd)
	if wsRoot == "" {
		if wsRoot, err = os.Getwd(); err != nil {
			return fmt.Errorf("resolve workspace root: %w", err)
		}
	}
	zzIf(!filepath.IsAbs(wsRoot) && cwd != "", func() { wsRoot = filepath.Join(cwd, wsRoot) })
	var allowedSet map[mesh.PeerID]bool
	if raw := strings.TrimSpace(*allowPeers); raw != "" {
		allowedSet = make(map[mesh.PeerID]bool)
		for _, part := range strings.Split(raw, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			pid, perr := mesh.ParsePeerID(p)
			if perr != nil {
				return fmt.Errorf("invalid --allow-peers entry %q: %w", p, perr)
			}
			allowedSet[pid] = true
		}
	}
	rctx, rcancel := context.WithTimeout(ctx, 10*time.Second)
	relay, err := dialMeshRelayForCLI(rctx, id.PeerID, *relayAddr, "", *relayToken, false)
	rcancel()
	if err != nil {
		return err
	}
	node, err := mesh.NewNode(mesh.NodeConfig{Identity: id, ListenAddr: *listenAddr, Relay: relay})
	if err != nil {
		zzIf(relay != nil, func() { _ = relay.Close() })
		return err
	}
	defer func() { _ = node.Close() }()
	sshSrv, err := mesh.NewSSHServer(id, func(peer mesh.PeerID, _ mesh.SSHAuthReq) (mesh.SSHPolicy, error) {
		if len(allowedSet) > 0 && !allowedSet[peer] {
			return mesh.SSHPolicy{}, fmt.Errorf("peer %s is not in allowed peer list", peer.ShortString())
		}
		return mesh.SSHPolicy{AllowedRoot: wsRoot, WorkDir: wsRoot, AllowExec: !*noExec, AllowShell: !*noShell, AllowSFTP: !*noSFTP, ReadOnlySFTP: *readOnlySFTP}, nil
	})
	if err != nil {
		return err
	}
	defer func() { _ = sshSrv.Close() }()
	sshSrv.AttachToNode(node)
	if *jsonOut {
		info := struct {
			PeerID     string `json:"peerId"`
			ListenAddr string `json:"listenAddr"`
			Link       string `json:"link"`
			Root       string `json:"root"`
		}{PeerID: node.PeerID().String(), ListenAddr: node.LocalAddr().String(), Link: node.Link(), Root: wsRoot}
		if err := json.NewEncoder(stdout).Encode(info); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(stdout, "peer_id: %s\n", node.PeerID().String())
		fmt.Fprintf(stdout, "listen:  %s\n", node.LocalAddr().String())
		fmt.Fprintf(stdout, "link:    %s\n", node.Link())
		fmt.Fprintf(stdout, "root:    %s\n", wsRoot)
	}
	<-ctx.Done()
	return nil
}
func runMeshPing(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh ping", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir, peerOverride, relayAddr, relayToken, timeout, count, jsonOut := fs.String("state-dir", "", "optional directory storing mesh-identity.json"), fs.String("peer", "", "optional expected remote peer ID"), fs.String("relay", "", "optional stateless UDP/WSS relay address or URL"), fs.String("relay-token", "", "optional relay auth token (defaults to PEBBLE_RELAY_TOKEN)"), fs.Duration("timeout", 10*time.Second, "ping dial and round-trip timeout"), fs.Int("count", 1, "number of pings to send"), fs.Bool("json", false, "output ping metrics as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: pebble mesh ping [flags] <peer-addr-or-id>")
	}
	if *count <= 0 {
		return errors.New("--count must be >= 1")
	}
	target := strings.TrimSpace(fs.Arg(0))
	parsed, err := mesh.ParsePeerTargetFull(target)
	if err != nil {
		return err
	}
	expectedPeer, addr := parsed.Peer, parsed.Addr
	if po := strings.TrimSpace(*peerOverride); po != "" {
		pars, perr := mesh.ParsePeerID(po)
		if perr != nil {
			return fmt.Errorf("invalid --peer: %w", perr)
		}
		expectedPeer = &pars
	}
	id, err := loadMeshClientIdentity(*stateDir, cwd)
	if err != nil {
		return err
	}
	rctx, rcancel := context.WithTimeout(ctx, *timeout)
	relay, err := dialMeshRelayForCLI(rctx, id.PeerID, *relayAddr, parsed.Relay, *relayToken, addr != "")
	rcancel()
	if err != nil {
		return err
	}
	node, err := mesh.NewNode(mesh.NodeConfig{Identity: id, ListenAddr: ":0", Relay: relay})
	if err != nil {
		zzIf(relay != nil, func() { _ = relay.Close() })
		return err
	}
	defer func() { _ = node.Close() }()
	pctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var peerID mesh.PeerID
	if expectedPeer != nil {
		zzIf(addr != "", func() { node.AddPeer(*expectedPeer, addr) })
		if _, err := node.DialPeer(pctx, *expectedPeer); err != nil {
			return fmt.Errorf("dial mesh peer %s: %w", expectedPeer.ShortString(), err)
		}
		peerID = *expectedPeer
	} else if addr != "" {
		if peerID, err = node.DialAddr(pctx, addr, nil); err != nil {
			return fmt.Errorf("dial mesh peer %s: %w", addr, err)
		}
	} else {
		return errors.New("missing peer address or peer id")
	}
	rttsMs := make([]float64, 0, *count)
	var sumMs float64
	for i := 0; i < *count; i++ {
		rtt, perr := node.Ping(pctx, peerID)
		if perr != nil {
			return fmt.Errorf("mesh ping %d failed: %w", i+1, perr)
		}
		ms := float64(rtt.Microseconds()) / 1000.0
		rttsMs = append(rttsMs, ms)
		sumMs += ms
		zzIf(!*jsonOut, func() { fmt.Fprintf(stdout, "pong from %s seq=%d rtt=%.2fms\n", peerID.ShortString(), i+1, ms) })
	}
	if *jsonOut {
		payload := struct {
			PeerID string    `json:"peerId"`
			Addr   string    `json:"addr,omitempty"`
			Count  int       `json:"count"`
			RTTsMs []float64 `json:"rttsMs"`
			AvgMs  float64   `json:"avgMs"`
		}{PeerID: peerID.String(), Addr: addr, Count: len(rttsMs), RTTsMs: rttsMs, AvgMs: sumMs / float64(len(rttsMs))}
		return json.NewEncoder(stdout).Encode(payload)
	}
	return nil
}
