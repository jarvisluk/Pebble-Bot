export const PEBBLE_PALETTE = [
  '#7aaa98',
  '#5b8bb5',
  '#d9774b',
  '#9a7bc0',
  '#7fa14a',
  '#e0a23a',
  '#c4605e',
];

export const HARNESS_ICONS = {
  agy: { kind: 'img', src: 'assets/harnesses/agy.svg' },
  codex: { kind: 'img', src: 'assets/harnesses/codex.svg' },
  dsh: { kind: 'img', src: 'assets/harnesses/dsh.svg' },
  opencode: {
    kind: 'svg',
    raw: '<svg fill="currentColor" fill-rule="evenodd" height="1em" style="flex:none;line-height:1" viewBox="0 0 24 24" width="1em" xmlns="http://www.w3.org/2000/svg"><path d="M16 6H8v12h8V6zm4 16H4V2h16v20z"></path></svg>',
  },
  grok: {
    kind: 'svg',
    raw: '<svg fill="currentColor" fill-rule="evenodd" height="1em" style="flex:none;line-height:1" viewBox="0 0 24 24" width="1em" xmlns="http://www.w3.org/2000/svg"><path d="M9.27 15.29l7.978-5.897c.391-.29.95-.177 1.137.272.98 2.369.542 5.215-1.41 7.169-1.951 1.954-4.667 2.382-7.149 1.406l-2.711 1.257c3.889 2.661 8.611 2.003 11.562-.953 2.341-2.344 3.066-5.539 2.388-8.42l.006.007c-.983-4.232.242-5.924 2.75-9.383.06-.082.12-.164.179-.248l-3.301 3.305v-.01L9.267 15.292M7.623 16.723c-2.792-2.67-2.31-6.801.071-9.184 1.761-1.763 4.647-2.483 7.166-1.425l2.705-1.25a7.808 7.808 0 00-1.829-1A8.975 8.975 0 005.984 5.83c-2.533 2.536-3.33 6.436-1.962 9.764 1.022 2.487-.653 4.246-2.34 6.022-.599.63-1.199 1.259-1.682 1.925l7.62-6.815"></path></svg>',
  },
};

export function getHarnessLogo(id) {
  const entry = HARNESS_ICONS[id] || HARNESS_ICONS.agy;
  const inner =
    entry.kind === 'img'
      ? `<img src="${entry.src}" alt="" width="15" height="15" />`
      : entry.raw;
  return `<span class="pb-model-logo pb-logo-${id || 'agy'}" aria-hidden="true">${inner}</span>`;
}

export const HARNESS_CATALOG = [
  { id: 'agy', label: 'Antigravity', model: 'Gemini 4 Neon', thinking: 'high' },
  { id: 'codex', label: 'Codex', model: 'GPT-6.3 Astra', thinking: 'medium' },
  { id: 'opencode', label: 'OpenCode', model: 'Auto', thinking: 'off' },
  { id: 'dsh', label: 'DeepSeek', model: 'DeepSeek V4.1', thinking: 'high' },
  { id: 'grok', label: 'Grok', model: 'Grok 4', thinking: 'high' },
];

export const SLASH_COMMANDS = [
  { name: 'status', desc: { en: 'Inspect active session & mesh status', zh: '查看当前会话与内网状态' }, src: 'hub' },
  { name: 'bots', desc: { en: 'List running bots across devices', zh: '列出各设备运行中的 Bot' }, src: 'hub' },
  { name: 'plan', desc: { en: 'Switch to read-only planning mode', zh: '切换至只读规划模式' }, src: 'harness' },
  { name: 'clear', desc: { en: 'Start a fresh context window', zh: '开启新上下文窗口' }, src: 'hub' },
];

export const SAMPLE_ATTACHMENTS = ['benchmark.log', 'DESIGN.md', 'quic-trace.json'];

export const WORKSPACE_FILES = [
  {
    path: 'MEMORY.md',
    kind: 'file',
    content: {
      en: '# Durable Memory\n\n- QUIC Datagram MTU framed at 1200B for zero-fragmentation 4K60.\n- LAN mDNS discovery filters RFC1918 interfaces.\n- SAS invite tokens expire automatically in 10 minutes.',
      zh: '# 长期记忆\n\n- QUIC Datagram 按 1200B MTU 分片，保障 4K60 零分片低延迟。\n- 局域网 mDNS 发现仅过滤 RFC1918 私网网卡。\n- SAS 邀请核验码默认 10 分钟自动过期。',
    },
  },
  {
    path: 'SOUL.md',
    kind: 'file',
    content: {
      en: '# Pebble Coordinator\n\nCoordinate multi-agent Ripples in isolated Git worktrees, verify tests before landing, and yield desktop input whenever the user moves the mouse.',
      zh: '# Pebble 总协调\n\n在独立 Git Worktree 中编排多 Agent Ripple 协作，合入前先跑测试，并在用户移动键鼠时自动让位。',
    },
  },
  {
    path: '_shared/USER.md',
    kind: 'shared',
    content: {
      en: '# Shared User Context\n\n- Preferred language: Simplified Chinese / English\n- Primary Agent Host: Mac Studio\n- Target GPU Node: predator (Linux NVENC)',
      zh: '# 跨 Bot 共享上下文\n\n- 默认语言：简体中文 / English\n- 主力运行设备：Mac Studio\n- 目标 GPU 节点：predator（Linux NVENC）',
    },
  },
];

export const ICONS = {
  plus: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg>',
  sidebar: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="4"/><path d="M9 4v16"/></svg>',
  menu: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M4 7h16M4 12h16M4 17h10"/></svg>',
  search: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>',
  sort: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7h12M3 12h9M3 17h6M18 7v10m0 0-3-3m3 3 3-3"/></svg>',
  stage: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="3"/><path d="M3 9h18"/></svg>',
  desktop: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="14" rx="2.5"/><path d="M8 21h8M12 18v3"/></svg>',
  detail: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5M9 13h6M9 17h4"/></svg>',
  settings: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>',
  back: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 18l-6-6 6-6"/></svg>',
  close: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round"><path d="M6 6l12 12M18 6 6 18"/></svg>',
  send: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M12 19V5M5 12l7-7 7 7"/></svg>',
  stop: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="7" y="7" width="10" height="10" rx="2"/></svg>',
  hand: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 11V6a2 2 0 0 0-4 0v4"/><path d="M14 10V4a2 2 0 0 0-4 0v6"/><path d="M10 10.5V6a2 2 0 0 0-4 0v8"/><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12"/></svg>',
  chev: '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 6.5L8 10l3.5-3.5"/></svg>',
  grid: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7.5" height="7.5" rx="1.8"/><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.8"/><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.8"/><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.8"/></svg>',
  ripple: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="12" cy="12" r="3"/><circle cx="12" cy="12" r="8" stroke-dasharray="4 3"/></svg>',
  files: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
  key: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="15" r="4"/><path d="M11 12l8-8M16 7l2 2M19 4l2 2"/></svg>',
  globe: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M3.6 9h16.8M3.6 15h16.8M12 3a14.5 14.5 0 0 0 0 18 14.5 14.5 0 0 0 0-18z"/></svg>',
  layers: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2 2 7l10 5 10-5-10-5zM2 12l10 5 10-5M2 17l10 5 10-5"/></svg>',
  book: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H19a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H6.5a1 1 0 0 1 0-5H20"/></svg>',
  sliders: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><path d="M4 7h16M4 17h16M9 5v4M15 15v4"/></svg>',
  git: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="6" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><circle cx="18" cy="8" r="2.5"/><path d="M6 8.5v7M18 10.5c0 4-3 5.5-9.5 5.5"/></svg>',
};

export function createInitialState() {
  return {
    view: 'chat',
    settingsTab: 'general',
    sideCollapsed: false,
    sortMode: 'recent',
    botFilter: '',
    activeBotId: 'pebble',
    deskMenuOpen: false,
    standaloneDesktop: null,
    stageOpen: false,
    stageChatOpen: true,
    stageBotMenuOpen: false,
    stageTabs: [
      { id: 'ripple', kind: 'ripple', title: { en: 'Ripple · quic-perf', zh: 'Ripple · quic-perf' }, closable: true },
      { id: 'desktop', kind: 'desktop', title: { en: 'Desktop · Mac mini', zh: '桌面 · Mac mini' }, target: 'mac-mini', closable: true },
      { id: 'files', kind: 'files', title: { en: 'Files', zh: '工作区文件' }, closable: true },
    ],
    activeStageTabId: 'ripple',
    activeFilePath: 'MEMORY.md',
    detailOpen: false,
    createOpen: false,
    createColor: '#7aaa98',
    createHarness: 'agy',
    chatSearchOpen: false,
    chatSearchQuery: '',
    ctxPopoverOpen: false,
    modelPopoverOpen: false,
    takeoverExpanded: false,
    takeoverActive: true,
    desktopYieldMode: true,
    desktopPaused: false,
    desktopTarget: 'mac-mini',
    rippleLanded: false,
    rippleDiffId: null,
    rippleTimelineOpen: false,
    defaultRunningSendMode: 'steer',
    workspaceSandbox: true,
    hidIdleYield: true,
    isolatedBrowser: true,
    memoryCount: 38,
    dreamRunning: false,
    toast: '',
    toastTimer: null,
    botStreaming: false,
    streamTimer: null,
    draft: '',
    attachments: [],
    expandedWorklogs: {},
    secretSubmitted: false,
    projects: [
      { name: 'bot-hub', branch: 'main', synced: true },
      { name: 'pebble-docs', branch: 'main', synced: true },
    ],
    peers: [
      { id: 'mac-studio', name: 'Mac Studio', role: { en: 'Primary · Antigravity + Codex', zh: '主力设备 · Antigravity + Codex' }, status: { en: 'Local', zh: '本机' }, ping: '0.4ms', local: true },
      { id: 'mac-mini', name: 'Mac mini', role: { en: 'Standard · ScreenCaptureKit', zh: '常规设备 · ScreenCaptureKit' }, status: { en: 'LAN', zh: '局域网' }, ping: '2.1ms', local: false },
      { id: 'predator', name: 'predator', role: { en: 'On-Demand · Linux NVENC · StreamSSH', zh: '按需执行 · Linux NVENC · StreamSSH' }, status: { en: 'QUIC', zh: 'QUIC 穿透' }, ping: '6.4ms', local: false },
      { id: 'iphone', name: 'iPhone Air', role: { en: 'Client Only · Live Activity', zh: '仅客户端 · Live Activity' }, status: { en: 'mTLS', zh: 'mTLS' }, ping: '9.8ms', local: false },
    ],
    bots: [
      {
        id: 'pebble',
        seed: 'pebble-4',
        color: '#7aaa98',
        name: { en: 'Pebble', zh: 'Pebble' },
        tag: { en: 'Coordinator', zh: '总协调' },
        harness: 'agy',
        model: 'Gemini 4 Neon',
        thinking: 'high',
        permMode: 'auto',
        time: '09:42',
        unread: 0,
        ctxPct: 21,
        ctxUsed: '42.8k',
        preview: { en: 'Ripple ready: 2/2 worktrees clean', zh: 'Ripple 就绪：2/2 worktree 无冲突' },
        queued: {
          en: 'Also push the new build to Mac mini after landing.',
          zh: '合入后顺手把新包部署到 Mac mini。',
        },
        messages: [
          {
            id: 'm1',
            role: 'user',
            text: {
              en: 'Run a Ripple to benchmark QUIC datagram latency and sync the release notes.',
              zh: '开一个 Ripple 任务测一下 QUIC Datagram 延迟，顺便同步更新发布说明。',
            },
          },
          {
            id: 'm2',
            role: 'worklog',
            summary: { en: 'Read 8 files, spawned 2 sub-bots · 28s', zh: '读取了 8 个文件，派生了 2 个子 Bot · 28s' },
            steps: [
              'read_file internal/desktop/quic_datagram.go',
              'spawn_ripple quic-datagram-perf (@bench, @docs)',
              'run_command make test-fast  # 0.9s PASS',
            ],
          },
          { id: 'm3', role: 'ripple-card' },
          {
            id: 'm4',
            role: 'bot',
            text: {
              en: 'Both worktrees passed <code>make test-fast</code>. Click <b>Land All</b> or open Stage to inspect the diffs.',
              zh: '两个 worktree 均已通过 <code>make test-fast</code>。你可以直接点「全部合入」，或进入工作台查看 Diff。',
            },
          },
        ],
      },
      {
        id: 'coder',
        seed: 'pebble-2',
        color: '#5b8bb5',
        name: { en: 'Coder', zh: '代码助手' },
        tag: { en: 'Codex', zh: 'Codex' },
        harness: 'codex',
        model: 'GPT-6.3 Astra',
        thinking: 'medium',
        permMode: 'auto',
        time: '09:18',
        unread: 0,
        ctxPct: 34,
        ctxUsed: '68.1k',
        preview: { en: 'NVENC HEVC 4K60 held 0.8% drops', zh: 'NVENC HEVC 4K60 丢帧率 0.8%' },
        queued: null,
        messages: [
          {
            id: 'c1',
            role: 'user',
            text: {
              en: 'Run the Linux GPU benchmark on predator without copying my Codex auth.',
              zh: '在 predator 上跑一下 Linux GPU 压测，别复制我的 Codex 登录态。',
            },
          },
          {
            id: 'c2',
            role: 'worklog',
            summary: { en: 'Routed split_remote_shell → predator · 14s', zh: '路由至远程 Shell → predator · 14s' },
            steps: [
              'execplane.resolve target=predator agentHost=mac-studio',
              'streamssh.exec ./scripts/bench-nvenc.sh --4k60',
            ],
          },
          {
            id: 'c3',
            role: 'bot',
            text: {
              en: 'Codex stayed on <b>Mac Studio</b> (Agent Host) and executed over pinned <code>StreamSSH</code> on <b>predator</b>. NVENC HEVC 4K60 held 0.8% dropped frames.',
              zh: 'Codex 留在 <b>Mac Studio</b>（AI 运行设备），通过固定工作区的 <code>StreamSSH</code> 在 <b>predator</b> 执行。NVENC HEVC 4K60 丢帧率 0.8%。',
            },
          },
        ],
      },
      {
        id: 'ops',
        seed: 'pebble-1',
        color: '#d9774b',
        name: { en: 'Ops', zh: '运维值守' },
        tag: { en: 'Desktop', zh: '桌面' },
        harness: 'opencode',
        model: 'Auto',
        thinking: 'off',
        permMode: 'ask',
        time: '08:55',
        unread: 1,
        ctxPct: 16,
        ctxUsed: '32.0k',
        preview: { en: 'Waiting for 2FA takeover on Mac mini', zh: '等待在 Mac mini 上接管 2FA' },
        queued: null,
        messages: [
          {
            id: 'o1',
            role: 'user',
            text: {
              en: 'Renew the Apple Developer certificate on Mac mini and upload the signing token.',
              zh: '帮我在 Mac mini 上续签 Apple Developer 证书，并更新签名 Token。',
            },
          },
          {
            id: 'o2',
            role: 'worklog',
            summary: { en: 'Opened isolated browser · paused for 2FA', zh: '已启动隔离浏览器 · 暂停等待 2FA' },
            steps: [
              'desktop.lease target=mac-mini mode=hid-idle-yield',
              'takeover.request reason="Passkey / 2FA verification"',
            ],
          },
          { id: 'o3', role: 'secret-card' },
        ],
      },
      {
        id: 'research',
        seed: 'pebble-6',
        color: '#9a7bc0',
        name: { en: 'Research', zh: '调研笔记' },
        tag: { en: 'Memory', zh: '记忆' },
        harness: 'agy',
        model: 'Gemini 4 Carbon',
        thinking: 'high',
        permMode: 'plan',
        time: '08:00',
        unread: 0,
        ctxPct: 48,
        ctxUsed: '96.4k',
        preview: { en: 'Morning Dream promoted 3 notes', zh: '晨间 Dream 提炼了 3 条记忆' },
        queued: null,
        messages: [
          {
            id: 'r1',
            role: 'user',
            text: {
              en: 'What changed in our private mesh notes after Dream ran?',
              zh: '今天 Dream 整合后，私有内网记忆更新了什么？',
            },
          },
          {
            id: 'r2',
            role: 'worklog',
            summary: { en: 'Searched memory/ (FTS5 + local GGUF) · 0.4s', zh: '检索 memory/（FTS5 + 本地 GGUF）· 0.4s' },
            steps: ['memory.search "QUIC mesh mDNS SAS" topK=5'],
          },
          {
            id: 'r3',
            role: 'bot',
            text: {
              en: 'Promoted 3 items into <code>memory/items/</code>: QUIC 1200B MTU framing, mDNS RFC1918 filtering, and 10-min SAS invite expiry.',
              zh: '已提炼 3 条长期记忆写入 <code>memory/items/</code>：QUIC 1200B MTU 分片、mDNS RFC1918 过滤，以及 10 分钟短效 SAS 邀请策略。',
            },
          },
        ],
      },
    ],
  };
}

export function escapeHtml(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}
