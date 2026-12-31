(function () {
  'use strict';

  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  if (window.__pebbleAnalyticsInit) return;
  window.__pebbleAnalyticsInit = true;

  // =========================================================================
  // PostHog Cloud Free-Tier Configuration (Single-line enable via POSTHOG_KEY)
  // =========================================================================
  var POSTHOG_KEY = 'phc_waJE4HtYVmdsGxEB9VFnDvVQd4A9ijZ9TPMjd99yba9o'; // PostHog US Cloud public project key (Project: Pebble Website, ID: 854216)
  var POSTHOG_API_HOST = 'https://us.i.posthog.com';
  var POSTHOG_PROXY_HOST = ''; // Optional first-party reverse proxy (e.g. 'https://pebble.example.com/ingest') for anti-AdBlocker collection
  var POSTHOG_UI_HOST = 'https://us.posthog.com';

  var AI_REFERRER_RULES = [
    { source: 'chatgpt', hosts: ['chatgpt.com', 'chat.openai.com', 'openai.com'], utms: ['chatgpt', 'chatgpt.com', 'openai'] },
    { source: 'perplexity', hosts: ['perplexity.ai'], utms: ['perplexity', 'perplexity.ai'] },
    { source: 'gemini', hosts: ['gemini.google.com', 'aistudio.google.com', 'bard.google.com'], utms: ['gemini', 'aistudio'] },
    { source: 'claude', hosts: ['claude.ai'], utms: ['claude', 'claude.ai'] },
    { source: 'copilot', hosts: ['copilot.microsoft.com', 'edgeservices.bing.com'], utms: ['copilot', 'bing_copilot'] },
    { source: 'deepseek', hosts: ['chat.deepseek.com', 'deepseek.com'], utms: ['deepseek', 'chat.deepseek.com'] },
    { source: 'grok', hosts: ['grok.com'], utms: ['grok', 'grok.com'] },
    {
      source: 'other_ai',
      hosts: [
        'you.com',
        'phind.com',
        'kagi.com',
        'kimi.moonshot.cn',
        'kimi.ai',
        'metaso.cn',
        'doubao.com',
        'yuanbao.tencent.com',
        'poe.com',
        'mistral.ai',
      ],
      utms: ['you.com', 'phind', 'kagi', 'kimi', 'metaso', 'doubao', 'yuanbao', 'poe', 'ai'],
    },
  ];

  var GITHUB_HOSTS = ['github.com', 'gist.github.com'];

  var ORGANIC_SEARCH_HOSTS = [
    'google.com',
    'google.co.jp',
    'google.co.uk',
    'google.de',
    'google.fr',
    'google.com.hk',
    'google.com.tw',
    'google.com.sg',
    'bing.com',
    'duckduckgo.com',
    'baidu.com',
    'yahoo.com',
    'yandex.com',
    'yandex.ru',
    'search.brave.com',
    'ecosia.org',
    'sogou.com',
    'so.com',
  ];

  var SOCIAL_COMMUNITY_HOSTS = [
    'x.com',
    'twitter.com',
    't.co',
    'reddit.com',
    'old.reddit.com',
    'news.ycombinator.com',
    'producthunt.com',
    'okjike.com',
    'm.okjike.com',
    'xiaohongshu.com',
    'xhslink.com',
    'v2ex.com',
    'zhihu.com',
    'youtube.com',
    'youtu.be',
    'discord.com',
    'discord.gg',
    'linkedin.com',
    'threads.net',
    'bsky.app',
  ];

  var SOCIAL_UTM_SOURCES = [
    'x',
    'twitter',
    'reddit',
    'hn',
    'hackernews',
    'producthunt',
    'jike',
    'xiaohongshu',
    'xhs',
    'v2ex',
    'zhihu',
    'youtube',
    'discord',
    'wechat',
    'linkedin',
    'threads',
    'bluesky',
  ];

  function matchesHost(hostname, candidates) {
    if (!hostname) return false;
    var h = hostname.toLowerCase();
    for (var i = 0; i < candidates.length; i += 1) {
      var c = candidates[i];
      if (h === c || h.endsWith('.' + c)) return true;
    }
    return false;
  }

  function matchesGoogleSearchHost(hostname) {
    if (!hostname) return false;
    var h = hostname.toLowerCase();
    if (h === 'gemini.google.com' || h === 'aistudio.google.com' || h === 'bard.google.com') return false;
    return /(?:^|\.)google\.[a-z.]{2,}$/.test(h);
  }

  function parseReferrerHost(rawReferrer) {
    if (!rawReferrer) return '';
    try {
      return new URL(rawReferrer).hostname.toLowerCase();
    } catch {
      return '';
    }
  }

  function classifyTrafficChannel(rawReferrer, rawSearch) {
    var refHost = parseReferrerHost(rawReferrer);
    var currentHost = '';
    try {
      currentHost = (window.location.hostname || '').toLowerCase();
    } catch {}

    var params;
    try {
      params = new URLSearchParams(rawSearch || '');
    } catch {
      params = null;
    }

    var utmSource = params ? (params.get('utm_source') || '').trim().toLowerCase() : '';
    var utmMedium = params ? (params.get('utm_medium') || '').trim().toLowerCase() : '';
    var utmCampaign = params ? (params.get('utm_campaign') || '').trim().toLowerCase() : '';

    var externalRefHost = refHost && refHost !== currentHost ? refHost : '';

    // 1. AI Referral (checked before organic search so gemini.google.com / edgeservices.bing.com classify as AI)
    for (var i = 0; i < AI_REFERRER_RULES.length; i += 1) {
      var rule = AI_REFERRER_RULES[i];
      if (matchesHost(externalRefHost, rule.hosts) || (utmSource && rule.utms.indexOf(utmSource) !== -1)) {
        return {
          traffic_channel: 'ai_referral',
          ai_source: rule.source,
          referrer_domain: externalRefHost || 'none',
          utm_source: utmSource || undefined,
          utm_medium: utmMedium || undefined,
          utm_campaign: utmCampaign || undefined,
        };
      }
    }

    // 2. GitHub ecosystem
    if (matchesHost(externalRefHost, GITHUB_HOSTS) || utmSource === 'github') {
      return {
        traffic_channel: 'github',
        ai_source: 'none',
        referrer_domain: externalRefHost || 'none',
        utm_source: utmSource || undefined,
        utm_medium: utmMedium || undefined,
        utm_campaign: utmCampaign || undefined,
      };
    }

    // 3. Organic Search
    if (
      matchesHost(externalRefHost, ORGANIC_SEARCH_HOSTS) ||
      matchesGoogleSearchHost(externalRefHost) ||
      utmMedium === 'organic'
    ) {
      return {
        traffic_channel: 'organic_search',
        ai_source: 'none',
        referrer_domain: externalRefHost || 'none',
        utm_source: utmSource || undefined,
        utm_medium: utmMedium || undefined,
        utm_campaign: utmCampaign || undefined,
      };
    }

    // 4. Social & Developer Community
    if (
      matchesHost(externalRefHost, SOCIAL_COMMUNITY_HOSTS) ||
      (utmSource && SOCIAL_UTM_SOURCES.indexOf(utmSource) !== -1) ||
      utmMedium === 'social' ||
      utmMedium === 'community'
    ) {
      return {
        traffic_channel: 'social_community',
        ai_source: 'none',
        referrer_domain: externalRefHost || 'none',
        utm_source: utmSource || undefined,
        utm_medium: utmMedium || undefined,
        utm_campaign: utmCampaign || undefined,
      };
    }

    // 5. Direct / Other
    return {
      traffic_channel: 'direct',
      ai_source: 'none',
      referrer_domain: externalRefHost || 'none',
      utm_source: utmSource || undefined,
      utm_medium: utmMedium || undefined,
      utm_campaign: utmCampaign || undefined,
    };
  }

  function detectDeviceCategory() {
    var ua = (navigator.userAgent || '').toLowerCase();
    var w = window.innerWidth || 0;
    if (/ipad|tablet/.test(ua) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)) {
      return 'tablet';
    }
    if (/mobi|iphone|ipod|android/.test(ua) || (w > 0 && w < 768)) {
      return 'mobile';
    }
    return 'desktop';
  }

  function detectOsCategory() {
    var ua = (navigator.userAgent || '').toLowerCase();
    var plat = (navigator.platform || '').toLowerCase();
    if (/android/.test(ua)) return 'android';
    if (/iphone|ipad|ipod/.test(ua) || (plat === 'macintel' && navigator.maxTouchPoints > 1)) return 'ios';
    if (/mac os x|macintosh/.test(ua) || plat.indexOf('mac') !== -1) return 'macos';
    if (/windows|win32|win64/.test(ua) || plat.indexOf('win') !== -1) return 'windows';
    if (/linux/.test(ua) || plat.indexOf('linux') !== -1) return 'linux';
    return 'other';
  }

  function getPageLang() {
    var select = document.getElementById('lang-select');
    if (select && select.value) return select.value;
    var htmlLang = (document.documentElement.getAttribute('lang') || '').toLowerCase();
    if (htmlLang.indexOf('zh-tw') === 0 || htmlLang.indexOf('zh-hant') === 0) return 'zh-TW';
    if (htmlLang.indexOf('zh') === 0) return 'zh';
    if (htmlLang) return htmlLang.split('-')[0];
    return /\/zh(\/|$)/i.test(window.location.pathname || '') ? 'zh' : 'en';
  }

  function getPagePath() {
    try {
      return window.location.pathname || '/';
    } catch {
      return '/';
    }
  }

  function cleanProps(obj) {
    var out = {};
    var keys = Object.keys(obj);
    for (var i = 0; i < keys.length; i += 1) {
      var k = keys[i];
      if (obj[k] !== undefined && obj[k] !== null && obj[k] !== '') {
        out[k] = obj[k];
      }
    }
    return out;
  }

  var channelInfo = classifyTrafficChannel(document.referrer || '', window.location.search || '');
  var deviceCategory = detectDeviceCategory();
  var osCategory = detectOsCategory();
  var activeLang = getPageLang();
  var posthogReady = false;
  var posthogLoaded = false;
  var posthogApiHost = (POSTHOG_PROXY_HOST || '').trim() || POSTHOG_API_HOST;
  var pendingUrgentEvents = [];
  var URGENT_EVENTS = {
    download_click: true,
    github_click: true,
    ecosystem_click: true,
    language_switch: true,
  };

  function generateId() {
    try {
      if (window.crypto && typeof window.crypto.randomUUID === 'function') {
        return window.crypto.randomUUID();
      }
    } catch {}
    return 'pbl_' + Date.now().toString(36) + '_' + Math.random().toString(36).slice(2, 10);
  }

  var fallbackDistinctId = generateId();

  function flushPendingUrgentEvents() {
    if (posthogLoaded || !pendingUrgentEvents.length) return;
    var trimmedKey = typeof POSTHOG_KEY === 'string' ? POSTHOG_KEY.trim() : '';
    if (!trimmedKey) return;
    if (typeof navigator === 'undefined' || typeof navigator.sendBeacon !== 'function') return;

    var batch = [];
    for (var i = 0; i < pendingUrgentEvents.length; i += 1) {
      var item = pendingUrgentEvents[i];
      batch.push({
        event: item.event,
        distinct_id: fallbackDistinctId,
        properties: Object.assign(
          {
            $current_url: window.location ? window.location.href : '',
            $host: window.location ? window.location.hostname : '',
            $pathname: getPagePath(),
            $process_person_profile: false,
            $lib: 'web-beacon-fallback',
          },
          item.properties,
        ),
        timestamp: item.timestamp,
      });
    }
    pendingUrgentEvents.length = 0;

    try {
      var url = posthogApiHost.replace(/\/+$/, '') + '/batch/';
      var body = JSON.stringify({
        api_key: trimmedKey,
        batch: batch,
      });
      navigator.sendBeacon(url, new Blob([body], { type: 'text/plain' }));
    } catch {
      // Ignore beacon transport errors
    }
  }

  function initPostHog() {
    if (!POSTHOG_KEY || typeof POSTHOG_KEY !== 'string') return;
    var trimmedKey = POSTHOG_KEY.trim();
    if (!trimmedKey) return;

    var apiHost = posthogApiHost;
    var scriptBase = (POSTHOG_PROXY_HOST || '').trim()
      ? apiHost.replace(/\/+$/, '')
      : apiHost.replace('://us.i.posthog.com', '://us-assets.i.posthog.com').replace('://eu.i.posthog.com', '://eu-assets.i.posthog.com').replace(/\/+$/, '');

    // Minimal async PostHog queue stub (zero blocking, graceful fallback if blocked)
    var ph = window.posthog || [];
    if (!ph.__SV) {
      window.posthog = ph;
      ph._i = [];
      ph.init = function (token, config, name) {
        function bindMethod(target, method) {
          var parts = method.split('.');
          var ctx = target;
          if (parts.length === 2) {
            ctx = target[parts[0]] = target[parts[0]] || [];
            method = parts[1];
          }
          ctx[method] = function () {
            ctx.push([method].concat(Array.prototype.slice.call(arguments, 0)));
          };
        }
        var target = ph;
        if (typeof name !== 'undefined') {
          target = ph[name] = [];
        } else {
          name = 'posthog';
        }
        target.people = target.people || [];
        var methods = [
          'capture',
          'register',
          'register_once',
          'unregister',
          'opt_out_capturing',
          'has_opted_out_capturing',
          'opt_in_capturing',
          'reset',
          'startSessionRecording',
          'stopSessionRecording',
        ];
        for (var i = 0; i < methods.length; i += 1) {
          bindMethod(target, methods[i]);
        }
        ph._i.push([token, config, name]);
      };
      ph.__SV = 1;

      var script = document.createElement('script');
      script.type = 'text/javascript';
      script.async = true;
      script.defer = true;
      script.crossOrigin = 'anonymous';
      script.src = scriptBase + '/static/array.js';
      script.onerror = function () {
        // Silently degrade if blocked by network or content blocker
      };
      var firstScript = document.getElementsByTagName('script')[0];
      if (firstScript && firstScript.parentNode) {
        firstScript.parentNode.insertBefore(script, firstScript);
      } else if (document.head) {
        document.head.appendChild(script);
      }
    }

    ph.init(trimmedKey, {
      api_host: apiHost,
      ui_host: POSTHOG_UI_HOST,
      persistence: 'memory',
      person_profiles: 'never',
      autocapture: false,
      capture_pageview: false,
      capture_pageleave: true,
      disable_session_recording: false,
      session_recording: {
        maskAllInputs: true,
        maskTextSelector: '[data-ph-no-capture],[data-private]',
      },
      loaded: function () {
        posthogLoaded = true;
        pendingUrgentEvents.length = 0;
      },
    });

    ph.register(
      cleanProps({
        traffic_channel: channelInfo.traffic_channel,
        ai_source: channelInfo.ai_source,
        referrer_domain: channelInfo.referrer_domain,
        utm_source: channelInfo.utm_source,
        utm_medium: channelInfo.utm_medium,
        utm_campaign: channelInfo.utm_campaign,
        device_category: deviceCategory,
        os_category: osCategory,
      }),
    );

    posthogReady = true;
  }

  function track(eventName, props) {
    if (!eventName) return;
    var payload = cleanProps(
      Object.assign(
        {
          page_path: getPagePath(),
          page_lang: getPageLang(),
          traffic_channel: channelInfo.traffic_channel,
          ai_source: channelInfo.ai_source,
          referrer_domain: channelInfo.referrer_domain,
          utm_source: channelInfo.utm_source,
          utm_medium: channelInfo.utm_medium,
          utm_campaign: channelInfo.utm_campaign,
          device_category: deviceCategory,
          os_category: osCategory,
        },
        props || {},
      ),
    );

    var isUrgent = Boolean(URGENT_EVENTS[eventName]);
    if (isUrgent && !payload.$insert_id) {
      payload.$insert_id = generateId();
    }

    if (posthogReady && window.posthog && typeof window.posthog.capture === 'function') {
      try {
        if (isUrgent) {
          if (!posthogLoaded && pendingUrgentEvents.length < 20) {
            pendingUrgentEvents.push({
              event: eventName,
              properties: payload,
              timestamp: new Date().toISOString(),
            });
          }
          window.posthog.capture(eventName, payload, {
            send_instantly: true,
            transport: 'sendBeacon',
          });
        } else {
          window.posthog.capture(eventName, payload);
        }
      } catch {
        // Ignore runtime capture errors
      }
    }
  }

  function handleDeclarativeClick(el) {
    var ev = el.getAttribute('data-track-event');
    if (!ev) return;

    var href = el.tagName === 'A' ? el.getAttribute('href') || '' : '';

    if (ev === 'download_click') {
      track('download_click', {
        platform: el.getAttribute('data-track-platform') || 'unknown',
        placement: el.getAttribute('data-track-placement') || 'unknown',
        href: href,
      });
      return;
    }

    if (ev === 'github_click') {
      track('github_click', {
        target: el.getAttribute('data-track-target') || 'repo',
        placement: el.getAttribute('data-track-placement') || 'unknown',
        href: href,
      });
      return;
    }

    if (ev === 'ecosystem_click') {
      track('ecosystem_click', {
        target: el.getAttribute('data-track-target') || 'unknown',
        placement: el.getAttribute('data-track-placement') || 'unknown',
        href: href,
      });
      return;
    }

    if (ev === 'product_interact') {
      track('product_interact', {
        interaction: el.getAttribute('data-track-interaction') || 'unknown',
        item: el.getAttribute('data-track-item') || '',
      });
      return;
    }

    if (ev === 'language_switch') {
      track('language_switch', {
        from_lang: el.getAttribute('data-track-from') || getPageLang(),
        to_lang: el.getAttribute('data-track-to') || '',
      });
      return;
    }

    track(ev, { href: href });
  }

  var lastDemoTrackTs = 0;

  function bindEventDelegation() {
    document.addEventListener(
      'click',
      function (event) {
        var target = event.target;
        if (!(target instanceof Element)) return;

        // 1. Declarative data-track-event delegation
        var tracked = target.closest('[data-track-event]');
        if (tracked) {
          // FAQ <details> expansion is tracked exclusively via the capture-phase 'toggle' listener
          if (tracked.tagName === 'DETAILS' && tracked.getAttribute('data-track-interaction') === 'faq_expand') {
            return;
          }
          handleDeclarativeClick(tracked);
          return;
        }

        // 2. Fallback: CLI copy button
        var copyBtn = target.closest('[data-copy-target]');
        if (copyBtn) {
          track('product_interact', {
            interaction: 'copy_cli',
            item: copyBtn.getAttribute('data-copy-target') || 'cli',
          });
          return;
        }

        // 3. Fallback: Showcase device tabs
        var showcaseTab = target.closest('[data-showcase-tab]');
        if (showcaseTab) {
          track('product_interact', {
            interaction: 'showcase_tab',
            item: showcaseTab.getAttribute('data-showcase-tab') || 'unknown',
          });
          return;
        }

        // 4. Fallback: Interactive demo workspace clicks (throttled)
        var appFrame = target.closest('#app-frame');
        if (appFrame) {
          var now = Date.now();
          if (now - lastDemoTrackTs > 1500) {
            lastDemoTrackTs = now;
            var ctrl = target.closest('button, a, [role="tab"], [data-bot], [data-view]');
            var item =
              (ctrl &&
                (ctrl.getAttribute('data-view') ||
                  ctrl.getAttribute('data-bot') ||
                  ctrl.getAttribute('aria-label') ||
                  (ctrl.textContent || '').trim().slice(0, 40))) ||
              'workspace';
            track('product_interact', {
              interaction: 'demo_interact',
              item: item,
            });
          }
        }
      },
      { passive: true },
    );

    // FAQ <details> expansion (toggle does not bubble, use capture phase)
    document.addEventListener(
      'toggle',
      function (event) {
        var el = event.target;
        if (!(el instanceof Element) || el.tagName !== 'DETAILS' || !el.open) return;
        if (!el.classList.contains('faq-item') && !el.closest('#faq, .faq-list')) return;
        var summary = el.querySelector('summary');
        var item =
          el.getAttribute('data-track-item') ||
          (summary && (summary.getAttribute('data-i18n') || (summary.textContent || '').trim().slice(0, 60))) ||
          'faq';
        track('product_interact', {
          interaction: 'faq_expand',
          item: item,
        });
      },
      true,
    );

    // Language selector dropdown
    document.addEventListener('change', function (event) {
      var el = event.target;
      if (!(el instanceof Element) || el.id !== 'lang-select') return;
      var nextLang = el.value || 'en';
      if (nextLang && nextLang !== activeLang) {
        track('language_switch', {
          from_lang: activeLang,
          to_lang: nextLang,
        });
        activeLang = nextLang;
      }
    });

    // Middle-click on tracked links (click event does not fire for auxiliary button)
    document.addEventListener(
      'auxclick',
      function (event) {
        if (event.button !== 1) return;
        var target = event.target;
        if (!(target instanceof Element)) return;
        var tracked = target.closest('a[data-track-event]');
        if (tracked) {
          handleDeclarativeClick(tracked);
        }
      },
      { passive: true },
    );

    // Flush early outbound/conversion clicks if the page unloads before PostHog array.js finishes loading
    window.addEventListener('pagehide', flushPendingUrgentEvents);
  }

  function start() {
    initPostHog();
    bindEventDelegation();
    track('$pageview');
  }

  // Expose lightweight public API for inspection and manual tracking
  window.pebbleAnalytics = {
    config: {
      apiHost: (POSTHOG_PROXY_HOST || '').trim() || POSTHOG_API_HOST,
      proxyEnabled: Boolean((POSTHOG_PROXY_HOST || '').trim()),
      enabled: Boolean((POSTHOG_KEY || '').trim()),
    },
    channel: channelInfo,
    classifyTrafficChannel: classifyTrafficChannel,
    track: track,
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', start, { once: true });
  } else {
    start();
  }
})();
