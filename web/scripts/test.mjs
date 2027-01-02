import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, statSync } from 'node:fs';
import { availableParallelism } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const testDirs = [
  join('src', 'lib'),
  'tests',
];
const compileCacheDir = process.env.NODE_COMPILE_CACHE || join(webRoot, 'node_modules/.cache/node-compile-cache');

try {
  mkdirSync(compileCacheDir, { recursive: true });
} catch {
  // Ignore if cache directory cannot be created.
}

const extraArgs = process.argv.slice(2);
const allTestFiles = testDirs
  .flatMap((relDir) => {
    const absDir = join(webRoot, relDir);
    if (!existsSync(absDir)) return [];
    return readdirSync(absDir)
      .filter((name) => name.endsWith('.test.mjs'))
      .map((name) => join(relDir, name));
  })
  .sort();

const supportsTestIsolationNone =
  spawnSync(process.execPath, ['--test-isolation=none', '-e', ''], { stdio: 'ignore' }).status === 0;
const nodeBaseArgs = ['--test'];
if (supportsTestIsolationNone) {
  nodeBaseArgs.push('--test-isolation=none');
}

const proxyEnvKeys = new Set([
  'HTTP_PROXY',
  'HTTPS_PROXY',
  'ALL_PROXY',
  'http_proxy',
  'https_proxy',
  'all_proxy',
]);

const childEnv = Object.fromEntries(
  Object.entries(process.env).filter(([key]) => {
    if (key === 'PEBBLE_WEB_TEST_CONCURRENCY') return true;
    if (key.startsWith('PEBBLE_') || key.startsWith('BOT_HUB_') || key.startsWith('PRD_')) {
      return false;
    }
    if (proxyEnvKeys.has(key)) return false;
    return true;
  }),
);
childEnv.NODE_COMPILE_CACHE = compileCacheDir;

function parseConcurrency() {
  const raw = process.env.PEBBLE_WEB_TEST_CONCURRENCY;
  if (raw !== undefined && raw !== '') {
    const parsed = Number.parseInt(raw, 10);
    if (Number.isFinite(parsed) && parsed > 0) {
      return parsed;
    }
  }
  // Cap default shards at 6 to balance multi-core throughput against
  // Node.js startup cost and micro-benchmark CPU contention.
  return Math.min(Math.max(1, availableParallelism()), 6);
}

// Fast-path: single process when explicitly requested, filtering with flags,
// or running only a handful of test files.
const concurrency = Math.min(parseConcurrency(), allTestFiles.length);
const hasReporterArg = extraArgs.some((arg) => arg.startsWith('--test-reporter'));

if (concurrency <= 1 || allTestFiles.length <= 2 || hasReporterArg) {
  const child = spawn(
    process.execPath,
    [...nodeBaseArgs, ...extraArgs, ...allTestFiles],
    {
      cwd: webRoot,
      stdio: 'inherit',
      env: childEnv,
    },
  );
  child.on('exit', (code, signal) => {
    process.exit(code ?? (signal ? 1 : 0));
  });
  child.on('error', () => {
    process.exit(1);
  });
} else {
  // Known CPU-heavy benchmark/geometry files get extra weight during LPT
  // bin-packing so they land in separate shards.
  const heavyWeights = new Map([
    ['src/lib/webPerfR21.test.mjs', 220_000],
    ['src/lib/stageNavPerf.test.mjs', 160_000],
    ['src/lib/webPerfR14.test.mjs', 100_000],
    ['src/lib/tasks.test.mjs', 100_000],
    ['src/lib/stageTabs.test.mjs', 90_000],
    ['src/lib/webPerfR10.test.mjs', 90_000],
    ['src/lib/streamDrip.test.mjs', 90_000],
    ['src/lib/webPerfR2.test.mjs', 80_000],
    ['src/lib/toolSummary.test.mjs', 70_000],
    ['src/lib/pebbleCore.test.mjs', 60_000],
  ]);

  const weighted = allTestFiles
    .map((file) => {
      let size = 0;
      try {
        size = statSync(join(webRoot, file)).size;
      } catch {
        size = 0;
      }
      const key = file.replaceAll('\\', '/');
      return { file, weight: size + (heavyWeights.get(key) ?? 0) };
    })
    .sort((a, b) => b.weight - a.weight || a.file.localeCompare(b.file));

  const shards = Array.from({ length: concurrency }, () => ({ load: 0, files: [] }));
  for (const item of weighted) {
    let minIdx = 0;
    for (let i = 1; i < shards.length; i++) {
      if (shards[i].load < shards[minIdx].load) minIdx = i;
    }
    shards[minIdx].files.push(item.file);
    shards[minIdx].load += item.weight;
  }

  const activeShards = shards
    .map((s) => s.files.sort())
    .filter((files) => files.length > 0);

  const startedAt = performance.now();

  const runShard = (files) =>
    new Promise((resolve) => {
      const child = spawn(
        process.execPath,
        [...nodeBaseArgs, ...extraArgs, ...files],
        {
          cwd: webRoot,
          stdio: ['ignore', 'pipe', 'pipe'],
          env: childEnv,
        },
      );
      let stdout = '';
      let stderr = '';
      child.stdout.setEncoding('utf8');
      child.stderr.setEncoding('utf8');
      child.stdout.on('data', (chunk) => { stdout += chunk; });
      child.stderr.on('data', (chunk) => { stderr += chunk; });
      child.on('exit', (code, signal) => {
        resolve({ code: code ?? (signal ? 1 : 0), stdout, stderr, files });
      });
      child.on('error', (err) => {
        resolve({ code: 1, stdout, stderr: `${stderr}
${err.message}`, files });
      });
    });

  const results = await Promise.all(activeShards.map(runShard));
  const durationMs = performance.now() - startedAt;

  let totalTests = 0;
  let totalPass = 0;
  let totalFail = 0;
  let totalSkipped = 0;
  let totalCancelled = 0;
  let totalTodo = 0;
  let exitCode = 0;

  const extractStat = (text, label) => {
    const match = text.match(new RegExp(`^[ℹ#] ${label} (\\d+)$`, 'm'));
    return match ? Number.parseInt(match[1], 10) : 0;
  };

  for (const res of results) {
    totalTests += extractStat(res.stdout, 'tests');
    totalPass += extractStat(res.stdout, 'pass');
    totalFail += extractStat(res.stdout, 'fail');
    totalSkipped += extractStat(res.stdout, 'skipped');
    totalCancelled += extractStat(res.stdout, 'cancelled');
    totalTodo += extractStat(res.stdout, 'todo');
    if (res.code !== 0) {
      exitCode = res.code;
      process.stdout.write(res.stdout);
    }
    if (res.stderr) {
      process.stderr.write(res.stderr);
    }
  }

  console.log(
    `ℹ shards ${activeShards.length} (${allTestFiles.length} files)\n` +
    `ℹ tests ${totalTests}\n` +
    `ℹ pass ${totalPass}\n` +
    `ℹ fail ${totalFail}\n` +
    `ℹ cancelled ${totalCancelled}\n` +
    `ℹ skipped ${totalSkipped}\n` +
    `ℹ todo ${totalTodo}\n` +
    `ℹ duration_ms ${durationMs.toFixed(6)}`,
  );

  process.exit(exitCode);
}
