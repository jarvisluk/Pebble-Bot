export function createReleaseManager({ getLang, t }) {
  const REPO_SLUG = 'jarvisluk/Pebble-Bot'; const FALLBACK_VERSION = '0.3.28'; const RELEASES_PAGE_URL = `https://github.com/${REPO_SLUG}/releases/latest`; const IOS_APPSTORE_URL = 'https://apps.apple.com/app/id6847233705'; const RELEASE_CACHE_KEY = 'pebble-site-latest-release'; const RELEASE_CACHE_TTL_MS = 15 * 60 * 1000; let detectedPlatform = { os: 'unknown', arch: 'arm64', cardKey: null };
  let latestRelease = {
    version: FALLBACK_VERSION,
    tag: `v${FALLBACK_VERSION}`,
    assets: [],
  };
  async function detectDevicePlatform() {
    const ua = navigator.userAgent || ''; const navPlatform = (navigator.platform || '').toLowerCase(); let os = 'unknown'; let arch = 'amd64';
    if (/android/i.test(ua)) {
      os = 'android'; arch = 'arm64';
    } else if (/iphone|ipad|ipod/i.test(ua) || (navPlatform === 'macintel' && navigator.maxTouchPoints > 1)) {
      os = 'ios'; arch = 'arm64';
    } else if (/mac os x|macintosh/i.test(ua) || navPlatform.includes('mac')) {
      os = 'macos'; arch = 'arm64';
    } else if (/windows|win32|win64/i.test(ua) || navPlatform.includes('win')) {
      os = 'windows'; arch = /arm64|aarch64/i.test(ua) ? 'arm64' : 'amd64';
    } else if (/linux/i.test(ua) || navPlatform.includes('linux')) {
      os = 'linux'; arch = /arm64|aarch64/i.test(ua) ? 'arm64' : 'amd64';
    }
    if (navigator.userAgentData && typeof navigator.userAgentData.getHighEntropyValues === 'function') {
      try {
        const hints = await navigator.userAgentData.getHighEntropyValues(['platform', 'architecture']); const p = (hints.platform || '').toLowerCase(); const a = (hints.architecture || '').toLowerCase();
        if (p.includes('mac')) os = 'macos';
        else if (p.includes('android')) os = 'android';
        else if (p.includes('win')) os = 'windows';
        else if (p.includes('linux')) os = 'linux';
        if (a === 'arm' || a === 'arm64') arch = 'arm64';
        else if (a === 'x86' || a === 'x86_64' || a === 'amd64') arch = 'amd64';
      } catch {
        // Keep UA fallback
      }
    }
    const cardKey =
      os === 'macos' ? 'macos'
      : os === 'ios' ? 'ios'
      : os === 'android' ? 'android'
      : (os === 'windows' || os === 'linux') ? 'desktop-cli'
      : null;
    detectedPlatform = { os, arch, cardKey };
  }
  function buildFallbackDownloadUrl(filename) {
    return `https://github.com/${REPO_SLUG}/releases/download/${latestRelease.tag}/${filename}`;
  }
  function findAssetUrl(patterns, fallbackFilename) {
    for (const re of patterns) {
      const hit = latestRelease.assets.find((a) => re.test(a.name));
      if (hit && hit.browser_download_url) {
        return { url: hit.browser_download_url, filename: hit.name };
      }
    }
    return { url: buildFallbackDownloadUrl(fallbackFilename), filename: fallbackFilename };
  }
  function resolvePlatformDownload(os, arch) {
    const ver = latestRelease.version || FALLBACK_VERSION;
    if (os === 'macos') {
      if (arch === 'amd64') {
        const hit = findAssetUrl(
          [/^Pebble_.*_macos_x86_64\.dmg$/i, /^pebble_.*_darwin_amd64\.tar\.gz$/i, /^Pebble_.*_macos_arm64\.dmg$/i],
          `pebble_${ver}_darwin_amd64.tar.gz`,
        );
        return {
          ...hit,
          label: { en: 'Download for macOS (Intel)', zh: '下载 macOS 版（Intel）' },
          ext: hit.filename.endsWith('.dmg') ? '.dmg · Intel' : '.tar.gz · Intel',
        };
      }
      const hit = findAssetUrl(
        [/^Pebble_.*_macos_arm64\.dmg$/i, /^Pebble_.*_macos_.*\.dmg$/i],
        `Pebble_${ver}_macos_arm64.dmg`,
      );
      return {
        ...hit,
        label: { en: 'Download for macOS (Apple Silicon)', zh: '下载 macOS 版（Apple Silicon）' },
        ext: '.dmg · Apple Silicon',
      };
    }
    if (os === 'android') {
      const hit = findAssetUrl([/^Pebble_.*_android\.apk$/i, /\.apk$/i], `Pebble_${ver}_android.apk`);
      return {
        ...hit,
        label: { en: 'Download for Android (.apk)', zh: '下载 Android 版（.apk）' },
        ext: '.apk · Android',
      };
    }
    if (os === 'windows') {
      const a = arch === 'arm64' ? 'arm64' : 'amd64';
      const hit = findAssetUrl(
        [
          new RegExp(`^Pebble_.*_windows_desktop_${a}\\.zip$`, 'i'),
          /^Pebble_.*_windows_desktop_amd64\.zip$/i,
          new RegExp(`^pebble_.*_windows_${a}\\.zip$`, 'i'),
          /^pebble_.*_windows_amd64\.zip$/i,
        ],
        `Pebble_${ver}_windows_desktop_${a}.zip`,
      );
      const archLabel = a === 'arm64' ? 'ARM64' : 'x64';
      return {
        ...hit,
        label: { en: `Download for Windows (${archLabel})`, zh: `下载 Windows 版（${archLabel}）` },
        ext: `.zip · Windows ${archLabel}`,
      };
    }
    if (os === 'linux') {
      const a = arch === 'arm64' ? 'arm64' : 'amd64';
      const hit = findAssetUrl(
        [new RegExp(`^pebble_.*_linux_${a}\\.tar\\.gz$`, 'i'), /^pebble_.*_linux_amd64\.tar\.gz$/i],
        `pebble_${ver}_linux_${a}.tar.gz`,
      );
      const archLabel = a === 'arm64' ? 'ARM64' : 'x64';
      return {
        ...hit,
        label: { en: `Download for Linux (${archLabel})`, zh: `下载 Linux 版（${archLabel}）` },
        ext: `.tar.gz · Linux ${archLabel}`,
      };
    }
    if (os === 'ios') {
      return {
        url: IOS_APPSTORE_URL,
        filename: '',
        label: { en: 'Download on the App Store (iOS)', zh: '前往 App Store 下载（iOS）' },
        ext: 'App Store · iOS & iPadOS',
        isExternal: true,
      };
    }
    return {
      url: RELEASES_PAGE_URL,
      filename: '',
      label: { en: 'Download Free', zh: '免费下载' },
      ext: latestRelease.tag,
    };
  }
  function renderDownloadTargets() {
    const dl = resolvePlatformDownload(detectedPlatform.os, detectedPlatform.arch); const heroBtn = document.getElementById('hero-download-btn'); const heroMeta = document.getElementById('hero-download-meta');
    if (heroBtn) {
      heroBtn.textContent = dl.label[getLang()] || t('hero.cta.download') || dl.label.en; heroBtn.href = dl.url;
      if (dl.isExternal) {
        heroBtn.removeAttribute('download'); heroBtn.setAttribute('target', '_blank'); heroBtn.setAttribute('rel', 'noopener noreferrer');
      } else if (dl.isAnchor) {
        heroBtn.removeAttribute('download'); heroBtn.removeAttribute('target'); heroBtn.removeAttribute('rel');
      } else if (dl.filename) {
        heroBtn.setAttribute('download', dl.filename); heroBtn.removeAttribute('target'); heroBtn.setAttribute('rel', 'noopener');
      }
    }
    if (heroMeta) {
      const otherText = t('dl.other'); const parts = [`<span>${latestRelease.tag}</span>`];
      if (dl.filename && !dl.isAnchor) {
        parts.push(`<span>·</span><code>${dl.filename}</code>`);
      } else if (dl.ext) {
        parts.push(`<span>·</span><span>${dl.ext}</span>`);
      }
      parts.push(`<span>·</span><a href="#clients">${otherText} ↓</a>`); heroMeta.innerHTML = parts.join('');
    }
    document.querySelectorAll('[data-platform-card]').forEach((card) => {
      const isCurrent = card.getAttribute('data-platform-card') === detectedPlatform.cardKey; card.classList.toggle('is-current', isCurrent); const badge = card.querySelector('.platform-badge'); if (badge) badge.hidden = !isCurrent;
    });
    const macDl = resolvePlatformDownload('macos', detectedPlatform.os === 'macos' ? detectedPlatform.arch : 'arm64'); const androidDl = resolvePlatformDownload('android', 'arm64'); const cliOs = detectedPlatform.os === 'windows' ? 'windows' : 'linux'; const cliArch = (detectedPlatform.os === 'windows' || detectedPlatform.os === 'linux') ? detectedPlatform.arch : 'amd64'; const cliDl = resolvePlatformDownload(cliOs, cliArch); const macLink = document.querySelector('[data-download-platform="macos"]');
    if (macLink) {
      macLink.href = macDl.url; macLink.setAttribute('download', macDl.filename); macLink.setAttribute('rel', 'noopener');
    }
    const androidLink = document.querySelector('[data-download-platform="android"]');
    if (androidLink) {
      androidLink.href = androidDl.url; androidLink.setAttribute('download', androidDl.filename); androidLink.setAttribute('rel', 'noopener');
    }
    const cliLink = document.querySelector('[data-download-platform="cli"]'); const cliExt = document.getElementById('cli-platform-ext');
    if (cliLink) {
      cliLink.href = cliDl.url; cliLink.setAttribute('download', cliDl.filename); cliLink.setAttribute('rel', 'noopener');
    }
    if (cliExt) {
      cliExt.textContent = cliDl.ext;
    }
  }
  async function fetchLatestRelease() {
    try {
      const raw = sessionStorage.getItem(RELEASE_CACHE_KEY);
      if (raw) {
        const cached = JSON.parse(raw);
        if (
          cached &&
          typeof cached.ts === 'number' &&
          Date.now() - cached.ts < RELEASE_CACHE_TTL_MS &&
          cached.release &&
          cached.release.tag
        ) {
          latestRelease = cached.release;
          renderDownloadTargets();
          return;
        }
      }
    } catch {
      // Ignore sessionStorage read errors
    }
    try {
      const fetchOpts = {
        headers: { Accept: 'application/vnd.github+json' },
      };
      if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
        fetchOpts.signal = AbortSignal.timeout(4000);
      }
      const resp = await fetch(`https://api.github.com/repos/${REPO_SLUG}/releases/latest`, fetchOpts);
      if (!resp.ok) return;
      const data = await resp.json();
      if (data && data.tag_name) {
        latestRelease = {
          tag: data.tag_name,
          version: data.tag_name.replace(/^v/, ''),
          assets: Array.isArray(data.assets) ? data.assets : [],
        };
        try {
          sessionStorage.setItem(
            RELEASE_CACHE_KEY,
            JSON.stringify({ ts: Date.now(), release: latestRelease }),
          );
        } catch {
          // Ignore sessionStorage write errors
        }
        renderDownloadTargets();
      }
    } catch {
      // Offline fallback stays on FALLBACK_VERSION
    }
  }
  return { detectDevicePlatform, renderDownloadTargets, fetchLatestRelease };
}
