package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/push"
	"bot-hub/internal/vault"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"strings"
)

const (
	// VaultTagAPNsCredentials tags the encrypted Vault record holding
	// cluster-shared APNs push credentials. Strictly synchronized ONLY between
	// always-on primary hosts and never exposed to portable laptops, bots, or
	// external agents.
	VaultTagAPNsCredentials = "pebble:apns_credentials"
	// VaultAPNsCredentialsItemID is the canonical deterministic Vault record ID
	// so all always-on primary hosts converge on a single encrypted APNs record.
	VaultAPNsCredentialsItemID = "sys_apns_push_credentials_v1"
)

func hasAPNsVaultTag(tags []string) bool {
	for _, tg := range tags {
		if strings.EqualFold(strings.TrimSpace(tg), VaultTagAPNsCredentials) {
			return true
		}
	}
	return false
}

// IsAPNsVaultRecord reports whether rec holds system-managed APNs push credentials.
func IsAPNsVaultRecord(rec vault.StoredRecord) bool {
	if strings.EqualFold(strings.TrimSpace(rec.ID), VaultAPNsCredentialsItemID) {
		return true
	}
	return rec.Kind == vault.KindSystemKey && hasAPNsVaultTag(rec.Tags)
}

// IsAPNsVaultSummary reports whether summary describes the system-managed APNs
// push credentials record.
func IsAPNsVaultSummary(it vault.ItemSummary) bool {
	if strings.EqualFold(strings.TrimSpace(it.ID), VaultAPNsCredentialsItemID) {
		return true
	}
	return it.Kind == vault.KindSystemKey && hasAPNsVaultTag(it.Tags)
}

// FilterVaultSyncBundleForPeer strips APNs push credential records from a Vault
// sync bundle whenever the destination peer is NOT an authorized always-on
// primary host (preventing credential diffusion to portable laptops/clients).
func FilterVaultSyncBundleForPeer(bundle vault.SyncBundle, peerIsAlwaysOnPrimary bool) vault.SyncBundle {
	if peerIsAlwaysOnPrimary || len(bundle.Records) == 0 {
		return bundle
	}
	hasAPNs := false
	for i := range bundle.Records {
		if IsAPNsVaultRecord(bundle.Records[i]) {
			hasAPNs = true
			break
		}
	}
	if !hasAPNs {
		return bundle
	}
	filtered := make([]vault.StoredRecord, 0, len(bundle.Records)-1)
	for i := range bundle.Records {
		if IsAPNsVaultRecord(bundle.Records[i]) {
			continue
		}
		filtered = append(filtered, bundle.Records[i])
	}
	bundle.Records = filtered
	return bundle
}

func resolveLocalAPNsCredentials(apns config.APNsConfig) (pemStr, keyID, teamID, bundleID, defaultEnv string, ok bool) {
	keyID = strings.TrimSpace(apns.KeyID)
	teamID = strings.TrimSpace(apns.TeamID)
	bundleID = strings.TrimSpace(apns.BundleID)
	defaultEnv = strings.TrimSpace(apns.DefaultEnv)
	if keyID == "" || teamID == "" {
		return "", "", "", "", "", false
	}
	pemStr = strings.TrimSpace(apns.KeyPEM)
	if pemStr == "" && strings.TrimSpace(apns.KeyPath) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(apns.KeyPath))
		if err != nil {
			return "", "", "", "", "", false
		}
		pemStr = strings.TrimSpace(string(raw))
	}
	if pemStr == "" {
		return "", "", "", "", "", false
	}
	return pemStr, keyID, teamID, bundleID, defaultEnv, true
}

func apnsCredentialsFingerprint(pemStr, keyID, teamID, bundleID, defaultEnv string) string {
	sum := sha256.Sum256([]byte(pemStr + "\x00" + keyID + "\x00" + teamID + "\x00" + bundleID + "\x00" + defaultEnv))
	return hex.EncodeToString(sum[:])
}

// SyncAPNsCredentialsWithVault seeds local APNs credentials into the encrypted
// Vault (if configured locally on this always-on primary host) and hot-loads
// Vault-synced APNs credentials into the local push Manager so any surviving
// always-on primary host can directly send phone alerts and end Live Activities.
// Non-always-on hosts (e.g. portable laptops) are strictly ignored.
func (h *Hub) SyncAPNsCredentialsWithVault() error {
	if h == nil || !h.IsLocalAlwaysOnPrimary() {
		return nil
	}
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	if cfg == nil || !cfg.Push.IsEnabled() {
		return nil
	}
	svc, err := h.EnsureVault()
	if err != nil {
		return err
	}

	if pemStr, keyID, teamID, bundleID, defaultEnv, ok := resolveLocalAPNsCredentials(cfg.Push.APNs); ok {
		// Validate credentials before storing (never log PEM or key material).
		if _, vErr := push.NewAPNsSender(push.APNsSenderOptions{
			KeyPEM:        pemStr,
			KeyID:         keyID,
			TeamID:        teamID,
			DefaultBundle: bundleID,
			DefaultEnv:    defaultEnv,
		}); vErr == nil {
			localFP := apnsCredentialsFingerprint(pemStr, keyID, teamID, bundleID, defaultEnv)
			needsUpsert := true
			if existing, rErr := svc.RevealItem(VaultAPNsCredentialsItemID); rErr == nil {
				env := existing.Secret.Env
				existingFP := apnsCredentialsFingerprint(
					strings.TrimSpace(env["APNS_KEY_PEM"]),
					strings.TrimSpace(env["APNS_KEY_ID"]),
					strings.TrimSpace(env["APNS_TEAM_ID"]),
					strings.TrimSpace(env["APNS_BUNDLE_ID"]),
					strings.TrimSpace(env["APNS_DEFAULT_ENV"]),
				)
				if existingFP == localFP {
					needsUpsert = false
				}
			}
			if needsUpsert {
				env := map[string]string{
					"APNS_KEY_PEM":     pemStr,
					"APNS_KEY_ID":      keyID,
					"APNS_TEAM_ID":     teamID,
					"APNS_BUNDLE_ID":   bundleID,
					"APNS_DEFAULT_ENV": defaultEnv,
				}
				autoApprove := false
				if _, uErr := svc.UpsertItem(vault.UpsertInput{
					ID:          VaultAPNsCredentialsItemID,
					Kind:        vault.KindSystemKey,
					Subkind:     vault.SubkindAPIEnv,
					Title:       "Pebble APNs Push Credentials",
					AutoApprove: &autoApprove,
					Tags:        []string{vault.TagSystemManaged, VaultTagAPNsCredentials},
					Env:         env,
				}); uErr != nil {
					return uErr
				}
				h.notifyLocalVaultSync()
				log.Printf("[push] synced APNs push credentials into encrypted vault for always-on primary hosts")
			}
		}
	}

	h.ReloadAPNsSenderFromVault()
	return nil
}

// ReloadAPNsSenderFromVault loads encrypted APNs credentials from Vault on an
// always-on primary host and hot-activates them on the local push.Manager.
// Returns true if a direct APNs sender was loaded or updated.
func (h *Hub) ReloadAPNsSenderFromVault() bool {
	if h == nil || h.push == nil || !h.IsLocalAlwaysOnPrimary() {
		return false
	}
	h.lanesMu.RLock()
	cfg := h.cfg
	h.lanesMu.RUnlock()
	if cfg != nil && !cfg.Push.IsEnabled() {
		return false
	}
	svc, err := h.EnsureVault()
	if err != nil {
		return false
	}
	rev, err := svc.RevealItem(VaultAPNsCredentialsItemID)
	if err != nil {
		if !errors.Is(err, vault.ErrItemNotFound) {
			log.Printf("[push] vault APNs credential lookup skipped: unavailable")
		}
		return false
	}
	env := rev.Secret.Env
	pemStr := strings.TrimSpace(env["APNS_KEY_PEM"])
	keyID := strings.TrimSpace(env["APNS_KEY_ID"])
	teamID := strings.TrimSpace(env["APNS_TEAM_ID"])
	bundleID := strings.TrimSpace(env["APNS_BUNDLE_ID"])
	defaultEnv := strings.TrimSpace(env["APNS_DEFAULT_ENV"])
	if pemStr == "" || keyID == "" || teamID == "" {
		return false
	}
	fp := apnsCredentialsFingerprint(pemStr, keyID, teamID, bundleID, defaultEnv)
	h.apnsVaultMu.Lock()
	if h.apnsVaultActiveFP == fp && h.push.IsConfigured() {
		h.apnsVaultMu.Unlock()
		return false
	}
	h.apnsVaultMu.Unlock()

	sender, err := push.NewAPNsSender(push.APNsSenderOptions{
		KeyPEM:        pemStr,
		KeyID:         keyID,
		TeamID:        teamID,
		DefaultBundle: bundleID,
		DefaultEnv:    defaultEnv,
	})
	if err != nil {
		log.Printf("[push] vault APNs credential validation failed")
		h.push.RecordInitError("apns", errors.New("APNs key from vault is invalid or malformed"))
		return false
	}
	h.push.SetSender(sender)
	h.apnsVaultMu.Lock()
	h.apnsVaultActiveFP = fp
	h.apnsVaultMu.Unlock()
	log.Printf("[push] activated direct APNs sender from encrypted vault")
	return true
}
