import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig, type Plugin, type PluginOption } from 'vite';
import react from '@vitejs/plugin-react';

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

export default defineConfig({
  cacheDir: process.env.VITE_CACHE_DIR || 'node_modules/.vite',
  plugins: [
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
