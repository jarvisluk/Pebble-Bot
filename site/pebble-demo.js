import { mountPebbleAvatar } from './pebble-avatar.js'; import { HARNESS_CATALOG, ICONS, SAMPLE_ATTACHMENTS, SLASH_COMMANDS, compactDemoModelLabel, createInitialState, escapeHtml, getHarnessLogo } from './demo/data.js'; import { getDesktopConnectMeta, renderStandaloneDesktop } from './demo/desktop.js'; import { renderCreateModal, renderDetailPanel, renderSettingsMain, renderStageOverlay } from './demo/panels.js'; import { createDemoMotion } from './demo/motion.js';
export function initPebbleDemo(container, hooks) {
  if (!container) return { render() {} };
  const state = createInitialState();
  state.mobileSideOpen = false;
  const motion = createDemoMotion(container);
  const zh = () => hooks.getLang() === 'zh';
  const pick = (v) => (typeof v === 'string' ? v : v?.[hooks.getLang()] || v?.en || '');
  const getActiveBot = () => state.bots.find((b) => b.id === state.activeBotId) || state.bots[0];
  function showToast(msg) { state.toast = msg; if (state.toastTimer) clearTimeout(state.toastTimer); render(); state.toastTimer = setTimeout(() => { state.toast = ''; render(); }, 2200); }
  function nowTime() { const d = new Date(); return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`; }
  function clearDesktopConnect() {
    if (Array.isArray(state.desktopConnectTimers)) {
      state.desktopConnectTimers.forEach((t) => clearTimeout(t));
      state.desktopConnectTimers = [];
    }
    state.desktopConnectPhase = null;
    state.desktopFrameRevealing = false;
  }
  function updateDesktopConnectDom(phase) {
    const wrap = container.querySelector('.pb-rd-conn-wrap');
    if (!wrap) return;
    const meta = getDesktopConnectMeta(phase, zh());
    wrap.classList.remove('phase-0', 'phase-1', 'phase-2');
    wrap.classList.add(`phase-${phase}`);
    wrap.setAttribute('aria-valuenow', String(meta.pctNum));
    wrap.setAttribute('aria-label', meta.label);
    const labelEl = wrap.querySelector('.pb-rd-conn-label');
    if (labelEl) labelEl.textContent = meta.label;
    const pctEl = wrap.querySelector('.pb-rd-conn-pct');
    if (pctEl) pctEl.textContent = meta.pct;
    wrap.querySelectorAll('.pb-rd-conn-node').forEach((node, idx) => {
      node.classList.toggle('done', idx < phase);
      node.classList.toggle('active', idx === phase);
    });
  }
  function startDesktopConnect() {
    clearDesktopConnect();
    const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (reduced) return;
    state.desktopConnectPhase = 0;
    state.desktopFrameRevealing = false;
    state.desktopConnectTimers = [
      setTimeout(() => {
        if (state.desktopConnectPhase !== 0) return;
        state.desktopConnectPhase = 1;
        updateDesktopConnectDom(1);
      }, 420),
      setTimeout(() => {
        if (state.desktopConnectPhase !== 1) return;
        state.desktopConnectPhase = 2;
        updateDesktopConnectDom(2);
      }, 880),
      setTimeout(() => {
        if (state.desktopConnectPhase !== 2) return;
        state.desktopConnectPhase = null;
        state.desktopFrameRevealing = true;
        const overlay = container.querySelector('.pb-rd-conn-overlay');
        if (overlay) overlay.remove();
        const frame = container.querySelector('.pb-rd-canvas:not(.compact) .pb-rd-frame');
        if (frame) {
          frame.classList.remove('is-connecting');
          frame.classList.add('is-revealing');
        }
      }, 1160),
      setTimeout(() => {
        state.desktopFrameRevealing = false;
        const frame = container.querySelector('.pb-rd-canvas:not(.compact) .pb-rd-frame');
        if (frame) frame.classList.remove('is-revealing');
      }, 1540),
    ];
  }
  function openStageTab(tabId) { const wasOpen = state.stageOpen; state.stageOpen = true; state.detailOpen = false; state.standaloneDesktop = null; state.mobileSideOpen = false; state.deskMenuOpen = false; if (!state.stageTabs.some((t) => t.id === tabId)) { const map = { ripple: { id: 'ripple', kind: 'ripple', title: { en: 'Ripple · quic-perf', zh: 'Ripple · quic-perf' }, closable: true }, desktop: { id: 'desktop', kind: 'desktop', title: { en: 'Desktop · Mac mini', zh: '桌面 · Mac mini' }, target: state.desktopTarget, closable: true }, files: { id: 'files', kind: 'files', title: { en: 'Files', zh: '工作区文件' }, closable: true }, new: { id: 'new', kind: 'new', title: { en: 'New Tab', zh: '新建标签页' }, closable: true } }; if (map[tabId]) state.stageTabs.push(map[tabId]); } state.activeStageTabId = tabId; if (tabId === 'desktop') { startDesktopConnect(); } else { clearDesktopConnect(); } motion.mark(wasOpen ? 'stage-tab' : 'stage-open'); render(); }
  function sendDraftMessage(forcedText) {
    const bot = getActiveBot();
    const text = (forcedText !== undefined ? forcedText : state.draft).trim();
    if (!text && state.attachments.length === 0) return;
    if (state.botStreaming) { if (state.defaultRunningSendMode === 'queue') { bot.queued = { en: text, zh: text }; state.draft = ''; motion.mark('msg-sent'); showToast(zh() ? '已加入队列（虚线气泡）' : 'Queued at bottom of thread'); return; } bot.messages.push({ id: `u-${Date.now()}`, role: 'user', steered: true, text: { en: escapeHtml(text), zh: escapeHtml(text) } }); state.draft = ''; motion.mark('msg-sent'); showToast(zh() ? '已软插话引导 Bot' : 'Steered mid-turn'); scrollStreamsToBottom(); return; }
    if (text.startsWith('/')) { const cmd = text.slice(1).split(/\s+/)[0].toLowerCase(); state.draft = ''; if (cmd === 'plan') { bot.permMode = 'plan'; showToast(zh() ? '已切换至只读规划模式' : 'Switched to Plan mode'); return; } if (cmd === 'clear') { bot.messages = [ { id: `b-${Date.now()}`, role: 'bot', text: { en: 'Started a clean context window.', zh: '已开启新的上下文窗口。' } }]; bot.ctxPct = 2; bot.ctxUsed = '3.1k'; motion.mark('bot-switch'); render(); return; } if (cmd === 'status' || cmd === 'bots') { bot.messages.push({ id: `u-${Date.now()}`, role: 'user', text: { en: escapeHtml(text), zh: escapeHtml(text) } }); bot.messages.push({ id: `b-${Date.now() + 1}`, role: 'bot', text: cmd === 'bots' ? { en: `Active bots (${state.bots.length}): ${state.bots.map((b) => `<code>${b.name.en}</code>`).join(', ')} synced over QUIC mesh.`, zh: `在线 Bot（${state.bots.length} 个）：${state.bots.map((b) => `<code>${b.name.zh}</code>`).join('、')}，已通过 QUIC 内网同步。` } : { en: `Harness: <code>${bot.harness} · ${bot.model}</code> · Mode: <code>${bot.permMode}</code> · 4 Mesh peers online.`, zh: `当前引擎：<code>${bot.harness} · ${bot.model}</code> · 权限：<code>${bot.permMode}</code> · 4 个内网节点在线。` } }); motion.mark('msg-reply'); render(); scrollStreamsToBottom(); return; } }
    const attPrefix = state.attachments.length ? `<div class="pb-msg-atts">${state.attachments.map((a) => `<span>${escapeHtml(a)}</span>`).join('')}</div>` : '';
    bot.messages.push({ id: `u-${Date.now()}`, role: 'user', text: { en: `${attPrefix}${escapeHtml(text || 'Attached workspace files')}`, zh: `${attPrefix}${escapeHtml(text || '已附带工作区文件')}` } });
    bot.time = nowTime();
    bot.preview = { en: text || state.attachments[0], zh: text || state.attachments[0] };
    state.draft = '';
    state.attachments = [];
    state.botStreaming = true;
    motion.mark('msg-sent');
    render();
    scrollStreamsToBottom();
    if (state.streamTimer) clearTimeout(state.streamTimer);
    state.streamTimer = setTimeout(() => { state.botStreaming = false; bot.messages.push({ id: `b-${Date.now()}`, role: 'bot', text: { en: `Got it — running via <code>${bot.harness} · ${bot.model}</code> in <b>${bot.permMode}</b> mode. Workspace state is synced across your peers.`, zh: `收到，已通过本地订阅的 <code>${bot.harness} · ${bot.model}</code>（${bot.permMode === 'plan' ? '只读规划' : bot.permMode === 'ask' ? '询问' : '自动'}）处理，并同步到你的其他设备。` } }); bot.ctxPct = Math.min(92, bot.ctxPct + 3); motion.mark('msg-reply'); render(); scrollStreamsToBottom(); }, 900);
  }
  function scrollStreamsToBottom() { requestAnimationFrame(() => { container.querySelectorAll('.pb-stream').forEach((el) => { el.scrollTop = el.scrollHeight; }); }); }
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
              <button type="button" class="pb-ft-menu-item" role="menuitem" data-standalone-target="mac-studio">${ICONS.desktop}<span>Mac Studio (${isZh ? '本机' : 'This Mac'})</span></button>
              <button type="button" class="pb-ft-menu-item" role="menuitem" data-standalone-target="mac-mini">
                <span class="pb-ft-ico">${ICONS.desktop}${state.takeoverActive ? '<span class="pb-amber-dot"></span>' : ''}</span>
                <span>Mac mini${state.takeoverActive ? (isZh ? ' · 待接管' : ' · Takeover') : ''}</span>
              </button>
              <button type="button" class="pb-ft-menu-item" role="menuitem" data-standalone-target="predator">${ICONS.desktop}<span>predator (Linux GPU)</span></button>
              <div class="pb-ft-menu-sep"></div>
              <button type="button" class="pb-ft-menu-item" role="menuitem" data-standalone-grid="1">${ICONS.grid}<span>${isZh ? '全部屏幕' : 'All Screens'}</span></button>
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
  function renderSidebar() {
    const isZh = zh();
    if (state.view === 'settings') {
      const navGroups = [
        { label: isZh ? '应用' : 'App', items: [
          { id: 'general', icon: ICONS.sliders, label: isZh ? '通用' : 'General' },
          { id: 'voice', icon: ICONS.mic, label: isZh ? '语音输入' : 'Voice Input' },
          { id: 'system', icon: ICONS.shield, label: isZh ? '系统' : 'System' },
        ] },
        { label: isZh ? '智能体' : 'Agents', items: [
          { id: 'models', icon: ICONS.layers, label: isZh ? '模型' : 'Models' },
          { id: 'quota', icon: ICONS.gauge, label: isZh ? '额度' : 'Quota' },
          { id: 'context', icon: ICONS.refresh, label: isZh ? '上下文' : 'Context' },
          { id: 'memory', icon: ICONS.book, label: isZh ? '记忆' : 'Memory' },
        ] },
        { label: isZh ? '工作区' : 'Workspace', items: [
          { id: 'bots', icon: ICONS.bots, label: isZh ? '机器人' : 'Bots' },
          { id: 'projects', icon: ICONS.git, label: isZh ? '项目' : 'Projects' },
          { id: 'routines', icon: ICONS.clock, label: isZh ? '定时任务' : 'Routines' },
          { id: 'vault', icon: ICONS.key, label: isZh ? '密钥库' : 'Vault' },
        ] },
        { label: isZh ? '设备' : 'Devices', items: [
          { id: 'remote', icon: ICONS.globe, label: isZh ? '设备与网络' : 'Devices & Network' },
          { id: 'desktop', icon: ICONS.desktop, label: isZh ? '桌面操控' : 'Desktop Control' },
        ] },
      ];
      return `
        <aside class="pb-side${state.mobileSideOpen ? ' mobile-open' : ''}">
          <div class="pb-side-hd"><h2>${isZh ? '设置' : 'Settings'}</h2></div>
          <button type="button" class="pb-snav-item pb-snav-back" data-action="leave-settings">
            ${ICONS.back}<span>${isZh ? '返回对话' : 'Back to Chat'}</span>
          </button>
          <nav class="pb-snav-list" role="tablist">
            ${navGroups .map(
                (g) => `
              <div class="pb-snav-group">${g.label}</div>
              ${g.items .map(
                  (it) => `
                <button type="button" class="pb-snav-item${state.settingsTab === it.id ? ' on' : ''}" role="tab" aria-selected="${state.settingsTab === it.id}" data-settings-tab="${it.id}">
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
    let list = state.bots.filter((b) => { if (!q) return true; return ( pick(b.name).toLowerCase().includes(q) || pick(b.tag).toLowerCase().includes(q) || pick(b.preview).toLowerCase().includes(q) ); });
    if (state.sortMode === 'manual') list = [...list].reverse();
    return `
      <aside class="pb-side${state.mobileSideOpen ? ' mobile-open' : ''}">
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
            <input type="text" data-input="bot-filter" value="${escapeHtml(state.botFilter)}" placeholder="${isZh ? '搜索 Bot' : 'Search bots'}" aria-label="${isZh ? '搜索 Bot' : 'Search bots'}" />
          </div>
          <button type="button" class="pb-ghost pb-sort-btn${state.sortMode === 'manual' ? ' active' : ''}" data-action="toggle-sort" title="${isZh ? '切换排序方式' : 'Toggle sort order'}" aria-label="${isZh ? '切换排序方式' : 'Toggle sort order'}">${ICONS.sort}</button>
        </div>
        <div class="pb-bot-list">
          ${list .map((b) => {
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
            ${state.bots .map(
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
  function renderMessageRow(m, bot, searchQ) {
    const isZh = zh();
    if (m.role === 'user') {
      const txt = pick(m.text); const hit = searchQ && txt.toLowerCase().includes(searchQ);
      return `
        <div class="pb-msg user">
          <div class="pb-bubble user${hit ? ' search-hit' : ''}">${txt}</div>
          ${m.steered ? `<div class="pb-steer-caption">${isZh ? '✓ 已引导 · Bot 已读' : '✓ Steered · Read by Bot'}</div>` : ''}
        </div>
      `;
    }
    if (m.role === 'bot') {
      const txt = pick(m.text); const hit = searchQ && txt.toLowerCase().includes(searchQ);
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
          ${open ? `<div class="pb-wl-trace">${m.steps.map((s) => `<div>${escapeHtml(s)}</div>`).join('')}</div>` : ''}
        </div>
      `;
    }
    if (m.role === 'ripple-card') {
      return `
        <div class="pb-msg bot">
          <div class="pb-inline-card">
            <div class="pb-card-hd">
              <span class="pb-card-title">Ripple · quic-datagram-perf</span>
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
      if (state.secretDeclined) {
        return `
          <div class="pb-msg bot">
            <div class="pb-receipt">
              <span class="pb-dot-ok"></span>
              <span>${isZh ? 'Apple Developer Token · 已拒绝' : 'Apple Developer Token · Declined'}</span>
            </div>
          </div>
        `;
      }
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
            <div class="pb-card-sub">${isZh ? '用于续签证书的 App Store Connect API Key（仅本地隔离注入，不进入对话上下文）' : 'App Store Connect API Key for cert renewal (injected locally outside chat history and LLM context)'}</div>
            <div class="pb-sc-meta">
              <span class="pb-sc-url">developer.apple.com</span>
              <button type="button" class="pb-sc-provider" data-action="submit-secret"><span class="pb-lilac-pill">Vault</span> ${isZh ? 'Apple Developer Key' : 'Apple Developer Key'}</button>
            </div>
            <div class="pb-sc-inwrap">
              <input type="${state.secretRevealed ? 'text' : 'password'}" class="pb-secret-input" value="${state.secretRevealed ? 'asc-key-demo-8f2a9c' : '••••••••••••••'}" aria-label="Secret token" readonly />
              <button type="button" class="pb-mini-btn" data-action="toggle-secret-reveal">${state.secretRevealed ? (isZh ? '隐藏' : 'Hide') : (isZh ? '显示' : 'Show')}</button>
            </div>
            <label class="pb-sc-save">
              <input type="checkbox" ${state.secretSaveToVault ? 'checked' : ''} data-action="toggle-secret-save" />
              <span>${isZh ? '同时保存到密码库' : 'Save to Vault'}</span>
            </label>
            <div class="pb-card-acts">
              <button type="button" class="pb-txt-btn" data-action="decline-secret">${isZh ? '拒绝' : 'Decline'}</button>
              <button type="button" class="pb-txt-btn" data-action="open-stage-desktop">${isZh ? '使用远程桌面' : 'Use Remote Desktop'}</button>
              <button type="button" class="pb-pill-btn" data-action="submit-secret">${isZh ? '提交' : 'Submit'}</button>
            </div>
          </div>
        </div>
      `;
    }
    return '';
  }
  function renderChatColumn(inStageSidebar) {
    const isZh = zh(); const bot = getActiveBot(); const searchQ = state.chatSearchQuery.trim().toLowerCase(); const matchCount = searchQ ? bot.messages.filter((m) => m.text && pick(m.text).toLowerCase().includes(searchQ)).length : 0; const ringR = 7; const ringC = 2 * Math.PI * ringR; const ringOff = ringC * (1 - Math.max(0.05, bot.ctxPct / 100)); const showSlashAc = state.draft.startsWith('/'); const slashMatches = showSlashAc ? SLASH_COMMANDS.filter((c) => c.name.startsWith(state.draft.slice(1).toLowerCase())) : []; const runningSubCount = state.rippleLanded ? 0 : 2; const blockedCount = state.takeoverActive && bot.id === 'ops' ? 1 : 0;
    return `
      <div class="pb-chat-col">
        <div class="pb-chat-hd">
          ${
            inStageSidebar
              ? `
            <div class="pb-stage-side-nav">
              <button type="button" class="pb-ghost" data-action="close-stage" title="${isZh ? '返回对话' : 'Back to Chat'}" aria-label="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>
              <button type="button" class="pb-ghost active" data-action="toggle-stage-chat" title="${isZh ? '收起对话栏' : 'Collapse chat'}" aria-label="${isZh ? '收起对话栏' : 'Collapse chat'}">${ICONS.sidebar}</button>
            </div>
            ${renderBotSwitcher(bot)}
          `
              : `
            ${state.sideCollapsed ? `<button type="button" class="pb-ghost" data-action="expand-side" title="${isZh ? '展开侧栏' : 'Expand sidebar'}" aria-label="${isZh ? '展开侧栏' : 'Expand sidebar'}">${ICONS.menu}</button>` : ''}
            <button type="button" class="pb-ghost pb-mobile-menu-btn" data-action="toggle-mobile-side" title="${isZh ? '打开侧栏' : 'Open sidebar'}" aria-label="${isZh ? '打开侧栏' : 'Open sidebar'}" aria-expanded="${Boolean(state.mobileSideOpen)}">${ICONS.menu}</button>
            <span class="pb-av-slot" data-av-seed="${bot.seed}" data-av-color="${bot.color}" data-av-size="28" data-av-busy="${state.botStreaming ? '1' : '0'}"></span>
            <div class="pb-who">
              <span class="pb-hd-name">${escapeHtml(pick(bot.name))}</span>
              ${bot.tag ? `<span class="pb-tag">${escapeHtml(pick(bot.tag))}</span>` : ''}
            </div>
            <div class="pb-hd-acts">
              <button type="button" class="pb-ghost${state.chatSearchOpen ? ' active' : ''}" data-action="toggle-chat-search" title="${isZh ? '搜索对话' : 'Search chat'}" aria-label="${isZh ? '搜索对话' : 'Search chat'}">${ICONS.search}</button>
              <button type="button" class="pb-ghost pb-stage-btn${blockedCount ? ' is-warn' : runningSubCount ? ' is-run' : ''}" data-action="open-stage" title="${isZh ? '工作台 Stage' : 'Workspace Stage'}" aria-label="${isZh ? '工作台 Stage' : 'Workspace Stage'}">
                ${ICONS.stage}
                ${
                  blockedCount ? `<span class="pb-hd-pill warn"><span class="pb-pulse-dot warn"></span>${isZh ? `${blockedCount} 待处理` : `${blockedCount} blocked`}</span>` : runningSubCount ? `<span class="pb-hd-pill"><span class="pb-pulse-dot"></span>${runningSubCount}</span>` : ''
                }
              </button>
              <button type="button" class="pb-ghost" data-action="open-stage-desktop" title="${isZh ? '远程桌面' : 'Remote Desktop'}" aria-label="${isZh ? '远程桌面' : 'Remote Desktop'}">
                ${ICONS.desktop}
                ${state.takeoverActive ? '<span class="pb-amber-dot"></span>' : ''}
              </button>
              <button type="button" class="pb-ghost${state.detailOpen ? ' active' : ''}" data-action="toggle-detail" title="${isZh ? 'Bot 详情' : 'Bot details'}" aria-label="${isZh ? 'Bot 详情' : 'Bot details'}">${ICONS.detail}</button>
            </div>
          `
          }
        </div>

        ${
          !inStageSidebar && state.chatSearchOpen
            ? `
          <div class="pb-chat-search">
            ${ICONS.search}
            <input type="text" data-input="chat-search" value="${escapeHtml(state.chatSearchQuery)}" placeholder="${isZh ? '搜索当前 Bot 历史消息…' : 'Search messages in this chat…'}" aria-label="${isZh ? '搜索当前 Bot 历史消息' : 'Search messages in this chat'}" />
            <span class="pb-search-cnt">${searchQ ? `${matchCount} ${isZh ? '条命中' : 'matches'}` : '0/0'}</span>
            <button type="button" class="pb-ghost" data-action="close-chat-search" aria-label="${isZh ? '关闭搜索' : 'Close search'}">${ICONS.close}</button>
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
                  !state.takeoverExpanded ? `<span class="pb-to-sep">·</span><span class="pb-to-reason">${isZh ? '检测到 Passkey / 2FA 验证，请确认后继续' : 'Passkey / 2FA confirmation needed'}</span>` : ''
                }
                <span class="pb-to-chev">${ICONS.chev}</span>
              </button>
              <div class="pb-to-acts">
                <button type="button" class="pb-mini-btn" data-action="open-stage-desktop">${isZh ? '打开桌面' : 'Open Desktop'}</button>
                <button type="button" class="pb-mini-btn go" data-action="resolve-takeover">${isZh ? '恢复 AI' : 'Resume AI'}</button>
              </div>
            </div>
            ${
              state.takeoverExpanded ? `<div class="pb-to-full">${isZh ? '隔离浏览器在 Apple Developer 登录页触发了双重验证（Passkey），Bot 已自动暂停键鼠输入并等待你接管确认。' : 'Isolated browser hit an Apple Developer 2FA prompt. The bot yielded HID input and is waiting for your confirmation.'}</div>` : ''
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
              <div class="pb-streaming-row">
                <span class="pb-typing-dots" aria-hidden="true"><i></i><i></i><i></i></span>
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
              <div class="pb-queued">
                <button type="button" class="pb-queued-send" data-action="send-queued" title="${isZh ? '点击立即发送' : 'Click to send now'}">
                  <span>${isZh ? '排队中：' : 'Queued: '}${escapeHtml(pick(bot.queued))}</span>
                </button>
                <button type="button" class="pb-queued-x" data-action="cancel-queued" aria-label="${isZh ? '取消排队' : 'Cancel queued message'}">×</button>
              </div>
            </div>
          `
              : ''
          }
        </div>

        <div class="pb-composer-wrap">
          ${
            state.attachments.length ? `<div class="pb-att-row">${state.attachments .map( (f, idx) => `<span class="pb-att-chip"><span>${escapeHtml(f)}</span><button type="button" data-rm-att="${idx}" aria-label="${isZh ? `移除 ${escapeHtml(f)}` : `Remove ${escapeHtml(f)}`}">×</button></span>` ) .join('')}</div>` : ''
          }
          <div class="pb-composer">
            ${
              showSlashAc && slashMatches.length
                ? `
              <div class="pb-ac-pop" role="listbox">
                ${slashMatches .map(
                    (c) => `
                  <button type="button" class="pb-ac-item" role="option" data-apply-slash="${c.name}">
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
                  ${['auto', 'ask', 'plan'] .map(
                      (pm) => `
                    <button type="button" class="${bot.permMode === pm ? 'on' : ''}" data-set-perm="${pm}">
                      ${pm === 'auto' ? (isZh ? '自动' : 'Auto') : pm === 'ask' ? (isZh ? '询问' : 'Ask') : (isZh ? '规划' : 'Plan')}
                    </button>`
                    )
                    .join('')}
                </div>
                <div class="pb-pop-sec-lbl">${isZh ? '思考深度' : 'Thinking'}</div>
                <div class="pb-seg">
                  ${['off', 'medium', 'high'] .map(
                      (lv) => `
                    <button type="button" class="${bot.thinking === lv ? 'on' : ''}" data-set-think="${lv}">
                      ${lv === 'off' ? (isZh ? '关闭' : 'Off') : lv === 'medium' ? (isZh ? '中' : 'Med') : (isZh ? '高' : 'High')}
                    </button>`
                    )
                    .join('')}
                </div>
                <div class="pb-pop-sec-lbl">${isZh ? '切换协作 Harness' : 'Switch Harness'}</div>
                <div class="pb-harness-list">
                  ${HARNESS_CATALOG.map(
                    (h) => `
                    <button type="button" class="pb-harness-opt${bot.harness === h.id ? ' on' : ''}" data-set-harness="${h.id}">
                      <span class="pb-harness-left">${getHarnessLogo(h.id)}<strong>${h.label}</strong> <code>${h.model}</code></span>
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
              aria-label="${isZh ? `给 ${pick(bot.name)} 发消息` : `Message ${pick(bot.name)}`}"
              autocomplete="off"
            />
            <div class="pb-composer-bar">
              <button type="button" class="pb-plus-btn" data-action="attach-file" title="${isZh ? '添加附件' : 'Attach file'}" aria-label="${isZh ? '添加附件' : 'Attach file'}">${ICONS.plus}</button>
              <div class="pb-composer-end">
                ${
                  !inStageSidebar
                    ? `
                  <button type="button" class="pb-ctx-btn${state.ctxPopoverOpen ? ' open' : ''}" data-action="toggle-ctx" title="${isZh ? '上下文与缓存状态' : 'Context usage'}" aria-label="${isZh ? '上下文与缓存状态' : 'Context usage'}">
                    <svg viewBox="0 0 18 18" fill="none" stroke-width="2" stroke-linecap="round">
                      <circle cx="9" cy="9" r="${ringR}" class="pb-ring-track"/>
                      <circle cx="9" cy="9" r="${ringR}" class="pb-ring-arc" stroke-dasharray="${ringC}" stroke-dashoffset="${ringOff}"/>
                    </svg>
                  </button>
                  <button type="button" class="pb-model-btn${state.modelPopoverOpen ? ' open' : ''}" data-action="toggle-model-pop" title="${escapeHtml(bot.model)}" aria-label="${escapeHtml(bot.model)}">
                    ${getHarnessLogo(bot.harness)}
                    <span class="pb-model-name pb-model-name-full">${escapeHtml(bot.model)}</span>
                    <span class="pb-model-name pb-model-name-short">${escapeHtml(compactDemoModelLabel(bot.model, bot.harness))}</span>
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
  const DEMO_BOT_THEMES = {
    '#7aaa98': { al: '#7aaa98', tl: '#171717', bl: '#d7e9e1', btl: '#171717', sl: '#d7e9e1', ad: '#507e6e', td: '#ffffff', bd: '#507e6e', btd: '#ffffff', sd: '#1b2c25' },
    '#5b8bb5': { al: '#5b8bb5', tl: '#ffffff', bl: '#d5e6f6', btl: '#171717', sl: '#d5e6f6', ad: '#4978a1', td: '#ffffff', bd: '#4978a1', btd: '#ffffff', sd: '#1a2937' },
    '#d9774b': { al: '#d9774b', tl: '#ffffff', bl: '#ffdbcc', btl: '#171717', sl: '#ffdbcc', ad: '#b95a2e', td: '#ffffff', bd: '#b95a2e', btd: '#ffffff', sd: '#3d1e10' },
    '#9a7bc0': { al: '#9a7bc0', tl: '#ffffff', bl: '#e9def8', btl: '#171717', sl: '#e9def8', ad: '#8667ab', td: '#ffffff', bd: '#8667ab', btd: '#ffffff', sd: '#2c2239' },
    '#7fa14a': { al: '#7fa14a', tl: '#171717', bl: '#dceacc', btl: '#171717', sl: '#dceacc', ad: '#5f7f27', td: '#ffffff', bd: '#5f7f27', btd: '#ffffff', sd: '#212c10' },
    '#e0a23a': { al: '#e0a23a', tl: '#171717', bl: '#f6e0c2', btl: '#171717', sl: '#f6e0c2', ad: '#9e6b00', td: '#ffffff', bd: '#9e6b00', btd: '#ffffff', sd: '#372302' },
    '#c4605e': { al: '#c4605e', tl: '#ffffff', bl: '#ffdad7', btl: '#171717', sl: '#ffdad7', ad: '#af4e4d', td: '#ffffff', bd: '#af4e4d', btd: '#ffffff', sd: '#3d1d1c' },
  };
  function applyDemoBotScope(el, hex) {
    const key = String(hex || '#7aaa98').trim().toLowerCase();
    const t = DEMO_BOT_THEMES[key] || DEMO_BOT_THEMES['#7aaa98'];
    el.setAttribute('data-bot-scope', '');
    el.style.setProperty('--bot-accent-l', t.al);
    el.style.setProperty('--bot-accent-text-l', t.tl);
    el.style.setProperty('--bot-bubble-bg-l', t.bl);
    el.style.setProperty('--bot-bubble-text-l', t.btl);
    el.style.setProperty('--bot-soft-l', t.sl);
    el.style.setProperty('--bot-accent-d', t.ad);
    el.style.setProperty('--bot-accent-text-d', t.td);
    el.style.setProperty('--bot-bubble-bg-d', t.bd);
    el.style.setProperty('--bot-bubble-text-d', t.btd);
    el.style.setProperty('--bot-soft-d', t.sd);
  }
  const ctx = { state, hooks, zh, pick, getActiveBot, renderChatColumn, renderBotSwitcher };
  function render() {
    const bot = getActiveBot(); applyDemoBotScope(container, bot.color); const activeEl = document.activeElement; const focusedInput = activeEl && container.contains(activeEl) ? activeEl.getAttribute('data-input') : null; const selStart = activeEl && typeof activeEl.selectionStart === 'number' ? activeEl.selectionStart : null;
    container.innerHTML = `
      <div class="pb-app${state.sideCollapsed && state.view !== 'settings' ? ' side-collapsed' : ''}">
        ${state.mobileSideOpen ? '<div class="pb-side-backdrop" data-action="close-mobile-side"></div>' : ''}
        ${!state.sideCollapsed || state.view === 'settings' || state.mobileSideOpen ? renderSidebar() : ''}
        <main class="pb-main">
          ${state.view === 'settings' ? renderSettingsMain(ctx) : renderChatColumn(false)}
        </main>
      </div>
      ${renderStageOverlay(ctx)}
      ${renderStandaloneDesktop(ctx)}
      ${renderDetailPanel(ctx)}
      ${renderCreateModal(ctx)}
      ${state.toast ? `<div class="pb-toast">${escapeHtml(state.toast)}</div>` : ''}
    `;
    container.querySelectorAll('.pb-av-slot').forEach((slot) => { mountPebbleAvatar(slot, { seed: slot.dataset.avSeed, color: slot.dataset.avColor, size: Number(slot.dataset.avSize || 32), subBot: slot.dataset.avSub === '1', busy: slot.dataset.avBusy === '1' }); });
    motion.afterRender(state);
    if (focusedInput) { const nextInput = container.querySelector(`[data-input="${focusedInput}"]`); if (nextInput) { nextInput.focus(); if (selStart !== null && typeof nextInput.setSelectionRange === 'function') { nextInput.setSelectionRange(selStart, selStart); } } }
  }
  container.addEventListener('click', (e) => {
    const target = e.target.closest( 'button, [data-action], [data-select-bot], [data-stage-pick-bot], [data-pick-create-harness], [data-settings-tab], [data-select-tab], [data-close-tab], [data-open-tab], [data-standalone-target], [data-standalone-grid], [data-toggle-worklog], [data-apply-slash], [data-rm-att], [data-set-perm], [data-set-think], [data-set-harness], [data-set-theme], [data-set-lang], [data-set-run-mode], [data-toggle-project], [data-toggle-flag], [data-ping-peer], [data-toggle-diff], [data-select-file], [data-pick-color]' );
    if (!target) { if (state.deskMenuOpen || state.ctxPopoverOpen || state.modelPopoverOpen || state.stageBotMenuOpen) { state.deskMenuOpen = false; state.ctxPopoverOpen = false; state.modelPopoverOpen = false; state.stageBotMenuOpen = false; render(); } return; }
    const botId = target.getAttribute('data-select-bot');
    if (botId) { const changed = state.activeBotId !== botId; state.activeBotId = botId; getActiveBot().unread = 0; state.ctxPopoverOpen = false; state.modelPopoverOpen = false; state.deskMenuOpen = false; state.mobileSideOpen = false; if (changed) motion.mark('bot-switch'); render(); return; }
    const stab = target.getAttribute('data-settings-tab');
    if (stab) { state.settingsTab = stab; state.mobileSideOpen = false; motion.mark('settings-tab'); render(); return; }
    const wlId = target.getAttribute('data-toggle-worklog');
    if (wlId) { state.expandedWorklogs[wlId] = !state.expandedWorklogs[wlId]; if (state.expandedWorklogs[wlId]) motion.mark('worklog-toggle'); render(); return; }
    const slashName = target.getAttribute('data-apply-slash');
    if (slashName) { sendDraftMessage(`/${slashName}`); return; }
    const rmAtt = target.getAttribute('data-rm-att');
    if (rmAtt !== null) { state.attachments.splice(Number(rmAtt), 1); render(); return; }
    const perm = target.getAttribute('data-set-perm');
    if (perm) { getActiveBot().permMode = perm; render(); return; }
    const think = target.getAttribute('data-set-think');
    if (think) { getActiveBot().thinking = think; render(); return; }
    const hid = target.getAttribute('data-set-harness');
    if (hid) { const h = HARNESS_CATALOG.find((x) => x.id === hid); if (h) { const b = getActiveBot(); b.harness = h.id; b.model = h.model; state.modelPopoverOpen = false; showToast(zh() ? `已切换至 ${h.label} (${h.model})` : `Switched to ${h.label} (${h.model})`); } return; }
    const themeVal = target.getAttribute('data-set-theme');
    if (themeVal) { hooks.setTheme(themeVal); render(); return; }
    const langVal = target.getAttribute('data-set-lang');
    if (langVal) { hooks.setLang(langVal); return; }
    const runMode = target.getAttribute('data-set-run-mode');
    if (runMode) { state.defaultRunningSendMode = runMode; render(); return; }
    const projIdx = target.getAttribute('data-toggle-project');
    if (projIdx !== null) { const p = state.projects[Number(projIdx)]; if (p) p.synced = !p.synced; render(); return; }
    const flag = target.getAttribute('data-toggle-flag');
    if (flag) { state[flag] = !state[flag]; render(); return; }
    const peerId = target.getAttribute('data-ping-peer');
    if (peerId) { const peer = state.peers.find((p) => p.id === peerId); if (peer) { peer.ping = `${(Math.random() * 4 + 1.2).toFixed(1)}ms ✓`; showToast(`${peer.name} · ${peer.ping}`); } return; }
    const diffId = target.getAttribute('data-toggle-diff');
    if (diffId) { state.rippleDiffId = state.rippleDiffId === diffId ? null : diffId; if (state.rippleDiffId) motion.mark('worklog-toggle'); render(); return; }
    const filePath = target.getAttribute('data-select-file');
    if (filePath) { state.activeFilePath = filePath; motion.mark('file-select'); render(); return; }
    const colorPick = target.getAttribute('data-pick-color');
    if (colorPick) { state.createColor = colorPick; render(); return; }
    const stageBotId = target.getAttribute('data-stage-pick-bot');
    if (stageBotId) { state.activeBotId = stageBotId; const b = getActiveBot(); if (b) b.unread = 0; state.stageBotMenuOpen = false; motion.mark('bot-switch'); render(); return; }
    const harnessPick = target.getAttribute('data-pick-create-harness');
    if (harnessPick) { state.createHarness = harnessPick; render(); return; }
    const stTarget = target.getAttribute('data-standalone-target');
    if (stTarget) { state.deskMenuOpen = false; state.mobileSideOpen = false; state.stageOpen = false; state.standaloneDesktop = { mode: 'single', target: stTarget }; startDesktopConnect(); motion.mark('standalone-open'); render(); return; }
    if (target.hasAttribute('data-standalone-grid')) { clearDesktopConnect(); state.deskMenuOpen = false; state.mobileSideOpen = false; state.stageOpen = false; state.standaloneDesktop = { mode: 'grid' }; motion.mark('standalone-open'); render(); return; }
    const selTab = target.getAttribute('data-select-tab');
    if (selTab) { const changed = state.activeStageTabId !== selTab; state.activeStageTabId = selTab; if (selTab === 'desktop' && changed) { startDesktopConnect(); } else if (selTab !== 'desktop') { clearDesktopConnect(); } motion.mark('stage-tab'); render(); return; }
    const closeTabId = target.getAttribute('data-close-tab');
    if (closeTabId) { e.stopPropagation(); state.stageTabs = state.stageTabs.filter((t) => t.id !== closeTabId); if (state.stageTabs.length === 0) { state.stageTabs.push({ id: 'new', kind: 'new', title: { en: 'New Tab', zh: '新建标签页' }, closable: true }); } if (state.activeStageTabId === closeTabId) { state.activeStageTabId = state.stageTabs[0].id; } motion.mark('stage-tab'); render(); return; }
    const openTabId = target.getAttribute('data-open-tab');
    if (openTabId) { openStageTab(openTabId); return; }
    const action = target.getAttribute('data-action');
    if (!action) return;
    switch (action) {
      case 'toggle-mobile-side': state.mobileSideOpen = !state.mobileSideOpen; if (!state.mobileSideOpen) state.deskMenuOpen = false; render(); break;
      case 'close-mobile-side': state.mobileSideOpen = false; state.deskMenuOpen = false; render(); break;
      case 'collapse-side': if (state.mobileSideOpen) { state.mobileSideOpen = false; state.deskMenuOpen = false; } else { state.sideCollapsed = true; } render(); break;
      case 'expand-side': state.sideCollapsed = false; motion.mark('view-switch'); render(); break;
      case 'toggle-sort': state.sortMode = state.sortMode === 'recent' ? 'manual' : 'recent'; showToast(state.sortMode === 'manual' ? (zh() ? '已切换：手动排序' : 'Sort: Manual') : (zh() ? '已切换：按消息时间' : 'Sort: Recent')); break;
      case 'toggle-desk-menu': state.deskMenuOpen = !state.deskMenuOpen; if (state.deskMenuOpen) motion.mark('popover-open'); render(); break;
      case 'toggle-settings': state.view = state.view === 'settings' ? 'chat' : 'settings'; state.deskMenuOpen = false; state.detailOpen = false; state.mobileSideOpen = false; motion.mark('view-switch'); render(); break;
      case 'leave-settings': state.view = 'chat'; state.mobileSideOpen = false; state.deskMenuOpen = false; motion.mark('view-switch'); render(); break;
      case 'open-create': state.createOpen = true; state.deskMenuOpen = false; state.mobileSideOpen = false; motion.mark('modal-open'); render(); break;
      case 'toggle-detail': state.detailOpen = !state.detailOpen; state.mobileSideOpen = false; if (state.detailOpen) motion.mark('panel-open'); render(); break;
      case 'close-overlays': state.detailOpen = false; state.createOpen = false; state.deskMenuOpen = false; state.stageBotMenuOpen = false; state.mobileSideOpen = false; render(); break;
      case 'toggle-chat-search': state.chatSearchOpen = !state.chatSearchOpen; if (!state.chatSearchOpen) state.chatSearchQuery = ''; else motion.mark('chat-search'); render(); break;
      case 'close-chat-search': state.chatSearchOpen = false; state.chatSearchQuery = ''; render(); break;
      case 'open-stage':
      case 'open-stage-ripple': openStageTab('ripple'); break;
      case 'open-stage-desktop': openStageTab('desktop'); break;
      case 'close-stage': clearDesktopConnect(); state.stageOpen = false; state.stageBotMenuOpen = false; motion.mark('view-switch'); render(); break;
      case 'toggle-stage-bot-menu': state.stageBotMenuOpen = !state.stageBotMenuOpen; if (state.stageBotMenuOpen) motion.mark('popover-open'); render(); break;
      case 'toggle-stage-chat': state.stageChatOpen = !state.stageChatOpen; state.stageBotMenuOpen = false; motion.mark(state.stageChatOpen ? 'stage-chat-open' : 'stage-chat-close'); render(); break;
      case 'close-standalone': clearDesktopConnect(); state.standaloneDesktop = null; motion.mark('view-switch'); render(); break;
      case 'toggle-standalone-mode': if (state.standaloneDesktop?.mode === 'grid') { state.standaloneDesktop = { mode: 'single', target: 'mac-mini' }; startDesktopConnect(); } else { clearDesktopConnect(); state.standaloneDesktop = { mode: 'grid' }; } motion.mark('stage-tab'); render(); break;
      case 'toggle-takeover-expand': state.takeoverExpanded = !state.takeoverExpanded; if (state.takeoverExpanded) motion.mark('worklog-toggle'); render(); break;
      case 'resolve-takeover': state.takeoverActive = false; state.desktopYieldMode = true; motion.mark('takeover-resolve'); showToast(zh() ? '已恢复 AI 自动执行' : 'Resumed AI execution'); break;
      case 'toggle-land-ripple': state.rippleLanded = !state.rippleLanded; motion.mark('ripple-land'); showToast(state.rippleLanded ? (zh() ? '已将 2 个 Worktree 合入 main' : 'Landed 2 worktrees onto main') : (zh() ? '已回滚 Ripple 变更' : 'Rolled back ripple changes')); break;
      case 'toggle-ripple-log': state.rippleTimelineOpen = !state.rippleTimelineOpen; if (state.rippleTimelineOpen) motion.mark('worklog-toggle'); render(); break;
      case 'submit-secret': state.secretSubmitted = true; state.secretDeclined = false; motion.mark('msg-reply'); showToast(zh() ? '密钥已安全提交（零落库）' : 'Secret submitted (redacted receipt)'); break;
      case 'decline-secret': state.secretDeclined = true; state.secretSubmitted = false; motion.mark('msg-reply'); showToast(zh() ? '已拒绝凭据请求' : 'Secret request declined'); break;
      case 'toggle-secret-reveal': state.secretRevealed = !state.secretRevealed; render(); break;
      case 'toggle-secret-save': state.secretSaveToVault = !state.secretSaveToVault; render(); break;
      case 'toggle-desk-drawer': state.desktopDrawerOpen = !state.desktopDrawerOpen; render(); break;
      case 'attach-file': { const next = SAMPLE_ATTACHMENTS[state.attachments.length % SAMPLE_ATTACHMENTS.length]; if (!state.attachments.includes(next)) state.attachments.push(next); render(); break; }
      case 'toggle-ctx': state.ctxPopoverOpen = !state.ctxPopoverOpen; state.modelPopoverOpen = false; if (state.ctxPopoverOpen) motion.mark('popover-open'); render(); break;
      case 'toggle-model-pop': state.modelPopoverOpen = !state.modelPopoverOpen; state.ctxPopoverOpen = false; if (state.modelPopoverOpen) motion.mark('popover-open'); render(); break;
      case 'send-msg': sendDraftMessage(); break;
      case 'stop-stream': if (state.streamTimer) clearTimeout(state.streamTimer); state.botStreaming = false; showToast(zh() ? '已停止当前回合' : 'Stopped current turn'); break;
      case 'send-queued': { const b = getActiveBot(); if (b.queued) { const txt = pick(b.queued); b.queued = null; sendDraftMessage(txt); } break; }
      case 'cancel-queued': e.stopPropagation(); getActiveBot().queued = null; render(); break;
      case 'switch-desk-target': { const targets = ['mac-mini', 'mac-studio', 'predator']; const idx = targets.indexOf(state.desktopTarget); state.desktopTarget = targets[(idx + 1) % targets.length]; startDesktopConnect(); motion.mark('desk-target'); render(); break; }
      case 'toggle-desk-pause': state.desktopPaused = !state.desktopPaused; render(); break;
      case 'toggle-desk-yield': if (state.takeoverActive) { state.takeoverActive = false; state.desktopYieldMode = true; motion.mark('takeover-resolve'); } else { state.desktopYieldMode = !state.desktopYieldMode; } render(); break;
      case 'run-dream': if (state.dreamRunning) break; state.dreamRunning = true; render(); setTimeout(() => { state.dreamRunning = false; state.memoryCount += 1; showToast(zh() ? 'Dream 整合完成 · 新增 1 条长期记忆' : 'Dream complete · +1 durable memory'); }, 650); break;
    }
  });
  container.addEventListener('input', (e) => { const inp = e.target.getAttribute('data-input'); motion.mark('none'); if (inp === 'composer') { state.draft = e.target.value; render(); } else if (inp === 'bot-filter') { state.botFilter = e.target.value; render(); } else if (inp === 'chat-search') { state.chatSearchQuery = e.target.value; render(); } });
  container.addEventListener('keydown', (e) => { if (e.target.getAttribute('data-input') === 'composer' && e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); sendDraftMessage(); } });
  document.addEventListener('keydown', (e) => { if (e.key !== 'Escape') return; if (state.mobileSideOpen || state.createOpen || state.detailOpen || state.deskMenuOpen || state.ctxPopoverOpen || state.modelPopoverOpen || state.stageBotMenuOpen) { state.mobileSideOpen = false; state.createOpen = false; state.detailOpen = false; state.deskMenuOpen = false; state.ctxPopoverOpen = false; state.modelPopoverOpen = false; state.stageBotMenuOpen = false; render(); } });
  container.addEventListener('submit', (e) => { if (e.target.getAttribute('data-form') === 'create-bot') { e.preventDefault(); const fd = new FormData(e.target); const name = String(fd.get('name') || '').trim(); const tag = String(fd.get('tag') || '').trim(); const hid = String(fd.get('harness') || 'agy'); if (!name) return; const h = HARNESS_CATALOG.find((x) => x.id === hid) || HARNESS_CATALOG[0]; const newId = `bot-${Date.now()}`; state.bots.unshift({ id: newId, seed: `pebble-${(state.bots.length % 7) + 1}`, color: state.createColor, name: { en: name, zh: name }, tag: tag ? { en: tag, zh: tag } : null, harness: h.id, model: h.model, thinking: h.thinking, permMode: 'auto', time: nowTime(), unread: 0, ctxPct: 4, ctxUsed: '4.2k', preview: { en: 'Workspace ready · synced across peers', zh: '工作区已就绪 · 已同步至各设备' }, queued: null, messages: [ { id: `init-${Date.now()}`, role: 'bot', text: { en: `Workspace <code>workspaces/${escapeHtml(name.toLowerCase())}/</code> created with <code>${h.id} · ${h.model}</code>.`, zh: `已创建独立工作区 <code>workspaces/${escapeHtml(name.toLowerCase())}/</code>，绑定本地引擎 <code>${h.id} · ${h.model}</code>。` } }] }); state.activeBotId = newId; state.createOpen = false; motion.mark('bot-switch'); showToast(zh() ? `已创建并同步 ${name}` : `Created & synced ${name}`); } });
  render();
  return { render };
}
