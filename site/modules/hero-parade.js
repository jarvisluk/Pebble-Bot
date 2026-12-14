// Hero BOT parade: pure black-screen tight playful huddle -> BOTs hop out to surrounding spots FIRST -> background text fades in cleanly with zero overlap
export function initHeroPebbleParade() {
  const root = document.documentElement;
  const constellation = document.querySelector('.pebble-constellation');
  const clearIntro = () => {
    delete root.dataset.intro;
  };

  // Always bind click-to-pop confetti on hero & lower-section BOTs (even when intro parade is skipped via URL hash)
  bindBotClickConfetti();

  if (!constellation) {
    clearIntro();
    return;
  }

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  const navType = performance.getEntriesByType?.('navigation')?.[0]?.type;
  const isReloadAtTop = navType === 'reload' && window.scrollY < 160;
  if (isReloadAtTop && location.hash) {
    history.replaceState(null, '', location.pathname + location.search);
    window.scrollTo(0, 0);
  }
  const hasDeepHash = Boolean(location.hash && location.hash !== '#top') && !isReloadAtTop;
  const skip = reduced || window.innerWidth <= 900 || typeof Element.prototype.animate !== 'function' || hasDeepHash;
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

  Promise.all(animations).then(() => {
    clearTimeout(revealTimer);
    clearTimeout(burstTimer);
    items.forEach((el) => { el.style.zIndex = ''; });
    constellation.classList.remove('is-parading');
    clearIntro();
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

