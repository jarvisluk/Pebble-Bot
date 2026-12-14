import { mountAllPebbles } from './pebble-avatar.js';
import { initPebbleDemo } from './pebble-demo.js';
import { detectLang, detectTheme, translate } from './modules/i18n.js';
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
  localStorage.setItem('pebble-site-theme', theme);
  const btn = document.getElementById('theme-toggle');
  if (btn) {
    btn.textContent = theme === 'dark' ? (currentLang === 'zh' ? '浅色' : 'Light') : (currentLang === 'zh' ? '深色' : 'Dark');
    btn.setAttribute('aria-label', theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
  }
  if (demoController) demoController.render();
}

function applyLang(lang) {
  currentLang = lang;
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  localStorage.setItem('pebble-site-lang', lang);

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    el.textContent = t(key);
  });

  const langBtn = document.getElementById('lang-toggle');
  if (langBtn) langBtn.textContent = lang === 'zh' ? 'EN' : '中文';

  applyTheme(currentTheme);
  releases.renderDownloadTargets();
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


async function init() {
  mountAllPebbles(document);
  initHeroPebbleParade();
  await releases.detectDevicePlatform();

  demoController = initPebbleDemo(document.getElementById('app-frame'), {
    getLang: () => currentLang,
    setLang: (l) => applyLang(l),
    getTheme: () => currentTheme,
    setTheme: (th) => applyTheme(th),
  });

  document.getElementById('lang-toggle')?.addEventListener('click', () => {
    applyLang(currentLang === 'zh' ? 'en' : 'zh');
  });

  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    applyTheme(currentTheme === 'dark' ? 'light' : 'dark');
  });

  initCopyButtons();
  initStagedScroll();
  initFeaturesCarousel();
  initScrollReveal();
  initNavScroll();
  applyLang(currentLang);
  releases.fetchLatestRelease();
}

init();
