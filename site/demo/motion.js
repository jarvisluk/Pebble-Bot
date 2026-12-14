/**
 * Targeted micro-animation controller for the interactive Pebble UI demo.
 *
 * Key design principles:
 * 1. Entrance stagger plays smoothly when Stage 2 (#demo-stage) enters view.
 * 2. Action-scoped transitions animate only the region that changed (bot switch,
 *    message send/reply, stage open/tab switch, drawer, modal, popover, toast).
 * 3. Typing in inputs sets kind = 'none', so chat bubbles never flicker on keystrokes.
 */
export function createDemoMotion(container) {
  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  let pendingKind = 'none';
  let entrancePlayed = false;
  let entranceTimer = null;

  function mark(kind) {
    pendingKind = kind || 'none';
  }

  function triggerEntrance() {
    if (reduced || entrancePlayed) return;
    entrancePlayed = true;
    container.classList.remove('pb-entering');
    void container.offsetWidth;
    container.classList.add('pb-entering');
    if (entranceTimer) clearTimeout(entranceTimer);
    entranceTimer = setTimeout(() => {
      container.classList.remove('pb-entering');
    }, 960);
  }

  // Watch staged scroll attribute (data-stage="1" is the interactive UI demo stage)
  if (!reduced && typeof MutationObserver !== 'undefined') {
    const html = document.documentElement;
    const checkStageAttr = () => {
      if (html.getAttribute('data-stage') === '1') {
        triggerEntrance();
      }
    };
    const mo = new MutationObserver(checkStageAttr);
    mo.observe(html, { attributes: true, attributeFilter: ['data-stage'] });
    checkStageAttr();
  }

  // Also observe direct intersection (for mobile / non-staged scroll)
  if (!reduced && typeof IntersectionObserver !== 'undefined') {
    const io = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting && entry.intersectionRatio > 0.25) {
            triggerEntrance();
            io.disconnect();
            break;
          }
        }
      },
      { threshold: [0.25, 0.5] }
    );
    io.observe(container);
  }

  function addAnim(selector, cls, all = false) {
    if (all) {
      container.querySelectorAll(selector).forEach((el) => el.classList.add(cls));
    } else {
      const el = container.querySelector(selector);
      if (el) el.classList.add(cls);
    }
  }

  function afterRender(state) {
    const kind = pendingKind;
    pendingKind = 'none';
    if (reduced || kind === 'none') return;

    switch (kind) {
      case 'bot-switch':
        addAnim('.pb-chat-hd .pb-who', 'pb-anim-fade');
        addAnim('.pb-stream', 'pb-anim-stream');
        break;
      case 'view-switch':
        addAnim('.pb-side', 'pb-anim-fade');
        addAnim('.pb-main', 'pb-anim-view');
        break;
      case 'settings-tab':
        addAnim('.pb-set-hd h1', 'pb-anim-fade');
        addAnim('.pb-set-inner', 'pb-anim-view');
        break;
      case 'stage-open':
        addAnim('.pb-stage-shell', 'pb-anim-stage');
        break;
      case 'stage-tab':
        addAnim('.pb-stage-body > *', 'pb-anim-tab');
        break;
      case 'standalone-open':
        addAnim('.pb-standalone-desk', 'pb-anim-stage');
        break;
      case 'panel-open':
        addAnim('.pb-shade', 'pb-anim-shade');
        addAnim('.pb-panel', 'pb-anim-drawer');
        break;
      case 'modal-open':
        addAnim('.pb-shade', 'pb-anim-shade');
        addAnim('.pb-modal', 'pb-anim-modal');
        break;
      case 'popover-open':
        addAnim('.pb-pop, .pb-ft-menu, .pb-bot-dd-menu, .pb-ac-pop', 'pb-anim-pop', true);
        break;
      case 'msg-sent':
      case 'msg-reply': {
        container.querySelectorAll('.pb-stream').forEach((stream) => {
          const msgs = stream.querySelectorAll('.pb-msg');
          const last = msgs[msgs.length - 1];
          if (last) last.classList.add('pb-anim-msg-in');
        });
        break;
      }
      case 'ripple-land':
        addAnim('.pb-inline-card', 'pb-anim-flash', true);
        addAnim('.pb-ripple-top', 'pb-anim-flash');
        break;
      case 'takeover-resolve':
        addAnim('.pb-rd-auth-card', 'pb-anim-flash', true);
        break;
      case 'worklog-toggle':
        addAnim('.pb-wl-trace, .pb-diff-box, .pb-to-full', 'pb-anim-expand', true);
        break;
      case 'chat-search':
        addAnim('.pb-chat-search', 'pb-anim-expand');
        break;
      case 'desk-target':
        addAnim('.pb-rd-canvas', 'pb-anim-tab');
        break;
      case 'file-select':
        addAnim('.pb-file-preview', 'pb-anim-fade');
        break;
      default:
        break;
    }

    if (state.toast) {
      addAnim('.pb-toast', 'pb-anim-toast');
    }
  }

  return { mark, afterRender, triggerEntrance };
}
