(() => {
  "use strict";

  function isVisible(el) {
    if (!el || el.disabled || el.type === "hidden") return false;
    const style = window.getComputedStyle(el);
    if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0") {
      return false;
    }
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  }

  function findLoginInputs(root = document) {
    const inputs = Array.from(root.querySelectorAll("input")).filter(isVisible);
    let passwordInput = null;
    let bestPasswordScore = 0;

    for (const input of inputs) {
      if ((input.type || "").toLowerCase() !== "password") continue;
      let score = 10;
      const ac = (input.autocomplete || "").toLowerCase();
      if (ac.includes("current-password")) score += 20;
      else if (ac.includes("new-password")) score += 5;
      if (score > bestPasswordScore) {
        bestPasswordScore = score;
        passwordInput = input;
      }
    }

    if (!passwordInput) {
      return { usernameInput: null, passwordInput: null };
    }

    const scopeInputs = passwordInput.form
      ? Array.from(passwordInput.form.querySelectorAll("input")).filter(isVisible)
      : inputs;
    const pwIdx = scopeInputs.indexOf(passwordInput);

    let usernameInput = null;
    let bestUserScore = 0;

    for (let i = 0; i < scopeInputs.length; i++) {
      const input = scopeInputs[i];
      if (input === passwordInput) continue;
      const type = (input.type || "text").toLowerCase();
      if (!["text", "email", "tel", "url", ""].includes(type)) continue;

      const ac = (input.autocomplete || "").toLowerCase();
      const meta = `${input.name || ""} ${input.id || ""} ${input.placeholder || ""} ${input.getAttribute("aria-label") || ""}`.toLowerCase();

      let score = 0;
      if (ac.includes("username")) score += 40;
      if (ac.includes("email")) score += 35;
      if (type === "email") score += 30;
      if (/(user|login|email|account|identifier|phone|mobile)/i.test(meta)) score += 25;
      if (pwIdx !== -1 && i < pwIdx) score += 10;
      if (pwIdx !== -1 && i === pwIdx - 1) score += 10;
      if (/(search|captcha|otp|totp|code|token|promo|coupon)/i.test(meta)) score -= 30;

      if (score > bestUserScore) {
        bestUserScore = score;
        usernameInput = input;
      }
    }

    return { usernameInput, passwordInput };
  }

  function setNativeInputValue(input, value) {
    if (!input) return;
    const proto = window.HTMLInputElement?.prototype;
    const descriptor = proto ? Object.getOwnPropertyDescriptor(proto, "value") : null;
    if (descriptor && typeof descriptor.set === "function") {
      descriptor.set.call(input, value);
    } else {
      input.value = value;
    }
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new Event("change", { bubbles: true }));
  }

  function reportCapturedLogin(scopeRoot) {
    const { usernameInput, passwordInput } = findLoginInputs(scopeRoot || document);
    if (!passwordInput) return;
    const password = passwordInput.value || "";
    if (!password) return;
    const username = usernameInput ? (usernameInput.value || "").trim() : "";

    try {
      chrome.runtime.sendMessage({
        type: "VAULT_CAPTURE_FORM_SUBMIT",
        url: window.location.href,
        title: document.title || window.location.hostname,
        username,
        password,
      });
    } catch {
      // Extension context may be invalidated during navigation
    }
  }

  document.addEventListener(
    "submit",
    (event) => {
      const form = event.target instanceof HTMLFormElement ? event.target : null;
      reportCapturedLogin(form || document);
    },
    true
  );

  document.addEventListener(
    "keydown",
    (event) => {
      if (event.key !== "Enter") return;
      const target = event.target;
      if (target instanceof HTMLInputElement && (target.type || "").toLowerCase() === "password") {
        reportCapturedLogin(target.form || document);
      }
    },
    true
  );

  chrome.runtime.onMessage.addListener((message, _sender, sendResponse) => {
    if (message?.type === "PEBBLE_PING_FORM") {
      const { usernameInput, passwordInput } = findLoginInputs(document);
      sendResponse({
        hasPasswordField: Boolean(passwordInput),
        hasUsernameField: Boolean(usernameInput),
      });
      return false;
    }

    if (message?.type === "PEBBLE_FILL_FORM") {
      const { usernameInput, passwordInput } = findLoginInputs(document);
      if (!passwordInput && !usernameInput) {
        sendResponse({ filled: false, reason: "no_login_form" });
        return false;
      }
      if (usernameInput && typeof message.username === "string" && message.username.length > 0) {
        setNativeInputValue(usernameInput, message.username);
      }
      if (passwordInput && typeof message.password === "string" && message.password.length > 0) {
        setNativeInputValue(passwordInput, message.password);
      }
      sendResponse({ filled: true });
      return false;
    }

    return false;
  });
})();
