import { spawn } from 'node:child_process';
import { mkdirSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const libDir = join(webRoot, 'src', 'lib');
const compileCacheDir = process.env.NODE_COMPILE_CACHE || join(webRoot, 'node_modules/.cache/node-compile-cache');

try {
  mkdirSync(compileCacheDir, { recursive: true });
} catch {
  // Ignore if cache directory cannot be created.
}

const extraArgs = process.argv.slice(2);
const testFiles = readdirSync(libDir)
  .filter((name) => name.endsWith('.test.mjs'))
  .sort()
  .map((name) => join('src', 'lib', name));

const child = spawn(
  process.execPath,
  ['--test', '--test-isolation=none', ...extraArgs, ...testFiles],
  {
    cwd: webRoot,
    stdio: 'inherit',
    env: {
      ...process.env,
      NODE_COMPILE_CACHE: compileCacheDir,
    },
  },
);

child.on('exit', (code, signal) => {
  process.exit(code ?? (signal ? 1 : 0));
});
child.on('error', () => {
  process.exit(1);
});
