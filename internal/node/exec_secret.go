package node

import (
	"bot-hub/internal/secretstore"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type SecretWriteArgs struct {
	SecretID string            `json:"secretId"`
	Value    string            `json:"value,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
	TTLSec   int               `json:"ttlSec,omitempty"`
}

type SecretWriteResult struct {
	File      string            `json:"file,omitempty"`
	Files     map[string]string `json:"files,omitempty"`
	ExpiresAt string            `json:"expiresAt"`
}

type SecretRevokeArgs struct {
	SecretID string `json:"secretId"`
}

func (a *Agent) ensureSecretStore() (*secretstore.Store, error) {
	a.secretsMu.Lock()
	defer a.secretsMu.Unlock()
	if a.secrets != nil {
		return a.secrets, nil
	}
	base := strings.TrimSpace(a.stateDir)
	if base == "" {
		if a.homeDir != "" {
			base = filepath.Join(a.homeDir, ".pebble-node")
		} else {
			base = filepath.Join(os.TempDir(), "pebble-node-"+a.nodeID)
		}
	}
	st, err := secretstore.New(filepath.Join(base, "secrets"))
	if err != nil {
		return nil, err
	}
	a.secrets = st
	return st, nil
}

func (a *Agent) secretWrite(raw json.RawMessage) Result {
	var args SecretWriteArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid secret_write args: " + err.Error()}
	}
	st, err := a.ensureSecretStore()
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	ttl := time.Duration(args.TTLSec) * time.Second
	if len(args.Values) > 0 {
		files, exp, err := st.WriteFiles(args.SecretID, args.Values, ttl)
		if err != nil {
			return Result{OK: false, Error: err.Error()}
		}
		rawOut, _ := json.Marshal(SecretWriteResult{
			Files:     files,
			ExpiresAt: exp.Format(time.RFC3339),
		})
		return Result{OK: true, Output: string(rawOut)}
	}
	path, exp, err := st.WriteFile(args.SecretID, args.Value, ttl)
	if err != nil {
		return Result{OK: false, Error: err.Error()}
	}
	rawOut, _ := json.Marshal(SecretWriteResult{
		File:      path,
		ExpiresAt: exp.Format(time.RFC3339),
	})
	return Result{OK: true, Output: string(rawOut)}
}

func (a *Agent) secretRevoke(raw json.RawMessage) Result {
	var args SecretRevokeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{OK: false, Error: "invalid secret_revoke args: " + err.Error()}
	}
	a.secretsMu.Lock()
	st := a.secrets
	a.secretsMu.Unlock()
	removed := 0
	if st != nil {
		removed = st.Revoke(args.SecretID)
	}
	rawOut, _ := json.Marshal(map[string]any{"removed": removed})
	return Result{OK: true, Output: string(rawOut)}
}
