package memory

import (
	"errors"
	"fmt"
	"time"
)

const BackendPebble, ScopeGlobal, ScopeBot, ScopeProject, ScopeAll, DocTypeItem, DocTypeIndex, DocTypeDaily, DocTypeDream, KindProfile, KindPreference, KindRule, KindLesson = "pebble", "global", "bot", "project", "all", "item", "index", "daily", "dream", "profile", "preference", "rule", "lesson"
const KindFact, KindDecision, KindProcedure, KindReference, KindEpisode, StatusActive, StatusCandidate, StatusSuperseded, StatusArchived, AuthorUser, AuthorAgent, AuthorDream = "fact", "decision", "procedure", "reference", "episode", "active", "candidate", "superseded", "archived", "user", "agent", "dream"
const AuthorImport, AuthorMagpieImport, OriginMemory, OriginDaily, OriginDream, OriginIndex, OriginSession, CoexistenceAuto, CoexistenceIsolated, CoexistencePebbleOnly, CoexistenceDual, GlobalIndexMaxLines = "import", "magpie_import", "memory", "daily", "dream", "index", "session", "auto", "isolated", "pebble_only", "dual", 100
const GlobalIndexMaxBytes, BotIndexMaxLines, BotIndexMaxBytes, ProjectIndexMaxLines, ProjectIndexMaxBytes, DefaultSnapshotMaxChars, DefaultConfidence = 4096, 150, 6144, 150, 6144, 6000, 0.8

var ErrNotFound, ErrSecretDetected, ErrInvalidScope, ErrInvalidRequest, ErrPathOutsideJail, ErrProtectedFile, ErrIndexTooLarge, ErrDocIDCollision = errors.New("memory item not found"), errors.New("secret detected in memory content"), errors.New("invalid memory scope"), errors.New("invalid memory request"), errors.New("path is outside allowed memory directories"), errors.New("protected workspace file cannot be modified"), errors.New("memory index exceeds allowed line limit"), errors.New("memory doc_id collides with another owner")

type SecretError struct {
	Code    string `json:"code"`
	Kind    string `json:"kind"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

func (e *SecretError) Error() string {
	if e == nil {
		return ErrSecretDetected.Error()
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("secret detected (%s)", e.Kind)
}
func (e *SecretError) Unwrap() error { return ErrSecretDetected }

type EmbeddingConfig struct {
	Enabled        bool   `json:"enabled"`
	Provider       string `json:"provider,omitempty"`
	LocalModel     string `json:"localModel,omitempty"`
	PreferredHost  string `json:"preferredHost,omitempty"`
	OwnerHostID    string `json:"ownerHostId,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	MirrorURL      string `json:"mirrorUrl,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	Model          string `json:"model,omitempty"`
	Dimensions     int    `json:"dimensions,omitempty"`
	TimeoutSec     int    `json:"timeoutSec,omitempty"`
}
type LocalEmbedModelInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"sizeBytes"`
	Dims        int    `json:"dims"`
	ContextLen  int    `json:"contextLen"`
	Recommended bool   `json:"recommended,omitempty"`
	Installed   bool   `json:"installed"`
	Active      bool   `json:"active,omitempty"`
}
type LocalEmbedInstallState struct {
	Active     bool   `json:"active"`
	ModelID    string `json:"modelId,omitempty"`
	Stage      string `json:"stage,omitempty"`
	BytesDone  int64  `json:"bytesDone,omitempty"`
	BytesTotal int64  `json:"bytesTotal,omitempty"`
	Error      string `json:"error,omitempty"`
}
type LocalEmbedStatus struct {
	Supported        bool                    `json:"supported"`
	Platform         string                  `json:"platform,omitempty"`
	RuntimeTag       string                  `json:"runtimeTag,omitempty"`
	RuntimeInstalled bool                    `json:"runtimeInstalled"`
	RuntimeBytes     int64                   `json:"runtimeBytes,omitempty"`
	Running             bool                    `json:"running"`
	RunningModel        string                  `json:"runningModel,omitempty"`
	IdleTimeoutSec      int                     `json:"idleTimeoutSec"`
	LastError           string                  `json:"lastError,omitempty"`
	CircuitOpenUntil    string                  `json:"circuitOpenUntil,omitempty"`
	ConsecutiveFailures int                     `json:"consecutiveFailures,omitempty"`
	Install             *LocalEmbedInstallState `json:"install,omitempty"`
	Models              []LocalEmbedModelInfo   `json:"models"`
}
type Config struct {
	Coexistence                    string          `json:"coexistence,omitempty"`
	Semantic                       EmbeddingConfig `json:"semantic"`
	SnapshotMaxChars               int             `json:"snapshotMaxChars,omitempty"`
	DreamEnabled                   bool            `json:"dreamEnabled,omitempty"`
	DreamModel                     string          `json:"dreamModel,omitempty"`
	MagpieConfigDir, LocalEmbedDir string          `json:"-"`
}
type ConfigSummary struct {
	Coexistence      string `json:"coexistence"`
	SnapshotMaxChars int    `json:"snapshotMaxChars"`
	DreamEnabled     bool   `json:"dreamEnabled"`
	DreamModel       string `json:"dreamModel,omitempty"`
	SemanticEnabled  bool   `json:"semanticEnabled"`
	SemanticProvider string `json:"semanticProvider,omitempty"`
	SemanticBaseURL  string `json:"semanticBaseUrl,omitempty"`
	SemanticModel    string `json:"semanticModel,omitempty"`
	SemanticHasKey   bool   `json:"semanticHasKey,omitempty"`
}
type MeshEmbedPeerInfo struct {
	PeerID         string   `json:"peerId"`
	Name           string   `json:"name"`
	IsLocal        bool     `json:"isLocal,omitempty"`
	Warm           bool     `json:"warm,omitempty"`
	Models         []string `json:"models,omitempty"`
	OnBattery      bool     `json:"onBattery,omitempty"`
	HasDiscreteGPU bool     `json:"hasDiscreteGpu,omitempty"`
	GPUName        string   `json:"gpuName,omitempty"`
	MemoryGB       int      `json:"memoryGb,omitempty"`
	ComputeScore   int      `json:"computeScore,omitempty"`
	Recommended    bool     `json:"recommended,omitempty"`
}
type SemanticStatus struct {
	Enabled             bool                `json:"enabled"`
	Provider            string              `json:"provider,omitempty"`
	ModelReady          bool                `json:"modelReady"`
	IndexReady          bool                `json:"indexReady"`
	Active              bool                `json:"active"`
	Model               string              `json:"model,omitempty"`
	EmbeddedChunks      int                 `json:"embeddedChunks,omitempty"`
	TotalChunks         int                 `json:"totalChunks,omitempty"`
	Error               string              `json:"error,omitempty"`
	Local               *LocalEmbedStatus   `json:"local,omitempty"`
	RoutePeerID         string              `json:"routePeerId,omitempty"`
	RoutePeerName       string              `json:"routePeerName,omitempty"`
	RouteIsLocal        bool                `json:"routeIsLocal,omitempty"`
	PreferredHost       string              `json:"preferredHost,omitempty"`
	OwnerHostID         string              `json:"ownerHostId,omitempty"`
	OwnerHostName       string              `json:"ownerHostName,omitempty"`
	RecommendedHostID   string              `json:"recommendedHostId,omitempty"`
	RecommendedHostName string              `json:"recommendedHostName,omitempty"`
	SharedVectorsReused int64               `json:"sharedVectorsReused,omitempty"`
	MeshPeers           []MeshEmbedPeerInfo `json:"meshPeers,omitempty"`
}
type MagpieStatus struct {
	Installed         bool     `json:"installed"`
	ConfigDir         string   `json:"configDir,omitempty"`
	HasLegacyItems    bool     `json:"hasLegacyItems"`
	LegacyCount       int      `json:"legacyCount"`
	InjectedHarnesses []string `json:"injectedHarnesses,omitempty"`
}
type Counts struct {
	Total       int `json:"total"`
	Active      int `json:"active"`
	Candidate   int `json:"candidate"`
	Superseded  int `json:"superseded"`
	Archived    int `json:"archived"`
	Global      int `json:"global"`
	Bot         int `json:"bot"`
	Project     int `json:"project,omitempty"`
	Daily       int `json:"daily,omitempty"`
	Dream       int `json:"dream,omitempty"`
	ScopeAll    int `json:"scopeAll"`
	ScopeGlobal int `json:"scopeGlobal"`
	ScopeBot    int `json:"scopeBot"`
}
type Item struct {
	ID               string   `json:"id"`
	Path             string   `json:"path,omitempty"`
	Scope            string   `json:"scope"`
	BotID            string   `json:"botId,omitempty"`
	ProjectID        string   `json:"projectId,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	Title            string   `json:"title,omitempty"`
	Text             string   `json:"text,omitempty"`
	Snippet          string   `json:"snippet,omitempty"`
	Why              string   `json:"why,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Status           string   `json:"status,omitempty"`
	Pin              bool     `json:"pin,omitempty"`
	Explicit         bool     `json:"explicit,omitempty"`
	Confidence       float64  `json:"confidence,omitempty"`
	EvidenceCount    int      `json:"evidenceCount,omitempty"`
	EvidenceBots     []string `json:"evidenceBots,omitempty"`
	EvidenceSessions []string `json:"evidenceSessions,omitempty"`
	LastConfirmedAt  string   `json:"lastConfirmedAt,omitempty"`
	ValidFrom        string   `json:"validFrom,omitempty"`
	ValidUntil       string   `json:"validUntil,omitempty"`
	SupersededBy     string   `json:"supersededBy,omitempty"`
	SourceSession    string   `json:"sourceSession,omitempty"`
	SourceAuthor     string   `json:"sourceAuthor,omitempty"`
	Origin           string   `json:"origin,omitempty"`
	Score            float64  `json:"score,omitempty"`
	CreatedAt        string   `json:"createdAt,omitempty"`
	UpdatedAt        string   `json:"updatedAt,omitempty"`
}
type ListResponse struct {
	Backend   string          `json:"backend"`
	Installed bool            `json:"installed"`
	Available bool            `json:"available"`
	Error     string          `json:"error,omitempty"`
	Magpie    *MagpieStatus   `json:"magpie,omitempty"`
	Semantic  *SemanticStatus `json:"semantic,omitempty"`
	Counts    Counts          `json:"counts"`
	Items     []Item          `json:"items"`
}
type IndexDoc struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Lines    int    `json:"lines"`
	MaxLines int    `json:"maxLines"`
}
type DreamRecord struct {
	Scope     string `json:"scope"`
	BotID     string `json:"botId,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Date      string `json:"date"`
	Path      string `json:"path"`
	Summary   string `json:"summary,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}
type StatusSummary struct {
	Backend      string          `json:"backend"`
	Config       ConfigSummary   `json:"config"`
	DocCount     int             `json:"docCount"`
	ChunkCount   int             `json:"chunkCount"`
	Counts       Counts          `json:"counts"`
	Semantic     *SemanticStatus `json:"semantic,omitempty"`
	Magpie       *MagpieStatus   `json:"magpie,omitempty"`
	RecentDreams []DreamRecord   `json:"recentDreams,omitempty"`
}
type SearchOpts struct {
	Scope, BotID, ProjectID                string
	ExcludedBotIDs                         []string
	ProjectACLRestricted                   bool
	AllowedProjects                        []string
	Query, Kind                            string
	Tags                                   []string
	Status                                 string
	IncludeSessions, IncludeDaily, Compact bool
	Limit                                  int
}
type GetOpts struct {
	ID, Path, Scope, BotID, ProjectID string
	StartLine, EndLine                int
}
type GetResult struct {
	Item       *Item  `json:"item,omitempty"`
	Path       string `json:"path"`
	Content    string `json:"content"`
	StartLine  int    `json:"startLine"`
	EndLine    int    `json:"endLine"`
	TotalLines int    `json:"totalLines"`
	Truncated  bool   `json:"truncated,omitempty"`
}
type SaveReq struct {
	ID               string   `json:"id,omitempty"`
	Scope            string   `json:"scope,omitempty"`
	BotID            string   `json:"botId,omitempty"`
	ProjectID        string   `json:"projectId,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	Title            string   `json:"title,omitempty"`
	Text             string   `json:"text"`
	Why              string   `json:"why,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Status           string   `json:"status,omitempty"`
	Pin              *bool    `json:"pin,omitempty"`
	Explicit         bool     `json:"explicit,omitempty"`
	Confidence       *float64 `json:"confidence,omitempty"`
	EvidenceCount    int      `json:"evidenceCount,omitempty"`
	EvidenceBots     []string `json:"evidenceBots,omitempty"`
	EvidenceSessions []string `json:"evidenceSessions,omitempty"`
	EvidenceDates    []string `json:"evidenceDates,omitempty"`
	LastConfirmedAt  string   `json:"lastConfirmedAt,omitempty"`
	ValidFrom        string   `json:"validFrom,omitempty"`
	ValidUntil       string   `json:"validUntil,omitempty"`
	SourceSession    string   `json:"sourceSession,omitempty"`
	SourceAuthor     string   `json:"sourceAuthor,omitempty"`
	Daily            bool     `json:"daily,omitempty"`
	Date             string   `json:"date,omitempty"`
}
type SaveResult struct {
	Item            Item   `json:"item"`
	Created         bool   `json:"created"`
	Path            string `json:"path"`
	SimilarExisting []Item `json:"similarExisting,omitempty"`
}
type PatchReq struct {
	Title        *string   `json:"title,omitempty"`
	Text         *string   `json:"text,omitempty"`
	Kind         *string   `json:"kind,omitempty"`
	Tags         *[]string `json:"tags,omitempty"`
	Why          *string   `json:"why,omitempty"`
	Pin          *bool     `json:"pin,omitempty"`
	Status       *string   `json:"status,omitempty"`
	Confidence   *float64  `json:"confidence,omitempty"`
	ValidFrom    *string   `json:"validFrom,omitempty"`
	ValidUntil   *string   `json:"validUntil,omitempty"`
	SupersededBy *string   `json:"supersededBy,omitempty"`
}
type ForgetOpts struct {
	HardDelete   bool   `json:"hardDelete,omitempty"`
	Dismiss      bool   `json:"dismiss,omitempty"`
	Reason       string `json:"reason,omitempty"`
	SupersededBy string `json:"supersededBy,omitempty"`
}
type ForgetResult struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Dismissed bool   `json:"dismissed,omitempty"`
	Path      string `json:"path,omitempty"`
}
type SyncStats struct {
	Scanned   int `json:"scanned"`
	Indexed   int `json:"indexed"`
	Unchanged int `json:"unchanged"`
	Deleted   int `json:"deleted"`
	Chunks    int `json:"chunks"`
}
type SnapshotOpts struct {
	BotID, ProjectID, Harness string
	PrivateSessions           bool
	Coexistence               string
	MaxChars                  int
	Now                       time.Time
}
type ImportOpts struct {
	Mode      string `json:"mode,omitempty"`
	BotID     string `json:"botId,omitempty"`
	DryRun    bool   `json:"dryRun,omitempty"`
	MagpieDir string `json:"-"`
}
type ImportResult struct {
	Imported    int            `json:"imported"`
	Skipped     int            `json:"skipped"`
	Failed      int            `json:"failed"`
	GlobalCount int            `json:"globalCount"`
	BotCounts   map[string]int `json:"botCounts,omitempty"`
	Errors      []string       `json:"errors,omitempty"`
	Items       []Item         `json:"items,omitempty"`
}
