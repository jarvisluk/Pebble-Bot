import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { defineConfig, type Plugin, type PluginOption } from 'vite';
import react from '@vitejs/plugin-react';
import { I18N_NAMESPACES, classifyI18nKey, type I18nNamespace } from './src/lib/i18nNamespaces';

const WEB_ROOT = dirname(fileURLToPath(import.meta.url));
const REACT_COMPILER_CACHE_DIR = join(WEB_ROOT, 'node_modules/.cache/pebble-react-compiler');

function readPkgVersion(pkgJsonPath: string, fallback = '0.0.0'): string {
  try {
    const pkg = JSON.parse(readFileSync(pkgJsonPath, 'utf8')) as { version?: string };
    return typeof pkg.version === 'string' && pkg.version.trim() ? pkg.version.trim() : fallback;
  } catch {
    return fallback;
  }
}

function resolveAppVersion(): string {
  return readPkgVersion(join(WEB_ROOT, 'package.json'), '0.1.0');
}

function withPersistentReactBabelCache(pluginOptions: PluginOption[]): PluginOption[] {
  if (process.env.PEBBLE_WEB_DISABLE_TRANSFORM_CACHE === '1') {
    return pluginOptions;
  }

  const pluginReactVer = readPkgVersion(join(WEB_ROOT, 'node_modules/@vitejs/plugin-react/package.json'));
  const reactCompilerVer = readPkgVersion(join(WEB_ROOT, 'node_modules/babel-plugin-react-compiler/package.json'));
  const baseSalt = `pebble-react-babel-v1|plugin-react=${pluginReactVer}|react-compiler=${reactCompilerVer}`;

  let isBuild = false;
  let sourcemapEnabled = false;
  let rootDir = WEB_ROOT;
  let cacheDirReady = false;

  const ensureCacheDir = () => {
    if (cacheDirReady) return;
    mkdirSync(REACT_COMPILER_CACHE_DIR, { recursive: true });
    cacheDirReady = true;
  };

  return pluginOptions.map((item) => {
    if (!item || typeof item !== 'object' || Array.isArray(item) || !('name' in item)) {
      return item;
    }
    const plugin = item as Plugin;
    if (plugin.name !== 'vite:react-babel' || !plugin.transform) {
      return plugin;
    }

    const origConfigResolved = plugin.configResolved;
    plugin.configResolved = function wrappedConfigResolved(config) {
      isBuild = config.command === 'build';
      sourcemapEnabled = Boolean(config.build.sourcemap);
      rootDir = config.root;
      if (typeof origConfigResolved === 'function') {
        return origConfigResolved.call(this, config);
      }
      if (origConfigResolved && typeof origConfigResolved === 'object' && 'handler' in origConfigResolved) {
        return origConfigResolved.handler.call(this, config);
      }
    };

    const origTransform = plugin.transform;
    const origHandler = typeof origTransform === 'function' ? origTransform : origTransform.handler;

    const wrappedHandler: typeof origHandler = async function (code, id, options) {
      if (!isBuild || options?.ssr || id.includes('/node_modules/')) {
        return origHandler.call(this, code, id, options);
      }

      const relId = relative(rootDir, id);
      const hash = createHash('sha256')
        .update(baseSalt)
        .update(sourcemapEnabled ? '|sm1|' : '|sm0|')
        .update(relId)
        .update('\0')
        .update(code)
        .digest('hex');

      const cacheFile = join(REACT_COMPILER_CACHE_DIR, `${hash}.${sourcemapEnabled ? 'json' : 'js'}`);
      try {
        const cached = readFileSync(cacheFile, 'utf8');
        if (sourcemapEnabled) {
          return JSON.parse(cached) as { code: string; map: unknown };
        }
        return { code: cached, map: null };
      } catch {
        // Cache miss; fall through to Babel + React Compiler.
      }

      const res = await origHandler.call(this, code, id, options);
      if (!res) {
        return res;
      }

      const outCode = typeof res === 'string' ? res : res.code;
      const outMap = sourcemapEnabled && typeof res !== 'string' ? (res.map ?? null) : null;

      try {
        ensureCacheDir();
        const tmpFile = `${cacheFile}.${process.pid}.tmp`;
        const payload = sourcemapEnabled ? JSON.stringify({ code: outCode, map: outMap }) : outCode;
        writeFileSync(tmpFile, payload, 'utf8');
        renameSync(tmpFile, cacheFile);
      } catch {
        // Non-fatal: build output is unaffected if cache write fails.
      }

      return { code: outCode, map: outMap };
    };

    if (typeof origTransform === 'function') {
      plugin.transform = wrappedHandler;
    } else {
      plugin.transform = {
        ...origTransform,
        handler: wrappedHandler,
      };
    }
    return plugin;
  });
}

const enableSourcemap = process.env.PEBBLE_WEB_SOURCEMAP === '1';

function browserI18nAliasPlugin(): Plugin {
  const i18nNodeFile = join(WEB_ROOT, 'src/lib/i18n.ts');
  const i18nBrowserFile = join(WEB_ROOT, 'src/lib/i18n.browser.ts');
  return {
    name: 'pebble-browser-i18n-alias',
    enforce: 'pre',
    async resolveId(source, importer, options) {
      if (options?.ssr || !importer || importer === i18nBrowserFile) {
        return null;
      }
      const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
      if (resolved && resolved.id === i18nNodeFile) {
        return i18nBrowserFile;
      }
      return null;
    },
  };
}

function browserSyntaxHighlightAliasPlugin(): Plugin {
  const loaderNodeFile = join(WEB_ROOT, 'src/lib/syntaxHighlightLoader.ts');
  const loaderBrowserFile = join(WEB_ROOT, 'src/lib/syntaxHighlightLoader.browser.ts');
  return {
    name: 'pebble-browser-syntax-highlight-alias',
    enforce: 'pre',
    async resolveId(source, importer, options) {
      if (options?.ssr || !importer || importer === loaderBrowserFile) {
        return null;
      }
      const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
      if (resolved && resolved.id === loaderNodeFile) {
        return loaderBrowserFile;
      }
      return null;
    },
  };
}

function browserI18nNamespacesPlugin(): Plugin {
  const PREFIX = 'virtual:pebble-i18n/';
  const RESOLVED_PREFIX = '\0pebble-i18n:';
  const i18nDir = join(WEB_ROOT, 'src/lib/i18n');
  const localeCache = new Map<string, Record<I18nNamespace, Record<string, string>>>();

  function loadSplitLocale(lang: string): Record<I18nNamespace, Record<string, string>> {
    const cached = localeCache.get(lang);
    if (cached) return cached;

    const filePath = join(i18nDir, `${lang}.ts`);
    const raw = readFileSync(filePath, 'utf8');
    const objStart = raw.indexOf('{');
    const objEnd = raw.lastIndexOf('};');
    if (objStart < 0 || objEnd <= objStart) {
      throw new Error(`pebble-i18n-namespaces: failed to locate dictionary object in ${filePath}`);
    }
    const objLiteral = raw.slice(objStart, objEnd + 1);
    const fullDict = runInNewContext(`(${objLiteral})`, Object.create(null), {
      filename: filePath,
    }) as Record<string, string>;

    const buckets = {} as Record<I18nNamespace, Record<string, string>>;
    for (const ns of I18N_NAMESPACES) {
      buckets[ns] = {};
    }
    const seen = new Set<string>();
    for (const [key, value] of Object.entries(fullDict)) {
      if (seen.has(key)) {
        throw new Error(`pebble-i18n-namespaces: duplicate key "${key}" in ${lang}`);
      }
      seen.add(key);
      const ns = classifyI18nKey(key);
      buckets[ns][key] = value;
    }

    const totalSplit = I18N_NAMESPACES.reduce((sum, ns) => sum + Object.keys(buckets[ns]).length, 0);
    if (totalSplit !== seen.size) {
      throw new Error(`pebble-i18n-namespaces: key count mismatch for ${lang}: ${totalSplit} vs ${seen.size}`);
    }

    localeCache.set(lang, buckets);
    return buckets;
  }

  return {
    name: 'pebble-i18n-namespaces',
    enforce: 'pre',
    buildStart() {
      localeCache.clear();
    },
    resolveId(source) {
      if (source.startsWith(PREFIX)) {
        return RESOLVED_PREFIX + source.slice(PREFIX.length);
      }
      return null;
    },
    load(id) {
      if (!id.startsWith(RESOLVED_PREFIX)) return null;
      const spec = id.slice(RESOLVED_PREFIX.length);
      const slash = spec.indexOf('/');
      if (slash <= 0 || slash >= spec.length - 1) {
        throw new Error(`pebble-i18n-namespaces: invalid virtual module id "${spec}"`);
      }
      const lang = spec.slice(0, slash);
      const ns = spec.slice(slash + 1) as I18nNamespace;
      if (!(I18N_NAMESPACES as readonly string[]).includes(ns)) {
        throw new Error(`pebble-i18n-namespaces: unknown namespace "${ns}"`);
      }
      const buckets = loadSplitLocale(lang);
      return `export default ${JSON.stringify(buckets[ns])};\n`;
    },
  };
}

export default defineConfig({
  cacheDir: process.env.VITE_CACHE_DIR || 'node_modules/.vite',
  plugins: [
    browserI18nNamespacesPlugin(),
    browserI18nAliasPlugin(),
    browserSyntaxHighlightAliasPlugin(),
    ...withPersistentReactBabelCache(
      react({
        // Restrict Babel + React Compiler to JSX/TSX modules and React hook modules;
        // pure utility .ts modules (i18n dictionaries, API, binary protocol, etc.)
        // bypass Babel and are transformed directly by Vite's native esbuild pipeline.
        include: [/\.[jt]sx$/, /(?:^|\/)use[A-Z][^/]*\.ts$/],
        babel: {
          plugins: [['babel-plugin-react-compiler', {}]],
        },
      }),
    ),
  ],
  define: { __PEBBLE_APP_VERSION__: JSON.stringify(resolveAppVersion()) },
  esbuild: {
    legalComments: 'none',
  },
  build: {
    target: 'es2022',
    outDir: '../internal/web/dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    minify: 'esbuild',
    cssMinify: 'esbuild',
    sourcemap: enableSourcemap,
    reportCompressedSize: false,
    modulePreload: { polyfill: false },
    chunkSizeWarningLimit: 1500,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('node_modules/react/') || id.includes('node_modules/react-dom/')) {
            return 'react-vendor';
          }
          if (id.includes('node_modules/@xterm/')) {
            return 'xterm-vendor';
          }
          if (id.includes('/src/lib/markdown.ts')) {
            return 'markdown-core';
          }
          if (
            id.includes('/src/components/ChatView.tsx') ||
            id.includes('/src/components/chat/ChatHeader.tsx')
          ) {
            return 'chat-view';
          }
          if (
            id.includes('/src/components/chat/ChatComposer.tsx') ||
            id.includes('/src/components/chat/ChatComposerController.tsx') ||
            id.includes('/src/components/chat/ComposerAttachmentMenu.tsx') ||
            id.includes('/src/components/chat/ComposerAttachmentSheet.tsx') ||
            id.includes('/src/components/chat/useChatAutocomplete.ts') ||
            id.includes('/src/lib/composerAutoResize.ts')
          ) {
            return 'chat-composer';
          }
          if (
            id.includes('/src/components/chat/ChatMessageList.tsx') ||
            id.includes('/src/components/chat/MessageRow.tsx') ||
            id.includes('/src/components/chat/BackgroundActivityRow.tsx') ||
            id.includes('/src/components/chat/MessageAttachments.tsx') ||
            id.includes('/src/components/chat/useSearchHighlight.ts')
          ) {
            return 'chat-message-list';
          }
          if (
            id.includes('/src/components/chat/MessageReplyUi.tsx') ||
            id.includes('/src/lib/api.ts') ||
            id.includes('/src/lib/liveTurn.ts') ||
            id.includes('/src/lib/liveTurnStore.ts') ||
            id.includes('/src/lib/chatOutbox.ts') ||
            id.includes('/src/lib/hubSync.ts') ||
            id.includes('/src/lib/tasks.ts') ||
            id.includes('/src/lib/i18n.browser.ts') ||
            id.includes('/src/lib/theme.ts') ||
            id.includes('/src/lib/composerModel.ts') ||
            id.includes('/src/lib/composerPrediction.ts')
          ) {
            return 'chat-core';
          }
          return undefined;
        },
      },
    },
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:3789',
      '/ws': { target: 'ws://127.0.0.1:3789', ws: true },
    },
  },
});
