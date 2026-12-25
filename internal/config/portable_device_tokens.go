package config

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
)

// NormalizeDeviceTokenHash returns a canonical "sha256:<64-lower-hex>" digest
// for a DeviceTokenConfig, hashing Token if TokenHash is absent. Never returns
// plaintext token material.
func NormalizeDeviceTokenHash(dt DeviceTokenConfig) string {
	if raw := strings.TrimSpace(dt.TokenHash); raw != "" {
		hexPart := strings.TrimPrefix(strings.ToLower(raw), "sha256:")
		if len(hexPart) == 64 {
			if _, err := hex.DecodeString(hexPart); err == nil {
				return "sha256:" + hexPart
			}
		}
	}
	if dt.Token != "" {
		sum := sha256.Sum256([]byte(dt.Token))
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	return ""
}

// ExportPortableDeviceTokens returns a deterministic, secret-free slice of
// DeviceTokenConfig entries suitable for authenticated peer-to-peer sync.
// Plaintext Token fields are always stripped; only canonical SHA-256 hashes,
// metadata, and Revoked tombstones are exported.
func ExportPortableDeviceTokens(in []DeviceTokenConfig) []DeviceTokenConfig {
	if len(in) == 0 {
		return nil
	}
	out := make([]DeviceTokenConfig, 0, len(in))
	seenID := make(map[string]struct{}, len(in))
	for _, dt := range in {
		id := strings.TrimSpace(dt.ID)
		hash := NormalizeDeviceTokenHash(dt)
		if id == "" || hash == "" {
			continue
		}
		if _, dup := seenID[id]; dup {
			continue
		}
		seenID[id] = struct{}{}
		var scopes []string
		if len(dt.Scopes) > 0 {
			scopes = make([]string, 0, len(dt.Scopes))
			for _, s := range dt.Scopes {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					scopes = append(scopes, trimmed)
				}
			}
		}
		out = append(out, DeviceTokenConfig{
			ID:         id,
			NodeID:     strings.TrimSpace(dt.NodeID),
			PeerID:     strings.TrimSpace(dt.PeerID),
			Name:       strings.TrimSpace(dt.Name),
			DeviceName: strings.TrimSpace(dt.DeviceName),
			Platform:   strings.TrimSpace(dt.Platform),
			TokenHash:  hash,
			Scopes:     scopes,
			CreatedAt:  strings.TrimSpace(dt.CreatedAt),
			Revoked:    dt.Revoked,
		})
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
}

// MergePortableDeviceTokens merges sanitized hashed device tokens from a peer
// into local DeviceTokens. Local plaintext tokens are preserved untouched, new
// peer-minted tokens are adopted in hash-only form, and Revoked tombstones
// propagate monotonically (once revoked on any peer, stays revoked).
func MergePortableDeviceTokens(local, remote []DeviceTokenConfig) ([]DeviceTokenConfig, bool) {
	if len(remote) == 0 {
		return local, false
	}
	merged := make([]DeviceTokenConfig, len(local))
	copy(merged, local)
	idxByID := make(map[string]int, len(merged))
	idxByHash := make(map[string]int, len(merged))
	for i, dt := range merged {
		if id := strings.TrimSpace(dt.ID); id != "" {
			idxByID[id] = i
		}
		if h := NormalizeDeviceTokenHash(dt); h != "" {
			idxByHash[h] = i
		}
	}

	changed := false
	for _, rdt := range remote {
		id := strings.TrimSpace(rdt.ID)
		hash := NormalizeDeviceTokenHash(rdt)
		if id == "" || hash == "" {
			continue
		}
		sanitized := DeviceTokenConfig{
			ID:         id,
			NodeID:     strings.TrimSpace(rdt.NodeID),
			PeerID:     strings.TrimSpace(rdt.PeerID),
			Name:       strings.TrimSpace(rdt.Name),
			DeviceName: strings.TrimSpace(rdt.DeviceName),
			Platform:   strings.TrimSpace(rdt.Platform),
			Token:      "",
			TokenHash:  hash,
			CreatedAt:  strings.TrimSpace(rdt.CreatedAt),
			Revoked:    rdt.Revoked,
		}
		if len(rdt.Scopes) > 0 {
			sanitized.Scopes = append([]string(nil), rdt.Scopes...)
		}

		idx, exists := idxByID[id]
		if !exists {
			idx, exists = idxByHash[hash]
		}
		if !exists {
			idx = len(merged)
			merged = append(merged, sanitized)
			idxByID[id] = idx
			idxByHash[hash] = idx
			changed = true
			continue
		}

		cur := merged[idx]
		if sanitized.Revoked && !cur.Revoked {
			cur.Revoked = true
			changed = true
		}
		if cur.Token == "" && strings.TrimSpace(cur.TokenHash) == "" {
			cur.TokenHash = sanitized.TokenHash
			changed = true
		}
		if strings.TrimSpace(cur.NodeID) == "" && sanitized.NodeID != "" {
			cur.NodeID = sanitized.NodeID
			changed = true
		}
		if strings.TrimSpace(cur.PeerID) == "" && sanitized.PeerID != "" {
			cur.PeerID = sanitized.PeerID
			changed = true
		}
		if strings.TrimSpace(cur.Name) == "" && sanitized.Name != "" {
			cur.Name = sanitized.Name
			changed = true
		}
		if strings.TrimSpace(cur.DeviceName) == "" && sanitized.DeviceName != "" {
			cur.DeviceName = sanitized.DeviceName
			changed = true
		}
		if strings.TrimSpace(cur.Platform) == "" && sanitized.Platform != "" {
			cur.Platform = sanitized.Platform
			changed = true
		}
		if strings.TrimSpace(cur.CreatedAt) == "" && sanitized.CreatedAt != "" {
			cur.CreatedAt = sanitized.CreatedAt
			changed = true
		}
		if len(cur.Scopes) == 0 && len(sanitized.Scopes) > 0 {
			cur.Scopes = append([]string(nil), sanitized.Scopes...)
			changed = true
		}
		merged[idx] = cur
	}
	if !changed {
		return local, false
	}
	return merged, true
}

// DeviceTokensEqual compares two DeviceTokenConfig slices for semantic equality.
func DeviceTokensEqual(a, b []DeviceTokenConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].NodeID != b[i].NodeID ||
			a[i].PeerID != b[i].PeerID ||
			a[i].Name != b[i].Name ||
			a[i].DeviceName != b[i].DeviceName ||
			a[i].Platform != b[i].Platform ||
			a[i].Token != b[i].Token ||
			a[i].TokenHash != b[i].TokenHash ||
			a[i].CreatedAt != b[i].CreatedAt ||
			a[i].Revoked != b[i].Revoked ||
			!slices.Equal(a[i].Scopes, b[i].Scopes) {
			return false
		}
	}
	return true
}
