import { mountAllPebbles } from './pebble-avatar.js';
import { initPebbleDemo } from './pebble-demo.js';
import {
  SITE_LANG_BCP47,
  SITE_LANG_LABELS,
  detectLang,
  detectTheme,
  normalizeSiteLang,
  translate,
} from './modules/i18n.js';
import { createReleaseManager } from './modules/releases.js';
import { initHeroPebbleParade } from './modules/hero-parade.js';
import { initStagedScroll } from './modules/staged-scroll.js';
import { initFeaturesCarousel } from './modules/carousel.js';

let currentLang = detectLang();
let currentTheme = detectTheme();
let demoController = null;

function t(key) {
  return translate(currentLang, key);
}

const releases = createReleaseManager({ getLang: () => currentLang, t });

function applyTheme(theme) {
  currentTheme = theme;
  document.documentElement.setAttribute('data-theme', theme);
  try { localStorage.setItem('pebble-site-theme', theme); } catch {}
  const btn = document.getElementById('theme-toggle');
  if (btn) {
    btn.textContent = theme === 'dark' ? t('theme.light') : t('theme.dark');
    btn.setAttribute('aria-label', theme === 'dark' ? t('theme.light') : t('theme.dark'));
  }
  if (demoController) demoController.render();
  window.dispatchEvent(new CustomEvent('pebble-theme-change', { detail: { theme } }));
}

function applyLang(lang, { persist = false } = {}) {
  const next = normalizeSiteLang(lang) || 'en';
  currentLang = next;
  document.documentElement.lang = SITE_LANG_BCP47[next] || 'en';
  if (persist) {
    try { localStorage.setItem('pebble-site-lang', next); } catch {}
  }
  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    el.textContent = t(key);
  });
  const langSelect = document.getElementById('lang-select');
  if (langSelect && langSelect.value !== next) {
    langSelect.value = next;
  }
  const langBtn = document.getElementById('lang-toggle');
  if (langBtn) langBtn.textContent = next === 'zh' ? 'EN' : (SITE_LANG_LABELS[next] || '中文');
  const menuBtn = document.getElementById('mobile-menu-toggle');
  if (menuBtn) {
    const isOpen = menuBtn.getAttribute('aria-expanded') === 'true';
    menuBtn.setAttribute('aria-label', isOpen ? t('menu.close') : t('menu.open'));
  }
  applyTheme(currentTheme);
  releases.renderDownloadTargets();
}

function initMobileNav() {
  const toggleBtn = document.getElementById('mobile-menu-toggle');
  const drawer = document.getElementById('mobile-nav-drawer');
  if (!toggleBtn || !drawer) return;

  const openIcon = toggleBtn.querySelector('.mobile-menu-icon-open');
  const closeIcon = toggleBtn.querySelector('.mobile-menu-icon-close');

  const setOpen = (open, { restoreFocus = false } = {}) => {
    drawer.classList.toggle('is-open', open);
    drawer.hidden = !open;
    toggleBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    toggleBtn.setAttribute('aria-label', open ? t('menu.close') : t('menu.open'));
    if (openIcon) openIcon.style.display = open ? 'none' : '';
    if (closeIcon) closeIcon.style.display = open ? '' : 'none';
    if (!open && restoreFocus) {
      toggleBtn.focus();
    }
  };

  toggleBtn.addEventListener('click', (e) => {
    e.stopPropagation();
    const isOpen = drawer.classList.contains('is-open') && !drawer.hidden;
    setOpen(!isOpen);
  });

  drawer.querySelectorAll('a').forEach((link) => {
    link.addEventListener('click', () => {
      if (drawer.classList.contains('is-open')) {
        setOpen(false);
      }
    });
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && drawer.classList.contains('is-open')) {
      setOpen(false, { restoreFocus: true });
    }
  });

  document.addEventListener('click', (e) => {
    if (!drawer.classList.contains('is-open')) return;
    const target = e.target;
    if (target instanceof Node && !drawer.contains(target) && !toggleBtn.contains(target)) {
      setOpen(false);
    }
  });

  window.addEventListener(
    'resize',
    () => {
      if (window.innerWidth > 768 && drawer.classList.contains('is-open')) {
        setOpen(false);
      }
    },
    { passive: true },
  );
}

function initScrollReveal() {
  const targets = document.querySelectorAll(
    '.section-head-row, .section-head, .carousel-viewport, .topo-box, .platform-card, .sec-grid .card, .code-card',
  );
  if (!targets.length) return;
  const reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  targets.forEach((el) => {
    el.classList.add('reveal');
    const siblingIndex = Array.from(el.parentElement?.children || []).indexOf(el);
    const delay = Math.min(Math.max(siblingIndex, 0), 5) * 65;
    el.style.setProperty('--reveal-delay', `${delay}ms`);
    if (reduced) el.classList.add('is-visible');
  });
  if (reduced || typeof IntersectionObserver === 'undefined') {
    targets.forEach((el) => el.classList.add('is-visible'));
    return;
  }
  const io = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (entry.isIntersecting) {
          entry.target.classList.add('is-visible');
          io.unobserve(entry.target);
        }
      }
    },
    { threshold: 0.12, rootMargin: '0px 0px -32px 0px' },
  );
  targets.forEach((el) => io.observe(el));
}

function initNavScroll() {
  const nav = document.querySelector('.nav-wrap');
  if (!nav) return;
  const sync = () => nav.classList.toggle('is-scrolled', window.scrollY > 12);
  window.addEventListener('scroll', sync, { passive: true });
  sync();
}

function initCopyButtons() {
  document.querySelectorAll('[data-copy-target]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const targetId = btn.getAttribute('data-copy-target');
      const target = document.getElementById(targetId);
      if (!target) return;
      const text = target.textContent.trim();
      try {
        await navigator.clipboard.writeText(text);
        btn.textContent = t('hero.copied');
        setTimeout(() => {
          btn.textContent = t('hero.copy');
        }, 1600);
      } catch {
        // Fallback ignored if clipboard unavailable
      }
    });
  });
}

function initShowcaseGallery() {
  const gallery = document.getElementById('showcase-gallery');
  if (!gallery) return;

  const tabs = Array.from(gallery.querySelectorAll('[data-showcase-tab]'));
  const panels = Array.from(gallery.querySelectorAll('[data-showcase-panel]'));
  const lightbox = document.getElementById('showcase-lightbox');
  const lbImg = document.getElementById('showcase-lb-img');
  const lbCaption = document.getElementById('showcase-lb-caption');
  const lbPrev = document.getElementById('showcase-lb-prev');
  const lbNext = document.getElementById('showcase-lb-next');
  const lbClose = document.getElementById('showcase-lb-close');

  let activeTab = 'combo';
  let activeItems = [];
  let activeIdx = 0;

  function currentThemeKey() {
    return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light';
  }

  function resolveCardSrc(card) {
    const theme = currentThemeKey();
    return card.getAttribute(theme === 'dark' ? 'data-dark-src' : 'data-light-src') || '';
  }

  function setTab(key) {
    activeTab = key;
    tabs.forEach((tabEl) => {
      const on = tabEl.getAttribute('data-showcase-tab') === key;
      tabEl.classList.toggle('is-active', on);
      tabEl.setAttribute('aria-selected', String(on));
    });
    panels.forEach((panelEl) => {
      const on = panelEl.getAttribute('data-showcase-panel') === key;
      panelEl.hidden = !on;
      panelEl.classList.toggle('is-active', on);
    });
  }

  tabs.forEach((tabEl) => {
    tabEl.addEventListener('click', () => {
      const key = tabEl.getAttribute('data-showcase-tab');
      if (key) setTab(key);
    });
  });

  function renderLightbox() {
    if (!lightbox || !lbImg || !activeItems.length) return;
    const card = activeItems[activeIdx];
    const src = resolveCardSrc(card);
    const title = card.getAttribute('data-caption') || '';
    lbImg.src = src;
    lbImg.alt = title;
    if (lbCaption) {
      lbCaption.textContent = `[${activeIdx + 1} / ${activeItems.length}] ${title}`;
    }
  }

  function openLightbox(panelEl, idx) {
    if (!lightbox) return;
    activeItems = Array.from(panelEl.querySelectorAll('.showcase-card'));
    if (!activeItems.length) return;
    activeIdx = Math.max(0, Math.min(idx, activeItems.length - 1));
    renderLightbox();
    lightbox.hidden = false;
    document.body.style.overflow = 'hidden';
  }

  function closeLightbox() {
    if (!lightbox || lightbox.hidden) return;
    lightbox.hidden = true;
    document.body.style.overflow = '';
  }

  function stepLightbox(delta) {
    if (!activeItems.length) return;
    activeIdx = (activeIdx + delta + activeItems.length) % activeItems.length;
    renderLightbox();
  }

  panels.forEach((panel) => {
    const cards = Array.from(panel.querySelectorAll('.showcase-card'));
    cards.forEach((card, idx) => {
      card.addEventListener('click', () => openLightbox(panel, idx));
      card.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          openLightbox(panel, idx);
        }
      });
    });
  });

  lbPrev?.addEventListener('click', (e) => {
    e.stopPropagation();
    stepLightbox(-1);
  });
  lbNext?.addEventListener('click', (e) => {
    e.stopPropagation();
    stepLightbox(1);
  });
  lbClose?.addEventListener('click', closeLightbox);
  lightbox?.addEventListener('click', (e) => {
    if (e.target === lightbox) closeLightbox();
  });

  document.addEventListener('keydown', (e) => {
    if (!lightbox || lightbox.hidden) return;
    if (e.key === 'Escape') closeLightbox();
    if (e.key === 'ArrowLeft') stepLightbox(-1);
    if (e.key === 'ArrowRight') stepLightbox(1);
  });

  window.addEventListener('pebble-theme-change', () => {
    if (lightbox && !lightbox.hidden) renderLightbox();
  });

  setTab(activeTab);
}

function init() {
  mountAllPebbles(document);
  initHeroPebbleParade();
  demoController = initPebbleDemo(document.getElementById('app-frame'), {
    getLang: () => (currentLang === 'zh' || currentLang === 'zh-TW' ? 'zh' : 'en'),
    setLang: (l) => applyLang(l, { persist: true }),
    getTheme: () => currentTheme,
    setTheme: (th) => applyTheme(th),
  });
  const langSelect = document.getElementById('lang-select');
  if (langSelect) {
    langSelect.value = currentLang;
    langSelect.addEventListener('change', (e) => {
      const nextLang = normalizeSiteLang(e.target.value) || 'en';
      applyLang(nextLang, { persist: true });
    });
  }
  const langToggle = document.getElementById('lang-toggle');
  if (langToggle) {
    langToggle.addEventListener('click', () => {
      const nextLang = currentLang === 'zh' ? 'en' : 'zh';
      if (langToggle.tagName === 'A') {
        try { localStorage.setItem('pebble-site-lang', nextLang); } catch {}
        return;
      }
      applyLang(nextLang, { persist: true });
    });
  }
  document.querySelectorAll('[data-lang-switch]').forEach((el) => {
    el.addEventListener('click', () => {
      const nextLang = normalizeSiteLang(el.getAttribute('data-lang-switch'));
      if (nextLang) {
        try { localStorage.setItem('pebble-site-lang', nextLang); } catch {}
      }
    });
  });
  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    applyTheme(currentTheme === 'dark' ? 'light' : 'dark');
  });
  initMobileNav();
  initCopyButtons();
  initStagedScroll();
  initFeaturesCarousel();
  initShowcaseGallery();
  initScrollReveal();
  initNavScroll();
  applyLang(currentLang);
  releases.detectDevicePlatform().then(() => {
    releases.renderDownloadTargets();
  });
  releases.fetchLatestRelease();
}

init();
