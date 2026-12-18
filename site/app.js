import { mountAllPebbles } from './pebble-avatar.js';
import { initPebbleDemo } from './pebble-demo.js';
import { detectTheme, translate } from './modules/i18n.js';
import { createReleaseManager } from './modules/releases.js';
import { initHeroPebbleParade } from './modules/hero-parade.js';
import { initStagedScroll } from './modules/staged-scroll.js';
import { initFeaturesCarousel } from './modules/carousel.js';

let currentLang = /^zh/i.test(document.documentElement.lang || '') ? 'zh' : 'en';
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
    btn.textContent =
      theme === 'dark'
        ? currentLang === 'zh'
          ? '浅色'
          : 'Light'
        : currentLang === 'zh'
          ? '深色'
          : 'Dark';
    btn.setAttribute('aria-label', theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
  }
  if (demoController) demoController.render();
}

function applyLang(lang, { persist = false } = {}) {
  currentLang = lang;
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  if (persist) {
    try { localStorage.setItem('pebble-site-lang', lang); } catch {}
  }
  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    el.textContent = t(key);
  });
  const langBtn = document.getElementById('lang-toggle');
  if (langBtn) langBtn.textContent = lang === 'zh' ? 'EN' : '中文';
  const menuBtn = document.getElementById('mobile-menu-toggle');
  if (menuBtn) {
    const isOpen = menuBtn.getAttribute('aria-expanded') === 'true';
    menuBtn.setAttribute(
      'aria-label',
      lang === 'zh' ? (isOpen ? '关闭菜单' : '打开菜单') : isOpen ? 'Close menu' : 'Menu',
    );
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
    toggleBtn.setAttribute(
      'aria-label',
      currentLang === 'zh' ? (open ? '关闭菜单' : '打开菜单') : open ? 'Close menu' : 'Menu',
    );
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

function init() {
  mountAllPebbles(document);
  initHeroPebbleParade();
  demoController = initPebbleDemo(document.getElementById('app-frame'), {
    getLang: () => currentLang,
    setLang: (l) => applyLang(l),
    getTheme: () => currentTheme,
    setTheme: (th) => applyTheme(th),
  });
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
  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    applyTheme(currentTheme === 'dark' ? 'light' : 'dark');
  });
  initMobileNav();
  initCopyButtons();
  initStagedScroll();
  initFeaturesCarousel();
  initScrollReveal();
  initNavScroll();
  applyLang(currentLang);
  releases.detectDevicePlatform().then(() => {
    releases.renderDownloadTargets();
  });
  releases.fetchLatestRelease();
}

init();
