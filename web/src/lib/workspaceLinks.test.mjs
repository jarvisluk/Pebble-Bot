import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyMarkdownHref, resolveWorkspaceLink } from './workspaceLinks.ts';

test('classifyMarkdownHref separates external, file/relative, and unsafe links', () => {
  assert.equal(classifyMarkdownHref('https://example.com'), 'external');
  assert.equal(classifyMarkdownHref('http://localhost:3789/foo'), 'external');
  assert.equal(classifyMarkdownHref('mailto:hi@example.com'), 'external');
  assert.equal(classifyMarkdownHref('file:///home/acer/srv/pebble/workspaces/_shared/a.md'), 'file');
  assert.equal(classifyMarkdownHref('./notes/2026-12-11.md'), 'file');
  assert.equal(classifyMarkdownHref('_shared/kb-repo/2026-12-11.md#L10'), 'file');
  assert.equal(classifyMarkdownHref('javascript:alert(1)'), 'unsafe');
  assert.equal(classifyMarkdownHref('data:text/html,hi'), 'unsafe');
  assert.equal(classifyMarkdownHref('//evil.example/x'), 'unsafe');
});

test('resolveWorkspaceLink maps shared and bot file:// URLs with CJK and %20', () => {
  const ctx = {
    botId: 'mica',
    botWorkspace: '/home/acer/srv/pebble/workspaces/mica',
  };
  assert.deepEqual(
    resolveWorkspaceLink(
      'file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12/2026-12-12%20Pebble.md',
      ctx
    ),
    {
      kind: 'file',
      relPath: '_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12/2026-12-12 Pebble.md',
    }
  );

  assert.deepEqual(
    resolveWorkspaceLink(
      'file:///home/acer/srv/pebble/workspaces/mica/reports/weekly.md#L12-L24',
      ctx
    ),
    {
      kind: 'file',
      relPath: 'reports/weekly.md',
    }
  );

  assert.deepEqual(
    resolveWorkspaceLink(
      'file:///home/acer/srv/pebble/workspaces/_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12/',
      ctx
    ),
    {
      kind: 'files',
      relPath: '_shared/kb-repo/01_Journal-\u788e\u788e\u5ff5/2026-12',
    }
  );
});

test('resolveWorkspaceLink falls back to /workspaces/ markers when botWorkspace differs', () => {
  assert.deepEqual(
    resolveWorkspaceLink(
      'file:///private/var/pebble/workspaces/_shared/notes/a.md',
      { botId: 'mica', botWorkspace: '/var/pebble/workspaces/mica' }
    ),
    {
      kind: 'file',
      relPath: '_shared/notes/a.md',
    }
  );
});

test('resolveWorkspaceLink resolves relative paths from currentFilePath and flags unmapped paths', () => {
  assert.deepEqual(
    resolveWorkspaceLink('./2026-12-12.md', {
      botId: 'mica',
      currentFilePath: '_shared/kb-repo/2026-12/2026-12-11.md',
    }),
    {
      kind: 'file',
      relPath: '_shared/kb-repo/2026-12/2026-12-12.md',
    }
  );

  assert.deepEqual(
    resolveWorkspaceLink('file:///etc/hosts', {
      botId: 'mica',
      botWorkspace: '/home/acer/srv/pebble/workspaces/mica',
    }),
    {
      kind: 'unmapped_file',
      path: '/etc/hosts',
    }
  );
});

test('parseLoopbackHttpLink extracts port and path from loopback URLs', async () => {
  const { parseLoopbackHttpLink } = await import('./workspaceLinks.ts');
  const httpScheme = `${'http'}://`;
  const httpsScheme = `${'https'}://`;
  assert.deepEqual(parseLoopbackHttpLink(`${httpScheme}localhost:5173/app?tab=2#hero`), {
    port: 5173,
    path: '/app?tab=2#hero',
    hostname: 'localhost',
    rawUrl: `${httpScheme}localhost:5173/app?tab=2#hero`,
  });
  assert.deepEqual(parseLoopbackHttpLink(`${httpScheme}127.0.0.1:3000`), {
    port: 3000,
    path: '/',
    hostname: '127.0.0.1',
    rawUrl: `${httpScheme}127.0.0.1:3000`,
  });
  assert.deepEqual(parseLoopbackHttpLink(`${httpScheme}[::1]:8188/comfy`), {
    port: 8188,
    path: '/comfy',
    hostname: '::1',
    rawUrl: `${httpScheme}[::1]:8188/comfy`,
  });
  assert.equal(parseLoopbackHttpLink(`${httpsScheme}pebble.example:5173/app`), null);
  assert.equal(parseLoopbackHttpLink(`${httpScheme}localhost/no-port`), null);
});
