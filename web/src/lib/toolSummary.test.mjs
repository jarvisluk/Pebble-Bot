import assert from 'node:assert/strict'; import test from 'node:test'; import { translate } from './i18n.ts'; import { aggregateToolChips, classifyToolName, formatToolChipLabel, formatToolSummary } from './toolSummary.ts'; test('classifyToolName categorizes standard and prefixed tools', () => { assert.equal(classifyToolName('read_file'), 'read'); assert.equal(classifyToolName('Read'), 'read'); assert.equal(classifyToolName('mcp__fs__edit_file'), 'edit'); assert.equal(classifyToolName('run_command'), 'run'); assert.equal(classifyToolName('Bash'), 'run'); assert.equal(classifyToolName('grep_search'), 'search'); assert.equal(classifyToolName('custom_weather_api'), 'other'); });
test('formatToolSummary produces natural English and Chinese summaries', () => { const tEn = (k, vars) => translate('en', k, vars); const tZh = (k, vars) => translate('zh-CN', k, vars); assert.equal(formatToolSummary(['read_file \u00d712', 'edit_file \u00d72', 'run_command \u00d74'], tEn), 'Read 12 files, edited 2 files, ran 4 commands'); assert.equal(formatToolSummary(['read_file', 'bash'], tEn), 'Read 1 file, ran 1 command'); assert.equal(formatToolSummary(['read_file \u00d712', 'run_command \u00d72'], tZh), `${tZh('toolSummaryRead', { count: 12 })}${tZh('toolSummaryListSep')}${tZh('toolSummaryRun', { count: 2 })}`); assert.equal(formatToolSummary([], tEn), ''); }); test('aggregateToolChips preserves order, normalizes multiline whitespace, and merges counts', () => { assert.deepEqual(aggregateToolChips([{ tool: 'read_file' }, { tool: 'ssh macbook \'\necho ok\n\'' }, { tool: 'read_file' }, { tool: 'ssh macbook \'  echo ok \'' }, { tool: 'read_file' }]), ['read_file \u00d73', "ssh macbook ' echo ok ' \u00d72"]); });
test('formatToolChipLabel compacts File paths and traversal prefixes while keeping suffixes', () => {
  assert.equal(formatToolChipLabel('File .agents/skills/pebble-setup/SKILL.md'), 'pebble-setup/SKILL.md');
  assert.equal(formatToolChipLabel('File ../../state/harnesses/agy/pebble-acp/mcp/pebble/desktop_task.json'), 'pebble/desktop_task.json');
  assert.equal(formatToolChipLabel('File ../../state/harnesses/agy/pebble-acp/mcp/pebble/request_takeover.json'), 'pebble/request_takeover.json');
  assert.equal(formatToolChipLabel('File /Users/junrong/codespace/bot-hub/web/src/App.tsx \u00d73'), 'src/App.tsx \u00d73');
  assert.equal(formatToolChipLabel('File README.md'), 'README.md');
  assert.equal(formatToolChipLabel('read_file'), 'read_file');
  assert.equal(formatToolChipLabel('grep_search \u00d74'), 'grep_search \u00d74');
});
test('formatToolChipLabel keeps readable command head for piped and redirected shell commands', () => {
  assert.equal(
    formatToolChipLabel('grep -rn "magpie" "$HOME/config/app/$" | head -n 35'),
    'grep -rn "magpie" "$HOME/config/app/$"'
  );
  assert.equal(
    formatToolChipLabel('cat /tmp/out.log >/dev/null; sleep 4 $P guard'),
    'cat /tmp/out.log'
  );
  assert.equal(
    formatToolChipLabel('python3 /Users/junrong/scratch/edge-adc-oauth.py 2>&1 | tail -n 10 \u00d72'),
    'python3 /Users/junrong/scratch/edge-adc-oauth.py \u00d72'
  );
  assert.equal(
    formatToolChipLabel("ssh macbook 'echo a | b'"),
    "ssh macbook 'echo a | b'"
  );
});
test('formatToolChipLabel cache returns identical values across repeated calls and empty/eviction cases', () => {
  assert.equal(formatToolChipLabel(''), '');
  assert.equal(formatToolChipLabel('   '), '');
  const sample = 'File /Users/junrong/codespace/bot-hub/web/src/components/chat/MessageRow.tsx \u00d75';
  assert.equal(formatToolChipLabel(sample), 'chat/MessageRow.tsx \u00d75');
  assert.equal(formatToolChipLabel(sample), 'chat/MessageRow.tsx \u00d75');
  for (let i = 0; i < 600; i += 1) {
    const k = `File /tmp/dir_${i}/file_${i}.ts`;
    assert.equal(formatToolChipLabel(k), `dir_${i}/file_${i}.ts`);
  }
  assert.equal(formatToolChipLabel(sample), 'chat/MessageRow.tsx \u00d75');
});

