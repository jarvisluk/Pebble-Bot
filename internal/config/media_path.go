package config

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

const DefaultMediaRelDir = "state/media"

func StateDir(cfg *HubConfig, dbPath string) string {
	if p := strings.TrimSpace(dbPath); p != "" && p != ":memory:" {
		return filepath.Dir(p)
	}
	if cfg != nil {
		if p := strings.TrimSpace(cfg.StateFile); p != "" {
			return filepath.Dir(p)
		}
		if p := strings.TrimSpace(cfg.MessagesDir); p != "" {
			return filepath.Dir(p)
		}
		if root := strings.TrimSpace(cfg.ProjectRoot); root != "" {
			return filepath.Join(root, "state")
		}
	}
	return ""
}

func MediaDir(cfg *HubConfig) string {
	return MediaDirWithDB(cfg, "")
}

func MediaDirWithDB(cfg *HubConfig, dbPath string) string {
	if sd := StateDir(cfg, dbPath); sd != "" {
		return filepath.Join(sd, "media")
	}
	return filepath.Join(os.TempDir(), "pebble-media")
}

func MediaRelDir(cfg *HubConfig) string {
	return MediaRelDirWithDB(cfg, "")
}

func MediaRelDirWithDB(cfg *HubConfig, dbPath string) string {
	if cfg == nil || strings.TrimSpace(cfg.ProjectRoot) == "" {
		return DefaultMediaRelDir
	}
	root := filepath.Clean(strings.TrimSpace(cfg.ProjectRoot))
	mediaAbs := MediaDirWithDB(cfg, dbPath)
	relOS, err := filepath.Rel(root, mediaAbs)
	if err != nil {
		return DefaultMediaRelDir
	}
	rel := path.Clean(filepath.ToSlash(relOS))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
		return DefaultMediaRelDir
	}
	return rel
}
