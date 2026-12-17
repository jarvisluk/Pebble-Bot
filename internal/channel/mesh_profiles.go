package channel

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	meshProfilesDirName     = "mesh-profiles"
	meshProfileMetaFilename = "profile.json"
)

type meshProfileMeta struct {
	MeshID    string `json:"meshId"`
	MeshName  string `json:"meshName"`
	SavedAt   string `json:"savedAt"`
	PeerCount int    `json:"peerCount"`
	Active    bool   `json:"active,omitempty"`
}

type meshProfileSwitchResult struct {
	OK               bool             `json:"ok"`
	MeshID           string           `json:"meshId"`
	MeshName         string           `json:"meshName,omitempty"`
	PreviousMeshID   string           `json:"previousMeshId,omitempty"`
	Restored         bool             `json:"restored"`
	InitializedClean bool             `json:"initializedClean,omitempty"`
	Profile          *meshProfileMeta `json:"profile,omitempty"`
}

func sanitizeMeshProfileID(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "." || s == ".." || strings.Contains(s, "..") || strings.ContainsAny(s, "/\\\x00") {
		return "", errors.New("invalid meshId")
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			return "", errors.New("invalid meshId: only alphanumeric, '-' and '_' are allowed")
		}
	}
	out := b.String()
	if out == "" || len(out) > 128 {
		return "", errors.New("invalid meshId")
	}
	return out, nil
}

func (s *HTTPServer) meshProfileStateDir() string {
	if s == nil || s.hub == nil {
		return ""
	}
	dbPath := ""
	if st := s.hub.Store(); st != nil {
		dbPath = st.DBPath()
	}
	return config.StateDir(s.hub.Config(), dbPath)
}

func (s *HTTPServer) activeStateFileName(stateDir string) string {
	if s == nil || s.hub == nil || stateDir == "" {
		return "hub.db"
	}
	var candidate string
	if st := s.hub.Store(); st != nil {
		if p := strings.TrimSpace(st.DBPath()); p != "" && p != ":memory:" {
			candidate = p
		}
	}
	if candidate == "" {
		if cfg := s.hub.Config(); cfg != nil && strings.TrimSpace(cfg.StateFile) != "" {
			candidate = strings.TrimSpace(cfg.StateFile)
		}
	}
	if candidate != "" && filepath.Clean(filepath.Dir(candidate)) == filepath.Clean(stateDir) {
		return filepath.Base(candidate)
	}
	return "hub.db"
}

func isMeshScopedStateFile(name, activeStateBase string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" || strings.HasPrefix(low, ".") {
		return false
	}
	if strings.HasSuffix(low, "-wal") || strings.HasSuffix(low, "-shm") || strings.HasSuffix(low, "-journal") {
		return false
	}
	if low == "hub.db" {
		return true
	}
	if activeStateBase != "" && strings.EqualFold(name, activeStateBase) {
		return true
	}
	switch low {
	case "mesh-identity.json", "tailcat-identity.json", "mesh-peers.json", "cluster-manifest.json", "cluster-state.json":
		return true
	}
	if strings.HasSuffix(low, ".json") {
		if strings.HasPrefix(low, "mesh-") || strings.HasPrefix(low, "cluster-") || strings.HasPrefix(low, "peers") {
			return true
		}
	}
	return false
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}

	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mesh-profile-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		cleanupTmp()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanupTmp()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, info.Mode().Perm())
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func writeFileAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mesh-profile-meta-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func copyDirContents(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".mesh-profile-") {
			continue
		}
		typ := entry.Type()
		if typ&os.ModeSocket != 0 || typ&os.ModeSymlink != 0 {
			continue
		}
		srcPath := filepath.Join(srcDir, name)
		dstPath := filepath.Join(dstDir, name)
		if entry.IsDir() {
			if err := copyDirContents(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if err := copyFileAtomic(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func (s *HTTPServer) checkpointStoreBestEffort() {
	if s == nil || s.hub == nil {
		return
	}
	if st := s.hub.Store(); st != nil {
		if db := st.DB(); db != nil {
			_, _ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		}
	}
}

func (s *HTTPServer) backupCurrentMeshProfile(meshID, meshName string) (*meshProfileMeta, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	s.meshOnboard.meshProfilesMu.Lock()
	defer s.meshOnboard.meshProfilesMu.Unlock()
	return s.backupCurrentMeshProfileLocked(meshID, meshName)
}

func (s *HTTPServer) backupCurrentMeshProfileLocked(meshID, meshName string) (*meshProfileMeta, error) {
	stateDir := s.meshProfileStateDir()
	if stateDir == "" {
		return nil, errors.New("state directory unavailable")
	}
	id := strings.TrimSpace(meshID)
	if id == "" {
		id = s.meshFingerprint()
	}
	sanitized, err := sanitizeMeshProfileID(id)
	if err != nil {
		return nil, err
	}
	name := cmp.Or(strings.TrimSpace(meshName), s.localDeviceDisplayName(), sanitized)

	profilesRoot := filepath.Join(stateDir, meshProfilesDirName)
	if err := os.MkdirAll(profilesRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create mesh profiles dir: %w", err)
	}

	s.checkpointStoreBestEffort()

	randTok, err := mesh.RandomHexToken(6)
	if err != nil {
		randTok = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	stageDir := filepath.Join(profilesRoot, ".tmp-"+sanitized+"-"+randTok)
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		return nil, fmt.Errorf("create staging profile dir: %w", err)
	}
	defer func() {
		if stageDir != "" {
			_ = os.RemoveAll(stageDir)
		}
	}()

	activeBase := s.activeStateFileName(stateDir)
	entries, err := os.ReadDir(stateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read state dir: %w", err)
	}
	for _, entry := range entries {
		entryName := entry.Name()
		if entryName == meshProfilesDirName {
			continue
		}
		if entry.IsDir() {
			if strings.EqualFold(entryName, "vault") {
				if err := copyDirContents(filepath.Join(stateDir, entryName), filepath.Join(stageDir, "vault")); err != nil {
					return nil, fmt.Errorf("backup vault dir: %w", err)
				}
			}
			continue
		}
		if isMeshScopedStateFile(entryName, activeBase) {
			if err := copyFileAtomic(filepath.Join(stateDir, entryName), filepath.Join(stageDir, entryName)); err != nil {
				return nil, fmt.Errorf("backup state file %s: %w", entryName, err)
			}
		}
	}

	meta := &meshProfileMeta{
		MeshID:    sanitized,
		MeshName:  name,
		SavedAt:   time.Now().UTC().Format(time.RFC3339),
		PeerCount: max(1, s.cachedMeshPeerCount()),
	}
	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal profile metadata: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(stageDir, meshProfileMetaFilename), rawMeta, 0o600); err != nil {
		return nil, fmt.Errorf("write profile metadata: %w", err)
	}

	targetDir := filepath.Join(profilesRoot, sanitized)
	var oldDir string
	if _, statErr := os.Stat(targetDir); statErr == nil {
		oldDir = filepath.Join(profilesRoot, ".old-"+sanitized+"-"+randTok)
		if err := os.Rename(targetDir, oldDir); err != nil {
			return nil, fmt.Errorf("rotate previous profile dir: %w", err)
		}
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if oldDir != "" {
			_ = os.Rename(oldDir, targetDir)
		}
		return nil, fmt.Errorf("commit profile dir: %w", err)
	}
	stageDir = ""
	if oldDir != "" {
		_ = os.RemoveAll(oldDir)
	}
	return meta, nil
}

func (s *HTTPServer) clearMeshScopedStateLocked(stateDir, activeBase string) error {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		entryName := entry.Name()
		if entryName == meshProfilesDirName {
			continue
		}
		if entry.IsDir() {
			if strings.EqualFold(entryName, "vault") {
				if err := os.RemoveAll(filepath.Join(stateDir, entryName)); err != nil {
					return err
				}
			}
			continue
		}
		low := strings.ToLower(entryName)
		isSidecar := strings.HasSuffix(low, "-wal") || strings.HasSuffix(low, "-shm") || strings.HasSuffix(low, "-journal")
		if isMeshScopedStateFile(entryName, activeBase) || (isSidecar && (strings.HasPrefix(low, "hub.db-") || (activeBase != "" && strings.HasPrefix(low, strings.ToLower(activeBase)+"-")))) {
			if err := os.Remove(filepath.Join(stateDir, entryName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func (s *HTTPServer) switchMeshProfile(targetMeshID, targetMeshName string) (*meshProfileSwitchResult, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	s.meshOnboard.meshProfilesMu.Lock()
	defer s.meshOnboard.meshProfilesMu.Unlock()

	stateDir := s.meshProfileStateDir()
	if stateDir == "" {
		return nil, errors.New("state directory unavailable")
	}
	sanitizedTarget, err := sanitizeMeshProfileID(targetMeshID)
	if err != nil {
		return nil, err
	}
	currentID := strings.TrimSpace(s.meshFingerprint())
	currentSanitized := ""
	if currentID != "" {
		if cleanCur, cErr := sanitizeMeshProfileID(currentID); cErr == nil {
			currentSanitized = cleanCur
		}
	}
	if currentSanitized != "" && !strings.EqualFold(currentSanitized, sanitizedTarget) {
		if _, err := s.backupCurrentMeshProfileLocked(currentSanitized, s.localDeviceDisplayName()); err != nil {
			return nil, fmt.Errorf("backup current mesh profile: %w", err)
		}
	}

	profilesRoot := filepath.Join(stateDir, meshProfilesDirName)
	targetDir := filepath.Join(profilesRoot, sanitizedTarget)
	activeBase := s.activeStateFileName(stateDir)

	info, statErr := os.Stat(targetDir)
	if statErr == nil && info.IsDir() {
		if err := s.clearMeshScopedStateLocked(stateDir, activeBase); err != nil {
			return nil, fmt.Errorf("clear current mesh state before restore: %w", err)
		}
		entries, err := os.ReadDir(targetDir)
		if err != nil {
			return nil, fmt.Errorf("read target profile dir: %w", err)
		}
		for _, entry := range entries {
			entryName := entry.Name()
			if entryName == meshProfileMetaFilename {
				continue
			}
			srcPath := filepath.Join(targetDir, entryName)
			dstPath := filepath.Join(stateDir, entryName)
			if entry.IsDir() {
				if err := copyDirContents(srcPath, dstPath); err != nil {
					return nil, fmt.Errorf("restore profile dir %s: %w", entryName, err)
				}
				continue
			}
			if err := copyFileAtomic(srcPath, dstPath); err != nil {
				return nil, fmt.Errorf("restore profile file %s: %w", entryName, err)
			}
		}
		var meta meshProfileMeta
		if raw, err := os.ReadFile(filepath.Join(targetDir, meshProfileMetaFilename)); err == nil {
			_ = json.Unmarshal(raw, &meta)
		}
		if meta.MeshID == "" {
			meta.MeshID = sanitizedTarget
		}
		if meta.MeshName == "" {
			meta.MeshName = cmp.Or(strings.TrimSpace(targetMeshName), sanitizedTarget)
		}
		return &meshProfileSwitchResult{
			OK:             true,
			MeshID:         sanitizedTarget,
			MeshName:       meta.MeshName,
			PreviousMeshID: currentSanitized,
			Restored:       true,
			Profile:        &meta,
		}, nil
	}

	if err := s.clearMeshScopedStateLocked(stateDir, activeBase); err != nil {
		return nil, fmt.Errorf("initialize clean state for new mesh: %w", err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("ensure state dir: %w", err)
	}
	cleanName := cmp.Or(strings.TrimSpace(targetMeshName), sanitizedTarget)
	return &meshProfileSwitchResult{
		OK:               true,
		MeshID:           sanitizedTarget,
		MeshName:         cleanName,
		PreviousMeshID:   currentSanitized,
		Restored:         false,
		InitializedClean: true,
	}, nil
}

func (s *HTTPServer) listMeshProfiles() ([]meshProfileMeta, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	s.meshOnboard.meshProfilesMu.Lock()
	defer s.meshOnboard.meshProfilesMu.Unlock()

	stateDir := s.meshProfileStateDir()
	if stateDir == "" {
		return []meshProfileMeta{}, nil
	}
	profilesRoot := filepath.Join(stateDir, meshProfilesDirName)
	entries, err := os.ReadDir(profilesRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []meshProfileMeta{}, nil
		}
		return nil, err
	}
	currentID := strings.TrimSpace(s.meshFingerprint())
	out := make([]meshProfileMeta, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		metaPath := filepath.Join(profilesRoot, entry.Name(), meshProfileMetaFilename)
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta meshProfileMeta
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		if meta.MeshID == "" {
			meta.MeshID = entry.Name()
		}
		meta.Active = currentID != "" && strings.EqualFold(meta.MeshID, currentID)
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].SavedAt > out[j].SavedAt
	})
	return out, nil
}

func (s *HTTPServer) handleMeshProfilesList(w http.ResponseWriter, _ *http.Request) {
	profiles, err := s.listMeshProfiles()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"currentMeshId": s.meshFingerprint(),
		"profiles":      profiles,
	})
}

func (s *HTTPServer) handleMeshProfileSwitch(w http.ResponseWriter, r *http.Request) {
	if authPrincipalFromRequest(r).Kind != principalAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin authorization required", "code": "admin_required"})
		return
	}
	targetMeshID := strings.TrimSpace(r.PathValue("meshId"))
	if targetMeshID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "meshId is required"})
		return
	}
	var body struct {
		MeshName string `json:"meshName"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	}
	res, err := s.switchMeshProfile(targetMeshID, body.MeshName)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "invalid meshId") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
