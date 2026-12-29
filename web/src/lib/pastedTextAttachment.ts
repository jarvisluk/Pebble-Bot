export const PASTE_TO_ATTACHMENT_THRESHOLD = 4000;
export const COMPOSER_REVERT_MAX_CHARS = 24000;
export const COMPOSER_COMBINED_PASTE_MIN_CHARS = 200;
export const MAX_TEXT_PREVIEW_CHARS = 200000;
export const MAX_TEXT_ATTACHMENT_BYTES = 50 * 1024 * 1024;

export type PastedTextFormat = 'md' | 'txt';

const FORMAT_SCAN_MAX_CHARS = 16000;
const FORMAT_SCAN_MAX_LINES = 200;

const FRONTMATTER_KV_RE = /^[A-Za-z0-9_.-]+\s*:/;
const FENCE_OPEN_RE = /^\s{0,3}(`{3,}|~{3,})([^\r\n]*)$/;
const ATX_HEADING_RE = /^\s{0,3}#{1,6}\s+\S/;
const ATX_HEADING_CAPTURE_RE = /^\s{0,3}#{1,6}\s+(.+)$/;
const TABLE_DELIM_RE = /^\s*\|?\s*:?-{3,}:?\s*(?:\|\s*:?-{3,}:?\s*)+\|?\s*$/;
const TABLE_SINGLE_COL_DELIM_RE = /^\s*\|\s*:?-{3,}:?\s*\|\s*$/;
const MD_LINK_RE = /!?\[[^\]\r\n]{1,200}\]\((?:https?:\/\/|mailto:|\/|\.|#)[^)\s\r\n]+\)/g;
const TASK_LIST_RE = /^\s*[-*+]\s+\[[ xX]\]\s+\S/;
const LIST_LINE_RE = /^\s*(?:[-*+]|\d{1,3}[.)])\s+\S/;
const BLOCKQUOTE_RE = /^\s*>\s+\S/;
const INLINE_EMPH_OR_CODE_RE = /\*\*[^*\r\n]{1,120}\*\*|`[^`\r\n]{1,120}`/g;
const LOG_LINE_RE =
  /^\s*(?:\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}|\[?(?:INFO|WARN|ERROR|DEBUG|TRACE|FATAL)\]?(?:[\s:\]|-]|$)|\s*at\s+\S+\()/;

const HTML_EXT_RE = /\.(?:html|htm|xhtml)$/i;
const MD_EXT_RE = /\.(?:md|markdown|mdx)$/i;
const PREVIEWABLE_TEXT_EXT_RE =
  /\.(?:txt|md|markdown|mdx|log|json|jsonl|ndjson|yaml|yml|toml|xml|csv|tsv|ini|conf|cfg|env|properties|sql|sh|bash|zsh|fish|ps1|py|js|mjs|cjs|ts|tsx|jsx|go|rs|java|kt|kts|swift|c|h|cc|cpp|cxx|hpp|cs|rb|php|css|scss|less|diff|patch|graphql|gql|proto|dockerfile|makefile|gitignore|editorconfig)$/i;

const PREVIEWABLE_APP_MIMES = new Set([
  'application/json',
  'application/ld+json',
  'application/xml',
  'application/yaml',
  'application/x-yaml',
  'application/toml',
  'application/javascript',
  'application/x-javascript',
  'application/typescript',
  'application/sql',
  'application/x-sh',
]);

function hasNonWhitespaceChars(text: string): boolean {
  for (let i = 0; i < text.length; i += 1) {
    const c = text.charCodeAt(i);
    if (c > 32 && c !== 0xa0 && c !== 0xfeff && c !== 0x3000) {
      return true;
    }
  }
  return text.trim().length > 0;
}

export function shouldConvertPastedTextToAttachment(
  pastedText: string,
  currentDraftLength = 0,
): boolean {
  if (!pastedText || !hasNonWhitespaceChars(pastedText)) return false;
  if (pastedText.length >= PASTE_TO_ATTACHMENT_THRESHOLD) return true;
  if (
    currentDraftLength + pastedText.length > COMPOSER_REVERT_MAX_CHARS &&
    pastedText.length >= COMPOSER_COMBINED_PASTE_MIN_CHARS
  ) {
    return true;
  }
  return false;
}

export function countTextLines(text: string): number {
  if (!text) return 0;
  let lines = 1;
  let idx = text.indexOf('\n');
  while (idx !== -1) {
    lines += 1;
    idx = text.indexOf('\n', idx + 1);
  }
  return lines;
}

export function formatCompactCharCount(count: number): string {
  const safe = Number.isFinite(count) && count > 0 ? Math.floor(count) : 0;
  if (safe < 1000) return String(safe);
  if (safe < 10000) {
    const val = (safe / 1000).toFixed(1).replace(/\.0$/, '');
    return `${val}K`;
  }
  if (safe < 1_000_000) {
    return `${Math.round(safe / 1000)}K`;
  }
  const val = (safe / 1_000_000).toFixed(1).replace(/\.0$/, '');
  return `${val}M`;
}

export function mimeTypeForPastedTextExt(ext: PastedTextFormat): string {
  return ext === 'md' ? 'text/markdown; charset=utf-8' : 'text/plain; charset=utf-8';
}

export function detectPastedTextFormat(text: string): PastedTextFormat {
  if (!text) return 'txt';
  const sample = text.length > FORMAT_SCAN_MAX_CHARS ? text.slice(0, FORMAT_SCAN_MAX_CHARS) : text;
  const lines = sample.split(/\r?\n/, FORMAT_SCAN_MAX_LINES);

  // Strip optional UTF-8 BOM from first line for checks.
  if (lines.length > 0 && lines[0].charCodeAt(0) === 0xfeff) {
    lines[0] = lines[0].slice(1);
  }

  let startIdx = 0;
  let hasYamlFrontmatter = false;
  if (lines.length >= 3 && lines[0].trim() === '---') {
    let sawKv = false;
    for (let i = 1; i < lines.length; i += 1) {
      const trimmed = lines[i].trim();
      if (trimmed === '---' || trimmed === '...') {
        if (sawKv) {
          hasYamlFrontmatter = true;
          startIdx = i + 1;
        }
        break;
      }
      if (FRONTMATTER_KV_RE.test(lines[i])) {
        sawKv = true;
      }
    }
  }

  let inFence = false;
  let fenceChar = '';
  let fenceLen = 0;
  let hasClosedOrLangFence = false;
  let hasAnyFence = false;

  let headingCount = 0;
  let hasTable = false;
  let linkCount = 0;
  let hasTaskList = false;
  let listLineCount = 0;
  let blockquoteCount = 0;
  let inlineCount = 0;

  let nonEmptyCount = 0;
  let logLineCount = 0;

  for (let i = startIdx; i < lines.length; i += 1) {
    const line = lines[i];
    const trimmed = line.trim();
    if (trimmed.length > 0) {
      nonEmptyCount += 1;
      if (LOG_LINE_RE.test(line)) {
        logLineCount += 1;
      }
    }

    const firstCode = trimmed.length > 0 ? trimmed.charCodeAt(0) : 0;
    if (inFence) {
      if (firstCode === 96 || firstCode === 126) {
        const closeMatch = FENCE_OPEN_RE.exec(line);
        if (
          closeMatch &&
          closeMatch[1][0] === fenceChar &&
          closeMatch[1].length >= fenceLen &&
          closeMatch[2].trim().length === 0
        ) {
          inFence = false;
          hasClosedOrLangFence = true;
        }
      }
      continue;
    }

    if (firstCode === 96 || firstCode === 126) {
      const openMatch = FENCE_OPEN_RE.exec(line);
      if (openMatch) {
        const marker = openMatch[1];
        const info = openMatch[2].trim();
        // Backtick fences cannot have backticks in the info string.
        if (marker[0] !== '`' || !info.includes('`')) {
          inFence = true;
          fenceChar = marker[0];
          fenceLen = marker.length;
          hasAnyFence = true;
          if (info.length > 0) {
            hasClosedOrLangFence = true;
          }
          continue;
        }
      }
    }

    if (trimmed.length === 0) continue;

    if (firstCode === 35 && ATX_HEADING_RE.test(line)) {
      headingCount += 1;
    }

    if (
      !hasTable &&
      i > startIdx &&
      lines[i - 1].includes('|') &&
      trimmed.includes('---') &&
      (TABLE_DELIM_RE.test(line) || TABLE_SINGLE_COL_DELIM_RE.test(line))
    ) {
      hasTable = true;
    }

    if (
      (firstCode === 45 || firstCode === 42 || firstCode === 43) &&
      trimmed.includes('[') &&
      TASK_LIST_RE.test(line)
    ) {
      hasTaskList = true;
    }

    if (
      (firstCode === 45 ||
        firstCode === 42 ||
        firstCode === 43 ||
        (firstCode >= 48 && firstCode <= 57)) &&
      LIST_LINE_RE.test(line)
    ) {
      listLineCount += 1;
    }

    if (firstCode === 62 && BLOCKQUOTE_RE.test(line)) {
      blockquoteCount += 1;
    }

    if (linkCount < 2 && trimmed.includes('](')) {
      MD_LINK_RE.lastIndex = 0;
      while (MD_LINK_RE.exec(line) !== null) {
        linkCount += 1;
        if (linkCount >= 2) break;
      }
    }

    if (inlineCount < 2 && (trimmed.includes('**') || trimmed.includes('`'))) {
      INLINE_EMPH_OR_CODE_RE.lastIndex = 0;
      while (INLINE_EMPH_OR_CODE_RE.exec(line) !== null) {
        inlineCount += 1;
        if (inlineCount >= 2) break;
      }
    }
  }

  let score = 0;
  if (hasYamlFrontmatter) score += 3;
  if (hasClosedOrLangFence) score += 3;
  else if (hasAnyFence) score += 2;
  if (headingCount >= 2) score += 3;
  else if (headingCount === 1) score += 2;
  if (hasTable) score += 3;
  if (linkCount >= 2) score += 3;
  else if (linkCount === 1) score += 2;
  if (hasTaskList) score += 2;
  if (listLineCount >= 3) score += 1;
  if (inlineCount >= 2) score += 1;
  if (blockquoteCount >= 2 || (blockquoteCount >= 1 && score > 0)) score += 1;

  // Negative guard for JSON / XML / HTML / timestamped or level-prefixed logs.
  const trimmedHead = sample.trimStart();
  const lowerHead = trimmedHead.slice(0, 16).toLowerCase();
  const looksLikeJson = trimmedHead.startsWith('{') || trimmedHead.startsWith('[');
  const looksLikeXmlOrHtml =
    lowerHead.startsWith('<?xml') ||
    lowerHead.startsWith('<html') ||
    lowerHead.startsWith('<!doctype');
  const looksLikeLogs = nonEmptyCount >= 3 && logLineCount / nonEmptyCount >= 0.4;

  if (looksLikeJson || looksLikeXmlOrHtml || looksLikeLogs) {
    const hasStrongMdOverride = ((hasAnyFence && headingCount > 0) || hasTable) && score >= 5;
    return hasStrongMdOverride ? 'md' : 'txt';
  }

  return score >= 3 ? 'md' : 'txt';
}

function stripInlineMarkdown(raw: string): string {
  return raw
    .replace(/\s+#+\s*$/, '')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/(\*\*|__|~~)(.*?)\1/g, '$2')
    .replace(/(\*|_)(.*?)\1/g, '$2');
}

function sanitizeFileSlug(raw: string, maxLen = 36): string {
  const cleaned = stripInlineMarkdown(raw)
    .replace(/[/\\:*?"<>|\u0000-\u001f\u007f]/g, ' ')
    .trim()
    .replace(/[\s-]+/g, '-')
    .replace(/^[.-]+|[.-]+$/g, '');
  const chars = Array.from(cleaned);
  const capped = chars.length > maxLen ? chars.slice(0, maxLen).join('') : cleaned;
  return capped.replace(/^[.-]+|[.-]+$/g, '');
}

function formatLocalHHMMSS(now: Date): string {
  const hh = String(now.getHours()).padStart(2, '0');
  const mm = String(now.getMinutes()).padStart(2, '0');
  const ss = String(now.getSeconds()).padStart(2, '0');
  return `${hh}${mm}${ss}`;
}

function extractHeadingSlug(text: string): string {
  const sample = text.length > 4096 ? text.slice(0, 4096) : text;
  const lines = sample.split(/\r?\n/);
  let nonEmptySeen = 0;
  for (let i = 0; i < lines.length && nonEmptySeen < 10; i += 1) {
    const line = i === 0 && lines[i].charCodeAt(0) === 0xfeff ? lines[i].slice(1) : lines[i];
    if (!line.trim()) continue;
    nonEmptySeen += 1;
    const m = ATX_HEADING_CAPTURE_RE.exec(line);
    if (m && m[1]) {
      const slug = sanitizeFileSlug(m[1], 36);
      if (slug.length >= 2) return slug;
    }
  }
  return '';
}

export function buildPastedTextFileName(
  text: string,
  ext: PastedTextFormat,
  existingNames?: Iterable<string>,
  now: Date = new Date(),
): string {
  let base = '';
  if (ext === 'md') {
    base = extractHeadingSlug(text);
  }
  if (!base) {
    const stamp = formatLocalHHMMSS(now);
    base = ext === 'md' ? `pasted-note-${stamp}` : `pasted-text-${stamp}`;
  }

  const used = new Set<string>();
  if (existingNames) {
    for (const name of existingNames) {
      if (name) used.add(name.toLowerCase());
    }
  }

  let candidate = `${base}.${ext}`;
  if (!used.has(candidate.toLowerCase())) {
    return candidate;
  }
  let suffix = 2;
  while (used.has(`${base}-${suffix}.${ext}`.toLowerCase())) {
    suffix += 1;
  }
  candidate = `${base}-${suffix}.${ext}`;
  return candidate;
}

export interface AttachmentLike {
  name?: string;
  mimeType?: string;
  url?: string;
  kind?: string;
}

export function isMarkdownAttachment(media: AttachmentLike): boolean {
  const mimeBase = (media.mimeType || '').split(';')[0].trim().toLowerCase();
  if (mimeBase === 'text/markdown' || mimeBase === 'text/x-markdown') return true;
  const name = (media.name || '').trim();
  if (MD_EXT_RE.test(name)) return true;
  const urlPath = (media.url || '').split('?')[0].trim();
  return MD_EXT_RE.test(urlPath);
}

export function isPreviewableTextAttachment(media: AttachmentLike): boolean {
  if (!media) return false;
  if (media.kind === 'image') return false;
  const mimeBase = (media.mimeType || '').split(';')[0].trim().toLowerCase();
  if (mimeBase.startsWith('image/')) return false;
  if (mimeBase === 'text/html' || mimeBase === 'application/xhtml+xml') return false;

  const name = (media.name || '').trim();
  const urlPath = (media.url || '').split('?')[0].trim();
  if (HTML_EXT_RE.test(name) || HTML_EXT_RE.test(urlPath)) return false;

  if (mimeBase.startsWith('text/')) return true;
  if (PREVIEWABLE_APP_MIMES.has(mimeBase)) return true;
  if (mimeBase.endsWith('+json') || mimeBase.endsWith('+xml')) return true;
  if (PREVIEWABLE_TEXT_EXT_RE.test(name) || PREVIEWABLE_TEXT_EXT_RE.test(urlPath)) return true;
  return false;
}

export function getTextAttachmentBadgeLabel(name?: string, mimeType?: string): 'MD' | 'TXT' {
  return isMarkdownAttachment({ name, mimeType }) ? 'MD' : 'TXT';
}

export interface RevertCheckResult {
  allowed: boolean;
  totalChars: number;
  limit: number;
}

export function canRevertPastedTextToDraft(
  pastedText: string | undefined,
  currentDraftLength: number,
): RevertCheckResult {
  const textLen = pastedText ? pastedText.length : 0;
  const safeDraftLen = currentDraftLength > 0 ? currentDraftLength : 0;
  const totalChars = safeDraftLen + textLen;
  return {
    allowed: textLen > 0 && totalChars <= COMPOSER_REVERT_MAX_CHARS,
    totalChars,
    limit: COMPOSER_REVERT_MAX_CHARS,
  };
}

export function mergeRevertedTextIntoDraft(currentDraft: string, revertedText: string): string {
  if (!currentDraft) return revertedText;
  if (!revertedText) return currentDraft;
  if (currentDraft.endsWith('\n\n')) return `${currentDraft}${revertedText}`;
  if (currentDraft.endsWith('\n')) return `${currentDraft}\n${revertedText}`;
  return `${currentDraft}\n\n${revertedText}`;
}
