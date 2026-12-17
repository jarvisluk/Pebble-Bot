package vault

import (
	"bot-hub/internal/mesh"
	"bytes"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"sort"
	"strings"
	"time"
)

const argonTime, argonMemory uint32 = 3, 64 * 1024
const argonThreads uint8 = 4
const argonKeyLen uint32 = 32
const archiveSignDomain = "pebble-vault-archive-v1"

var (
	dotEnvUnescapeReplacer = strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\"`, `"`, `\\`, `\`)
	dotEnvEscapeReplacer   = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
)

type ArchiveEntry struct {
	ID                     string        `json:"id,omitempty"`
	Kind                   string        `json:"kind"`
	Subkind                string        `json:"subkind,omitempty"`
	Title                  string        `json:"title"`
	URL                    string        `json:"url,omitempty"`
	Hosts                  []string      `json:"hosts,omitempty"`
	Username               string        `json:"username,omitempty"`
	SSHPublicKey           string        `json:"sshPublicKey,omitempty"`
	SSHFingerprint         string        `json:"sshFingerprint,omitempty"`
	SSHAlgorithm           string        `json:"sshAlgorithm,omitempty"`
	SSHHost                string        `json:"sshHost,omitempty"`
	SSHPort                int           `json:"sshPort,omitempty"`
	TargetNodeID           string        `json:"targetNodeId,omitempty"`
	Tags                   []string      `json:"tags,omitempty"`
	AutoApprove            bool          `json:"autoApprove"`
	AllowedBots            []string      `json:"allowedBots,omitempty"`
	PasskeyRPID            string        `json:"passkeyRpId,omitempty"`
	PasskeyRPName          string        `json:"passkeyRpName,omitempty"`
	PasskeyCredentialID    string        `json:"passkeyCredentialId,omitempty"`
	PasskeyUserHandle      string        `json:"passkeyUserHandle,omitempty"`
	PasskeyUserDisplayName string        `json:"passkeyUserDisplayName,omitempty"`
	PasskeyAlgorithm       int           `json:"passkeyAlgorithm,omitempty"`
	PasskeySignCount       uint32        `json:"passkeySignCount,omitempty"`
	PasskeyTransports      []string      `json:"passkeyTransports,omitempty"`
	PasskeyBackupEligible  bool          `json:"passkeyBackupEligible,omitempty"`
	PasskeyBackupState     bool          `json:"passkeyBackupState,omitempty"`
	OTPType                string        `json:"otpType,omitempty"`
	OTPCounter             uint64        `json:"otpCounter,omitempty"`
	HasRecoveryCodes       bool          `json:"hasRecoveryCodes,omitempty"`
	ExternalSource         string        `json:"externalSource,omitempty"`
	Secret                 SecretPayload `json:"secret"`
	CreatedAt              string        `json:"createdAt,omitempty"`
	UpdatedAt              string        `json:"updatedAt,omitempty"`
}
type ArchivePayload struct {
	ExportedAt string         `json:"exportedAt"`
	Items      []ArchiveEntry `json:"items"`
}
type ArgonParams struct {
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory"`
	Threads uint8  `json:"threads"`
	SaltHex string `json:"saltHex"`
}
type ArchiveFile struct {
	Magic         string                `json:"magic"`
	Version       int                   `json:"version"`
	Suite         string                `json:"suite"`
	Mode          string                `json:"mode"`
	ExportedAt    string                `json:"exportedAt"`
	Argon         *ArgonParams          `json:"argon,omitempty"`
	NonceHex      string                `json:"nonceHex,omitempty"`
	CipherB64     string                `json:"cipherB64,omitempty"`
	KEMEnvelope   *HybridEnvelope       `json:"kemEnvelope,omitempty"`
	Plain         *ArchivePayload       `json:"plain,omitempty"`
	PayloadSHA512 string                `json:"payloadSha512"`
	OriginPeerID  string                `json:"originPeerId,omitempty"`
	Signature     *mesh.HybridSignature `json:"signature,omitempty"`
}
type ExportRequest struct {
	Format     string   `json:"format"`
	Mode       string   `json:"mode,omitempty"`
	Passphrase string   `json:"passphrase,omitempty"`
	ItemIDs    []string `json:"itemIds,omitempty"`
}
type ExportResult struct {
	Filename string `json:"filename"`
	MimeType string `json:"mimeType"`
	Format   string `json:"format"`
	Mode     string `json:"mode,omitempty"`
	Count    int    `json:"count"`
	Content  string `json:"content"`
}
type ImportRequest struct {
	Format        string   `json:"format,omitempty"`
	Source        string   `json:"source,omitempty"`
	Content       string   `json:"content"`
	Filename      string   `json:"filename,omitempty"`
	Passphrase    string   `json:"passphrase,omitempty"`
	KeyPassphrase string   `json:"keyPassphrase,omitempty"`
	Title         string   `json:"title,omitempty"`
	TargetNodeID  string   `json:"targetNodeId,omitempty"`
	DotEnvMode    string   `json:"dotEnvMode,omitempty"`
	SelectedKeys  []string `json:"selectedKeys,omitempty"`
	OnConflict    string   `json:"onConflict,omitempty"`
	AutoApprove   *bool    `json:"autoApprove,omitempty"`
	DryRun        bool     `json:"dryRun,omitempty"`
}
type ImportPreviewItem struct {
	Title          string   `json:"title"`
	Kind           string   `json:"kind"`
	Subkind        string   `json:"subkind,omitempty"`
	Subtitle       string   `json:"subtitle,omitempty"`
	EnvKeys        []string `json:"envKeys,omitempty"`
	Conflict       bool     `json:"conflict"`
	ExistingID     string   `json:"existingId,omitempty"`
	MatchStatus    string   `json:"matchStatus,omitempty"`
	ConflictReason string   `json:"conflictReason,omitempty"`
	MergedFields   []string `json:"mergedFields,omitempty"`
}
type ImportResult struct {
	DetectedFormat string              `json:"detectedFormat"`
	DryRun         bool                `json:"dryRun"`
	Total          int                 `json:"total"`
	Added          int                 `json:"added"`
	Updated        int                 `json:"updated"`
	Skipped        int                 `json:"skipped"`
	Conflicts      int                 `json:"conflicts"`
	Identical      int                 `json:"identical"`
	Enriched       int                 `json:"enriched"`
	AvailableKeys  []string            `json:"availableKeys,omitempty"`
	Preview        []ImportPreviewItem `json:"preview"`
}

func BuildArchive(entries []ArchiveEntry, mode, passphrase string, kr *Keyring, signer *mesh.Identity) ([]byte, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	payload := ArchivePayload{ExportedAt: nowStr, Items: entries}
	plainBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha512.Sum512(plainBytes)
	af := ArchiveFile{Magic: ArchiveMagicV1, Version: 1, Suite: PQCSuiteV1, ExportedAt: nowStr, PayloadSHA512: hex.EncodeToString(sum[:])}
	if mode = strings.ToLower(strings.TrimSpace(mode)); mode == "" {
		if strings.TrimSpace(passphrase) != "" {
			mode = ExportModePassphrase
		} else if kr != nil {
			mode = ExportModeClusterKEM
		} else {
			mode = ExportModePlain
		}
	}
	af.Mode = mode
	switch mode {
	case ExportModeClusterKEM:
		if kr == nil {
			return nil, errors.New("keyring unavailable for cluster_kem export")
		}
		env, kErr := EncapsulateHybrid(kr.KEMPublic(), "archive:"+af.PayloadSHA512, plainBytes)
		if kErr != nil {
			return nil, kErr
		}
		af.KEMEnvelope = env
	case ExportModePassphrase:
		pass := strings.TrimSpace(passphrase)
		if pass == "" {
			return nil, ErrPassphraseNeeded
		}
		var salt [16]byte
		if _, err := rand.Read(salt[:]); err != nil {
			return nil, err
		}
		var nonce [chacha20poly1305.NonceSizeX]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, err
		}
		key := argon2.IDKey([]byte(pass), salt[:], argonTime, argonMemory, argonThreads, argonKeyLen)
		aead, aErr := chacha20poly1305.NewX(key)
		if aErr != nil {
			return nil, aErr
		}
		aad := []byte(ArchiveMagicV1 + "|" + PQCSuiteV1 + "|" + af.PayloadSHA512)
		sealed := aead.Seal(nil, nonce[:], plainBytes, aad)
		af.Argon = &ArgonParams{Time: argonTime, Memory: argonMemory, Threads: argonThreads, SaltHex: hex.EncodeToString(salt[:])}
		af.NonceHex = hex.EncodeToString(nonce[:])
		af.CipherB64 = base64.StdEncoding.EncodeToString(sealed)
	case ExportModePlain:
		af.Plain = &payload
	default:
		return nil, fmt.Errorf("unsupported export mode %q", mode)
	}
	if signer != nil && !signer.PeerID.IsZero() && signer.PQPrivateKey != nil {
		af.OriginPeerID = signer.PeerID.String()
		if sig, sErr := signer.SignHybrid(archiveSignDomain, archiveTranscript(af)); sErr == nil {
			af.Signature = &sig
		}
	}
	out, err := json.MarshalIndent(af, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
func OpenArchive(raw []byte, passphrase string, kr *Keyring) (ArchivePayload, error) {
	var af ArchiveFile
	if err := json.Unmarshal(raw, &af); err != nil {
		return ArchivePayload{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	if af.Magic != ArchiveMagicV1 {
		return ArchivePayload{}, ErrInvalidArchive
	}
	var plainBytes []byte
	var err error
	switch af.Mode {
	case ExportModeClusterKEM:
		if kr == nil || af.KEMEnvelope == nil {
			return ArchivePayload{}, ErrClusterKeyNeeded
		}
		if plainBytes, err = DecapsulateHybrid(kr.KEMPrivate(), af.KEMEnvelope, "archive:"+af.PayloadSHA512); err != nil {
			return ArchivePayload{}, err
		}
	case ExportModePassphrase:
		if af.Argon == nil {
			return ArchivePayload{}, ErrInvalidArchive
		}
		pass := strings.TrimSpace(passphrase)
		if pass == "" {
			return ArchivePayload{}, ErrPassphraseNeeded
		}
		salt, sErr := hex.DecodeString(af.Argon.SaltHex)
		if sErr != nil || len(salt) < 8 {
			return ArchivePayload{}, ErrInvalidArchive
		}
		nonce, nErr := hex.DecodeString(af.NonceHex)
		if nErr != nil || len(nonce) != chacha20poly1305.NonceSizeX {
			return ArchivePayload{}, ErrInvalidArchive
		}
		sealed, cErr := base64.StdEncoding.DecodeString(af.CipherB64)
		if cErr != nil {
			return ArchivePayload{}, ErrInvalidArchive
		}
		t := af.Argon.Time
		zzSet(t == 0 || t > 16, &t, argonTime)
		mem := af.Argon.Memory
		zzSet(mem == 0 || mem > 512*1024, &mem, argonMemory)
		th := af.Argon.Threads
		zzSet(th == 0, &th, argonThreads)
		key := argon2.IDKey([]byte(pass), salt, t, mem, th, argonKeyLen)
		aead, aErr := chacha20poly1305.NewX(key)
		if aErr != nil {
			return ArchivePayload{}, aErr
		}
		aad := []byte(ArchiveMagicV1 + "|" + af.Suite + "|" + af.PayloadSHA512)
		if plainBytes, err = aead.Open(nil, nonce, sealed, aad); err != nil {
			return ArchivePayload{}, errors.New("incorrect archive passphrase or corrupted ciphertext")
		}
	case ExportModePlain:
		if af.Plain == nil {
			return ArchivePayload{}, ErrInvalidArchive
		}
		if strings.TrimSpace(af.PayloadSHA512) == "" {
			return ArchivePayload{}, fmt.Errorf("%w: plain archive missing payloadSha512", ErrInvalidArchive)
		}
		if plainBytes, err = json.Marshal(*af.Plain); err != nil {
			return ArchivePayload{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
	default:
		return ArchivePayload{}, fmt.Errorf("%w: unsupported mode %q", ErrInvalidArchive, af.Mode)
	}
	if af.PayloadSHA512 != "" {
		matched := sha512MatchesHex(plainBytes, af.PayloadSHA512)
		if !matched && af.Mode == ExportModePlain && af.Plain != nil {
			if unescapedBytes, uErr := marshalJSONNoEscapeHTML(*af.Plain); uErr == nil {
				matched = sha512MatchesHex(unescapedBytes, af.PayloadSHA512)
			}
		}
		if !matched {
			return ArchivePayload{}, fmt.Errorf("%w: SHA-512 integrity check failed", ErrInvalidArchive)
		}
	}
	var payload ArchivePayload
	if err := json.Unmarshal(plainBytes, &payload); err != nil {
		return ArchivePayload{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	return payload, nil
}
func archiveTranscript(af ArchiveFile) []byte {
	return []byte(af.Magic + "|" + af.Suite + "|" + af.Mode + "|" + af.ExportedAt + "|" + af.PayloadSHA512)
}

func marshalJSONNoEscapeHTML(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func sha512MatchesHex(data []byte, expectedHex string) bool {
	expected, err := hex.DecodeString(strings.TrimSpace(expectedHex))
	if err != nil || len(expected) != sha512.Size {
		return false
	}
	sum := sha512.Sum512(data)
	return subtle.ConstantTimeCompare(sum[:], expected) == 1
}
func DetectImportFormat(content, filename string) string {
	trimmed, lowerName := strings.TrimSpace(content), strings.ToLower(strings.TrimSpace(filename))
	if strings.HasSuffix(lowerName, ".pebble-vault") || (strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, ArchiveMagicV1)) {
		return ImportFormatVault
	}
	if strings.HasSuffix(lowerName, ".cxf") || strings.HasSuffix(lowerName, ".cxf.json") || isCXFJSON(trimmed) {
		return ImportFormatCXF
	}
	if strings.Contains(trimmed, "-----BEGIN ") && strings.Contains(trimmed, "PRIVATE KEY-----") {
		return ImportFormatSSHKey
	}
	if strings.HasSuffix(lowerName, ".csv") {
		return ImportFormatCSV
	}
	if strings.HasSuffix(lowerName, ".env") || strings.HasPrefix(filepath_Base(lowerName), ".env") {
		return ImportFormatDotEnv
	}
	firstLine := trimmed
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = strings.TrimSpace(firstLine[:idx])
	}
	if flLower := strings.ToLower(firstLine); strings.Contains(flLower, ",") && (strings.Contains(flLower, "password") || strings.Contains(flLower, "login_password") || strings.Contains(flLower, "username") || strings.Contains(flLower, "url")) {
		return ImportFormatCSV
	}
	if pairs := ParseDotEnv(trimmed); len(pairs) > 0 {
		return ImportFormatDotEnv
	}
	return ImportFormatCSV
}

func filepath_Base(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

type EnvPair struct {
	Key, Value string
}

func ParseDotEnv(raw string) []EnvPair {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []EnvPair
	seen := make(map[string]int)
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		zzSet(strings.HasPrefix(s, "export "), &s, strings.TrimSpace(strings.TrimPrefix(s, "export ")))
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(s[:eq])
		if !isValidEnvKey(key) {
			continue
		}
		val := strings.TrimSpace(s[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			q := val[0]
			if val = val[1 : len(val)-1]; q == '"' {
				val = dotEnvUnescapeReplacer.Replace(val)
			}
		} else if hashIdx := strings.Index(val, " #"); hashIdx >= 0 {
			val = strings.TrimSpace(val[:hashIdx])
		}
		if idx, exists := seen[key]; exists {
			out[idx].Value = val
		} else {
			seen[key], out = len(out), append(out, EnvPair{Key: key, Value: val})
		}
	}
	return out
}
func FormatDotEnv(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if v := env[k]; strings.ContainsAny(v, " \t\n\r\"'#") {
			escaped := dotEnvEscapeReplacer.Replace(v)
			b.WriteString(k + `="` + escaped + "\"\n")
		} else {
			b.WriteString(k + "=" + v + "\n")
		}
	}
	return b.String()
}
func isValidEnvKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		isAlpha, isDigit := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_', c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}
func ParseLoginCSV(raw string) ([]ArchiveEntry, error) {
	items, _, err := ParseLoginCSVWithSource(raw, "", "")
	return items, err
}
func ExportLoginCSV(entries []ArchiveEntry) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"name", "url", "username", "password", "totp", "note"}); err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Kind != KindWebsiteLogin {
			continue
		}
		u := e.URL
		if u == "" && len(e.Hosts) > 0 {
			u = "https://" + e.Hosts[0]
		}
		if err := w.Write([]string{e.Title, u, e.Username, e.Secret.Password, e.Secret.TOTPSecret, e.Secret.Note}); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return buf.String(), nil
}
