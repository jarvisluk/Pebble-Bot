import { mountPebbleAvatar } from './pebble-avatar.js';

const PEBBLE_PALETTE = [
  '#7aaa98',
  '#5b8bb5',
  '#d9774b',
  '#9a7bc0',
  '#7fa14a',
  '#e0a23a',
  '#c4605e',
];

const HARNESS_CATALOG = [
  { id: 'claude', label: 'Claude Code', model: 'claude-opus-4', thinking: 'high' },
  { id: 'codex', label: 'Codex', model: 'gpt-5-codex', thinking: 'medium' },
  { id: 'opencode', label: 'OpenCode', model: 'auto', thinking: 'off' },
  { id: 'agy', label: 'Antigravity', model: 'gemini-2.5-pro', thinking: 'high' },
  { id: 'dsh', label: 'DeepSeek', model: 'deepseek-r1', thinking: 'high' },
];

const SLASH_COMMANDS = [
  { name: 'status', desc: { en: 'Inspect active session & mesh status', zh: '查看当前会话与内网状态' }, src: 'hub' },
  { name: 'bots', desc: { en: 'List running bots across devices', zh: '列出各设备运行中的 Bot' }, src: 'hub' },
  { name: 'plan', desc: { en: 'Switch to read-only planning mode', zh: '切换至只读规划模式' }, src: 'harness' },
  { name: 'clear', desc: { en: 'Start a fresh context window', zh: '开启新上下文窗口' }, src: 'hub' },
];

const SAMPLE_ATTACHMENTS = ['benchmark.log', 'DESIGN.md', 'quic-trace.json'];

const WORKSPACE_FILES = [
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
      zh: '# Pebble 总协调\n\n在独立 Git Worktree 中编排多 Agent 涟漪协作，合入前先跑测试，并在用户移动键鼠时自动让位。',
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

const ICONS = {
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

function createInitialState() {
  return {
    view: 'chat', // 'chat' | 'settings'
    settingsTab: 'general', // 'general' | 'models' | 'memory' | 'projects' | 'desktop' | 'remote'
    sideCollapsed: false,
    sortMode: 'recent', // 'recent' | 'manual'
    botFilter: '',
    activeBotId: 'pebble',
    deskMenuOpen: false,
    standaloneDesktop: null, // null | { mode: 'single', target } | { mode: 'grid' }
    stageOpen: false,
    stageChatOpen: true,
    stageBotMenuOpen: false,
    stageTabs: [
      { id: 'ripple', kind: 'ripple', title: { en: 'Ripple · quic-perf', zh: '涟漪 · quic-perf' }, closable: true },
      { id: 'desktop', kind: 'desktop', title: { en: 'Desktop · Mac mini', zh: '桌面 · Mac mini' }, target: 'mac-mini', closable: true },
      { id: 'files', kind: 'files', title: { en: 'Files', zh: '工作区文件' }, closable: true },
    ],
    activeStageTabId: 'ripple',
    activeFilePath: 'MEMORY.md',
    detailOpen: false,
    createOpen: false,
    createColor: '#7aaa98',
    createHarness: 'claude',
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
      { id: 'mac-studio', name: 'Mac Studio', role: { en: 'Primary · claude + codex', zh: '主力设备 · claude + codex' }, status: { en: 'Local', zh: '本机' }, ping: '0.4ms', local: true },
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
        harness: 'claude',
        model: 'claude-opus-4',
        thinking: 'high',
        permMode: 'auto',
        time: '09:42',
        unread: 0,
        ctxPct: 21,
        ctxUsed: '42.8k',
        preview: { en: 'Ripple ready: 2/2 worktrees clean', zh: '涟漪就绪：2/2 worktree 无冲突' },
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
              zh: '开一个涟漪任务测一下 QUIC Datagram 延迟，顺便同步更新发布说明。',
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
        model: 'gpt-5-codex',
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
        model: 'auto',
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
        model: 'gemini-2.5-pro',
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

function escapeHtml(str) {
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

export function initPebbleDemo(container, hooks) {
  if (!container) return { render() {} };
  const state = createInitialState();

  const zh = () => hooks.getLang() === 'zh';
  const pick = (v) => (typeof v === 'string' ? v : v?.[hooks.getLang()] || v?.en || '');
  const getActiveBot = () => state.bots.find((b) => b.id === state.activeBotId) || state.bots[0];

  function showToast(msg) {
    state.toast = msg;
    if (state.toastTimer) clearTimeout(state.toastTimer);
    render();
    state.toastTimer = setTimeout(() => {
      state.toast = '';
      render();
    }, 2200);
  }

  function nowTime() {
    const d = new Date();
    return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  }

  function openStageTab(tabId) {
    state.stageOpen = true;
    state.detailOpen = false;
    state.standaloneDesktop = null;
    if (!state.stageTabs.some((t) => t.id === tabId)) {
      const map = {
        ripple: { id: 'ripple', kind: 'ripple', title: { en: 'Ripple · quic-perf', zh: '涟漪 · quic-perf' }, closable: true },
        desktop: { id: 'desktop', kind: 'desktop', title: { en: 'Desktop · Mac mini', zh: '桌面 · Mac mini' }, target: state.desktopTarget, closable: true },
        files: { id: 'files', kind: 'files', title: { en: 'Files', zh: '工作区文件' }, closable: true },
        new: { id: 'new', kind: 'new', title: { en: 'New Tab', zh: '新建标签页' }, closable: true },
      };
      if (map[tabId]) state.stageTabs.push(map[tabId]);
    }
    state.activeStageTabId = tabId;
    render();
  }

  function sendDraftMessage(forcedText) {
    const bot = getActiveBot();
    const text = (forcedText !== undefined ? forcedText : state.draft).trim();
    if (!text && state.attachments.length === 0) return;

    if (state.botStreaming) {
      // Mid-turn steer or queue based on user setting
      if (state.defaultRunningSendMode === 'queue') {
        bot.queued = { en: text, zh: text };
        state.draft = '';
        showToast(zh() ? '已加入队列（虚线气泡）' : 'Queued at bottom of thread');
        render();
        return;
      }
      bot.messages.push({
        id: `u-${Date.now()}`,
        role: 'user',
        steered: true,
        text: { en: escapeHtml(text), zh: escapeHtml(text) },
      });
      state.draft = '';
      showToast(zh() ? '已软插话引导 Bot' : 'Steered mid-turn');
      render();
      scrollStreamsToBottom();
      return;
    }

    // Handle slash commands
    if (text.startsWith('/')) {
      const cmd = text.slice(1).split(/\s+/)[0].toLowerCase();
      state.draft = '';
      if (cmd === 'plan') {
        bot.permMode = 'plan';
        showToast(zh() ? '已切换至只读规划模式' : 'Switched to Plan mode');
        render();
        return;
      }
      if (cmd === 'clear') {
        bot.messages = [
          {
            id: `b-${Date.now()}`,
            role: 'bot',
            text: { en: 'Started a clean context window.', zh: '已开启新的上下文窗口。' },
          },
        ];
        bot.ctxPct = 2;
        bot.ctxUsed = '3.1k';
        render();
        return;
      }
      if (cmd === 'status' || cmd === 'bots') {
        bot.messages.push({
          id: `u-${Date.now()}`,
          role: 'user',
          text: { en: escapeHtml(text), zh: escapeHtml(text) },
        });
        bot.messages.push({
          id: `b-${Date.now() + 1}`,
          role: 'bot',
          text:
            cmd === 'bots'
              ? {
                  en: `Active bots (${state.bots.length}): ${state.bots.map((b) => `<code>${b.name.en}</code>`).join(', ')} synced over QUIC mesh.`,
                  zh: `在线 Bot（${state.bots.length} 个）：${state.bots.map((b) => `<code>${b.name.zh}</code>`).join('、')}，已通过 QUIC 内网同步。`,
                }
              : {
                  en: `Harness: <code>${bot.harness} · ${bot.model}</code> · Mode: <code>${bot.permMode}</code> · 4 Mesh peers online.`,
                  zh: `当前引擎：<code>${bot.harness} · ${bot.model}</code> · 权限：<code>${bot.permMode}</code> · 4 个内网节点在线。`,
                },
        });
        render();
        scrollStreamsToBottom();
        return;
      }
    }

    const attPrefix = state.attachments.length
      ? `<div class="pb-msg-atts">${state.attachments.map((a) => `<span>${escapeHtml(a)}</span>`).join('')}</div>`
      : '';
    bot.messages.push({
      id: `u-${Date.now()}`,
      role: 'user',
      text: {
        en: `${attPrefix}${escapeHtml(text || 'Attached workspace files')}`,
        zh: `${attPrefix}${escapeHtml(text || '已附带工作区文件')}`,
      },
    });
    bot.time = nowTime();
    bot.preview = { en: text || state.attachments[0], zh: text || state.attachments[0] };
    state.draft = '';
    state.attachments = [];
    state.botStreaming = true;
    render();
    scrollStreamsToBottom();

    if (state.streamTimer) clearTimeout(state.streamTimer);
    state.streamTimer = setTimeout(() => {
      state.botStreaming = false;
      bot.messages.push({
        id: `b-${Date.now()}`,
        role: 'bot',
        text: {
          en: `Got it — running via <code>${bot.harness} · ${bot.model}</code> in <b>${bot.permMode}</b> mode. Workspace state is synced across your peers.`,
          zh: `收到，已通过本地订阅的 <code>${bot.harness} · ${bot.model}</code>（${bot.permMode === 'plan' ? '只读规划' : bot.permMode === 'ask' ? '询问' : '自动'}）处理，并同步到你的其他设备。`,
        },
      });
      bot.ctxPct = Math.min(92, bot.ctxPct + 3);
      render();
      scrollStreamsToBottom();
    }, 900);
  }

  function scrollStreamsToBottom() {
    requestAnimationFrame(() => {
      container.querySelectorAll('.pb-stream').forEach((el) => {
        el.scrollTop = el.scrollHeight;
      });
    });
  }

  function renderSidebar() {
    const isZh = zh();
    if (state.view === 'settings') {
      const navGroups = [
        {
          label: isZh ? '应用' : 'App',
          items: [{ id: 'general', icon: ICONS.sliders, label: isZh ? '通用' : 'General' }],
        },
        {
          label: 'Agent',
          items: [
            { id: 'models', icon: ICONS.layers, label: isZh ? '模型与引擎' : 'Models & Harnesses' },
            { id: 'memory', icon: ICONS.book, label: isZh ? '长期记忆' : 'Memory' },
          ],
        },
        {
          label: isZh ? '工作区' : 'Workspace',
          items: [
            { id: 'projects', icon: ICONS.git, label: isZh ? '已注册项目' : 'Projects' },
            { id: 'desktop', icon: ICONS.desktop, label: isZh ? '远程桌面' : 'Remote Desktop' },
            { id: 'remote', icon: ICONS.globe, label: isZh ? '连接与设备' : 'Mesh & Devices' },
          ],
        },
      ];
      return `
        <aside class="pb-side">
          <div class="pb-side-hd">
            <h2>${isZh ? '设置' : 'Settings'}</h2>
          </div>
          <button type="button" class="pb-snav-item pb-snav-back" data-action="leave-settings">
            ${ICONS.back}<span>${isZh ? '返回对话' : 'Back to Chat'}</span>
          </button>
          <nav class="pb-snav-list" role="tablist">
            ${navGroups
              .map(
                (g) => `
              <div class="pb-snav-group">${g.label}</div>
              ${g.items
                .map(
                  (it) => `
                <button type="button" class="pb-snav-item${state.settingsTab === it.id ? ' on' : ''}" data-settings-tab="${it.id}">
                  ${it.icon}<span>${it.label}</span>
                </button>`
                )
                .join('')}
            `
              )
              .join('')}
          </nav>
          ${renderSidebarFooter()}
        </aside>
      `;
    }

    const q = state.botFilter.trim().toLowerCase();
    let list = state.bots.filter((b) => {
      if (!q) return true;
      return (
        pick(b.name).toLowerCase().includes(q) ||
        pick(b.tag).toLowerCase().includes(q) ||
        pick(b.preview).toLowerCase().includes(q)
      );
    });
    if (state.sortMode === 'manual') {
      list = [...list].reverse();
    }

    return `
      <aside class="pb-side">
        <div class="pb-side-hd">
          <h2>Bots<span>${state.bots.length}</span></h2>
          <div class="pb-side-acts">
            <button type="button" class="pb-ghost" data-action="open-create" title="${isZh ? '新建 Bot' : 'New Bot'}" aria-label="${isZh ? '新建 Bot' : 'New Bot'}">${ICONS.plus}</button>
            <button type="button" class="pb-ghost" data-action="collapse-side" title="${isZh ? '收起侧栏' : 'Collapse sidebar'}" aria-label="${isZh ? '收起侧栏' : 'Collapse sidebar'}">${ICONS.sidebar}</button>
          </div>
        </div>
        <div class="pb-side-search">
          <div class="pb-search-box">
            ${ICONS.search}
            <input type="text" data-input="bot-filter" value="${escapeHtml(state.botFilter)}" placeholder="${isZh ? '搜索 Bot' : 'Search bots'}" />
          </div>
          <button type="button" class="pb-ghost pb-sort-btn${state.sortMode === 'manual' ? ' active' : ''}" data-action="toggle-sort" title="${isZh ? '切换排序方式' : 'Toggle sort order'}">${ICONS.sort}</button>
        </div>
        <div class="pb-bot-list">
          ${list
            .map((b) => {
              const active = b.id === state.activeBotId;
              const isTakeover = b.id === 'ops' && state.takeoverActive;
              return `
                <button type="button" class="pb-bot-row${active ? ' active' : ''}" data-select-bot="${b.id}">
                  <span class="pb-av-slot" data-av-seed="${b.seed}" data-av-color="${b.color}" data-av-size="40" data-av-busy="${isTakeover ? '1' : '0'}"></span>
                  <span class="pb-bot-meta">
                    <span class="pb-bot-top">
                      <span class="pb-bot-name-wrap">
                        <span class="pb-bot-name">${escapeHtml(pick(b.name))}</span>
                        ${b.tag ? `<span class="pb-tag">${escapeHtml(pick(b.tag))}</span>` : ''}
                      </span>
                      <span class="pb-bot-time">${b.time}</span>
                    </span>
                    <span class="pb-bot-bottom">
                      <span class="pb-bot-preview${isTakeover ? ' is-busy' : ''}">
                        ${isTakeover ? (isZh ? '待人工接管 · Mac mini' : 'Takeover needed · Mac mini') : escapeHtml(pick(b.preview))}
                      </span>
                      ${b.unread > 0 ? '<span class="pb-unread-dot" aria-hidden="true"></span>' : ''}
                    </span>
                  </span>
                </button>
              `;
            })
            .join('')}
        </div>
        ${renderSidebarFooter()}
      </aside>
    `;
  }

  function renderSidebarFooter() {
    const isZh = zh();
    return `
      <div class="pb-side-ft">
        <div class="pb-ft-wrap">
          <button type="button" class="pb-ft-btn primary${state.deskMenuOpen || state.standaloneDesktop ? ' active' : ''}" data-action="toggle-desk-menu">
            <span class="pb-ft-ico">${ICONS.desktop}${state.takeoverActive ? '<span class="pb-amber-dot"></span>' : ''}</span>
            <span>${isZh ? '远程桌面' : 'Desktop'}</span>
          </button>
          ${
            state.deskMenuOpen
              ? `
            <div class="pb-ft-menu" role="menu">
              <button type="button" class="pb-ft-menu-item" data-standalone-target="mac-studio">${ICONS.desktop}<span>Mac Studio (${isZh ? '本机' : 'This Mac'})</span></button>
              <button type="button" class="pb-ft-menu-item" data-standalone-target="mac-mini">
                <span class="pb-ft-ico">${ICONS.desktop}${state.takeoverActive ? '<span class="pb-amber-dot"></span>' : ''}</span>
                <span>Mac mini${state.takeoverActive ? (isZh ? ' · 待接管' : ' · Takeover') : ''}</span>
              </button>
              <button type="button" class="pb-ft-menu-item" data-standalone-target="predator">${ICONS.desktop}<span>predator (Linux GPU)</span></button>
              <div class="pb-ft-menu-sep"></div>
              <button type="button" class="pb-ft-menu-item" data-standalone-grid="1">${ICONS.grid}<span>${isZh ? '全部屏幕' : 'All Screens'}</span></button>
            </div>
          `
              : ''
          }
        </div>
        <button type="button" class="pb-ft-btn${state.view === 'settings' ? ' active' : ''}" data-action="toggle-settings">
          <span class="pb-ft-ico">${ICONS.settings}</span>
          <span>${isZh ? '设置' : 'Settings'}</span>
        </button>
      </div>
    `;
  }

  function renderBotSwitcher(bot) {
    const isZh = zh();
    return `
      <div class="pb-bot-dd">
        <button type="button" class="pb-bot-dd-btn${state.stageBotMenuOpen ? ' open' : ''}" data-action="toggle-stage-bot-menu" aria-haspopup="listbox" aria-expanded="${state.stageBotMenuOpen}" title="${isZh ? '切换 Bot' : 'Switch bot'}">
          <span class="pb-av-slot" data-av-seed="${bot.seed}" data-av-color="${bot.color}" data-av-size="18" data-av-busy="0"></span>
          <span class="pb-bot-dd-name">${escapeHtml(pick(bot.name))}</span>
          <span class="pb-bot-dd-chev">${ICONS.chev}</span>
        </button>
        ${
          state.stageBotMenuOpen
            ? `
          <div class="pb-bot-dd-menu" role="listbox">
            ${state.bots
              .map(
                (b) => `
              <button type="button" class="pb-bot-dd-item${b.id === bot.id ? ' on' : ''}" data-stage-pick-bot="${b.id}" role="option" aria-selected="${b.id === bot.id}">
                <span class="pb-av-slot" data-av-seed="${b.seed}" data-av-color="${b.color}" data-av-size="22" data-av-busy="0"></span>
                <span class="pb-bot-dd-item-meta">
                  <span>${escapeHtml(pick(b.name))}</span>
                  ${b.tag ? `<span class="pb-tag">${escapeHtml(pick(b.tag))}</span>` : ''}
                </span>
                ${b.id === bot.id ? '<span class="pb-bot-dd-check">✓</span>' : ''}
              </button>`
              )
              .join('')}
          </div>
        `
            : ''
        }
      </div>
    `;
  }

  function renderChatColumn(inStageSidebar) {
    const isZh = zh();
    const bot = getActiveBot();
    const searchQ = state.chatSearchQuery.trim().toLowerCase();
    const matchCount = searchQ
      ? bot.messages.filter((m) => m.text && pick(m.text).toLowerCase().includes(searchQ)).length
      : 0;

    const ringR = 7;
    const ringC = 2 * Math.PI * ringR;
    const ringOff = ringC * (1 - Math.max(0.05, bot.ctxPct / 100));
    const showSlashAc = state.draft.startsWith('/');
    const slashMatches = showSlashAc
      ? SLASH_COMMANDS.filter((c) => c.name.startsWith(state.draft.slice(1).toLowerCase()))
      : [];

    const runningSubCount = state.rippleLanded ? 0 : 2;
    const blockedCount = state.takeoverActive && bot.id === 'ops' ? 1 : 0;

    return `
      <div class="pb-chat-col">
        <div class="pb-chat-hd">
          ${
            inStageSidebar
              ? `
            <div class="pb-stage-side-nav">
              <button type="button" class="pb-ghost" data-action="close-stage" title="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>
              <button type="button" class="pb-ghost active" data-action="toggle-stage-chat" title="${isZh ? '收起对话栏' : 'Collapse chat'}">${ICONS.sidebar}</button>
            </div>
            ${renderBotSwitcher(bot)}
          `
              : `
            ${state.sideCollapsed ? `<button type="button" class="pb-ghost" data-action="expand-side" title="${isZh ? '展开侧栏' : 'Expand sidebar'}">${ICONS.menu}</button>` : ''}
            <span class="pb-av-slot" data-av-seed="${bot.seed}" data-av-color="${bot.color}" data-av-size="28" data-av-busy="${state.botStreaming ? '1' : '0'}"></span>
            <div class="pb-who">
              <span class="pb-hd-name">${escapeHtml(pick(bot.name))}</span>
              ${bot.tag ? `<span class="pb-tag">${escapeHtml(pick(bot.tag))}</span>` : ''}
            </div>
            <div class="pb-hd-acts">
              <button type="button" class="pb-ghost${state.chatSearchOpen ? ' active' : ''}" data-action="toggle-chat-search" title="${isZh ? '搜索对话' : 'Search chat'}">${ICONS.search}</button>
              <button type="button" class="pb-ghost pb-stage-btn${blockedCount ? ' is-warn' : runningSubCount ? ' is-run' : ''}" data-action="open-stage" title="${isZh ? '工作台 Stage' : 'Workspace Stage'}">
                ${ICONS.stage}
                ${
                  blockedCount
                    ? `<span class="pb-hd-pill warn"><span class="pb-pulse-dot warn"></span>${isZh ? `${blockedCount} 待处理` : `${blockedCount} blocked`}</span>`
                    : runningSubCount
                      ? `<span class="pb-hd-pill"><span class="pb-pulse-dot"></span>${runningSubCount}</span>`
                      : ''
                }
              </button>
              <button type="button" class="pb-ghost" data-action="open-stage-desktop" title="${isZh ? '远程桌面' : 'Remote Desktop'}">
                ${ICONS.desktop}
                ${state.takeoverActive ? '<span class="pb-amber-dot"></span>' : ''}
              </button>
              <button type="button" class="pb-ghost${state.detailOpen ? ' active' : ''}" data-action="toggle-detail" title="${isZh ? 'Bot 详情' : 'Bot details'}">${ICONS.detail}</button>
            </div>
          `
          }
        </div>

        ${
          !inStageSidebar && state.chatSearchOpen
            ? `
          <div class="pb-chat-search">
            ${ICONS.search}
            <input type="text" data-input="chat-search" value="${escapeHtml(state.chatSearchQuery)}" placeholder="${isZh ? '搜索当前 Bot 历史消息…' : 'Search messages in this chat…'}" />
            <span class="pb-search-cnt">${searchQ ? `${matchCount} ${isZh ? '条命中' : 'matches'}` : '0/0'}</span>
            <button type="button" class="pb-ghost" data-action="close-chat-search">${ICONS.close}</button>
          </div>
        `
            : ''
        }

        ${
          state.takeoverActive && (bot.id === 'ops' || !inStageSidebar)
            ? `
          <div class="pb-to-banner${state.takeoverExpanded ? ' expanded' : ''}">
            <div class="pb-to-row">
              <button type="button" class="pb-to-trigger" data-action="toggle-takeover-expand">
                <span class="pb-to-ico">${ICONS.hand}</span>
                <span class="pb-to-title">${isZh ? '待人工接管 · Mac mini' : 'Takeover Requested · Mac mini'}</span>
                ${
                  !state.takeoverExpanded
                    ? `<span class="pb-to-sep">·</span><span class="pb-to-reason">${isZh ? '检测到 Passkey / 2FA 验证，请确认后继续' : 'Passkey / 2FA confirmation needed'}</span>`
                    : ''
                }
                <span class="pb-to-chev">${ICONS.chev}</span>
              </button>
              <div class="pb-to-acts">
                <button type="button" class="pb-mini-btn" data-action="open-stage-desktop">${isZh ? '打开桌面' : 'Open Desktop'}</button>
                <button type="button" class="pb-mini-btn go" data-action="resolve-takeover">${isZh ? '恢复 AI' : 'Resume AI'}</button>
              </div>
            </div>
            ${
              state.takeoverExpanded
                ? `<div class="pb-to-full">${isZh ? '隔离浏览器在 Apple Developer 登录页触发了双重验证（Passkey），Bot 已自动暂停键鼠输入并等待你接管确认。' : 'Isolated browser hit an Apple Developer 2FA prompt. The bot yielded HID input and is waiting for your confirmation.'}</div>`
                : ''
            }
          </div>
        `
            : ''
        }

        <div class="pb-stream">
          ${bot.messages.map((m) => renderMessageRow(m, bot, searchQ)).join('')}
          ${
            state.botStreaming
              ? `
            <div class="pb-msg bot">
              <div class="pb-worklog">
                <span class="pb-pulse-dot"></span>
                <span>${isZh ? '正在通过本地 Harness 思考与执行…' : 'Thinking via local harness…'}</span>
              </div>
            </div>
          `
              : ''
          }
          ${
            bot.queued
              ? `
            <div class="pb-msg user">
              <div class="pb-queued" data-action="send-queued" title="${isZh ? '点击立即发送' : 'Click to send now'}">
                <span>${isZh ? '排队中：' : 'Queued: '}${escapeHtml(pick(bot.queued))}</span>
                <button type="button" class="pb-queued-x" data-action="cancel-queued" aria-label="Cancel">×</button>
              </div>
            </div>
          `
              : ''
          }
        </div>

        <div class="pb-composer-wrap">
          ${
            state.attachments.length
              ? `<div class="pb-att-row">${state.attachments
                  .map(
                    (f, idx) =>
                      `<span class="pb-att-chip"><span>${escapeHtml(f)}</span><button type="button" data-rm-att="${idx}">×</button></span>`
                  )
                  .join('')}</div>`
              : ''
          }
          <div class="pb-composer">
            ${
              showSlashAc && slashMatches.length
                ? `
              <div class="pb-ac-pop" role="listbox">
                ${slashMatches
                  .map(
                    (c) => `
                  <button type="button" class="pb-ac-item" data-apply-slash="${c.name}">
                    <span class="pb-ac-main">
                      <strong>/${c.name}</strong>
                      <span>${pick(c.desc)}</span>
                    </span>
                    <span class="pb-tag">${c.src}</span>
                  </button>`
                  )
                  .join('')}
              </div>
            `
                : ''
            }

            ${
              state.ctxPopoverOpen && !inStageSidebar
                ? `
              <div class="pb-pop pb-ctx-pop" role="dialog">
                <div class="pb-pop-row">
                  <span>${isZh ? '上下文占用' : 'Context usage'}</span>
                  <strong>${bot.ctxUsed} / 200k · ${bot.ctxPct}%</strong>
                </div>
                <div class="pb-ctx-bar"><div style="width:${bot.ctxPct}%"></div></div>
                <div class="pb-pop-foot">
                  <span class="pb-cache-hot"><span class="pb-dot-ok"></span>${isZh ? '缓存热 · 剩 4m12s' : 'Cache hot · 4m12s left'}</span>
                  <span class="pb-mute">TTL 5m</span>
                </div>
              </div>
            `
                : ''
            }

            ${
              state.modelPopoverOpen && !inStageSidebar
                ? `
              <div class="pb-pop pb-model-pop" role="dialog">
                <div class="pb-pop-sec-lbl">${isZh ? '权限模式' : 'Permission mode'}</div>
                <div class="pb-seg">
                  ${['auto', 'ask', 'plan']
                    .map(
                      (pm) => `
                    <button type="button" class="${bot.permMode === pm ? 'on' : ''}" data-set-perm="${pm}">
                      ${pm === 'auto' ? (isZh ? '自动' : 'Auto') : pm === 'ask' ? (isZh ? '询问' : 'Ask') : (isZh ? '规划' : 'Plan')}
                    </button>`
                    )
                    .join('')}
                </div>
                <div class="pb-pop-sec-lbl">${isZh ? '思考深度' : 'Thinking'}</div>
                <div class="pb-seg">
                  ${['off', 'medium', 'high']
                    .map(
                      (lv) => `
                    <button type="button" class="${bot.thinking === lv ? 'on' : ''}" data-set-think="${lv}">
                      ${lv === 'off' ? (isZh ? '关闭' : 'Off') : lv === 'medium' ? (isZh ? '中' : 'Med') : (isZh ? '高' : 'High')}
                    </button>`
                    )
                    .join('')}
                </div>
                <div class="pb-pop-sec-lbl">${isZh ? '切换本地 Harness 订阅' : 'Local Harness Subscription'}</div>
                <div class="pb-harness-list">
                  ${HARNESS_CATALOG.map(
                    (h) => `
                    <button type="button" class="pb-harness-opt${bot.harness === h.id ? ' on' : ''}" data-set-harness="${h.id}">
                      <span><strong>${h.label}</strong> <code>${h.model}</code></span>
                      <span class="pb-sem-ok">${bot.harness === h.id ? '✓' : ''}</span>
                    </button>`
                  ).join('')}
                </div>
              </div>
            `
                : ''
            }

            <input
              type="text"
              class="pb-composer-input"
              data-input="composer"
              value="${escapeHtml(state.draft)}"
              placeholder="${isZh ? `给 ${pick(bot.name)} 发消息，或输入 / 命令…` : `Message ${pick(bot.name)}, or type / for commands…`}"
              autocomplete="off"
            />
            <div class="pb-composer-bar">
              <button type="button" class="pb-plus-btn" data-action="attach-file" title="${isZh ? '添加附件' : 'Attach file'}">${ICONS.plus}</button>
              <div class="pb-composer-end">
                ${
                  !inStageSidebar
                    ? `
                  <button type="button" class="pb-ctx-btn${state.ctxPopoverOpen ? ' open' : ''}" data-action="toggle-ctx" title="${isZh ? '上下文与缓存状态' : 'Context usage'}">
                    <svg viewBox="0 0 18 18" fill="none" stroke-width="2" stroke-linecap="round">
                      <circle cx="9" cy="9" r="${ringR}" class="pb-ring-track"/>
                      <circle cx="9" cy="9" r="${ringR}" class="pb-ring-arc" stroke-dasharray="${ringC}" stroke-dashoffset="${ringOff}"/>
                    </svg>
                  </button>
                  <button type="button" class="pb-model-btn${state.modelPopoverOpen ? ' open' : ''}" data-action="toggle-model-pop">
                    <span class="pb-model-name">${bot.model}</span>
                    ${bot.thinking !== 'off' ? `<span class="pb-model-lvl">${bot.thinking === 'high' ? (isZh ? '高' : 'High') : (isZh ? '中' : 'Med')}</span>` : ''}
                    ${bot.permMode === 'plan' ? `<span class="pb-plan-tag">${isZh ? '规划' : 'Plan'}</span>` : ''}
                    <span class="pb-model-chev">${ICONS.chev}</span>
                  </button>
                `
                    : ''
                }
                <button
                  type="button"
                  class="pb-send-btn${state.botStreaming && !state.draft.trim() ? ' stop' : ''}"
                  data-action="${state.botStreaming && !state.draft.trim() ? 'stop-stream' : 'send-msg'}"
                  aria-label="${state.botStreaming && !state.draft.trim() ? 'Stop' : 'Send'}"
                >
                  ${state.botStreaming && !state.draft.trim() ? ICONS.stop : ICONS.send}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    `;
  }

  function renderMessageRow(m, bot, searchQ) {
    const isZh = zh();
    if (m.role === 'user') {
      const txt = pick(m.text);
      const hit = searchQ && txt.toLowerCase().includes(searchQ);
      return `
        <div class="pb-msg user">
          <div class="pb-bubble user${hit ? ' search-hit' : ''}">${txt}</div>
          ${m.steered ? `<div class="pb-steer-caption">${isZh ? '✓ 已引导 · Bot 已读' : '✓ Steered · Read by Bot'}</div>` : ''}
        </div>
      `;
    }
    if (m.role === 'bot') {
      const txt = pick(m.text);
      const hit = searchQ && txt.toLowerCase().includes(searchQ);
      return `
        <div class="pb-msg bot">
          <div class="pb-bubble bot${hit ? ' search-hit' : ''}">${txt}</div>
        </div>
      `;
    }
    if (m.role === 'worklog') {
      const open = Boolean(state.expandedWorklogs[m.id]);
      return `
        <div class="pb-msg bot">
          <button type="button" class="pb-worklog${open ? ' open' : ''}" data-toggle-worklog="${m.id}">
            <span class="pb-wl-arrow">${open ? '▾' : '›'}</span>
            <span>${escapeHtml(pick(m.summary))}</span>
          </button>
          ${
            open
              ? `<div class="pb-wl-trace">${m.steps.map((s) => `<div>${escapeHtml(s)}</div>`).join('')}</div>`
              : ''
          }
        </div>
      `;
    }
    if (m.role === 'ripple-card') {
      return `
        <div class="pb-msg bot">
          <div class="pb-inline-card">
            <div class="pb-card-hd">
              <span class="pb-card-title">${isZh ? '涟漪 · quic-datagram-perf' : 'Ripple · quic-datagram-perf'}</span>
              <span class="${state.rippleLanded ? 'pb-sem-ok' : 'pb-sem-busy'}">${state.rippleLanded ? (isZh ? '已合入 main' : 'Landed') : (isZh ? '2/2 已就绪' : '2/2 ready')}</span>
            </div>
            <div class="pb-card-sub">
              <span class="pb-sub-cluster">
                <span class="pb-av-slot" data-av-seed="pebble-3" data-av-color="${bot.color}" data-av-size="18" data-av-sub="1" data-av-busy="0"></span>
                <span class="pb-av-slot" data-av-seed="pebble-5" data-av-color="${bot.color}" data-av-size="18" data-av-sub="1" data-av-busy="${state.rippleLanded ? '0' : '1'}"></span>
              </span>
              <span>@bench (p99 11.4ms) · @docs · +142 -19</span>
            </div>
            <div class="pb-card-acts">
              <button type="button" class="pb-txt-btn" data-action="open-stage-ripple">${isZh ? '工作台查看' : 'Open Stage'}</button>
              <button type="button" class="pb-pill-btn" data-action="toggle-land-ripple">${state.rippleLanded ? (isZh ? '回滚' : 'Rollback') : (isZh ? '全部合入' : 'Land All')}</button>
            </div>
          </div>
        </div>
      `;
    }
    if (m.role === 'secret-card') {
      if (state.secretSubmitted) {
        return `
          <div class="pb-msg bot">
            <div class="pb-receipt">
              <span class="pb-dot-ok"></span>
              <span>${isZh ? 'Apple Developer Token · 已提交（密文零落库）' : 'Apple Developer Token · Submitted (redacted receipt)'}</span>
            </div>
          </div>
        `;
      }
      return `
        <div class="pb-msg bot">
          <div class="pb-inline-card">
            <div class="pb-card-hd">
              <span class="pb-secret-title"><span class="pb-amber-ico">${ICONS.key}</span>${isZh ? '请求私密凭据' : 'Secret Requested'}</span>
              <span class="pb-lilac-pill">Mac mini</span>
            </div>
            <div class="pb-card-sub">${isZh ? '用于续签证书的 App Store Connect API Key（绝不进入聊天记录与 LLM 上下文）' : 'App Store Connect API Key for cert renewal (never enters chat history or LLM context)'}</div>
            <input type="password" class="pb-secret-input" value="••••••••••••••" aria-label="Secret token" readonly />
            <div class="pb-card-acts">
              <button type="button" class="pb-txt-btn" data-action="open-stage-desktop">${isZh ? '远程桌面' : 'Desktop'}</button>
              <button type="button" class="pb-pill-btn" data-action="submit-secret">${isZh ? '提交' : 'Submit'}</button>
            </div>
          </div>
        </div>
      `;
    }
    return '';
  }

  function renderSettingsMain() {
    const isZh = zh();
    const theme = hooks.getTheme();
    const lang = hooks.getLang();
    let body = '';

    if (state.settingsTab === 'general') {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '外观与语言' : 'Appearance & Language'}</div>
        <div class="pb-set-card">
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '主题' : 'Theme'}</div><div class="pb-set-d">${isZh ? '纯白底与纯黑底，同步切换整页' : 'Pure white / pure black, synced live'}</div></div>
            <div class="pb-seg">
              <button type="button" class="${theme === 'light' ? 'on' : ''}" data-set-theme="light">${isZh ? '浅色' : 'Light'}</button>
              <button type="button" class="${theme === 'dark' ? 'on' : ''}" data-set-theme="dark">${isZh ? '深色' : 'Dark'}</button>
            </div>
          </div>
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '界面语言' : 'Language'}</div><div class="pb-set-d">${isZh ? '内置简体中文与英文' : 'Built-in English & Simplified Chinese'}</div></div>
            <div class="pb-seg">
              <button type="button" class="${lang === 'zh' ? 'on' : ''}" data-set-lang="zh">中文</button>
              <button type="button" class="${lang === 'en' ? 'on' : ''}" data-set-lang="en">EN</button>
            </div>
          </div>
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '运行中默认发送方式' : 'Default send while running'}</div><div class="pb-set-d">${isZh ? '软插话直接引导，或进入虚线气泡排队' : 'Steer mid-turn or queue as dashed bubble'}</div></div>
            <div class="pb-seg">
              <button type="button" class="${state.defaultRunningSendMode === 'steer' ? 'on' : ''}" data-set-run-mode="steer">${isZh ? '软插话' : 'Steer'}</button>
              <button type="button" class="${state.defaultRunningSendMode === 'queue' ? 'on' : ''}" data-set-run-mode="queue">${isZh ? '排队' : 'Queue'}</button>
            </div>
          </div>
        </div>
        <div class="pb-set-foot">${isZh ? 'Pebble v0.2.97 · 所有偏好仅存于本地设备。' : 'Pebble v0.2.97 · Preferences stay local on device.'}</div>
      `;
    } else if (state.settingsTab === 'models') {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '已登录的本地 Harness 订阅' : 'Authenticated Local Harnesses'}</div>
        <div class="pb-set-card">
          ${HARNESS_CATALOG.map(
            (h) => `
            <div class="pb-set-row">
              <div><div class="pb-set-k">${h.label}</div><div class="pb-set-d"><code>${h.id}</code> · ${h.model}</div></div>
              <span class="pb-sem-ok">${isZh ? '本机订阅可用' : 'Local auth ready'}</span>
            </div>`
          ).join('')}
        </div>
        <div class="pb-set-foot">${isZh ? 'Pebble 直接调用本机 CLI 会话，绝不跨机代理或复制 OAuth Token。' : 'Pebble invokes your local CLI sessions directly—never proxying OAuth tokens across peers.'}</div>
      `;
    } else if (state.settingsTab === 'memory') {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '文件优先 Markdown 记忆' : 'File-first Markdown Memory'}</div>
        <div class="pb-set-card">
          <div class="pb-set-row">
            <div><div class="pb-set-k">memory/items/</div><div class="pb-set-d">${isZh ? 'SQLite FTS5 + 本机 GGUF 混合索引' : 'SQLite FTS5 + local GGUF hybrid index'}</div></div>
            <strong>${state.memoryCount} ${isZh ? '条' : 'items'}</strong>
          </div>
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '每日 Dream 整合' : 'Daily Dream Consolidation'}</div><div class="pb-set-d">${isZh ? '从近期对话提炼高价值结论写入 Markdown' : 'Promote high-signal notes into durable Markdown'}</div></div>
            <button type="button" class="pb-mini-btn go" data-action="run-dream">${state.dreamRunning ? (isZh ? '整合中…' : 'Running…') : (isZh ? '立即运行' : 'Run Dream')}</button>
          </div>
        </div>
      `;
    } else if (state.settingsTab === 'projects') {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '已注册 Git 项目与跨端同步' : 'Registered Git Projects'}</div>
        <div class="pb-set-card">
          ${state.projects
            .map(
              (p, i) => `
            <div class="pb-set-row">
              <div><div class="pb-set-k">${p.name}</div><div class="pb-set-d"><code>${p.branch}</code> · ${p.synced ? (isZh ? '多设备已同步' : 'Synced across peers') : (isZh ? '仅本机' : 'Local only')}</div></div>
              <button type="button" class="pb-switch${p.synced ? ' on' : ''}" data-toggle-project="${i}" aria-pressed="${p.synced}"></button>
            </div>`
            )
            .join('')}
        </div>
      `;
    } else if (state.settingsTab === 'desktop') {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '低干扰远程桌面策略' : 'Non-Intrusive Remote Desktop'}</div>
        <div class="pb-set-card">
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '键鼠自动让位 (HID idle-yield)' : 'HID idle-yield lease'}</div><div class="pb-set-d">${isZh ? '检测到你移动鼠标或打字时立即暂停 Bot 操控' : 'Pause bot input whenever you touch mouse or keyboard'}</div></div>
            <button type="button" class="pb-switch${state.hidIdleYield ? ' on' : ''}" data-toggle-flag="hidIdleYield" aria-pressed="${state.hidIdleYield}"></button>
          </div>
          <div class="pb-set-row">
            <div><div class="pb-set-k">${isZh ? '优先隔离浏览器' : 'Prefer isolated browser'}</div><div class="pb-set-d">${isZh ? '后台无头执行，尽量不抢占主桌面焦点' : 'Run background browser tasks without stealing focus'}</div></div>
            <button type="button" class="pb-switch${state.isolatedBrowser ? ' on' : ''}" data-toggle-flag="isolatedBrowser" aria-pressed="${state.isolatedBrowser}"></button>
          </div>
        </div>
      `;
    } else {
      body = `
        <div class="pb-set-group-lbl">${isZh ? '自建 QUIC 私有内网节点' : 'Built-in QUIC Mesh Peers'}</div>
        <div class="pb-set-card">
          ${state.peers
            .map(
              (peer) => `
            <div class="pb-set-row">
              <div>
                <div class="pb-set-k">${peer.name} <span class="pb-sem-ok">· ${pick(peer.status)}</span></div>
                <div class="pb-set-d">${pick(peer.role)}</div>
              </div>
              <button type="button" class="pb-mini-btn" data-ping-peer="${peer.id}">Ping · ${peer.ping}</button>
            </div>`
            )
            .join('')}
        </div>
        <div class="pb-set-foot">${isZh ? '纯 Go 用户态 QUIC + Ed25519 后量子 mTLS，无需安装外部 Tailscale / VPN。' : 'Pure-Go userland QUIC + Ed25519 post-quantum mTLS. No external VPN required.'}</div>
      `;
    }

    const titles = {
      general: isZh ? '通用' : 'General',
      models: isZh ? '模型与引擎' : 'Models & Harnesses',
      memory: isZh ? '长期记忆' : 'Memory',
      projects: isZh ? '已注册项目' : 'Projects',
      desktop: isZh ? '远程桌面' : 'Remote Desktop',
      remote: isZh ? '连接与设备' : 'Mesh & Devices',
    };

    return `
      <div class="pb-set-main">
        <div class="pb-set-hd"><h1>${titles[state.settingsTab]}</h1></div>
        <div class="pb-set-body"><div class="pb-set-inner">${body}</div></div>
      </div>
    `;
  }

  function renderDesktopCanvas(targetId, compact = false) {
    const isZh = zh();
    const isPredator = targetId === 'predator';
    const isStudio = targetId === 'mac-studio';
    const wallClass = isPredator ? 'wall-predator' : isStudio ? 'wall-mac-studio' : 'wall-mac-mini';
    const osBrand = isPredator ? 'Ubuntu' : '';
    const appName = isPredator ? 'Terminal · RTX 4090' : isStudio ? 'Cursor' : 'Chrome';
    const statText = isPredator
      ? 'NVENC 4K60 · 6ms'
      : isStudio
        ? 'Local 5K · 0.4ms'
        : 'QUIC 4K60 · 9ms';
    const isWarn = !isPredator && !isStudio && state.takeoverActive;

    let windowsHtml = '';
    if (isPredator) {
      windowsHtml = `
        <div class="pb-rd-win is-bg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <span>StreamSSH — predator</span>
          </div>
          <div class="pb-rd-term">
            <div><span class="acc">$</span> ./scripts/bench-nvenc.sh --4k60</div>
            <div><span class="ok">PASS</span> HEVC 4K60 · 0.4% loss · p99 6.2ms</div>
            <div class="dim">pinned workspace: ~/repos/bot-hub</div>
          </div>
        </div>
        <div class="pb-rd-win is-fg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <span>nvidia-smi · RTX 4090</span>
          </div>
          <div class="pb-rd-gpu-list">
            <div class="pb-rd-gpu-row">
              <div class="pb-rd-gpu-meta"><span>NVENC HEVC</span><span>68% · 60fps</span></div>
              <div class="pb-rd-gpu-bar"><i style="width:68%"></i></div>
            </div>
            <div class="pb-rd-gpu-row">
              <div class="pb-rd-gpu-meta"><span>VRAM</span><span>4.2 / 24 GB · 58°C</span></div>
              <div class="pb-rd-gpu-bar"><i style="width:24%"></i></div>
            </div>
          </div>
        </div>
      `;
    } else if (isStudio) {
      windowsHtml = `
        <div class="pb-rd-win is-bg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <span>Pebble Agent Host — Mac Studio</span>
          </div>
          <div class="pb-rd-term">
            <div><span class="ok">●</span> claude-opus-4 (local auth)</div>
            <div><span class="ok">●</span> gpt-5-codex (local auth)</div>
            <div class="dim">4 peers connected · Ed25519 PQ mTLS</div>
          </div>
        </div>
        <div class="pb-rd-win is-fg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <span>quic_datagram.go — bot-hub</span>
          </div>
          <div class="pb-rd-term">
            <div class="dim">// RFC 9221 zero-fragmentation MTU</div>
            <div><span class="acc">const</span> maxDatagramPayload = <span class="ok">1200</span></div>
            <div><span class="acc">func</span> (s *Stream) SendFrame(f []byte) error</div>
          </div>
        </div>
      `;
    } else {
      windowsHtml = `
        <div class="pb-rd-win is-bg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <span>Terminal — zsh</span>
          </div>
          <div class="pb-rd-term">
            <div><span class="acc">$</span> make test-fast</div>
            <div><span class="ok">ok</span>  internal/desktop/quic_datagram 0.9s</div>
            <div class="dim">lease: ${state.desktopYieldMode ? 'HID idle-yield' : 'manual takeover'}</div>
          </div>
        </div>
        <div class="pb-rd-win is-fg">
          <div class="pb-rd-win-hd">
            <span class="pb-rd-lights"><i></i><i></i><i></i></span>
            <div class="pb-rd-url">
              <span>developer.apple.com/account</span>
              <span class="pb-rd-iso-tag">${isZh ? '隔离浏览器' : 'Isolated'}</span>
            </div>
          </div>
          <div class="pb-rd-browser-body">
            ${
              state.takeoverActive
                ? `
              <div class="pb-rd-auth-card warn">
                <div class="pb-rd-auth-hd">
                  <span>${isZh ? '需要 Passkey / 双重验证' : 'Passkey / 2FA Required'}</span>
                  <span style="color:#ff9f0a">${isZh ? 'AI 已暂停' : 'Paused'}</span>
                </div>
                ${
                  !compact
                    ? `
                  <div class="pb-rd-auth-sub">${isZh ? 'Apple Developer 证书续签触发二次验证，Bot 已自动交出键鼠控制权。' : 'Apple Developer cert renewal requested 2FA. Bot yielded HID input.'}</div>
                  <button type="button" class="pb-rd-auth-btn" data-action="resolve-takeover">${isZh ? '完成验证并恢复 AI' : 'Verify & Resume AI'}</button>
                `
                    : ''
                }
              </div>
            `
                : `
              <div class="pb-rd-auth-card ok">
                <div class="pb-rd-auth-hd">
                  <span>${isZh ? '✓ 证书续签已授权' : '✓ Renewal Authorized'}</span>
                  <span style="color:#30d158">HID Active</span>
                </div>
                ${
                  !compact
                    ? `<div class="pb-rd-auth-sub">${isZh ? 'Bot 正在后台隔离浏览器中自动导出签名证书，随时移动鼠标即可让位。' : 'Bot is exporting the signing cert in the isolated browser. Move mouse anytime to yield.'}</div>`
                    : ''
                }
              </div>
            `
            }
          </div>
        </div>
      `;
    }

    const cursorLabel = isWarn
      ? isZh
        ? '你 · 接管中'
        : 'You · Takeover'
      : isZh
        ? 'Pebble · HID'
        : 'Pebble · HID';

    return `
      <div class="pb-rd-canvas ${wallClass}${compact ? ' compact' : ''}">
        <div class="pb-rd-menubar">
          <div class="pb-rd-mb-left">
            <strong>${osBrand}</strong>
            <span class="pb-rd-mb-app">${appName}</span>
            ${!compact ? '<span class="pb-rd-mb-dim">File</span><span class="pb-rd-mb-dim">Edit</span><span class="pb-rd-mb-dim">Window</span>' : ''}
          </div>
          <div class="pb-rd-mb-right">
            <span class="pb-rd-mb-stat"><span class="pb-rd-live-dot${isWarn ? ' warn' : ''}"></span>${statText}</span>
            ${!compact ? '<span>09:42</span>' : ''}
          </div>
        </div>
        <div class="pb-rd-stage">
          ${windowsHtml}
          ${
            !compact
              ? `
            <div class="pb-rd-cursor">
              <svg viewBox="0 0 18 18" fill="none">
                <path d="M3 2l12 6.5-5.3 1.5L7.6 15 3 2z" fill="#ffffff" stroke="#111111" stroke-width="1.3" stroke-linejoin="round"/>
              </svg>
              <span class="pb-rd-cursor-tag${isWarn ? ' warn' : ''}">${cursorLabel}</span>
            </div>
          `
              : ''
          }
        </div>
        <div class="pb-rd-dock" aria-hidden="true">
          <span class="pb-rd-dock-ico active" style="background:linear-gradient(135deg,#4f9cf9,#2563eb)">F</span>
          <span class="pb-rd-dock-ico active" style="background:linear-gradient(135deg,#34d399,#059669)">C</span>
          <span class="pb-rd-dock-ico active" style="background:linear-gradient(135deg,#27272a,#09090b)">&gt;_</span>
          <span class="pb-rd-dock-ico" style="background:linear-gradient(135deg,#818cf8,#4f46e5)">{ }</span>
          <span class="pb-rd-dock-ico active" style="background:#7aaa98">●</span>
        </div>
        ${
          !compact && state.desktopPaused
            ? `<div class="pb-rd-paused-veil"><span class="pb-rd-paused-pill">${isZh ? '画面已暂停 · 点击下方继续' : 'Stream Paused · Click Resume'}</span></div>`
            : ''
        }
      </div>
    `;
  }

  function renderStageOverlay() {
    if (!state.stageOpen) return '';
    const isZh = zh();
    const bot = getActiveBot();
    const activeTab = state.stageTabs.find((t) => t.id === state.activeStageTabId) || state.stageTabs[0];

    let stageContent = '';
    if (!activeTab || activeTab.kind === 'new') {
      stageContent = `
        <div class="pb-new-tab">
          <h3>${isZh ? '打开工作台标签页' : 'Open a Stage Tab'}</h3>
          <div class="pb-new-grid">
            <button type="button" class="pb-new-card" data-open-tab="ripple">${ICONS.ripple}<strong>${isZh ? '涟漪总览' : 'Ripple Overview'}</strong><span>quic-datagram-perf · 2 sub-bots</span></button>
            <button type="button" class="pb-new-card" data-open-tab="desktop">${ICONS.desktop}<strong>${isZh ? '远程桌面 v2' : 'Remote Desktop v2'}</strong><span>Mac mini · QUIC 4K60</span></button>
            <button type="button" class="pb-new-card" data-open-tab="files">${ICONS.files}<strong>${isZh ? '工作区文件' : 'Workspace Files'}</strong><span>MEMORY.md · _shared/</span></button>
            <button type="button" class="pb-new-card" data-standalone-grid="1">${ICONS.grid}<strong>${isZh ? '全部屏幕' : 'All Screens'}</strong><span>${isZh ? '多设备 16:9 实况墙' : 'Multi-device 16:9 wall'}</span></button>
          </div>
        </div>
      `;
    } else if (activeTab.kind === 'ripple') {
      stageContent = `
        <div class="pb-stage-pad">
          <div class="pb-ripple-top">
            <div>
              <h3>quic-datagram-perf</h3>
              <div class="pb-stage-sub">${isZh ? '独立 Git Worktree 协作 · 目标分支 main · +142 -19' : 'Isolated Git worktrees · target main · +142 -19'}</div>
            </div>
            <button type="button" class="pb-pill-btn" data-action="toggle-land-ripple">${state.rippleLanded ? (isZh ? '回滚变更' : 'Rollback') : (isZh ? '合并全部' : 'Land All')}</button>
          </div>
          <div class="pb-set-group-lbl">${isZh ? '执行任务' : 'Tasks'}</div>
          <div class="pb-set-card">
            <button type="button" class="pb-set-row pb-row-btn" data-toggle-diff="bench">
              <div class="pb-row-left">
                <span class="pb-av-slot" data-av-seed="pebble-3" data-av-color="${bot.color}" data-av-size="24" data-av-sub="1" data-av-busy="0"></span>
                <div><div class="pb-set-k">@bench</div><div class="pb-set-d">VideoToolbox HEVC p99 11.4ms · make test-fast PASS</div></div>
              </div>
              <span class="pb-sem-ok">${isZh ? '已完成' : 'Done'}</span>
            </button>
            ${
              state.rippleDiffId === 'bench'
                ? `<div class="pb-diff-box"><div class="add">+ const maxDatagramPayload = 1200 // zero-frag MTU</div><div class="del">- const maxDatagramPayload = 1450</div></div>`
                : ''
            }
            <button type="button" class="pb-set-row pb-row-btn" data-toggle-diff="docs">
              <div class="pb-row-left">
                <span class="pb-av-slot" data-av-seed="pebble-5" data-av-color="${bot.color}" data-av-size="24" data-av-sub="1" data-av-busy="${state.rippleLanded ? '0' : '1'}"></span>
                <div><div class="pb-set-k">@docs</div><div class="pb-set-d">README.md · README.zh-CN.md · CHANGELOG.md</div></div>
              </div>
              <span class="${state.rippleLanded ? 'pb-sem-ok' : 'pb-sem-busy'}">${state.rippleLanded ? (isZh ? '已合入' : 'Landed') : (isZh ? '待合入' : 'Ready')}</span>
            </button>
            ${
              state.rippleDiffId === 'docs'
                ? `<div class="pb-diff-box"><div class="add">+ Built-in pure-Go QUIC mesh with Ed25519 + PQ mTLS</div><div class="del">- Requires external Tailscale setup</div></div>`
                : ''
            }
          </div>
          <button type="button" class="pb-worklog" data-action="toggle-ripple-log">
            <span>${state.rippleTimelineOpen ? '▾' : '›'}</span>
            <span>${isZh ? '协作记录（3 条里程碑）' : 'Timeline (3 milestones)'}</span>
          </button>
          ${
            state.rippleTimelineOpen
              ? `<div class="pb-wl-trace"><div>09:38 · Pebble created ripple quic-datagram-perf</div><div>09:40 · @bench verified p99 11.4ms on Mac mini</div><div>09:41 · @docs updated bilingual release notes</div></div>`
              : ''
          }
        </div>
      `;
    } else if (activeTab.kind === 'desktop') {
      const targetName =
        state.desktopTarget === 'predator'
          ? 'predator (Linux)'
          : state.desktopTarget === 'mac-studio'
            ? 'Mac Studio'
            : 'Mac mini';
      stageContent = `
        <div class="pb-stage-desk">
          ${renderDesktopCanvas(state.desktopTarget, false)}
          <div class="pb-desk-float-bar">
            <div class="pb-desk-bar-group">
              <button type="button" class="pb-stage-pill" data-action="switch-desk-target">${targetName} ⇄</button>
              <button type="button" class="pb-stage-pill" data-standalone-grid="1">${isZh ? '全部屏幕' : 'All Screens'}</button>
            </div>
            <div class="pb-desk-bar-group">
              <button type="button" class="pb-stage-pill" data-action="toggle-desk-pause">${state.desktopPaused ? (isZh ? '继续画面' : 'Resume') : (isZh ? '暂停画面' : 'Pause')}</button>
              <button type="button" class="pb-stage-pill${state.takeoverActive ? ' warn' : ''}" data-action="toggle-desk-yield">
                ${state.takeoverActive ? (isZh ? '接管中 · 点此恢复 AI' : 'Takeover · Resume AI') : (isZh ? '键鼠自动让位' : 'HID idle-yield')}
              </button>
            </div>
          </div>
        </div>
      `;
    } else if (activeTab.kind === 'files') {
      const curFile = WORKSPACE_FILES.find((f) => f.path === state.activeFilePath) || WORKSPACE_FILES[0];
      stageContent = `
        <div class="pb-files-split">
          <div class="pb-files-list">
            ${WORKSPACE_FILES.map(
              (f) => `
              <button type="button" class="pb-file-row${f.path === curFile.path ? ' active' : ''}" data-select-file="${f.path}">
                <span>${f.path}</span>
                ${f.kind === 'shared' ? '<span class="pb-shared-tag">_shared</span>' : ''}
              </button>`
            ).join('')}
          </div>
          <div class="pb-file-preview">
            <div class="pb-file-hd"><code>${curFile.path}</code></div>
            <pre>${escapeHtml(pick(curFile.content))}</pre>
          </div>
        </div>
      `;
    }

    return `
      <div class="pb-stage-shell${state.stageChatOpen ? ' chat-open' : ''}">
        ${state.stageChatOpen ? `<aside class="pb-stage-chat-side">${renderChatColumn(true)}</aside>` : ''}
        <div class="pb-stage-main">
          <header class="pb-stage-topbar">
            ${
              !state.stageChatOpen
                ? `
              <div class="pb-stage-side-nav">
                <button type="button" class="pb-ghost" data-action="close-stage" title="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>
                <button type="button" class="pb-ghost" data-action="toggle-stage-chat" title="${isZh ? '展开对话栏' : 'Show chat'}">${ICONS.sidebar}</button>
                ${renderBotSwitcher(bot)}
              </div>
              <span class="pb-stage-sep"></span>
            `
                : ''
            }
            <nav class="pb-tab-strip">
              ${state.stageTabs
                .map(
                  (tab) => `
                <div class="pb-tab-pill${tab.id === activeTab?.id ? ' active' : ''}">
                  <button type="button" class="pb-tab-main" data-select-tab="${tab.id}">
                    <span>${escapeHtml(pick(tab.title))}</span>
                  </button>
                  <button type="button" class="pb-tab-x" data-close-tab="${tab.id}" aria-label="Close">×</button>
                </div>`
                )
                .join('')}
              <button type="button" class="pb-tab-add" data-open-tab="new" title="${isZh ? '新建标签页' : 'New Tab'}">${ICONS.plus}</button>
            </nav>
          </header>
          <div class="pb-stage-body">${stageContent}</div>
        </div>
      </div>
    `;
  }

  function renderStandaloneDesktop() {
    if (!state.standaloneDesktop) return '';
    const isZh = zh();
    const isGrid = state.standaloneDesktop.mode === 'grid';
    const screens = [
      { id: 'mac-studio', name: 'Mac Studio' },
      { id: 'mac-mini', name: 'Mac mini', takeover: state.takeoverActive },
      { id: 'predator', name: 'predator (Linux GPU)' },
    ];
    return `
      <div class="pb-standalone-desk">
        <div class="pb-standalone-bar">
          <div class="pb-row-left">
            <button type="button" class="pb-ghost" data-action="close-standalone">${ICONS.back}</button>
            <strong>${isGrid ? (isZh ? '全部屏幕' : 'All Screens') : state.standaloneDesktop.target}</strong>
          </div>
          <button type="button" class="pb-mini-btn" data-action="toggle-standalone-mode">${isGrid ? (isZh ? '单屏聚焦' : 'Single View') : (isZh ? '全部屏幕' : 'All Screens')}</button>
        </div>
        ${
          isGrid
            ? `
          <div class="pb-screen-grid">
            ${screens
              .map(
                (s) => `
              <button type="button" class="pb-screen-tile" data-standalone-target="${s.id}">
                ${renderDesktopCanvas(s.id, true)}
                <div class="pb-tile-foot">
                  <span class="pb-stage-pill">${s.name}</span>
                  ${s.takeover ? `<span class="pb-stage-pill warn">${isZh ? '待接管' : 'Takeover'}</span>` : ''}
                </div>
              </button>`
              )
              .join('')}
          </div>
        `
            : `
          <div class="pb-stage-desk">
            ${renderDesktopCanvas(state.standaloneDesktop.target, false)}
            <div class="pb-desk-float-bar">
              <div class="pb-desk-bar-group">
                <span class="pb-stage-pill">${state.standaloneDesktop.target} · 60fps</span>
              </div>
              <div class="pb-desk-bar-group">
                <button type="button" class="pb-stage-pill" data-action="toggle-desk-pause">${state.desktopPaused ? (isZh ? '继续画面' : 'Resume') : (isZh ? '暂停画面' : 'Pause')}</button>
                <button type="button" class="pb-stage-pill" data-action="close-standalone">${isZh ? '退出桌面' : 'Close'}</button>
              </div>
            </div>
          </div>
        `
        }
      </div>
    `;
  }

  function renderDetailPanel() {
    if (!state.detailOpen) return '';
    const isZh = zh();
    const bot = getActiveBot();
    return `
      <div class="pb-shade" data-action="close-overlays"></div>
      <aside class="pb-panel">
        <div class="pb-panel-hd">
          <span>${isZh ? 'Bot 详情' : 'Bot Details'}</span>
          <button type="button" class="pb-ghost" data-action="close-overlays">${ICONS.close}</button>
        </div>
        <div class="pb-panel-hero">
          <span class="pb-av-slot" data-av-seed="${bot.seed}" data-av-color="${bot.color}" data-av-size="64" data-av-busy="0"></span>
          <h3>${escapeHtml(pick(bot.name))}</h3>
          <span class="pb-tag">${escapeHtml(pick(bot.tag))}</span>
        </div>
        <div class="pb-set-card">
          <div class="pb-set-row"><span class="pb-set-d">${isZh ? '引擎' : 'Harness'}</span><code>${bot.harness} · ${bot.model}</code></div>
          <div class="pb-set-row"><span class="pb-set-d">${isZh ? '工作区' : 'Workspace'}</span><code>workspaces/${bot.id}/</code></div>
          <div class="pb-set-row"><span class="pb-set-d">${isZh ? '权限模式' : 'Permission'}</span><span>${bot.permMode}</span></div>
          <div class="pb-set-row"><span class="pb-set-d">${isZh ? '跨端同步' : 'Sync'}</span><span class="pb-sem-ok">${isZh ? '4 台设备已同步' : 'Synced (4 peers)'}</span></div>
        </div>
        <div class="pb-panel-acts">
          <button type="button" class="pb-mini-btn" data-action="open-stage">${isZh ? '打开工作台' : 'Open Stage'}</button>
          <button type="button" class="pb-mini-btn go" data-action="open-stage-desktop">${isZh ? '远程桌面' : 'Remote Desktop'}</button>
        </div>
      </aside>
    `;
  }

  function renderCreateModal() {
    if (!state.createOpen) return '';
    const isZh = zh();
    return `
      <div class="pb-shade" data-action="close-overlays"></div>
      <div class="pb-modal" role="dialog" aria-label="${isZh ? '新建 Bot' : 'New Bot'}">
        <div class="pb-modal-hd">
          <h3>${isZh ? '新建 Bot' : 'Create Bot'}</h3>
          <button type="button" class="pb-ghost" data-action="close-overlays">${ICONS.close}</button>
        </div>
        <form class="pb-modal-form" data-form="create-bot">
          <label class="pb-field">
            <span>${isZh ? '名称' : 'Name'}</span>
            <input type="text" name="name" required placeholder="${isZh ? '例如：Reviewer' : 'e.g. Reviewer'}" />
          </label>
          <label class="pb-field">
            <span>${isZh ? '标签（可选）' : 'Tag (optional)'}</span>
            <input type="text" name="tag" placeholder="${isZh ? '例如：审阅 / 架构' : 'e.g. Review'}" />
          </label>
          <div class="pb-field">
            <span>${isZh ? '鹅卵石配色' : 'Pebble glaze'}</span>
            <div class="pb-swatches">
              ${PEBBLE_PALETTE.map(
                (c) =>
                  `<button type="button" class="pb-swatch${state.createColor === c ? ' on' : ''}" style="background:${c}" data-pick-color="${c}" aria-label="${c}"></button>`
              ).join('')}
            </div>
          </div>
          <div class="pb-field">
            <span>${isZh ? '底层 Harness' : 'Harness'}</span>
            <input type="hidden" name="harness" value="${state.createHarness}" />
            <div class="pb-harness-pills">
              ${HARNESS_CATALOG.map(
                (h) =>
                  `<button type="button" class="pb-hpill${state.createHarness === h.id ? ' on' : ''}" data-pick-create-harness="${h.id}">${h.label}</button>`
              ).join('')}
            </div>
          </div>
          <div class="pb-modal-acts">
            <button type="button" class="pb-mini-btn" data-action="close-overlays">${isZh ? '取消' : 'Cancel'}</button>
            <button type="submit" class="pb-pill-btn">${isZh ? '创建并同步' : 'Create & Sync'}</button>
          </div>
        </form>
      </div>
    `;
  }

  function render() {
    const bot = getActiveBot();
    container.style.setProperty('--bot-accent', bot.color);

    const activeEl = document.activeElement;
    const focusedInput = activeEl && container.contains(activeEl) ? activeEl.getAttribute('data-input') : null;
    const selStart = activeEl && typeof activeEl.selectionStart === 'number' ? activeEl.selectionStart : null;

    container.innerHTML = `
      <div class="pb-app${state.sideCollapsed && state.view !== 'settings' ? ' side-collapsed' : ''}">
        ${!state.sideCollapsed || state.view === 'settings' ? renderSidebar() : ''}
        <main class="pb-main">
          ${state.view === 'settings' ? renderSettingsMain() : renderChatColumn(false)}
        </main>
      </div>
      ${renderStageOverlay()}
      ${renderStandaloneDesktop()}
      ${renderDetailPanel()}
      ${renderCreateModal()}
      ${state.toast ? `<div class="pb-toast">${escapeHtml(state.toast)}</div>` : ''}
    `;

    container.querySelectorAll('.pb-av-slot').forEach((slot) => {
      mountPebbleAvatar(slot, {
        seed: slot.dataset.avSeed,
        color: slot.dataset.avColor,
        size: Number(slot.dataset.avSize || 32),
        subBot: slot.dataset.avSub === '1',
        busy: slot.dataset.avBusy === '1',
      });
    });

    if (focusedInput) {
      const nextInput = container.querySelector(`[data-input="${focusedInput}"]`);
      if (nextInput) {
        nextInput.focus();
        if (selStart !== null && typeof nextInput.setSelectionRange === 'function') {
          nextInput.setSelectionRange(selStart, selStart);
        }
      }
    }
  }

  // Event delegation — every button works cleanly
  container.addEventListener('click', (e) => {
    const target = e.target.closest('button, [data-action], [data-select-bot], [data-stage-pick-bot], [data-pick-create-harness], [data-settings-tab], [data-select-tab], [data-close-tab], [data-open-tab], [data-standalone-target], [data-standalone-grid], [data-toggle-worklog], [data-apply-slash], [data-rm-att], [data-set-perm], [data-set-think], [data-set-harness], [data-set-theme], [data-set-lang], [data-set-run-mode], [data-toggle-project], [data-toggle-flag], [data-ping-peer], [data-toggle-diff], [data-select-file], [data-pick-color]');
    if (!target) {
      if (state.deskMenuOpen || state.ctxPopoverOpen || state.modelPopoverOpen || state.stageBotMenuOpen) {
        state.deskMenuOpen = false;
        state.ctxPopoverOpen = false;
        state.modelPopoverOpen = false;
        state.stageBotMenuOpen = false;
        render();
      }
      return;
    }

    const botId = target.getAttribute('data-select-bot');
    if (botId) {
      state.activeBotId = botId;
      const b = getActiveBot();
      b.unread = 0;
      state.ctxPopoverOpen = false;
      state.modelPopoverOpen = false;
      state.deskMenuOpen = false;
      render();
      return;
    }

    const stab = target.getAttribute('data-settings-tab');
    if (stab) {
      state.settingsTab = stab;
      render();
      return;
    }

    const wlId = target.getAttribute('data-toggle-worklog');
    if (wlId) {
      state.expandedWorklogs[wlId] = !state.expandedWorklogs[wlId];
      render();
      return;
    }

    const slashName = target.getAttribute('data-apply-slash');
    if (slashName) {
      sendDraftMessage(`/${slashName}`);
      return;
    }

    const rmAtt = target.getAttribute('data-rm-att');
    if (rmAtt !== null) {
      state.attachments.splice(Number(rmAtt), 1);
      render();
      return;
    }

    const perm = target.getAttribute('data-set-perm');
    if (perm) {
      getActiveBot().permMode = perm;
      render();
      return;
    }

    const think = target.getAttribute('data-set-think');
    if (think) {
      getActiveBot().thinking = think;
      render();
      return;
    }

    const hid = target.getAttribute('data-set-harness');
    if (hid) {
      const h = HARNESS_CATALOG.find((x) => x.id === hid);
      if (h) {
        const b = getActiveBot();
        b.harness = h.id;
        b.model = h.model;
        state.modelPopoverOpen = false;
        showToast(zh() ? `已切换至 ${h.label} (${h.model})` : `Switched to ${h.label} (${h.model})`);
        render();
      }
      return;
    }

    const themeVal = target.getAttribute('data-set-theme');
    if (themeVal) {
      hooks.setTheme(themeVal);
      render();
      return;
    }

    const langVal = target.getAttribute('data-set-lang');
    if (langVal) {
      hooks.setLang(langVal);
      return;
    }

    const runMode = target.getAttribute('data-set-run-mode');
    if (runMode) {
      state.defaultRunningSendMode = runMode;
      render();
      return;
    }

    const projIdx = target.getAttribute('data-toggle-project');
    if (projIdx !== null) {
      const p = state.projects[Number(projIdx)];
      if (p) p.synced = !p.synced;
      render();
      return;
    }

    const flag = target.getAttribute('data-toggle-flag');
    if (flag) {
      state[flag] = !state[flag];
      render();
      return;
    }

    const peerId = target.getAttribute('data-ping-peer');
    if (peerId) {
      const peer = state.peers.find((p) => p.id === peerId);
      if (peer) {
        peer.ping = `${(Math.random() * 4 + 1.2).toFixed(1)}ms ✓`;
        showToast(`${peer.name} · ${peer.ping}`);
        render();
      }
      return;
    }

    const diffId = target.getAttribute('data-toggle-diff');
    if (diffId) {
      state.rippleDiffId = state.rippleDiffId === diffId ? null : diffId;
      render();
      return;
    }

    const filePath = target.getAttribute('data-select-file');
    if (filePath) {
      state.activeFilePath = filePath;
      render();
      return;
    }

    const colorPick = target.getAttribute('data-pick-color');
    if (colorPick) {
      state.createColor = colorPick;
      render();
      return;
    }

    const stageBotId = target.getAttribute('data-stage-pick-bot');
    if (stageBotId) {
      state.activeBotId = stageBotId;
      const b = getActiveBot();
      if (b) b.unread = 0;
      state.stageBotMenuOpen = false;
      render();
      return;
    }

    const harnessPick = target.getAttribute('data-pick-create-harness');
    if (harnessPick) {
      state.createHarness = harnessPick;
      render();
      return;
    }

    const stTarget = target.getAttribute('data-standalone-target');
    if (stTarget) {
      state.deskMenuOpen = false;
      state.stageOpen = false;
      state.standaloneDesktop = { mode: 'single', target: stTarget };
      render();
      return;
    }

    if (target.hasAttribute('data-standalone-grid')) {
      state.deskMenuOpen = false;
      state.stageOpen = false;
      state.standaloneDesktop = { mode: 'grid' };
      render();
      return;
    }

    const selTab = target.getAttribute('data-select-tab');
    if (selTab) {
      state.activeStageTabId = selTab;
      render();
      return;
    }

    const closeTabId = target.getAttribute('data-close-tab');
    if (closeTabId) {
      e.stopPropagation();
      state.stageTabs = state.stageTabs.filter((t) => t.id !== closeTabId);
      if (state.stageTabs.length === 0) {
        state.stageTabs.push({ id: 'new', kind: 'new', title: { en: 'New Tab', zh: '新建标签页' }, closable: true });
      }
      if (state.activeStageTabId === closeTabId) {
        state.activeStageTabId = state.stageTabs[0].id;
      }
      render();
      return;
    }

    const openTabId = target.getAttribute('data-open-tab');
    if (openTabId) {
      openStageTab(openTabId);
      return;
    }

    const action = target.getAttribute('data-action');
    if (!action) return;

    switch (action) {
      case 'collapse-side':
        state.sideCollapsed = true;
        render();
        break;
      case 'expand-side':
        state.sideCollapsed = false;
        render();
        break;
      case 'toggle-sort':
        state.sortMode = state.sortMode === 'recent' ? 'manual' : 'recent';
        showToast(state.sortMode === 'manual' ? (zh() ? '已切换：手动排序' : 'Sort: Manual') : (zh() ? '已切换：按消息时间' : 'Sort: Recent'));
        render();
        break;
      case 'toggle-desk-menu':
        state.deskMenuOpen = !state.deskMenuOpen;
        render();
        break;
      case 'toggle-settings':
        state.view = state.view === 'settings' ? 'chat' : 'settings';
        state.deskMenuOpen = false;
        state.detailOpen = false;
        render();
        break;
      case 'leave-settings':
        state.view = 'chat';
        render();
        break;
      case 'open-create':
        state.createOpen = true;
        state.deskMenuOpen = false;
        render();
        break;
      case 'toggle-detail':
        state.detailOpen = !state.detailOpen;
        render();
        break;
      case 'close-overlays':
        state.detailOpen = false;
        state.createOpen = false;
        state.deskMenuOpen = false;
        state.stageBotMenuOpen = false;
        render();
        break;
      case 'toggle-chat-search':
        state.chatSearchOpen = !state.chatSearchOpen;
        if (!state.chatSearchOpen) state.chatSearchQuery = '';
        render();
        break;
      case 'close-chat-search':
        state.chatSearchOpen = false;
        state.chatSearchQuery = '';
        render();
        break;
      case 'open-stage':
      case 'open-stage-ripple':
        openStageTab('ripple');
        break;
      case 'open-stage-desktop':
        openStageTab('desktop');
        break;
      case 'close-stage':
        state.stageOpen = false;
        state.stageBotMenuOpen = false;
        render();
        break;
      case 'toggle-stage-bot-menu':
        state.stageBotMenuOpen = !state.stageBotMenuOpen;
        render();
        break;
      case 'toggle-stage-chat':
        state.stageChatOpen = !state.stageChatOpen;
        state.stageBotMenuOpen = false;
        render();
        break;
      case 'close-standalone':
        state.standaloneDesktop = null;
        render();
        break;
      case 'toggle-standalone-mode':
        state.standaloneDesktop =
          state.standaloneDesktop?.mode === 'grid'
            ? { mode: 'single', target: 'mac-mini' }
            : { mode: 'grid' };
        render();
        break;
      case 'toggle-takeover-expand':
        state.takeoverExpanded = !state.takeoverExpanded;
        render();
        break;
      case 'resolve-takeover':
        state.takeoverActive = false;
        state.desktopYieldMode = true;
        showToast(zh() ? '已恢复 AI 自动执行' : 'Resumed AI execution');
        render();
        break;
      case 'toggle-land-ripple':
        state.rippleLanded = !state.rippleLanded;
        showToast(state.rippleLanded ? (zh() ? '已将 2 个 Worktree 合入 main' : 'Landed 2 worktrees onto main') : (zh() ? '已回滚涟漪变更' : 'Rolled back ripple changes'));
        render();
        break;
      case 'toggle-ripple-log':
        state.rippleTimelineOpen = !state.rippleTimelineOpen;
        render();
        break;
      case 'submit-secret':
        state.secretSubmitted = true;
        showToast(zh() ? '密钥已安全提交（零落库）' : 'Secret submitted (redacted receipt)');
        render();
        break;
      case 'attach-file': {
        const next = SAMPLE_ATTACHMENTS[state.attachments.length % SAMPLE_ATTACHMENTS.length];
        if (!state.attachments.includes(next)) state.attachments.push(next);
        render();
        break;
      }
      case 'toggle-ctx':
        state.ctxPopoverOpen = !state.ctxPopoverOpen;
        state.modelPopoverOpen = false;
        render();
        break;
      case 'toggle-model-pop':
        state.modelPopoverOpen = !state.modelPopoverOpen;
        state.ctxPopoverOpen = false;
        render();
        break;
      case 'send-msg':
        sendDraftMessage();
        break;
      case 'stop-stream':
        if (state.streamTimer) clearTimeout(state.streamTimer);
        state.botStreaming = false;
        showToast(zh() ? '已停止当前回合' : 'Stopped current turn');
        render();
        break;
      case 'send-queued': {
        const b = getActiveBot();
        if (b.queued) {
          const txt = pick(b.queued);
          b.queued = null;
          sendDraftMessage(txt);
        }
        break;
      }
      case 'cancel-queued':
        e.stopPropagation();
        getActiveBot().queued = null;
        render();
        break;
      case 'switch-desk-target': {
        const targets = ['mac-mini', 'mac-studio', 'predator'];
        const idx = targets.indexOf(state.desktopTarget);
        state.desktopTarget = targets[(idx + 1) % targets.length];
        render();
        break;
      }
      case 'toggle-desk-pause':
        state.desktopPaused = !state.desktopPaused;
        render();
        break;
      case 'toggle-desk-yield':
        if (state.takeoverActive) {
          state.takeoverActive = false;
          state.desktopYieldMode = true;
        } else {
          state.desktopYieldMode = !state.desktopYieldMode;
        }
        render();
        break;
      case 'run-dream':
        if (state.dreamRunning) break;
        state.dreamRunning = true;
        render();
        setTimeout(() => {
          state.dreamRunning = false;
          state.memoryCount += 1;
          showToast(zh() ? 'Dream 整合完成 · 新增 1 条长期记忆' : 'Dream complete · +1 durable memory');
          render();
        }, 650);
        break;
    }
  });

  container.addEventListener('input', (e) => {
    const inp = e.target.getAttribute('data-input');
    if (inp === 'composer') {
      state.draft = e.target.value;
      render();
    } else if (inp === 'bot-filter') {
      state.botFilter = e.target.value;
      render();
    } else if (inp === 'chat-search') {
      state.chatSearchQuery = e.target.value;
      render();
    }
  });


  container.addEventListener('keydown', (e) => {
    if (e.target.getAttribute('data-input') === 'composer' && e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendDraftMessage();
    }
  });

  container.addEventListener('submit', (e) => {
    if (e.target.getAttribute('data-form') === 'create-bot') {
      e.preventDefault();
      const fd = new FormData(e.target);
      const name = String(fd.get('name') || '').trim();
      const tag = String(fd.get('tag') || '').trim();
      const hid = String(fd.get('harness') || 'claude');
      if (!name) return;
      const h = HARNESS_CATALOG.find((x) => x.id === hid) || HARNESS_CATALOG[0];
      const newId = `bot-${Date.now()}`;
      state.bots.unshift({
        id: newId,
        seed: `pebble-${(state.bots.length % 7) + 1}`,
        color: state.createColor,
        name: { en: name, zh: name },
        tag: tag ? { en: tag, zh: tag } : null,
        harness: h.id,
        model: h.model,
        thinking: h.thinking,
        permMode: 'auto',
        time: nowTime(),
        unread: 0,
        ctxPct: 4,
        ctxUsed: '4.2k',
        preview: { en: 'Workspace ready · synced across peers', zh: '工作区已就绪 · 已同步至各设备' },
        queued: null,
        messages: [
          {
            id: `init-${Date.now()}`,
            role: 'bot',
            text: {
              en: `Workspace <code>workspaces/${escapeHtml(name.toLowerCase())}/</code> created with <code>${h.id} · ${h.model}</code>.`,
              zh: `已创建独立工作区 <code>workspaces/${escapeHtml(name.toLowerCase())}/</code>，绑定本地引擎 <code>${h.id} · ${h.model}</code>。`,
            },
          },
        ],
      });
      state.activeBotId = newId;
      state.createOpen = false;
      showToast(zh() ? `已创建并同步 ${name}` : `Created & synced ${name}`);
      render();
    }
  });

  render();
  return { render };
}
