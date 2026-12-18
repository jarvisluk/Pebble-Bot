function getConstellationScale() {
  const w = window.innerWidth;
  if (w <= 480) return 0.48;
  if (w <= 768) return 0.58;
  if (w <= 900) return 0.78;
  return 1;
}

function syncConstellationAvatarSizes(constellation) {
  if (!constellation) return;
  const scale = getConstellationScale();
  constellation.querySelectorAll('[data-pebble-size]').forEach((el) => {
    if (!el.dataset.pebbleBaseSize) {
      el.dataset.pebbleBaseSize = el.dataset.pebbleSize || '44';
    }
    const base = Number(el.dataset.pebbleBaseSize) || 44;
    const scaled = Math.max(24, Math.round(base * scale));
    el.style.width = `${scaled}px`;
    el.style.height = `${scaled}px`;
    const svg = el.querySelector('svg');
    if (svg) {
      svg.setAttribute('width', String(scaled));
      svg.setAttribute('height', String(scaled));
    }
  });
}

let resizeBound = false;

export function initHeroPebbleParade() {
  const root = document.documentElement;
  const constellation = document.querySelector('.pebble-constellation');
  const clearIntro = () => {
    delete root.dataset.intro;
  };

  bindBotClickConfetti();
  syncConstellationAvatarSizes(constellation);

  if (!resizeBound) {
    resizeBound = true;
    window.addEventListener(
      'resize',
      () => {
        syncConstellationAvatarSizes(constellation);
      },
      { passive: true },
    );
  }

  if (!constellation) {
    clearIntro();
    return;
  }

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  const isCoarse = window.matchMedia && window.matchMedia('(pointer: coarse)').matches;
  const navType = performance.getEntriesByType?.('navigation')?.[0]?.type;
  const isReloadAtTop = navType === 'reload' && window.scrollY < 160;
  if (isReloadAtTop && location.hash) {
    history.replaceState(null, '', location.pathname + location.search);
    window.scrollTo(0, 0);
  }

  const hasDeepHash = Boolean(location.hash && location.hash !== '#top') && !isReloadAtTop;
  const skip =
    reduced ||
    typeof Element.prototype.animate !== 'function' ||
    hasDeepHash;

  if (skip) {
    clearIntro();
    if (window.innerWidth > 900 && !isCoarse) {
      fireHeroConfettiBurst({ reduced: true });
    } else {
      const host = document.getElementById('hero-confetti');
      if (host) host.innerHTML = '';
    }
    return;
  }

  const flockSpecs = [
    { sel: '.flock-2', pose: { x: -136, y: 14, z: 5, rot: -10 } }, // blue (left anchor)
    { sel: '.flock-1', pose: { x: -58, y: -40, z: 3, rot: 11 } }, // coral (peeking over shoulder)
    { sel: '.flock-6', pose: { x: -28, y: 38, z: 6, rot: -7 } }, // olive (snuggled low in front)
    { sel: '.flock-4', pose: { x: 16, y: -56, z: 7, rot: 15 } }, // tiny mint (perched playfully high)
    { sel: '.flock-3', pose: { x: 64, y: -2, z: 4, rot: -6 } }, // big mint (flagship right-center)
    { sel: '.flock-5', pose: { x: 154, y: 20, z: 3, rot: 12 } }, // lavender (snuggled right)
  ];
  const entries = flockSpecs
    .map(({ sel, pose }) => {
      const el = constellation.querySelector(sel);
      if (!el) return null;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return null;
      return { el, pose, rect };
    })
    .filter(Boolean);
  if (entries.length < 2) {
    clearIntro();
    return;
  }
  const stageEl = constellation.closest('.hero-stage') || constellation;
  const stageRect = stageEl.getBoundingClientRect();
  if (stageRect.width < 100) {
    clearIntro();
    return;
  }

  root.dataset.intro = 'blackout';
  constellation.classList.add('is-parading');
  const isStacked = window.innerWidth <= 1040;
  const isCompact = window.innerWidth <= 768;
  const PARADE_SCALE = isCompact ? 1.28 : 1.14;
  const cx = stageRect.width / 2;
  const cy = Math.round(stageRect.height * 0.42);
  const huddleScaleX = isStacked
    ? Math.max(0.46, Math.min(0.84, (stageRect.width - 72) / 310))
    : 1;
  const huddleScaleY = isStacked
    ? Math.max(0.5, Math.min(0.86, huddleScaleX * 1.06))
    : 1;
  const arcLift = isCompact ? 46 : isStacked ? 68 : 108;
  const arcJitter = isCompact ? 14 : 26;
  const burstTimer = setTimeout(() => {
    fireHeroConfettiBurst({ reduced: false });
  }, 820);
  let cleanupIntroTimer = 0;
  const revealTimer = setTimeout(() => {
    root.dataset.intro = 'reveal';
    cleanupIntroTimer = setTimeout(clearIntro, 860);
  }, 1480);

  const animations = [];
  entries.forEach(({ el, pose, rect }, i) => {
    el.style.zIndex = String(pose.z);
    const homeX = rect.left - stageRect.left + rect.width / 2;
    const homeY = rect.top - stageRect.top + rect.height / 2;
    const slotX = cx + Math.round(pose.x * huddleScaleX);
    const slotY = cy + Math.round(pose.y * huddleScaleY);
    const dx = Math.round(slotX - homeX);
    const dy = Math.round(slotY - homeY);
    const midX = Math.round(dx * 0.46);
    const midY = Math.round(Math.min(dy, 0) - arcLift - (i % 2) * arcJitter);
    const rot0 = pose.rot;
    const tilt = dx > 0 ? -18 : 18;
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
      {
        offset: at(popPeak),
        opacity: 1,
        transform: `translate(${dx}px, ${dy - 16}px) scale(${(PARADE_SCALE * 1.12).toFixed(2)}, ${(PARADE_SCALE * 0.92).toFixed(2)}) rotate(${rot0}deg)`,
        easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
      },
      { offset: at(popLand), opacity: 1, transform: `translate(${dx}px, ${dy}px) scale(${PARADE_SCALE}) rotate(${rot0}deg)` },
      {
        offset: at(Math.min(wiggleAt, hopStart - 130)),
        opacity: 1,
        transform: `translate(${dx + (i % 2 === 0 ? 5 : -5)}px, ${dy - 12}px) scale(${(PARADE_SCALE * 1.03).toFixed(2)}) rotate(${-rot0 * 0.55}deg)`,
      },
      {
        offset: at(hopStart - 70),
        opacity: 1,
        transform: `translate(${dx}px, ${dy}px) scale(${PARADE_SCALE}) rotate(${rot0 * 0.45}deg)`,
      },
      {
        offset: at(hopStart),
        opacity: 1,
        transform: `translate(${dx}px, ${dy + 13}px) scale(${(PARADE_SCALE * 1.14).toFixed(2)}, ${(PARADE_SCALE * 0.84).toFixed(2)}) rotate(0deg)`,
        easing: 'cubic-bezier(0.2, 0.9, 0.3, 1)',
      },
      {
        offset: at(hopStart + hopDur * 0.42),
        opacity: 1,
        transform: `translate(${midX}px, ${midY}px) scale(0.96, 1.16) rotate(${tilt}deg)`,
        easing: 'cubic-bezier(0.32, 0, 0.22, 1)',
      },
      {
        offset: at(hopStart + hopDur * 0.82),
        opacity: 1,
        transform: `translate(0px, 7px) scale(1.14, 0.86) rotate(${Math.round(-tilt * 0.25)}deg)`,
        easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
      },
      { offset: at(hopStart + hopDur * 0.93), opacity: 1, transform: 'translate(0px, -4px) scale(0.97, 1.04) rotate(0deg)' },
      { offset: 1, opacity: 1, transform: 'translate(0px, 0px) scale(1, 1) rotate(0deg)' },
    ];
    const anim = el.animate(keyframes, { duration: totalDur, fill: 'both' });
    animations.push(anim.finished.catch(() => {}));
  });

  Promise.all(animations).then(() => {
    clearTimeout(burstTimer);
    entries.forEach(({ el }) => {
      el.style.zIndex = '';
    });
    constellation.classList.remove('is-parading');
    if (root.dataset.intro === 'blackout') {
      clearTimeout(revealTimer);
      root.dataset.intro = 'reveal';
      cleanupIntroTimer = setTimeout(clearIntro, 860);
    } else if (!cleanupIntroTimer) {
      clearIntro();
    }
  });
}

let botPopBound = false;

function bindBotClickConfetti() {
  if (botPopBound) return;
  botPopBound = true;
  const getPopLayer = () => {
    let layer = document.getElementById('bot-pop-layer');
    if (!layer) {
      layer = document.createElement('div');
      layer.id = 'bot-pop-layer';
      layer.setAttribute('aria-hidden', 'true');
      layer.style.cssText = 'position:fixed;inset:0;pointer-events:none;z-index:60;overflow:hidden;';
      document.body.append(layer);
    }
    return layer;
  };
  document.addEventListener('click', (e) => {
    const botEl = e.target.closest('.flock-item, .peek-bot');
    if (!botEl) return;
    const rect = botEl.getBoundingClientRect();
    spawnMiniConfettiPop(getPopLayer(), rect.left + rect.width / 2, rect.top + rect.height / 2);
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
  const isCompact = window.innerWidth <= 768;
  if (isCompact && reduced) return;

  const rect = host.getBoundingClientRect();
  const maxSafeHalfW = Math.max(100, Math.min(rect.width / 2, window.innerWidth / 2) - (isCompact ? 24 : 32));
  const halfW = Math.min(Math.max(isCompact ? 140 : 220, rect.width / 2), maxSafeHalfW);
  const halfH = Math.max(isCompact ? 120 : 160, Math.min(rect.height / 2, window.innerHeight * 0.44));

  const constellation = document.querySelector('.pebble-constellation');
  let mobileOriginY = null;
  let mobileParadeTopRel = -29;
  if (isCompact && constellation) {
    const pRect = constellation.getBoundingClientRect();
    if (pRect.height > 0) {
      mobileOriginY = Math.round(pRect.top - rect.top + pRect.height / 2);
      mobileParadeTopRel = Math.round(pRect.top - rect.top - mobileOriginY);
      host.style.setProperty('--hc-origin-y', `${mobileOriginY}px`);
    }
  } else {
    host.style.removeProperty('--hc-origin-y');
  }

  const settledSpecs = [
    { rx: -0.72, ry: -0.96, rot: -34, kind: 'wave', color: '#d9774b' },
    { rx: -0.48, ry: -0.96, rot: -62, kind: 'arc', color: '#7aaa98' },
    { rx: -0.60, ry: -0.66, rot: -22, kind: 'long', color: '#c49a3c' },
    { rx: -1.02, ry: -0.40, rot: -16, kind: 'tag', color: '#9a7bc0' },
    { rx: -1.04, ry: 0.40, rot: 18, kind: 'curl', color: '#c49a3c' },
    { rx: -0.82, ry: 0.74, rot: 38, kind: 'wave', color: '#5b8bb5' },
    { rx: -0.54, ry: 0.90, rot: 52, kind: 'arc', color: '#7fa14a' },
    { rx: -0.34, ry: 0.98, rot: 70, kind: 'strip', color: '#d9774b' },
    { rx: 0.48, ry: -0.96, rot: 62, kind: 'arc', color: '#c49a3c' },
    { rx: 0.62, ry: -0.68, rot: 24, kind: 'long', color: '#7fa14a' },
    { rx: 0.68, ry: -1.04, rot: 28, kind: 'wave', color: '#7aaa98' },
    { rx: 1.06, ry: -0.68, rot: 18, kind: 'tag', color: '#d9774b' },
    { rx: 1.02, ry: 0.02, rot: -14, kind: 'curl', color: '#d9774b' },
    { rx: 0.82, ry: 0.74, rot: -36, kind: 'wave', color: '#9a7bc0' },
    { rx: 0.54, ry: 0.90, rot: -50, kind: 'arc', color: '#5b8bb5' },
    { rx: 0.34, ry: 0.98, rot: -68, kind: 'strip', color: '#7aaa98' },
  ];

  const mobileSettledSpecs = [
    { rx: -0.92, dyAbove: 22, rot: -26, kind: 'wave', color: '#d9774b' },
    { rx: -0.54, dyAbove: 34, rot: -16, kind: 'long', color: '#c49a3c' },
    { rx: -0.18, dyAbove: 22, rot: -14, kind: 'arc', color: '#7aaa98' },
    { rx: 0.22, dyAbove: 32, rot: 14, kind: 'arc', color: '#c49a3c' },
    { rx: 0.58, dyAbove: 22, rot: 22, kind: 'tag', color: '#9a7bc0' },
    { rx: 0.92, dyAbove: 32, rot: 18, kind: 'wave', color: '#7aaa98' },
  ];

  const KIND_SIZES = { wave: [56, 22], curl: [40, 24], arc: [38, 18], long: [30, 6], strip: [20, 8], tag: [14, 10] };
  const activeSettled = isCompact ? mobileSettledSpecs : settledSpecs;
  const mobileBandHalfW = Math.min(maxSafeHalfW - 14, 140);

  activeSettled.forEach((s, idx) => {
    const node = makeConfettiNode(s.kind, s.color);
    let tx;
    let ty;
    if (isCompact) {
      const [kw, kh] = KIND_SIZES[s.kind] || [20, 10];
      node.style.marginLeft = `${-Math.round(kw / 2)}px`;
      node.style.marginTop = `${-Math.round(kh / 2)}px`;
      tx = Math.max(-mobileBandHalfW, Math.min(mobileBandHalfW, Math.round(s.rx * mobileBandHalfW)));
      const rawTy = mobileParadeTopRel - s.dyAbove;
      const minTy = mobileOriginY != null ? -(mobileOriginY - 18) : rawTy;
      ty = Math.max(minTy, rawTy);
    } else {
      tx = Math.max(-maxSafeHalfW, Math.min(maxSafeHalfW, Math.round(s.rx * halfW * 0.9)));
      ty = Math.round(s.ry * halfH * 0.88);
    }
    node.style.setProperty('--tx', `${tx}px`);
    node.style.setProperty('--ty', `${ty}px`);
    node.style.setProperty('--tr', `${s.rot}deg`);
    node.style.setProperty('--sx', `${idx % 2 === 0 ? 4 : -4}px`);
    node.style.setProperty('--sway-delay', `${(-idx * 0.45).toFixed(2)}s`);
    host.append(node);
    if (reduced || typeof node.animate !== 'function') {
      node.style.opacity = isCompact ? '0.78' : '0.9';
      node.classList.add('is-settled');
      return;
    }
    const spin = s.rot + (idx % 2 === 0 ? 240 : -240);
    const overshootX = Math.max(-maxSafeHalfW, Math.min(maxSafeHalfW, Math.round(tx * 1.14)));
    const overshootY = Math.round(ty * 1.14 - 16);
    const settledOpacity = isCompact ? '0.78' : '0.9';
    const anim = node.animate(
      [
        { offset: 0, opacity: 0, transform: 'translate(0px, 0px) scale(0.2) rotate(0deg)' },
        {
          offset: 0.14,
          opacity: 1,
          transform: `translate(${Math.round(tx * 0.36)}px, ${Math.round(ty * 0.36 - 28)}px) scale(1.22, 0.7) rotate(${Math.round(spin * 0.45)}deg)`,
        },
        {
          offset: 0.62,
          opacity: 0.98,
          transform: `translate(${overshootX}px, ${overshootY}px) scale(1.05, 0.9) rotate(${Math.round(spin * 0.92)}deg)`,
          easing: 'cubic-bezier(0.16, 1, 0.3, 1)',
        },
        { offset: 1, opacity: Number(settledOpacity), transform: `translate(${tx}px, ${ty}px) scale(1, 1) rotate(${s.rot}deg)` },
      ],
      {
        duration: 940 + (idx % 4) * 65,
        delay: (idx % 5) * 20,
        fill: 'forwards',
        easing: 'cubic-bezier(0.12, 0.9, 0.24, 1)',
      },
    );
    anim.finished
      .then(() => {
        node.style.opacity = settledOpacity;
        node.classList.add('is-settled');
        anim.cancel();
      })
      .catch(() => {
        node.style.opacity = settledOpacity;
        node.classList.add('is-settled');
      });
  });

  if (reduced || typeof Element.prototype.animate !== 'function') return;
  const kinds = ['wave', 'curl', 'arc', 'long', 'strip', 'tag'];
  const burstCount = isCompact ? 12 : 22;
  for (let i = 0; i < burstCount; i++) {
    const angle = (Math.PI * 2 * i) / burstCount + ((i % 3) - 1) * 0.12;
    const dist = isCompact ? 62 + (i % 3) * 20 : 220 + (i % 5) * 76;
    const rawBx = Math.round(Math.cos(angle) * dist * (isCompact ? 1.15 : 1.38));
    const bx = Math.max(-maxSafeHalfW, Math.min(maxSafeHalfW, rawBx));
    const by = Math.round(Math.sin(angle) * dist * (isCompact ? 0.56 : 0.88) - (isCompact ? 22 : 30));
    const fallY = by + (isCompact ? 34 : 84) + (i % 4) * (isCompact ? 10 : 26);
    const spin = (i % 2 === 0 ? 1 : -1) * (280 + (i % 4) * 100);
    const node = makeConfettiNode(kinds[i % kinds.length], CONFETTI_COLORS[i % CONFETTI_COLORS.length]);
    host.append(node);
    const endBx = Math.max(-maxSafeHalfW, Math.min(maxSafeHalfW, Math.round(bx * 1.12)));
    const anim = node.animate(
      [
        { offset: 0, opacity: 0, transform: 'translate(0px, 0px) scale(0.2) rotate(0deg)' },
        {
          offset: 0.12,
          opacity: 1,
          transform: `translate(${Math.round(bx * 0.42)}px, ${Math.round(by * 0.42 - 22)}px) scale(1.2, 0.62) rotate(${Math.round(spin * 0.35)}deg)`,
        },
        {
          offset: 0.56,
          opacity: 0.95,
          transform: `translate(${bx}px, ${by}px) scale(0.95, 1.12) rotate(${Math.round(spin * 0.78)}deg)`,
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        },
        { offset: 1, opacity: 0, transform: `translate(${endBx}px, ${fallY}px) scale(0.7, 0.45) rotate(${spin}deg)` },
      ],
      {
        duration: (isCompact ? 1020 : 1220) + (i % 4) * 110,
        delay: (i % 6) * 20,
        fill: 'forwards',
        easing: 'cubic-bezier(0.14, 0.88, 0.28, 1)',
      },
    );
    anim.finished.then(() => node.remove()).catch(() => node.remove());
  }
}

function spawnMiniConfettiPop(host, x, y) {
  if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  if (typeof Element.prototype.animate !== 'function') return;
  const isNarrow = window.innerWidth <= 768;
  const pad = 20;
  const clampedX = Math.max(pad, Math.min(window.innerWidth - pad, x));
  const clampedY = Math.max(pad, Math.min(window.innerHeight - pad, y));
  const count = isNarrow ? 8 : 12;
  const kinds = ['curl', 'arc', 'long', 'strip', 'wave', 'tag'];
  for (let i = 0; i < count; i++) {
    const angle = (Math.PI * 2 * i) / count + (i % 2) * 0.18;
    const dist = isNarrow ? 38 + (i % 3) * 20 : 72 + (i % 3) * 36;
    const bx = Math.round(Math.cos(angle) * dist);
    const by = Math.round(Math.sin(angle) * dist - 16);
    const node = makeConfettiNode(kinds[i % kinds.length], CONFETTI_COLORS[i % CONFETTI_COLORS.length]);
    node.style.left = `${clampedX}px`;
    node.style.top = `${clampedY}px`;
    host.append(node);
    const spin = (i % 2 === 0 ? 1 : -1) * (200 + i * 24);
    const anim = node.animate(
      [
        { offset: 0, opacity: 1, transform: 'translate(0px, 0px) scale(0.35) rotate(0deg)' },
        {
          offset: 0.55,
          opacity: 0.96,
          transform: `translate(${bx}px, ${by}px) scale(1.05, 0.74) rotate(${Math.round(spin * 0.7)}deg)`,
        },
        {
          offset: 1,
          opacity: 0,
          transform: `translate(${Math.round(bx * 1.15)}px, ${by + (isNarrow ? 30 : 46)}px) scale(0.6) rotate(${spin}deg)`,
        },
      ],
      { duration: 780 + (i % 3) * 90, fill: 'forwards', easing: 'cubic-bezier(0.14, 0.88, 0.28, 1)' },
    );
    anim.finished.then(() => node.remove()).catch(() => node.remove());
  }
}
