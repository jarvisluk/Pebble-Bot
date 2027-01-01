(function () {
  try {
    sessionStorage.removeItem('bothub.shell');
  } catch {}
  var isNativeMacShell = Boolean(
    window.__bothubMacShell ||
      window._wails ||
      (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.bothubDrag) ||
      /wails\.io|BotHubMac/.test(navigator.userAgent)
  );
  var isMobileUA = /iPhone|iPad|iPod|Android|Mobile/i.test(navigator.userAgent);
  if (isNativeMacShell && !isMobileUA && /Mac/.test(navigator.platform)) {
    document.documentElement.classList.add('mac-app');
  }
  var isNativeWinShell = Boolean(
    window.__pebbleWinShell ||
      window._wails ||
      (window.chrome && window.chrome.webview) ||
      /wails\.io/i.test(navigator.userAgent)
  );
  var hasWailsBridge = Boolean(
    window._wails ||
      (window.chrome && window.chrome.webview) ||
      (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.external)
  );
  if (hasWailsBridge && !isMobileUA) {
    window.__pebbleDesktopShell = true;
    try {
      if (!window.__pebbleWailsReadySent) {
        window.__pebbleWailsReadySent = true;
        if (window._wails && typeof window._wails.invoke === 'function') {
          window._wails.invoke('wails:runtime:ready');
        } else if (window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function') {
          window.chrome.webview.postMessage('wails:runtime:ready');
        } else if (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.external && typeof window.webkit.messageHandlers.external.postMessage === 'function') {
          window.webkit.messageHandlers.external.postMessage('wails:runtime:ready');
        }
      }
    } catch {}
  }
  if (isNativeWinShell && !isMobileUA && (/Win/i.test(navigator.platform) || /Windows/i.test(navigator.userAgent))) {
    window.__pebbleWinShell = true;
    document.documentElement.classList.add('win-app');
  }
  try {
    var t = localStorage.getItem('bothub.theme');
    if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
    var l = localStorage.getItem('bothub.lang');
    var resolvedLang =
      l === 'zh-CN' || l === 'en'
        ? l
        : /^zh\b/i.test(navigator.language || '')
          ? 'zh-CN'
          : 'en';
    document.documentElement.lang = resolvedLang;
  } catch {}
})();
