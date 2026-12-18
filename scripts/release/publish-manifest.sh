#!/usr/bin/env bash
# GENERATED FROM pebble-kit/tooling/release/publish-manifest.sh
# DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-tooling.sh to update.
set -euo pipefail

# Repo-parameterized constants (substituted by pebble-kit/scripts/sync-tooling.sh).
DEFAULT_REPO="jarvisluk/Pebble-Bot"
TMP_PREFIX="pebble-update-manifest.XXXXXX"

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

REPO="${GITHUB_REPOSITORY:-}"
BRANCH="update-manifest"
REMOTE="origin"
DRY_RUN=0

while [ $# -gt 0 ]; do
  case "$1" in
    --repo)
      REPO="${2:-}"
      shift 2
      ;;
    --branch)
      BRANCH="${2:-}"
      shift 2
      ;;
    --remote)
      REMOTE="${2:-}"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if [ -z "$REPO" ]; then
  REMOTE_URL="$(git remote get-url "$REMOTE" 2>/dev/null || true)"
  CLEAN_URL="${REMOTE_URL%.git}"
  if [[ "$CLEAN_URL" =~ github\.com[:/]([^/]+/[^/]+)$ ]]; then
    REPO="${BASH_REMATCH[1]}"
  else
    REPO="$DEFAULT_REPO"
  fi
fi

if ! command -v gh >/dev/null 2>&1; then
  echo "ERROR: gh CLI is required to query GitHub Releases" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/${TMP_PREFIX}")"
chmod 700 "$TMP_DIR"
trap 'rm -rf "$TMP_DIR"' EXIT

TMP_JSON="$TMP_DIR/update.json"
python3 "$ROOT/scripts/release/update-manifest.py" \
  --repo "$REPO" \
  --output "$TMP_JSON"

if [ "$DRY_RUN" = "1" ]; then
  cat "$TMP_JSON"
  exit 0
fi

AUTHOR_NAME="${GIT_AUTHOR_NAME:-github-actions[bot]}"
AUTHOR_EMAIL="${GIT_AUTHOR_EMAIL:-41898282+github-actions[bot]@users.noreply.github.com}"

BLOB="$(git hash-object -w "$TMP_JSON")"
TREE="$(printf '100644 blob %s\tupdate.json\n' "$BLOB" | git mktree)"
COMMIT="$(
  GIT_AUTHOR_NAME="$AUTHOR_NAME" \
  GIT_AUTHOR_EMAIL="$AUTHOR_EMAIL" \
  GIT_COMMITTER_NAME="$AUTHOR_NAME" \
  GIT_COMMITTER_EMAIL="$AUTHOR_EMAIL" \
  git commit-tree "$TREE" -m "chore(release): update manifest"
)"
git push --force "$REMOTE" "$COMMIT:refs/heads/$BRANCH"
echo "Published update.json to $REMOTE/$BRANCH ($REPO)"
