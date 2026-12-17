import { spawn } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const webRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const tscBin = require.resolve('typescript/bin/tsc');
const viteBin = join(dirname(require.resolve('vite/package.json')), 'bin/vite.js');

const compileCacheDir = process.env.NODE_COMPILE_CACHE || join(webRoot, 'node_modules/.cache/node-compile-cache');
try {
  mkdirSync(compileCacheDir, { recursive: true });
} catch {
  // Ignore if cache directory cannot be created.
}

const childEnv = {
  ...process.env,
  NODE_COMPILE_CACHE: compileCacheDir,
};

function runNodeScript(bin, args) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [bin, ...args], {
      cwd: webRoot,
      stdio: 'inherit',
      env: childEnv,
    });
    child.on('exit', (code, signal) => {
      resolve(code ?? (signal ? 1 : 0));
    });
    child.on('error', () => resolve(1));
  });
}

const skipTypecheck = process.env.PEBBLE_WEB_SKIP_TYPECHECK === '1';
const tasks = skipTypecheck
  ? [Promise.resolve(0), runNodeScript(viteBin, ['build'])]
  : [runNodeScript(tscBin, ['-b']), runNodeScript(viteBin, ['build'])];

const [tscCode, viteCode] = await Promise.all(tasks);
process.exit(tscCode !== 0 ? tscCode : viteCode);
