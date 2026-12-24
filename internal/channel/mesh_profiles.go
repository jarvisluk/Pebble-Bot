package channel

import (
	"bot-hub/internal/config"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/jarvisluk/pebble-kit/mesh"
)

const (
	meshProfilesDirName     = mesh.ProfilesDirName
	meshProfileMetaFilename = mesh.ProfileMetaFilename
)

type meshProfileMeta = mesh.ProfileMetadata
type meshProfileSwitchResult = mesh.ProfileSwitchResult

func sanitizeMeshProfileID(raw string) (string, error) {
	return mesh.SanitizeProfileID(raw)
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

func (s *HTTPServer) meshProfileStore() *mesh.ProfileStore {
	s.meshOnboard.profileStoreOnce.Do(func() {
		s.meshOnboard.profileStore = mesh.NewProfileStore(mesh.ProfileStoreConfig{
			StateDir:            s.meshProfileStateDir,
			ActiveStateFileName: s.activeStateFileName,
			TrackedDirs:         []string{"vault"},
			MatchStateFile:      mesh.IsMeshScopedStateFile,
			SanitizeID:          mesh.SanitizeProfileID,
			CurrentMeshID:       s.meshFingerprint,
			CurrentMeshName:     s.localDeviceDisplayName,
			PeerCount:           s.cachedMeshPeerCount,
			MinPeerCount:        1,
			BeforeBackup: func() error {
				s.checkpointStoreBestEffort()
				return nil
			},
			SortActiveFirst: true,
			MarkActive:      true,
		})
	})
	return s.meshOnboard.profileStore
}

func (s *HTTPServer) backupCurrentMeshProfile(meshID, meshName string) (*meshProfileMeta, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	return s.meshProfileStore().Backup(meshID, meshName)
}

func (s *HTTPServer) switchMeshProfile(targetMeshID, targetMeshName string) (*meshProfileSwitchResult, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	return s.meshProfileStore().Switch(targetMeshID, targetMeshName)
}

func (s *HTTPServer) switchMeshProfileWithOptions(ctx context.Context, targetMeshID, targetMeshName string, opts mesh.SwitchOptions) (*meshProfileSwitchResult, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	return s.meshProfileStore().SwitchWithOptions(ctx, targetMeshID, targetMeshName, opts)
}

func (s *HTTPServer) listMeshProfiles() ([]meshProfileMeta, error) {
	if s == nil {
		return nil, errors.New("server unavailable")
	}
	return s.meshProfileStore().List()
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
		MeshName              string `json:"meshName"`
		AllowCreateEmpty      bool   `json:"allowCreateEmpty"`
		ExpectedCurrentMeshID string `json:"expectedCurrentMeshId"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	}
	res, err := s.switchMeshProfileWithOptions(r.Context(), targetMeshID, body.MeshName, mesh.SwitchOptions{
		ExpectedCurrentMeshID: strings.TrimSpace(body.ExpectedCurrentMeshID),
		AllowCreateEmpty:      body.AllowCreateEmpty,
	})
	if err != nil {
		switch {
		case errors.Is(err, mesh.ErrInvalidMeshID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_mesh_id"})
		case errors.Is(err, mesh.ErrRefuseWipeToEmptyProfile):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":               err.Error(),
				"code":                mesh.PairingErrCodeNonEmptyMeshSwitchBlocked,
				"requireConfirmation": true,
				"currentMeshId":       s.meshFingerprint(),
				"currentPeerCount":    max(0, s.cachedMeshPeerCount()-1),
			})
		case errors.Is(err, mesh.ErrMeshIDMismatch):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":         err.Error(),
				"code":          "mesh_id_mismatch",
				"currentMeshId": s.meshFingerprint(),
			})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
