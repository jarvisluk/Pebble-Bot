#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$ROOT"

LIVE_MODE=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --live) LIVE_MODE=1; shift ;;
    -h|--help)
      echo "Usage: ./scripts/test-voice-e2e.sh [--live]"
      echo "Optional env for live probe:"
      echo "  PEBBLE_VOICE_E2E_LIVE_URL or PEBBLE_VOICE_E2E_HUB_URL"
      echo "  PEBBLE_VOICE_E2E_TOKEN"
      exit 0
      ;;
    *)
      echo "[voice-e2e] ERROR: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

t0="$(python3 -c 'import time; print(f"{time.monotonic():.3f}")')"
echo "[voice-e2e] Running deterministic real-Hub E2E + 20-cycle stress tests..."
go test -race -count=1 -v ./internal/channel -run TestVoiceE2E
t1="$(python3 -c 'import time; print(f"{time.monotonic():.3f}")')"
awk -v s="$t0" -v e="$t1" 'BEGIN{printf "[voice-e2e] Local real-Hub E2E passed in %.2fs\n", e-s}'

LIVE_URL="${PEBBLE_VOICE_E2E_LIVE_URL:-${PEBBLE_VOICE_E2E_HUB_URL:-}}"
if [ "$LIVE_MODE" = "1" ] || [ -n "$LIVE_URL" ]; then
  if [ -z "$LIVE_URL" ]; then
    echo "[voice-e2e] --live requested but neither PEBBLE_VOICE_E2E_LIVE_URL nor PEBBLE_VOICE_E2E_HUB_URL is set" >&2
    exit 1
  fi
  echo "[voice-e2e] Running live probe against ${LIVE_URL%/}/api/voice/polish ..."
  python3 - "${LIVE_URL%/}/api/voice/polish" "${PEBBLE_VOICE_E2E_TOKEN:-}" <<'PYEOF'
import json, sys, time, urllib.request, urllib.error

url, token = sys.argv[1], sys.argv[2]
raw_text = "um please check the pebble hub, sorry I mean VoicePolishModel config before five pm"
payload = json.dumps({"text": raw_text, "language": "en", "hotwords": ["VoicePolishModel"]}).encode("utf-8")
headers = {"Content-Type": "application/json"}
if token:
    headers["Authorization"] = f"Bearer {token}"
req = urllib.request.Request(url, data=payload, headers=headers, method="POST")

t_start = time.monotonic()
try:
    with urllib.request.urlopen(req, timeout=20) as resp:
        t_first = time.monotonic()
        body = resp.read()
        t_end = time.monotonic()
except urllib.error.HTTPError as exc:
    sys.exit(f"[voice-e2e] Live probe HTTP {exc.code}: {exc.read().decode('utf-8', 'replace')}")

data = json.loads(body.decode("utf-8"))
print(f"[voice-e2e] Live probe OK | ttft_ms={(t_first - t_start)*1000:.1f} total_ms={(t_end - t_start)*1000:.1f} hub_ms={data.get('durationMs', 0)}")
print(f"[voice-e2e]   before: {raw_text}")
print(f"[voice-e2e]   after:  {data.get('text', '')}")
PYEOF
fi

echo "[voice-e2e] Summary: ALL PASSED"
