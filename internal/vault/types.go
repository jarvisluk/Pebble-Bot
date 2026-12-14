package vault

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strings"
)

const (
	KindSystemKey    = "system_key"
	KindSSHKey       = "ssh_key"
	KindWebsiteLogin = "website_login"

	SubkindOSPassword = "os_password"
	SubkindAPIEnv     = "api_env"

	PQCSuiteV1     = "pqc-v1"
	ArchiveMagicV1 = "PEBBLE_VAULT_V1"

	ExportFormatVault  = "pebble_vault"
	ExportFormatCSV    = "csv"
	ExportFormatSSHPub = "ssh_pub"
	ExportFormatSSHKey = "ssh_key"
	ExportFormatDotEnv = "dotenv"

	ExportModeClusterKEM = "cluster_kem"
	ExportModePassphrase = "passphrase"
	ExportModePlain      = "plain"

	ImportFormatAuto   = "auto"
	ImportFormatVault  = "pebble_vault"
	ImportFormatCSV    = "csv"
	ImportFormatDotEnv = "dotenv"
	ImportFormatSSHKey = "ssh_key"

	ConflictSkip      = "skip"
	ConflictOverwrite = "overwrite"
	ConflictDuplicate = "duplicate"

	DotEnvModeGroup = "group"
	DotEnvModeSplit = "split"

	ExternalAgentTokenPrefix = "pbl_vag_"
)

var (
	ErrItemNotFound      = errors.New("vault item not found")
	ErrKeyNotFound       = errors.New("vault encryption key not found in keyring")
	ErrDecryptFailed     = errors.New("vault item decryption failed")
	ErrInvalidKind       = errors.New("invalid vault item kind")
	ErrInvalidInput      = errors.New("invalid vault item input")
	ErrPassphraseNeeded  = errors.New("passphrase is required to decrypt this archive")
	ErrClusterKeyNeeded  = errors.New("archive is locked to another cluster post-quantum key")
	ErrInvalidArchive    = errors.New("invalid or corrupted vault archive")
	ErrInvalidSignature  = errors.New("invalid post-quantum hybrid signature")
	ErrExternalDisabled  = errors.New("external agent vault access is disabled")
	ErrPermissionDenied  = errors.New("vault permission denied")
)

type SecretPayload struct {
	Password     string            `json:"password,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	PrivateKey   string            `json:"privateKey,omitempty"`
	Passphrase   string            `json:"passphrase,omitempty"`
	TOTPSecret   string            `json:"totpSecret,omitempty"`
	CustomFields map[string]string `json:"customFields,omitempty"`
	Note         string            `json:"note,omitempty"`
}

type ItemSummary struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Subkind        string   `json:"subkind,omitempty"`
	Title          string   `json:"title"`
	Subtitle       string   `json:"subtitle,omitempty"`
	URL            string   `json:"url,omitempty"`
	Hosts          []string `json:"hosts,omitempty"`
	Username       string   `json:"username,omitempty"`
	EnvKeys        []string `json:"envKeys,omitempty"`
	SSHPublicKey   string   `json:"sshPublicKey,omitempty"`
	SSHFingerprint string   `json:"sshFingerprint,omitempty"`
	SSHAlgorithm   string   `json:"sshAlgorithm,omitempty"`
	SSHHost        string   `json:"sshHost,omitempty"`
	SSHPort        int      `json:"sshPort,omitempty"`
	TargetNodeID   string   `json:"targetNodeId,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	AutoApprove    bool     `json:"autoApprove"`
	AllowedBots    []string `json:"allowedBots,omitempty"`
	HasTOTP        bool     `json:"hasTotp"`
	HasNote        bool     `json:"hasNote"`
	KeyID          string   `json:"keyId"`
	PQProtected    bool     `json:"pqProtected"`
	OriginHost     string   `json:"originHost,omitempty"`
	OriginPeerID   string   `json:"originPeerId,omitempty"`
	LastUsedAt     string   `json:"lastUsedAt,omitempty"`
	LastUsedBy     string   `json:"lastUsedBy,omitempty"`
	UsageCount     int      `json:"usageCount"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
}

type RevealedItem struct {
	Item             ItemSummary   `json:"item"`
	Secret           SecretPayload `json:"secret"`
	TOTPCode         string        `json:"totpCode,omitempty"`
	TOTPRemainingSec int           `json:"totpRemainingSec,omitempty"`
}

type StoredRecord struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Subkind        string   `json:"subkind,omitempty"`
	Title          string   `json:"title"`
	Subtitle       string   `json:"subtitle,omitempty"`
	URL            string   `json:"url,omitempty"`
	Hosts          []string `json:"hosts,omitempty"`
	Username       string   `json:"username,omitempty"`
	EnvKeys        []string `json:"envKeys,omitempty"`
	SSHPublicKey   string   `json:"sshPublicKey,omitempty"`
	SSHFingerprint string   `json:"sshFingerprint,omitempty"`
	SSHAlgorithm   string   `json:"sshAlgorithm,omitempty"`
	SSHHost        string   `json:"sshHost,omitempty"`
	SSHPort        int      `json:"sshPort,omitempty"`
	TargetNodeID   string   `json:"targetNodeId,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	AutoApprove    bool     `json:"autoApprove"`
	AllowedBots    []string `json:"allowedBots,omitempty"`
	HasTOTP        bool     `json:"hasTotp"`
	HasNote        bool     `json:"hasNote"`
	KeyID          string   `json:"keyId"`
	SaltHex        string   `json:"saltHex"`
	NonceHex       string   `json:"nonceHex"`
	CiphertextB64  string   `json:"ciphertextB64"`
	OriginHost     string   `json:"originHost,omitempty"`
	OriginPeerID   string   `json:"originPeerId,omitempty"`
	PQSigJSON      string   `json:"pqSigJson,omitempty"`
	LastUsedAt     string   `json:"lastUsedAt,omitempty"`
	LastUsedBy     string   `json:"lastUsedBy,omitempty"`
	UsageCount     int      `json:"usageCount"`
	CreatedAt      string   `json:"createdAt"`
	UpdatedAt      string   `json:"updatedAt"`
	DeletedAt      string   `json:"deletedAt,omitempty"`
}

func (r StoredRecord) Summary() ItemSummary {
	hosts := r.Hosts
	if hosts == nil {
		hosts = []string{}
	}
	envKeys := r.EnvKeys
	if envKeys == nil {
		envKeys = []string{}
	}
	tags := r.Tags
	if tags == nil {
		tags = []string{}
	}
	allowed := r.AllowedBots
	if allowed == nil {
		allowed = []string{}
	}
	return ItemSummary{
		ID:             r.ID,
		Kind:           r.Kind,
		Subkind:        r.Subkind,
		Title:          r.Title,
		Subtitle:       r.Subtitle,
		URL:            r.URL,
		Hosts:          hosts,
		Username:       r.Username,
		EnvKeys:        envKeys,
		SSHPublicKey:   r.SSHPublicKey,
		SSHFingerprint: r.SSHFingerprint,
		SSHAlgorithm:   r.SSHAlgorithm,
		SSHHost:        r.SSHHost,
		SSHPort:        r.SSHPort,
		TargetNodeID:   r.TargetNodeID,
		Tags:           tags,
		AutoApprove:    r.AutoApprove,
		AllowedBots:    allowed,
		HasTOTP:        r.HasTOTP,
		HasNote:        r.HasNote,
		KeyID:          r.KeyID,
		PQProtected:    true,
		OriginHost:     r.OriginHost,
		OriginPeerID:   r.OriginPeerID,
		LastUsedAt:     r.LastUsedAt,
		LastUsedBy:     r.LastUsedBy,
		UsageCount:     r.UsageCount,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

type UpsertInput struct {
	ID           string            `json:"id,omitempty"`
	Kind         string            `json:"kind"`
	Subkind      string            `json:"subkind,omitempty"`
	Title        string            `json:"title"`
	URL          string            `json:"url,omitempty"`
	Hosts        []string          `json:"hosts,omitempty"`
	Username     string            `json:"username,omitempty"`
	Password     *string           `json:"password,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	GenerateSSH  bool              `json:"generateSsh,omitempty"`
	PrivateKey   *string           `json:"privateKey,omitempty"`
	Passphrase   *string           `json:"passphrase,omitempty"`
	SSHHost      string            `json:"sshHost,omitempty"`
	SSHPort      int               `json:"sshPort,omitempty"`
	TOTPSecret   *string           `json:"totpSecret,omitempty"`
	CustomFields map[string]string `json:"customFields,omitempty"`
	Note         *string           `json:"note,omitempty"`
	TargetNodeID string            `json:"targetNodeId,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
	AutoApprove  *bool             `json:"autoApprove,omitempty"`
	AllowedBots  []string          `json:"allowedBots,omitempty"`
}

type AuditEntry struct {
	ID        int64  `json:"id"`
	ItemID    string `json:"itemId"`
	ItemTitle string `json:"itemTitle"`
	ActorKind string `json:"actorKind"`
	ActorID   string `json:"actorId"`
	CallerCwd string `json:"callerCwd,omitempty"`
	Action    string `json:"action"`
	CreatedAt string `json:"createdAt"`
}

type VaultStatus struct {
	Unlocked             bool              `json:"unlocked"`
	Suite                string            `json:"suite"`
	ActiveKeyID          string            `json:"activeKeyId"`
	KeyCount             int               `json:"keyCount"`
	KEMPublicFingerprint string            `json:"kemPublicFingerprint"`
	TotalItems           int               `json:"totalItems"`
	SystemKeyCount       int               `json:"systemKeyCount"`
	SSHKeyCount          int               `json:"sshKeyCount"`
	WebsiteLoginCount    int               `json:"websiteLoginCount"`
	ExternalAgentEnabled bool              `json:"externalAgentEnabled"`
	ExternalAgentTokenPath string          `json:"externalAgentTokenPath,omitempty"`
	SSHAgentSockEnabled  bool              `json:"sshAgentSockEnabled"`
	SSHAgentSockPath     string            `json:"sshAgentSockPath,omitempty"`
	RecentAudit          []AuditEntry      `json:"recentAudit,omitempty"`
}

func NewItemID() string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return "vlt_" + hex.EncodeToString(b[:])
}

func NewKeyID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "vk_" + hex.EncodeToString(b[:])
}

func ExtractHost(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

func NormalizeHosts(rawURL string, extra []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(v string) {
		h := ExtractHost(v)
		if h == "" {
			v = strings.ToLower(strings.TrimSpace(v))
			if v != "" && !strings.ContainsAny(v, " /:@") {
				h = v
			}
		}
		if h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	add(rawURL)
	for _, e := range extra {
		add(e)
	}
	sort.Strings(out)
	return out
}

func HostsMatch(targetHost, candidateHost string) bool {
	t := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(targetHost)), "www.")
	c := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(candidateHost)), "www.")
	if t == "" || c == "" {
		return false
	}
	if t == c {
		return true
	}
	return strings.HasSuffix(t, "."+c) || strings.HasSuffix(c, "."+t)
}

func NaturalDedupKey(kind, subkind string, hosts []string, username string, envKeys []string, sshFingerprint, targetNodeID, title string) string {
	switch kind {
	case KindSSHKey:
		if fp := strings.TrimSpace(sshFingerprint); fp != "" {
			return "ssh:" + fp
		}
		return "ssh_title:" + strings.ToLower(strings.TrimSpace(title))
	case KindWebsiteLogin:
		primaryHost := ""
		if len(hosts) > 0 {
			primaryHost = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(hosts[0])), "www.")
		}
		return "login:" + primaryHost + "|" + strings.ToLower(strings.TrimSpace(username))
	case KindSystemKey:
		node := strings.ToLower(strings.TrimSpace(targetNodeID))
		if subkind == SubkindOSPassword {
			return "sys_os:" + node + "|" + strings.ToLower(strings.TrimSpace(username)) + "|" + strings.ToLower(strings.TrimSpace(title))
		}
		if len(envKeys) == 1 {
			return "sys_env1:" + node + "|" + strings.ToUpper(strings.TrimSpace(envKeys[0]))
		}
		return "sys_envg:" + node + "|" + strings.ToLower(strings.TrimSpace(title)) + "|" + strings.Join(envKeys, ",")
	default:
		return kind + ":" + strings.ToLower(strings.TrimSpace(title))
	}
}
