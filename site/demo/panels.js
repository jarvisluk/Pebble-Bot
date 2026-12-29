import { HARNESS_CATALOG, ICONS, PEBBLE_PALETTE, WORKSPACE_FILES, escapeHtml, getHarnessLogo } from './data.js'; import { renderDesktopCanvas } from './desktop.js';
export function renderSettingsMain(ctx) {
  const { state, hooks, zh, pick } = ctx; const isZh = zh(); const theme = hooks.getTheme(); const lang = hooks.getLang(); let body = '';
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
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '输入框预测' : 'Composer Predictions'}</div><div class="pb-set-d">${isZh ? '回复后在空输入框内显示单条灰字建议，按 Tab 或轻点填入草稿，不自动发送' : 'Single grey ghost-text suggestion in an empty composer; press Tab or tap to insert without sending'}</div></div>
          <button type="button" class="pb-switch${state.composerPredictionsEnabled ? ' on' : ''}" data-toggle-flag="composerPredictionsEnabled" aria-pressed="${state.composerPredictionsEnabled}" aria-label="${isZh ? '输入框预测' : 'Composer Predictions'}"></button>
        </div>
      </div>
      <div class="pb-set-foot">${isZh ? 'Pebble v0.3.161 · 所有偏好仅存于本地设备。' : 'Pebble v0.3.161 · Preferences stay local on device.'}</div>
    `;
  } else if (state.settingsTab === 'voice') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '语音识别与输入' : 'Recognition & Input'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '识别引擎' : 'Recognition Engine'}</div><div class="pb-set-d">${isZh ? '支持系统自带、设备端本地模型与自定义 OpenAI 兼容 ASR API' : 'Switch between system dictation, on-device ASR, and custom OpenAI-compatible ASR API'}</div></div>
          <span class="pb-sem-ok">${isZh ? '自定义 API' : 'Custom API'}</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '自定义语音识别 API' : 'Custom ASR API'}</div><div class="pb-set-d">${isZh ? '在 Hub 配置本机 whisper.cpp / faster-whisper / FunASR，手机与 Web 直接复用' : 'Configure local whisper.cpp / faster-whisper / FunASR on Hub and share across mobile & Web'}</div></div>
          <span class="pb-sem-ok">127.0.0.1:8000</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '语音润色代理' : 'Voice Polish Agent'}</div><div class="pb-set-d">${isZh ? '识别后自动修正标点、同音字并结合自定义词表润色' : 'Fixes punctuation, homophones, and code vocabulary after dictation'}</div></div>
          <span class="pb-sem-ok">${isZh ? '跟随后台模型' : 'Follow Background'}</span>
        </div>
      </div>
      <div class="pb-set-foot">${isZh ? '未聚焦输入框时长按，或点击独立麦克风按钮即可启用语音识别。' : 'Long-press the unfocused input box or tap the mic button to dictate.'}</div>
    `;
  } else if (state.settingsTab === 'models') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '已登录的本地 Harness 订阅' : 'Authenticated Local Harnesses'}</div>
      <div class="pb-set-card">
        ${HARNESS_CATALOG.map(
          (h) => `
          <div class="pb-set-row">
            <div class="pb-row-left">${getHarnessLogo(h.id)}<div><div class="pb-set-k">${h.label}</div><div class="pb-set-d">${h.model}</div></div></div>
            <span class="pb-sem-ok">${isZh ? '本机订阅可用' : 'Local auth ready'}</span>
          </div>`
        ).join('')}
      </div>
      <div class="pb-set-foot">${isZh ? 'Pebble 直接调用本机 CLI 会话，登录态仅保留在原设备本地。' : 'Pebble invokes your local CLI sessions directly, keeping OAuth tokens on the host device.'}</div>
    `;
  } else if (state.settingsTab === 'quota') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '订阅与配额状态' : 'Quota & Usage Windows'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">Claude Code</div><div class="pb-set-d">${isZh ? '5 小时窗口 · 剩余 78%' : '5-hour window · 78% remaining'}</div></div>
          <span class="pb-sem-ok">${isZh ? '正常' : 'Healthy'}</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">Codex</div><div class="pb-set-d">${isZh ? '本地订阅已连接 · Mac Studio' : 'Local auth linked · Mac Studio'}</div></div>
          <span class="pb-sem-ok">${isZh ? '正常' : 'Healthy'}</span>
        </div>
      </div>
    `;
  } else if (state.settingsTab === 'context') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '上下文策略与缓存窗口' : 'Context Policy & Cache Windows'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '缓存保活与压缩' : 'Cache Keep-Alive & Compaction'}</div><div class="pb-set-d">${isZh ? '自动统计 Token 命中率并复用热缓存' : 'Tracks cache hit rate and reuses warm prompt caches'}</div></div>
          <span class="pb-sem-ok">~94% hit</span>
        </div>
      </div>
    `;
  } else if (state.settingsTab === 'vault') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '后量子密码库 (Pebble Vault)' : 'Post-Quantum Pebble Vault'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">Apple Developer API Key</div><div class="pb-set-d">ML-KEM-1024 + XChaCha20-Poly1305</div></div>
          <span class="pb-sem-ok">${isZh ? '已解锁' : 'Unlocked'}</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">GitHub · jarvisluk</div><div class="pb-set-d">${isZh ? '支持 pebble mcp 最小权限注入' : 'Least-privilege pebble mcp injection'}</div></div>
          <span class="pb-lilac-pill">TOTP</span>
        </div>
      </div>
      <div class="pb-set-foot">${isZh ? '密钥仅在本地隔离注入，不进入对话记录或 LLM 上下文。' : 'Secrets are injected locally outside chat history and LLM context.'}</div>
    `;
  } else if (state.settingsTab === 'routines') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '定时例程 (Routines)' : 'Scheduled Routines'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '晨间 Dream 记忆整合' : 'Morning Dream Consolidation'}</div><div class="pb-set-d">08:00 · Research</div></div>
          <span class="pb-sem-ok">${isZh ? '已启用' : 'Enabled'}</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? 'Mesh 节点健康巡检' : 'Mesh Peer Health Check'}</div><div class="pb-set-d">${isZh ? '每 6 小时 · Ops' : 'Every 6h · Ops'}</div></div>
          <span class="pb-sem-ok">${isZh ? '已启用' : 'Enabled'}</span>
        </div>
      </div>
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
        ${state.projects .map(
            (p, i) => `
          <div class="pb-set-row">
            <div><div class="pb-set-k">${p.name}</div><div class="pb-set-d"><code>${p.branch}</code> · ${p.synced ? (isZh ? '多设备已同步' : 'Synced across peers') : (isZh ? '仅本机' : 'Local only')}</div></div>
            <button type="button" class="pb-switch${p.synced ? ' on' : ''}" data-toggle-project="${i}" aria-pressed="${p.synced}" aria-label="${isZh ? `切换 ${p.name} 跨端同步` : `Toggle cross-device sync for ${p.name}`}"></button>
          </div>`
          )
          .join('')}
      </div>
    `;
  } else if (state.settingsTab === 'system') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '主机更新与诊断' : 'Host Update & Diagnostics'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">Pebble v0.3.161</div><div class="pb-set-d">${isZh ? '自动检查更新 · 同步更新其他设备' : 'Auto-check · Update peer devices automatically'}</div></div>
          <span class="pb-sem-ok">${isZh ? '已是最新版本' : 'Up to date'}</span>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '诊断日志' : 'Diagnostic Logs'}</div><div class="pb-set-d">${isZh ? '汇总各设备与客户端的连接和远程桌面诊断日志' : 'Connection and remote desktop logs across devices'}</div></div>
          <span class="pb-lilac-pill">JSONL</span>
        </div>
      </div>
    `;
  } else if (state.settingsTab === 'bots') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '机器人列表与回收站' : 'Active Bots & Trash'}</div>
      <div class="pb-set-card">
        ${state.bots.map((b) => `
          <div class="pb-set-row">
            <div><div class="pb-set-k">${pick(b.name)}</div><div class="pb-set-d">${pick(b.tag)} · ${b.model || 'Default'}</div></div>
            <span class="pb-sem-ok">${isZh ? '正常' : 'Active'}</span>
          </div>`).join('')}
      </div>
    `;
  } else if (state.settingsTab === 'desktop') {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '低干扰远程桌面策略' : 'Non-Intrusive Remote Desktop'}</div>
      <div class="pb-set-card">
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '键鼠自动让位 (HID idle-yield)' : 'HID idle-yield lease'}</div><div class="pb-set-d">${isZh ? '检测到你移动鼠标或打字时立即暂停 Bot 操控' : 'Pause bot input whenever you touch mouse or keyboard'}</div></div>
          <button type="button" class="pb-switch${state.hidIdleYield ? ' on' : ''}" data-toggle-flag="hidIdleYield" aria-pressed="${state.hidIdleYield}" aria-label="${isZh ? '键鼠自动让位 (HID idle-yield)' : 'HID idle-yield lease'}"></button>
        </div>
        <div class="pb-set-row">
          <div><div class="pb-set-k">${isZh ? '优先隔离浏览器' : 'Prefer isolated browser'}</div><div class="pb-set-d">${isZh ? '后台无头执行，尽量不抢占主桌面焦点' : 'Run background browser tasks without stealing focus'}</div></div>
          <button type="button" class="pb-switch${state.isolatedBrowser ? ' on' : ''}" data-toggle-flag="isolatedBrowser" aria-pressed="${state.isolatedBrowser}" aria-label="${isZh ? '优先隔离浏览器' : 'Prefer isolated browser'}"></button>
        </div>
      </div>
    `;
  } else {
    body = `
      <div class="pb-set-group-lbl">${isZh ? '自建 QUIC 私有内网节点' : 'Built-in QUIC Mesh Peers'}</div>
      <div class="pb-set-card">
        ${state.peers .map(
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
  const titles = { general: isZh ? '通用' : 'General', voice: isZh ? '语音输入' : 'Voice Input', system: isZh ? '系统' : 'System', models: isZh ? '模型' : 'Models', quota: isZh ? '额度' : 'Quota', context: isZh ? '上下文' : 'Context', memory: isZh ? '记忆' : 'Memory', bots: isZh ? '机器人' : 'Bots', projects: isZh ? '项目' : 'Projects', routines: isZh ? '定时任务' : 'Routines', vault: isZh ? '密钥库' : 'Vault', remote: isZh ? '设备与网络' : 'Devices & Network', desktop: isZh ? '桌面操控' : 'Desktop Control' };
  return `
    <div class="pb-set-main">
      <div class="pb-set-hd">
        <button type="button" class="pb-ghost pb-mobile-menu-btn" data-action="toggle-mobile-side" title="${isZh ? '打开设置菜单' : 'Open settings menu'}" aria-label="${isZh ? '打开设置菜单' : 'Open settings menu'}" aria-expanded="${Boolean(state.mobileSideOpen)}">${ICONS.menu}</button>
        <h2>${titles[state.settingsTab]}</h2>
      </div>
      <div class="pb-set-body"><div class="pb-set-inner">${body}</div></div>
    </div>
  `;
}
export function renderStageOverlay(ctx) {
  const { state, zh, pick, getActiveBot, renderChatColumn, renderBotSwitcher } = ctx; if (!state.stageOpen) return ''; const isZh = zh(); const bot = getActiveBot(); const activeTab = state.stageTabs.find((t) => t.id === state.activeStageTabId) || state.stageTabs[0]; let stageContent = '';
  if (!activeTab || activeTab.kind === 'new') {
    stageContent = `
      <div class="pb-new-tab">
        <h3>${isZh ? '打开工作台标签页' : 'Open a Stage Tab'}</h3>
        <div class="pb-new-grid">
          <button type="button" class="pb-new-card" data-open-tab="ripple">${ICONS.ripple}<strong>${isZh ? 'Ripple 总览' : 'Ripple Overview'}</strong><span>quic-datagram-perf · 2 sub-bots</span></button>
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
            state.rippleDiffId === 'bench' ? `<div class="pb-diff-box"><div class="add">+ const maxDatagramPayload = 1200 // zero-frag MTU</div><div class="del">- const maxDatagramPayload = 1450</div></div>` : ''
          }
          <button type="button" class="pb-set-row pb-row-btn" data-toggle-diff="docs">
            <div class="pb-row-left">
              <span class="pb-av-slot" data-av-seed="pebble-5" data-av-color="${bot.color}" data-av-size="24" data-av-sub="1" data-av-busy="${state.rippleLanded ? '0' : '1'}"></span>
              <div><div class="pb-set-k">@docs</div><div class="pb-set-d">README.md · README.zh-CN.md · CHANGELOG.md</div></div>
            </div>
            <span class="${state.rippleLanded ? 'pb-sem-ok' : 'pb-sem-busy'}">${state.rippleLanded ? (isZh ? '已合入' : 'Landed') : (isZh ? '待合入' : 'Ready')}</span>
          </button>
          ${
            state.rippleDiffId === 'docs' ? `<div class="pb-diff-box"><div class="add">+ Built-in pure-Go QUIC mesh with Ed25519 + PQ mTLS</div><div class="del">- Requires external Tailscale setup</div></div>` : ''
          }
        </div>
        <button type="button" class="pb-worklog" data-action="toggle-ripple-log">
          <span>${state.rippleTimelineOpen ? '▾' : '›'}</span>
          <span>${isZh ? '协作记录（3 条里程碑）' : 'Timeline (3 milestones)'}</span>
        </button>
        ${
          state.rippleTimelineOpen ? `<div class="pb-wl-trace"><div>09:38 · Pebble created ripple quic-datagram-perf</div><div>09:40 · @bench verified p99 11.4ms on Mac mini</div><div>09:41 · @docs updated bilingual release notes</div></div>` : ''
        }
      </div>
    `;
  } else if (activeTab.kind === 'desktop') {
    const targetName = state.desktopTarget === 'predator' ? 'predator (Linux)' : state.desktopTarget === 'mac-studio' ? 'Mac Studio' : 'Mac mini';
    stageContent = `
      <div class="pb-stage-desk">
        ${renderDesktopCanvas(ctx, state.desktopTarget, false)}
        <button type="button" class="pb-edge-dock" data-action="toggle-desk-drawer" aria-expanded="${Boolean(state.desktopDrawerOpen)}" aria-label="${isZh ? '打开控制中心' : 'Open Control Center'}">
          <span class="pb-health-pebble" aria-hidden="true"></span>
          <span class="pb-edge-bars" aria-hidden="true"><i></i><i></i><i></i></span>
        </button>
        ${state.desktopDrawerOpen ? `
        <div class="pb-desk-drawer" role="dialog" aria-label="${isZh ? '控制中心' : 'Control Center'}">
          <div class="pb-desk-drawer-hd">
            <strong>${targetName}</strong>
            <button type="button" class="pb-mini-btn" data-action="toggle-desk-drawer">✕</button>
          </div>
          <div class="pb-desk-drawer-acts">
            <button type="button" class="pb-stage-pill" data-action="switch-desk-target">${targetName} ⇄</button>
            <button type="button" class="pb-stage-pill" data-standalone-grid="1">${isZh ? '全部屏幕' : 'All Screens'}</button>
            <button type="button" class="pb-stage-pill" data-action="toggle-desk-pause">${state.desktopPaused ? (isZh ? '继续画面' : 'Resume') : (isZh ? '暂停画面' : 'Pause')}</button>
            <button type="button" class="pb-stage-pill${state.takeoverActive ? ' warn' : ''}" data-action="toggle-desk-yield">
              ${state.takeoverActive ? (isZh ? '接管中 · 点此恢复 AI' : 'Takeover · Resume AI') : (isZh ? '键鼠自动让位' : 'HID idle-yield')}
            </button>
          </div>
        </div>` : ''}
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
      <aside class="pb-stage-chat-side${state.stageChatOpen ? '' : ' is-collapsed'}" aria-hidden="${!state.stageChatOpen}">${renderChatColumn(true)}</aside>
      <div class="pb-stage-main">
        <header class="pb-stage-topbar">
          ${
            !state.stageChatOpen
              ? `
            <div class="pb-stage-side-nav">
              <button type="button" class="pb-ghost" data-action="close-stage" title="${isZh ? '返回对话' : 'Back to Chat'}" aria-label="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>
              <button type="button" class="pb-ghost" data-action="toggle-stage-chat" title="${isZh ? '展开对话栏' : 'Show chat'}" aria-label="${isZh ? '展开对话栏' : 'Show chat'}">${ICONS.sidebar}</button>
              ${renderBotSwitcher(bot)}
            </div>
            <span class="pb-stage-sep"></span>
          `
              : `<button type="button" class="pb-ghost pb-mobile-menu-btn" data-action="close-stage" title="${isZh ? '返回对话' : 'Back to Chat'}" aria-label="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>`
          }
          <nav class="pb-tab-strip">
            ${state.stageTabs .map(
                (tab) => `
              <div class="pb-tab-pill${tab.id === activeTab?.id ? ' active' : ''}">
                <button type="button" class="pb-tab-main" data-select-tab="${tab.id}">
                  <span>${escapeHtml(pick(tab.title))}</span>
                </button>
                <button type="button" class="pb-tab-x" data-close-tab="${tab.id}" aria-label="Close">×</button>
              </div>`
              )
              .join('')}
            <button type="button" class="pb-tab-add" data-open-tab="new" title="${isZh ? '新建标签页' : 'New Tab'}" aria-label="${isZh ? '新建标签页' : 'New Tab'}">${ICONS.plus}</button>
          </nav>
        </header>
        <div class="pb-stage-body">${stageContent}</div>
      </div>
    </div>
  `;
}
export function renderDetailPanel(ctx) {
  const { state, zh, pick, getActiveBot } = ctx; if (!state.detailOpen) return ''; const isZh = zh(); const bot = getActiveBot();
  return `
    <div class="pb-shade" data-action="close-overlays"></div>
    <aside class="pb-panel">
      <div class="pb-panel-hd">
        <span>${isZh ? 'Bot 详情' : 'Bot Details'}</span>
        <button type="button" class="pb-ghost" data-action="close-overlays" aria-label="${isZh ? '关闭' : 'Close'}">${ICONS.close}</button>
      </div>
      <div class="pb-panel-hero">
        <span class="pb-av-slot" data-av-seed="${bot.seed}" data-av-color="${bot.color}" data-av-size="64" data-av-busy="0"></span>
        <h3>${escapeHtml(pick(bot.name))}</h3>
        <span class="pb-tag">${escapeHtml(pick(bot.tag))}</span>
      </div>
      <div class="pb-set-card">
        <div class="pb-set-row"><span class="pb-set-d">${isZh ? '引擎' : 'Harness'}</span><span class="pb-detail-model">${getHarnessLogo(bot.harness)}<code>${bot.model}</code></span></div>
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
export function renderCreateModal(ctx) {
  const { state, zh } = ctx; if (!state.createOpen) return ''; const isZh = zh();
  return `
    <div class="pb-shade" data-action="close-overlays"></div>
    <div class="pb-modal" role="dialog" aria-label="${isZh ? '新建 Bot' : 'New Bot'}">
      <div class="pb-modal-hd">
        <h3>${isZh ? '新建 Bot' : 'Create Bot'}</h3>
        <button type="button" class="pb-ghost" data-action="close-overlays" aria-label="${isZh ? '关闭' : 'Close'}">${ICONS.close}</button>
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
            ${PEBBLE_PALETTE.map( (c) => `<button type="button" class="pb-swatch${state.createColor === c ? ' on' : ''}" style="background:${c}" data-pick-color="${c}" aria-label="${c}"></button>` ).join('')}
          </div>
        </div>
        <div class="pb-field">
          <span>${isZh ? '底层 Harness' : 'Harness'}</span>
          <input type="hidden" name="harness" value="${state.createHarness}" />
          <div class="pb-harness-pills">
            ${HARNESS_CATALOG.map( (h) => `<button type="button" class="pb-hpill${state.createHarness === h.id ? ' on' : ''}" data-pick-create-harness="${h.id}">${getHarnessLogo(h.id)}<span>${h.label}</span></button>` ).join('')}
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
