package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

const ScopedTokenPrefix = "pbl_s_"
const defaultScopedTokenTTL = 24 * time.Hour

type ScopedTokenClaims struct {
	BotID, TaskID, TaskKind, DeviceID, Role            string
	CanApprove, CanManageBots, DynamicApprove, IsChief bool
	AllowedProjects                                    []string
	ExpiresAt                                          time.Time
}

func (h *Hub) botAllowedProjects(botID string) []string {
	if h == nil || botID == "" {
		return nil
	}
	h.lanesMu.RLock()
	var raw []string
	if lane, ok := h.lanes[botID]; ok {
		raw = config.CloneAllowedProjects(lane.bot.AllowedProjects)
	} else if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if b.ID == botID {
				raw = config.CloneAllowedProjects(b.AllowedProjects)
				break
			}
		}
	}
	h.lanesMu.RUnlock()
	if len(raw) == 0 {
		return nil
	}
	if norm, err := config.NormalizeAllowedProjects(raw); err == nil {
		return norm
	}
	return raw
}
func hashScopedToken(token string) [32]byte {
	var buf [128]byte
	if len(token) <= len(buf) {
		n := copy(buf[:], token)
		return sha256.Sum256(buf[:n])
	}
	return sha256.Sum256([]byte(token))
}
func HashScopedTokenHex(token string) string {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return ""
	}
	sum := hashScopedToken(tok)
	return hex.EncodeToString(sum[:])
}
func (h *Hub) normalizeScopedClaims(claims ScopedTokenClaims, now time.Time) ScopedTokenClaims {
	claims.BotID = strings.TrimSpace(claims.BotID)
	claims.TaskID = strings.TrimSpace(claims.TaskID)
	claims.TaskKind = strings.ToLower(strings.TrimSpace(claims.TaskKind))
	claims.DeviceID = strings.TrimSpace(claims.DeviceID)
	if claims.Role = strings.TrimSpace(claims.Role); strings.EqualFold(claims.Role, "computer_use") || strings.EqualFold(claims.Role, "watch_probe") {
		claims.CanApprove, claims.CanManageBots, claims.DynamicApprove, claims.IsChief = false, false, false, false
	}
	if claims.TaskID != "" {
		claims.CanManageBots, claims.IsChief = false, false
	}
	if len(claims.AllowedProjects) > 0 {
		if norm, err := config.NormalizeAllowedProjects(claims.AllowedProjects); err == nil {
			claims.AllowedProjects = norm
		} else {
			claims.AllowedProjects = config.CloneAllowedProjects(claims.AllowedProjects)
		}
	}
	if len(claims.AllowedProjects) == 0 && claims.BotID != "" {
		claims.AllowedProjects = h.botAllowedProjects(claims.BotID)
	}
	if claims.ExpiresAt.IsZero() {
		claims.ExpiresAt = now.Add(defaultScopedTokenTTL)
	}
	return claims
}
func (h *Hub) RestoreScopedTokenHash(hashHex string, claims ScopedTokenClaims) func() {
	if h == nil {
		return func() {}
	}
	raw, err := hex.DecodeString(strings.TrimSpace(hashHex))
	if err != nil || len(raw) != sha256.Size {
		return func() {}
	}
	var key [32]byte
	copy(key[:], raw)
	claims = h.normalizeScopedClaims(claims, time.Now())
	h.scopedTokensMu.Lock()
	if h.scopedTokens == nil {
		h.scopedTokens = make(map[[32]byte]ScopedTokenClaims)
	}
	h.scopedTokens[key] = claims
	h.scopedTokensMu.Unlock()
	return func() {
		h.scopedTokensMu.Lock()
		delete(h.scopedTokens, key)
		h.scopedTokensMu.Unlock()
	}
}
func generateScopedToken() string {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	var dst [len(ScopedTokenPrefix) + 64]byte
	copy(dst[:], ScopedTokenPrefix)
	hex.Encode(dst[len(ScopedTokenPrefix):], raw[:])
	return string(dst[:])
}
func (h *Hub) IssueScopedToken(claims ScopedTokenClaims) string {
	if h == nil {
		return ""
	}
	now := time.Now()
	claims = h.normalizeScopedClaims(claims, now)
	tok := generateScopedToken()
	key := hashScopedToken(tok)
	h.scopedTokensMu.Lock()
	if h.scopedTokens == nil {
		h.scopedTokens = make(map[[32]byte]ScopedTokenClaims)
	}
	h.scopedTokenSweep++
	if h.scopedTokenSweep&63 == 0 {
		for k, c := range h.scopedTokens {
			if !c.ExpiresAt.IsZero() && now.After(c.ExpiresAt) {
				delete(h.scopedTokens, k)
			}
		}
	}
	h.scopedTokens[key] = claims
	h.scopedTokensMu.Unlock()
	return tok
}
func (h *Hub) loadPersistedBotTokens() {
	if h == nil || h.store == nil {
		return
	}
	recs, err := h.store.ListBotScopedTokens()
	if err != nil || len(recs) == 0 {
		return
	}
	configured := make(map[string]bool)
	if h.cfg != nil {
		for _, b := range h.cfg.Bots {
			if id := strings.TrimSpace(b.ID); id != "" {
				configured[id] = true
			}
		}
	}
	var orphans []string
	h.scopedTokensMu.Lock()
	if h.botScopedTokens == nil {
		h.botScopedTokens = make(map[string]string)
	}
	if h.scopedTokens == nil {
		h.scopedTokens = make(map[[32]byte]ScopedTokenClaims)
	}
	for _, rec := range recs {
		botID := strings.TrimSpace(rec.BotID)
		tok := strings.TrimSpace(rec.Token)
		if botID == "" || !configured[botID] {
			if botID != "" {
				orphans = append(orphans, botID)
			}
			continue
		}
		if tok == "" {
			continue
		}
		h.botScopedTokens[botID] = tok
		h.scopedTokens[hashScopedToken(tok)] = ScopedTokenClaims{BotID: botID, DynamicApprove: true}
	}
	h.scopedTokensMu.Unlock()
	for _, botID := range orphans {
		_ = h.store.DeleteBotScopedToken(botID)
	}
}
func (h *Hub) GetOrIssueBotToken(botID string) string {
	if botID = strings.TrimSpace(botID); h == nil || botID == "" {
		return ""
	}
	h.scopedTokensMu.RLock()
	if existing := h.botScopedTokens[botID]; existing != "" {
		if claims, ok := h.scopedTokens[hashScopedToken(existing)]; ok && (claims.ExpiresAt.IsZero() || time.Now().Before(claims.ExpiresAt)) {
			h.scopedTokensMu.RUnlock()
			return existing
		}
	}
	h.scopedTokensMu.RUnlock()
	var persistedTok string
	if h.store != nil {
		if rec, ok, err := h.store.GetBotScopedToken(botID); err == nil && ok {
			persistedTok = strings.TrimSpace(rec.Token)
		}
	}
	h.scopedTokensMu.Lock()
	if h.botScopedTokens == nil {
		h.botScopedTokens = make(map[string]string)
	}
	if existing := h.botScopedTokens[botID]; existing != "" {
		if claims, ok := h.scopedTokens[hashScopedToken(existing)]; ok && (claims.ExpiresAt.IsZero() || time.Now().Before(claims.ExpiresAt)) {
			h.scopedTokensMu.Unlock()
			return existing
		}
	}
	tok := persistedTok
	generated := false
	if tok == "" {
		tok = generateScopedToken()
		generated = true
	}
	key := hashScopedToken(tok)
	if h.scopedTokens == nil {
		h.scopedTokens = make(map[[32]byte]ScopedTokenClaims)
	}
	h.scopedTokens[key], h.botScopedTokens[botID] = ScopedTokenClaims{BotID: botID, DynamicApprove: true}, tok
	h.scopedTokensMu.Unlock()
	if generated && h.store != nil {
		_ = h.store.UpsertBotScopedToken(state.BotScopedTokenRecord{
			BotID:     botID,
			Token:     tok,
			TokenHash: HashScopedTokenHex(tok),
		})
	}
	return tok
}
func (h *Hub) RotateBotToken(botID string) string {
	if botID = strings.TrimSpace(botID); h == nil || botID == "" {
		return ""
	}
	tok := generateScopedToken()
	key := hashScopedToken(tok)
	h.scopedTokensMu.Lock()
	if h.botScopedTokens == nil {
		h.botScopedTokens = make(map[string]string)
	}
	if h.scopedTokens == nil {
		h.scopedTokens = make(map[[32]byte]ScopedTokenClaims)
	}
	if prev := h.botScopedTokens[botID]; prev != "" {
		delete(h.scopedTokens, hashScopedToken(prev))
	}
	h.scopedTokens[key], h.botScopedTokens[botID] = ScopedTokenClaims{BotID: botID, DynamicApprove: true}, tok
	h.scopedTokensMu.Unlock()
	if h.store != nil {
		_ = h.store.UpsertBotScopedToken(state.BotScopedTokenRecord{
			BotID:     botID,
			Token:     tok,
			TokenHash: HashScopedTokenHex(tok),
		})
	}
	return tok
}
func (h *Hub) RevokeScopedToken(token string) {
	tok := strings.TrimSpace(token)
	if h == nil || tok == "" {
		return
	}
	key := hashScopedToken(tok)
	h.scopedTokensMu.Lock()
	delete(h.scopedTokens, key)
	h.scopedTokensMu.Unlock()
}
func (h *Hub) RevokeBotToken(botID string) {
	if botID = strings.TrimSpace(botID); h == nil || botID == "" {
		return
	}
	h.scopedTokensMu.Lock()
	if tok := h.botScopedTokens[botID]; tok != "" {
		delete(h.scopedTokens, hashScopedToken(tok))
		delete(h.botScopedTokens, botID)
	}
	h.scopedTokensMu.Unlock()
	if h.store != nil {
		_ = h.store.DeleteBotScopedToken(botID)
	}
}
func (h *Hub) LookupScopedToken(token string) (ScopedTokenClaims, bool) {
	if h == nil {
		return ScopedTokenClaims{}, false
	}
	tok := strings.TrimSpace(token)
	if !strings.HasPrefix(tok, ScopedTokenPrefix) {
		return ScopedTokenClaims{}, false
	}
	key, now := hashScopedToken(tok), time.Now()
	h.scopedTokensMu.RLock()
	claims, ok := h.scopedTokens[key]
	h.scopedTokensMu.RUnlock()
	if !ok {
		return ScopedTokenClaims{}, false
	}
	if !claims.ExpiresAt.IsZero() && now.After(claims.ExpiresAt) {
		h.scopedTokensMu.Lock()
		if cur, still := h.scopedTokens[key]; still && !cur.ExpiresAt.IsZero() && now.After(cur.ExpiresAt) {
			delete(h.scopedTokens, key)
		}
		h.scopedTokensMu.Unlock()
		return ScopedTokenClaims{}, false
	}
	if len(claims.AllowedProjects) > 0 {
		claims.AllowedProjects = config.CloneAllowedProjects(claims.AllowedProjects)
	}
	isRestrictedRole := strings.EqualFold(claims.Role, "computer_use") || strings.EqualFold(claims.Role, "watch_probe")
	if isRestrictedRole {
		claims.CanApprove, claims.CanManageBots, claims.IsChief = false, false, false
	} else if claims.TaskID != "" {
		claims.CanManageBots, claims.IsChief = false, false
	} else if claims.DynamicApprove && claims.BotID != "" {
		isPrimary := h.IsPrimaryBot(claims.BotID)
		claims.IsChief = isPrimary
		claims.CanApprove = h.canCoordinatorApprove(claims.BotID)
		if isPrimary {
			claims.CanManageBots = true
			claims.AllowedProjects = nil
		} else {
			claims.CanManageBots = false
			claims.AllowedProjects = h.botAllowedProjects(claims.BotID)
		}
	} else if claims.IsChief {
		if claims.BotID != "" {
			claims.CanApprove = h.canCoordinatorApprove(claims.BotID)
		} else {
			claims.CanApprove = false
		}
		claims.CanManageBots = true
		claims.AllowedProjects = nil
	}
	return claims, true
}
