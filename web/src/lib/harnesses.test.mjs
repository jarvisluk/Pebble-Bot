import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  formatCustomAcpArgs,
  formatCustomAcpEnv,
  harnessDisplayLabel,
  harnessSelectionLabel,
  installedHarnesses,
  parseCustomAcpArgs,
  parseCustomAcpEnv,
  upsertCustomHarness,
} from './harnesses.ts';

test('installedHarnesses returns only harnesses with installed === true', () => {
  assert.deepEqual(installedHarnesses(null), []);
  assert.deepEqual(installedHarnesses(undefined), []);
  assert.deepEqual(installedHarnesses({}), []);
  const settings = {
    harnesses: [
      { id: 'claude', label: 'Claude Code', installed: true },
      { id: 'codex', label: 'Codex', installed: false },
      { id: 'pi', label: 'Pi' },
      { id: 'opencode', label: 'OpenCode', installed: true },
      { id: 'copilot', label: 'GitHub Copilot', installed: true },
      { id: 'my-acp', label: 'My ACP', installed: true, custom: true },
    ],
  };
  assert.deepEqual(
    installedHarnesses(settings).map((h) => h.id),
    ['claude', 'opencode', 'copilot', 'my-acp']
  );
});

test('harnessSelectionLabel formats installed, uninstalled, unknown, and empty ids', () => {
  const settings = {
    harnesses: [
      { id: 'claude', label: 'Claude Code', installed: true },
      { id: 'codex', label: 'Codex', installed: false },
      { id: 'bare', label: '', installed: true },
    ],
    customHarnesses: [{ id: 'goose', label: 'Goose ACP', command: 'goose', args: ['acp'] }],
  };
  assert.equal(harnessSelectionLabel('', settings, 'Not installed'), 'Not installed');
  assert.equal(harnessSelectionLabel('claude', settings, 'Not installed'), 'Claude Code');
  assert.equal(harnessSelectionLabel('bare', settings, 'Not installed'), 'bare');
  assert.equal(harnessSelectionLabel('codex', settings, 'Not installed'), 'Codex (Not installed)');
  assert.equal(harnessSelectionLabel('goose', settings, 'Not installed'), 'Goose ACP (Not installed)');
  assert.equal(harnessSelectionLabel('grok', settings, 'Not installed'), 'grok (Not installed)');
  assert.equal(harnessSelectionLabel('claude', null, 'Not installed'), 'claude (Not installed)');
});

test('harnessDisplayLabel resolves custom label or falls back to id', () => {
  const settings = {
    harnesses: [
      { id: 'claude', label: 'Claude Code', installed: true },
      { id: 'codex', label: 'Codex', installed: false },
    ],
    customHarnesses: [{ id: 'goose', label: 'Goose ACP', command: 'goose' }],
  };
  assert.equal(harnessDisplayLabel('claude', settings), 'Claude Code');
  assert.equal(harnessDisplayLabel('codex', settings), 'Codex');
  assert.equal(harnessDisplayLabel('goose', settings), 'Goose ACP');
  assert.equal(harnessDisplayLabel('unknown', settings), 'unknown');
  assert.equal(harnessDisplayLabel('', settings), '');
});

test('parseCustomAcpArgs and formatCustomAcpArgs round-trip whitespace-separated args', () => {
  assert.deepEqual(parseCustomAcpArgs(''), []);
  assert.deepEqual(parseCustomAcpArgs('   '), []);
  assert.deepEqual(parseCustomAcpArgs('acp  --stdio   --verbose'), ['acp', '--stdio', '--verbose']);
  assert.equal(formatCustomAcpArgs(['acp', '--stdio']), 'acp --stdio');
  assert.equal(formatCustomAcpArgs(undefined), '');
});

test('parseCustomAcpEnv and formatCustomAcpEnv handle KEY=VALUE lines and comments', () => {
  const parsed = parseCustomAcpEnv('\n# comment\nFOO=bar\nAPI_URL=https://example.com?a=1&b=2\nINVALID_LINE\n  B_KEY = val \n');
  assert.deepEqual(parsed, {
    FOO: 'bar',
    API_URL: 'https://example.com?a=1&b=2',
    B_KEY: ' val',
  });
  assert.equal(formatCustomAcpEnv({ Z: '1', A: '2' }), 'A=2\nZ=1');
  assert.equal(formatCustomAcpEnv(undefined), '');
});

test('upsertCustomHarness appends new entries and updates existing entries in place', () => {
  const base = [
    { id: 'goose', label: 'Goose', command: 'goose', args: ['acp'] },
    { id: 'kiro', label: 'Kiro', command: 'kiro-cli', args: ['acp'] },
  ];
  const added = upsertCustomHarness(base, { id: 'my-agent', command: '/usr/local/bin/my-agent' }, null);
  assert.deepEqual(
    added.map((c) => c.id),
    ['goose', 'kiro', 'my-agent']
  );

  const updated = upsertCustomHarness(
    base,
    { id: 'goose', label: 'Goose Updated', command: 'goose', args: ['acp', '--debug'] },
    'goose'
  );
  assert.equal(updated.length, 2);
  assert.equal(updated[0].label, 'Goose Updated');
  assert.deepEqual(updated[0].args, ['acp', '--debug']);
});

test('HarnessIcon inlines all SVGs via ?raw and isolates SVGs with internal IDs in img data URIs', () => {
  const libDir = dirname(fileURLToPath(import.meta.url));
  const harnessIconPath = join(libDir, '..', 'components', 'HarnessIcon.tsx');
  const assetsDir = join(libDir, '..', 'assets', 'harnesses');
  const src = readFileSync(harnessIconPath, 'utf8');

  const importRe = /import\s+(\w+)\s+from\s+['"]\.\.\/assets\/harnesses\/([^'"]+)['"];/g;
  const imports = new Map();
  let m;
  while ((m = importRe.exec(src)) !== null) {
    const [, varName, spec] = m;
    assert.ok(spec.endsWith('.svg?raw'), `HarnessIcon asset ${spec} must use ?raw to avoid Vite assetsInlineLimit splits`);
    imports.set(varName, spec.slice(0, -4));
  }
  assert.ok(imports.size >= 10, `expected >= 10 harness SVG imports, got ${imports.size}`);

  const entryRe = /(\w+):\s*\{\s*kind:\s*'(img|svg)'\s*,\s*(?:src:\s*svgDataUri\((\w+)\)|raw:\s*(\w+))\s*\}/g;
  const checked = new Set();
  while ((m = entryRe.exec(src)) !== null) {
    const [, id, kind, imgVar, svgVar] = m;
    const varName = imgVar || svgVar;
    const fileName = imports.get(varName);
    assert.ok(fileName, `unknown imported variable ${varName} for harness ${id}`);
    const svgContent = readFileSync(join(assetsDir, fileName), 'utf8');
    if (/\bid=["'][^"']+["']/.test(svgContent)) {
      assert.equal(
        kind,
        'img',
        `harness ${id} (${fileName}) contains SVG id= attributes and must use kind: 'img' data URI to avoid DOM ID collisions`
      );
    }
    checked.add(id);
  }
  assert.ok(checked.has('agy'), 'agy harness must be registered in HarnessIcon');
});
