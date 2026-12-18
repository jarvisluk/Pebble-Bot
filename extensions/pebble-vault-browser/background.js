import {
  DEFAULT_CONFIG,
  PENDING_CAPTURE_TTL_MS,
  buildHttpRequestSpec,
  buildNativeMessage,
  detectBrowserSource,
  isSecureAutofillUrl,
  matchVaultItemsForUrl,
  normalizeDomain,
  normalizeHubUrl,
} from "./lib/vault-core.js";

const SETTINGS_KEY = "pebbleVaultSettings";
const pendingCaptures = new Map(); // tabId -> { url, domain, title, username, password, capturedAt, expiresAt, timerId }

function wipeAndDeletePendingCapture(tabId) {
  const entry = pendingCaptures.get(tabId);
  if (!entry) return;
  if (entry.timerId) {
    clearTimeout(entry.timerId);
  }
  entry.password = "";
  entry.username = "";
  pendingCaptures.delete(tabId);
}

function getFreshPendingCapture(tabId, now = Date.now()) {
  const entry = pendingCaptures.get(tabId);
  if (!entry) return null;
  if (now >= entry.expiresAt) {
    wipeAndDeletePendingCapture(tabId);
    void setPendingBadge(tabId, false);
    return null;
  }
  return entry;
}

function storePendingCapture(tabId, record) {
  wipeAndDeletePendingCapture(tabId);
  const now = Date.now();
  const expiresAt = now + PENDING_CAPTURE_TTL_MS;
  const timerId = setTimeout(() => {
    wipeAndDeletePendingCapture(tabId);
    void setPendingBadge(tabId, false);
  }, PENDING_CAPTURE_TTL_MS);
  pendingCaptures.set(tabId, {
    ...record,
    capturedAt: now,
    expiresAt,
    timerId,
  });
}

async function loadSettings() {
  try {
    const stored = await chrome.storage.local.get(SETTINGS_KEY);
    const raw = stored?.[SETTINGS_KEY] || {};
    return {
      transport: ["auto", "native", "http"].includes(raw.transport)
        ? raw.transport
        : DEFAULT_CONFIG.transport,
      hubUrl: normalizeHubUrl(raw.hubUrl || DEFAULT_CONFIG.hubUrl),
      token: typeof raw.token === "string" ? raw.token : "",
      nativeHostName:
        typeof raw.nativeHostName === "string" && raw.nativeHostName.trim()
          ? raw.nativeHostName.trim()
          : DEFAULT_CONFIG.nativeHostName,
    };
  } catch {
    return { ...DEFAULT_CONFIG };
  }
}

async function saveSettings(patch) {
  const current = await loadSettings();
  const next = {
    transport: ["auto", "native", "http"].includes(patch?.transport)
      ? patch.transport
      : current.transport,
    hubUrl: normalizeHubUrl(patch?.hubUrl ?? current.hubUrl),
    token: typeof patch?.token === "string" ? patch.token.trim() : current.token,
    nativeHostName: current.nativeHostName,
  };
  await chrome.storage.local.set({ [SETTINGS_KEY]: next });
  return next;
}

function sendNativeMessage(hostName, action, payload) {
  return new Promise((resolve, reject) => {
    const envelope = buildNativeMessage(action, payload);
    try {
      chrome.runtime.sendNativeMessage(hostName, envelope, (response) => {
        const lastErr = chrome.runtime.lastError;
        if (lastErr) {
          reject(new Error(lastErr.message || "Native messaging host unavailable"));
          return;
        }
        if (!response || response.ok === false) {
          reject(new Error(response?.error || "Native messaging request failed"));
          return;
        }
        resolve(response.data ?? response);
      });
    } catch (err) {
      reject(err);
    }
  });
}

async function sendHubHttp(settings, endpoint, payload) {
  const spec = buildHttpRequestSpec(settings, endpoint, payload);
  const resp = await fetch(spec.url, {
    method: spec.method,
    headers: spec.headers,
    body: spec.body,
  });
  const text = await resp.text();
  let parsed = {};
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = { error: text };
    }
  }
  if (!resp.ok) {
    throw new Error(parsed?.error || `Hub HTTP ${resp.status}`);
  }
  return parsed;
}

async function requestVault(settings, nativeAction, httpEndpoint, payload) {
  if (settings.transport === "native") {
    const data = await sendNativeMessage(settings.nativeHostName, nativeAction, payload);
    return { data, via: "native" };
  }
  if (settings.transport === "http") {
    const data = await sendHubHttp(settings, httpEndpoint, payload);
    return { data, via: "http" };
  }

  // "auto": try Native Messaging first, fall back to local Hub HTTP
  try {
    const data = await sendNativeMessage(settings.nativeHostName, nativeAction, payload);
    return { data, via: "native" };
  } catch (nativeErr) {
    try {
      const data = await sendHubHttp(settings, httpEndpoint, payload);
      return { data, via: "http" };
    } catch (httpErr) {
      throw new Error(
        `Unable to reach Pebble Vault (Native: ${nativeErr.message}; HTTP: ${httpErr.message})`
      );
    }
  }
}

function unwrapItems(raw) {
  if (Array.isArray(raw)) return raw;
  if (Array.isArray(raw?.items)) return raw.items;
  return [];
}

async function setPendingBadge(tabId, active) {
  try {
    await chrome.action.setBadgeText({ tabId, text: active ? "+" : "" });
    if (active) {
      await chrome.action.setBadgeBackgroundColor({ tabId, color: "#111111" });
    }
  } catch {
    // Ignore if tab closed
  }
}

chrome.tabs.onRemoved.addListener((tabId) => {
  wipeAndDeletePendingCapture(tabId);
});

chrome.tabs.onUpdated.addListener((tabId, changeInfo) => {
  if (changeInfo.url) {
    const existing = pendingCaptures.get(tabId);
    if (existing && normalizeDomain(changeInfo.url) !== existing.domain) {
      wipeAndDeletePendingCapture(tabId);
      void setPendingBadge(tabId, false);
    }
  }
});

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  (async () => {
    const type = message?.type;
    const settings = await loadSettings();

    switch (type) {
      case "VAULT_GET_SETTINGS": {
        return {
          ok: true,
          settings,
          browserSource: detectBrowserSource(globalThis.navigator?.userAgent || ""),
        };
      }

      case "VAULT_SAVE_SETTINGS": {
        const saved = await saveSettings(message.settings || {});
        return { ok: true, settings: saved };
      }

      case "VAULT_PING": {
        const { data, via } = await requestVault(settings, "list_items", "list_items", {});
        const items = unwrapItems(data);
        return { ok: true, via, count: items.length };
      }

      case "VAULT_GET_MATCHES": {
        const pageUrl = String(message.url || "");
        const tabId = message.tabId;
        const domain = normalizeDomain(pageUrl);
        const { data, via } = await requestVault(settings, "list_items", "list_items", {});
        const items = unwrapItems(data);
        const matches = matchVaultItemsForUrl(items, pageUrl);
        const pending =
          typeof tabId === "number" ? getFreshPendingCapture(tabId) : null;
        return {
          ok: true,
          via,
          domain,
          matches,
          pending:
            pending && pending.domain === domain
              ? {
                  url: pending.url,
                  domain: pending.domain,
                  title: pending.title,
                  username: pending.username,
                  password: pending.password,
                  capturedAt: pending.capturedAt,
                }
              : null,
        };
      }

      case "VAULT_GET_OTP": {
        const payload = {
          itemId: message.itemId,
          url: message.url,
          domain: message.domain,
          username: message.username,
        };
        const { data, via } = await requestVault(settings, "get_otp", "otp", payload);
        return { ok: true, via, otp: data };
      }

      case "VAULT_FILL_ITEM": {
        const tabId = message.tabId;
        const itemId = String(message.itemId || "");
        if (typeof tabId !== "number" || !itemId) {
          throw new Error("tabId and itemId are required");
        }
        const { data, via } = await requestVault(
          settings,
          "reveal_item",
          "reveal_item",
          { itemId }
        );
        const username = data?.item?.username ?? data?.username ?? "";
        const password = data?.secret?.password ?? data?.password ?? "";
        if (!password && !username) {
          throw new Error("Vault item has no fillable login credentials");
        }
        const fillResult = await chrome.tabs.sendMessage(tabId, {
          type: "PEBBLE_FILL_FORM",
          username,
          password,
        });
        return { ok: true, via, filled: Boolean(fillResult?.filled) };
      }

      case "VAULT_PASSKEY_ASSERT": {
        const payload = {
          itemId: message.itemId,
          rpId: message.rpId,
          origin: message.origin,
          challenge: message.challenge,
        };
        const { data, via } = await requestVault(
          settings,
          "passkey_assert",
          "passkey_assert",
          payload
        );
        return { ok: true, via, assertion: data };
      }

      case "VAULT_SAVE_LOGIN": {
        const url = String(message.url || "").trim();
        const domain = normalizeDomain(url);
        const externalSource = detectBrowserSource(globalThis.navigator?.userAgent || "");
        const payload = {
          kind: "website_login",
          title: String(message.title || domain || "Website Login").trim(),
          url,
          hosts: domain ? [domain] : [],
          username: String(message.username || "").trim(),
          password: String(message.password || ""),
          totpSecret: message.totpSecret ? String(message.totpSecret).trim() : undefined,
          note: message.note ? String(message.note) : undefined,
          externalSource,
        };
        const { data, via } = await requestVault(
          settings,
          "create_item",
          "create_item",
          payload
        );
        if (typeof message.tabId === "number") {
          wipeAndDeletePendingCapture(message.tabId);
          await setPendingBadge(message.tabId, false);
        }
        return { ok: true, via, item: data?.item ?? data };
      }

      case "VAULT_CAPTURE_FORM_SUBMIT": {
        const tabId = sender?.tab?.id;
        if (typeof tabId !== "number") return { ok: false };
        const url = String(message.url || sender?.tab?.url || "");
        if (!isSecureAutofillUrl(url)) return { ok: false };
        const domain = normalizeDomain(url);
        const username = String(message.username || "").trim();
        const password = String(message.password || "");
        if (!domain || !password) return { ok: false };

        storePendingCapture(tabId, {
          url,
          domain,
          title: String(message.title || domain).trim(),
          username,
          password,
        });
        await setPendingBadge(tabId, true);
        return { ok: true };
      }

      case "VAULT_DISMISS_PENDING": {
        if (typeof message.tabId === "number") {
          wipeAndDeletePendingCapture(message.tabId);
          await setPendingBadge(message.tabId, false);
        }
        return { ok: true };
      }

      default:
        return { ok: false, error: `Unknown message type: ${String(type)}` };
    }
  })()
    .then((res) => sendResponse(res))
    .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));

  return true;
});
