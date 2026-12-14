export const I18N = {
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
    'client.cta.testflight': 'Join TestFlight',
    'client.current': 'Current device',
    'dl.other': 'All platforms',
    'dl.ios': 'Join TestFlight Beta',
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
      '统一编排 Gemini CLI、OpenCode、Codex 等 10 款开源与闭源 Harness，原生复用你已有的会员与 Token，告别重复付费。',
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
    'client.cta.testflight': '加入 TestFlight',
    'client.current': '当前设备',
    'dl.other': '全部平台',
    'dl.ios': '加入 TestFlight 公测',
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

export function detectLang() {
  const saved = localStorage.getItem('pebble-site-lang');
  if (saved === 'en' || saved === 'zh') return saved;
  return navigator.language && navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en';
}

export function detectTheme() {
  const saved = localStorage.getItem('pebble-site-theme');
  if (saved === 'light' || saved === 'dark') return saved;
  return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches
    ? 'dark'
    : 'light';
}

export function translate(lang, key) {
  return (I18N[lang] && I18N[lang][key]) || I18N.en[key] || key;
}
