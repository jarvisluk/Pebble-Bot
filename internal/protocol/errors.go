package protocol

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ErrCodeWorkspaceNotAuthorized indicates a path was rejected solely because
	// it is outside configured authorized workspaces (or none are configured).
	// Path traversal, symlink escapes, revoked/untrusted peers, client_only, and
	// missing node permissions MUST NOT carry this error code.
	ErrCodeWorkspaceNotAuthorized = "workspace_not_authorized"

	// ErrCodeWorkspaceBoundToProject indicates a workspace cannot be removed
	// because it is currently bound to a synced project.
	ErrCodeWorkspaceBoundToProject = "workspace_bound_to_project"
)

// WorkspaceNotAuthorizedError is a structured error returned when a path is
// outside the target device's authorized workspace roots.
type WorkspaceNotAuthorizedError struct {
	Path    string `json:"path,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

func (e *WorkspaceNotAuthorizedError) Error() string {
	if e == nil {
		return ""
	}
	if msg := strings.TrimSpace(e.Message); msg != "" {
		return msg
	}
	if p := strings.TrimSpace(e.Path); p != "" {
		return fmt.Sprintf("path %q is outside authorized workspaces", p)
	}
	return "no authorized workspaces configured"
}

func (e *WorkspaceNotAuthorizedError) ErrorCode() string {
	return ErrCodeWorkspaceNotAuthorized
}

// AsWorkspaceNotAuthorized unwraps err into *WorkspaceNotAuthorizedError if present.
func AsWorkspaceNotAuthorized(err error) (*WorkspaceNotAuthorizedError, bool) {
	if err == nil {
		return nil, false
	}
	var target *WorkspaceNotAuthorizedError
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}

// IsWorkspaceNotAuthorized reports whether err represents ErrCodeWorkspaceNotAuthorized.
func IsWorkspaceNotAuthorized(err error) bool {
	_, ok := AsWorkspaceNotAuthorized(err)
	return ok
}

// HasDotDotSegment reports whether raw contains an explicit ".." path segment
// (using either forward or backward slashes) before path cleaning.
func HasDotDotSegment(raw string) bool {
	s := strings.ReplaceAll(raw, `\`, "/")
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ResolvePathFollowingSymlinks resolves p to a canonical absolute path by
// walking up to the nearest existing ancestor, evaluating symlinks (with loop
// protection capped at 40 hops), and re-appending any non-existent trailing
// segments. Dangling symlinks are followed to detect out-of-root escapes.
func ResolvePathFollowingSymlinks(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	var suffix []string
	const maxSymlinkHops = 40
	hops := 0
	for {
		if resolved, rerr := filepath.EvalSymlinks(cur); rerr == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		if fi, lerr := os.Lstat(cur); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return "", fmt.Errorf("too many symlink levels resolving %q", p)
			}
			target, rerr := os.Readlink(cur)
			if rerr != nil {
				return "", rerr
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(cur), target)
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				target = filepath.Join(target, suffix[i])
			}
			suffix, cur = nil, filepath.Clean(target)
			continue
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			for i := len(suffix) - 1; i >= 0; i-- {
				cur = filepath.Join(cur, suffix[i])
			}
			return filepath.Clean(cur), nil
		}
		suffix, cur = append(suffix, filepath.Base(cur)), parent
	}
}

// IsSubpath reports whether candidate is equal to or strictly inside root using
// filepath.Rel on already-canonicalized absolute paths.
func IsSubpath(root, candidate string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// IsLexicallyWithin reports whether candidate is lexically equal to or inside
// root after filepath.Clean (without following symlinks).
func IsLexicallyWithin(root, candidate string) bool {
	r, c := filepath.Clean(strings.TrimSpace(root)), filepath.Clean(strings.TrimSpace(candidate))
	if r == "" || r == "." || c == "" || c == "." {
		return false
	}
	rel, err := filepath.Rel(r, c)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// IsFilesystemRoot reports whether p refers to a filesystem root such as "/"
// or "C:\".
func IsFilesystemRoot(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return true
	}
	return filepath.Dir(clean) == clean
}
