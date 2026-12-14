import assert from 'node:assert/strict';
import test from 'node:test';
import { translate } from './i18n.ts';
import { aggregateToolChips, classifyToolName, formatToolSummary } from './toolSummary.ts';

test('classifyToolName categorizes standard and prefixed tools', () => {
  assert.equal(classifyToolName('read_file'), 'read');
  assert.equal(classifyToolName('Read'), 'read');
  assert.equal(classifyToolName('mcp__fs__edit_file'), 'edit');
  assert.equal(classifyToolName('run_command'), 'run');
  assert.equal(classifyToolName('Bash'), 'run');
  assert.equal(classifyToolName('grep_search'), 'search');
  assert.equal(classifyToolName('custom_weather_api'), 'other');
});

test('formatToolSummary produces natural English and Chinese summaries', () => {
  const tEn = (k, vars) => translate('en', k, vars);
  const tZh = (k, vars) => translate('zh-CN', k, vars);

  assert.equal(
    formatToolSummary(['read_file \u00d712', 'edit_file \u00d72', 'run_command \u00d74'], tEn),
    'Read 12 files, edited 2 files, ran 4 commands'
  );
  assert.equal(
    formatToolSummary(['read_file', 'bash'], tEn),
    'Read 1 file, ran 1 command'
  );
  assert.equal(
    formatToolSummary(['read_file \u00d712', 'run_command \u00d72'], tZh),
    `${tZh('toolSummaryRead', { count: 12 })}${tZh('toolSummaryListSep')}${tZh('toolSummaryRun', { count: 2 })}`
  );
  assert.equal(formatToolSummary([], tEn), '');
});

test('aggregateToolChips preserves order, normalizes multiline whitespace, and merges counts', () => {
  assert.deepEqual(
    aggregateToolChips([
      { tool: 'read_file' },
      { tool: 'ssh macbook \'\necho ok\n\'' },
      { tool: 'read_file' },
      { tool: 'ssh macbook \'  echo ok \'' },
      { tool: 'read_file' },
    ]),
    ['read_file \u00d73', "ssh macbook ' echo ok ' \u00d72"]
  );
});
