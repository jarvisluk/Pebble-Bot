#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

TAG=""
DIR=""
TARGET_REF=""
DRAFT=0

while [ $# -gt 0 ]; do
  case "$1" in
    --tag)
      TAG="${2:-}"
      shift 2
      ;;
    --dir)
      DIR="${2:-}"
      shift 2
      ;;
    --target)
      TARGET_REF="${2:-}"
      shift 2
      ;;
    --draft)
      DRAFT=1
      shift
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if ! command -v gh >/dev/null 2>&1; then
  echo "ERROR: gh CLI is required" >&2
  exit 1
fi
gh auth status >/dev/null

if [ -z "$TAG" ]; then
  TAG="$(python3 scripts/version.py show --field tag)"
fi
VERSION="${TAG#v}"

python3 scripts/version.py check --expect-tag "$TAG"

if [ -z "$DIR" ]; then
  DIR="$ROOT/dist/release/$VERSION"
fi
"$ROOT/scripts/release/checksums.sh" "$DIR"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/pebble-release-notes.XXXXXX")"
chmod 700 "$TMP_DIR"
trap 'rm -rf "$TMP_DIR"' EXIT
NOTES_FILE="$TMP_DIR/release-notes.md"
python3 scripts/version.py changelog --to "$TAG" --version "$VERSION" --no-header > "$NOTES_FILE"

IS_PRE="$(python3 scripts/version.py show --field prerelease)"

# Magpie-style Latest guard: only mark this release as GitHub Latest when
# it is a stable release and no published stable release has a higher version.
IS_LATEST="false"
if [ "$DRAFT" != "1" ] && [ "$IS_PRE" != "true" ]; then
  TOP_TAG="$(gh release list -L 100 --exclude-drafts --exclude-pre-releases --json tagName -q '.[].tagName' 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n 1 || true)"
  if [ -z "$TOP_TAG" ] || [ "$(printf '%s\n%s\n' "$TOP_TAG" "$TAG" | sort -V | tail -n 1)" = "$TAG" ]; then
    IS_LATEST="true"
  fi
fi

ASSETS=()
while IFS= read -r f; do
  ASSETS+=("$f")
done < <(find "$DIR" -maxdepth 1 -type f | LC_ALL=C sort)

if gh release view "$TAG" >/dev/null 2>&1; then
  gh release upload "$TAG" "${ASSETS[@]}" --clobber
  EDIT_ARGS=("$TAG" --notes-file "$NOTES_FILE")
  if [ "$DRAFT" != "1" ]; then
    EDIT_ARGS+=(--draft=false --latest="$IS_LATEST")
  fi
  gh release edit "${EDIT_ARGS[@]}"
else
  # Create as draft first so all assets + SHA256SUMS.txt are attached before
  # publishing (and before any tag-triggered CI workflow inspects the release).
  CREATE_ARGS=("$TAG" --title "$TAG" --notes-file "$NOTES_FILE" --draft)
  if [ -n "$TARGET_REF" ]; then
    CREATE_ARGS+=(--target "$TARGET_REF")
  fi
  if [ "$IS_PRE" = "true" ]; then
    CREATE_ARGS+=(--prerelease)
  fi
  gh release create "${CREATE_ARGS[@]}" "${ASSETS[@]}"
  if [ "$DRAFT" != "1" ]; then
    gh release edit "$TAG" --draft=false --latest="$IS_LATEST"
  fi
fi

if [ "$DRAFT" != "1" ]; then
  "$ROOT/scripts/release/publish-manifest.sh"
fi
