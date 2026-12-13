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
