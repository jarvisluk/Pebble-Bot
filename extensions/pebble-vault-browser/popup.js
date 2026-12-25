import { normalizeDomain } from "./lib/vault-core.js";

function msg(key, subs, fallback = "") {
  try {
    const val = chrome?.i18n?.getMessage?.(key, subs);
    if (val) return val;
  } catch {
    // Fallback outside extension runtime
  }
  if (!fallback) return key;
  const arr = Array.isArray(subs) ? subs : subs !== undefined ? [subs] : [];
  return fallback.replace(/\$(\d+)/g, (_, idx) => String(arr[Number(idx) - 1] ?? ""));
}

function applyStaticI18n() {
  try {
    const uiLang = chrome?.i18n?.getUILanguage?.();
    if (uiLang) document.documentElement.lang = uiLang;
  } catch {}
  document.querySelectorAll("[data-i18n]").forEach((node) => {
    const key = node.getAttribute("data-i18n");
    if (!key) return;
    const translated = msg(key, undefined, node.textContent || "");
    if (translated) node.textContent = translated;
  });
  document.querySelectorAll("[data-i18n-title]").forEach((node) => {
    const key = node.getAttribute("data-i18n-title");
    if (!key) return;
    const translated = msg(key, undefined, node.getAttribute("title") || "");
    if (translated) node.setAttribute("title", translated);
  });
  document.querySelectorAll("[data-i18n-placeholder]").forEach((node) => {
    const key = node.getAttribute("data-i18n-placeholder");
    if (!key) return;
    const translated = msg(key, undefined, node.getAttribute("placeholder") || "");
    if (translated) node.setAttribute("placeholder", translated);
  });
}

const el = {
  statusDot: document.getElementById("statusDot"),
  domainLabel: document.getElementById("domainLabel"),
  statusBanner: document.getElementById("statusBanner"),
  viewMain: document.getElementById("viewMain"),
  viewSave: document.getElementById("viewSave"),
  viewSettings: document.getElementById("viewSettings"),
  pendingCard: document.getElementById("pendingCard"),
  pendingSub: document.getElementById("pendingSub"),
  btnSavePending: document.getElementById("btnSavePending"),
  btnDismissPending: document.getElementById("btnDismissPending"),
  accountsList: document.getElementById("accountsList"),
  emptyState: document.getElementById("emptyState"),
  btnAdd: document.getElementById("btnAdd"),
  btnEmptyAdd: document.getElementById("btnEmptyAdd"),
  btnSettings: document.getElementById("btnSettings"),
  btnCancelSave: document.getElementById("btnCancelSave"),
  btnCancelSettings: document.getElementById("btnCancelSettings"),
  saveForm: document.getElementById("saveForm"),
  saveTitle: document.getElementById("saveTitle"),
  saveUrl: document.getElementById("saveUrl"),
  saveUsername: document.getElementById("saveUsername"),
  savePassword: document.getElementById("savePassword"),
  saveTotp: document.getElementById("saveTotp"),
  settingsForm: document.getElementById("settingsForm"),
  cfgTransport: document.getElementById("cfgTransport"),
  cfgHubUrl: document.getElementById("cfgHubUrl"),
  cfgToken: document.getElementById("cfgToken"),
  cfgBrowserSource: document.getElementById("cfgBrowserSource"),
  btnTestConn: document.getElementById("btnTestConn"),
  transportLabel: document.getElementById("transportLabel"),
};

let activeTab = null;
let pendingCapture = null;
const otpStates = new Map(); // itemId -> { code, remainingSec, period, fetchedAtMs }
let otpTickTimer = null;

function showBanner(text, isError = false) {
  if (!text) {
    el.statusBanner.classList.add("hidden");
    el.statusBanner.classList.remove("error");
    el.statusBanner.textContent = "";
    return;
  }
  el.statusBanner.textContent = text;
  el.statusBanner.classList.toggle("error", Boolean(isError));
  el.statusBanner.classList.remove("hidden");
}

function showView(name) {
  el.viewMain.classList.toggle("hidden", name !== "main");
  el.viewSave.classList.toggle("hidden", name !== "save");
  el.viewSettings.classList.toggle("hidden", name !== "settings");
}

function formatOtpCode(code) {
  const s = String(code || "").trim();
  if (s.length === 6) return `${s.slice(0, 3)} ${s.slice(3)}`;
  if (s.length === 8) return `${s.slice(0, 4)} ${s.slice(4)}`;
  return s || "------";
}

function sendBg(message) {
  return new Promise((resolve, reject) => {
    chrome.runtime.sendMessage(message, (resp) => {
      const err = chrome.runtime.lastError;
      if (err) {
        reject(new Error(err.message));
        return;
      }
      if (!resp?.ok) {
        reject(new Error(resp?.error || msg("errRequestFailed", undefined, "Request failed")));
        return;
      }
      resolve(resp);
    });
  });
}

async function copyText(text) {
  await navigator.clipboard.writeText(text);
}

async function fetchOtpForItem(item) {
  const res = await sendBg({
    type: "VAULT_GET_OTP",
    itemId: item.id,
    url: activeTab?.url || item.url,
    domain: normalizeDomain(activeTab?.url || item.url || ""),
    username: item.username,
  });
  const otp = res.otp || {};
  const period = Number(otp.period) > 0 ? Number(otp.period) : 30;
  const remainingSec =
    Number(otp.remainingSec) >= 0 ? Number(otp.remainingSec) : period;
  otpStates.set(item.id, {
    code: String(otp.code || ""),
    nextCode: String(otp.nextCode || ""),
    remainingSec,
    period,
    otpType: String(otp.otpType || "totp"),
    fetchedAtMs: Date.now(),
    item,
  });
  updateTotpDom(item.id);
}

function updateTotpDom(itemId) {
  const state = otpStates.get(itemId);
  if (!state) return;
  const codeEl = document.querySelector(`[data-totp-code="${CSS.escape(itemId)}"]`);
  const secEl = document.querySelector(`[data-totp-sec="${CSS.escape(itemId)}"]`);
  const barEl = document.querySelector(`[data-totp-bar="${CSS.escape(itemId)}"]`);
  if (!codeEl || !secEl || !barEl) return;

  const elapsed = Math.floor((Date.now() - state.fetchedAtMs) / 1000);
  const left = Math.max(0, state.remainingSec - elapsed);
  codeEl.textContent = formatOtpCode(state.code);
  secEl.textContent = `${left}s`;
  const pct = Math.max(0, Math.min(100, (left / state.period) * 100));
  barEl.style.width = `${pct}%`;

  if (left === 0 && !state.refreshing) {
    state.refreshing = true;
    fetchOtpForItem(state.item)
      .catch(() => {})
      .finally(() => {
        const latest = otpStates.get(itemId);
        if (latest) latest.refreshing = false;
      });
  }
}

function ensureOtpTicker() {
  if (otpTickTimer) return;
  otpTickTimer = setInterval(() => {
    for (const itemId of otpStates.keys()) {
      updateTotpDom(itemId);
    }
  }, 500);
}

function renderAccounts(matches) {
  el.accountsList.innerHTML = "";
  otpStates.clear();

  if (!matches || matches.length === 0) {
    el.emptyState.classList.remove("hidden");
    return;
  }
  el.emptyState.classList.add("hidden");

  for (const item of matches) {
    const card = document.createElement("article");
    card.className = "item-card";

    const head = document.createElement("div");
    head.className = "item-head";

    const meta = document.createElement("div");
    meta.className = "item-meta";

    const title = document.createElement("div");
    title.className = "item-title";
    title.textContent = item.title || item.passkeyRpId || msg("accountFallback", undefined, "Account");

    const user = document.createElement("div");
    user.className = "item-user";
    user.textContent = item.username || item.url || "";

    const badges = document.createElement("div");
    badges.className = "badges";
    if (item.kind === "passkey") {
      const b = document.createElement("span");
      b.className = "badge passkey";
      const pkLabel = msg("badgePasskey", undefined, "Passkey");
      b.textContent = item.passkeyRpId ? `${pkLabel} · ${item.passkeyRpId}` : pkLabel;
      badges.appendChild(b);
    }
    if (item.hasTotp) {
      const b = document.createElement("span");
      b.className = "badge";
      b.textContent = "TOTP";
      badges.appendChild(b);
    }
    if (item.externalSource) {
      const b = document.createElement("span");
      b.className = "badge";
      b.textContent = item.externalSource;
      badges.appendChild(b);
    }

    meta.appendChild(title);
    meta.appendChild(user);
    if (badges.childElementCount > 0) meta.appendChild(badges);
    head.appendChild(meta);

    if (item.kind === "website_login") {
      const fillBtn = document.createElement("button");
      fillBtn.className = "btn primary small";
      fillBtn.type = "button";
      fillBtn.textContent = msg("btnFill", undefined, "Fill");
      fillBtn.addEventListener("click", async () => {
        fillBtn.disabled = true;
        try {
          const res = await sendBg({
            type: "VAULT_FILL_ITEM",
            tabId: activeTab?.id,
            itemId: item.id,
          });
          showBanner(
            res.filled
              ? msg("bannerFilled", undefined, "Credentials filled.")
              : msg("bannerNoForm", undefined, "No login form found on page."),
            !res.filled
          );
        } catch (err) {
          showBanner(err.message, true);
        } finally {
          fillBtn.disabled = false;
        }
      });
      head.appendChild(fillBtn);
    }

    card.appendChild(head);

    if (item.hasTotp) {
      const totpRow = document.createElement("div");
      totpRow.className = "totp-row";

      const left = document.createElement("div");
      left.className = "totp-left";

      const codeLine = document.createElement("div");
      codeLine.className = "totp-code-line";

      const codeEl = document.createElement("span");
      codeEl.className = "totp-code";
      codeEl.dataset.totpCode = item.id;
      codeEl.textContent = "··· ···";

      const secEl = document.createElement("span");
      secEl.className = "totp-sec";
      secEl.dataset.totpSec = item.id;
      secEl.textContent = "";

      codeLine.appendChild(codeEl);
      codeLine.appendChild(secEl);

      const track = document.createElement("div");
      track.className = "totp-bar-track";
      const fill = document.createElement("div");
      fill.className = "totp-bar-fill";
      fill.dataset.totpBar = item.id;
      fill.style.width = "100%";
      track.appendChild(fill);

      left.appendChild(codeLine);
      left.appendChild(track);

      const copyBtn = document.createElement("button");
      copyBtn.className = "btn small";
      copyBtn.type = "button";
      copyBtn.textContent = msg("btnCopyOtp", undefined, "Copy OTP");
      copyBtn.addEventListener("click", async () => {
        const st = otpStates.get(item.id);
        if (!st?.code) return;
        await copyText(st.code);
        showBanner(msg("bannerOtpCopied", undefined, "TOTP code copied."));
      });

      totpRow.appendChild(left);
      totpRow.appendChild(copyBtn);
      card.appendChild(totpRow);

      fetchOtpForItem(item).catch(() => {});
      ensureOtpTicker();
    }

    el.accountsList.appendChild(card);
  }
}

function renderPending(pending) {
  pendingCapture = pending;
  if (!pending) {
    el.pendingCard.classList.add("hidden");
    return;
  }
  el.pendingSub.textContent = `${pending.username || msg("noUsername", undefined, "(no username)")} · ${pending.domain}`;
  el.pendingCard.classList.remove("hidden");
}

async function refreshMatches() {
  showBanner("");
  const tabs = await chrome.tabs.query({ active: true, currentWindow: true });
  activeTab = tabs[0] || null;
  const pageUrl = activeTab?.url || "";
  const domain = normalizeDomain(pageUrl);
  el.domainLabel.textContent = domain || msg("noPage", undefined, "No page");

  try {
    const res = await sendBg({
      type: "VAULT_GET_MATCHES",
      url: pageUrl,
      tabId: activeTab?.id,
    });
    const viaName =
      res.via === "native"
        ? msg("transportNativeName", undefined, "Native Messaging")
        : msg("transportHttpName", undefined, "Local Hub HTTP");
    el.statusDot.className = "status-dot ok";
    el.statusDot.title = msg("statusConnectedVia", [viaName], `Connected via ${viaName}`);
    el.transportLabel.textContent = msg("transportLabel", [viaName], `Transport: ${viaName}`);
    renderPending(res.pending);
    renderAccounts(res.matches);
  } catch (err) {
    const disconn = msg("statusDisconnected", undefined, "Disconnected");
    el.statusDot.className = "status-dot err";
    el.statusDot.title = disconn;
    el.transportLabel.textContent = msg("transportLabel", [disconn], `Transport: ${disconn}`);
    renderAccounts([]);
    showBanner(err.message, true);
  }
}

function openSaveForm() {
  const url = activeTab?.url || "";
  const domain = normalizeDomain(url);
  el.saveTitle.value = activeTab?.title || domain || "";
  el.saveUrl.value = url;
  el.saveUsername.value = pendingCapture?.username || "";
  el.savePassword.value = pendingCapture?.password || "";
  el.saveTotp.value = "";
  showBanner("");
  showView("save");
}

async function openSettingsView() {
  showBanner("");
  const res = await sendBg({ type: "VAULT_GET_SETTINGS" });
  el.cfgTransport.value = res.settings.transport;
  el.cfgHubUrl.value = res.settings.hubUrl;
  el.cfgToken.value = res.settings.token || "";
  el.cfgBrowserSource.textContent = res.browserSource || "chrome";
  showView("settings");
}

el.btnAdd.addEventListener("click", openSaveForm);
el.btnEmptyAdd.addEventListener("click", openSaveForm);
el.btnSettings.addEventListener("click", () => {
  openSettingsView().catch((err) => showBanner(err.message, true));
});
el.btnCancelSave.addEventListener("click", () => showView("main"));
el.btnCancelSettings.addEventListener("click", () => showView("main"));

el.btnSavePending.addEventListener("click", async () => {
  if (!pendingCapture) return;
  try {
    await sendBg({
      type: "VAULT_SAVE_LOGIN",
      tabId: activeTab?.id,
      title: pendingCapture.title,
      url: pendingCapture.url,
      username: pendingCapture.username,
      password: pendingCapture.password,
    });
    showBanner(msg("bannerSaved", undefined, "Saved to Pebble Vault."));
    await refreshMatches();
  } catch (err) {
    showBanner(err.message, true);
  }
});

el.btnDismissPending.addEventListener("click", async () => {
  await sendBg({ type: "VAULT_DISMISS_PENDING", tabId: activeTab?.id });
  renderPending(null);
});

el.saveForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    await sendBg({
      type: "VAULT_SAVE_LOGIN",
      tabId: activeTab?.id,
      title: el.saveTitle.value,
      url: el.saveUrl.value,
      username: el.saveUsername.value,
      password: el.savePassword.value,
      totpSecret: el.saveTotp.value,
    });
    showView("main");
    showBanner(msg("bannerLoginSaved", undefined, "Login saved to Pebble Vault."));
    await refreshMatches();
  } catch (err) {
    showBanner(err.message, true);
  }
});

el.settingsForm.addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    await sendBg({
      type: "VAULT_SAVE_SETTINGS",
      settings: {
        transport: el.cfgTransport.value,
        hubUrl: el.cfgHubUrl.value,
        token: el.cfgToken.value,
      },
    });
    showView("main");
    await refreshMatches();
    showBanner(msg("bannerSettingsSaved", undefined, "Settings saved."));
  } catch (err) {
    showBanner(err.message, true);
  }
});

el.btnTestConn.addEventListener("click", async () => {
  try {
    await sendBg({
      type: "VAULT_SAVE_SETTINGS",
      settings: {
        transport: el.cfgTransport.value,
        hubUrl: el.cfgHubUrl.value,
        token: el.cfgToken.value,
      },
    });
    const ping = await sendBg({ type: "VAULT_PING" });
    showBanner(msg("bannerPingOk", [String(ping.via), String(ping.count)], `Connected via ${ping.via} (${ping.count} items).`));
  } catch (err) {
    showBanner(err.message, true);
  }
});

applyStaticI18n();
refreshMatches();
