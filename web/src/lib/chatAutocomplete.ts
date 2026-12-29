import type { SlashCommandItem } from '../types';

export interface AcContext {
  kind: 'slash' | 'mention';
  query: string;
  start: number;
  end: number;
}

export const IMMEDIATE_NO_ARG_COMMANDS: ReadonlySet<string> = new Set([
  'status',
  'bots',
  'reset',
  'compact',
  'clear',
  'new',
  'cost',
  'context',
]);

export const IMMEDIATE_HUB_SLASH_COMMANDS: ReadonlySet<string> = new Set([
  'status',
  'new',
  'reset',
  'clear',
  'bots',
  'mode',
  'project',
  'ripple',
]);

/**
 * Returns true when `draft` invokes a Hub-level slash command that executes immediately
 * even while the bot is busy (rather than being queued behind the active turn).
 */
export function isImmediateSlashCommand(draft: string): boolean {
  const trimmed = draft.trimStart();
  if (!trimmed.startsWith('/')) return false;
  let end = 1;
  while (end < trimmed.length && !isWhitespaceCode(trimmed.charCodeAt(end))) {
    end += 1;
  }
  if (end <= 1) return false;
  const cmd = trimmed.slice(1, end).toLowerCase();
  if (cmd === 'new') {
    return trimmed.slice(end).trim().length === 0;
  }
  return IMMEDIATE_HUB_SLASH_COMMANDS.has(cmd);
}

function isWhitespaceCode(code: number): boolean {
  return (
    code === 32 ||
    code === 9 ||
    code === 10 ||
    code === 13 ||
    code === 11 ||
    code === 12 ||
    code === 0xa0 ||
    code === 0x3000 ||
    (code >= 0x2000 && code <= 0x200a) ||
    code === 0x2028 ||
    code === 0x2029 ||
    code === 0xfeff
  );
}

export const MAX_AUTOCOMPLETE_SCAN_CHARS = 256;

/**
 * Resolve active slash-command or @mention autocomplete context at `cursorPos`
 * without allocating a prefix slice of the entire draft or running regexes.
 */
export function resolveAutocompleteContext(draft: string, cursorPos: number): AcContext | null {
  const len = draft.length;
  const end = cursorPos < len ? cursorPos : len;
  if (end <= 0) return null;

  // Slash command: entire prefix [0, end) starts with '/' and contains no whitespace.
  if (draft.charCodeAt(0) === 47 && end <= MAX_AUTOCOMPLETE_SCAN_CHARS) {
    let hasWs = false;
    for (let i = 1; i < end; i += 1) {
      if (isWhitespaceCode(draft.charCodeAt(i))) {
        hasWs = true;
        break;
      }
    }
    if (!hasWs) {
      return { kind: 'slash', query: draft.slice(1, end), start: 0, end };
    }
  }

  // Mention: scan backward from cursor (capped at MAX_AUTOCOMPLETE_SCAN_CHARS) until whitespace or '@'.
  const minIndex = Math.max(0, end - MAX_AUTOCOMPLETE_SCAN_CHARS);
  for (let i = end - 1; i >= minIndex; i -= 1) {
    const code = draft.charCodeAt(i);
    if (isWhitespaceCode(code)) {
      return null;
    }
    if (code === 64) {
      // '@' must be at start of draft or immediately preceded by whitespace.
      if (i === 0 || isWhitespaceCode(draft.charCodeAt(i - 1))) {
        return { kind: 'mention', query: draft.slice(i + 1, end), start: i, end };
      }
      // Continue scanning only if another '@' cannot precede without whitespace;
      // since /(?:^|\s)@([^\s]*)$/ matches the first '@' after whitespace,
      // an '@' with non-whitespace before it still allows an earlier '@' in the same token.
    }
  }
  return null;
}

interface IndexedSlashCommand {
  item: SlashCommandItem;
  nameLower: string;
  descLower: string;
}

const slashCommandIndexCache = new WeakMap<SlashCommandItem[], IndexedSlashCommand[]>();

function getIndexedSlashCommands(commands: SlashCommandItem[]): IndexedSlashCommand[] {
  let indexed = slashCommandIndexCache.get(commands);
  if (!indexed) {
    indexed = new Array<IndexedSlashCommand>(commands.length);
    for (let i = 0; i < commands.length; i += 1) {
      const item = commands[i];
      indexed[i] = {
        item,
        nameLower: item.name.toLowerCase(),
        descLower: item.description ? item.description.toLowerCase() : '',
      };
    }
    slashCommandIndexCache.set(commands, indexed);
  }
  return indexed;
}

export function filterSlashCommands(commands: SlashCommandItem[], query: string): SlashCommandItem[] {
  if (commands.length === 0) return commands;
  if (!query) return commands;
  const q = query.toLowerCase();
  const indexed = getIndexedSlashCommands(commands);
  const out: SlashCommandItem[] = [];
  for (let i = 0; i < indexed.length; i += 1) {
    const entry = indexed[i];
    if (entry.nameLower.includes(q) || (entry.descLower && entry.descLower.includes(q))) {
      out.push(entry.item);
    }
  }
  return out;
}
