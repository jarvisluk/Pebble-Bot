package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bot-hub/internal/tunnel"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func runInitMain(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) int {
	if err := runInitCmd(ctx, args, cwd, stdout, stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}
func runJoinMain(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) int {
	if err := runJoinCmd(ctx, args, cwd, stdout, stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}
func defaultHeadlessTier() string {
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return protocol.PeerPriorityOnDemand
	}
	return protocol.PeerPriorityStandard
}
func runInitCmd(_ context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag, nameFlag, tierFlag, harnessFlag, jsonOut := fs.String("dir", "", "Pebble data directory (defaults to current directory)"), fs.String("name", "", "device display name (defaults to hostname)"), fs.String("tier", protocol.PeerPriorityPrimary, "priority tier: primary|standard|on_demand"), fs.String("harness", "opencode", "default harness"), fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := cmp.Or(strings.TrimSpace(*dirFlag), cwd)
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return err
		}
	}
	tier, err := protocol.NormalizePriorityTier(*tierFlag)
	if err != nil {
		return err
	}
	tier = cmp.Or(tier, protocol.PeerPriorityPrimary)
	devName := strings.TrimSpace(*nameFlag)
	zzIf(devName == "", func() { devName, _ = os.Hostname() })
	cfgPath, created, err := config.EnsureStarterConfig(dir, strings.TrimSpace(*harnessFlag))
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		return err
	}
	stateDir := config.StateDir(cfg, "")
	if stateDir == "" && strings.TrimSpace(cfg.StateFile) != "" {
		stateDir = filepath.Dir(cfg.StateFile)
	}
	if stateDir == "" {
		stateDir = filepath.Join(dir, "state")
	}
	if instLock, lockErr := hub.TryAcquireInstanceLock(stateDir); lockErr != nil {
		if errors.Is(lockErr, hub.ErrHubInstanceLocked) {
			return fmt.Errorf("cannot init while a local Pebble Hub is running on %s; stop `pebble serve` first", stateDir)
		}
		return fmt.Errorf("acquire hub instance lock: %w", lockErr)
	} else if instLock != nil {
		defer instLock.Close()
	}
	if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		zzIf(raw.Node == nil, func() { raw.Node = &config.NodeConfig{} })
		raw.Node.Name, raw.Node.PriorityTier = devName, tier
		enabled := true
		zzIf(raw.Mesh == nil, func() { raw.Mesh = &config.MeshConfig{} })
		raw.Mesh.Enabled = &enabled
		return nil
	}); err != nil {
		return err
	}
	id, err := mesh.LoadOrCreateIdentity(stateDir)
	if err != nil {
		return err
	}
	genesisMeshID := mesh.MeshIDFromSeed(id.PeerID.String())
	if cfg.Mesh != nil && strings.TrimSpace(cfg.Mesh.MeshID) != "" {
		if clean, serr := mesh.SanitizeProfileID(cfg.Mesh.MeshID); serr == nil && clean != "" {
			genesisMeshID = clean
		}
	} else {
		_ = config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
			zzIf(raw.Mesh == nil, func() { raw.Mesh = &config.MeshConfig{} })
			if strings.TrimSpace(raw.Mesh.MeshID) == "" {
				raw.Mesh.MeshID = genesisMeshID
			}
			return nil
		})
	}
	if *jsonOut {
		return json.NewEncoder(stdout).Encode(map[string]any{"ok": true, "created": created, "dir": dir, "configPath": cfgPath, "peerId": id.PeerID.String(), "meshId": genesisMeshID, "deviceName": devName, "priorityTier": tier})
	}
	fmt.Fprintf(stdout, "Initialized Pebble mesh node\n")
	fmt.Fprintf(stdout, "  dir:    %s\n", dir)
	fmt.Fprintf(stdout, "  name:   %s\n", devName)
	fmt.Fprintf(stdout, "  tier:   %s\n", tier)
	fmt.Fprintf(stdout, "  peerId: %s\n", id.PeerID.String())
	fmt.Fprintf(stdout, "Run `pebble serve` to start this peer.\n")
	return nil
}
func runJoinCmd(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag, nameFlag, tierFlag, lanFlag, tokenFlag, timeoutFlag, jsonOut := fs.String("dir", "", "Pebble data directory (defaults to current directory)"), fs.String("name", "", "device display name (defaults to hostname)"), fs.String("tier", "", "priority tier: primary|standard|on_demand (defaults to on_demand on headless Linux, standard otherwise)"), fs.Bool("lan", false, "discover Pebble mesh on the local network via mDNS"), fs.String("token", "", "optional token for legacy mesh:// or http(s):// addresses"), fs.Duration("timeout", 90*time.Second, "maximum time to wait for approval"), fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := cmp.Or(strings.TrimSpace(*dirFlag), cwd)
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return err
		}
	}
	devName := strings.TrimSpace(*nameFlag)
	zzIf(devName == "", func() { devName, _ = os.Hostname() })
	tierRaw := strings.TrimSpace(*tierFlag)
	zzIf(tierRaw == "", func() { tierRaw = defaultHeadlessTier() })
	tier, err := protocol.NormalizePriorityTier(tierRaw)
	if err != nil {
		return err
	}
	stateDir := filepath.Join(dir, "state")
	id, err := mesh.LoadOrCreateIdentity(stateDir)
	if err != nil {
		return err
	}
	var bootstrap tunnel.MeshBootstrapResult
	if *lanFlag {
		peers, berr := mesh.BrowseLANPeers(ctx, 2*time.Second, id.PeerID.String())
		if berr != nil {
			return fmt.Errorf("lan discovery failed: %w", berr)
		}
		peers = mesh.FilterOutLocalPeers(peers)
		groups := mesh.GroupLANPeersByMesh(peers)
		if len(groups) == 0 {
			return errors.New("no Pebble mesh discovered on local network")
		}
		target := groups[0].PrimaryPeer
		pending, rerr := tunnel.RequestLANJoin(ctx, target.MeshLink, tunnel.MeshJoinClientOptions{Identity: id, Name: devName, Role: "peer", PriorityTier: tier})
		if rerr != nil {
			return rerr
		}
		if !*jsonOut {
			fmt.Fprintf(stdout, "Requested to join %s on LAN.\n", pending.InviterName)
			fmt.Fprintf(stdout, "Verification code: %s\n", pending.SASCode)
			fmt.Fprintf(stdout, "Approve this device on any online Pebble client...\n")
		}
		deadline := time.Now().Add(*timeoutFlag)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
			polled, perr := tunnel.PollLANJoin(ctx, pending, id)
			if perr != nil {
				return perr
			}
			switch polled.Status {
			case "approved":
				if polled.Bootstrap == nil {
					return errors.New("approved without bootstrap payload")
				}
				bootstrap = *polled.Bootstrap
				goto joined
			case "rejected":
				return errors.New("join request was rejected")
			case "expired":
				return errors.New("join request expired")
			}
		}
		return errors.New("timed out waiting for join approval")
	}
	if fs.NArg() < 1 {
		return errors.New("usage: pebble join [--lan] [--name ...] [--tier ...] <invite-uri>")
	}
	if bootstrap, err = tunnel.JoinMeshByInvite(ctx, fs.Arg(0), tunnel.MeshJoinClientOptions{Identity: id, Name: devName, Role: "peer", PriorityTier: tier, ExplicitTok: strings.TrimSpace(*tokenFlag)}); err != nil {
		return err
	}
joined:
	if err := persistJoinedPeerConfig(dir, devName, tier, bootstrap); err != nil {
		return err
	}
	if *jsonOut {
		return json.NewEncoder(stdout).Encode(map[string]any{"ok": true, "dir": dir, "peerId": id.PeerID.String(), "meshId": bootstrap.MeshID, "inviterName": bootstrap.InviterName, "deviceName": devName, "priorityTier": tier})
	}
	fmt.Fprintf(stdout, "Joined Pebble mesh via %s\n", bootstrap.InviterName)
	fmt.Fprintf(stdout, "  meshId: %s\n", bootstrap.MeshID)
	fmt.Fprintf(stdout, "  peerId: %s\n", id.PeerID.String())
	fmt.Fprintf(stdout, "  tier:   %s\n", tier)
	fmt.Fprintf(stdout, "Run `pebble serve` to start syncing and serving this peer.\n")
	return nil
}
func persistJoinedPeerConfig(dir, devName, tier string, bootstrap tunnel.MeshBootstrapResult) error {
	cfgPath, _, err := config.EnsureStarterConfig(dir, "opencode")
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		return err
	}
	stateDir := config.StateDir(cfg, "")
	if stateDir == "" && strings.TrimSpace(cfg.StateFile) != "" {
		stateDir = filepath.Dir(cfg.StateFile)
	}
	var instLock *hub.InstanceLock
	if stateDir != "" {
		instLock, err = hub.TryAcquireInstanceLock(stateDir)
		if err != nil {
			if errors.Is(err, hub.ErrHubInstanceLocked) {
				return fmt.Errorf("cannot join while a local Pebble Hub is running on %s; stop `pebble serve` first", stateDir)
			}
			return fmt.Errorf("acquire hub instance lock: %w", err)
		}
		defer instLock.Close()
	}
	if err := config.UpdateRaw(cfg, func(raw *config.HubConfig) error {
		zzIf(raw.Node == nil, func() { raw.Node = &config.NodeConfig{} })
		raw.Node.Name, raw.Node.PriorityTier = devName, tier
		enabled := true
		zzIf(raw.Mesh == nil, func() { raw.Mesh = &config.MeshConfig{} })
		raw.Mesh.Enabled, raw.OnboardingCompleted = &enabled, true
		if cleanMeshID, merr := mesh.SanitizeProfileID(strings.TrimSpace(bootstrap.MeshID)); merr == nil && cleanMeshID != "" {
			raw.Mesh.MeshID = cleanMeshID
		}
		zzIf(raw.Sync == nil, func() { raw.Sync = &config.SyncConfig{} })
		peerID := strings.TrimSpace(bootstrap.RemoteHostID)
		zzIf(peerID == "", func() { peerID = strings.TrimSpace(bootstrap.InviterPeerID) })
		if peerURL := strings.TrimSpace(bootstrap.MeshLink); peerURL != "" {
			updated := false
			for i := range raw.Sync.Peers {
				if strings.EqualFold(strings.TrimSpace(raw.Sync.Peers[i].ID), peerID) || strings.TrimSpace(raw.Sync.Peers[i].URL) == peerURL {
					raw.Sync.Peers[i].URL = peerURL
					zzIf(bootstrap.Token != "", func() { raw.Sync.Peers[i].Token = bootstrap.Token })
					zzIf(bootstrap.InviterName != "", func() { raw.Sync.Peers[i].Label = bootstrap.InviterName })
					updated = true
					break
				}
			}
			if !updated {
				raw.Sync.Peers = append(raw.Sync.Peers, config.SyncPeerConfig{ID: peerID, Label: bootstrap.InviterName, URL: peerURL, Token: bootstrap.Token})
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if st, err := state.NewStore(cfg.StateFile); err == nil {
		if cleanMeshID, merr := mesh.SanitizeProfileID(strings.TrimSpace(bootstrap.MeshID)); merr == nil && cleanMeshID != "" {
			_ = st.SetMeta(hub.GenesisMeshIDMetaKey, cleanMeshID)
		}
		_ = st.SetMeta("local_setup_completed", "0")
		if len(cfg.Bots) == 1 && config.IsUnmodifiedStarterBot(cfg.Bots[0]) {
			_ = st.SetMeta("pending_initial_mesh_sync", "1")
		}
		_ = st.Close()
	}
	return nil
}
func runMeshDiscover(ctx context.Context, args []string, cwd string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mesh discover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout, stateDir, jsonOut := fs.Duration("timeout", 2*time.Second, "mDNS browse duration"), fs.String("state-dir", "", "optional state dir to exclude local peer"), fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	exclude := ""
	if id, err := loadMeshClientIdentity(*stateDir, cwd); err == nil && id != nil {
		exclude = id.PeerID.String()
	}
	peers, err := mesh.BrowseLANPeers(ctx, *timeout, exclude)
	if err != nil {
		return err
	}
	peers = mesh.FilterOutLocalPeers(peers)
	if groups := mesh.GroupLANPeersByMesh(peers); *jsonOut {
		return json.NewEncoder(stdout).Encode(map[string]any{"peers": peers, "groups": groups})
	}
	if len(peers) == 0 {
		fmt.Fprintln(stdout, "No Pebble peers discovered on local network.")
		return nil
	}
	for _, p := range peers {
		fmt.Fprintf(stdout, "%-20s tier=%-9s mesh=%-12s %s\n", p.Name, p.PriorityTier, p.MeshID, p.MeshLink)
	}
	return nil
}
