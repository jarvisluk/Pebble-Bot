export const DEFAULT_CONFIG = Object.freeze({
  transport: "auto", // "auto" | "native" | "http"
  hubUrl: "http://127.0.0.1:3789",
  token: "",
  nativeHostName: "com.pebble.vault",
});

export const NATIVE_PROTOCOL_VERSION = "pebble-vault-nm-v1";
export const PENDING_CAPTURE_TTL_MS = 2 * 60 * 1000;

// Common multi-part public suffixes & shared hosting suffixes (PSL subset)
// that MUST NOT act as registrable parent domains for credential matching.
const PUBLIC_SUFFIXES = new Set([
  "co.uk",
  "org.uk",
  "ac.uk",
  "gov.uk",
  "me.uk",
  "net.uk",
  "com.cn",
  "net.cn",
  "org.cn",
  "gov.cn",
  "edu.cn",
  "ac.cn",
  "com.au",
  "net.au",
  "org.au",
  "edu.au",
  "gov.au",
  "co.jp",
  "ne.jp",
  "or.jp",
  "ac.jp",
  "go.jp",
  "ed.jp",
  "com.hk",
  "org.hk",
  "gov.hk",
  "edu.hk",
  "com.tw",
  "org.tw",
  "gov.tw",
  "edu.tw",
  "com.sg",
  "org.sg",
  "gov.sg",
  "com.br",
  "org.br",
  "gov.br",
  "co.kr",
  "or.kr",
  "go.kr",
  "ac.kr",
  "co.nz",
  "org.nz",
  "govt.nz",
  "co.in",
  "org.in",
  "gov.in",
  "ac.in",
  "co.za",
  "com.mx",
  "com.ar",
  "com.tr",
  "com.ua",
  "com.pl",
  "com.vn",
  "co.id",
  "com.my",
  "com.ph",
  "co.th",
  // Shared public hosting platforms (PSL private section)
  "github.io",
  "gitlab.io",
  "pages.dev",
  "workers.dev",
  "vercel.app",
  "netlify.app",
  "herokuapp.com",
  "appspot.com",
  "cloudfront.net",
  "azurewebsites.net",
  "firebaseapp.com",
  "web.app",
  "fly.dev",
  "onrender.com",
  "railway.app",
  "s3.amazonaws.com",
]);

/**
 * Returns true if the normalized hostname is a loopback address.
 */
export function isLoopbackHost(hostname) {
  const h = normalizeDomain(hostname);
  return h === "localhost" || h === "127.0.0.1" || h === "[::1]" || h === "::1";
}

/**
 * Returns true when the page URL is eligible for credential autofill or capture:
 * requires https://, or http:// strictly on loopback hosts.
 */
export function isSecureAutofillUrl(rawUrl) {
  if (typeof rawUrl !== "string") return false;
  const trimmed = rawUrl.trim();
  if (!trimmed) return false;
  try {
    const parsed = new URL(trimmed);
    const proto = parsed.protocol.toLowerCase();
    if (proto === "https:") return Boolean(parsed.hostname);
    if (proto === "http:") return isLoopbackHost(parsed.hostname);
    return false;
  } catch {
    return false;
  }
}

/**
 * Returns true when a normalized host is itself a bare TLD or known public suffix.
 */
export function isPublicSuffix(hostname) {
  const host = normalizeDomain(hostname);
  if (!host) return true;
  if (
    host === "localhost" ||
    /^\d{1,3}(\.\d{1,3}){3}$/.test(host) ||
    host.startsWith("[")
  ) {
    return false;
  }
  const parts = host.split(".").filter(Boolean);
  if (parts.length <= 1) return true;
  if (PUBLIC_SUFFIXES.has(host)) return true;
  return false;
}

/**
 * Normalize a URL or host string to a lowercase bare hostname without leading "www.".
 */
export function normalizeDomain(input) {
  if (typeof input !== "string") return "";
  const trimmed = input.trim();
  if (!trimmed) return "";

  let host = "";
  try {
    const withScheme = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed)
      ? trimmed
      : `https://${trimmed}`;
    const parsed = new URL(withScheme);
    host = parsed.hostname || "";
  } catch {
    host = trimmed
      .replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, "")
      .split(/[/?#]/)[0]
      .split(":")[0];
  }

  host = host.toLowerCase().replace(/\.+$/, "");
  if (host.startsWith("[") && host.endsWith("]")) {
    return host;
  }
  if (host.startsWith("www.") && host.length > 4) {
    const stripped = host.slice(4);
    if (!PUBLIC_SUFFIXES.has(stripped) && stripped.includes(".")) {
      host = stripped;
    }
  }
  return host;
}

/**
 * Extract an approximate eTLD+1 registrable domain from a normalized hostname.
 * Returns "" if the hostname is itself a public suffix (e.g., "co.uk", "github.io").
 */
export function extractRegistrableDomain(hostname) {
  const host = normalizeDomain(hostname);
  if (!host) return "";
  if (
    host === "localhost" ||
    /^\d{1,3}(\.\d{1,3}){3}$/.test(host) ||
    host.startsWith("[")
  ) {
    return host;
  }
  if (isPublicSuffix(host)) return "";
  const parts = host.split(".").filter(Boolean);
  if (parts.length <= 1) return "";
  if (parts.length >= 4) {
    const lastThree = parts.slice(-3).join(".");
    if (PUBLIC_SUFFIXES.has(lastThree)) {
      return `${parts[parts.length - 4]}.${lastThree}`;
    }
  }
  if (parts.length >= 3) {
    const lastTwo = parts.slice(-2).join(".");
    if (PUBLIC_SUFFIXES.has(lastTwo)) {
      return `${parts[parts.length - 3]}.${lastTwo}`;
    }
  }
  if (parts.length === 2) return host;
  return `${parts[parts.length - 2]}.${parts[parts.length - 1]}`;
}

/**
 * Detect whether the extension is running in Microsoft Edge or Google Chrome.
 */
export function detectBrowserSource(userAgent = "") {
  return /\bEdg\//i.test(String(userAgent)) ? "edge" : "chrome";
}

/**
 * Compute match score between a vault item summary and a target page hostname.
 * Returns 0 for no match, higher is better.
 */
export function scoreVaultItemMatch(item, targetHost) {
  if (!item || typeof item !== "object") return 0;
  if (item.kind !== "website_login" && item.kind !== "passkey") return 0;

  const cleanTarget = normalizeDomain(targetHost);
  if (!cleanTarget) return 0;
  const targetReg = extractRegistrableDomain(cleanTarget);

  const candidates = new Set();
  if (item.url) {
    const h = normalizeDomain(item.url);
    if (h) candidates.add(h);
  }
  if (Array.isArray(item.hosts)) {
    for (const rawHost of item.hosts) {
      const h = normalizeDomain(rawHost);
      if (h) candidates.add(h);
    }
  }
  if (item.passkeyRpId) {
    const rp = normalizeDomain(item.passkeyRpId);
    if (rp) candidates.add(rp);
  }

  let best = 0;
  for (const cand of candidates) {
    if (cand === cleanTarget) {
      best = Math.max(best, 100);
      continue;
    }
    // Strictly one-directional parent -> subdomain match on the same registrable domain.
    // Never match a public suffix (e.g., co.uk / github.io), never reverse-match
    // a subdomain credential onto a parent domain, and never cross-match sibling subdomains.
    const candReg = extractRegistrableDomain(cand);
    if (candReg && targetReg && candReg === targetReg && cleanTarget.endsWith(`.${cand}`)) {
      best = Math.max(best, 80);
    }
  }
  return best;
}

/**
 * Filter and rank matching website_login and passkey summaries for a page URL.
 * Rejects insecure cleartext http:// URLs (except loopback) and non-HTTP(S) schemes.
 */
export function matchVaultItemsForUrl(items, pageUrl) {
  if (!Array.isArray(items)) return [];
  if (!isSecureAutofillUrl(pageUrl)) return [];
  const targetHost = normalizeDomain(pageUrl);
  if (!targetHost) return [];

  return items
    .map((item) => ({ item, score: scoreVaultItemMatch(item, targetHost) }))
    .filter((entry) => entry.score > 0)
    .sort((a, b) => {
      if (b.score !== a.score) return b.score - a.score;
      const kindRank = (k) => (k === "passkey" ? 0 : 1);
      if (kindRank(a.item.kind) !== kindRank(b.item.kind)) {
        return kindRank(a.item.kind) - kindRank(b.item.kind);
      }
      return String(a.item.title || "").localeCompare(String(b.item.title || ""));
    })
    .map((entry) => entry.item);
}

/**
 * Normalize the local Hub base URL (strips trailing slashes).
 */
export function normalizeHubUrl(raw) {
  const s = String(raw || DEFAULT_CONFIG.hubUrl).trim().replace(/\/+$/, "");
  if (!s) return DEFAULT_CONFIG.hubUrl;
  return /^https?:\/\//i.test(s) ? s : `http://${s}`;
}

/**
 * Build a structured Native Messaging request envelope for com.pebble.vault.
 */
export function buildNativeMessage(action, payload = {}, id = "") {
  const msgId =
    id || `nm_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
  return {
    id: msgId,
    protocol: NATIVE_PROTOCOL_VERSION,
    action: String(action),
    payload: payload && typeof payload === "object" ? payload : {},
  };
}

/**
 * Build a Hub HTTP request specification matching the shared Pebble Vault API contract.
 */
export function buildHttpRequestSpec(config, endpoint, payload = null) {
  const base = normalizeHubUrl(config?.hubUrl);
  const token = String(config?.token || "").trim();
  const headers = {
    Accept: "application/json",
    "X-Pebble-Client": "browser-extension",
  };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }

  let method = "GET";
  let path = "";
  let bodyObj = null;

  switch (endpoint) {
    case "list_items": {
      method = "GET";
      const params = new URLSearchParams();
      if (payload?.kind) params.set("kind", String(payload.kind));
      if (payload?.query) params.set("q", String(payload.query));
      const qs = params.toString();
      path = `/api/vault/items${qs ? `?${qs}` : ""}`;
      break;
    }
    case "create_item": {
      method = "POST";
      path = "/api/vault/items";
      bodyObj = {
        kind: payload?.kind || "website_login",
        title: String(payload?.title || "").trim(),
        url: payload?.url ? String(payload.url).trim() : undefined,
        hosts: Array.isArray(payload?.hosts)
          ? payload.hosts.map(normalizeDomain).filter(Boolean)
          : undefined,
        username: payload?.username != null ? String(payload.username) : undefined,
        password: payload?.password != null ? String(payload.password) : undefined,
        totpSecret: payload?.totpSecret ? String(payload.totpSecret).trim() : undefined,
        note: payload?.note ? String(payload.note) : undefined,
        externalSource: payload?.externalSource || "chrome",
      };
      break;
    }
    case "reveal_item": {
      const id = encodeURIComponent(String(payload?.itemId || ""));
      if (!id) throw new Error("itemId is required");
      method = "POST";
      path = `/api/vault/items/${id}/reveal`;
      bodyObj = {};
      break;
    }
    case "otp": {
      method = "POST";
      path = "/api/vault/otp";
      bodyObj = {};
      if (payload?.itemId) bodyObj.itemId = String(payload.itemId);
      if (payload?.url) bodyObj.url = String(payload.url);
      if (payload?.domain) bodyObj.domain = normalizeDomain(payload.domain);
      if (payload?.username) bodyObj.username = String(payload.username);
      break;
    }
    case "passkey_assert": {
      method = "POST";
      path = "/api/vault/passkey/assert";
      bodyObj = {
        origin: String(payload?.origin || ""),
        challenge: String(payload?.challenge || ""),
      };
      if (payload?.itemId) bodyObj.itemId = String(payload.itemId);
      if (payload?.rpId) bodyObj.rpId = normalizeDomain(payload.rpId);
      break;
    }
    default:
      throw new Error(`Unsupported vault endpoint: ${endpoint}`);
  }

  let body = undefined;
  if (bodyObj !== null) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(bodyObj);
  }

  return {
    url: `${base}${path}`,
    method,
    headers,
    body,
  };
}

/**
 * Pure form-field classifier for login forms.
 * Given an array of input descriptors, returns { usernameIndex, passwordIndex }.
 */
export function classifyFormFields(inputs) {
  if (!Array.isArray(inputs) || inputs.length === 0) {
    return { usernameIndex: -1, passwordIndex: -1 };
  }

  let passwordIndex = -1;
  let bestPasswordScore = 0;

  for (let i = 0; i < inputs.length; i++) {
    const field = inputs[i];
    if (!field || field.visible === false || field.disabled === true) continue;
    const type = String(field.type || "").toLowerCase();
    if (type !== "password") continue;

    let score = 10;
    const ac = String(field.autocomplete || "").toLowerCase();
    if (ac.includes("current-password")) score += 20;
    else if (ac.includes("new-password")) score += 5;

    if (score > bestPasswordScore) {
      bestPasswordScore = score;
      passwordIndex = i;
    }
  }

  if (passwordIndex === -1) {
    return { usernameIndex: -1, passwordIndex: -1 };
  }

  let usernameIndex = -1;
  let bestUserScore = 0;

  for (let i = 0; i < inputs.length; i++) {
    if (i === passwordIndex) continue;
    const field = inputs[i];
    if (!field || field.visible === false || field.disabled === true) continue;
    const type = String(field.type || "text").toLowerCase();
    if (!["text", "email", "tel", "url", ""].includes(type)) continue;

    const ac = String(field.autocomplete || "").toLowerCase();
    const meta = `${field.name || ""} ${field.id || ""} ${field.placeholder || ""} ${field.ariaLabel || ""}`.toLowerCase();

    let score = 0;
    if (ac.includes("username")) score += 40;
    if (ac.includes("email")) score += 35;
    if (type === "email") score += 30;
    if (/(user|login|email|account|identifier|phone|mobile)/i.test(meta)) score += 25;
    if (i < passwordIndex) score += 10;
    if (i === passwordIndex - 1) score += 10;
    if (/(search|captcha|otp|totp|code|token|promo|coupon)/i.test(meta)) score -= 30;

    if (score > bestUserScore) {
      bestUserScore = score;
      usernameIndex = i;
    }
  }

  return { usernameIndex, passwordIndex };
}
