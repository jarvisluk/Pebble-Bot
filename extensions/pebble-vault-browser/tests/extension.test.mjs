import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  DEFAULT_CONFIG,
  NATIVE_PROTOCOL_VERSION,
  PENDING_CAPTURE_TTL_MS,
  buildHttpRequestSpec,
  buildNativeMessage,
  classifyFormFields,
  detectBrowserSource,
  extractRegistrableDomain,
  isPublicSuffix,
  isSecureAutofillUrl,
  matchVaultItemsForUrl,
  normalizeDomain,
  scoreVaultItemMatch,
} from "../lib/vault-core.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const extRoot = path.resolve(__dirname, "..");

test("normalizeDomain strips scheme, port, path, and leading www", () => {
  assert.equal(normalizeDomain("https://WWW.GitHub.com:443/login?next=/"), "github.com");
  assert.equal(normalizeDomain("http://accounts.google.com/ServiceLogin"), "accounts.google.com");
  assert.equal(normalizeDomain("www.example.co.uk"), "example.co.uk");
  assert.equal(normalizeDomain("http://127.0.0.1:3789/settings"), "127.0.0.1");
  assert.equal(normalizeDomain("localhost:8080"), "localhost");
  assert.equal(normalizeDomain(""), "");
  assert.equal(normalizeDomain(null), "");
});

test("extractRegistrableDomain handles standard and multi-part TLDs", () => {
  assert.equal(extractRegistrableDomain("login.accounts.github.com"), "github.com");
  assert.equal(extractRegistrableDomain("portal.service.gov.cn"), "service.gov.cn");
  assert.equal(extractRegistrableDomain("shop.example.co.uk"), "example.co.uk");
  assert.equal(extractRegistrableDomain("127.0.0.1"), "127.0.0.1");
});

test("matchVaultItemsForUrl filters and ranks logins and passkeys", () => {
  const items = [
    {
      id: "1",
      kind: "website_login",
      title: "GitHub Main",
      url: "https://github.com/login",
      hosts: ["github.com"],
      username: "alice",
      hasTotp: true,
    },
    {
      id: "2",
      kind: "passkey",
      title: "GitHub Passkey",
      passkeyRpId: "github.com",
      passkeyCredentialId: "cred_123",
      username: "alice",
    },
    {
      id: "3",
      kind: "website_login",
      title: "Gist Subdomain",
      url: "https://gist.github.com/",
      hosts: ["gist.github.com"],
      username: "alice-gist",
    },
    {
      id: "4",
      kind: "ssh_key",
      title: "GitHub SSH",
      hosts: ["github.com"],
    },
    {
      id: "5",
      kind: "website_login",
      title: "Example",
      url: "https://example.org",
      hosts: ["example.org"],
      username: "bob",
    },
  ];

  const matched = matchVaultItemsForUrl(items, "https://github.com/session");
  // Subdomain credential (gist.github.com) must NOT reverse-match parent target github.com.
  assert.deepEqual(
    matched.map((i) => i.id),
    ["2", "1"]
  );
  // Parent credential (github.com) DOES match subdomain target (accounts.github.com).
  const subMatched = matchVaultItemsForUrl(items, "https://accounts.github.com/login");
  assert.deepEqual(
    subMatched.map((i) => i.id),
    ["2", "1"]
  );
  // Cleartext http:// on non-loopback host must NOT match any credentials.
  assert.deepEqual(matchVaultItemsForUrl(items, "http://github.com/session"), []);
  // Public hosting suffixes (github.io, co.uk) must NOT cross-match tenants.
  assert.equal(isPublicSuffix("github.io"), true);
  assert.equal(isPublicSuffix("co.uk"), true);
  assert.equal(extractRegistrableDomain("github.io"), "");
  assert.equal(extractRegistrableDomain("victim.github.io"), "victim.github.io");
  const pagesItems = [
    { id: "p1", kind: "website_login", title: "Victim", url: "https://victim.github.io", hosts: ["victim.github.io"] },
  ];
  assert.deepEqual(matchVaultItemsForUrl(pagesItems, "https://attacker.github.io/login"), []);
  // Secure URL check: https allowed, loopback http allowed, non-loopback http rejected.
  assert.equal(isSecureAutofillUrl("https://github.com/login"), true);
  assert.equal(isSecureAutofillUrl("http://localhost:3000/login"), true);
  assert.equal(isSecureAutofillUrl("http://127.0.0.1:8080/login"), true);
  assert.equal(isSecureAutofillUrl("http://github.com/login"), false);
  assert.equal(isSecureAutofillUrl("javascript:alert(1)"), false);
  assert.ok(PENDING_CAPTURE_TTL_MS > 0 && PENDING_CAPTURE_TTL_MS <= 5 * 60 * 1000);
  assert.equal(scoreVaultItemMatch(items[3], "github.com"), 0);
});

test("detectBrowserSource distinguishes Edge and Chrome", () => {
  assert.equal(
    detectBrowserSource(
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"
    ),
    "edge"
  );
  assert.equal(
    detectBrowserSource(
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
    ),
    "chrome"
  );
});

test("classifyFormFields identifies username and password inputs accurately", () => {
  const fields = [
    { type: "text", name: "q", placeholder: "Search site", visible: true },
    { type: "text", name: "honeypot", visible: false },
    { type: "email", name: "login_email", autocomplete: "username", visible: true },
    { type: "password", name: "passwd", autocomplete: "current-password", visible: true },
  ];
  assert.deepEqual(classifyFormFields(fields), {
    usernameIndex: 2,
    passwordIndex: 3,
  });

  assert.deepEqual(
    classifyFormFields([{ type: "text", name: "search", visible: true }]),
    { usernameIndex: -1, passwordIndex: -1 }
  );
});

test("buildNativeMessage formats com.pebble.vault envelope", () => {
  const msg = buildNativeMessage("get_otp", { itemId: "v_1" }, "nm_fixed");
  assert.deepEqual(msg, {
    id: "nm_fixed",
    protocol: NATIVE_PROTOCOL_VERSION,
    action: "get_otp",
    payload: { itemId: "v_1" },
  });
});

test("buildHttpRequestSpec matches shared Hub HTTP vault contract", () => {
  const cfg = { ...DEFAULT_CONFIG, hubUrl: "http://127.0.0.1:3789/", token: "tok_abc" };

  const listSpec = buildHttpRequestSpec(cfg, "list_items");
  assert.equal(listSpec.url, "http://127.0.0.1:3789/api/vault/items");
  assert.equal(listSpec.method, "GET");
  assert.equal(listSpec.headers.Authorization, "Bearer tok_abc");

  const otpSpec = buildHttpRequestSpec(cfg, "otp", {
    itemId: "v_42",
    domain: "https://WWW.GitHub.com/login",
  });
  assert.equal(otpSpec.url, "http://127.0.0.1:3789/api/vault/otp");
  assert.equal(otpSpec.method, "POST");
  assert.deepEqual(JSON.parse(otpSpec.body), {
    itemId: "v_42",
    domain: "github.com",
  });

  const createSpec = buildHttpRequestSpec(cfg, "create_item", {
    title: "GitHub",
    url: "https://github.com/login",
    hosts: ["https://www.github.com"],
    username: "alice",
    password: "secret",
    externalSource: "edge",
  });
  assert.equal(createSpec.url, "http://127.0.0.1:3789/api/vault/items");
  assert.equal(createSpec.method, "POST");
  assert.deepEqual(JSON.parse(createSpec.body), {
    kind: "website_login",
    title: "GitHub",
    url: "https://github.com/login",
    hosts: ["github.com"],
    username: "alice",
    password: "secret",
    externalSource: "edge",
  });

  const passkeySpec = buildHttpRequestSpec(cfg, "passkey_assert", {
    itemId: "pk_1",
    rpId: "https://github.com",
    origin: "https://github.com",
    challenge: "base64url-challenge",
  });
  assert.equal(passkeySpec.url, "http://127.0.0.1:3789/api/vault/passkey/assert");
  assert.equal(passkeySpec.method, "POST");
  assert.deepEqual(JSON.parse(passkeySpec.body), {
    origin: "https://github.com",
    challenge: "base64url-challenge",
    itemId: "pk_1",
    rpId: "github.com",
  });
});

test("manifest.json is valid MV3 with minimal permissions and existing entry files", () => {
  const manifest = JSON.parse(
    fs.readFileSync(path.join(extRoot, "manifest.json"), "utf8")
  );
  assert.equal(manifest.manifest_version, 3);
  assert.deepEqual(manifest.permissions, ["activeTab", "storage", "nativeMessaging"]);
  assert.ok(fs.existsSync(path.join(extRoot, manifest.background.service_worker)));
  assert.ok(fs.existsSync(path.join(extRoot, manifest.action.default_popup)));
  for (const cs of manifest.content_scripts) {
    for (const jsFile of cs.js) {
      assert.ok(fs.existsSync(path.join(extRoot, jsFile)));
    }
  }
  assert.equal(manifest.default_locale, "en");
});

test("all 9 browser extension _locales/*/messages.json exist and have symmetric non-empty keys", () => {
  const expectedLocales = ["en", "zh_CN", "zh_TW", "ja", "ko", "ru", "es", "fr", "de"];
  const enMsgs = JSON.parse(
    fs.readFileSync(path.join(extRoot, "_locales/en/messages.json"), "utf8")
  );
  const enKeys = Object.keys(enMsgs).sort();
  assert.ok(enKeys.length >= 40);
  for (const loc of expectedLocales) {
    const file = path.join(extRoot, "_locales", loc, "messages.json");
    assert.ok(fs.existsSync(file), `missing ${file}`);
    const data = JSON.parse(fs.readFileSync(file, "utf8"));
    assert.deepEqual(Object.keys(data).sort(), enKeys, `key mismatch in ${loc}`);
    for (const key of enKeys) {
      assert.ok(
        typeof data[key]?.message === "string" && data[key].message.trim().length > 0,
        `empty message for ${loc}.${key}`
      );
    }
  }
});
