// Staged opening scroll: snappy Apple-style responsive paging + instant direction-reversal + zero mid-gap stranding
export function initStagedScroll() {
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
    if (stage === 0 && location.hash) {
      history.replaceState(null, '', location.pathname + location.search);
    }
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

