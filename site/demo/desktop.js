import { ICONS } from './data.js';
export function renderDesktopCanvas(ctx, targetId, compact = false) {
  const { state, zh } = ctx; const isZh = zh(); const isPredator = targetId === 'predator'; const isStudio = targetId === 'mac-studio'; const wallClass = isPredator ? 'wall-predator' : isStudio ? 'wall-mac-studio' : 'wall-mac-mini'; const osBrand = isPredator ? 'Ubuntu' : ''; const appName = isPredator ? 'Terminal · RTX 4090' : isStudio ? 'Cursor' : 'Chrome'; const statText = isPredator ? 'NVENC 4K60 · 6ms' : isStudio ? 'Local 5K · 0.4ms' : 'QUIC 4K60 · 9ms'; const isWarn = !isPredator && !isStudio && state.takeoverActive; let windowsHtml = '';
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
          <div class="dim">pinned workspace: ~/repos/bot-hub<span class="pb-rd-caret"></span></div>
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
          <div><span class="ok">●</span> Gemini 4 Neon (local auth)</div>
          <div><span class="ok">●</span> GPT-6.3 Astra (local auth)</div>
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
          <div><span class="acc">func</span> (s *Stream) SendFrame(f []byte) error<span class="pb-rd-caret"></span></div>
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
          <div class="dim">lease: ${state.desktopYieldMode ? 'HID idle-yield' : 'manual takeover'}<span class="pb-rd-caret"></span></div>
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
                !compact ? `<div class="pb-rd-auth-sub">${isZh ? 'Bot 正在后台隔离浏览器中自动导出签名证书，随时移动鼠标即可让位。' : 'Bot is exporting the signing cert in the isolated browser. Move mouse anytime to yield.'}</div>` : ''
              }
            </div>
          `
          }
        </div>
      </div>
    `;
  }
  const cursorLabel = isWarn ? isZh ? '你 · 接管中' : 'You · Takeover' : isZh ? 'Pebble · HID' : 'Pebble · HID';
  const isConnecting = !compact && state.desktopConnectPhase !== null && state.desktopConnectPhase !== undefined;
  const connectPhase = isConnecting ? state.desktopConnectPhase : 2;
  const connectMeta = getDesktopConnectMeta(connectPhase, isZh);
  const frameCls = `pb-rd-frame ${wallClass}${isConnecting ? ' is-connecting' : ''}${!compact && state.desktopFrameRevealing ? ' is-revealing' : ''}`;
  return `
    <div class="pb-rd-canvas${compact ? ' compact' : ''}${state.desktopPaused && !compact ? ' is-paused' : ''}">
      <div class="${frameCls}">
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
      </div>
      ${
        isConnecting
          ? `
        <div class="pb-rd-conn-overlay">
          <div class="pb-rd-conn-card">
            <div class="pb-rd-conn-wrap phase-${connectPhase}" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${connectMeta.pctNum}" aria-label="${connectMeta.label}">
              <div class="pb-rd-conn-track-wrap">
                <div class="pb-rd-conn-track">
                  <div class="pb-rd-conn-fill"></div>
                </div>
                <div class="pb-rd-conn-nodes" aria-hidden="true">
                  ${[0, 1, 2].map((idx) => `<span class="pb-rd-conn-node${idx < connectPhase ? ' done' : idx === connectPhase ? ' active' : ''}"></span>`).join('')}
                </div>
              </div>
              <div class="pb-rd-conn-meta">
                <div class="pb-rd-conn-label">${connectMeta.label}</div>
                <span class="pb-rd-conn-pct">${connectMeta.pct}</span>
              </div>
            </div>
          </div>
        </div>
      `
          : ''
      }
      ${
        !compact && state.desktopPaused && !isConnecting ? `<div class="pb-rd-paused-veil"><button type="button" class="pb-rd-paused-pill" data-action="toggle-desk-pause">${isZh ? '画面已暂停 · 点击继续' : 'Stream Paused · Tap to Resume'}</button></div>` : ''
      }
    </div>
  `;
}

export function getDesktopConnectMeta(phase, isZh) {
  if (phase === 2) {
    return { label: isZh ? '首帧已就绪' : 'First frame ready', pct: '100%', pctNum: 100 };
  }
  if (phase === 1) {
    return { label: isZh ? '等待首帧画面…' : 'Waiting for first frame…', pct: '78%', pctNum: 78 };
  }
  return { label: isZh ? '正在通过 QUIC 连接…' : 'Connecting via QUIC…', pct: '34%', pctNum: 34 };
}
export function renderStandaloneDesktop(ctx) {
  const { state, zh } = ctx; if (!state.standaloneDesktop) return ''; const isZh = zh(); const isGrid = state.standaloneDesktop.mode === 'grid'; const screens = [ { id: 'mac-studio', name: 'Mac Studio' }, { id: 'mac-mini', name: 'Mac mini', takeover: state.takeoverActive }, { id: 'predator', name: 'predator (Linux GPU)' }];
  return `
    <div class="pb-standalone-desk">
      <div class="pb-standalone-bar">
        <div class="pb-row-left">
          <button type="button" class="pb-ghost" data-action="close-standalone" title="${isZh ? '返回对话' : 'Back to Chat'}" aria-label="${isZh ? '返回对话' : 'Back to Chat'}">${ICONS.back}</button>
          <strong>${isGrid ? (isZh ? '全部屏幕' : 'All Screens') : state.standaloneDesktop.target}</strong>
        </div>
        <button type="button" class="pb-mini-btn" data-action="toggle-standalone-mode">${isGrid ? (isZh ? '单屏聚焦' : 'Single View') : (isZh ? '全部屏幕' : 'All Screens')}</button>
      </div>
      ${
        isGrid
          ? `
        <div class="pb-screen-grid">
          ${screens .map(
              (s) => `
            <button type="button" class="pb-screen-tile" data-standalone-target="${s.id}">
              ${renderDesktopCanvas(ctx, s.id, true)}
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
          ${renderDesktopCanvas(ctx, state.standaloneDesktop.target, false)}
          <button type="button" class="pb-edge-dock" data-action="toggle-desk-drawer" aria-expanded="${Boolean(state.desktopDrawerOpen)}" aria-label="${isZh ? '打开控制中心' : 'Open Control Center'}">
            <span class="pb-health-pebble" aria-hidden="true"></span>
            <span class="pb-edge-bars" aria-hidden="true"><i></i><i></i><i></i></span>
          </button>
          ${state.desktopDrawerOpen ? `
          <div class="pb-desk-drawer" role="dialog" aria-label="${isZh ? '控制中心' : 'Control Center'}">
            <div class="pb-desk-drawer-hd">
              <strong>${state.standaloneDesktop.target} · 60fps</strong>
              <button type="button" class="pb-mini-btn" data-action="toggle-desk-drawer">✕</button>
            </div>
            <div class="pb-desk-drawer-acts">
              <button type="button" class="pb-stage-pill" data-action="toggle-desk-pause">${state.desktopPaused ? (isZh ? '继续画面' : 'Resume') : (isZh ? '暂停画面' : 'Pause')}</button>
              <button type="button" class="pb-stage-pill" data-action="close-standalone">${isZh ? '退出桌面' : 'Close'}</button>
            </div>
          </div>` : ''}
        </div>
      `
      }
    </div>
  `;
}
