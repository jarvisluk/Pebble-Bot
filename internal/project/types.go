package project

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const RelayModeHubMirror, RelayModeExternal, AutoFFOff, AutoFFNonCurrent, AutoFFCleanCurrent, DefaultRefNamespace, DefaultRemoteName, UpstreamRemoteName, UpstreamRefsPrefix, LocalUpstreamTrackingBase, LocalNodeTrackingBase, LocalWIPRefPrefix = "hub_mirror", "external", "off", "non_current", "clean_current", "refs/nodes", "pebble", "upstream", "refs/upstream", "refs/remotes/pebble-upstream", "refs/remotes/pebble", "refs/pebble/wip"
const DefaultSyncIntervalSec, DefaultUpstreamIntervalSec, DefaultMaxDiffBytes, DefaultMaxHTTPBodyBytes, DefaultLogLimit, MaxLogLimit = 60, 300, 2 << 20, 256 << 20, 20, 200
const DefaultMaxWIPFileBytes int64 = 2 << 20
const DefaultMaxWIPUntrackedFiles = 200
const ErrCodeInvalidProjectID, ErrCodeInvalidNodeID, ErrCodeInvalidRefNamespace, ErrCodeInvalidRef, ErrCodeInvalidRemoteURL, ErrCodeInvalidRemoteName, ErrCodeInvalidCredEnvVar, ErrCodeInvalidConfig, ErrCodeMirrorNotFound, ErrCodeRootCommitMismatch, ErrCodeRefForbidden, ErrCodeWriteForbidden = "invalid_project_id", "invalid_node_id", "invalid_ref_namespace", "invalid_ref", "invalid_remote_url", "invalid_remote_name", "invalid_cred_env_var", "invalid_project_config", "mirror_not_found", "root_commit_mismatch", "ref_forbidden", "write_forbidden"
const ErrCodeRepoBusy, ErrCodeNotGitRepo, ErrCodeMountConflict, ErrCodeNodeAlreadyMounted, ErrCodePayloadTooLarge, ErrCodeInvalidGitRequest, ErrCodeUpstreamSyncFailed, ErrCodeCheckoutFailed, ErrCodeGitCommandFailed = "repo_busy", "not_git_repo", "project_mount_conflict", "project_node_already_mounted", "payload_too_large", "invalid_git_request", "upstream_sync_failed", "checkout_failed", "git_command_failed"

var ErrMirrorNotFound, ErrRootCommitMismatch, ErrRefForbidden, ErrWriteForbidden, ErrRepoBusy, ErrNotGitRepo, ErrMountConflict, ErrNodeAlreadyMounted, ErrPayloadTooLarge = errors.New("project mirror not found"), errors.New("repository root commit does not match project"), errors.New("ref update forbidden outside authorized namespace"), errors.New("write operation forbidden"), errors.New("repository is busy with an active git operation"), errors.New("directory is not a git repository"), errors.New("directory is already mounted to another project"), errors.New("project is already mounted at another directory on this node"), errors.New("git request payload exceeds maximum allowed size")

type Error struct {
	Code, Message string
	Err           error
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

func isHexOrDigitASCII(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func containsStandaloneHTTP413(lower string) bool {
	if strings.Contains(lower, "request entity too large") ||
		strings.Contains(lower, "payload too large") ||
		strings.Contains(lower, "returned error: 413") ||
		strings.Contains(lower, "http 413") ||
		strings.Contains(lower, "status 413") ||
		strings.Contains(lower, "status code 413") ||
		strings.Contains(lower, "error: 413") ||
		strings.Contains(lower, "exceeds maximum allowed size") {
		return true
	}
	for i := 0; i <= len(lower)-3; i++ {
		if lower[i:i+3] != "413" {
			continue
		}
		beforeOK := i == 0 || !isHexOrDigitASCII(lower[i-1])
		afterOK := i+3 == len(lower) || !isHexOrDigitASCII(lower[i+3])
		if beforeOK && afterOK {
			return true
		}
	}
	return false
}

// IsPayloadTooLargeError reports whether err indicates an HTTP 413 / payload-too-large rejection.
func IsPayloadTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrPayloadTooLarge) || ErrorCode(err) == ErrCodePayloadTooLarge {
		return true
	}
	return containsStandaloneHTTP413(strings.ToLower(err.Error()))
}

type RelayConfig struct {
	Mode         string `json:"mode,omitempty"`
	URL          string `json:"url,omitempty"`
	RefNamespace string `json:"refNamespace,omitempty"`
	CredEnvVar   string `json:"credEnvVar,omitempty"`
}

func (r RelayConfig) EffectiveMode() string {
	switch strings.ToLower(strings.TrimSpace(r.Mode)) {
	case RelayModeExternal:
		return RelayModeExternal
	default:
		return RelayModeHubMirror
	}
}
func (r RelayConfig) EffectiveRefNamespace() string {
	ns, err := NormalizeRefNamespace(r.RefNamespace)
	return zzPick(err != nil, DefaultRefNamespace, ns)
}

type UpstreamConfig struct {
	URL         string `json:"url"`
	MirrorFetch *bool  `json:"mirrorFetch,omitempty"`
	IntervalSec int    `json:"intervalSec,omitempty"`
	CredEnvVar  string `json:"credEnvVar,omitempty"`
}

func (u *UpstreamConfig) ShouldMirrorFetch() bool {
	if u == nil || strings.TrimSpace(u.URL) == "" {
		return false
	}
	return u.MirrorFetch == nil || *u.MirrorFetch
}
func (u *UpstreamConfig) EffectiveIntervalSec() int {
	if u == nil || u.IntervalSec <= 0 {
		return DefaultUpstreamIntervalSec
	}
	return u.IntervalSec
}

type SyncPolicy struct {
	AutoPush           *bool  `json:"autoPush,omitempty"`
	AutoFetch          *bool  `json:"autoFetch,omitempty"`
	IntervalSec        int    `json:"intervalSec,omitempty"`
	ShadowWIP          bool   `json:"shadowWip,omitempty"`
	ShadowWIPUntracked *bool  `json:"shadowWipUntracked,omitempty"`
	AutoFastForward    string `json:"autoFastForward,omitempty"`
}

func (s SyncPolicy) IsAutoPush() bool  { return s.AutoPush == nil || *s.AutoPush }
func (s SyncPolicy) IsAutoFetch() bool { return s.AutoFetch == nil || *s.AutoFetch }
func (s SyncPolicy) IsShadowWIPUntracked() bool {
	return s.ShadowWIPUntracked == nil || *s.ShadowWIPUntracked
}
func (s SyncPolicy) EffectiveIntervalSec() int {
	if s.IntervalSec <= 0 {
		return DefaultSyncIntervalSec
	}
	return s.IntervalSec
}
func (s SyncPolicy) EffectiveAutoFastForward() string {
	switch strings.ToLower(strings.TrimSpace(s.AutoFastForward)) {
	case AutoFFOff:
		return AutoFFOff
	case AutoFFNonCurrent:
		return AutoFFNonCurrent
	case AutoFFCleanCurrent:
		return AutoFFCleanCurrent
	default:
		return AutoFFCleanCurrent
	}
}

type ProjectConfig struct {
	ID              string          `json:"id"`
	Name            string          `json:"name,omitempty"`
	Description     string          `json:"description,omitempty"`
	DefaultBranch   string          `json:"defaultBranch,omitempty"`
	RootCommit      string          `json:"rootCommit,omitempty"`
	CanonicalOrigin string          `json:"canonicalOrigin,omitempty"`
	BackupPeers     []string        `json:"backupPeers,omitempty"`
	Relay           RelayConfig     `json:"relay,omitempty"`
	Upstream        *UpstreamConfig `json:"upstream,omitempty"`
	Sync            SyncPolicy      `json:"sync,omitempty"`
	CreatedAt       string          `json:"createdAt,omitempty"`
	UpdatedAt       string          `json:"updatedAt,omitempty"`
}

func (p ProjectConfig) NormalizedBackupPeers() []string {
	if len(p.BackupPeers) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(p.BackupPeers))
	out := make([]string, 0, len(p.BackupPeers))
	for _, raw := range p.BackupPeers {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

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
	for _, peer := range p.BackupPeers {
		if err := ValidateNodeID(strings.TrimSpace(peer)); err != nil {
			return err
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
	return ValidateAutoFastForward(p.Sync.AutoFastForward)
}

var scpURLRe = regexp.MustCompile(`^([a-zA-Z0-9._-]+)@([a-zA-Z0-9._-]+):(.+)$`)

func isValidIdent64(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isValidCredEnvVar(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'A' && c0 <= 'Z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func isValidHexSHA40or64(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func hasFoldSuffixASCII(s, lowerSuffix string) bool {
	if len(s) < len(lowerSuffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(lowerSuffix):], lowerSuffix)
}

func ValidateProjectID(id string) error {
	if id == "" || id != strings.TrimSpace(id) {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q", id), nil)
	}
	if !isValidIdent64(id) {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q (use letters, digits, ., -, _ starting with alphanumeric, max 64 chars)", id), nil)
	}
	if strings.Contains(id, "..") || id[len(id)-1] == '.' || hasFoldSuffixASCII(id, ".git") || hasFoldSuffixASCII(id, ".lock") {
		return newError(ErrCodeInvalidProjectID, fmt.Sprintf("invalid project id %q", id), nil)
	}
	return nil
}
func SlugifyProjectID(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	lower = strings.TrimSuffix(lower, ".git")
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'); isAlnum {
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
	zzIf(len(slug) > 64, func() { slug = strings.TrimRight(slug[:64], "-_.") })
	return zzPick(slug == "" || ValidateProjectID(slug) != nil, "project", slug)
}
func ValidateNodeID(id string) error {
	if id == "" || id != strings.TrimSpace(id) {
		return newError(ErrCodeInvalidNodeID, fmt.Sprintf("invalid node id %q", id), nil)
	}
	if !isValidIdent64(id) || strings.Contains(id, "..") || id[len(id)-1] == '.' || hasFoldSuffixASCII(id, ".lock") {
		return newError(ErrCodeInvalidNodeID, fmt.Sprintf("invalid node id %q", id), nil)
	}
	return nil
}
func ValidateRemoteName(name string) error {
	if name == "" || name != strings.TrimSpace(name) || !isValidIdent64(name) || strings.Contains(name, "..") {
		return newError(ErrCodeInvalidRemoteName, fmt.Sprintf("invalid remote name %q", name), nil)
	}
	if strings.EqualFold(name, "origin") {
		return newError(ErrCodeInvalidRemoteName, "sync remote name must not be \"origin\"", nil)
	}
	return nil
}
func ValidateCredEnvVar(name string) error {
	if name == "" {
		return nil
	}
	if name != strings.TrimSpace(name) || !isValidCredEnvVar(name) {
		return newError(ErrCodeInvalidCredEnvVar, fmt.Sprintf("invalid credential env var name %q (expected uppercase identifier like GITHUB_TOKEN)", name), nil)
	}
	return nil
}
func ValidateAutoFastForward(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", AutoFFOff, AutoFFNonCurrent, AutoFFCleanCurrent:
		return nil
	default:
		return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid autoFastForward %q (expected off, non_current, or clean_current)", mode), nil)
	}
}
func ValidateRootCommit(sha string) error {
	if !isValidHexSHA40or64(strings.TrimSpace(sha)) {
		return newError(ErrCodeInvalidConfig, fmt.Sprintf("invalid git commit sha %q", sha), nil)
	}
	return nil
}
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
	rest := ref
	for {
		slash := strings.IndexByte(rest, '/')
		var seg string
		if slash < 0 {
			seg = rest
		} else {
			seg = rest[:slash]
		}
		if seg == "" || seg[0] == '.' || seg[len(seg)-1] == '.' || strings.HasSuffix(seg, ".lock") {
			return newError(ErrCodeInvalidRef, fmt.Sprintf("invalid git ref %q", ref), nil)
		}
		if slash < 0 {
			break
		}
		rest = rest[slash+1:]
	}
	return nil
}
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
func ValidateRefNamespace(ns string) error {
	_, err := NormalizeRefNamespace(ns)
	return err
}
func NormalizeRefNamespace(raw string) (string, error) {
	ns := strings.TrimSpace(raw)
	if ns == "" {
		return DefaultRefNamespace, nil
	}
	if ns = strings.TrimRight(ns, "/"); !strings.HasPrefix(ns, "refs/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q must start with \"refs/\"", raw), nil)
	}
	if err := ValidateRefName(ns); err != nil {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("invalid ref namespace %q", raw), err)
	}
	lower := strings.ToLower(ns)
	if lower == UpstreamRefsPrefix || strings.HasPrefix(lower, UpstreamRefsPrefix+"/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q conflicts with reserved upstream namespace", raw), nil)
	}
	if parts := strings.Split(lower, "/"); len(parts) < 2 {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q is too broad", raw), nil)
	}
	switch lower {
	case "refs/heads", "refs/tags", "refs/remotes", "refs/notes", "refs/stash", "refs/replace", "refs/bisect":
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q must be scoped (for example %q or \"refs/heads/pebble\")", raw, DefaultRefNamespace), nil)
	}
	if strings.HasPrefix(lower, "refs/remotes/") || strings.HasPrefix(lower, "refs/tags/") {
		return "", newError(ErrCodeInvalidRefNamespace, fmt.Sprintf("ref namespace %q cannot live under refs/remotes or refs/tags", raw), nil)
	}
	return ns, nil
}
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
	if strings.Contains(s, "::") {
		return newError(ErrCodeInvalidRemoteURL, "remote helper syntax (::) is not permitted in remote URLs", nil)
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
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
	if m := scpURLRe.FindStringSubmatch(s); m != nil {
		if strings.Contains(m[1], ":") {
			return newError(ErrCodeInvalidRemoteURL, "SCP-style remote URL must not embed a password", nil)
		}
		if strings.TrimSpace(m[3]) == "" || strings.HasPrefix(m[3], "-") {
			return newError(ErrCodeInvalidRemoteURL, "invalid SCP-style remote URL path", nil)
		}
		return nil
	}
	if colonIdx := strings.IndexByte(s, ':'); colonIdx >= 0 {
		if isWinDrive := colonIdx == 1 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')); !isWinDrive {
			return newError(ErrCodeInvalidRemoteURL, fmt.Sprintf("unsupported remote URL format %q", SanitizeURL(s)), nil)
		}
	}
	return nil
}
func IsLocalOrFileRemoteURL(rawURL string) bool {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return false
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return true
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ssh", "git":
			return false
		default:
			return true
		}
	}
	return !scpURLRe.MatchString(s)
}
func MainWorktreeRoot(probe *RepoProbe) string {
	if probe == nil {
		return ""
	}
	gitDir, commonDir := strings.TrimSpace(probe.GitDir), strings.TrimSpace(probe.CommonDir)
	if gitDir == "" || commonDir == "" || gitDir == commonDir || filepath.Base(commonDir) != ".git" {
		return ""
	}
	mainRoot := filepath.Dir(commonDir)
	return zzPick(mainRoot == "" || mainRoot == "." || mainRoot == commonDir, "", mainRoot)
}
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
			if scheme := strings.ToLower(u.Scheme); scheme == "ssh" {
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
	if atIdx := strings.IndexByte(s, '@'); atIdx >= 0 {
		if prefix := s[:atIdx]; !strings.ContainsAny(prefix, "/\\") {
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
			zzIf((scheme == "http" && port == "80") || (scheme == "https" && port == "443") || (scheme == "ssh" && port == "22") || (scheme == "git" && port == "9418"), func() { host = h })
		}
		p := strings.Trim(path.Clean("/"+u.Path), "/")
		if p = strings.ToLower(trimGitSuffix(p)); host == "" {
			return ""
		}
		if p == "" {
			return host
		}
		return host + "/" + p
	}
	if m := scpURLRe.FindStringSubmatch(s); m != nil {
		host, p := strings.ToLower(strings.TrimSpace(m[2])), strings.Trim(strings.ReplaceAll(strings.TrimSpace(m[3]), "\\", "/"), "/")
		if p = strings.ToLower(trimGitSuffix(p)); p == "" {
			return host
		}
		return host + "/" + p
	}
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
func IsSensitiveGitPath(rel string) bool {
	p := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if p == "" {
		return false
	}
	p = path.Clean("/" + p)
	if p = strings.TrimPrefix(p, "/"); p == "" || p == "." {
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
	return zzPick(strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") || lower == ".agents/mcp_config.json" || strings.HasSuffix(lower, "/.agents/mcp_config.json") || strings.Contains(lower, "/.agents/mcp_config.json/") || lower == ".pi/mcp.json" || strings.HasSuffix(lower, "/.pi/mcp.json") || strings.Contains(lower, "/.pi/mcp.json/"), true, false)
}
