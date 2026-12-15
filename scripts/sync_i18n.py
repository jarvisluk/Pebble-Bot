#!/usr/bin/env python3
from __future__ import annotations
import argparse, json, os, re, sys
from pathlib import Path

ROOT_DEFAULT = Path(__file__).resolve().parent.parent; PLATFORMS: tuple[str, ...] = ("web", "apple", "android"); LOCALES: tuple[str, ...] = ("en", "zh-CN")
SCOPE_PLATFORMS: dict[str, tuple[str, ...]] = {"shared": ("web", "apple", "android"), "native": ("apple", "android"), "web_apple": ("web", "apple"), "web_android": ("web", "android"), "web": ("web",), "apple": ("apple",), "android": ("android",)}; REQUIRED_TOP_LEVEL_KEYS: tuple[str, ...] = (*SCOPE_PLATFORMS.keys(), "overrides"); KEY_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$"); SOURCE_REL_PATHS: dict[str, str] = {"en": "i18n/en.json", "zh-CN": "i18n/zh-CN.json"}
TARGET_SPECS: tuple[tuple[str, str, str, str], ...] = (("web", "en", "web/src/lib/i18n/en.ts", "en"), ("web", "zh-CN", "web/src/lib/i18n/zh-CN.ts", "zhCN"), ("apple", "en", "apps/apple/Pebble/strings-en.json", ""), ("apple", "zh-CN", "apps/apple/Pebble/strings-zh.json", ""), ("android", "en", "apps/android/app/src/main/java/ai/pebble/android/i18n/StringsEn.kt", "enStrings"), ("android", "zh-CN", "apps/android/app/src/main/java/ai/pebble/android/i18n/StringsZh.kt", "zhStrings"))
class CanonicalI18nError(ValueError): pass
def _load_json_no_duplicates(path: Path) -> object:
    if not path.is_file(): raise CanonicalI18nError(f"missing canonical file: {path}")
    def _reject_dups(pairs: list[tuple[str, object]]) -> dict[str, object]:
        out: dict[str, object] = {}
        for k, v in pairs:
            if k in out: raise CanonicalI18nError(f"{path.name}: duplicate JSON key {k!r}")
            out[k] = v
        return out
    try: return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=_reject_dups)
    except CanonicalI18nError: raise
    except Exception as exc: raise CanonicalI18nError(f"{path.name}: invalid JSON: {exc}") from exc
def _validate_string_map(obj: object, label: str) -> dict[str, str]:
    if not isinstance(obj, dict): raise CanonicalI18nError(f"{label}: expected JSON object")
    out: dict[str, str] = {}
    for k, v in obj.items():
        if not isinstance(k, str) or not KEY_RE.match(k): raise CanonicalI18nError(f"{label}: invalid i18n key {k!r}")
        if not isinstance(v, str): raise CanonicalI18nError(f"{label}.{k}: value must be a string")
        out[k] = v
    return out
def load_locale(path: Path) -> tuple[dict[str, dict[str, str]], dict[str, dict[str, str]]]:
    data = _load_json_no_duplicates(path)
    if not isinstance(data, dict): raise CanonicalI18nError(f"{path.name}: root must be a JSON object")
    got_top, want_top = set(data.keys()), set(REQUIRED_TOP_LEVEL_KEYS); missing_top, extra_top = sorted(want_top - got_top), sorted(got_top - want_top)
    if missing_top or extra_top:
        parts = ([f"missing sections {missing_top}"] if missing_top else []) + ([f"unknown sections {extra_top}"] if extra_top else [])
        raise CanonicalI18nError(f"{path.name}: {'; '.join(parts)}")
    scopes: dict[str, dict[str, str]] = {}; key_scope: dict[str, str] = {}; key_base: dict[str, str] = {}
    for scope in SCOPE_PLATFORMS:
        entries = _validate_string_map(data[scope], f"{path.name}:{scope}")
        for k, v in entries.items():
            if k in key_scope: raise CanonicalI18nError(f"{path.name}: key {k!r} defined in multiple scopes ({key_scope[k]!r} and {scope!r})")
            key_scope[k] = scope; key_base[k] = v
        scopes[scope] = entries
    raw_overrides = data["overrides"]
    if not isinstance(raw_overrides, dict): raise CanonicalI18nError(f"{path.name}:overrides: expected JSON object")
    if set(raw_overrides.keys()) != set(PLATFORMS): raise CanonicalI18nError(f"{path.name}:overrides: expected exact platform keys {list(PLATFORMS)}, got {sorted(raw_overrides.keys())}")
    overrides: dict[str, dict[str, str]] = {}; overridden_platforms_by_key: dict[str, set[str]] = {}
    for plat in PLATFORMS:
        ov_map = _validate_string_map(raw_overrides[plat], f"{path.name}:overrides.{plat}")
        for k, v in ov_map.items():
            if k not in key_scope: raise CanonicalI18nError(f"{path.name}:overrides.{plat}: orphan override for unknown key {k!r}")
            scope = key_scope[k]; scope_plats = SCOPE_PLATFORMS[scope]
            if len(scope_plats) == 1: raise CanonicalI18nError(f"{path.name}:overrides.{plat}: key {k!r} is in single-platform scope {scope!r}; edit it there instead")
            if plat not in scope_plats: raise CanonicalI18nError(f"{path.name}:overrides.{plat}: key {k!r} belongs to scope {scope!r} {scope_plats}, which does not include {plat!r}")
            if v == key_base[k]: raise CanonicalI18nError(f"{path.name}:overrides.{plat}: redundant override for {k!r} matches base value")
            overridden_platforms_by_key.setdefault(k, set()).add(plat)
        overrides[plat] = ov_map
    for k, ov_plats in sorted(overridden_platforms_by_key.items()):
        scope = key_scope[k]
        if ov_plats == set(SCOPE_PLATFORMS[scope]): raise CanonicalI18nError(f"{path.name}: key {k!r} in scope {scope!r} has an unused base value (all target platforms override it)")
    resolved: dict[str, dict[str, str]] = {p: {} for p in PLATFORMS}
    for scope, scope_plats in SCOPE_PLATFORMS.items():
        for k, v in scopes[scope].items():
            for plat in scope_plats: resolved[plat][k] = v
    for plat in PLATFORMS:
        for k, v in overrides[plat].items(): resolved[plat][k] = v
    return scopes, resolved
def load_canonical(root: Path) -> dict[str, dict[str, dict[str, str]]]:
    scopes_by_locale: dict[str, dict[str, dict[str, str]]] = {}; resolved_by_locale: dict[str, dict[str, dict[str, str]]] = {}
    for locale in LOCALES: scopes, resolved = load_locale(root / SOURCE_REL_PATHS[locale]); scopes_by_locale[locale] = scopes; resolved_by_locale[locale] = resolved
    base_locale = LOCALES[0]
    for other_locale in LOCALES[1:]:
        for scope in SCOPE_PLATFORMS:
            a_keys, b_keys = set(scopes_by_locale[base_locale][scope].keys()), set(scopes_by_locale[other_locale][scope].keys()); only_a, only_b = sorted(a_keys - b_keys), sorted(b_keys - a_keys)
            if only_a or only_b: raise CanonicalI18nError(f"scope {scope!r} key mismatch between {SOURCE_REL_PATHS[base_locale]} and {SOURCE_REL_PATHS[other_locale]}: only in {base_locale}={only_a}, only in {other_locale}={only_b}")
    return resolved_by_locale
def escape_ts_single(value: str) -> str:
    out: list[str] = []
    for ch in value:
        code = ord(ch)
        if ch == "\\": out.append("\\\\")
        elif ch == "'": out.append("\\'")
        elif ch == "\n": out.append("\\n")
        elif ch == "\r": out.append("\\r")
        elif ch == "\t": out.append("\\t")
        elif ch == "\b": out.append("\\b")
        elif ch == "\f": out.append("\\f")
        elif ch == "\u2028": out.append("\\u2028")
        elif ch == "\u2029": out.append("\\u2029")
        elif code < 0x20: out.append(f"\\u{code:04x}")
        else: out.append(ch)
    return "".join(out)
def escape_kotlin_double(value: str) -> str:
    out: list[str] = []
    for ch in value:
        code = ord(ch)
        if ch == "\\": out.append("\\\\")
        elif ch == '"': out.append('\\"')
        elif ch == "$": out.append("\\$")
        elif ch == "\n": out.append("\\n")
        elif ch == "\r": out.append("\\r")
        elif ch == "\t": out.append("\\t")
        elif ch == "\b": out.append("\\b")
        elif code < 0x20: out.append(f"\\u{code:04x}")
        else: out.append(ch)
    return "".join(out)
def render_web_ts(entries: dict[str, str], export_name: str, source_rel: str) -> str:
    lines = [f"// Code generated by scripts/sync_i18n.py from {source_rel}. DO NOT EDIT.", f"export const {export_name}: Record<string, string> = {{", *[f"  {k}: '{escape_ts_single(entries[k])}'," for k in sorted(entries.keys())], "};"]
    return "\n".join(lines) + "\n"
def render_apple_json(entries: dict[str, str]) -> str:
    ordered = {k: entries[k] for k in sorted(entries.keys())}; rendered = json.dumps(ordered, separators=(",", ":"), ensure_ascii=False)
    return rendered.replace("\u2028", "\\u2028").replace("\u2029", "\\u2029") + "\n"
def render_android_kt(entries: dict[str, str], val_name: str, source_rel: str) -> str:
    hdr = f"// Code generated by scripts/sync_i18n.py from {source_rel}. DO NOT EDIT.\npackage ai.pebble.android.i18n\ninternal val {val_name}: Map<String, String> = mapOf("
    items = [f'    "{k}" to "{escape_kotlin_double(entries[k])}",' for k in sorted(entries.keys())]
    rows = ["".join(items[i:i + 80]) for i in range(0, len(items), 80)] or [""]
    return "\n".join([hdr, *rows, ")"]) + "\n"
def render_all(root: Path) -> dict[str, str]:
    resolved = load_canonical(root); rendered: dict[str, str] = {}
    for platform, locale, rel_path, symbol_name in TARGET_SPECS:
        entries, source_rel = resolved[locale][platform], SOURCE_REL_PATHS[locale]
        rendered[rel_path] = render_web_ts(entries, symbol_name, source_rel) if platform == "web" else render_apple_json(entries) if platform == "apple" else render_android_kt(entries, symbol_name, source_rel)
    return rendered
def write_all(root: Path) -> list[str]:
    rendered = render_all(root); changed: list[str] = []
    for rel_path, content in rendered.items():
        abs_path = root / rel_path; existing = abs_path.read_text(encoding="utf-8") if abs_path.is_file() else None
        if existing != content:
            abs_path.parent.mkdir(parents=True, exist_ok=True); tmp = abs_path.with_name(f".{abs_path.name}.tmp.{os.getpid()}"); tmp.write_text(content, encoding="utf-8"); os.replace(tmp, abs_path); changed.append(rel_path)
    return changed
def _first_diff_summary(actual: str, expected: str) -> str:
    a_lines, e_lines = actual.splitlines(), expected.splitlines()
    for idx in range(min(len(a_lines), len(e_lines))):
        if a_lines[idx] != e_lines[idx]: return f"line {idx + 1}: got {a_lines[idx]!r}, want {e_lines[idx]!r}"
    return f"line count differs: got {len(a_lines)}, want {len(e_lines)}" if len(a_lines) != len(e_lines) else "trailing newline or whitespace differs"
def check_all(root: Path) -> list[str]:
    rendered = render_all(root); errors: list[str] = []
    for rel_path, expected in rendered.items():
        abs_path = root / rel_path
        if not abs_path.is_file(): errors.append(f"{rel_path}: missing generated file"); continue
        actual = abs_path.read_text(encoding="utf-8")
        if actual != expected: errors.append(f"{rel_path}: out of sync ({_first_diff_summary(actual, expected)})")
    return errors
def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Generate or verify Web, Apple, and Android i18n dictionaries from i18n/*.json."); parser.add_argument("--root", type=Path, default=ROOT_DEFAULT); mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true"); mode.add_argument("--write", action="store_true"); return parser
def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv); root = args.root.resolve()
    try:
        if args.write:
            changed = write_all(root)
            print("Updated i18n files:\n" + "\n".join(f"  - {r}" for r in changed) if changed else "OK: all 6 i18n files are already up to date.")
            return 0
        if args.check:
            errors = check_all(root)
            if errors:
                for err in errors: print(f"ERROR: {err}", file=sys.stderr)
                print("Run 'python3 scripts/sync_i18n.py --write' to regenerate client i18n files.", file=sys.stderr); return 1
            print("OK: all 6 client i18n files match canonical i18n/en.json and i18n/zh-CN.json."); return 0
    except CanonicalI18nError as exc: print(f"ERROR: {exc}", file=sys.stderr); return 1
    return 1
if __name__ == "__main__": raise SystemExit(main())
