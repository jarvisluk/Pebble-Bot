// Package project implements Pebble's cross-node Project Git History Sync engine:
// bare mirror management, Git Smart HTTP v2 transport with per-node ref namespace
// isolation, read-only upstream mirroring, and safe local repository operations.
package project

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const (
	// Relay modes.
	RelayModeHubMirror = "hub_mirror"
	RelayModeExternal  = "external"

	// Auto fast-forward policies for FetchNodeRefs.
	AutoFFOff          = "off"
	AutoFFNonCurrent   = "non_current"
	AutoFFCleanCurrent = "clean_current"

	// Defaults.
	DefaultRefNamespace        = "refs/nodes"
	DefaultRemoteName          = "pebble"
	UpstreamRemoteName         = "upstream"
	UpstreamRefsPrefix         = "refs/upstream"
	LocalUpstreamTrackingBase  = "refs/remotes/pebble-upstream"
	LocalNodeTrackingBase      = "refs/remotes/pebble"
	LocalWIPRefPrefix          = "refs/pebble/wip"
	DefaultSyncIntervalSec     = 60
	DefaultUpstreamIntervalSec = 300
	DefaultMaxDiffBytes        = 2 << 20
	DefaultMaxHTTPBodyBytes    = 256 << 20
	DefaultLogLimit            = 20
	MaxLogLimit                = 200
)

// Structured error codes returned in *Error for programmatic handling and client i18n.
const (
	ErrCodeInvalidProjectID    = "invalid_project_id"
	ErrCodeInvalidNodeID       = "invalid_node_id"
	ErrCodeInvalidRefNamespace = "invalid_ref_namespace"
	ErrCodeInvalidRef          = "invalid_ref"
	ErrCodeInvalidRemoteURL    = "invalid_remote_url"
	ErrCodeInvalidRemoteName   = "invalid_remote_name"
	ErrCodeInvalidCredEnvVar   = "invalid_cred_env_var"
	ErrCodeInvalidConfig       = "invalid_project_config"
	ErrCodeMirrorNotFound      = "mirror_not_found"
	ErrCodeRootCommitMismatch  = "root_commit_mismatch"
	ErrCodeRefForbidden        = "ref_forbidden"
	ErrCodeWriteForbidden      = "write_forbidden"
	ErrCodeRepoBusy            = "repo_busy"
	ErrCodeNotGitRepo          = "not_git_repo"
	ErrCodePayloadTooLarge     = "payload_too_large"
	ErrCodeInvalidGitRequest   = "invalid_git_request"
	ErrCodeUpstreamSyncFailed  = "upstream_sync_failed"
	ErrCodeCheckoutFailed      = "checkout_failed"
	ErrCodeGitCommandFailed    = "git_command_failed"
)

// Sentinel errors for errors.Is checks.
var (
	ErrMirrorNotFound     = errors.New("project mirror not found")
	ErrRootCommitMismatch = errors.New("repository root commit does not match project")
	ErrRefForbidden       = errors.New("ref update forbidden outside authorized namespace")
	ErrWriteForbidden     = errors.New("write operation forbidden")
	ErrRepoBusy           = errors.New("repository is busy with an active git operation")
	ErrNotGitRepo         = errors.New("directory is not a git repository")
	ErrPayloadTooLarge    = errors.New("git request payload exceeds maximum allowed size")
)

// Error is a structured project sync error carrying a stable machine-readable Code.
type Error struct {
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ErrorCode extracts the structured error code from err, or "" if none is present.
func ErrorCode(err error) string {
	var pe *Error
	if errors.As(err, &pe) && pe != nil {
		return pe.Code
	}
	return ""
}

func newError(code, msg string, cause error) error {
	return &Error{Code: code, Message: msg, Err: cause}
}

// RelayConfig configures where a project's node sync refs are stored and exchanged.
type RelayConfig struct {
	Mode         string `json:"mode,omitempty"`         // "hub_mirror" (default) | "external"
	URL          string `json:"url,omitempty"`          // required when mode == "external"
	RefNamespace string `json:"refNamespace,omitempty"` // default: "refs/nodes" (e.g. "refs/heads/pebble" for external hosts)
	CredEnvVar   string `json:"credEnvVar,omitempty"`   // optional env var name for external relay auth (never a raw token)
}

// EffectiveMode returns the normalized relay mode ("hub_mirror" or "external").
func (r RelayConfig) EffectiveMode() string {
	switch strings.ToLower(strings.TrimSpace(r.Mode)) {
	case RelayModeExternal:
		return RelayModeExternal
	default:
		return RelayModeHubMirror
	}
}

// EffectiveRefNamespace returns the normalized ref namespace, defaulting to "refs/nodes".
func (r RelayConfig) EffectiveRefNamespace() string {
	ns, err := NormalizeRefNamespace(r.RefNamespace)
	if err != nil {
		return DefaultRefNamespace
	}
	return ns
}

// UpstreamConfig configures an optional read-only upstream Git repository (e.g. GitHub).
type UpstreamConfig struct {
	URL         string `json:"url"`
	MirrorFetch *bool  `json:"mirrorFetch,omitempty"` // default: true when URL is non-empty
	IntervalSec int    `json:"intervalSec,omitempty"` // default: 300
	CredEnvVar  string `json:"credEnvVar,omitempty"`  // optional env var name (e.g. "GITHUB_TOKEN")
}

// ShouldMirrorFetch reports whether Hub should periodically mirror upstream into refs/upstream/*.
func (u *UpstreamConfig) ShouldMirrorFetch() bool {
	if u == nil || strings.TrimSpace(u.URL) == "" {
		return false
	}
	return u.MirrorFetch == nil || *u.MirrorFetch
}

// EffectiveIntervalSec returns the normalized upstream mirror polling interval in seconds.
func (u *UpstreamConfig) EffectiveIntervalSec() int {
	if u == nil || u.IntervalSec <= 0 {
		return DefaultUpstreamIntervalSec
	}
	return u.IntervalSec
}

// SyncPolicy controls periodic/reactive sync behavior across nodes for a project.
type SyncPolicy struct {
	AutoPush        *bool  `json:"autoPush,omitempty"`        // default: true
	AutoFetch       *bool  `json:"autoFetch,omitempty"`       // default: true
	IntervalSec     int    `json:"intervalSec,omitempty"`     // default: 60
	ShadowWIP       bool   `json:"shadowWip,omitempty"`       // default: false (opt-in tracked dirty WIP snapshot)
	AutoFastForward string `json:"autoFastForward,omitempty"` // "off" (default) | "non_current" | "clean_current"
}

// IsAutoPush reports whether automatic pushing on change/interval is enabled.
func (s SyncPolicy) IsAutoPush() bool {
	return s.AutoPush == nil || *s.AutoPush
}

// IsAutoFetch reports whether automatic fetching on notification/interval is enabled.
func (s SyncPolicy) IsAutoFetch() bool {
	return s.AutoFetch == nil || *s.AutoFetch
}

// EffectiveIntervalSec returns the normalized node sync polling interval in seconds.
func (s SyncPolicy) EffectiveIntervalSec() int {
	if s.IntervalSec <= 0 {
		return DefaultSyncIntervalSec
	}
	return s.IntervalSec
}

// EffectiveAutoFastForward returns the normalized auto fast-forward mode.
func (s SyncPolicy) EffectiveAutoFastForward() string {
	switch strings.ToLower(strings.TrimSpace(s.AutoFastForward)) {
	case AutoFFNonCurrent:
		return AutoFFNonCurrent
	case AutoFFCleanCurrent:
		return AutoFFCleanCurrent
	default:
		return AutoFFOff
	}
}

// ProjectConfig defines a synced Git project registered in Hub config.
// It uses stdlib-only types so internal/config can embed or alias it directly.
type ProjectConfig struct {
	ID              string          `json:"id"`
	Name            string          `json:"name,omitempty"`
	Description     string          `json:"description,omitempty"`
	DefaultBranch   string          `json:"defaultBranch,omitempty"`
	RootCommit      string          `json:"rootCommit,omitempty"`
	CanonicalOrigin string          `json:"canonicalOrigin,omitempty"`
	Relay           RelayConfig     `json:"relay,omitempty"`
	Upstream        *UpstreamConfig `json:"upstream,omitempty"`
	Sync            SyncPolicy      `json:"sync,omitempty"`
	CreatedAt       string          `json:"createdAt,omitempty"`
	UpdatedAt       string          `json:"updatedAt,omitempty"`
}

// Validate checks all fields of ProjectConfig for syntax and security invariants.
func (p ProjectConfig) Validate() error {
	if err := ValidateProjectID(p.ID); err != nil {
		return err
	}
	if p.RootCommit != "" {
		if err := ValidateRootCommit(p.RootCommit); err != nil {
			return err
		}
	}
	if p.DefaultBranch != "" {
		if err := ValidateBranchName(p.DefaultBranch); err != nil {
			return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid defaultBranch %q", p.DefaultBranch), err)
		}
	}
	mode := strings.ToLower(strings.TrimSpace(p.Relay.Mode))
	switch mode {
	case "", RelayModeHubMirror:
	case RelayModeExternal:
		if strings.TrimSpace(p.Relay.URL) == "" {
			return newError(ErrCodeInvalidConfig, "relay.url is required when relay.mode is external", nil)
		}
		if err := ValidateRemoteURL(p.Relay.URL); err != nil {
			return err
		}
	default:
		return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid relay.mode %q (expected hub_mirror or external)", p.Relay.Mode), nil)
	}
	if p.Relay.URL != "" && mode != RelayModeExternal {
		if err := ValidateRemoteURL(p.Relay.URL); err != nil {
			return err
		}
	}
	if _, err := NormalizeRefNamespace(p.Relay.RefNamespace); err != nil {
		return err
	}
	if err := ValidateCredEnvVar(p.Relay.CredEnvVar); err != nil {
		return err
	}
	if p.Upstream != nil {
		if strings.TrimSpace(p.Upstream.URL) != "" {
			if err := ValidateRemoteURL(p.Upstream.URL); err != nil {
				return err
			}
		}
		if err := ValidateCredEnvVar(p.Upstream.CredEnvVar); err != nil {
			return err
		}
		if p.Upstream.IntervalSec < 0 {
			return newError(ErrCodeInvalidConfig, "upstream.intervalSec must be >= 0", nil)
		}
	}
	if p.Sync.IntervalSec < 0 {
		return newError(ErrCodeInvalidConfig, "sync.intervalSec must be >= 0", nil)
	}
	if err := ValidateAutoFastForward(p.Sync.AutoFastForward); err != nil {
		return err
	}
	return nil
}

var (
	projectIDRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	nodeIDRe     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	remoteNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	credEnvVarRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
	hexSHARe     = regexp.MustCompile(`^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)
	scpURLRe     = regexp.MustCompile(`^([a-zA-Z0-9._-]+)@([a-zA-Z0-9._-]+):(.+)$`)
)

// ValidateProjectID enforces a safe slug identifier that cannot traverse directories
// or collide with the ".git" bare mirror suffix.
func ValidateProjectID(id string) error {
	if id == "" || id != strings.TrimSpace(id) {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q", id), nil)
	}
	if !projectIDRe.MatchString(id) {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q (use letters, digits, ., -, _ starting with alphanumeric, max 64 chars)", id), nil)
	}
	if strings.Contains(id, "..") || strings.HasSuffix(id, ".") || strings.HasSuffix(strings.ToLower(id), ".git") || strings.HasSuffix(strings.ToLower(id), ".lock") {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q", id), nil)
	}
	return nil
}

// SlugifyProjectID derives a valid lowercase slug from a human-readable project name.
func SlugifyProjectID(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	lower = strings.TrimSuffix(lower, ".git")
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			prevDash = false
		} else if (r == '-' || r == '_') && b.Len() > 0 && !prevDash {
			b.WriteByte('-')
			prevDash = true
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-_.")
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-_.")
	}
	if slug == "" || ValidateProjectID(slug) != nil {
		return "project"
	}
	return slug
}

// ValidateNodeID enforces a safe node identifier suitable for git ref path segments.
func ValidateNodeID(id string) error {
	if id == "" || id != strings.TrimSpace(id) {
		return newError(ErrCodeInvalidNodeID, fmt.Sprintf("invalid node id %q", id), nil)
	}
	if !nodeIDRe.MatchString(id) || strings.Contains(id, "..") || strings.HasSuffix(id, ".") || strings.HasSuffix(strings.ToLower(id), ".lock") {
		return newError(ErrCodeInvalidNodeID, fmt.Sprintf("invalid node id %q", id), nil)
	}
	return nil
}

// ValidateRemoteName validates a git remote name and forbids touching "origin" via sync helpers.
func ValidateRemoteName(name string) error {
	if name == "" || name != strings.TrimSpace(name) || !remoteNameRe.MatchString(name) || strings.Contains(name, "..") {
		return newError(ErrCodeInvalidRemoteName, fmt.Sprintf("invalid remote name %q", name), nil)
	}
	if strings.EqualFold(name, "origin") {
		return newError(ErrCodeInvalidRemoteName, "sync remote name must not be \"origin\"", nil)
	}
	return nil
}

// ValidateCredEnvVar verifies that an environment variable name is a clean identifier
// (never a plaintext secret or shell fragment). Empty is permitted.
func ValidateCredEnvVar(name string) error {
	if name == "" {
		return nil
	}
	if name != strings.TrimSpace(name) || !credEnvVarRe.MatchString(name) {
		return newError(ErrCodeInvalidCredEnvVar, fmt.Sprintf("invalid credential env var name %q (expected uppercase identifier like GITHUB_TOKEN)", name), nil)
	}
	return nil
}

// ValidateAutoFastForward validates the autoFastForward policy string.
func ValidateAutoFastForward(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", AutoFFOff, AutoFFNonCurrent, AutoFFCleanCurrent:
		return nil
	default:
		return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid autoFastForward %q (expected off, non_current, or clean_current)", mode), nil)
	}
}

// ValidateRootCommit checks that sha is a valid 40-char SHA-1 or 64-char SHA-256 hex object ID.
func ValidateRootCommit(sha string) error {
	if !hexSHARe.MatchString(strings.TrimSpace(sha)) {
		return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid git commit sha %q", sha), nil)
	}
	return nil
}

// ValidateRefName validates a Git ref name according to git-check-ref-format rules
// and prevents option injection (leading '-').
func ValidateRefName(ref string) error {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") {
		return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") || ref == "@" {
		return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c <= 0x20 || c == 0x7f {
			return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
		}
		switch c {
		case '~', '^', ':', '?', '*', '[', '\\':
			return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
		}
	}
	for _, seg := range strings.Split(ref, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
		}
	}
	return nil
}

// ValidateBranchName validates a short Git branch name (without "refs/heads/" prefix),
// forbidding option-like leading dashes as well as invalid ref characters.
func ValidateBranchName(branch string) error {
	b := strings.TrimSpace(branch)
	if b == "" || b != branch || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") {
		return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git branch name %q", branch), nil)
	}
	if err := ValidateRefName("refs/heads/" + b); err != nil {
		return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git branch name %q", branch), err)
	}
	return nil
}

// ValidateRefNamespace checks that ns is a safe ref namespace prefix for node sync refs.
// Empty defaults to DefaultRefNamespace ("refs/nodes") when normalized via NormalizeRefNamespace.
func ValidateRefNamespace(ns string) error {
	_, err := NormalizeRefNamespace(ns)
	return err
}

// NormalizeRefNamespace trims and validates a ref namespace prefix, defaulting empty to "refs/nodes".
// It rejects reserved namespaces (refs/upstream, top-level refs/heads, refs/tags, refs/remotes, etc.)
// while permitting custom namespaces (e.g. "refs/nodes") and scoped branch prefixes (e.g. "refs/heads/pebble").
func NormalizeRefNamespace(raw string) (string, error) {
	ns := strings.TrimSpace(raw)
	if ns == "" {
		return DefaultRefNamespace, nil
	}
	ns = strings.TrimRight(ns, "/")
	if !strings.HasPrefix(ns, "refs/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q must start with \"refs/\"", raw), nil)
	}
	if err := ValidateRefName(ns); err != nil {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("invalid ref namespace %q", raw), err)
	}
	lower := strings.ToLower(ns)
	if lower == UpstreamRefsPrefix || strings.HasPrefix(lower, UpstreamRefsPrefix+"/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q conflicts with reserved upstream namespace", raw), nil)
	}
	parts := strings.Split(lower, "/")
	if len(parts) < 2 {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q is too broad", raw), nil)
	}
	// Disallow bare standard namespaces (case-insensitively to protect APFS/NTFS) so sync
	// never collides with normal heads/tags/remotes. Scoped sub-prefixes under refs/heads/<prefix>
	// (e.g. refs/heads/pebble) are explicitly allowed as a fallback for external Git hosts.
	switch lower {
	case "refs/heads", "refs/tags", "refs/remotes", "refs/notes", "refs/stash", "refs/replace", "refs/bisect":
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q must be scoped (for example %q or \"refs/heads/pebble\")", raw, DefaultRefNamespace), nil)
	}
	if strings.HasPrefix(lower, "refs/remotes/") || strings.HasPrefix(lower, "refs/tags/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q cannot live under refs/remotes or refs/tags", raw), nil)
	}
	return ns, nil
}

// ValidateRemoteURL verifies that rawURL is a safe Git remote URL without embedded
// plaintext credentials or dangerous remote helper schemes (such as ext:: or fd::).
func ValidateRemoteURL(rawURL string) error {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return newError(ErrCodeInvalidRemoteURL, "remote URL is required", nil)
	}
	if strings.HasPrefix(s, "-") {
		return newError(ErrCodeInvalidRemoteURL, fmt.Sprintf("invalid remote URL %q", SanitizeURL(s)), nil)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f || s[i] == '\r' || s[i] == '\n' {
			return newError(ErrCodeInvalidRemoteURL, "remote URL contains invalid control characters", nil)
		}
	}
	// Block Git remote-helper syntax (ext::, fd::, etc.) that can spawn arbitrary commands.
	if strings.Contains(s, "::") {
		return newError(ErrCodeInvalidRemoteURL, "remote helper syntax (::) is not permitted in remote URLs", nil)
	}

	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			// Do not wrap *url.Error directly because it embeds the unsanitized raw URL.
			return newError(ErrCodeInvalidRemoteURL, "malformed remote URL", nil)
		}
		scheme := strings.ToLower(u.Scheme)
		switch scheme {
		case "http", "https":
			if u.Host == "" {
				return newError(ErrCodeInvalidRemoteURL, "HTTP(S) remote URL must include a host", nil)
			}
			if u.User != nil {
				return newError(ErrCodeInvalidRemoteURL, "HTTP(S) remote URL must not embed credentials; use credEnvVar instead", nil)
			}
			return nil
		case "ssh":
			if u.Host == "" {
				return newError(ErrCodeInvalidRemoteURL, "SSH remote URL must include a host", nil)
			}
			if u.User != nil {
				if _, hasPass := u.User.Password(); hasPass {
					return newError(ErrCodeInvalidRemoteURL, "SSH remote URL must not embed a password", nil)
				}
			}
			return nil
		case "git":
			if u.Host == "" {
				return newError(ErrCodeInvalidRemoteURL, "git:// remote URL must include a host", nil)
			}
			return nil
		case "file":
			if u.Path == "" {
				return newError(ErrCodeInvalidRemoteURL, "file:// remote URL must include a path", nil)
			}
			return nil
		default:
			return newError(ErrCodeInvalidRemoteURL, fmt.Sprintf("unsupported remote URL scheme %q", u.Scheme), nil)
		}
	}

	// SCP-style SSH URL: user@host:org/repo.git
	if m := scpURLRe.FindStringSubmatch(s); m != nil {
		if strings.Contains(m[1], ":") {
			return newError(ErrCodeInvalidRemoteURL, "SCP-style remote URL must not embed a password", nil)
		}
		if strings.TrimSpace(m[3]) == "" || strings.HasPrefix(m[3], "-") {
			return newError(ErrCodeInvalidRemoteURL, "invalid SCP-style remote URL path", nil)
		}
		return nil
	}

	// Reject bare scheme-like strings (e.g. "ext:cmd") while permitting local bare repo paths
	// (including Windows drive paths like C:\repo.git or C:/repo.git).
	if colonIdx := strings.IndexByte(s, ':'); colonIdx >= 0 {
		isWinDrive := colonIdx == 1 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z'))
		if !isWinDrive {
			return newError(ErrCodeInvalidRemoteURL, fmt.Sprintf("unsupported remote URL format %q", SanitizeURL(s)), nil)
		}
	}
	return nil
}

// SanitizeURL removes any userinfo credentials from rawURL before logging or returning errors.
func SanitizeURL(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "<invalid-url>"
		}
		if u.User != nil {
			scheme := strings.ToLower(u.Scheme)
			if scheme == "ssh" {
				if user := u.User.Username(); user != "" {
					u.User = url.User(user)
				} else {
					u.User = nil
				}
			} else {
				u.User = nil
			}
		}
		return u.String()
	}
	// Handle SCP-like / non-scheme URLs such as user:secret@host:org/repo.git.
	if atIdx := strings.IndexByte(s, '@'); atIdx >= 0 {
		prefix := s[:atIdx]
		if !strings.ContainsAny(prefix, "/\\") {
			if colonIdx := strings.IndexByte(prefix, ':'); colonIdx >= 0 {
				if colonIdx == 0 {
					return s[atIdx+1:]
				}
				return prefix[:colonIdx] + "@" + s[atIdx+1:]
			}
		}
	}
	return s
}

// CanonicalOriginURL normalizes equivalent Git remote URLs (HTTPS, SSH, SCP-style, with/without
// .git suffix or default ports) into a canonical host/path string for cross-node project matching.
// Examples:
//   - "git@github.com:Org/Repo.git"         -> "github.com/org/repo"
//   - "https://github.com/org/repo"         -> "github.com/org/repo"
//   - "ssh://git@github.com:22/Org/Repo.git" -> "github.com/org/repo"
func CanonicalOriginURL(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}

	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme == "file" {
			p := strings.TrimRight(path.Clean(u.Path), "/")
			p = trimGitSuffix(p)
			return "file://" + p
		}
		host := strings.ToLower(u.Host)
		if h, port, err := net.SplitHostPort(host); err == nil {
			if (scheme == "http" && port == "80") ||
				(scheme == "https" && port == "443") ||
				(scheme == "ssh" && port == "22") ||
				(scheme == "git" && port == "9418") {
				host = h
			}
		}
		p := strings.Trim(path.Clean("/"+u.Path), "/")
		p = strings.ToLower(trimGitSuffix(p))
		if host == "" {
			return ""
		}
		if p == "" {
			return host
		}
		return host + "/" + p
	}

	if m := scpURLRe.FindStringSubmatch(s); m != nil {
		host := strings.ToLower(strings.TrimSpace(m[2]))
		p := strings.Trim(strings.ReplaceAll(strings.TrimSpace(m[3]), "\\", "/"), "/")
		p = strings.ToLower(trimGitSuffix(p))
		if p == "" {
			return host
		}
		return host + "/" + p
	}

	// Local filesystem path fallback.
	p := strings.ReplaceAll(s, "\\", "/")
	p = strings.TrimRight(path.Clean(p), "/")
	p = trimGitSuffix(p)
	return "file://" + p
}

func trimGitSuffix(p string) string {
	if len(p) > 4 && strings.EqualFold(p[len(p)-4:], ".git") {
		return p[:len(p)-4]
	}
	return p
}

// IsSensitiveGitPath reports whether a repository-relative path holds credentials,
// local Pebble runtime state, or machine-local agent configuration that must never
// be captured in Shadow WIP snapshots.
func IsSensitiveGitPath(rel string) bool {
	p := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if p == "" {
		return false
	}
	p = path.Clean("/" + p)
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return false
	}
	lower := strings.ToLower(p)
	if lower == "config/bots.json" || strings.HasSuffix(lower, "/config/bots.json") {
		return true
	}
	parts := strings.Split(lower, "/")
	for _, seg := range parts {
		if seg == ".pebble" || seg == ".git" || seg == ".env" || strings.HasPrefix(seg, ".env.") {
			return true
		}
	}
	base := parts[len(parts)-1]
	switch base {
	case "opencode.json", ".npmrc", ".netrc", ".pypirc", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "credentials.json":
		return true
	}
	if strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") {
		return true
	}
	if lower == ".agents/mcp_config.json" || strings.HasSuffix(lower, "/.agents/mcp_config.json") ||
		strings.Contains(lower, "/.agents/mcp_config.json/") ||
		lower == ".pi/mcp.json" || strings.HasSuffix(lower, "/.pi/mcp.json") ||
		strings.Contains(lower, "/.pi/mcp.json/") {
		return true
	}
	return false
}
