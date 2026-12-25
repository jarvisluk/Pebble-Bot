#!/usr/bin/env python3
# GENERATED FROM pebble-kit/tooling/sync_i18n.py
# DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-tooling.sh to update.
"""Validate canonical i18n/*.json and generate/verify client dictionaries.

Supports --check and --write across configurable locales (defaults to 9 locales:
en, zh-CN, zh-TW, ja, ko, ru, es, fr, de).
Keeps Web lazy-loadable .ts modules, Apple strings-<locale>.json resources, and
Android per-locale Kotlin dictionaries strictly synchronized with i18n/<locale>.json.
"""
from __future__ import annotations

import argparse
from collections.abc import Sequence
import json
import os
import re
import sys
from pathlib import Path

ROOT_DEFAULT = Path(__file__).resolve().parent.parent
PLATFORMS: tuple[str, ...] = ("web", "apple", "android")
DEFAULT_LOCALES: tuple[str, ...] = (
    "en",
    "zh-CN",
    "zh-TW",
    "ja",
    "ko",
    "ru",
    "es",
    "fr",
    "de",
)

# Repo-parameterized constants (substituted by pebble-kit/scripts/sync-tooling.sh).
# BEGIN REPO CONFIG
LOCALES: tuple[str, ...] = DEFAULT_LOCALES
SCOPE_PLATFORMS: dict[str, tuple[str, ...]] = {
    "shared": ("web", "apple", "android"),
    "native": ("apple", "android"),
    "web_apple": ("web", "apple"),
    "web_android": ("web", "android"),
    "web": ("web",),
    "apple": ("apple",),
    "android": ("android",),
}
WEB_I18N_DIR = "web/src/lib/i18n"
APPLE_I18N_DIR = "apps/apple/Pebble"
ANDROID_I18N_DIR = "apps/android/app/src/main/java/ai/pebble/android/i18n"
APPLE_LOCALE_FILE_OVERRIDES: dict[str, str] = {"zh-CN": "zh"}
ANDROID_LOCALE_OVERRIDES: dict[str, tuple[str, str]] = {"zh-CN": ("StringsZh.kt", "zhStrings")}
ANDROID_KOTLIN_PACKAGE = "ai.pebble.android.i18n"
KOTLIN_ITEMS_PER_LINE = 80
KOTLIN_BLANK_LINE_AFTER_PKG = False
ALLOW_EMPTY_VALUES = True
DEFAULT_REQUIRE_TARGETS = True
# END REPO CONFIG

REQUIRED_TOP_LEVEL_KEYS: tuple[str, ...] = (*SCOPE_PLATFORMS.keys(), "overrides")
KEY_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
LOCALE_RE = re.compile(r"^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$")


class CanonicalI18nError(ValueError):
    pass


def normalize_locales(locales: Sequence[str] | None) -> tuple[str, ...]:
    raw = LOCALES if locales is None else tuple(locales)
    out: list[str] = []
    seen: set[str] = set()
    for item in raw:
        loc = item.strip()
        if not loc:
            continue
        if not LOCALE_RE.match(loc):
            raise CanonicalI18nError(f"invalid locale tag: {loc!r}")
        if loc in seen:
            raise CanonicalI18nError(f"duplicate locale tag: {loc!r}")
        seen.add(loc)
        out.append(loc)
    if not out:
        raise CanonicalI18nError("at least one locale must be configured")
    return tuple(out)


def source_rel_path(locale: str) -> str:
    return f"i18n/{locale}.json"


def locale_to_ts_ident(locale: str) -> str:
    parts = [p for p in re.split(r"[-_]", locale) if p]
    if not parts:
        raise CanonicalI18nError(f"cannot derive TS identifier from locale {locale!r}")
    head = parts[0].lower()
    tail = [p if p.isupper() else p[:1].upper() + p[1:] for p in parts[1:]]
    return head + "".join(tail)


def locale_to_apple_filename(locale: str) -> str:
    tag = APPLE_LOCALE_FILE_OVERRIDES.get(locale, locale)
    return f"strings-{tag}.json"


def locale_to_android_spec(locale: str) -> tuple[str, str]:
    if locale in ANDROID_LOCALE_OVERRIDES:
        return ANDROID_LOCALE_OVERRIDES[locale]
    camel = locale_to_ts_ident(locale)
    pascal = camel[:1].upper() + camel[1:]
    return f"Strings{pascal}.kt", f"{camel}Strings"


def build_target_specs(locales: Sequence[str] | None = None) -> tuple[tuple[str, str, str, str], ...]:
    active = normalize_locales(locales)
    specs: list[tuple[str, str, str, str]] = []
    for locale in active:
        specs.append(("web", locale, f"{WEB_I18N_DIR}/{locale}.ts", locale_to_ts_ident(locale)))
    for locale in active:
        specs.append(("apple", locale, f"{APPLE_I18N_DIR}/{locale_to_apple_filename(locale)}", ""))
    for locale in active:
        kt_file, kt_val = locale_to_android_spec(locale)
        specs.append(("android", locale, f"{ANDROID_I18N_DIR}/{kt_file}", kt_val))
    return tuple(specs)


SOURCE_REL_PATHS: dict[str, str] = {loc: source_rel_path(loc) for loc in LOCALES}
TARGET_SPECS: tuple[tuple[str, str, str, str], ...] = build_target_specs(LOCALES)


def _load_json_no_duplicates(path: Path) -> object:
    if not path.is_file():
        raise CanonicalI18nError(f"missing canonical file: {path}")

    def _reject_dups(pairs: list[tuple[str, object]]) -> dict[str, object]:
        out: dict[str, object] = {}
        for k, v in pairs:
            if k in out:
                raise CanonicalI18nError(f"{path.name}: duplicate JSON key {k!r}")
            out[k] = v
        return out

    try:
        return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=_reject_dups)
    except CanonicalI18nError:
        raise
    except Exception as exc:
        raise CanonicalI18nError(f"{path.name}: invalid JSON: {exc}") from exc


def _validate_string_map(obj: object, label: str) -> dict[str, str]:
    if not isinstance(obj, dict):
        raise CanonicalI18nError(f"{label}: expected JSON object")
    out: dict[str, str] = {}
    for k, v in obj.items():
        if not isinstance(k, str) or not KEY_RE.match(k):
            raise CanonicalI18nError(f"{label}: invalid i18n key {k!r}")
        if not isinstance(v, str):
            raise CanonicalI18nError(f"{label}.{k}: value must be a string")
        if not ALLOW_EMPTY_VALUES and not v.strip():
            raise CanonicalI18nError(f"{label}.{k}: value must be a non-empty string")
        out[k] = v
    return out


def load_locale(path: Path) -> tuple[dict[str, dict[str, str]], dict[str, dict[str, str]]]:
    data = _load_json_no_duplicates(path)
    if not isinstance(data, dict):
        raise CanonicalI18nError(f"{path.name}: root must be a JSON object")

    got_top = set(data.keys())
    want_top = set(REQUIRED_TOP_LEVEL_KEYS)
    missing_top = sorted(want_top - got_top)
    extra_top = sorted(got_top - want_top)
    if missing_top or extra_top:
        parts = (
            ([f"missing sections {missing_top}"] if missing_top else [])
            + ([f"unknown sections {extra_top}"] if extra_top else [])
        )
        raise CanonicalI18nError(f"{path.name}: {'; '.join(parts)}")

    scopes: dict[str, dict[str, str]] = {}
    key_scope: dict[str, str] = {}
    key_base: dict[str, str] = {}
    for scope in SCOPE_PLATFORMS:
        entries = _validate_string_map(data[scope], f"{path.name}:{scope}")
        for k, v in entries.items():
            if k in key_scope:
                raise CanonicalI18nError(
                    f"{path.name}: key {k!r} defined in multiple scopes ({key_scope[k]!r} and {scope!r})"
                )
            key_scope[k] = scope
            key_base[k] = v
        scopes[scope] = entries

    raw_overrides = data["overrides"]
    if not isinstance(raw_overrides, dict):
        raise CanonicalI18nError(f"{path.name}:overrides: expected JSON object")
    if set(raw_overrides.keys()) != set(PLATFORMS):
        raise CanonicalI18nError(
            f"{path.name}:overrides: expected exact platform keys {list(PLATFORMS)}, got {sorted(raw_overrides.keys())}"
        )

    overrides: dict[str, dict[str, str]] = {}
    overridden_platforms_by_key: dict[str, set[str]] = {}
    for plat in PLATFORMS:
        ov_map = _validate_string_map(raw_overrides[plat], f"{path.name}:overrides.{plat}")
        for k, v in ov_map.items():
            if k not in key_scope:
                raise CanonicalI18nError(
                    f"{path.name}:overrides.{plat}: orphan override for unknown key {k!r}"
                )
            scope = key_scope[k]
            scope_plats = SCOPE_PLATFORMS[scope]
            if len(scope_plats) == 1:
                raise CanonicalI18nError(
                    f"{path.name}:overrides.{plat}: key {k!r} is in single-platform scope {scope!r}; edit it there instead"
                )
            if plat not in scope_plats:
                raise CanonicalI18nError(
                    f"{path.name}:overrides.{plat}: key {k!r} belongs to scope {scope!r} {scope_plats}, which does not include {plat!r}"
                )
            if v == key_base[k]:
                raise CanonicalI18nError(
                    f"{path.name}:overrides.{plat}: redundant override for {k!r} matches base value"
                )
            overridden_platforms_by_key.setdefault(k, set()).add(plat)
        overrides[plat] = ov_map

    for k, ov_plats in sorted(overridden_platforms_by_key.items()):
        scope = key_scope[k]
        if ov_plats == set(SCOPE_PLATFORMS[scope]):
            raise CanonicalI18nError(
                f"{path.name}: key {k!r} in scope {scope!r} has an unused base value (all target platforms override it)"
            )

    resolved: dict[str, dict[str, str]] = {p: {} for p in PLATFORMS}
    for scope, scope_plats in SCOPE_PLATFORMS.items():
        for k, v in scopes[scope].items():
            for plat in scope_plats:
                resolved[plat][k] = v
    for plat in PLATFORMS:
        for k, v in overrides[plat].items():
            resolved[plat][k] = v
    return scopes, resolved


def load_canonical(
    root: Path,
    locales: Sequence[str] | None = None,
) -> dict[str, dict[str, dict[str, str]]]:
    active_locales = normalize_locales(locales)
    scopes_by_locale: dict[str, dict[str, dict[str, str]]] = {}
    resolved_by_locale: dict[str, dict[str, dict[str, str]]] = {}
    for locale in active_locales:
        scopes, resolved = load_locale(root / source_rel_path(locale))
        scopes_by_locale[locale] = scopes
        resolved_by_locale[locale] = resolved

    base_locale = active_locales[0]
    base_rel = source_rel_path(base_locale)
    for other_locale in active_locales[1:]:
        other_rel = source_rel_path(other_locale)
        for scope in SCOPE_PLATFORMS:
            a_keys = set(scopes_by_locale[base_locale][scope].keys())
            b_keys = set(scopes_by_locale[other_locale][scope].keys())
            only_a = sorted(a_keys - b_keys)
            only_b = sorted(b_keys - a_keys)
            if only_a or only_b:
                raise CanonicalI18nError(
                    f"scope {scope!r} key mismatch between {base_rel} and {other_rel}: "
                    f"only in {base_locale}={only_a}, only in {other_locale}={only_b}"
                )
        for plat in PLATFORMS:
            a_resolved = set(resolved_by_locale[base_locale][plat].keys())
            b_resolved = set(resolved_by_locale[other_locale][plat].keys())
            if a_resolved != b_resolved:
                raise CanonicalI18nError(
                    f"resolved {plat!r} key mismatch between {base_rel} and {other_rel}: "
                    f"only in {base_locale}={sorted(a_resolved - b_resolved)}, "
                    f"only in {other_locale}={sorted(b_resolved - a_resolved)}"
                )
    return resolved_by_locale


def escape_ts_single(value: str) -> str:
    out: list[str] = []
    for ch in value:
        code = ord(ch)
        if ch == "\\":
            out.append("\\\\")
        elif ch == "'":
            out.append("\\'")
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\r":
            out.append("\\r")
        elif ch == "\t":
            out.append("\\t")
        elif ch == "\b":
            out.append("\\b")
        elif ch == "\f":
            out.append("\\f")
        elif ch == "\u2028":
            out.append("\\u2028")
        elif ch == "\u2029":
            out.append("\\u2029")
        elif code < 0x20:
            out.append(f"\\u{code:04x}")
        else:
            out.append(ch)
    return "".join(out)


def escape_kotlin_double(value: str) -> str:
    out: list[str] = []
    for ch in value:
        code = ord(ch)
        if ch == "\\":
            out.append("\\\\")
        elif ch == '"':
            out.append('\\"')
        elif ch == "$":
            out.append("\\$")
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\r":
            out.append("\\r")
        elif ch == "\t":
            out.append("\\t")
        elif ch == "\b":
            out.append("\\b")
        elif code < 0x20:
            out.append(f"\\u{code:04x}")
        else:
            out.append(ch)
    return "".join(out)


def render_web_ts(entries: dict[str, str], export_name: str, source_rel: str) -> str:
    lines = [
        f"// Code generated by scripts/sync_i18n.py from {source_rel}. DO NOT EDIT.",
        f"export const {export_name}: Record<string, string> = {{",
        *[f"  {k}: '{escape_ts_single(entries[k])}'," for k in sorted(entries.keys())],
        "};",
        f"export default {export_name};",
    ]
    return "\n".join(lines) + "\n"


def render_apple_json(entries: dict[str, str]) -> str:
    ordered = {k: entries[k] for k in sorted(entries.keys())}
    rendered = json.dumps(ordered, separators=(",", ":"), ensure_ascii=False)
    return rendered.replace("\u2028", "\\u2028").replace("\u2029", "\\u2029") + "\n"


def render_android_kt(entries: dict[str, str], val_name: str, source_rel: str) -> str:
    pkg_sep = "\n\n" if KOTLIN_BLANK_LINE_AFTER_PKG else "\n"
    hdr = (
        f"// Code generated by scripts/sync_i18n.py from {source_rel}. DO NOT EDIT.\n"
        f"package {ANDROID_KOTLIN_PACKAGE}{pkg_sep}"
        f"internal val {val_name}: Map<String, String> = mapOf("
    )
    items = [
        f'    "{k}" to "{escape_kotlin_double(entries[k])}",'
        for k in sorted(entries.keys())
    ]
    if KOTLIN_ITEMS_PER_LINE > 1:
        rows = [
            "".join(items[i : i + KOTLIN_ITEMS_PER_LINE])
            for i in range(0, len(items), KOTLIN_ITEMS_PER_LINE)
        ] or [""]
    else:
        rows = items
    return "\n".join([hdr, *rows, ")"]) + "\n"


def render_all(
    root: Path,
    locales: Sequence[str] | None = None,
) -> dict[str, str]:
    active_locales = normalize_locales(locales)
    resolved = load_canonical(root, locales=active_locales)
    specs = build_target_specs(active_locales)
    rendered: dict[str, str] = {}
    for platform, locale, rel_path, symbol_name in specs:
        entries = resolved[locale][platform]
        source_rel = source_rel_path(locale)
        if platform == "web":
            rendered[rel_path] = render_web_ts(entries, symbol_name, source_rel)
        elif platform == "apple":
            rendered[rel_path] = render_apple_json(entries)
        else:
            rendered[rel_path] = render_android_kt(entries, symbol_name, source_rel)
    return rendered


def write_all(
    root: Path,
    platforms: set[str] | None = None,
    locales: Sequence[str] | None = None,
) -> list[str]:
    active_locales = normalize_locales(locales)
    rendered = render_all(root, locales=active_locales)
    specs = build_target_specs(active_locales)
    changed: list[str] = []
    for platform, _locale, rel_path, _symbol in specs:
        if platforms and platform not in platforms:
            continue
        content = rendered[rel_path]
        abs_path = root / rel_path
        existing = abs_path.read_text(encoding="utf-8") if abs_path.is_file() else None
        if existing != content:
            abs_path.parent.mkdir(parents=True, exist_ok=True)
            tmp = abs_path.with_name(f".{abs_path.name}.tmp.{os.getpid()}")
            tmp.write_text(content, encoding="utf-8")
            os.replace(tmp, abs_path)
            changed.append(rel_path)
    return changed


def _first_diff_summary(actual: str, expected: str) -> str:
    a_lines, e_lines = actual.splitlines(), expected.splitlines()
    for idx in range(min(len(a_lines), len(e_lines))):
        if a_lines[idx] != e_lines[idx]:
            return f"line {idx + 1}: got {a_lines[idx]!r}, want {e_lines[idx]!r}"
    if len(a_lines) != len(e_lines):
        return f"line count differs: got {len(a_lines)}, want {len(e_lines)}"
    return "trailing newline or whitespace differs"


def check_all(
    root: Path,
    require_targets: bool = DEFAULT_REQUIRE_TARGETS,
    locales: Sequence[str] | None = None,
    platforms: set[str] | None = None,
) -> list[str]:
    active_locales = normalize_locales(locales)
    rendered = render_all(root, locales=active_locales)
    specs = build_target_specs(active_locales)
    errors: list[str] = []
    for platform, _locale, rel_path, _symbol in specs:
        if platforms and platform not in platforms:
            continue
        abs_path = root / rel_path
        if not abs_path.is_file():
            if require_targets:
                errors.append(f"{rel_path}: missing generated file")
            continue
        actual = abs_path.read_text(encoding="utf-8")
        expected = rendered[rel_path]
        if actual != expected:
            errors.append(f"{rel_path}: out of sync ({_first_diff_summary(actual, expected)})")
    return errors


def _parse_locales_arg(raw: str | None) -> tuple[str, ...] | None:
    if raw is None:
        return None
    parts = [p.strip() for p in raw.split(",")]
    return normalize_locales(parts)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Validate i18n/*.json and generate/verify Web, Apple, and Android i18n dictionaries."
    )
    parser.add_argument("--root", type=Path, default=ROOT_DEFAULT)
    parser.add_argument(
        "--locales",
        type=str,
        default=None,
        help="Comma-separated list of locales to validate/generate (defaults to configured LOCALES).",
    )
    parser.add_argument(
        "--require-targets",
        action="store_true",
        help="Fail --check if any generated client target file is missing.",
    )
    parser.add_argument(
        "--platform",
        action="append",
        choices=PLATFORMS,
        help="Limit --write or --check to specific platform(s).",
    )
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true")
    mode.add_argument("--write", action="store_true")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    root = args.root.resolve()
    try:
        active_locales = _parse_locales_arg(args.locales) or normalize_locales(None)
        platforms = set(args.platform) if args.platform else None
        if args.write:
            changed = write_all(root, platforms=platforms, locales=active_locales)
            if changed:
                print("Updated i18n files:\n" + "\n".join(f"  - {r}" for r in changed))
            else:
                print("OK: all target i18n files are already up to date.")
            return 0
        if args.check:
            require_targets = args.require_targets or DEFAULT_REQUIRE_TARGETS
            errors = check_all(
                root,
                require_targets=require_targets,
                locales=active_locales,
                platforms=platforms,
            )
            if errors:
                for err in errors:
                    print(f"ERROR: {err}", file=sys.stderr)
                print(
                    "Run 'python3 scripts/sync_i18n.py --write' to regenerate client i18n files.",
                    file=sys.stderr,
                )
                return 1
            specs = build_target_specs(active_locales)
            checked = sum(
                1
                for plat, _l, rel, _s in specs
                if (not platforms or plat in platforms) and (root / rel).is_file()
            )
            print(
                f"OK: {len(active_locales)} canonical locale(s) ({', '.join(active_locales)}) "
                f"are valid and symmetric ({checked} generated client file(s) verified)."
            )
            return 0
    except CanonicalI18nError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
