package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const pendingHealthMarkerFile = ".update-pending-health.json"

type RollbackEvent struct {
	FromVersion string `json:"fromVersion"`
	ToVersion   string `json:"toVersion"`
	Reason      string `json:"reason"`
	At          string `json:"at"`
}

type pendingHealthMarker struct {
	TargetPath      string `json:"targetPath"`
	BackupPath      string `json:"backupPath"`
	PreviousVersion string `json:"previousVersion"`
	NewVersion      string `json:"newVersion"`
	StartedAt       string `json:"startedAt"`
	Attempts        int    `json:"attempts"`
}

func pendingHealthMarkerPath(stateDir string) string {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return ""
	}
	return filepath.Join(stateDir, pendingHealthMarkerFile)
}

func writePendingHealthMarker(stateDir string, marker pendingHealthMarker) error {
	markerPath := pendingHealthMarkerPath(stateDir)
	if markerPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(markerPath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(markerPath), ".update-health-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, markerPath); err != nil {
		return err
	}
	committed = true
	return nil
}

// RollbackGuard inspects any pending post-update health marker on startup.
// On the first boot after an update (Attempts == 0), it increments Attempts and
// leaves the marker in place until ConfirmHealthy is called. If the process
// crashes before ConfirmHealthy runs, the next boot sees Attempts >= 1 and
// restores BackupPath back over TargetPath automatically.
func RollbackGuard(stateDir, currentVersion string) *RollbackEvent {
	markerPath := pendingHealthMarkerPath(stateDir)
	if markerPath == "" {
		return nil
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return nil
	}
	var marker pendingHealthMarker
	if err := json.Unmarshal(raw, &marker); err != nil {
		_ = os.Remove(markerPath)
		return nil
	}
	targetPath := strings.TrimSpace(marker.TargetPath)
	backupPath := strings.TrimSpace(marker.BackupPath)
	if targetPath == "" || backupPath == "" {
		_ = os.Remove(markerPath)
		return nil
	}
	if marker.Attempts >= 1 {
		if _, statErr := os.Lstat(backupPath); statErr == nil {
			_ = os.RemoveAll(targetPath + ".failed")
			_ = os.Rename(targetPath, targetPath+".failed")
			if restoreErr := os.Rename(backupPath, targetPath); restoreErr == nil {
				_ = os.Remove(markerPath)
				return &RollbackEvent{
					FromVersion: marker.NewVersion,
					ToVersion:   marker.PreviousVersion,
					Reason:      "startup_health_check_failed",
					At:          time.Now().UTC().Format(time.RFC3339),
				}
			}
		}
		_ = os.Remove(markerPath)
		return nil
	}
	marker.Attempts++
	_ = writePendingHealthMarker(stateDir, marker)
	return nil
}

// ConfirmHealthy clears the pending post-update health marker and removes stale backups.
func ConfirmHealthy(stateDir, targetPath string) error {
	if markerPath := pendingHealthMarkerPath(stateDir); markerPath != "" {
		if err := os.Remove(markerPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	CleanupStaleBackup(targetPath)
	return nil
}

func (m *Manager) ConfirmHealthy() error {
	m.mu.Lock()
	stateDir := ""
	if m.statePath != "" {
		stateDir = filepath.Dir(m.statePath)
	}
	targetPath := m.installTarget.Path
	m.mu.Unlock()
	return ConfirmHealthy(stateDir, targetPath)
}

func (m *Manager) RollbackEvent() *RollbackEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rollbackEvent == nil {
		return nil
	}
	cp := *m.rollbackEvent
	return &cp
}
