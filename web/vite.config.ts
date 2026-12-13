import { readFileSync } from 'node:fs';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

function resolveAppVersion(): string {
  try {
    const pkg = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf8')) as { version?: string };
    return typeof pkg.version === 'string' && pkg.version.trim() ? pkg.version.trim() : '0.1.0';
  } catch {
    return '0.1.0';
  }
}

export default defineConfig({
  plugins: [react()],
  define: {
    __PEBBLE_APP_VERSION__: JSON.stringify(resolveAppVersion()),
  },
  build: {
    outDir: '../internal/web/dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    reportCompressedSize: false,
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:3789',
      '/ws': {
        target: 'ws://127.0.0.1:3789',
        ws: true,
      },
    },
  },
});
