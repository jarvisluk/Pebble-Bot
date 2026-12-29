export function createReleaseManager({ getLang, t }) {
  const REPO_SLUG = 'jarvisluk/Pebble-Bot';
  const FALLBACK_VERSION = '0.3.157';
  const RELEASES_PAGE_URL = `https://github.com/${REPO_SLUG}/releases/latest`;
  const IOS_APPSTORE_URL = 'https://apps.apple.com/app/id6847233705';
  const IOS_TESTFLIGHT_URL = 'https://testflight.apple.com/join/kdArxvms';
  const RELEASE_CACHE_KEY = 'pebble-site-latest-release';
  const RELEASE_CACHE_TTL_MS = 15 * 60 * 1000;

  let detectedPlatform = { os: 'unknown', arch: 'arm64', cardKey: null };
  let latestRelease = {
    version: FALLBACK_VERSION,
    tag: `v${FALLBACK_VERSION}`,
    assets: [],
  };

  async function detectDevicePlatform() {
    const ua = navigator.userAgent || '';
    const navPlatform = (navigator.platform || '').toLowerCase();
    let os = 'unknown';
    let arch = 'amd64';
    if (/android/i.test(ua)) {
      os = 'android';
      arch = 'arm64';
    } else if (/iphone|ipad|ipod/i.test(ua) || (navPlatform === 'macintel' && navigator.maxTouchPoints > 1)) {
      os = 'ios';
      arch = 'arm64';
    } else if (/mac os x|macintosh/i.test(ua) || navPlatform.includes('mac')) {
      os = 'macos';
      arch = 'arm64';
    } else if (/windows|win32|win64/i.test(ua) || navPlatform.includes('win')) {
      os = 'windows';
      arch = /arm64|aarch64/i.test(ua) ? 'arm64' : 'amd64';
    } else if (/linux/i.test(ua) || navPlatform.includes('linux')) {
      os = 'linux';
      arch = /arm64|aarch64/i.test(ua) ? 'arm64' : 'amd64';
    }

    if (navigator.userAgentData && typeof navigator.userAgentData.getHighEntropyValues === 'function') {
      try {
        const hints = await navigator.userAgentData.getHighEntropyValues(['platform', 'architecture']);
        const p = (hints.platform || '').toLowerCase();
        const a = (hints.architecture || '').toLowerCase();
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
      : os === 'windows' ? 'windows'
      : os === 'ios' ? 'ios'
      : os === 'android' ? 'android'
      : os === 'linux' ? 'linux'
      : null;

    detectedPlatform = { os, arch, cardKey };
  }

  function findAssetUrl(patterns) {
    if (Array.isArray(latestRelease.assets) && latestRelease.assets.length > 0) {
      for (const re of patterns) {
        const hit = latestRelease.assets.find((a) => re.test(a.name));
        if (hit && hit.browser_download_url) {
          return { url: hit.browser_download_url, filename: hit.name, isExternal: false, isFallback: false };
        }
      }
    }
    // Offline or GitHub API rate-limited: point directly to releases/latest to avoid 404 filenames
    return { url: RELEASES_PAGE_URL, filename: '', isExternal: true, isFallback: true };
  }

  function resolvePlatformDownload(os, arch) {
    if (os === 'macos') {
      if (arch === 'amd64') {
        const hit = findAssetUrl([
          /^pebble_.*_darwin_amd64\.tar\.gz$/i,
          /^Pebble_.*_macos_x86_64\.dmg$/i,
        ]);
        return {
          ...hit,
          trackPlatform: 'macos_intel_cli',
          label: { en: 'Download for macOS (Intel CLI)', zh: '下载 macOS 版（Intel CLI）' },
          ext: hit.filename && hit.filename.endsWith('.dmg') ? '.dmg · Intel' : 'darwin_amd64 · CLI + Web',
        };
      }
      const hit = findAssetUrl([
        /^Pebble_.*_macos_arm64\.dmg$/i,
        /^Pebble_.*_macos_.*\.dmg$/i,
      ]);
      return {
        ...hit,
        trackPlatform: 'macos_arm64_dmg',
        label: { en: 'Download for macOS (Apple Silicon)', zh: '下载 macOS 版（Apple Silicon）' },
        ext: '.dmg · Apple Silicon',
      };
    }

    if (os === 'windows') {
      const a = arch === 'arm64' ? 'arm64' : 'amd64';
      const hit = findAssetUrl([
        new RegExp(`^Pebble_.*_windows_desktop_${a}\\.zip$`, 'i'),
        /^Pebble_.*_windows_desktop_amd64\.zip$/i,
        new RegExp(`^Pebble_.*_windows_${a}\\.exe$`, 'i'),
        new RegExp(`^pebble_.*_windows_${a}\\.zip$`, 'i'),
        /^pebble_.*_windows_amd64\.zip$/i,
      ]);
      const archLabel = a === 'arm64' ? 'ARM64' : 'x64';
      return {
        ...hit,
        trackPlatform: 'windows_desktop_exe',
        label: { en: `Download Pebble.exe (Windows ${archLabel})`, zh: `下载 Windows 桌面版（${archLabel}）` },
        ext: `Pebble.exe · Windows ${archLabel}`,
      };
    }

    if (os === 'android') {
      const hit = findAssetUrl([/^Pebble_.*_android\.apk$/i, /\.apk$/i]);
      return {
        ...hit,
        trackPlatform: 'android_apk',
        label: { en: 'Download for Android (.apk)', zh: '下载 Android 版（.apk）' },
        ext: '.apk · Android',
      };
    }

    if (os === 'linux') {
      const a = arch === 'arm64' ? 'arm64' : 'amd64';
      const hit = findAssetUrl([
        new RegExp(`^pebble_.*_linux_${a}\\.tar\\.gz$`, 'i'),
        /^pebble_.*_linux_amd64\.tar\.gz$/i,
      ]);
      const archLabel = a === 'arm64' ? 'ARM64' : 'x64';
      return {
        ...hit,
        trackPlatform: 'linux_cli',
        label: { en: `Download for Linux (${archLabel})`, zh: `下载 Linux 版（${archLabel}）` },
        ext: `.tar.gz · Linux ${archLabel}`,
      };
    }

    if (os === 'ios') {
      return {
        url: IOS_APPSTORE_URL,
        filename: '',
        trackPlatform: 'ios_appstore',
        label: { en: 'Download on the App Store (iOS)', zh: '前往 App Store 下载（iOS）' },
        ext: 'App Store (174 regions) · TestFlight',
        isExternal: true,
        isFallback: false,
      };
    }

    return {
      url: RELEASES_PAGE_URL,
      filename: '',
      trackPlatform: 'github_releases_all',
      label: { en: 'Download Free', zh: '免费下载' },
      ext: latestRelease.tag,
      isExternal: true,
      isFallback: true,
    };
  }

  function applyLinkTarget(linkEl, dl) {
    if (!linkEl || !dl) return;
    linkEl.href = dl.url;
    if (dl.trackPlatform) {
      linkEl.setAttribute('data-track-platform', dl.trackPlatform);
    }
    if (dl.isExternal || !dl.filename) {
      linkEl.removeAttribute('download');
      linkEl.setAttribute('target', '_blank');
      linkEl.setAttribute('rel', 'noopener noreferrer');
    } else {
      linkEl.setAttribute('download', dl.filename);
      linkEl.removeAttribute('target');
      linkEl.setAttribute('rel', 'noopener');
    }
  }

  function renderDownloadTargets() {
    const dl = resolvePlatformDownload(detectedPlatform.os, detectedPlatform.arch);
    const heroBtn = document.getElementById('hero-download-btn');
    const heroMeta = document.getElementById('hero-download-meta');

    if (heroBtn) {
      heroBtn.textContent = dl.label[getLang()] || t('hero.cta.download') || dl.label.en;
      applyLinkTarget(heroBtn, dl);
    }

    if (heroMeta) {
      const otherText = t('dl.other');
      const parts = [`<span>${latestRelease.tag}</span>`];
      if (dl.filename) {
        parts.push(`<span>·</span><code>${dl.filename}</code>`);
      } else if (dl.ext) {
        parts.push(`<span>·</span><span>${dl.ext}</span>`);
      }
      if (detectedPlatform.os === 'ios') {
        const tfText = t('client.cta.testflight') || 'TestFlight';
        parts.push(
          `<span>·</span><a href="${IOS_TESTFLIGHT_URL}" target="_blank" rel="noopener noreferrer" data-track-event="download_click" data-track-platform="ios_testflight" data-track-placement="hero">${tfText}</a>`,
        );
      }
      parts.push(`<span>·</span><a href="#clients">${otherText} ↓</a>`);
      heroMeta.innerHTML = parts.join('');
    }

    document.querySelectorAll('[data-platform-card]').forEach((card) => {
      const isCurrent = card.getAttribute('data-platform-card') === detectedPlatform.cardKey;
      card.classList.toggle('is-current', isCurrent);
      const badge = card.querySelector('.platform-badge');
      if (badge) badge.hidden = !isCurrent;
    });

    const macArmDl = resolvePlatformDownload('macos', 'arm64');
    const macIntelDl = resolvePlatformDownload('macos', 'amd64');
    const winArch = detectedPlatform.os === 'windows' ? detectedPlatform.arch : 'amd64';
    const winDl = resolvePlatformDownload('windows', winArch);
    const androidDl = resolvePlatformDownload('android', 'arm64');
    const linuxArch = detectedPlatform.os === 'linux' ? detectedPlatform.arch : 'amd64';
    const linuxDl = resolvePlatformDownload('linux', linuxArch);

    applyLinkTarget(document.querySelector('[data-download-platform="macos"]'), macArmDl);
    applyLinkTarget(document.querySelector('[data-download-platform="macos-intel"]'), macIntelDl);
    applyLinkTarget(document.querySelector('[data-download-platform="windows"]'), winDl);
    applyLinkTarget(document.querySelector('[data-download-platform="android"]'), androidDl);
    applyLinkTarget(document.querySelector('[data-download-platform="linux"]'), linuxDl);

    const winExt = document.getElementById('win-platform-ext');
    if (winExt) {
      winExt.textContent = winDl.ext;
    }

    const linuxExt = document.getElementById('linux-platform-ext');
    if (linuxExt) {
      linuxExt.textContent = linuxDl.ext;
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
      // Offline fallback stays on FALLBACK_VERSION and links to RELEASES_PAGE_URL
    }
  }

  return { detectDevicePlatform, renderDownloadTargets, fetchLatestRelease };
}
