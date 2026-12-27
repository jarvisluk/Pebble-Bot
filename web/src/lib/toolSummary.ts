export type ToolCategory = 'read' | 'edit' | 'run' | 'search' | 'other'; export interface ToolCategoryCounts { read: number; edit: number; run: number; search: number; other: number; total: number; } const READ_TOOLS = new Set(['read', 'read_file', 'view_file', 'view_file_outline', 'view_code_item', 'cat', 'ls', 'list_dir', 'list_directory', 'read_memory', 'recall_session', 'recall_memory', 'node_file', 'read_terminal', 'command_status', 'get_file', 'fetch', 'web_fetch', 'read_resource']); const EDIT_TOOLS = new Set(['edit', 'edit_file', 'write', 'write_file', 'write_to_file', 'multi_edit', 'replace_file_content', 'multi_replace_file_content', 'notebook_edit', 'file_change', 'apply_patch', 'save_memory', 'patch', 'create_file', 'delete_file']); const RUN_TOOLS = new Set(['run_command', 'bash', 'shell', 'shell_command', 'exec', 'exec_command', 'terminal', 'node_exec', 'run_in_terminal', 'send_command_input', 'command']); const SEARCH_TOOLS = new Set(['grep', 'grep_search', 'search', 'search_web', 'web_search', 'search_history', 'find', 'find_by_name', 'glob', 'ripgrep', 'rg', 'fd', 'list_resources']);
const RE_DASH_WS = /[-\s]+/g;
const RE_WS_RUN = /\s+/g;
function needsDashWsReplace(s: string): boolean {
  for (let i = 0; i < s.length; i += 1) {
    const c = s.charCodeAt(i);
    if (c === 45 || c <= 32 || c >= 160) return true;
  }
  return false;
}
function isCleanToolLabel(s: string): boolean {
  const len = s.length;
  if (len === 0) return true;
  if (s.charCodeAt(0) <= 32 || s.charCodeAt(len - 1) <= 32) return false;
  let prevSpace = false;
  for (let i = 0; i < len; i += 1) {
    const c = s.charCodeAt(i);
    if (c === 32) {
      if (prevSpace) return false;
      prevSpace = true;
    } else if (c < 32 || c >= 160) {
      return false;
    } else {
      prevSpace = false;
    }
  }
  return true;
}
function normalizeToolBaseName(raw: string): string { let s = raw.trim().toLowerCase(); const mulIdx = s.lastIndexOf('\u00d7'); if (mulIdx >= 0) { s = s.slice(0, mulIdx).trim(); } const dunderIdx = s.lastIndexOf('__'); if (dunderIdx >= 0) s = s.slice(dunderIdx + 2); const slashIdx = Math.max(s.lastIndexOf('/'), s.lastIndexOf(':'), s.lastIndexOf('.')); if (slashIdx >= 0) s = s.slice(slashIdx + 1); return needsDashWsReplace(s) ? s.replace(RE_DASH_WS, '_') : s; } export function parseToolEntry(entry: string): { name: string; count: number; } { const trimmed = entry.trim(); if (!trimmed) return { name: '', count: 0 }; const idx = trimmed.lastIndexOf('\u00d7'); if (idx >= 0) { const n = Number.parseInt(trimmed.slice(idx + 1).trim(), 10); const name = trimmed.slice(0, idx).trim(); return { name, count: Number.isFinite(n) && n > 0 ? n : 1 }; } return { name: trimmed, count: 1 }; }
const TOOL_CACHE_MAX = 512;
const classifyToolCache = new Map<string, ToolCategory>();
const normalizeLabelCache = new Map<string, string>();
const formatChipLabelCache = new Map<string, string>();
const EMPTY_TOOL_COUNTS: ToolCategoryCounts = Object.freeze({ read: 0, edit: 0, run: 0, search: 0, other: 0, total: 0 });
const toolCountsCache = new WeakMap<readonly string[], { len: number; counts: ToolCategoryCounts }>();
export function classifyToolName(raw: string): ToolCategory {
  const cached = classifyToolCache.get(raw);
  if (cached !== undefined) return cached;
  const base = normalizeToolBaseName(raw);
  let cat: ToolCategory = 'other';
  if (base) {
    if (READ_TOOLS.has(base)) cat = 'read';
    else if (EDIT_TOOLS.has(base)) cat = 'edit';
    else if (RUN_TOOLS.has(base)) cat = 'run';
    else if (SEARCH_TOOLS.has(base)) cat = 'search';
    else if (base.includes('read') || base.includes('view_file') || base.includes('list_dir')) cat = 'read';
    else if (base.includes('edit') || base.includes('write') || base.includes('patch')) cat = 'edit';
    else if (base.includes('bash') || base.includes('shell') || base.includes('exec') || base.includes('command')) cat = 'run';
    else if (base.includes('grep') || base.includes('search') || base.includes('glob') || base.includes('find')) cat = 'search';
  }
  if (classifyToolCache.size >= TOOL_CACHE_MAX) classifyToolCache.clear();
  classifyToolCache.set(raw, cat);
  return cat;
}
export function summarizeToolCounts(tools?: string[]): ToolCategoryCounts {
  if (!tools || tools.length === 0) return EMPTY_TOOL_COUNTS;
  const cached = toolCountsCache.get(tools);
  if (cached && cached.len === tools.length) return cached.counts;
  const counts: ToolCategoryCounts = { read: 0, edit: 0, run: 0, search: 0, other: 0, total: 0 };
  for (let i = 0; i < tools.length; i += 1) {
    const raw = tools[i];
    if (!raw) continue;
    const trimmed = raw.charCodeAt(0) > 32 && raw.charCodeAt(raw.length - 1) > 32 ? raw : raw.trim();
    if (!trimmed) continue;
    const idx = trimmed.lastIndexOf('\u00d7');
    let name: string;
    let count: number;
    if (idx >= 0) {
      const n = Number.parseInt(trimmed.slice(idx + 1).trim(), 10);
      name = trimmed.slice(0, idx).trim();
      count = Number.isFinite(n) && n > 0 ? n : 1;
    } else {
      name = trimmed;
      count = 1;
    }
    if (!name || count <= 0) continue;
    const cat = classifyToolName(name);
    counts[cat] += count;
    counts.total += count;
  }
  toolCountsCache.set(tools, { len: tools.length, counts });
  return counts;
}
export function normalizeToolLabel(raw: string): string {
  const cached = normalizeLabelCache.get(raw);
  if (cached !== undefined) return cached;
  const normalized = isCleanToolLabel(raw) ? raw : raw.trim().replace(RE_WS_RUN, ' ');
  if (normalizeLabelCache.size >= TOOL_CACHE_MAX) normalizeLabelCache.clear();
  normalizeLabelCache.set(raw, normalized);
  return normalized;
}
const RE_FILE_PREFIX = /^file\s+/i;
const RE_SHELL_META = /[\s|;&><$'"`]/;
const MAX_TOOL_CHIP_PATH_CHARS = 36;
function extractPrimaryCommand(cmd: string): string {
  let quote = 0;
  let cut = -1;
  for (let i = 0; i < cmd.length; i += 1) {
    const c = cmd.charCodeAt(i);
    if (quote === 39) {
      if (c === 39) quote = 0;
      continue;
    }
    if (quote === 34) {
      if (c === 92 && i + 1 < cmd.length) {
        i += 1;
        continue;
      }
      if (c === 34) quote = 0;
      continue;
    }
    if (c === 39 || c === 34) {
      quote = c;
      continue;
    }
    if (c === 124 || c === 59 || c === 38) {
      cut = i;
      break;
    }
    if (c === 62) {
      cut = i > 1 && cmd.charCodeAt(i - 1) === 50 && cmd.charCodeAt(i - 2) <= 32 ? i - 1 : i;
      break;
    }
  }
  if (cut > 0) {
    const head = cmd.slice(0, cut).trim();
    if (head) return head;
  }
  return cmd;
}
export function formatToolChipLabel(raw: string): string {
  const cached = formatChipLabelCache.get(raw);
  if (cached !== undefined) return cached;
  const normalized = normalizeToolLabel(raw);
  if (!normalized) {
    if (formatChipLabelCache.size >= TOOL_CACHE_MAX) formatChipLabelCache.clear();
    formatChipLabelCache.set(raw, '');
    return '';
  }
  let body = normalized;
  let suffix = '';
  const mulIdx = normalized.lastIndexOf('\u00d7');
  if (mulIdx > 0) {
    const tail = normalized.slice(mulIdx + 1).trim();
    const n = Number.parseInt(tail, 10);
    if (Number.isFinite(n) && n > 0 && String(n) === tail) {
      body = normalized.slice(0, mulIdx).trim();
      suffix = ` \u00d7${n}`;
    }
  }
  const hasFilePrefix = RE_FILE_PREFIX.test(body);
  let treatedAsFile = false;
  if (hasFilePrefix) {
    const stripped = body.replace(RE_FILE_PREFIX, '').trim();
    if (stripped && (stripped.includes('/') || stripped.includes('\\') || stripped.startsWith('.') || stripped.startsWith('~') || /\.[A-Za-z0-9]{1,12}$/.test(stripped))) {
      body = stripped;
      treatedAsFile = true;
    }
  }
  let result: string;
  if (!treatedAsFile && RE_SHELL_META.test(body)) {
    result = `${extractPrimaryCommand(body)}${suffix}`;
  } else {
    if (body.includes('/') || body.includes('\\')) {
      const parts = body.replace(/\\/g, '/').split('/').filter((seg) => seg.length > 0 && seg !== '.' && seg !== '..');
      if (parts.length > 0) {
        const file = parts[parts.length - 1];
        if (parts.length >= 2) {
          const parentFile = `${parts[parts.length - 2]}/${file}`;
          body = parentFile.length <= MAX_TOOL_CHIP_PATH_CHARS ? parentFile : file;
        } else {
          body = file;
        }
      }
    }
    result = `${body}${suffix}`;
  }
  if (formatChipLabelCache.size >= TOOL_CACHE_MAX) formatChipLabelCache.clear();
  formatChipLabelCache.set(raw, result);
  return result;
}
const EMPTY_TOOL_CHIPS: string[] = [];
export function aggregateToolChips(steps: Array<{ tool: string; }>): string[] {
  if (steps.length === 0) return EMPTY_TOOL_CHIPS;
  const order: string[] = [];
  const counts: number[] = [];
  const indexByTool = new Map<string, number>();
  for (let i = 0; i < steps.length; i += 1) {
    const raw = steps[i].tool;
    if (!raw) continue;
    const tool = normalizeLabelCache.get(raw) ?? normalizeToolLabel(raw);
    if (!tool) continue;
    const idx = indexByTool.get(tool);
    if (idx === undefined) {
      indexByTool.set(tool, order.length);
      order.push(tool);
      counts.push(1);
    } else {
      counts[idx] += 1;
    }
  }
  for (let i = 0; i < order.length; i += 1) {
    const n = counts[i];
    if (n > 1) order[i] = `${order[i]} \u00d7${n}`;
  }
  return order;
} function capitalizeFirst(s: string): string { if (!s) return s; return s[0].toUpperCase() + s.slice(1); }
export function formatToolSummary(tools: string[] | undefined, t: (key: string, vars?: Record<string, string | number>) => string): string { const c = summarizeToolCounts(tools); if (c.total === 0) return ''; const parts: string[] = []; if (c.read > 0) { parts.push(c.read === 1 ? t('toolSummaryReadOne') : t('toolSummaryRead', { count: c.read })); } if (c.edit > 0) { parts.push(c.edit === 1 ? t('toolSummaryEditOne') : t('toolSummaryEdit', { count: c.edit })); } if (c.run > 0) { parts.push(c.run === 1 ? t('toolSummaryRunOne') : t('toolSummaryRun', { count: c.run })); } if (c.search > 0) { parts.push(c.search === 1 ? t('toolSummarySearchOne') : t('toolSummarySearch', { count: c.search })); } if (c.other > 0) { parts.push(c.other === 1 ? t('toolSummaryOtherOne') : t('toolSummaryOther', { count: c.other })); } return capitalizeFirst(parts.join(t('toolSummaryListSep'))); }
