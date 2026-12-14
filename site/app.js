import { mountAllPebbles } from './pebble-avatar.js';
import { initPebbleDemo } from './pebble-demo.js';

const I18N = {
  en: {
    'nav.demo': 'Live UI',
    'nav.features': 'Capabilities',
    'nav.mesh': 'Private Mesh',
    'nav.clients': 'Clients',
    'nav.security': 'Security',
    'nav.download': 'Releases',
    'hero.eyebrow': 'Distributed Bot · Multi-Agent Orchestration · Built-in QUIC Mesh',
    'hero.title': 'Distributed bots, across every device.',
    'hero.sub':
      'Orchestrate the open- and closed-source harnesses you already pay for—reusing your subscriptions and tokens. Sync bots and projects across devices, with non-intrusive remote desktop over a built-in private mesh.',
    'hero.cta.download': 'Download Latest Release',
    'hero.cta.github': 'Try Interactive UI',
    'hero.copy': 'Copy',
    'hero.copied': 'Copied',
    'hero.scroll': 'Scroll to explore live UI',
    'demo.scroll': 'Continue to core capabilities',
    'feat.kicker': 'Capabilities',
    'feat.title': 'Built for distributed bots, end to end.',
    'feat.sub':
      'Synced multi-device state, multi-agent orchestration over your existing harness subscriptions, non-intrusive remote desktop, and a lightweight built-in private mesh.',
    'card.model.title': '01 · Distributed bots & synced state',
    'card.model.desc':
      'Bot configs stay identical across all your devices. Run each bot on the machine that fits best, while actions, Markdown memory, and registered Git projects stay continuously synced.',
    'card.harnesses.title': '02 · Orchestrate 10 existing harnesses',
    'card.harnesses.desc':
      'Drive 10 open- and closed-source harnesses—reusing the memberships, subscriptions, and token plans you already pay for.',
    'card.stage.title': '03 · Non-intrusive remote desktop',
    'card.stage.desc':
      'NAT traversal and QUIC Datagram 4K60 tunnels give bots native desktop control without getting in your way—preferring isolated browsers and virtual displays, yielding to your mouse, and pausing for 2FA.',
    'card.mesh.title': '04 · Built-in private QUIC mesh',
    'card.mesh.desc':
      'Skip heavy third-party Tailscale/VPN stacks and OS TUN drivers. Pebble embeds a pure-Go userland QUIC mesh with Ed25519 + post-quantum mTLS, LAN mDNS discovery, and SAS pairing.',
    'card.ripple.title': '05 · Multi-agent Ripples in Git worktrees',
    'card.ripple.desc':
      'Spawn parallel sub-bots in isolated Git worktrees, inspect live per-task diffs and test results, then land all clean changes onto your target branch or roll back in one click.',
    'card.memory.title': '06 · File-first Markdown memory & Dream',
    'card.memory.desc':
      'Plain Markdown files in workspaces/ act as the source of truth, accelerated by SQLite FTS5 + local GGUF or Mesh embeddings, with daily Dream consolidation.',
    'card.secrets.title': '07 · Zero-persistence secret cards',
    'card.secrets.desc':
      'When an agent needs a login, OTP, API token, or sudo secret, Pebble renders an isolated card with OS autofill & 1Password support. Secrets never enter chat history or LLM context.',
    'card.routing.title': '08 · Zero-proxy routing & portless SSH',
    'card.routing.desc':
      'Keep CLI OAuth sessions strictly on your Agent Host while executing commands on remote GPU or Linux peers over pinned StreamSSH—no exposed port 22 and no credential proxying.',
    'card.steer.title': '09 · Mid-turn soft steer & dashed queue',
    'card.steer.desc':
      'Course-correct a running bot mid-turn with soft steering, or stack follow-up instructions into a dashed queue bubble—plus native slash commands and live context-cache telemetry.',
    'card.workspace.title': '10 · Fullscreen split Stage & All Screens',
    'card.workspace.desc':
      'Expand any thread into a split-screen Stage pairing chat with Ripples, Remote Desktop v2, and workspace files, or monitor every peer at once in a 16:9 All Screens wall.',
    'card.clients.title': '11 · Native clients & Dynamic Island',
    'card.clients.desc':
      'Built natively for macOS, iOS, iPadOS, Android, and Web—with menu bar bot switcher, unified multi-bot Dynamic Island Live Activities, and hardware-decoded mobile remote desktop.',
    'card.sync.title': '12 · HLC offline sync & LeaseEpoch failover',
    'card.sync.desc':
      'Hybrid Logical Clocks and Negentropy set reconciliation merge offline edits seamlessly, while LeaseEpoch automatic failover keeps bots running even if your primary Mac sleeps.',
    'mesh.kicker': 'Private Mesh & Routing',
    'mesh.title': 'Self-contained private mesh, zero-proxy execution.',
    'mesh.sub':
      'No external VPN to maintain—and your harness subscriptions stay strictly on the machine where you signed in. Pebble connects peers over its own QUIC tunnel and splits work cleanly across devices.',
    'clients.kicker': 'Native Clients',
    'clients.title': 'Quiet, fast, and native on every screen.',
    'clients.sub':
      'Pure white and pure black neutral chrome, system typography, per-bot ceramic glaze pebble avatars, and native English / Simplified Chinese support.',
    'client.macos.desc':
      'Native SwiftUI app with NSStatusItem menu bar launcher, Liquid Glass toolbars, fullscreen split Stage, and ScreenCaptureKit 4K60 capture.',
    'client.ios.desc':
      'Native SwiftUI client with unified multi-bot Dynamic Island & Lock Screen Live Activities, APNs badges, and trackpad Remote Desktop v2.',
    'client.android.desc':
      'Native Kotlin & Jetpack Compose Material 3 client with ongoing tool-trail notifications and MediaCodec hardware Remote Desktop v2.',
    'client.cli.desc':
      'Single Go binary with embedded Vite/React Web UI, headless daemon, interactive terminal chat, and zero-port-22 pebble ssh.',
    'client.cta.release': 'Download',
    'client.cta.source': 'Build from source',
    'client.current': 'Current device',
    'dl.other': 'All platforms',
    'dl.ios': 'iOS & iPadOS Setup',
    'sec.kicker': 'Security',
    'sec.title': 'Local data. Explicit boundaries.',
    'sec.1.title': 'Zero-trust peer mTLS',
    'sec.1.desc':
      'Ed25519 PeerID mutual TLS 1.3 with post-quantum KEX and live ClusterManifest revocation—no static cluster passwords and no exposed SSH port 22.',
    'sec.2.title': 'Zero credential proxying',
    'sec.2.desc':
      'CLI OAuth sessions and API keys stay strictly on the peer where you authenticated. Config rewrites preserve ${VAR} references on disk.',
    'sec.3.title': 'Scoped workers & secrets',
    'sec.3.desc':
      'Computer-use workers enforce a 4-tool allowlist, StreamSSH pins allowed workspace roots, and request_secret collapses into a redacted receipt.',
    'footer.copy': 'MIT License · Built with Go, SwiftUI, Jetpack Compose, and React.',
    'footer.docs': 'Architecture Docs',
    'footer.zh': '中文 README',
    'footer.en': 'English README',
  },
  zh: {
    'nav.demo': '界面演示',
    'nav.features': '核心能力',
    'nav.mesh': '自建内网',
    'nav.clients': '全平台客户端',
    'nav.security': '安全边界',
    'nav.download': '下载版本',
    'hero.eyebrow': '分布式 Bot · 多 Agent 编排 · 自建轻量 QUIC 内网',
    'hero.title': '你的分布式 Bot，跨设备协同运行。',
    'hero.sub':
      '编排你已有的开源与闭源 Agent Harness，直接复用现有会员与 Token；让 Bot 配置、操作与项目在多设备间同步，并通过自建轻量内网获得低干扰的原生远程桌面。',
    'hero.cta.download': '下载最新 Release',
    'hero.cta.github': '体验交互界面',
    'hero.copy': '复制',
    'hero.copied': '已复制',
    'hero.scroll': '向下滚动体验交互界面',
    'demo.scroll': '继续浏览核心能力',
    'feat.kicker': '核心能力',
    'feat.title': '为分布式 Bot 而生的全栈设计。',
    'feat.sub':
      '多端配置与项目同步、复用现有 Harness 订阅的多 Agent 编排、低干扰原生远程桌面，以及无需外部 VPN 的自建轻量加密内网。',
    'card.model.title': '01 · 多端同步的分布式 Bot',
    'card.model.desc':
      'Bot 配置在多台设备间保持一致，可分布式驻留在最合适的机器上持续运行；对话操作、长期记忆与已注册项目自动跨端同步。',
    'card.harnesses.title': '02 · 编排 10 款现有 Harness 订阅',
    'card.harnesses.desc':
      '统一编排 OpenCode、Claude Code、Codex 等 10 款开源与闭源 Harness，原生复用你已有的会员与 Token，告别重复付费。',
    'card.stage.title': '03 · 低干扰原生远程桌面',
    'card.stage.desc':
      '通过穿透与 QUIC Datagram 4K60 隧道赋予 Bot 原生桌面操作能力。优先隔离浏览器与虚拟显示、遵守键鼠让位租约，遇 2FA 自动暂停交由人工接管。',
    'card.mesh.title': '04 · 自建轻量内网，告别臃肿 VPN',
    'card.mesh.desc':
      '不再依赖臃肿的 Tailscale / Tailnet 或系统级 TUN 网卡。内置纯 Go 用户态 QUIC 私有内网，配以 Ed25519 + 后量子 mTLS、局域网 mDNS 发现与 SAS 核验。',
    'card.ripple.title': '05 · 独立 Worktree 多 Agent Ripple 协作',
    'card.ripple.desc':
      '在隔离的 Git Worktree 中并行派生子 Bot 分工执行，实时检视每个任务的 Diff 与测试结果，一键全部合入目标分支或无损回滚。',
    'card.memory.title': '06 · 文件优先 Markdown 记忆与 Dream',
    'card.memory.desc':
      '工作区内的普通 Markdown 文件作为唯一事实源，配合本地 SQLite FTS5 与本机 GGUF / 跨节点 Embedding 混合检索，每日 Dream 自动提炼沉淀。',
    'card.secrets.title': '07 · 零落库私密密钥卡',
    'card.secrets.desc':
      '需要登录、验证码、API Token 或 sudo 密钥时，通过隔离卡片支持系统密码库与 1Password 填入；密文绝不进入聊天记录与 LLM 上下文。',
    'card.routing.title': '08 · 零代理路由与免端口 SSH',
    'card.routing.desc':
      'CLI 登录态与订阅严格留在 AI 运行设备，通过固定工作区的 StreamSSH 远程操控 GPU 或 Linux 节点，免开 22 端口且绝不代理个人凭据。',
    'card.steer.title': '09 · 运行中软插话与虚线队列',
    'card.steer.desc':
      'Bot 执行过程中可随时软插话微调方向，或把后续指令叠入虚线气泡排队；内置斜杠命令与实时上下文缓存环。',
    'card.workspace.title': '10 · 全屏双列工作台与全部屏幕墙',
    'card.workspace.desc':
      '一键展开双列 Stage，左侧延续对话、右侧多标签切换 Ripple、远程桌面 v2 与工作区文件，或切至 16:9 多设备实况屏幕墙。',
    'card.clients.title': '11 · 全平台原生客户端与灵动岛',
    'card.clients.desc':
      '覆盖 macOS、iOS、iPadOS、Android 与内嵌 Web，配备菜单栏快速切换、多 Bot 统一灵动岛实时活动与移动端硬件解码远程桌面。',
    'card.sync.title': '12 · 离线 HLC 同步与主从容灾',
    'card.sync.desc':
      '基于混合逻辑时钟与 Negentropy 集合对账自动合并离线变更，配合 LeaseEpoch 租约自动接管，主力设备休眠时 Bot 照常运行。',
    'mesh.kicker': '自建内网与路由',
    'mesh.title': '内置轻量穿透内网，订阅凭据永不离机。',
    'mesh.sub':
      '无需维护重型外部 VPN，个人 Harness 订阅与登录态也严格留在原设备。Pebble 通过自研 QUIC 隧道直连各节点，按需在 AI 运行设备与目标设备间零代理分工。',
    'clients.kicker': '全平台原生客户端',
    'clients.title': '纯白与纯黑，安静克制，全端原生。',
    'clients.sub':
      '遵循各平台原生控件与系统字号标尺，配备 7 色釉面鹅卵石头像，原生内置简体中文与英文。',
    'client.macos.desc':
      '原生 SwiftUI 应用，配备 NSStatusItem 菜单栏（展示 Bot 头像与待办）、Liquid Glass 顶栏、双列 Stage 与 ScreenCaptureKit 4K60 采集。',
    'client.ios.desc':
      '原生 SwiftUI 客户端，支持多 Bot 统一灵动岛与锁屏 Live Activity、APNs 未读角标与触控板远程桌面 v2。',
    'client.android.desc':
      '原生 Kotlin + Jetpack Compose Material 3 客户端，支持工具轨迹进行中通知与 MediaCodec 硬件解码远程桌面 v2。',
    'client.cli.desc':
      '单文件 Go 二进制，内嵌零 CDN 的 Vite/React Web UI、无头守护进程、终端对话与免开 22 端口的 pebble ssh。',
    'client.cta.release': '前往下载',
    'client.cta.source': '源码编译',
    'client.current': '当前设备',
    'dl.other': '全部平台',
    'dl.ios': '查看 iOS 安装方式',
    'sec.kicker': '安全边界',
    'sec.title': '数据留在本地，权限清晰可控。',
    'sec.1.title': '零信任设备双向认证',
    'sec.1.desc':
      '基于 Ed25519 PeerID 双向 TLS 1.3 与后量子密钥交换，配合 ClusterManifest 实时吊销，无静态集群密码，无需暴露 22 端口。',
    'sec.2.title': '绝不代理个人凭据',
    'sec.2.desc':
      '各 CLI 的 OAuth 与 API Key 仅留在原设备；界面更新配置时保留磁盘上的 ${VAR} 引用不落明文。',
    'sec.3.title': '最小权限执行器与密钥回执',
    'sec.3.desc':
      '桌面执行器锁定 4 工具白名单，StreamSSH 固定工作区根目录，密钥卡提交后即时销毁，仅留无密文回执。',
    'footer.copy': 'MIT 开源许可 · 基于 Go、SwiftUI、Jetpack Compose 与 React 构建。',
    'footer.docs': '架构文档',
    'footer.zh': '简体中文 README',
    'footer.en': 'English README',
  },
};

let currentLang = detectLang();
let currentTheme = detectTheme();
let demoController = null;

function detectLang() {
  const saved = localStorage.getItem('pebble-site-lang');
  if (saved === 'en' || saved === 'zh') return saved;
  return navigator.language && navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en';
}

function detectTheme() {
  const saved = localStorage.getItem('pebble-site-theme');
  if (saved === 'light' || saved === 'dark') return saved;
  return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches
    ? 'dark'
    : 'light';
}

function t(key) {
  return (I18N[currentLang] && I18N[currentLang][key]) || I18N.en[key] || key;
}

function applyTheme(theme) {
  currentTheme = theme;
  document.documentElement.setAttribute('data-theme', theme);
  localStorage.setItem('pebble-site-theme', theme);
  const btn = document.getElementById('theme-toggle');
  if (btn) {
    btn.textContent = theme === 'dark' ? (currentLang === 'zh' ? '浅色' : 'Light') : (currentLang === 'zh' ? '深色' : 'Dark');
    btn.setAttribute('aria-label', theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
  }
  if (demoController) demoController.render();
}

function applyLang(lang) {
  currentLang = lang;
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  localStorage.setItem('pebble-site-lang', lang);

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    el.textContent = t(key);
  });

  const langBtn = document.getElementById('lang-toggle');
  if (langBtn) langBtn.textContent = lang === 'zh' ? 'EN' : '中文';

  applyTheme(currentTheme);
  renderDownloadTargets();
}

// Release download auto-detection
const REPO_SLUG = 'jarvisluk/pebble';
const FALLBACK_VERSION = '0.2.97';
const RELEASES_PAGE_URL = `https://github.com/${REPO_SLUG}/releases/latest`;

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
      [new RegExp(`^pebble_.*_windows_${a}\\.zip$`, 'i'), /^pebble_.*_windows_amd64\.zip$/i],
      `pebble_${ver}_windows_${a}.zip`,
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
      url: '#clients',
      filename: 'apps/apple',
      label: { en: 'iOS & iPadOS Setup', zh: '查看 iOS 安装方式' },
      ext: 'SwiftUI · apps/apple',
      isAnchor: true,
    };
  }

  return {
    url: RELEASES_PAGE_URL,
    filename: '',
    label: { en: 'Download Latest Release', zh: '下载最新 Release' },
    ext: latestRelease.tag,
  };
}

function renderDownloadTargets() {
  const dl = resolvePlatformDownload(detectedPlatform.os, detectedPlatform.arch);
  const heroBtn = document.getElementById('hero-download-btn');
  const heroMeta = document.getElementById('hero-download-meta');

  if (heroBtn) {
    heroBtn.textContent = dl.label[currentLang] || dl.label.en;
    heroBtn.href = dl.url;
    if (dl.isAnchor) {
      heroBtn.removeAttribute('download');
      heroBtn.removeAttribute('rel');
    } else if (dl.filename) {
      heroBtn.setAttribute('download', dl.filename);
      heroBtn.setAttribute('rel', 'noopener');
    }
  }

  if (heroMeta) {
    const otherText = t('dl.other');
    const parts = [`<span>${latestRelease.tag}</span>`];
    if (dl.filename && !dl.isAnchor) {
      parts.push(`<span>·</span><code>${dl.filename}</code>`);
    } else if (dl.ext) {
      parts.push(`<span>·</span><span>${dl.ext}</span>`);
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

  const macDl = resolvePlatformDownload('macos', detectedPlatform.os === 'macos' ? detectedPlatform.arch : 'arm64');
  const androidDl = resolvePlatformDownload('android', 'arm64');
  const cliOs = detectedPlatform.os === 'windows' ? 'windows' : 'linux';
  const cliArch = (detectedPlatform.os === 'windows' || detectedPlatform.os === 'linux') ? detectedPlatform.arch : 'amd64';
  const cliDl = resolvePlatformDownload(cliOs, cliArch);

  const macLink = document.querySelector('[data-download-platform="macos"]');
  if (macLink) {
    macLink.href = macDl.url;
    macLink.setAttribute('download', macDl.filename);
    macLink.setAttribute('rel', 'noopener');
  }
  const androidLink = document.querySelector('[data-download-platform="android"]');
  if (androidLink) {
    androidLink.href = androidDl.url;
    androidLink.setAttribute('download', androidDl.filename);
    androidLink.setAttribute('rel', 'noopener');
  }
  const cliLink = document.querySelector('[data-download-platform="cli"]');
  const cliExt = document.getElementById('cli-platform-ext');
  if (cliLink) {
    cliLink.href = cliDl.url;
    cliLink.setAttribute('download', cliDl.filename);
    cliLink.setAttribute('rel', 'noopener');
  }
  if (cliExt) {
    cliExt.textContent = cliDl.ext;
  }
}

async function fetchLatestRelease() {
  try {
    const resp = await fetch(`https://api.github.com/repos/${REPO_SLUG}/releases/latest`, {
      headers: { Accept: 'application/vnd.github+json' },
    });
    if (!resp.ok) return;
    const data = await resp.json();
    if (data && data.tag_name) {
      latestRelease = {
        tag: data.tag_name,
        version: data.tag_name.replace(/^v/, ''),
        assets: Array.isArray(data.assets) ? data.assets : [],
      };
      renderDownloadTargets();
    }
  } catch {
    // Offline fallback stays on FALLBACK_VERSION
  }
}

// Hero BOT parade: pure black-screen tight playful huddle -> BOTs hop out to surrounding spots FIRST -> background text fades in cleanly with zero overlap
function initHeroPebbleParade() {
  const root = document.documentElement;
  const constellation = document.querySelector('.pebble-constellation');
  const clearIntro = () => {
    delete root.dataset.intro;
  };

  if (!constellation) {
    clearIntro();
    return;
  }

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  const skip = reduced || window.innerWidth <= 900 || typeof Element.prototype.animate !== 'function' || (location.hash && location.hash !== '#top');
  if (skip) {
    clearIntro();
    if (window.innerWidth > 900) {
      fireHeroConfettiBurst({ reduced: true });
    }
    return;
  }

  const order = ['.flock-2', '.flock-1', '.flock-6', '.flock-4', '.flock-3', '.flock-5'];
  const items = order.map((sel) => constellation.querySelector(sel)).filter(Boolean);
  if (items.length < 2) {
    clearIntro();
    return;
  }

  const stageRect = constellation.getBoundingClientRect();
  if (stageRect.width < 100) {
    clearIntro();
    return;
  }

  root.dataset.intro = 'blackout';
  constellation.classList.add('is-parading');

  // Cozy, tightly snuggled layered huddle (compensating for SVG canvas padding so pebbles press right up next to each other like a playful group hug)
  const PARADE_SCALE = 1.14;
  const cx = stageRect.width / 2;
  const cy = Math.round(stageRect.height * 0.42);
  // Hand-tuned cozy cluster offsets (x, y, zIndex, tiltDeg) for order: [blue, coral, olive, sub-mint, big-mint, lavender]
  const huddlePos = [
    { x: -136, y: 14, z: 5, rot: -10 }, // .flock-2 blue (left anchor)
    { x: -58, y: -40, z: 3, rot: 11 },  // .flock-1 coral (peeking over shoulder)
    { x: -28, y: 38, z: 6, rot: -7 },   // .flock-6 olive (snuggled low in front)
    { x: 16, y: -56, z: 7, rot: 15 },   // .flock-4 tiny mint (perched playfully high)
    { x: 64, y: -2, z: 4, rot: -6 },    // .flock-3 big mint (flagship right-center)
    { x: 154, y: 20, z: 3, rot: 12 },   // .flock-5 lavender (snuggled right)
  ];
  const rects = items.map((el) => el.getBoundingClientRect());

  // Trigger celebratory ceramic-glaze confetti & wavy ribbon burst right as the 6 BOTs leap outward!
  const burstTimer = setTimeout(() => {
    fireHeroConfettiBurst({ reduced: false });
  }, 820);

  // Beat 3: reveal the background headline ONLY AFTER the BOTs have cleared the center
  const revealTimer = setTimeout(() => {
    root.dataset.intro = 'reveal';
  }, 1480);

  const animations = [];

  items.forEach((el, i) => {
    const rect = rects[i];
    const pose = huddlePos[i] || { x: 0, y: 0, z: 4, rot: 0 };
    el.style.zIndex = String(pose.z);

    const homeX = rect.left - stageRect.left + rect.width / 2;
    const homeY = rect.top - stageRect.top + rect.height / 2;
    const slotX = cx + pose.x;
    const slotY = cy + pose.y;

    const dx = Math.round(slotX - homeX);
    const dy = Math.round(slotY - homeY);
    const midX = Math.round(dx * 0.46);
    const midY = Math.round(Math.min(dy, 0) - 108 - (i % 2) * 26);
    const rot0 = pose.rot;
    const tilt = dx > 0 ? -18 : 18;

    // Beat 1: cozy snuggled huddle + playful buddy wiggle -> Beat 2: hop out to home spots FIRST
    const popDelay = 35 + i * 55;
    const popPeak = popDelay + 170;
    const popLand = popDelay + 300;
    const wiggleAt = popLand + 150;
    const hopStart = 840 + i * 88;
    const hopDur = 640;
    const totalDur = hopStart + hopDur;
    const at = (ms) => Math.max(0, Math.min(1, ms / totalDur));

    const keyframes = [
      { offset: 0, opacity: 0, transform: `translate(${dx}px, ${dy + 34}px) scale(0.18) rotate(${rot0}deg)` },
      { offset: at(popDelay), opacity: 0, transform: `translate(${dx}px, ${dy + 34}px) scale(0.18) rotate(${rot0}deg)` },
      { offset: at(popPeak), opacity: 1, transform: `translate(${dx}px, ${dy - 16}px) scale(${(PARADE_SCALE * 1.12).toFixed(2)}, ${(PARADE_SCALE * 0.92).toFixed(2)}) rotate(${rot0}deg)`, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' },
      { offset: at(popLand), opacity: 1, transform: `translate(${dx}px, ${dy}px) scale(${PARADE_SCALE}) rotate(${rot0}deg)` },
      { offset: at(Math.min(wiggleAt, hopStart - 130)), opacity: 1, transform: `translate(${dx + (i % 2 === 0 ? 5 : -5)}px, ${dy - 12}px) scale(${(PARADE_SCALE * 1.03).toFixed(2)}) rotate(${-rot0 * 0.55}deg)` },
      { offset: at(hopStart - 70), opacity: 1, transform: `translate(${dx}px, ${dy}px) scale(${PARADE_SCALE}) rotate(${rot0 * 0.45}deg)` },
      { offset: at(hopStart), opacity: 1, transform: `translate(${dx}px, ${dy + 13}px) scale(${(PARADE_SCALE * 1.14).toFixed(2)}, ${(PARADE_SCALE * 0.84).toFixed(2)}) rotate(0deg)`, easing: 'cubic-bezier(0.2, 0.9, 0.3, 1)' },
      { offset: at(hopStart + hopDur * 0.42), opacity: 1, transform: `translate(${midX}px, ${midY}px) scale(0.96, 1.16) rotate(${tilt}deg)`, easing: 'cubic-bezier(0.32, 0, 0.22, 1)' },
      { offset: at(hopStart + hopDur * 0.82), opacity: 1, transform: `translate(0px, 7px) scale(1.14, 0.86) rotate(${Math.round(-tilt * 0.25)}deg)`, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' },
      { offset: at(hopStart + hopDur * 0.93), opacity: 1, transform: 'translate(0px, -4px) scale(0.97, 1.04) rotate(0deg)' },
      { offset: 1, opacity: 1, transform: 'translate(0px, 0px) scale(1, 1) rotate(0deg)' },
    ];

    const anim = el.animate(keyframes, { duration: totalDur, fill: 'both' });
    animations.push(anim.finished.catch(() => {}));
  });

  // Playful bonus: clicking any hero BOT pops a mini ceramic-glaze ribbon burst around it
  items.forEach((el) => {
    el.addEventListener('click', () => {
      const host = document.getElementById('hero-confetti');
      if (!host) return;
      const hr = host.getBoundingClientRect();
      const er = el.getBoundingClientRect();
      spawnMiniConfettiPop(host, er.left - hr.left + er.width / 2, er.top - hr.top + er.height / 2);
    });
  });

  Promise.all(animations).then(() => {
    clearTimeout(revealTimer);
    clearTimeout(burstTimer);
    items.forEach((el) => { el.style.zIndex = ''; });
    constellation.classList.remove('is-parading');
    clearIntro();
  });
}

const CONFETTI_COLORS = ['#7aaa98', '#d9774b', '#5b8bb5', '#9a7bc0', '#7fa14a', '#c49a3c'];

function makeConfettiNode(kind, color) {
  const el = document.createElement('div');
  el.className = 'hc-piece';
  if (kind === 'wave') {
    el.innerHTML = `<svg width="56" height="22" viewBox="0 0 56 22" fill="none"><path d="M3 15 Q14 2 27 12 T53 7" stroke="${color}" stroke-width="5" stroke-linecap="round"/></svg>`;
  } else if (kind === 'curl') {
    el.innerHTML = `<svg width="40" height="24" viewBox="0 0 40 24" fill="none"><path d="M4 19 C10 4, 24 4, 24 13 C24 19, 32 18, 36 8" stroke="${color}" stroke-width="4.5" stroke-linecap="round"/></svg>`;
  } else if (kind === 'arc') {
    el.innerHTML = `<svg width="38" height="18" viewBox="0 0 38 18" fill="none"><path d="M4 14 Q19 1 34 12" stroke="${color}" stroke-width="4.8" stroke-linecap="round"/></svg>`;
  } else if (kind === 'tag') {
    el.innerHTML = `<span class="hc-tag" style="width:14px;height:10px;background:${color}"></span>`;
  } else {
    el.innerHTML = `<span class="hc-strip" style="width:${kind === 'long' ? 30 : 20}px;height:${kind === 'long' ? 6 : 8}px;background:${color}"></span>`;
  }
  return el;
}

function fireHeroConfettiBurst({ reduced = false } = {}) {
  const host = document.getElementById('hero-confetti');
  if (!host) return;
  host.innerHTML = '';

  const rect = host.getBoundingClientRect();
  const halfW = Math.max(460, rect.width / 2);
  const halfH = Math.max(240, rect.height / 2);

  // 16 outer-perimeter radial framing ribbons & confetti pieces that burst from center and settle into a joyful frozen-burst ring around the 6 BOTs (never overlapping the headline)
  const settledSpecs = [
    // Top-left radial spray
    { rx: -0.72, ry: -0.96, rot: -34, kind: 'wave',  color: '#d9774b' },
    { rx: -0.48, ry: -0.96, rot: -62, kind: 'arc',   color: '#7aaa98' },
    { rx: -0.60, ry: -0.66, rot: -22, kind: 'long',  color: '#c49a3c' },
    { rx: -1.02, ry: -0.40, rot: -16, kind: 'tag',   color: '#9a7bc0' },
    // Left & bottom-left radial spray
    { rx: -1.04, ry:  0.40, rot:  18, kind: 'curl',  color: '#c49a3c' },
    { rx: -0.82, ry:  0.74, rot:  38, kind: 'wave',  color: '#5b8bb5' },
    { rx: -0.54, ry:  0.90, rot:  52, kind: 'arc',   color: '#7fa14a' },
    { rx: -0.34, ry:  0.98, rot:  70, kind: 'strip', color: '#d9774b' },
    // Top-right radial spray
    { rx:  0.48, ry: -0.96, rot:  62, kind: 'arc',   color: '#c49a3c' },
    { rx:  0.62, ry: -0.68, rot:  24, kind: 'long',  color: '#7fa14a' },
    { rx:  0.68, ry: -1.04, rot:  28, kind: 'wave',  color: '#7aaa98' },
    { rx:  1.06, ry: -0.68, rot:  18, kind: 'tag',   color: '#d9774b' },
    // Right & bottom-right radial spray
    { rx:  1.02, ry:  0.02, rot: -14, kind: 'curl',  color: '#d9774b' },
    { rx:  0.82, ry:  0.74, rot: -36, kind: 'wave',  color: '#9a7bc0' },
    { rx:  0.54, ry:  0.90, rot: -50, kind: 'arc',   color: '#5b8bb5' },
    { rx:  0.34, ry:  0.98, rot: -68, kind: 'strip', color: '#7aaa98' },
  ];

  settledSpecs.forEach((s, idx) => {
    const node = makeConfettiNode(s.kind, s.color);
    const tx = Math.round(s.rx * halfW * 0.90);
    const ty = Math.round(s.ry * halfH * 0.88);
    node.style.setProperty('--tx', `${tx}px`);
    node.style.setProperty('--ty', `${ty}px`);
    node.style.setProperty('--tr', `${s.rot}deg`);
    node.style.setProperty('--sx', `${idx % 2 === 0 ? 4 : -4}px`);
    node.style.setProperty('--sway-delay', `${(-idx * 0.45).toFixed(2)}s`);
    host.append(node);

    if (reduced || typeof node.animate !== 'function') {
      node.style.opacity = '0.9';
      node.classList.add('is-settled');
      return;
    }

    const spin = s.rot + (idx % 2 === 0 ? 240 : -240);
    const overshootX = Math.round(tx * 1.14);
    const overshootY = Math.round(ty * 1.14 - 16);
    const anim = node.animate(
      [
        { offset: 0, opacity: 0, transform: 'translate(0px, 0px) scale(0.2) rotate(0deg)' },
        { offset: 0.14, opacity: 1, transform: `translate(${Math.round(tx * 0.36)}px, ${Math.round(ty * 0.36 - 28)}px) scale(1.22, 0.7) rotate(${Math.round(spin * 0.45)}deg)` },
        { offset: 0.62, opacity: 0.98, transform: `translate(${overshootX}px, ${overshootY}px) scale(1.05, 0.9) rotate(${Math.round(spin * 0.92)}deg)`, easing: 'cubic-bezier(0.16, 1, 0.3, 1)' },
        { offset: 1, opacity: 0.9, transform: `translate(${tx}px, ${ty}px) scale(1, 1) rotate(${s.rot}deg)` },
      ],
      { duration: 940 + (idx % 4) * 65, delay: (idx % 5) * 20, fill: 'forwards', easing: 'cubic-bezier(0.12, 0.9, 0.24, 1)' },
    );
    anim.finished.then(() => {
      node.style.opacity = '0.9';
      node.classList.add('is-settled');
      anim.cancel();
    }).catch(() => {
      node.style.opacity = '0.9';
      node.classList.add('is-settled');
    });
  });

  if (reduced || typeof Element.prototype.animate !== 'function') return;

  // 22 extra high-energy celebratory streamers & confetti pieces that shoot radially, tumble with gravity, and fade cleanly
  const kinds = ['wave', 'curl', 'arc', 'long', 'strip', 'tag'];
  for (let i = 0; i < 22; i++) {
    const angle = (Math.PI * 2 * i) / 22 + ((i % 3) - 1) * 0.12;
    const dist = 220 + (i % 5) * 76;
    const bx = Math.round(Math.cos(angle) * dist * 1.38);
    const by = Math.round(Math.sin(angle) * dist * 0.88 - 30);
    const fallY = by + 84 + (i % 4) * 26;
    const spin = (i % 2 === 0 ? 1 : -1) * (280 + (i % 4) * 100);
    const node = makeConfettiNode(kinds[i % kinds.length], CONFETTI_COLORS[i % CONFETTI_COLORS.length]);
    host.append(node);

    const anim = node.animate(
      [
        { offset: 0, opacity: 0, transform: 'translate(0px, 0px) scale(0.2) rotate(0deg)' },
        { offset: 0.12, opacity: 1, transform: `translate(${Math.round(bx * 0.42)}px, ${Math.round(by * 0.42 - 22)}px) scale(1.2, 0.62) rotate(${Math.round(spin * 0.35)}deg)` },
        { offset: 0.56, opacity: 0.95, transform: `translate(${bx}px, ${by}px) scale(0.95, 1.12) rotate(${Math.round(spin * 0.78)}deg)`, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' },
        { offset: 1, opacity: 0, transform: `translate(${Math.round(bx * 1.12)}px, ${fallY}px) scale(0.7, 0.45) rotate(${spin}deg)` },
      ],
      { duration: 1220 + (i % 4) * 130, delay: (i % 6) * 20, fill: 'forwards', easing: 'cubic-bezier(0.14, 0.88, 0.28, 1)' },
    );
    anim.finished.then(() => node.remove()).catch(() => node.remove());
  }
}

function spawnMiniConfettiPop(host, x, y) {
  if (typeof Element.prototype.animate !== 'function') return;
  const kinds = ['curl', 'arc', 'long', 'strip', 'wave', 'tag'];
  for (let i = 0; i < 12; i++) {
    const angle = (Math.PI * 2 * i) / 12 + (i % 2) * 0.18;
    const dist = 72 + (i % 3) * 36;
    const bx = Math.round(Math.cos(angle) * dist);
    const by = Math.round(Math.sin(angle) * dist - 20);
    const node = makeConfettiNode(kinds[i % kinds.length], CONFETTI_COLORS[i % CONFETTI_COLORS.length]);
    node.style.left = `${x}px`;
    node.style.top = `${y}px`;
    host.append(node);
    const spin = (i % 2 === 0 ? 1 : -1) * (200 + i * 24);
    const anim = node.animate(
      [
        { offset: 0, opacity: 1, transform: 'translate(0px, 0px) scale(0.35) rotate(0deg)' },
        { offset: 0.55, opacity: 0.96, transform: `translate(${bx}px, ${by}px) scale(1.05, 0.74) rotate(${Math.round(spin * 0.7)}deg)` },
        { offset: 1, opacity: 0, transform: `translate(${Math.round(bx * 1.2)}px, ${by + 46}px) scale(0.6) rotate(${spin}deg)` },
      ],
      { duration: 780 + (i % 3) * 90, fill: 'forwards', easing: 'cubic-bezier(0.14, 0.88, 0.28, 1)' },
    );
    anim.finished.then(() => node.remove()).catch(() => node.remove());
  }
}

// Staged opening scroll: snappy Apple-style responsive paging + instant direction-reversal + zero mid-gap stranding
function initStagedScroll() {
  const heroEl = document.getElementById('hero-stage-1');
  const demoEl = document.getElementById('demo-stage');
  const featEl = document.getElementById('features');
  if (!heroEl || !demoEl || !featEl) return;

  const NAV_H = 60;
  const root = document.documentElement;
  const stageDots = Array.from(document.querySelectorAll('#stage-rail .stage-dot'));
  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  let currentStage = 0; // 0: hero, 1: demo, 2: content
  let isTransitioning = false;
  let isSettling = false;
  let lastTransitionDir = 0; // -1 up, +1 down
  let animRaf = 0;
  let animEndAt = 0;
  let lastScrollY = window.scrollY;
  let lastScrollDir = 0;
  let settleTimer = 0;

  // Tight inertia firewall: blocks leftover decay of a single flick, but immediately yields to a fresh or opposite swipe
  let awaitingGestureEnd = false;
  let lastWheelAt = 0;
  let lastAbsDelta = 0;
  let gestureAccum = 0;
  let pullResetTimer = 0;

  function stageTop(stage) {
    if (stage === 0) return 0;
    if (stage === 1) return Math.max(0, demoEl.offsetTop - NAV_H);
    return Math.max(0, featEl.offsetTop - NAV_H);
  }

  function setStageVisual(stage) {
    currentStage = stage;
    root.dataset.stage = stage === 0 ? 'hero' : stage === 1 ? 'demo' : 'content';
    stageDots.forEach((dot, idx) => dot.classList.toggle('active', idx === stage));
  }

  function setPull(px) {
    root.style.setProperty('--hero-pull', currentStage === 0 ? `${px}px` : '0px');
    root.style.setProperty('--demo-pull', currentStage === 1 ? `${px}px` : '0px');
  }

  function clearPull() {
    root.style.setProperty('--hero-pull', '0px');
    root.style.setProperty('--demo-pull', '0px');
  }

  function cancelActiveScroll() {
    if (animRaf) cancelAnimationFrame(animRaf);
    animRaf = 0;
    isTransitioning = false;
    isSettling = false;
    root.classList.remove('is-stage-scrolling');
  }

  function animateScrollTo(targetY, nextStage, duration = 520, { settle = false } = {}) {
    if (animRaf) cancelAnimationFrame(animRaf);
    clearTimeout(settleTimer);
    clearPull();

    const startY = window.scrollY;
    const dist = targetY - startY;
    lastTransitionDir = dist === 0 ? lastTransitionDir : dist > 0 ? 1 : -1;
    setStageVisual(nextStage);

    if (reduced || Math.abs(dist) < 2) {
      window.scrollTo(0, targetY);
      isTransitioning = false;
      isSettling = false;
      lastScrollY = window.scrollY;
      return;
    }

    isTransitioning = true;
    isSettling = settle;
    if (!settle) awaitingGestureEnd = true;
    gestureAccum = 0;
    root.classList.add('is-stage-scrolling');

    const startTime = performance.now();
    // Snappy Apple-like quartic ease-out (instant launch, crisp landing)
    const easeOutSnap = (p) => 1 - Math.pow(1 - p, 4);

    const step = (now) => {
      const p = Math.min(1, (now - startTime) / duration);
      window.scrollTo(0, Math.round(startY + dist * easeOutSnap(p)));
      if (p < 1) {
        animRaf = requestAnimationFrame(step);
      } else {
        animRaf = 0;
        isTransitioning = false;
        isSettling = false;
        animEndAt = Date.now();
        lastScrollY = window.scrollY;
        root.classList.remove('is-stage-scrolling');
      }
    };
    animRaf = requestAnimationFrame(step);
  }

  function goToStage(stage, duration = 520, opts = {}) {
    const clamped = Math.max(0, Math.min(2, stage));
    animateScrollTo(stageTop(clamped), clamped, duration, opts);
  }

  function isOffStageSnap(y) {
    const dTop = stageTop(1);
    const fTop = stageTop(2);
    if (y >= fTop - 8) return false;
    return y > 6 && Math.abs(y - dTop) > 8;
  }

  function pickSettleStage(y, dir) {
    const dTop = stageTop(1);
    const fTop = stageTop(2);
    if (dir < 0) return y > dTop + 16 ? 1 : 0;
    if (dir > 0) return y < dTop - 16 ? 1 : 2;
    const d0 = Math.abs(y);
    const d1 = Math.abs(y - dTop);
    const d2 = Math.abs(y - fTop);
    if (d0 <= d1 && d0 <= d2) return 0;
    return d1 <= d2 ? 1 : 2;
  }

  function syncStageFromScroll() {
    const y = window.scrollY;
    if (Math.abs(y - lastScrollY) > 1) {
      lastScrollDir = y < lastScrollY ? -1 : 1;
      lastScrollY = y;
    }
    if (isTransitioning) return;

    const dTop = stageTop(1);
    const fTop = stageTop(2);
    if (y < dTop * 0.5) setStageVisual(0);
    else if (y < fTop - 120) setStageVisual(1);
    else setStageVisual(2);

    // Safety net: if native momentum or scrollbar stops mid-gap, settle crisply (interruptible on next touch)
    clearTimeout(settleTimer);
    if (!reduced && window.innerWidth > 900 && isOffStageSnap(y)) {
      settleTimer = setTimeout(() => {
        if (isTransitioning) return;
        const curY = window.scrollY;
        if (isOffStageSnap(curY)) {
          goToStage(pickSettleStage(curY, lastScrollDir), 320, { settle: true });
        }
      }, 85);
    }
  }
  syncStageFromScroll();

  document.getElementById('scroll-to-demo')?.addEventListener('click', () => goToStage(1));
  document.getElementById('scroll-to-features')?.addEventListener('click', () => goToStage(2));
  stageDots.forEach((dot) => {
    dot.addEventListener('click', () => {
      const target = Number(dot.getAttribute('data-stage-target'));
      if (!Number.isNaN(target)) goToStage(target);
    });
  });

  // Keep nav anchor clicks in sync with stage state
  document.querySelectorAll('a[href^="#"]').forEach((link) => {
    link.addEventListener('click', (e) => {
      const href = link.getAttribute('href');
      if (href === '#top') {
        e.preventDefault();
        goToStage(0);
      } else if (href === '#demo-stage') {
        e.preventDefault();
        goToStage(1);
      } else if (href === '#features') {
        e.preventDefault();
        goToStage(2);
      } else {
        clearTimeout(settleTimer);
        cancelActiveScroll();
        setStageVisual(2);
      }
    });
  });

  window.addEventListener('scroll', syncStageFromScroll, { passive: true });
  window.addEventListener('resize', () => {
    if (currentStage === 1 && !isTransitioning && window.innerWidth > 900) {
      window.scrollTo(0, stageTop(1));
    }
  });

  if (reduced) return;

  function canInnerScroll(target, deltaY) {
    let el = target instanceof Element ? target : null;
    while (el && el !== document.body) {
      if (el.id === 'app-frame') break;
      const st = window.getComputedStyle(el);
      if ((st.overflowY === 'auto' || st.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 2) {
        if (deltaY > 0 && el.scrollTop + el.clientHeight < el.scrollHeight - 2) return true;
        if (deltaY < 0 && el.scrollTop > 2) return true;
      }
      el = el.parentElement;
    }
    return false;
  }

  window.addEventListener(
    'wheel',
    (e) => {
      if (window.innerWidth <= 900) return;
      if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
      if (canInnerScroll(e.target, e.deltaY)) return;

      const now = Date.now();
      const dt = now - lastWheelAt;
      const unit = e.deltaMode === 1 ? 32 : e.deltaMode === 2 ? 400 : 1;
      const dy = e.deltaY * unit;
      const absDelta = Math.abs(dy);
      const dir = dy > 0 ? 1 : dy < 0 ? -1 : 0;
      const y = window.scrollY;
      const fTop = stageTop(2);

      const inLockedStages = currentStage === 0 || currentStage === 1 || y < fTop - 12;
      const crossingUpIntoStage1 = dy < 0 && y >= fTop - 12 && (y <= fTop + 36 || y + dy <= fTop + 24);

      if (!inLockedStages && !crossingUpIntoStage1) {
        lastWheelAt = now;
        lastAbsDelta = absDelta;
        return;
      }

      e.preventDefault();
      clearTimeout(settleTimer);

      // Immediately allow interrupting an auto-settle or reversing direction mid-transition
      const reversedDir = dir !== 0 && lastTransitionDir !== 0 && dir === -lastTransitionDir && absDelta >= 14;
      if (isSettling || (isTransitioning && reversedDir)) {
        cancelActiveScroll();
        awaitingGestureEnd = false;
        gestureAccum = 0;
      } else if (isTransitioning) {
        lastWheelAt = now;
        lastAbsDelta = absDelta;
        return;
      }

      // If off-alignment between stages, snap cleanly in the swipe direction right away
      if (isOffStageSnap(y)) {
        lastWheelAt = now;
        lastAbsDelta = absDelta;
        goToStage(pickSettleStage(y, dir || lastScrollDir), 400);
        return;
      }

      // Fast upward flick crossing from Stage 2 -> Stage 1 boundary
      if (crossingUpIntoStage1 && y > fTop + 36) {
        lastWheelAt = now;
        lastAbsDelta = absDelta;
        goToStage(1, 460);
        return;
      }

      // Tight inertia firewall: breaks immediately on direction reversal, >95ms pause, or fresh swipe spike
      if (awaitingGestureEnd) {
        const silenceBreak = dt > 95;
        const freshSwipeSpike =
          now > animEndAt + 60 &&
          absDelta >= 18 &&
          absDelta > lastAbsDelta * 1.4;
        if (!reversedDir && !silenceBreak && !freshSwipeSpike) {
          lastWheelAt = now;
          lastAbsDelta = absDelta;
          return;
        }
        awaitingGestureEnd = false;
        gestureAccum = 0;
      }

      if (dt > 130) gestureAccum = 0;
      lastWheelAt = now;
      lastAbsDelta = absDelta;
      gestureAccum += dy;

      // Responsive 1:1 damped elastic follow-through so the page visibly tracks your fingers immediately
      const damped = -Math.tanh(gestureAccum / 72) * 26;
      setPull(damped);
      clearTimeout(pullResetTimer);
      pullResetTimer = setTimeout(() => {
        gestureAccum = 0;
        clearPull();
      }, 150);

      if (currentStage === 0) {
        if (y > 4 && gestureAccum <= -10) {
          goToStage(0, 340);
          return;
        }
        if (gestureAccum >= 46) {
          goToStage(1);
          return;
        }
      }
      if (currentStage === 1) {
        if (gestureAccum >= 68) {
          goToStage(2);
          return;
        }
        if (gestureAccum <= -54) {
          goToStage(0);
          return;
        }
      }
      if (currentStage === 2 && crossingUpIntoStage1 && gestureAccum <= -50) {
        goToStage(1);
      }
    },
    { passive: false },
  );

  // Keyboard stage navigation when not typing in an input
  window.addEventListener('keydown', (e) => {
    if (window.innerWidth <= 900) return;
    const tag = (e.target && e.target.tagName) || '';
    if (tag === 'INPUT' || tag === 'TEXTAREA' || (e.target && e.target.isContentEditable)) return;

    const downKeys = e.key === 'ArrowDown' || e.key === 'PageDown' || (e.key === ' ' && !e.shiftKey);
    const upKeys = e.key === 'ArrowUp' || e.key === 'PageUp' || (e.key === ' ' && e.shiftKey);
    if (!downKeys && !upKeys) return;

    if (currentStage === 0 && downKeys) {
      e.preventDefault();
      goToStage(1);
    } else if (currentStage === 1 && downKeys) {
      e.preventDefault();
      goToStage(2);
    } else if (currentStage === 1 && upKeys) {
      e.preventDefault();
      goToStage(0);
    } else if (currentStage === 2 && upKeys && window.scrollY <= stageTop(2) + 28) {
      e.preventDefault();
      goToStage(1);
    }
  });
}

function initFeaturesCarousel() {
  const viewport = document.querySelector('#features .carousel-viewport');
  const trackEls = [
    document.getElementById('features-carousel'),
    document.getElementById('features-carousel-2'),
  ].filter(Boolean);
  const prevBtn = document.getElementById('feat-prev');
  const nextBtn = document.getElementById('feat-next');
  const dotsWrap = document.getElementById('feat-dots');
  if (!trackEls.length) return;

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Configure each row: Row 1 glides left (+38px/s), Row 2 glides right (-34px/s)
  const rows = trackEls.map((el, rowIdx) => {
    const origCards = Array.from(el.querySelectorAll('.carousel-card'));
    const clones = origCards.map((card) => {
      const clone = card.cloneNode(true);
      clone.setAttribute('aria-hidden', 'true');
      clone.dataset.clone = 'true';
      return clone;
    });
    clones.forEach((c) => el.append(c));
    return {
      el,
      origCards,
      clones,
      speed: rowIdx === 0 ? 38 : -34,
      loopWidth: 0,
      floatScroll: 0,
      manualAnimRaf: 0,
    };
  });

  const primaryRow = rows[0];
  if (!primaryRow.origCards.length) return;

  function measureRow(row) {
    if (row.clones[0] && row.origCards[0]) {
      row.loopWidth = row.clones[0].offsetLeft - row.origCards[0].offsetLeft;
    }
  }

  function normalizeRow(row, x) {
    if (row.loopWidth <= 0) return x;
    let v = x % row.loopWidth;
    if (v < 0) v += row.loopWidth;
    return v;
  }

  const dots = [];
  if (dotsWrap) {
    dotsWrap.innerHTML = '';
    primaryRow.origCards.forEach((_, idx) => {
      const dot = document.createElement('button');
      dot.type = 'button';
      dot.className = `carousel-dot${idx === 0 ? ' active' : ''}`;
      dot.setAttribute('aria-label', `Column ${idx + 1}`);
      dot.addEventListener('click', () => {
        rows.forEach((row) => {
          const card = row.origCards[idx % row.origCards.length];
          if (!card) return;
          const targetX = card.offsetLeft - row.origCards[0].offsetLeft;
          glideRowTo(row, targetX);
        });
      });
      dotsWrap.append(dot);
      dots.push(dot);
    });
  }

  let hovered = false;
  let pointerDown = false;
  let focused = false;
  let resumeAt = 0;
  let lastFrameAt = performance.now();

  function syncDots() {
    if (primaryRow.loopWidth <= 0 || !dots.length) return;
    const normLeft = normalizeRow(primaryRow, primaryRow.el.scrollLeft) + primaryRow.origCards[0].offsetLeft;
    let activeIdx = 0;
    let bestDist = Infinity;
    primaryRow.origCards.forEach((card, idx) => {
      const dist = Math.abs(card.offsetLeft - normLeft);
      if (dist < bestDist) {
        bestDist = dist;
        activeIdx = idx;
      }
    });
    dots.forEach((dot, idx) => dot.classList.toggle('active', idx === activeIdx));
  }

  function glideRowTo(row, targetX, duration = 420) {
    if (row.manualAnimRaf) cancelAnimationFrame(row.manualAnimRaf);
    measureRow(row);
    const startX = row.el.scrollLeft;
    const dist = targetX - startX;
    if (reduced || Math.abs(dist) < 2) {
      row.floatScroll = normalizeRow(row, targetX);
      row.el.scrollLeft = row.floatScroll;
      if (row === primaryRow) syncDots();
      return;
    }
    const startTime = performance.now();
    resumeAt = Math.max(resumeAt, startTime + duration + 1400);
    const ease = (p) => 1 - Math.pow(1 - p, 3);
    const tick = (now) => {
      const p = Math.min(1, (now - startTime) / duration);
      const cur = startX + dist * ease(p);
      row.floatScroll = normalizeRow(row, cur);
      row.el.scrollLeft = row.floatScroll;
      if (row === primaryRow) syncDots();
      if (p < 1) {
        row.manualAnimRaf = requestAnimationFrame(tick);
      } else {
        row.manualAnimRaf = 0;
      }
    };
    row.manualAnimRaf = requestAnimationFrame(tick);
  }

  function scrollByCard(dir) {
    rows.forEach((row) => {
      measureRow(row);
      const step = Math.round((row.origCards[0]?.getBoundingClientRect().width || 340) + 14);
      let target = row.el.scrollLeft + dir * step;
      if (row.loopWidth > 0 && target < 0) {
        row.el.scrollLeft += row.loopWidth;
        row.floatScroll = row.el.scrollLeft;
        target = row.el.scrollLeft + dir * step;
      }
      glideRowTo(row, target);
    });
  }

  prevBtn?.addEventListener('click', () => scrollByCard(-1));
  nextBtn?.addEventListener('click', () => scrollByCard(1));

  const hoverHost = viewport || primaryRow.el;
  hoverHost.addEventListener('mouseenter', () => { hovered = true; });
  hoverHost.addEventListener('mouseleave', () => {
    hovered = false;
    rows.forEach((row) => { row.floatScroll = row.el.scrollLeft; });
    lastFrameAt = performance.now();
  });

  rows.forEach((row) => {
    row.el.addEventListener('pointerdown', () => { pointerDown = true; });
    row.el.addEventListener('focusin', () => { focused = true; });
    row.el.addEventListener('focusout', () => {
      focused = false;
      row.floatScroll = row.el.scrollLeft;
      lastFrameAt = performance.now();
    });
    row.el.addEventListener(
      'wheel',
      (e) => {
        if (Math.abs(e.deltaX) > 2) {
          resumeAt = performance.now() + 1400;
          row.floatScroll = row.el.scrollLeft;
        }
      },
      { passive: true },
    );
    row.el.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        scrollByCard(1);
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        scrollByCard(-1);
      }
    });

    let syncRaf = 0;
    row.el.addEventListener(
      'scroll',
      () => {
        if (syncRaf) return;
        syncRaf = requestAnimationFrame(() => {
          syncRaf = 0;
          if (!row.manualAnimRaf && (hovered || pointerDown || focused || performance.now() < resumeAt)) {
            row.floatScroll = normalizeRow(row, row.el.scrollLeft);
            if (row.loopWidth > 0 && (row.el.scrollLeft >= row.loopWidth || row.el.scrollLeft < 0)) {
              row.el.scrollLeft = row.floatScroll;
            }
          }
          if (row === primaryRow) syncDots();
        });
      },
      { passive: true },
    );
  });

  window.addEventListener('pointerup', () => {
    if (!pointerDown) return;
    pointerDown = false;
    rows.forEach((row) => { row.floatScroll = row.el.scrollLeft; });
    resumeAt = performance.now() + 900;
  });

  window.addEventListener(
    'resize',
    () => {
      rows.forEach((row) => {
        measureRow(row);
        row.floatScroll = normalizeRow(row, row.el.scrollLeft);
      });
      syncDots();
    },
    { passive: true },
  );

  function autoTick(now) {
    const dt = Math.min(0.05, Math.max(0, (now - lastFrameAt) / 1000));
    lastFrameAt = now;
    if (!reduced && !hovered && !pointerDown && !focused && now >= resumeAt) {
      rows.forEach((row) => {
        if (row.loopWidth > 0 && !row.manualAnimRaf) {
          row.floatScroll = normalizeRow(row, row.floatScroll + row.speed * dt);
          row.el.scrollLeft = row.floatScroll;
        }
      });
    }
    requestAnimationFrame(autoTick);
  }

  requestAnimationFrame(() => {
    rows.forEach((row, idx) => {
      measureRow(row);
      // Stagger row 2 halfway into its loop so opposite-direction scrolling starts smoothly
      if (idx === 1 && row.loopWidth > 0) {
        row.floatScroll = Math.round(row.loopWidth * 0.45);
        row.el.scrollLeft = row.floatScroll;
      } else {
        row.floatScroll = row.el.scrollLeft;
      }
    });
    syncDots();
    lastFrameAt = performance.now();
    requestAnimationFrame(autoTick);
  });
}

function initScrollReveal() {
  const targets = document.querySelectorAll(
    '.section-head-row, .section-head, .carousel-viewport, .topo-box, .platform-card, .sec-grid .card, .code-card',
  );
  if (!targets.length) return;

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  targets.forEach((el) => {
    el.classList.add('reveal');
    const siblingIndex = Array.from(el.parentElement?.children || []).indexOf(el);
    const delay = Math.min(Math.max(siblingIndex, 0), 5) * 65;
    el.style.setProperty('--reveal-delay', `${delay}ms`);
    if (reduced) el.classList.add('is-visible');
  });

  if (reduced || typeof IntersectionObserver === 'undefined') {
    targets.forEach((el) => el.classList.add('is-visible'));
    return;
  }

  const io = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          entry.target.classList.add('is-visible');
          io.unobserve(entry.target);
        }
      }
    },
    { threshold: 0.12, rootMargin: '0px 0px -32px 0px' },
  );

  targets.forEach((el) => io.observe(el));
}

function initNavScroll() {
  const nav = document.querySelector('.nav-wrap');
  if (!nav) return;
  const sync = () => nav.classList.toggle('is-scrolled', window.scrollY > 12);
  window.addEventListener('scroll', sync, { passive: true });
  sync();
}

function initCopyButtons() {
  document.querySelectorAll('[data-copy-target]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const targetId = btn.getAttribute('data-copy-target');
      const target = document.getElementById(targetId);
      if (!target) return;
      const text = target.textContent.trim();
      try {
        await navigator.clipboard.writeText(text);
        btn.textContent = t('hero.copied');
        setTimeout(() => {
          btn.textContent = t('hero.copy');
        }, 1600);
      } catch {
        // Fallback ignored if clipboard unavailable
      }
    });
  });
}

async function init() {
  mountAllPebbles(document);
  initHeroPebbleParade();
  await detectDevicePlatform();

  demoController = initPebbleDemo(document.getElementById('app-frame'), {
    getLang: () => currentLang,
    setLang: (l) => applyLang(l),
    getTheme: () => currentTheme,
    setTheme: (th) => applyTheme(th),
  });

  document.getElementById('lang-toggle')?.addEventListener('click', () => {
    applyLang(currentLang === 'zh' ? 'en' : 'zh');
  });

  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    applyTheme(currentTheme === 'dark' ? 'light' : 'dark');
  });

  initCopyButtons();
  initStagedScroll();
  initFeaturesCarousel();
  initScrollReveal();
  initNavScroll();
  applyLang(currentLang);
  fetchLatestRelease();
}

init();
