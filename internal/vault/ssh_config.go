package vault

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

const (
	SSHConfigIncludeMarkerStart = "# BEGIN PEBBLE-VAULT-INCLUDE"
	SSHConfigIncludeMarkerEnd   = "# END PEBBLE-VAULT-INCLUDE"
)

func isSafeSSHHostASCII(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	c0 := h[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(h); i++ {
		c := h[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}

func isSafeSSHUserASCII(u string) bool {
	if len(u) == 0 || len(u) > 128 {
		return false
	}
	c0 := u[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9') || c0 == '.' || c0 == '_' || c0 == '@') {
		return false
	}
	for i := 1; i < len(u); i++ {
		c := u[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '@' || c == '+' || c == '-') {
			return false
		}
	}
	return true
}

func isSafeSSHAliasASCII(a string) bool {
	if len(a) == 0 || len(a) > 128 {
		return false
	}
	c0 := a[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(a); i++ {
		c := a[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isSafeEnvKeyASCII(k string) bool {
	if len(k) == 0 || len(k) > 256 {
		return false
	}
	c0 := k[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(k); i++ {
		c := k[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// blockedEnvKeys are loader, shell-startup, proxy/TLS, or execution-hijack variables that
// must never be injected or exported from Vault into a user shell or child process.
var blockedEnvKeys = map[string]bool{
	"PATH":                  true,
	"IFS":                   true,
	"LD_PRELOAD":            true,
	"LD_LIBRARY_PATH":       true,
	"LD_AUDIT":              true,
	"DYLD_INSERT_LIBRARIES": true,
	"DYLD_LIBRARY_PATH":     true,
	"DYLD_FRAMEWORK_PATH":   true,
	"BASH_ENV":              true,
	"ENV":                   true,
	"ZDOTDIR":               true,
	"PROMPT_COMMAND":        true,
	"PS0":                   true,
	"PS1":                   true,
	"PS2":                   true,
	"PS4":                   true,
	"FPATH":                 true,
	"CDPATH":                true,
	"SHELL":                 true,
	"SHELLOPTS":             true,
	"BASHOPTS":              true,
	"PERL5OPT":              true,
	"PERL5LIB":              true,
	"PERLLIB":               true,
	"PYTHONSTARTUP":         true,
	"PYTHONPATH":            true,
	"PYTHONHOME":            true,
	"PYTHONUSERBASE":        true,
	"NODE_OPTIONS":          true,
	"NODE_PATH":             true,
	"NODE_EXTRA_CA_CERTS":   true,
	"RUBYOPT":               true,
	"RUBYLIB":               true,
	"JAVA_TOOL_OPTIONS":     true,
	"_JAVA_OPTIONS":         true,
	"JDK_JAVA_OPTIONS":      true,
	"GOFLAGS":               true,
	"NPM_CONFIG_USERCONFIG": true,
	"PIP_CONFIG_FILE":       true,
	"GIT_SSH_COMMAND":       true,
	"GIT_SSH":               true,
	"GIT_EXEC_PATH":         true,
	"GIT_EXTERNAL_DIFF":     true,
	"GIT_CONFIG_PARAMETERS": true,
	"GIT_CONFIG_COUNT":      true,
	"SSH_AUTH_SOCK":         true,
	"SSH_ASKPASS":           true,
	"EDITOR":                true,
	"VISUAL":                true,
	"PAGER":                 true,
	"HTTP_PROXY":            true,
	"HTTPS_PROXY":           true,
	"ALL_PROXY":             true,
	"SSL_CERT_FILE":         true,
	"SSL_CERT_DIR":          true,
	"OPENSSL_CONF":          true,
	"REQUESTS_CA_BUNDLE":    true,
	"CURL_CA_BUNDLE":        true,
	"GCONV_PATH":            true,
	"LOCPATH":               true,
	"NLSPATH":               true,
	"HOSTALIASES":           true,
	"RESOLV_HOST_CONF":      true,
	"RES_OPTIONS":           true,
	"HOME":                  true,
	"XDG_CONFIG_HOME":       true,
	"XDG_DATA_HOME":         true,
	"TMPDIR":                true,
	"TEMP":                  true,
	"TMP":                   true,
}

type SSHConfigRenderOptions struct {
	AgentSockPath string
	PubKeyDir     string
}

type SSHConfigEntry struct {
	ItemID     string `json:"itemId"`
	Title      string `json:"title"`
	Alias      string `json:"alias"`
	HostName   string `json:"hostName"`
	User       string `json:"user,omitempty"`
	Port       int    `json:"port"`
	PubKeyPath string `json:"pubKeyPath,omitempty"`
	PubKeyLine string `json:"-"`
}

type SSHConfigSkip struct {
	ItemID   string `json:"itemId"`
	Title    string `json:"title"`
	Reason   string `json:"reason"`
	Rejected bool   `json:"rejected,omitempty"`
}

type SSHConfigRenderResult struct {
	ConfigText string           `json:"-"`
	Entries    []SSHConfigEntry `json:"entries"`
	Skipped    []SSHConfigSkip  `json:"skipped,omitempty"`
}

type SSHConfigSyncOptions struct {
	OutPath       string
	MainSSHConfig string
	AgentSockPath string
	PubKeyDir     string
	NoInclude     bool
	Prepend       bool
	DryRun        bool
}

type SSHConfigSyncResult struct {
	OK            bool             `json:"ok"`
	DryRun        bool             `json:"dryRun"`
	OutPath       string           `json:"outPath"`
	MainSSHConfig string           `json:"mainSshConfig,omitempty"`
	IncludeAdded  bool             `json:"includeAdded"`
	AgentSockPath string           `json:"agentSockPath,omitempty"`
	PubKeyDir     string           `json:"pubKeyDir,omitempty"`
	EntryCount    int              `json:"entryCount"`
	SkippedCount  int              `json:"skippedCount"`
	RejectedCount int              `json:"rejectedCount"`
	Entries       []SSHConfigEntry `json:"entries"`
	Skipped       []SSHConfigSkip  `json:"skipped,omitempty"`
	Preview       string           `json:"preview,omitempty"`
}

// ValidateSSHHost checks that a HostName value contains only safe hostname/IP characters
// and cannot inject OpenSSH directives, wildcards, option flags, or command tokens.
func ValidateSSHHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return errors.New("ssh host is empty")
	}
	if h != host {
		return errors.New("ssh host must not contain leading or trailing whitespace")
	}
	if strings.ContainsAny(h, "\r\n\t \x00\"'`$;|&<>?*!%\\") {
		return errors.New("ssh host contains forbidden characters")
	}
	if strings.HasPrefix(h, "-") {
		return errors.New("ssh host must not start with '-'")
	}
	if !isSafeSSHHostASCII(h) {
		return fmt.Errorf("ssh host %q fails strict allowlist", h)
	}
	return nil
}

// ValidateSSHUser checks that a User value contains only safe username characters.
func ValidateSSHUser(user string) error {
	if user == "" {
		return nil
	}
	if strings.TrimSpace(user) != user {
		return errors.New("ssh username must not contain leading or trailing whitespace")
	}
	if strings.ContainsAny(user, "\r\n\t \x00\"'`$;|&<>?*!%\\") {
		return errors.New("ssh username contains forbidden characters")
	}
	if strings.HasPrefix(user, "-") {
		return errors.New("ssh username must not start with '-'")
	}
	if !isSafeSSHUserASCII(user) {
		return fmt.Errorf("ssh username %q fails strict allowlist", user)
	}
	return nil
}

// ValidateSSHPort checks that port is either 0 (default 22) or in 1..65535.
func ValidateSSHPort(port int) (int, error) {
	if port == 0 {
		return 22, nil
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("ssh port %d out of range 1..65535", port)
	}
	return port, nil
}

// ValidateSSHPath checks that a path written into IdentityAgent, IdentityFile, or Include
// cannot inject newlines, quotes, control chars, OpenSSH % token expansions, or Include globs.
func ValidateSSHPath(p string) error {
	if p == "" {
		return nil
	}
	if strings.ContainsAny(p, "\r\n\x00\"'`%$*?[]") {
		return errors.New("ssh config path contains forbidden characters")
	}
	if runtime.GOOS != "windows" && strings.ContainsRune(p, '\\') {
		return errors.New("ssh config path contains forbidden backslash")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("ssh config path contains control characters")
		}
	}
	return nil
}

// DeriveSSHAlias converts a Vault SSH item title into a strict OpenSSH Host alias.
func DeriveSSHAlias(title string) (string, error) {
	raw := strings.TrimSpace(title)
	if raw == "" {
		return "", errors.New("empty title")
	}
	if strings.ContainsAny(raw, "\r\n\x00") {
		return "", errors.New("title contains control characters")
	}
	lower := strings.ToLower(raw)
	for _, prefix := range []string{"ssh:", "ssh -", "ssh "} {
		if strings.HasPrefix(lower, prefix) {
			raw = strings.TrimSpace(raw[len(prefix):])
			lower = strings.ToLower(raw)
			break
		}
	}
	var b strings.Builder
	prevDash := false
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' {
			b.WriteByte(c)
			prevDash = false
		} else if c == '-' || c == ' ' || c == '/' || c == ':' {
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	alias := strings.Trim(b.String(), "-.")
	if alias == "" || !isSafeSSHAliasASCII(alias) {
		return "", fmt.Errorf("cannot derive safe ssh alias from %q", title)
	}
	return alias, nil
}

// ValidateSSHPublicKeyLine verifies that a public key string is a single valid OpenSSH
// authorized_keys line without embedded options or newlines.
func ValidateSSHPublicKeyLine(pub string) (string, error) {
	trimmed := strings.TrimSpace(pub)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", errors.New("ssh public key must be a single line")
	}
	pk, comment, opts, _, err := ssh.ParseAuthorizedKey([]byte(trimmed))
	if err != nil {
		return "", fmt.Errorf("invalid ssh public key: %w", err)
	}
	if len(opts) > 0 {
		return "", errors.New("ssh public key options are not allowed")
	}
	canonical := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	if safeComment := sanitizePubKeyComment(comment); safeComment != "" {
		canonical += " " + safeComment
	}
	return canonical + "\n", nil
}

func sanitizePubKeyComment(c string) string {
	c = strings.TrimSpace(c)
	if c == "" || strings.ContainsAny(c, "\r\n\x00") {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(c) && b.Len() < 64; i++ {
		ch := c[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '@' || ch == '.' || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// RenderSSHConfig builds a safe, strictly allowlisted OpenSSH config file from Vault SSH item summaries.
// It never touches private keys; every directive emitted is from a fixed safe allowlist.
func RenderSSHConfig(items []ItemSummary, opts SSHConfigRenderOptions) (SSHConfigRenderResult, error) {
	if err := ValidateSSHPath(opts.AgentSockPath); err != nil {
		return SSHConfigRenderResult{}, fmt.Errorf("invalid agent socket path: %w", err)
	}
	if err := ValidateSSHPath(opts.PubKeyDir); err != nil {
		return SSHConfigRenderResult{}, fmt.Errorf("invalid public key directory: %w", err)
	}

	sorted := make([]ItemSummary, 0, len(items))
	for _, it := range items {
		if it.Kind == KindSSHKey {
			sorted = append(sorted, it)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Title != sorted[j].Title {
			return strings.ToLower(sorted[i].Title) < strings.ToLower(sorted[j].Title)
		}
		return sorted[i].ID < sorted[j].ID
	})

	usedAliases := make(map[string]bool, len(sorted))
	res := SSHConfigRenderResult{}
	var buf strings.Builder
	buf.WriteString("# Generated by pebble vault ssh-config sync (metadata only; zero private keys on disk)\n")
	buf.WriteString("# Do not edit manually; re-run `pebble vault ssh-config sync` to refresh.\n\n")

	for _, it := range sorted {
		if strings.TrimSpace(it.SSHHost) == "" {
			res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: "missing sshHost"})
			continue
		}
		if err := ValidateSSHHost(it.SSHHost); err != nil {
			res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: err.Error(), Rejected: true})
			continue
		}
		if err := ValidateSSHUser(it.Username); err != nil {
			res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: err.Error(), Rejected: true})
			continue
		}
		port, err := ValidateSSHPort(it.SSHPort)
		if err != nil {
			res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: err.Error(), Rejected: true})
			continue
		}
		alias, err := DeriveSSHAlias(it.Title)
		if err != nil {
			res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: err.Error(), Rejected: true})
			continue
		}
		if usedAliases[alias] {
			base := alias
			for n := 0; ; n++ {
				seed := it.ID + ":" + it.SSHHost
				if n > 0 {
					seed += ":" + strconv.Itoa(n)
				}
				candidate := base + "-" + shortStableHash(seed)
				if !usedAliases[candidate] {
					alias = candidate
					break
				}
			}
		}
		usedAliases[alias] = true

		var pubLine, pubPath string
		if strings.TrimSpace(it.SSHPublicKey) != "" && strings.TrimSpace(opts.PubKeyDir) != "" {
			validatedPub, pErr := ValidateSSHPublicKeyLine(it.SSHPublicKey)
			if pErr != nil {
				res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: pErr.Error(), Rejected: true})
				continue
			}
			pubLine = validatedPub
			pubPath = filepath.Join(opts.PubKeyDir, alias+".pub")
			if err := ValidateSSHPath(pubPath); err != nil {
				res.Skipped = append(res.Skipped, SSHConfigSkip{ItemID: it.ID, Title: it.Title, Reason: err.Error(), Rejected: true})
				continue
			}
		}

		entry := SSHConfigEntry{
			ItemID:     it.ID,
			Title:      it.Title,
			Alias:      alias,
			HostName:   it.SSHHost,
			User:       it.Username,
			Port:       port,
			PubKeyPath: pubPath,
			PubKeyLine: pubLine,
		}
		res.Entries = append(res.Entries, entry)

		buf.WriteString("Host " + alias + "\n")
		buf.WriteString("    HostName " + entry.HostName + "\n")
		if entry.User != "" {
			buf.WriteString("    User " + entry.User + "\n")
		}
		if entry.Port != 22 {
			buf.WriteString("    Port " + strconv.Itoa(entry.Port) + "\n")
		}
		if opts.AgentSockPath != "" {
			buf.WriteString("    IdentityAgent \"" + opts.AgentSockPath + "\"\n")
		}
		if entry.PubKeyPath != "" {
			buf.WriteString("    IdentityFile \"" + entry.PubKeyPath + "\"\n")
			buf.WriteString("    IdentitiesOnly yes\n")
		}
		buf.WriteString("\n")
	}

	res.ConfigText = buf.String()
	return res, nil
}

func shortStableHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:3])
}

// SyncSSHConfigFile renders and atomically writes the Pebble Vault OpenSSH config file,
// optional non-secret .pub key stubs (for exact IdentityAgent key selection), and wires
// an unconditional Include block into ~/.ssh/config.
func SyncSSHConfigFile(items []ItemSummary, opts SSHConfigSyncOptions) (SSHConfigSyncResult, error) {
	if strings.TrimSpace(opts.OutPath) == "" {
		return SSHConfigSyncResult{}, errors.New("output path is required")
	}
	if err := ValidateSSHPath(opts.OutPath); err != nil {
		return SSHConfigSyncResult{}, fmt.Errorf("invalid output path: %w", err)
	}
	rendered, err := RenderSSHConfig(items, SSHConfigRenderOptions{
		AgentSockPath: opts.AgentSockPath,
		PubKeyDir:     opts.PubKeyDir,
	})
	if err != nil {
		return SSHConfigSyncResult{}, err
	}

	rejectedCount := 0
	for _, s := range rendered.Skipped {
		if s.Rejected {
			rejectedCount++
		}
	}

	out := SSHConfigSyncResult{
		OK:            true,
		DryRun:        opts.DryRun,
		OutPath:       opts.OutPath,
		MainSSHConfig: opts.MainSSHConfig,
		AgentSockPath: opts.AgentSockPath,
		PubKeyDir:     opts.PubKeyDir,
		EntryCount:    len(rendered.Entries),
		SkippedCount:  len(rendered.Skipped),
		RejectedCount: rejectedCount,
		Entries:       rendered.Entries,
		Skipped:       rendered.Skipped,
	}
	if opts.DryRun {
		out.Preview = rendered.ConfigText
		return out, nil
	}

	// Write non-secret .pub stubs first so IdentityFile references always exist.
	if strings.TrimSpace(opts.PubKeyDir) != "" {
		if err := os.MkdirAll(opts.PubKeyDir, 0o700); err != nil {
			return SSHConfigSyncResult{}, fmt.Errorf("create pubkey dir: %w", err)
		}
		_ = os.Chmod(opts.PubKeyDir, 0o700)
		expectedPubs := make(map[string]bool, len(rendered.Entries))
		for _, e := range rendered.Entries {
			if e.PubKeyPath == "" || e.PubKeyLine == "" {
				continue
			}
			expectedPubs[filepath.Base(e.PubKeyPath)] = true
			if err := atomicWriteFile(e.PubKeyPath, []byte(e.PubKeyLine), 0o600); err != nil {
				return SSHConfigSyncResult{}, fmt.Errorf("write public key %s: %w", e.PubKeyPath, err)
			}
		}
		// Remove stale .pub files no longer in Vault.
		if dirEntries, err := os.ReadDir(opts.PubKeyDir); err == nil {
			for _, de := range dirEntries {
				if !de.IsDir() && strings.HasSuffix(de.Name(), ".pub") && !expectedPubs[de.Name()] {
					_ = os.Remove(filepath.Join(opts.PubKeyDir, de.Name()))
				}
			}
		}
	}

	outDir := filepath.Dir(opts.OutPath)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return SSHConfigSyncResult{}, fmt.Errorf("create ssh config dir: %w", err)
	}
	_ = os.Chmod(outDir, 0o700)
	if err := atomicWriteFile(opts.OutPath, []byte(rendered.ConfigText), 0o600); err != nil {
		return SSHConfigSyncResult{}, fmt.Errorf("write ssh config: %w", err)
	}

	if !opts.NoInclude && strings.TrimSpace(opts.MainSSHConfig) != "" {
		added, err := ensureSSHConfigInclude(opts.MainSSHConfig, opts.OutPath, opts.Prepend)
		if err != nil {
			return SSHConfigSyncResult{}, err
		}
		out.IncludeAdded = added
	}

	return out, nil
}

func ensureSSHConfigInclude(mainConfigPath, includeTarget string, prepend bool) (bool, error) {
	mainDir := filepath.Dir(mainConfigPath)
	if err := os.MkdirAll(mainDir, 0o700); err != nil {
		return false, fmt.Errorf("create ~/.ssh dir: %w", err)
	}
	var existing string
	if raw, err := os.ReadFile(mainConfigPath); err == nil {
		existing = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("read %s: %w", mainConfigPath, err)
	}

	// Build unconditional Match all + Include block so trailing Host blocks never swallow it.
	block := fmt.Sprintf("%s\nMatch all\nInclude \"%s\"\n%s\n", SSHConfigIncludeMarkerStart, includeTarget, SSHConfigIncludeMarkerEnd)
	cleaned := stripMarkerBlock(existing, SSHConfigIncludeMarkerStart, SSHConfigIncludeMarkerEnd)

	var updated string
	if prepend {
		if strings.TrimSpace(cleaned) == "" {
			updated = block
		} else {
			updated = block + "\n" + strings.TrimLeft(cleaned, "\n")
		}
	} else {
		if strings.TrimSpace(cleaned) == "" {
			updated = block
		} else {
			updated = strings.TrimRight(cleaned, "\n") + "\n\n" + block
		}
	}

	if updated == existing {
		return false, nil
	}
	if err := atomicWriteFile(mainConfigPath, []byte(updated), 0o600); err != nil {
		return false, fmt.Errorf("update %s: %w", mainConfigPath, err)
	}
	return true, nil
}

func stripMarkerBlock(text, startMarker, endMarker string) string {
	for {
		startIdx := strings.Index(text, startMarker)
		if startIdx < 0 {
			return text
		}
		endIdx := strings.Index(text[startIdx:], endMarker)
		if endIdx < 0 {
			return text
		}
		endPos := startIdx + endIdx + len(endMarker)
		if endPos < len(text) && text[endPos] == '\n' {
			endPos++
		}
		text = text[:startIdx] + text[endPos:]
	}
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write through symlink %q", path)
	}
	dir := filepath.Dir(path)
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write inside symlink directory %q", dir)
	}
	tmp, err := os.CreateTemp(dir, ".pebble-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ValidateEnvVarName enforces a strict POSIX env var identifier allowlist and
// blocks dynamic-linker / shell-hijack variables (LD_PRELOAD, DYLD_INSERT_LIBRARIES, PATH, etc.).
func ValidateEnvVarName(name string) error {
	if !isSafeEnvKeyASCII(name) {
		return fmt.Errorf("invalid environment variable name %q", name)
	}
	upper := strings.ToUpper(name)
	if blockedEnvKeys[upper] || strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "BASH_FUNC_") {
		return fmt.Errorf("environment variable %q is blocked for security", name)
	}
	return nil
}

// ValidateEnvValue rejects NUL bytes that cannot safely exist in process environments.
func ValidateEnvValue(val string) error {
	if strings.ContainsRune(val, '\x00') {
		return errors.New("environment variable value contains NUL byte")
	}
	return nil
}

// FormatEnvExport formats key-value pairs into strictly escaped shell export statements
// intended ONLY for in-memory eval (never written to plaintext disk files).
func FormatEnvExport(vars map[string]string, shell string) (string, error) {
	sh := normalizeShellName(shell)
	if sh == "" {
		return "", fmt.Errorf("unsupported shell %q (expected sh|bash|zsh|fish|powershell)", shell)
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	for _, k := range keys {
		if err := ValidateEnvVarName(k); err != nil {
			return "", err
		}
		v := vars[k]
		if err := ValidateEnvValue(v); err != nil {
			return "", fmt.Errorf("%s: %w", k, err)
		}
		switch sh {
		case "sh":
			b.WriteString("export " + k + "=" + shellSingleQuotePOSIX(v) + "\n")
		case "fish":
			b.WriteString("set -gx " + k + " " + shellSingleQuoteFish(v) + "\n")
		case "powershell":
			b.WriteString("$env:" + k + " = " + shellSingleQuotePowerShell(v) + "\n")
		}
	}
	return b.String(), nil
}

// FormatEnvUnset formats variable names into shell unset statements.
func FormatEnvUnset(keys []string, shell string) (string, error) {
	sh := normalizeShellName(shell)
	if sh == "" {
		return "", fmt.Errorf("unsupported shell %q (expected sh|bash|zsh|fish|powershell)", shell)
	}
	dedup := make(map[string]bool, len(keys))
	sorted := make([]string, 0, len(keys))
	for _, k := range keys {
		if err := ValidateEnvVarName(k); err != nil {
			return "", err
		}
		if !dedup[k] {
			dedup[k] = true
			sorted = append(sorted, k)
		}
	}
	sort.Strings(sorted)

	var b strings.Builder
	for _, k := range sorted {
		switch sh {
		case "sh":
			b.WriteString("unset " + k + "\n")
		case "fish":
			b.WriteString("set -e " + k + "\n")
		case "powershell":
			b.WriteString("Remove-Item -ErrorAction SilentlyContinue Env:" + k + "\n")
		}
	}
	return b.String(), nil
}

func normalizeShellName(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "sh", "bash", "zsh", "posix":
		return "sh"
	case "fish":
		return "fish"
	case "pwsh", "powershell", "ps1":
		return "powershell"
	default:
		return ""
	}
}

func shellSingleQuotePOSIX(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellSingleQuoteFish(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

func shellSingleQuotePowerShell(s string) string {
	// PowerShell treats Unicode typographic quotes (U+2018..U+201B) as single-quote
	// string delimiters, and line-oriented Invoke-Expression breaks on newlines.
	// Encode via Base64 whenever any smart quote, newline, or control char is present.
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= '\u2018' && r <= '\u201b') {
			b64 := base64.StdEncoding.EncodeToString([]byte(s))
			return "[System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + b64 + "'))"
		}
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
