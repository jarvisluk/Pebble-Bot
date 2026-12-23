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


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--metadata", default=str(Path(__file__).parent / "metadata.json"))
    parser.add_argument("--screenshots-dir", default="")
    parser.add_argument("--screenshots-only", action="store_true")
    parser.add_argument("--check-only", action="store_true")
    parser.add_argument("--attach-latest-build", action="store_true")
    parser.add_argument("--set-version", default="")
    args = parser.parse_args()

    key_id, issuer_id, key_path = auto_discover_credentials()
    if not (key_id and issuer_id and key_path and os.path.exists(key_path)):
        sys.exit("Error: set ASC_KEY_ID, ASC_ISSUER_ID, and ASC_KEY_PATH (App Manager / Admin role key).")

    meta = json.loads(Path(args.metadata).read_text(encoding="utf-8"))
    aid = meta["appId"]
    client = ASCClient(make_jwt(key_id, issuer_id, key_path))
    print(f"Authenticated with ASC key {key_id} for appId={aid}")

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
