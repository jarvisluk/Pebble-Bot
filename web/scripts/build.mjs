import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';

const require = createRequire(import.meta.url);
const tscBin = require.resolve('typescript/bin/tsc');
const viteBin = join(dirname(require.resolve('vite/package.json')), 'bin/vite.js');

function runNodeScript(bin, args) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [bin, ...args], {
      stdio: 'inherit',
      env: process.env,
    });
    child.on('exit', (code, signal) => {
      resolve(code ?? (signal ? 1 : 0));
    });
    child.on('error', () => resolve(1));
  });
}

const [tscCode, viteCode] = await Promise.all([
  runNodeScript(tscBin, ['-b']),
  runNodeScript(viteBin, ['build']),
]);

process.exit(tscCode !== 0 ? tscCode : viteCode);
