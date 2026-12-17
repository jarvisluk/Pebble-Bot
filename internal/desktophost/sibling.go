package desktophost

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LocalSiblingMesh describes an existing Pebble Remote Desktop mesh identity
// found on the same computer under the same OS user.
type LocalSiblingMesh struct {
	AppName      string `json:"appName"`
	NodeName     string `json:"nodeName"`
	IdentityPath string `json:"identityPath,omitempty"`
	PeerIDShort  string `json:"peerIdShort,omitempty"`
	Running      bool   `json:"running"`
}

func resolveLocalSiblingIdentityPath(homeDir, selfDir string) string {
	home := strings.TrimSpace(homeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = strings.TrimSpace(h)
		}
	}
	if home == "" {
		return ""
	}
	selfIDPath := ""
	if strings.TrimSpace(selfDir) != "" {
		selfIDPath = filepath.Clean(mesh.IdentityPath(filepath.Join(selfDir, "state")))
	}
	candidates := []string{
		mesh.IdentityPath(filepath.Join(home, ".pebble-remote-desktop")),
		mesh.IdentityPath(filepath.Join(home, "Library", "Application Support", "PebbleRemoteDesktop")),
		mesh.IdentityPath(filepath.Join(home, "Library", "Application Support", "pebble-remote-desktop")),
	}
	for _, cand := range candidates {
		cleaned := filepath.Clean(cand)
		if selfIDPath != "" && cleaned == selfIDPath {
			continue
		}
		if st, err := os.Stat(cleaned); err == nil && !st.IsDir() {
			return cleaned
		}
	}
	return ""
}

// DetectLocalSiblingMesh checks local user directories for an existing
// pebble-remote-desktop mesh identity without making blocking network calls.
func DetectLocalSiblingMesh(homeDir, selfDir string) *LocalSiblingMesh {
	idPath := resolveLocalSiblingIdentityPath(homeDir, selfDir)
	if idPath == "" {
		return nil
	}
	id, err := mesh.LoadIdentity(idPath)
	if err != nil || id == nil || id.PeerID.IsZero() {
		return nil
	}
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		hostname = "This Computer"
	}
	return &LocalSiblingMesh{
		AppName:      "Pebble Remote Desktop",
		NodeName:     hostname,
		IdentityPath: idPath,
		PeerIDShort:  id.PeerID.ShortString(),
		Running:      false,
	}
}

// StartLinkLocalSibling adopts a verified same-machine pebble-remote-desktop
// mesh identity into this host's state directory and starts the local mesh
// node without requiring cross-device SAS verification.
func (h *Host) StartLinkLocalSibling(deviceName, priorityTier string) error {
	return h.startLinkLocalSiblingFromHome("", deviceName, priorityTier)
}

func (h *Host) startLinkLocalSiblingFromHome(homeDir, deviceName, priorityTier string) error {
	idPath := resolveLocalSiblingIdentityPath(homeDir, h.dir)
	if idPath == "" {
		return errors.New("no local Pebble Remote Desktop mesh identity found on this computer")
	}
	siblingID, err := mesh.LoadIdentity(idPath)
	if err != nil || siblingID == nil || siblingID.PeerID.IsZero() {
		return fmt.Errorf("invalid local sibling mesh identity: %w", err)
	}
	targetDir := filepath.Join(h.dir, "state")
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	targetPath := mesh.IdentityPath(targetDir)
	if err := mesh.SaveIdentity(targetPath, siblingID); err != nil {
		return fmt.Errorf("adopt local sibling mesh identity: %w", err)
	}
	go h.StartCreateMesh(deviceName, priorityTier)
	return nil
}
