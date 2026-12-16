export function initFeaturesCarousel() {
  const trackEls = [
    document.getElementById('features-carousel'),
    document.getElementById('features-carousel-2'),
  ].filter(Boolean);
  const prevBtn = document.getElementById('feat-prev');
  const nextBtn = document.getElementById('feat-next');
  const dotsWrap = document.getElementById('feat-dots');
  if (!trackEls.length) return;

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  const coarseQuery = window.matchMedia ? window.matchMedia('(pointer: coarse)') : null;
  const isNativeTouchMode = () => window.innerWidth <= 768 || Boolean(coarseQuery && coarseQuery.matches);

  const rows = trackEls.map((el, rowIdx) => {
    const origCards = Array.from(el.querySelectorAll('.carousel-card'));
    const clones = origCards.map((card) => {
      const clone = card.cloneNode(true);
      clone.setAttribute('aria-hidden', 'true');
      clone.dataset.clone = 'true';
      return clone;
    });
    clones.forEach((c) => el.append(c));
    return {
      el,
      origCards,
      clones,
      speed: rowIdx === 0 ? 38 : -34,
      loopWidth: 0,
      floatScroll: 0,
      manualAnimRaf: 0,
    };
  });

  const primaryRow = rows[0];
  if (!primaryRow.origCards.length) return;

  function syncCloneVisibility() {
    const nativeTouch = isNativeTouchMode();
    rows.forEach((row) => {
      row.clones.forEach((clone) => {
        clone.hidden = nativeTouch;
        clone.style.display = nativeTouch ? 'none' : '';
      });
    });
  }

  function measureRow(row) {
    if (isNativeTouchMode()) {
      row.loopWidth = 0;
      return;
    }
    if (row.clones[0] && row.origCards[0]) {
      row.loopWidth = row.clones[0].offsetLeft - row.origCards[0].offsetLeft;
    }
  }

  function normalizeRow(row, x) {
    if (row.loopWidth <= 0) return x;
    let v = x % row.loopWidth;
    if (v < 0) v += row.loopWidth;
    return v;
  }

  const dots = [];
  if (dotsWrap) {
    dotsWrap.innerHTML = '';
    primaryRow.origCards.forEach((_, idx) => {
      const dot = document.createElement('button');
      dot.type = 'button';
      dot.className = `carousel-dot${idx === 0 ? ' active' : ''}`;
      dot.setAttribute('aria-label', `Column ${idx + 1}`);
      dot.addEventListener('click', () => {
        rows.forEach((row) => {
          const card = row.origCards[idx % row.origCards.length];
          if (!card) return;
          const targetX = card.offsetLeft - row.origCards[0].offsetLeft;
          glideRowTo(row, targetX);
        });
      });
      dotsWrap.append(dot);
      dots.push(dot);
    });
  }

  const SCROLL_COOLDOWN_MS = 2200;
  const RESUME_RAMP_MS = 650;
  let pointerDown = false;
  let resumeAt = 0;
  let lastFrameAt = performance.now();

  function pauseForCooldown(ms = SCROLL_COOLDOWN_MS) {
    resumeAt = Math.max(resumeAt, performance.now() + ms);
  }

  function syncDots() {
    if (!dots.length || !primaryRow.origCards.length) return;
    const el = primaryRow.el;
    const baseOffset = primaryRow.origCards[0].offsetLeft;
    const nativeTouch = isNativeTouchMode();

    if (nativeTouch && el.scrollWidth > el.clientWidth + 4 && el.scrollLeft + el.clientWidth >= el.scrollWidth - 4) {
      const lastIdx = primaryRow.origCards.length - 1;
      dots.forEach((dot, idx) => dot.classList.toggle('active', idx === lastIdx));
      return;
    }

    const normLeft =
      !nativeTouch && primaryRow.loopWidth > 0
        ? normalizeRow(primaryRow, el.scrollLeft) + baseOffset
        : el.scrollLeft + baseOffset;

    let activeIdx = 0;
    let bestDist = Infinity;
    primaryRow.origCards.forEach((card, idx) => {
      const dist = Math.abs(card.offsetLeft - normLeft);
      if (dist < bestDist) {
        bestDist = dist;
        activeIdx = idx;
      }
    });
    dots.forEach((dot, idx) => dot.classList.toggle('active', idx === activeIdx));
  }

  function glideRowTo(row, targetX, duration = 420) {
    if (row.manualAnimRaf) cancelAnimationFrame(row.manualAnimRaf);
    row.manualAnimRaf = 0;
    measureRow(row);

    if (isNativeTouchMode()) {
      const maxScroll = Math.max(0, row.el.scrollWidth - row.el.clientWidth);
      const clamped = Math.max(0, Math.min(maxScroll, targetX));
      row.el.scrollTo({ left: clamped, behavior: reduced ? 'auto' : 'smooth' });
      row.floatScroll = clamped;
      if (row === primaryRow) syncDots();
      return;
    }

    const startX = row.el.scrollLeft;
    const dist = targetX - startX;
    if (reduced || Math.abs(dist) < 2) {
      row.floatScroll = normalizeRow(row, targetX);
      row.el.scrollLeft = row.floatScroll;
      if (row === primaryRow) syncDots();
      pauseForCooldown();
      return;
    }
    const startTime = performance.now();
    pauseForCooldown(duration + SCROLL_COOLDOWN_MS);
    const ease = (p) => 1 - Math.pow(1 - p, 3);
    const tick = (now) => {
      const p = Math.min(1, (now - startTime) / duration);
      const cur = startX + dist * ease(p);
      row.floatScroll = normalizeRow(row, cur);
      row.el.scrollLeft = row.floatScroll;
      if (row === primaryRow) syncDots();
      if (p < 1) {
        row.manualAnimRaf = requestAnimationFrame(tick);
      } else {
        row.manualAnimRaf = 0;
      }
    };
    row.manualAnimRaf = requestAnimationFrame(tick);
  }

  function scrollByCard(dir) {
    rows.forEach((row) => {
      measureRow(row);
      const step = Math.round((row.origCards[0]?.getBoundingClientRect().width || 340) + 14);
      if (isNativeTouchMode()) {
        glideRowTo(row, row.el.scrollLeft + dir * step);
        return;
      }
      let target = row.el.scrollLeft + dir * step;
      if (row.loopWidth > 0 && target < 0) {
        row.el.scrollLeft += row.loopWidth;
        row.floatScroll = row.el.scrollLeft;
        target = row.el.scrollLeft + dir * step;
      }
      glideRowTo(row, target);
    });
  }

  prevBtn?.addEventListener('click', () => scrollByCard(-1));
  nextBtn?.addEventListener('click', () => scrollByCard(1));

  rows.forEach((row) => {
    let touchStartX = 0;
    let touchStartY = 0;
    row.el.addEventListener(
      'touchstart',
      (e) => {
        const t = e.touches[0];
        if (!t) return;
        touchStartX = t.clientX;
        touchStartY = t.clientY;
        if (!isNativeTouchMode()) {
          pauseForCooldown();
        }
      },
      { passive: true },
    );
    row.el.addEventListener(
      'touchmove',
      (e) => {
        if (isNativeTouchMode()) return;
        const t = e.touches[0];
        if (!t) return;
        const dx = Math.abs(t.clientX - touchStartX);
        const dy = Math.abs(t.clientY - touchStartY);
        if (dx > 8 && dx > dy * 1.3) {
          pointerDown = true;
          pauseForCooldown();
        }
      },
      { passive: true },
    );
    row.el.addEventListener(
      'wheel',
      (e) => {
        if (isNativeTouchMode()) return;
        const ax = Math.abs(e.deltaX);
        const ay = Math.abs(e.deltaY);
        const isHorizontal = (ax > 6 && ax > ay * 1.4) || (e.shiftKey && ay > 4);
        if (isHorizontal) {
          pauseForCooldown();
          rows.forEach((r) => {
            r.floatScroll = r.el.scrollLeft;
          });
        }
      },
      { passive: true },
    );
    row.el.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        scrollByCard(1);
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        scrollByCard(-1);
      }
    });

    let syncRaf = 0;
    row.el.addEventListener(
      'scroll',
      () => {
        if (syncRaf) return;
        syncRaf = requestAnimationFrame(() => {
          syncRaf = 0;
          if (isNativeTouchMode()) {
            row.floatScroll = row.el.scrollLeft;
            if (row === primaryRow) syncDots();
            return;
          }
          if (!row.manualAnimRaf && (pointerDown || performance.now() < resumeAt)) {
            row.floatScroll = normalizeRow(row, row.el.scrollLeft);
            if (row.loopWidth > 0 && (row.el.scrollLeft >= row.loopWidth || row.el.scrollLeft < 0)) {
              row.el.scrollLeft = row.floatScroll;
            }
          }
          if (row === primaryRow) syncDots();
        });
      },
      { passive: true },
    );
    if (row === primaryRow) {
      row.el.addEventListener('scrollend', syncDots, { passive: true });
    }
  });

  const endDrag = () => {
    if (!pointerDown) return;
    pointerDown = false;
    rows.forEach((row) => {
      row.floatScroll = row.el.scrollLeft;
    });
    pauseForCooldown();
  };
  window.addEventListener('touchend', endDrag, { passive: true });
  window.addEventListener('touchcancel', endDrag, { passive: true });

  window.addEventListener(
    'resize',
    () => {
      syncCloneVisibility();
      rows.forEach((row) => {
        measureRow(row);
        row.floatScroll = isNativeTouchMode() ? row.el.scrollLeft : normalizeRow(row, row.el.scrollLeft);
      });
      syncDots();
    },
    { passive: true },
  );

  function autoTick(now) {
    const dt = Math.min(0.05, Math.max(0, (now - lastFrameAt) / 1000));
    lastFrameAt = now;
    if (!reduced && !isNativeTouchMode() && !pointerDown && now >= resumeAt) {
      const ramp = Math.min(1, (now - resumeAt) / RESUME_RAMP_MS);
      const speedFactor = ramp * ramp * (3 - 2 * ramp);
      rows.forEach((row) => {
        if (row.loopWidth > 0 && !row.manualAnimRaf) {
          row.floatScroll = normalizeRow(row, row.floatScroll + row.speed * speedFactor * dt);
          row.el.scrollLeft = row.floatScroll;
        }
      });
    }
    requestAnimationFrame(autoTick);
  }

  requestAnimationFrame(() => {
    syncCloneVisibility();
    const nativeTouch = isNativeTouchMode();
    rows.forEach((row, idx) => {
      measureRow(row);
      if (!nativeTouch && idx === 1 && row.loopWidth > 0) {
        row.floatScroll = Math.round(row.loopWidth * 0.45);
        row.el.scrollLeft = row.floatScroll;
      } else {
        row.floatScroll = row.el.scrollLeft;
      }
    });
    syncDots();
    lastFrameAt = performance.now();
    requestAnimationFrame(autoTick);
  });
}
