#!/usr/bin/env python3
"""
One-shot App Store Connect metadata + screenshot uploader for Pebble Remote Desktop.
Requires an App Store Connect API Key with App Manager or Admin role.

Usage:
  ASC_KEY_ID=<KEY_ID> ASC_ISSUER_ID=<ISSUER_UUID> ASC_KEY_PATH=~/.config/pebble/AuthKey_<KEY_ID>.p8 \
    python3 docs/appstore/upload_asc.py [--screenshots-dir docs/appstore/screenshots] [--set-version 1.2.0]
"""
import argparse
import base64
import hashlib
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def der_to_raw_es256(der: bytes) -> bytes:
    idx = 1
    idx += (1 + (der[idx] & 0x7F)) if (der[idx] & 0x80) else 1
    r_len = der[idx + 1]
    r = der[idx + 2 : idx + 2 + r_len]
    idx += 2 + r_len
    s_len = der[idx + 1]
    s = der[idx + 2 : idx + 2 + s_len]
    return r.lstrip(b"\x00").rjust(32, b"\x00") + s.lstrip(b"\x00").rjust(32, b"\x00")


def make_jwt(key_id: str, issuer_id: str, key_path: str) -> str:
    now = int(time.time())
    header = b64url(json.dumps({"alg": "ES256", "kid": key_id, "typ": "JWT"}, separators=(",", ":")).encode())
    payload = b64url(json.dumps({"iss": issuer_id, "iat": now - 10, "exp": now + 900, "aud": "appstoreconnect-v1"}, separators=(",", ":")).encode())
    signing_input = f"{header}.{payload}".encode()
    sig_der = subprocess.run(["openssl", "dgst", "-sha256", "-sign", key_path], input=signing_input, capture_output=True, check=True).stdout
    return f"{header}.{payload}.{b64url(der_to_raw_es256(sig_der))}"


class ASCClient:
    def __init__(self, token: str):
        self.token = token

    def req(self, method: str, path: str, body=None):
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = urllib.request.Request(
            "https://api.appstoreconnect.apple.com" + path,
            data=data,
            method=method,
            headers={"Authorization": f"Bearer {self.token}", "Content-Type": "application/json"},
        )
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                raw = resp.read().decode("utf-8")
                return json.loads(raw) if raw else {"ok": True}
        except urllib.error.HTTPError as e:
            detail = e.read().decode("utf-8", errors="replace")
            raise RuntimeError(f"{method} {path} -> HTTP {e.code}: {detail}")


def upload_screenshot_file(client: ASCClient, screenshot_set_id: str, file_path: Path):
    data = file_path.read_bytes()
    md5_hex = hashlib.md5(data).hexdigest()
    reserve = client.req("POST", "/v1/appScreenshots", {
        "data": {
            "type": "appScreenshots",
            "attributes": {"fileSize": len(data), "fileName": file_path.name},
            "relationships": {
                "appScreenshotSet": {"data": {"type": "appScreenshotSets", "id": screenshot_set_id}}
            },
        }
    })
    ss_id = reserve["data"]["id"]
    for op in reserve["data"]["attributes"]["uploadOperations"]:
        chunk = data[op["offset"] : op["offset"] + op["length"]]
        headers = {h["name"]: h["value"] for h in op["requestHeaders"]}
        req = urllib.request.Request(op["url"], data=chunk, method=op["method"], headers=headers)
        with urllib.request.urlopen(req, timeout=60) as r:
            r.read()
    client.req("PATCH", f"/v1/appScreenshots/{ss_id}", {
        "data": {
            "type": "appScreenshots",
            "id": ss_id,
            "attributes": {"uploaded": True, "sourceFileChecksum": md5_hex},
        }
    })


def auto_discover_credentials():
    key_id = os.environ.get("ASC_KEY_ID", "")
    issuer_id = os.environ.get("ASC_ISSUER_ID", "")
    key_path = os.path.expanduser(os.environ.get("ASC_KEY_PATH", ""))

    if not issuer_id:
        env_file = Path.home() / ".config/apple-signing/macos-dev-id.env"
        if env_file.is_file():
            import re
            for line in env_file.read_text(encoding="utf-8", errors="ignore").splitlines():
                m = re.match(r'^(?:export\s+)?[A-Z0-9_]*ISSUER[A-Z0-9_]*=["\']?([0-9a-fA-F-]{36})["\']?', line.strip())
                if m:
                    issuer_id = m.group(1)
                    break

    if key_id and issuer_id and key_path and os.path.exists(key_path):
        return key_id, issuer_id, key_path

    if issuer_id:
        candidates = sorted(
            list((Path.home() / ".config/pebble").glob("AuthKey_*.p8"))
            + list((Path.home() / ".config/apple-signing").glob("AuthKey_*.p8")),
            key=lambda p: p.stat().st_mtime,
            reverse=True,
        )
        for p8 in candidates:
            kid = p8.stem.replace("AuthKey_", "")
            try:
                tok = make_jwt(kid, issuer_id, str(p8))
                c = ASCClient(tok)
                c.req("GET", "/v1/apps?limit=1")
                return kid, issuer_id, str(p8)
            except Exception:
                continue

    return key_id, issuer_id, key_path


BLOCKING_REVIEW_STATES = {
    "WAITING_FOR_REVIEW",
    "IN_REVIEW",
    "PENDING_DEVELOPER_RELEASE",
    "PROCESSING_FOR_APP_STORE",
    "PENDING_APPLE_RELEASE",
    "IN_BETA_REVIEW",
}

EDITABLE_VERSION_STATES = {
    "PREPARE_FOR_SUBMISSION",
    "DEVELOPER_REJECTED",
    "REJECTED",
    "METADATA_REJECTED",
    "INVALID_BINARY",
    "WAITING_FOR_EXPORT_COMPLIANCE",
}


def _semver_key(raw: str):
    parts = (raw or "0.0.0").split("-")[0].split(".")
    nums = []
    for p in parts[:3]:
        nums.append(int(p) if p.isdigit() else 0)
    while len(nums) < 3:
        nums.append(0)
    return tuple(nums)


def _default_whats_new(locale: str, version: str, meta: dict) -> str:
    loc_meta = (meta.get("localizations") or {}).get(locale) or {}
    configured = (loc_meta.get("whatsNew") or "").strip()
    if configured:
        return configured
    if (locale or "").lower().startswith("zh"):
        return f"版本 {version} 更新：包含最新功能优化、性能改进与稳定性修复。"
    return f"Version {version}: Latest improvements, performance optimizations, and bug fixes."


def submit_if_idle(client: ASCClient, aid: str, meta: dict, dry_run: bool = False):
    """Submit the latest valid iOS TestFlight build if newer than live and no review is active."""
    vers_resp = client.req(
        "GET",
        f"/v1/apps/{aid}/appStoreVersions?filter[platform]=IOS&include=build&limit=50",
    )
    builds_by_id = {
        x["id"]: x["attributes"]
        for x in vers_resp.get("included", [])
        if x["type"] == "builds"
    }
    versions = vers_resp.get("data", [])

    for v in versions:
        st = v["attributes"].get("appStoreState")
        if st in BLOCKING_REVIEW_STATES:
            print(f"SKIP: App Store version {v['attributes'].get('versionString')} is already in state {st}.")
            return

    live_ver = next(
        (v for v in versions if v["attributes"].get("appStoreState") == "READY_FOR_SALE"),
        None,
    )
    live_mver = live_ver["attributes"].get("versionString") if live_ver else None
    live_build_num = None
    if live_ver:
        live_bid = ((live_ver.get("relationships", {}).get("build") or {}).get("data") or {}).get("id")
        live_build_num = builds_by_id.get(live_bid, {}).get("version") if live_bid else None

    builds_resp = client.req(
        "GET",
        f"/v1/builds?filter[app]={aid}&sort=-uploadedDate&limit=20&include=preReleaseVersion",
    )
    pre_map = {
        x["id"]: x["attributes"]
        for x in builds_resp.get("included", [])
        if x["type"] == "preReleaseVersions"
    }
    candidate = None
    for b in builds_resp.get("data", []):
        ba = b["attributes"]
        pr_id = ((b.get("relationships", {}).get("preReleaseVersion") or {}).get("data") or {}).get("id")
        pr = pre_map.get(pr_id, {})
        if pr.get("platform") == "IOS" and ba.get("processingState") == "VALID" and not ba.get("expired"):
            candidate = (b["id"], ba, pr.get("version") or "")
            break

    if not candidate:
        print("SKIP: No valid, non-expired iOS TestFlight build found.")
        return

    cand_bid, cand_attrs, cand_mver = candidate
    cand_bnum = cand_attrs.get("version")
    if not cand_mver:
        print(f"SKIP: Latest valid build ({cand_bnum}) has no marketing version.")
        return

    if live_mver and _semver_key(cand_mver) <= _semver_key(live_mver):
        print(
            f"SKIP: Latest valid TestFlight build {cand_mver} ({cand_bnum}) is not newer than "
            f"live READY_FOR_SALE {live_mver} ({live_build_num})."
        )
        return

    target_ver = next(
        (
            v
            for v in versions
            if v["attributes"].get("appStoreState") in EDITABLE_VERSION_STATES
            and v["attributes"].get("versionString") == cand_mver
        ),
        None,
    )
    if target_ver is None:
        target_ver = next(
            (v for v in versions if v["attributes"].get("appStoreState") in EDITABLE_VERSION_STATES),
            None,
        )

    action_desc = (
        f"reuse editable version {target_ver['id']} ({target_ver['attributes'].get('versionString')} -> {cand_mver})"
        if target_ver
        else f"create new IOS appStoreVersion {cand_mver}"
    )
    if dry_run:
        print(
            f"DRY-RUN: Would {action_desc}, set releaseType=AFTER_APPROVAL, "
            f"attach build {cand_mver} ({cand_bnum}, id={cand_bid}), and submit for review. "
            f"(live={live_mver} build={live_build_num})"
        )
        return

    if cand_attrs.get("usesNonExemptEncryption") is None:
        client.req("PATCH", f"/v1/builds/{cand_bid}", {
            "data": {"type": "builds", "id": cand_bid, "attributes": {"usesNonExemptEncryption": False}}
        })

    if target_ver is None:
        attrs = {"platform": "IOS", "versionString": cand_mver, "releaseType": "AFTER_APPROVAL"}
        if meta.get("copyright"):
            attrs["copyright"] = meta["copyright"]
        created = client.req("POST", "/v1/appStoreVersions", {
            "data": {
                "type": "appStoreVersions",
                "attributes": attrs,
                "relationships": {"app": {"data": {"type": "apps", "id": aid}}},
            }
        })
        ver_id = created["data"]["id"]
        print(f"OK: Created AppStoreVersion {cand_mver} ({ver_id}) with releaseType=AFTER_APPROVAL")
    else:
        ver_id = target_ver["id"]
        client.req("PATCH", f"/v1/appStoreVersions/{ver_id}", {
            "data": {
                "type": "appStoreVersions",
                "id": ver_id,
                "attributes": {"versionString": cand_mver, "releaseType": "AFTER_APPROVAL"},
            }
        })
        print(f"OK: Updated editable AppStoreVersion {ver_id} -> {cand_mver} (AFTER_APPROVAL)")

    client.req("PATCH", f"/v1/appStoreVersions/{ver_id}/relationships/build", {
        "data": {"type": "builds", "id": cand_bid}
    })
    print(f"OK: Attached Build {cand_mver} ({cand_bnum}) to AppStoreVersion {ver_id}")

    prev_mver = target_ver["attributes"].get("versionString") if target_ver else None
    if live_ver is not None:
        locs_resp = client.req(
            "GET",
            f"/v1/appStoreVersions/{ver_id}/appStoreVersionLocalizations?limit=50",
        )
        for loc in locs_resp.get("data", []):
            loc_attrs = loc.get("attributes") or {}
            cur_whats_new = (loc_attrs.get("whatsNew") or "").strip()
            stale_prev = bool(prev_mver and prev_mver != cand_mver and prev_mver in cur_whats_new)
            if cur_whats_new and not stale_prev:
                continue
            loc_id = loc["id"]
            locale = loc_attrs.get("locale") or ""
            whats_new = _default_whats_new(locale, cand_mver, meta)
            client.req("PATCH", f"/v1/appStoreVersionLocalizations/{loc_id}", {
                "data": {
                    "type": "appStoreVersionLocalizations",
                    "id": loc_id,
                    "attributes": {"whatsNew": whats_new},
                }
            })
            print(f"OK: Set whatsNew for AppStoreVersionLocalization {locale} ({loc_id})")

    subs_resp = client.req(
        "GET",
        f"/v1/apps/{aid}/reviewSubmissions?filter[platform]=IOS&limit=20",
    )
    open_sub = next(
        (
            s
            for s in subs_resp.get("data", [])
            if (s.get("attributes") or {}).get("state") in {"READY_FOR_REVIEW", "UNRESOLVED_ISSUES"}
        ),
        None,
    )
    if open_sub is not None:
        sub_id = open_sub["id"]
        print(f"OK: Reusing open ReviewSubmission {sub_id} (state={open_sub['attributes'].get('state')})")
    else:
        sub = client.req("POST", "/v1/reviewSubmissions", {
            "data": {
                "type": "reviewSubmissions",
                "attributes": {"platform": "IOS"},
                "relationships": {"app": {"data": {"type": "apps", "id": aid}}},
            }
        })
        sub_id = sub["data"]["id"]

    existing_items = client.req("GET", f"/v1/reviewSubmissions/{sub_id}/items?include=appStoreVersion&limit=50")
    has_ver_item = False
    for item in existing_items.get("data", []):
        item_ver_id = (((item.get("relationships") or {}).get("appStoreVersion") or {}).get("data") or {}).get("id")
        if item_ver_id == ver_id:
            has_ver_item = True
        if (item.get("attributes") or {}).get("state") == "REJECTED":
            client.req("PATCH", f"/v1/reviewSubmissionItems/{item['id']}", {
                "data": {
                    "type": "reviewSubmissionItems",
                    "id": item["id"],
                    "attributes": {"resolved": True},
                }
            })
            print(f"OK: Resolved previously REJECTED ReviewSubmissionItem {item['id']}")
    if not has_ver_item:
        client.req("POST", "/v1/reviewSubmissionItems", {
            "data": {
                "type": "reviewSubmissionItems",
                "relationships": {
                    "reviewSubmission": {"data": {"type": "reviewSubmissions", "id": sub_id}},
                    "appStoreVersion": {"data": {"type": "appStoreVersions", "id": ver_id}},
                },
            }
        })
    client.req("PATCH", f"/v1/reviewSubmissions/{sub_id}", {
        "data": {
            "type": "reviewSubmissions",
            "id": sub_id,
            "attributes": {"submitted": True},
        }
    })
    print(f"OK: Submitted AppStoreVersion {cand_mver} (build {cand_bnum}) for review (submission={sub_id})")


def distribute_testflight_public(
    client: ASCClient,
    aid: str,
    meta: dict,
    group_name: str = "Public",
    wait_version: str = "",
    wait_minutes: int = 0,
    dry_run: bool = False,
):
    """Attach the latest valid iOS TestFlight build to the external beta group and submit for Beta App Review."""
    target_mver = wait_version.lstrip("vV").strip()
    groups_resp = client.req("GET", f"/v1/apps/{aid}/betaGroups?limit=50")
    pub_group = next(
        (
            g
            for g in groups_resp.get("data", [])
            if not (g.get("attributes") or {}).get("isInternalGroup")
            and (g.get("attributes") or {}).get("name") == group_name
        ),
        None,
    )
    if not pub_group:
        raise RuntimeError(f"External TestFlight beta group '{group_name}' not found for app {aid}.")
    pub_gid = pub_group["id"]

    deadline = time.time() + max(0, wait_minutes) * 60
    candidate = None
    while True:
        builds_resp = client.req(
            "GET",
            f"/v1/builds?filter[app]={aid}&sort=-uploadedDate&limit=20"
            "&include=preReleaseVersion,betaGroups,buildBetaDetail,betaAppReviewSubmission",
        )
        inc = {(x["type"], x["id"]): x["attributes"] for x in builds_resp.get("included", [])}
        valid_ios = []
        for b in builds_resp.get("data", []):
            ba = b["attributes"]
            rels = b.get("relationships", {})
            pr_id = ((rels.get("preReleaseVersion") or {}).get("data") or {}).get("id")
            pr = inc.get(("preReleaseVersions", pr_id), {})
            if pr.get("platform") == "IOS" and ba.get("processingState") == "VALID" and not ba.get("expired"):
                valid_ios.append((b, ba, pr.get("version") or "", rels, inc))

        if target_mver:
            matched = next((x for x in valid_ios if x[2] == target_mver), None)
            if matched:
                candidate = matched
                break
            if time.time() < deadline:
                print(f"Waiting for VALID iOS build {target_mver} to finish processing...")
                time.sleep(45)
                continue
            print(f"WARN: Timed out waiting for build {target_mver}; falling back to latest VALID iOS build.")

        if valid_ios:
            candidate = valid_ios[0]
        break

    if not candidate:
        print("SKIP: No valid, non-expired iOS TestFlight build found.")
        return

    b_obj, ba, cand_mver, rels, inc = candidate
    bid = b_obj["id"]
    bnum = ba.get("version")
    bbd_id = ((rels.get("buildBetaDetail") or {}).get("data") or {}).get("id")
    ext_state = inc.get(("buildBetaDetails", bbd_id), {}).get("externalBuildState")
    bar_id = ((rels.get("betaAppReviewSubmission") or {}).get("data") or {}).get("id")
    bar_state = inc.get(("betaAppReviewSubmissions", bar_id), {}).get("betaReviewState") if bar_id else None
    attached_gids = {g["id"] for g in (rels.get("betaGroups") or {}).get("data", [])}

    # Ensure internal testing groups (exempt from Beta App Review) also receive the latest build immediately.
    for ig in groups_resp.get("data", []):
        if (ig.get("attributes") or {}).get("isInternalGroup"):
            ig_id = ig["id"]
            if ig_id not in attached_gids:
                if dry_run:
                    print(f"DRY-RUN: Would also attach build {cand_mver} ({bnum}) to internal group '{ig['attributes'].get('name')}'")
                else:
                    if ba.get("usesNonExemptEncryption") is None:
                        client.req("PATCH", f"/v1/builds/{bid}", {
                            "data": {"type": "builds", "id": bid, "attributes": {"usesNonExemptEncryption": False}}
                        })
                    client.req("POST", f"/v1/betaGroups/{ig_id}/relationships/builds", {
                        "data": [{"type": "builds", "id": bid}]
                    })
                    print(f"OK: Attached build {cand_mver} ({bnum}) to internal group '{ig['attributes'].get('name')}' (instant IN_BETA_TESTING)")

    if pub_gid in attached_gids and (
        ext_state in {"IN_BETA_TESTING", "WAITING_FOR_BETA_REVIEW", "IN_BETA_REVIEW", "BETA_APPROVED"}
        or bar_state in {"WAITING_FOR_REVIEW", "IN_REVIEW", "APPROVED"}
    ):
        print(
            f"SKIP: Latest valid build {cand_mver} ({bnum}) is already in '{group_name}' "
            f"(ext={ext_state}, betaReview={bar_state})."
        )
        return

    if dry_run:
        print(
            f"DRY-RUN: Would distribute build {cand_mver} ({bnum}, id={bid}) to '{group_name}' "
            f"(ext={ext_state}, betaReview={bar_state})."
        )
        return

    if ba.get("usesNonExemptEncryption") is None:
        client.req("PATCH", f"/v1/builds/{bid}", {
            "data": {"type": "builds", "id": bid, "attributes": {"usesNonExemptEncryption": False}}
        })

    locs = client.req("GET", f"/v1/builds/{bid}/betaBuildLocalizations?limit=20").get("data", [])
    existing_locs = {l["attributes"]["locale"]: l["id"] for l in locs}
    for locale in ("en-US", "zh-Hans"):
        whats_new = _default_whats_new(locale, cand_mver, meta)
        if locale in existing_locs:
            client.req("PATCH", f"/v1/betaBuildLocalizations/{existing_locs[locale]}", {
                "data": {"type": "betaBuildLocalizations", "id": existing_locs[locale], "attributes": {"whatsNew": whats_new}}
            })
        else:
            client.req("POST", "/v1/betaBuildLocalizations", {
                "data": {
                    "type": "betaBuildLocalizations",
                    "attributes": {"locale": locale, "whatsNew": whats_new},
                    "relationships": {"build": {"data": {"type": "builds", "id": bid}}},
                }
            })

    if pub_gid not in attached_gids:
        client.req("POST", f"/v1/betaGroups/{pub_gid}/relationships/builds", {
            "data": [{"type": "builds", "id": bid}]
        })
        print(f"OK: Attached build {cand_mver} ({bnum}) to TestFlight group '{group_name}'")

    if not bar_id and ext_state not in {"IN_BETA_TESTING", "BETA_APPROVED"}:
        try:
            sub = client.req("POST", "/v1/betaAppReviewSubmissions", {
                "data": {
                    "type": "betaAppReviewSubmissions",
                    "relationships": {"build": {"data": {"type": "builds", "id": bid}}},
                }
            })
            print(f"OK: Submitted build {cand_mver} ({bnum}) for Beta App Review ({sub['data']['attributes'].get('betaReviewState')})")
        except RuntimeError as e:
            if "HTTP 409" in str(e):
                print(f"INFO: Beta App Review not required or already queued for {cand_mver} ({bnum}).")
            else:
                raise


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--metadata", default=str(Path(__file__).parent / "metadata.json"))
    parser.add_argument("--screenshots-dir", default="")
    parser.add_argument("--screenshots-only", action="store_true")
    parser.add_argument("--check-only", action="store_true")
    parser.add_argument("--attach-latest-build", action="store_true")
    parser.add_argument("--submit-if-idle", action="store_true")
    parser.add_argument("--distribute-testflight-public", action="store_true")
    parser.add_argument("--beta-group", default="Public")
    parser.add_argument("--wait-version", default="")
    parser.add_argument("--wait-minutes", type=int, default=0)
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--set-version", default="")
    args = parser.parse_args()

    key_id, issuer_id, key_path = auto_discover_credentials()
    if not (key_id and issuer_id and key_path and os.path.exists(key_path)):
        sys.exit("Error: set ASC_KEY_ID, ASC_ISSUER_ID, and ASC_KEY_PATH (App Manager / Admin role key).")

    meta = json.loads(Path(args.metadata).read_text(encoding="utf-8"))
    aid = meta["appId"]
    client = ASCClient(make_jwt(key_id, issuer_id, key_path))
    print(f"Authenticated with ASC key {key_id} for appId={aid}")

    if args.submit_if_idle:
        submit_if_idle(client, aid, meta, dry_run=args.dry_run)
        return

    if args.distribute_testflight_public:
        distribute_testflight_public(
            client,
            aid,
            meta,
            group_name=args.beta_group,
            wait_version=args.wait_version,
            wait_minutes=args.wait_minutes,
            dry_run=args.dry_run,
        )
        return

    if args.check_only:
        vers = client.req("GET", f"/v1/apps/{aid}/appStoreVersions?include=appStoreVersionLocalizations,build")
        builds_by_id = {x["id"]: x["attributes"] for x in vers.get("included", []) if x["type"] == "builds"}
        locs_by_id = {x["id"]: x["attributes"] for x in vers.get("included", []) if x["type"] == "appStoreVersionLocalizations"}
        for v in vers.get("data", []):
            at = v["attributes"]
            bid = ((v.get("relationships", {}).get("build") or {}).get("data") or {}).get("id")
            binfo = builds_by_id.get(bid, {}).get("version") if bid else None
            print(f"Version: {v['id']} {at.get('platform')} {at.get('versionString')} {at.get('appStoreState')} (build={binfo})")
            for lref in (v.get("relationships", {}).get("appStoreVersionLocalizations") or {}).get("data", []):
                lid = lref["id"]
                loc = locs_by_id.get(lid, {}).get("locale")
                sets_r = client.req("GET", f"/v1/appStoreVersionLocalizations/{lid}/appScreenshotSets?include=appScreenshots")
                ss_states = {x["id"]: (x["attributes"].get("assetDeliveryState") or {}).get("state") for x in sets_r.get("included", []) if x["type"] == "appScreenshots"}
                summary = [
                    (
                        s["attributes"]["screenshotDisplayType"],
                        len(s.get("relationships", {}).get("appScreenshots", {}).get("data", [])),
                        list({ss_states.get(d["id"]) for d in s.get("relationships", {}).get("appScreenshots", {}).get("data", [])}),
                    )
                    for s in sets_r.get("data", [])
                ]
                print(f"  Localization {loc} ({lid}): {summary}")
        return

    if not args.screenshots_only:
        # 0. Content Rights Declaration & Primary Locale
        app_attrs = {
            "contentRightsDeclaration": meta.get("contentRightsDeclaration", "DOES_NOT_USE_THIRD_PARTY_CONTENT"),
        }
        if meta.get("primaryLocale"):
            app_attrs["primaryLocale"] = meta["primaryLocale"]
        client.req("PATCH", f"/v1/apps/{aid}", {
            "data": {
                "type": "apps",
                "id": aid,
                "attributes": app_attrs,
            }
        })
        print("OK: Content Rights Declaration & Primary Locale updated")

        # 1. AppInfo & categories & age rating
        infos = client.req("GET", f"/v1/apps/{aid}/appInfos?include=appInfoLocalizations")
        app_info_id = infos["data"][0]["id"]
        existing_info_locs = {
            i["attributes"]["locale"]: i["id"]
            for i in infos.get("included", [])
            if i["type"] == "appInfoLocalizations"
        }
        client.req("PATCH", f"/v1/appInfos/{app_info_id}", {
            "data": {
                "type": "appInfos",
                "id": app_info_id,
                "relationships": {
                    "primaryCategory": {"data": {"type": "appCategories", "id": meta["primaryCategory"]}},
                    "secondaryCategory": {"data": {"type": "appCategories", "id": meta["secondaryCategory"]}},
                },
            }
        })
        print("OK: Categories updated")

        client.req("PATCH", f"/v1/ageRatingDeclarations/{app_info_id}", {
            "data": {
                "type": "ageRatingDeclarations",
                "id": app_info_id,
                "attributes": {
                    "advertising": False,
                    "ageAssurance": False,
                    "alcoholTobaccoOrDrugUseOrReferences": "NONE",
                    "contests": "NONE",
                    "gambling": False,
                    "gamblingSimulated": "NONE",
                    "gunsOrOtherWeapons": "NONE",
                    "healthOrWellnessTopics": False,
                    "horrorOrFearThemes": "NONE",
                    "lootBox": False,
                    "matureOrSuggestiveThemes": "NONE",
                    "medicalOrTreatmentInformation": "NONE",
                    "messagingAndChat": False,
                    "parentalControls": False,
                    "profanityOrCrudeHumor": "NONE",
                    "sexualContentGraphicAndNudity": "NONE",
                    "sexualContentOrNudity": "NONE",
                    "socialMedia": False,
                    "unrestrictedWebAccess": False,
                    "userGeneratedContent": False,
                    "violenceCartoonOrFantasy": "NONE",
                    "violenceRealistic": "NONE",
                    "violenceRealisticProlongedGraphicOrSadistic": "NONE",
                },
            }
        })
        print("OK: Age rating set to 4+")

        for locale, loc in meta["localizations"].items():
            attrs = {"name": loc["name"], "subtitle": loc["subtitle"], "privacyPolicyUrl": loc["privacyPolicyUrl"]}
            if locale in existing_info_locs:
                client.req("PATCH", f"/v1/appInfoLocalizations/{existing_info_locs[locale]}", {
                    "data": {"type": "appInfoLocalizations", "id": existing_info_locs[locale], "attributes": attrs}
                })
            else:
                client.req("POST", "/v1/appInfoLocalizations", {
                    "data": {
                        "type": "appInfoLocalizations",
                        "attributes": {"locale": locale, **attrs},
                        "relationships": {"appInfo": {"data": {"type": "appInfos", "id": app_info_id}}},
                    }
                })
            print(f"OK: AppInfoLocalization {locale}")

    # 2. App Store Version
    vers = client.req("GET", f"/v1/apps/{aid}/appStoreVersions?filter[platform]=IOS&include=appStoreVersionLocalizations,appStoreReviewDetail")
    ver = vers["data"][0]
    ver_id = ver["id"]
    if not args.screenshots_only and args.set_version and ver["attributes"]["versionString"] != args.set_version:
        client.req("PATCH", f"/v1/appStoreVersions/{ver_id}", {
            "data": {"type": "appStoreVersions", "id": ver_id, "attributes": {"versionString": args.set_version, "copyright": meta["copyright"], "releaseType": "AFTER_APPROVAL"}}
        })
        print(f"OK: Version string updated to {args.set_version}")

    existing_ver_locs = {
        i["attributes"]["locale"]: i["id"]
        for i in vers.get("included", [])
        if i["type"] == "appStoreVersionLocalizations"
    }
    ver_loc_ids = dict(existing_ver_locs)
    if not args.screenshots_only:
        for locale, loc in meta["localizations"].items():
            marketing_url = loc["marketingUrl"]
            attrs = {
                "description": loc["description"],
                "keywords": loc["keywords"],
                "promotionalText": loc["promotionalText"],
                "supportUrl": loc["supportUrl"],
                "marketingUrl": marketing_url,
            }
            if locale in existing_ver_locs:
                lid = existing_ver_locs[locale]
                client.req("PATCH", f"/v1/appStoreVersionLocalizations/{lid}", {
                    "data": {"type": "appStoreVersionLocalizations", "id": lid, "attributes": attrs}
                })
            else:
                res = client.req("POST", "/v1/appStoreVersionLocalizations", {
                    "data": {
                        "type": "appStoreVersionLocalizations",
                        "attributes": {"locale": locale, **attrs},
                        "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": ver_id}}},
                    }
                })
                lid = res["data"]["id"]
            ver_loc_ids[locale] = lid
            print(f"OK: AppStoreVersionLocalization {locale}")

        # 3. Review Detail
        existing_rd = next((i["id"] for i in vers.get("included", []) if i["type"] == "appStoreReviewDetails"), None)
        if existing_rd:
            client.req("PATCH", f"/v1/appStoreReviewDetails/{existing_rd}", {
                "data": {"type": "appStoreReviewDetails", "id": existing_rd, "attributes": meta["reviewDetail"]}
            })
        else:
            client.req("POST", "/v1/appStoreReviewDetails", {
                "data": {
                    "type": "appStoreReviewDetails",
                    "attributes": meta["reviewDetail"],
                    "relationships": {"appStoreVersion": {"data": {"type": "appStoreVersions", "id": ver_id}}},
                }
            })
        print("OK: App Store Review Detail updated")

        # 3b. Free ($0.00) Pricing Schedule & Worldwide (175 Territories) Availability
        try:
            client.req("GET", f"/v1/appPriceSchedules/{aid}")
            print("OK: AppPriceSchedule already configured")
        except Exception:
            pts = client.req("GET", f"/v1/apps/{aid}/appPricePoints?filter[territory]=USA&limit=50")
            free_pt = next((p["id"] for p in pts.get("data", []) if float(p["attributes"].get("customerPrice", "999")) == 0.0), None)
            if free_pt:
                client.req("POST", "/v1/appPriceSchedules", {
                    "data": {
                        "type": "appPriceSchedules",
                        "relationships": {
                            "app": {"data": {"type": "apps", "id": aid}},
                            "baseTerritory": {"data": {"type": "territories", "id": "USA"}},
                            "manualPrices": {"data": [{"type": "appPrices", "id": "${price1}"}]},
                        },
                    },
                    "included": [{
                        "type": "appPrices",
                        "id": "${price1}",
                        "attributes": {"startDate": None},
                        "relationships": {"appPricePoint": {"data": {"type": "appPricePoints", "id": free_pt}}},
                    }],
                })
                print("OK: Created Free ($0.00) AppPriceSchedule")

        excluded_territories = set(meta.get("excludedTerritories") or [])
        avail_new = bool(meta.get("availableInNewTerritories", len(excluded_territories) == 0))
        try:
            client.req("GET", f"/v2/appAvailabilities/{aid}")
            tas = client.req("GET", f"/v2/appAvailabilities/{aid}/territoryAvailabilities?include=territory&limit=200").get("data", [])
            updated_cnt = 0
            for ta in tas:
                tid = ((ta.get("relationships", {}).get("territory") or {}).get("data") or {}).get("id")
                want_avail = tid not in excluded_territories
                if ta["attributes"].get("available") != want_avail:
                    client.req("PATCH", f"/v1/territoryAvailabilities/{ta['id']}", {
                        "data": {
                            "type": "territoryAvailabilities",
                            "id": ta["id"],
                            "attributes": {"available": want_avail},
                        }
                    })
                    updated_cnt += 1
            avail_cnt = sum(1 for ta in tas if (((ta.get("relationships", {}).get("territory") or {}).get("data") or {}).get("id") not in excluded_territories))
            print(f"OK: Verified AppAvailability ({avail_cnt}/{len(tas)} available, excluded={sorted(excluded_territories)}, patched={updated_cnt})")
        except Exception:
            terrs = client.req("GET", "/v1/territories?limit=200")["data"]
            inc, rel_data = [], []
            avail_cnt = 0
            for idx, t in enumerate(terrs):
                local_id = f"${{ta{idx}}}"
                want_avail = t["id"] not in excluded_territories
                if want_avail:
                    avail_cnt += 1
                rel_data.append({"type": "territoryAvailabilities", "id": local_id})
                inc.append({
                    "type": "territoryAvailabilities",
                    "id": local_id,
                    "attributes": {"available": want_avail},
                    "relationships": {"territory": {"data": {"type": "territories", "id": t["id"]}}},
                })
            client.req("POST", "/v2/appAvailabilities", {
                "data": {
                    "type": "appAvailabilities",
                    "attributes": {"availableInNewTerritories": avail_new},
                    "relationships": {
                        "app": {"data": {"type": "apps", "id": aid}},
                        "territoryAvailabilities": {"data": rel_data},
                    },
                },
                "included": inc,
            })
            print(f"OK: Created AppAvailability ({avail_cnt}/{len(terrs)} territories available, excluded={sorted(excluded_territories)})")

    if args.attach_latest_build:
        builds = client.req("GET", f"/v1/builds?filter[app]={aid}&sort=-uploadedDate&limit=5&include=preReleaseVersion")
        pre_map = {x["id"]: x["attributes"] for x in builds.get("included", []) if x["type"] == "preReleaseVersions"}
        for b in builds.get("data", []):
            ba = b["attributes"]
            pr_id = ((b.get("relationships", {}).get("preReleaseVersion") or {}).get("data") or {}).get("id")
            pr = pre_map.get(pr_id, {})
            if pr.get("platform") == "IOS" and ba.get("processingState") == "VALID" and not ba.get("expired"):
                bid = b["id"]
                if ba.get("usesNonExemptEncryption") is None:
                    client.req("PATCH", f"/v1/builds/{bid}", {
                        "data": {"type": "builds", "id": bid, "attributes": {"usesNonExemptEncryption": False}}
                    })
                mver = pr.get("version")
                if mver:
                    client.req("PATCH", f"/v1/appStoreVersions/{ver_id}", {
                        "data": {"type": "appStoreVersions", "id": ver_id, "attributes": {"versionString": mver, "releaseType": "AFTER_APPROVAL"}}
                    })
                client.req("PATCH", f"/v1/appStoreVersions/{ver_id}/relationships/build", {
                    "data": {"type": "builds", "id": bid}
                })
                print(f"OK: Attached Build {mver} ({ba.get('version')}) to AppStoreVersion")
                break

    # 4. Screenshots (optional)
    if args.screenshots_dir:
        base = Path(args.screenshots_dir)
        mapping = {
            "iphone-pro": "APP_IPHONE_67",
            "ipad-11-landscape": "APP_IPAD_PRO_3GEN_129",
        }
        uploaded_sets = []
        for locale, lid in sorted(ver_loc_ids.items()):
            sets_resp = client.req("GET", f"/v1/appStoreVersionLocalizations/{lid}/appScreenshotSets")
            existing_sets = {s["attributes"]["screenshotDisplayType"]: s["id"] for s in sets_resp.get("data", [])}
            for folder, display_type in mapping.items():
                folder_path = base / locale / folder
                if not folder_path.is_dir():
                    continue
                pngs = sorted(folder_path.glob("*.png"))
                if not pngs:
                    continue
                if display_type in existing_sets:
                    set_id = existing_sets[display_type]
                    old_ss = client.req("GET", f"/v1/appScreenshotSets/{set_id}/appScreenshots")
                    for item in old_ss.get("data", []):
                        client.req("DELETE", f"/v1/appScreenshots/{item['id']}")
                        print(f"Deleted old screenshot {item['id']} ({item['attributes'].get('fileName')}) from {locale}/{display_type}")
                else:
                    set_id = client.req("POST", "/v1/appScreenshotSets", {
                        "data": {
                            "type": "appScreenshotSets",
                            "attributes": {"screenshotDisplayType": display_type},
                            "relationships": {"appStoreVersionLocalization": {"data": {"type": "appStoreVersionLocalizations", "id": lid}}},
                        }
                    })["data"]["id"]
                for png in pngs:
                    upload_screenshot_file(client, set_id, png)
                    print(f"OK: Uploaded {locale}/{folder}/{png.name} -> {display_type}")
                uploaded_sets.append((locale, display_type, set_id, len(pngs)))

        # Wait & verify all uploaded screenshots reach COMPLETE
        for round_idx in range(15):
            pending = 0
            failed = []
            for locale, display_type, set_id, expected_n in uploaded_sets:
                cur = client.req("GET", f"/v1/appScreenshotSets/{set_id}/appScreenshots")
                for item in cur.get("data", []):
                    st = (item["attributes"].get("assetDeliveryState") or {}).get("state", "UNKNOWN")
                    if st == "FAILED":
                        errs = (item["attributes"].get("assetDeliveryState") or {}).get("errors", [])
                        failed.append((locale, display_type, item["attributes"].get("fileName"), errs))
                    elif st != "COMPLETE":
                        pending += 1
            if failed:
                raise RuntimeError(f"ASC screenshot processing FAILED: {failed}")
            if pending == 0:
                print("VERIFIED: All uploaded App Store Connect screenshots reached COMPLETE!")
                break
            print(f"Waiting for ASC image processing ({pending} pending)...")
            time.sleep(3)

        # Also sync MAC_OS AppStoreVersion screenshots (APP_DESKTOP) if a MAC_OS version exists
        mac_vers = client.req("GET", f"/v1/apps/{aid}/appStoreVersions?filter[platform]=MAC_OS&include=appStoreVersionLocalizations")
        if mac_vers.get("data"):
            mac_locs = {
                i["attributes"]["locale"]: i["id"]
                for i in mac_vers.get("included", [])
                if i["type"] == "appStoreVersionLocalizations"
            }
            for locale, lid in sorted(mac_locs.items()):
                folder_path = base / locale / "macos"
                if not folder_path.is_dir():
                    continue
                pngs = sorted(folder_path.glob("*.png"))
                if not pngs:
                    continue
                sets_resp = client.req("GET", f"/v1/appStoreVersionLocalizations/{lid}/appScreenshotSets")
                existing_sets = {s["attributes"]["screenshotDisplayType"]: s["id"] for s in sets_resp.get("data", [])}
                display_type = "APP_DESKTOP"
                if display_type in existing_sets:
                    set_id = existing_sets[display_type]
                    old_ss = client.req("GET", f"/v1/appScreenshotSets/{set_id}/appScreenshots")
                    for item in old_ss.get("data", []):
                        client.req("DELETE", f"/v1/appScreenshots/{item['id']}")
                else:
                    set_id = client.req("POST", "/v1/appScreenshotSets", {
                        "data": {
                            "type": "appScreenshotSets",
                            "attributes": {"screenshotDisplayType": display_type},
                            "relationships": {"appStoreVersionLocalization": {"data": {"type": "appStoreVersionLocalizations", "id": lid}}},
                        }
                    })["data"]["id"]
                for png in pngs:
                    upload_screenshot_file(client, set_id, png)
                    print(f"OK: Uploaded MAC_OS {locale}/macos/{png.name} -> {display_type}")

    print("ALL DONE!")


if __name__ == "__main__":
    main()
