import assert from 'node:assert/strict';
import test from 'node:test';
import {
  parseHashRoute,
  VALID_BOT_PANELS,
  VALID_BOT_STAGE_KINDS,
  VALID_SCROLL_POSITIONS,
  VALID_SETTINGS_TABS,
} from './hashRoute.ts';

test('parseHashRoute ignores empty, non-route, and unrecognized hashes', () => {
  for (const raw of [
    '',
    '   ',
    '#',
    '#/',
    '#///',
    '#/?theme=dark',
    '#chat',
    '/chat',
    'chat',
    '#section-1',
    '#/unknown',
    '#/chat/extra',
    '#/bot',
    '#/bot/',
    '#/bot/%20%20',
    '#/bot/a/b',
    '#/bot//assistant',
    '#/bot/%E0%A4%A',
    '#/settings/unknown',
    '#/settings/general/extra',
    '#/close-settings/extra',
    '#/create-bot/extra',
    '#/desktop/extra',
    '#/appearance/extra',
    '#/connect?link=http://127.0.0.1:3789&token=secret',
    '#/interrupt/assistant',
  ]) {
    assert.equal(parseHashRoute(raw), null, `expected null for ${JSON.stringify(raw)}`);
  }
});

test('parseHashRoute parses chat, close-settings, and create-bot with optional theme/lang', () => {
  assert.deepEqual(parseHashRoute('#/chat'), { kind: 'chat' });
  assert.deepEqual(parseHashRoute('#/chat/'), { kind: 'chat' });
  assert.deepEqual(parseHashRoute('#/chat?theme=dark&lang=en'), {
    kind: 'chat',
    theme: 'dark',
    lang: 'en',
  });
  assert.deepEqual(parseHashRoute('#/close-settings?theme=light'), {
    kind: 'close-settings',
    theme: 'light',
  });
  assert.deepEqual(parseHashRoute('#/create-bot?theme=system&lang=zh-CN'), {
    kind: 'create-bot',
    theme: 'system',
    lang: 'zh-CN',
  });
});

test('parseHashRoute parses bot routes, panels, and URL-encoded bot IDs', () => {
  assert.deepEqual(parseHashRoute('#/bot/assistant'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant/'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });

  for (const panel of VALID_BOT_PANELS) {
    assert.deepEqual(parseHashRoute(`#/bot/assistant?panel=${panel}`), {
      kind: 'bot',
      botId: 'assistant',
      panel,
    });
  }

  // Unknown or empty panel falls back cleanly to 'chat'.
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=bogus'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel='), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });

  // URL-encoded botId (spaces, slashes, special chars)
  assert.deepEqual(parseHashRoute('#/bot/my%20bot%2F1?panel=detail&theme=dark&lang=zh-cn'), {
    kind: 'bot',
    botId: 'my bot/1',
    panel: 'detail',
    theme: 'dark',
    lang: 'zh-CN',
  });
});

test('parseHashRoute parses settings root and all valid tabs', () => {
  assert.deepEqual(parseHashRoute('#/settings'), {
    kind: 'settings',
    tab: 'general',
  });
  assert.deepEqual(parseHashRoute('#/settings/'), {
    kind: 'settings',
    tab: 'general',
  });
  assert.deepEqual(parseHashRoute('#/settings?theme=light&lang=en'), {
    kind: 'settings',
    tab: 'general',
    theme: 'light',
    lang: 'en',
  });

  for (const tab of VALID_SETTINGS_TABS) {
    assert.deepEqual(parseHashRoute(`#/settings/${tab}`), {
      kind: 'settings',
      tab,
    });
  }

  // Case-insensitive tab name
  assert.deepEqual(parseHashRoute('#/SETTINGS/Models?theme=DARK&lang=ZH-CN'), {
    kind: 'settings',
    tab: 'models',
    theme: 'dark',
    lang: 'zh-CN',
  });
  assert.deepEqual(parseHashRoute('#/settings/PROJECTS?lang=en'), {
    kind: 'settings',
    tab: 'projects',
    lang: 'en',
  });
});

test('parseHashRoute parses desktop and appearance routes with query params', () => {
  assert.deepEqual(parseHashRoute('#/desktop'), { kind: 'desktop' });
  assert.deepEqual(parseHashRoute('#/desktop?target=mac-mini&bot=coder&theme=dark'), {
    kind: 'desktop',
    target: 'mac-mini',
    botId: 'coder',
    theme: 'dark',
  });
  assert.deepEqual(parseHashRoute('#/desktop?target=node%201&bot=my%20bot'), {
    kind: 'desktop',
    target: 'node 1',
    botId: 'my bot',
  });
  assert.deepEqual(parseHashRoute('#/desktop?target=&bot=%20'), {
    kind: 'desktop',
  });

  assert.deepEqual(parseHashRoute('#/appearance?theme=dark&lang=en'), {
    kind: 'appearance',
    theme: 'dark',
    lang: 'en',
  });
  assert.deepEqual(parseHashRoute('#/appearance?theme=light'), {
    kind: 'appearance',
    theme: 'light',
  });
  assert.deepEqual(parseHashRoute('#/appearance?lang=system'), {
    kind: 'appearance',
    lang: 'system',
  });
  // Invalid theme/lang values are ignored without rejecting the route.
  assert.deepEqual(parseHashRoute('#/appearance?theme=neon&lang=fr'), {
    kind: 'appearance',
  });
});

test('parseHashRoute parses bot Stage sub-tab params and kind inference', () => {
  for (const stageKind of VALID_BOT_STAGE_KINDS) {
    assert.deepEqual(parseHashRoute(`#/bot/assistant?panel=stage&kind=${stageKind}`), {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind,
    });
  }

  assert.deepEqual(
    parseHashRoute('#/bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'task',
      taskId: 'tsk_regress_parser',
    }
  );
  assert.deepEqual(
    parseHashRoute('#/bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'ripple',
      rippleId: 'rpl_regress_1',
    }
  );
  assert.deepEqual(
    parseHashRoute('#/bot/assistant?panel=stage&kind=file&path=README.md'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'file',
      path: 'README.md',
    }
  );
  assert.deepEqual(
    parseHashRoute('#/bot/assistant?panel=stage&kind=file&path=docs%2Fmy%20guide.md'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'file',
      path: 'docs/my guide.md',
    }
  );

  // Infer stageKind when kind is omitted.
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&taskId=tsk_regress_parser'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'task',
    taskId: 'tsk_regress_parser',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&rippleId=rpl_regress_1'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'ripple',
    rippleId: 'rpl_regress_1',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&path=src/app.ts'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'file',
    path: 'src/app.ts',
  });

  // Invalid kind falls back to inferred kind when an ID/path is present, else omitted.
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&kind=bogus&taskId=tsk_1'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'task',
    taskId: 'tsk_1',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&kind=bogus'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
  });

  // Empty/whitespace stage params are ignored.
  assert.deepEqual(parseHashRoute('#/bot/assistant?panel=stage&taskId=%20&rippleId=&path=%20%20'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
  });
});

test('parseHashRoute auto-promotes omitted panel to stage for Stage sub-tab params', () => {
  assert.deepEqual(parseHashRoute('#/bot/assistant?kind=task&taskId=tsk_regress_parser'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'task',
    taskId: 'tsk_regress_parser',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?taskId=tsk_regress_parser'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'task',
    taskId: 'tsk_regress_parser',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?rippleId=rpl_regress_1'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'ripple',
    rippleId: 'rpl_regress_1',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?path=README.md'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'file',
    path: 'README.md',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?kind=desktop'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'desktop',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?kind=files'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'files',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?kind=new'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'stage',
    stageKind: 'new',
  });

  // Unknown kind alone or scroll alone does NOT auto-promote to stage.
  assert.deepEqual(parseHashRoute('#/bot/assistant?kind=bogus'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?scroll=bottom'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
    scroll: 'bottom',
  });
});

test('parseHashRoute parses scroll positions and case-insensitive keys while preserving ID case', () => {
  for (const scroll of VALID_SCROLL_POSITIONS) {
    assert.deepEqual(parseHashRoute(`#/bot/assistant?scroll=${scroll}`), {
      kind: 'bot',
      botId: 'assistant',
      panel: 'chat',
      scroll,
    });
  }

  assert.deepEqual(parseHashRoute('#/bot/assistant?scroll=middle'), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });
  assert.deepEqual(parseHashRoute('#/bot/assistant?scroll='), {
    kind: 'bot',
    botId: 'assistant',
    panel: 'chat',
  });

  assert.deepEqual(
    parseHashRoute(
      '#/bot/assistant?PANEL=STAGE&KIND=TASK&TASKID=Tsk_Mixed_1&SCROLL=BOTTOM&THEME=DARK&LANG=ZH-CN'
    ),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'task',
      taskId: 'Tsk_Mixed_1',
      scroll: 'bottom',
      theme: 'dark',
      lang: 'zh-CN',
    }
  );
  assert.deepEqual(
    parseHashRoute('#/bot/assistant?RIPPLEID=Rpl_Case_1&SCROLL=Top&lang=en'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'stage',
      stageKind: 'ripple',
      rippleId: 'Rpl_Case_1',
      scroll: 'top',
      lang: 'en',
    }
  );
  assert.deepEqual(
    parseHashRoute('#/bot/assistant?panel=files&PATH=Docs/README.md'),
    {
      kind: 'bot',
      botId: 'assistant',
      panel: 'files',
      stageKind: 'file',
      path: 'Docs/README.md',
    }
  );
});

test('parseHashRoute never reads or exposes auth tokens from URL hash', () => {
  const routes = [
    parseHashRoute('#/chat?token=super-secret-token&auth=bearer-xyz&theme=dark'),
    parseHashRoute('#/bot/assistant?token=secret123&api_key=k999&panel=info'),
    parseHashRoute(
      '#/bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser&scroll=bottom&token=secret999&auth=bearer-stage'
    ),
    parseHashRoute(
      '#/bot/assistant?panel=stage&kind=file&path=README.md&api_key=k999&password=pw'
    ),
    parseHashRoute('#/settings/remote?token=tok_abc&password=pw&lang=en'),
    parseHashRoute('#/desktop?target=local&token=tok_desk'),
    parseHashRoute('#/appearance?theme=light&token=tok_app'),
  ];

  for (const route of routes) {
    assert.ok(route !== null);
    assert.equal('token' in route, false);
    assert.equal('auth' in route, false);
    assert.equal('api_key' in route, false);
    assert.equal('password' in route, false);
    const serialized = JSON.stringify(route);
    assert.equal(serialized.includes('secret'), false);
    assert.equal(serialized.includes('bearer'), false);
    assert.equal(serialized.includes('tok_'), false);
    assert.equal(serialized.includes('k999'), false);
  }

  // Native-only connect route is rejected on Web.
  assert.equal(parseHashRoute('#/connect?link=http://127.0.0.1:3789&token=secret'), null);
});
