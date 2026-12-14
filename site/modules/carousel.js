export function initFeaturesCarousel() {
  const viewport = document.querySelector('#features .carousel-viewport');
  const trackEls = [
    document.getElementById('features-carousel'),
    document.getElementById('features-carousel-2'),
  ].filter(Boolean);
  const prevBtn = document.getElementById('feat-prev');
  const nextBtn = document.getElementById('feat-next');
  const dotsWrap = document.getElementById('feat-dots');
  if (!trackEls.length) return;

  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Configure each row: Row 1 glides left (+38px/s), Row 2 glides right (-34px/s)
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

  function measureRow(row) {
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

  let hovered = false;
  let pointerDown = false;
  let focused = false;
  let resumeAt = 0;
  let lastFrameAt = performance.now();

  function syncDots() {
    if (primaryRow.loopWidth <= 0 || !dots.length) return;
    const normLeft = normalizeRow(primaryRow, primaryRow.el.scrollLeft) + primaryRow.origCards[0].offsetLeft;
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
    measureRow(row);
    const startX = row.el.scrollLeft;
    const dist = targetX - startX;
    if (reduced || Math.abs(dist) < 2) {
      row.floatScroll = normalizeRow(row, targetX);
      row.el.scrollLeft = row.floatScroll;
      if (row === primaryRow) syncDots();
      return;
    }
    const startTime = performance.now();
    resumeAt = Math.max(resumeAt, startTime + duration + 1400);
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

  const hoverHost = viewport || primaryRow.el;
  hoverHost.addEventListener('mouseenter', () => { hovered = true; });
  hoverHost.addEventListener('mouseleave', () => {
    hovered = false;
    rows.forEach((row) => { row.floatScroll = row.el.scrollLeft; });
    lastFrameAt = performance.now();
  });

  rows.forEach((row) => {
    row.el.addEventListener('pointerdown', () => { pointerDown = true; });
    row.el.addEventListener('focusin', () => { focused = true; });
    row.el.addEventListener('focusout', () => {
      focused = false;
      row.floatScroll = row.el.scrollLeft;
      lastFrameAt = performance.now();
    });
    row.el.addEventListener(
      'wheel',
      (e) => {
        if (Math.abs(e.deltaX) > 2) {
          resumeAt = performance.now() + 1400;
          row.floatScroll = row.el.scrollLeft;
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
          if (!row.manualAnimRaf && (hovered || pointerDown || focused || performance.now() < resumeAt)) {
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
  });

  window.addEventListener('pointerup', () => {
    if (!pointerDown) return;
    pointerDown = false;
    rows.forEach((row) => { row.floatScroll = row.el.scrollLeft; });
    resumeAt = performance.now() + 900;
  });

  window.addEventListener(
    'resize',
    () => {
      rows.forEach((row) => {
        measureRow(row);
        row.floatScroll = normalizeRow(row, row.el.scrollLeft);
      });
      syncDots();
    },
    { passive: true },
  );

  function autoTick(now) {
    const dt = Math.min(0.05, Math.max(0, (now - lastFrameAt) / 1000));
    lastFrameAt = now;
    if (!reduced && !hovered && !pointerDown && !focused && now >= resumeAt) {
      rows.forEach((row) => {
        if (row.loopWidth > 0 && !row.manualAnimRaf) {
          row.floatScroll = normalizeRow(row, row.floatScroll + row.speed * dt);
          row.el.scrollLeft = row.floatScroll;
        }
      });
    }
    requestAnimationFrame(autoTick);
  }

  requestAnimationFrame(() => {
    rows.forEach((row, idx) => {
      measureRow(row);
      // Stagger row 2 halfway into its loop so opposite-direction scrolling starts smoothly
      if (idx === 1 && row.loopWidth > 0) {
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

