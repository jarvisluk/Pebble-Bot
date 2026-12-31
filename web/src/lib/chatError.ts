import type { LocalizedNotice } from '../types';
import { formatTaskReasonCode, localizeTaskReasonText } from './taskLocalizedNotice.ts';

export type ParsedChatErrorRoutineKind = 'failed' | 'auto_healed';
export type ParsedChatErrorTaskKind = 'failed' | 'cancelled';
export interface ParsedChatError { source?: string; code?: string; summary: string; raw: string; hasDetails: boolean; routineName?: string; routineKind?: ParsedChatErrorRoutineKind; taskKind?: ParsedChatErrorTaskKind; interruptedShutdown?: boolean; } const SUMMARY_MAX = 180; const EN_EXEC_PREFIX_RE = /^execution failed(?:\s*(\([^)\n]{1,120}\)))?\s*:\s*/i; const ZH_EXEC_PREFIX_RE = /^执行失败(?:\s*([（(][^）)\n]{1,120}[）)]))?[：:]\s*/; // i18n:allow-cjk
const ROUTINE_FAILED_PREFIX_RE = /^routine\s+"((?:[^"\\\n]|\\.)+)"\s+failed\s*:\s*/i;
const ROUTINE_AUTO_HEALED_PREFIX_RE = /^auto-healed\s+routine\s+"((?:[^"\\\n]|\\.)+)"\s+after\s+error\s*:\s*/i;
const TASK_FAILED_PREFIX_RE = /^task\s+failed\s*:\s*/i;
const TASK_CANCELLED_PREFIX_RE = /^task\s+cancelled\s*:\s*/i;
function unescapeQuotedRoutineName(raw: string): string {
  return raw.replace(/\\(["\\])/g, '$1').trim();
}
const HARNESS_PREFIX_RE = /^([a-z0-9_.-]+)\s+failed\s+for\s+bot\s+"[^"\n]+"\s*:\s*/i; const TRAILING_HTTP_RE = /\s*\((HTTP\s+[1-5]\d{2})(?:,\s*([^)\n]+))?\)\s*$/i; const INLINE_HTTP_RE = /\b(?:HTTP|status(?:\s+code)?)\s*:?\s*([45]\d{2})\b/i; const PHRASE_HTTP_RE = /\b([45]\d{2})\s+(?:Bad Request|Unauthorized|Forbidden|Not Found|Too Many Requests|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b/i; const GENERIC_FIRST_LINE_RE = /^(?:exit status \d+|process exited with code \d+|command failed|error:?)$/i; const SENTENCE_END_RE = /(?:\?\s+|!\s+|\.\s+(?=[A-Z\u4E00-\u9FFF])|[。？！])/; // i18n:allow-cjk
function extractJsonErrorMessage(text: string): string | undefined {
  const start = text.indexOf('{'); const end = text.lastIndexOf('}'); if (start < 0 || end <= start) return undefined; const slice = text.slice(start, end + 1); try { const parsed = JSON.parse(slice) as Record<string, unknown>; if (parsed && typeof parsed === 'object') { const errObj = parsed.error; if (errObj && typeof errObj === 'object' && typeof (errObj as Record<string, unknown>).message === 'string') { const m = String((errObj as Record<string, unknown>).message).trim(); if (m) return m; } if (typeof errObj === 'string' && errObj.trim()) return errObj.trim(); if (typeof parsed.message === 'string' && parsed.message.trim()) return parsed.message.trim(); if (typeof parsed.detail === 'string' && parsed.detail.trim()) return parsed.detail.trim(); if (typeof parsed.error_description === 'string' && parsed.error_description.trim()) { return parsed.error_description.trim(); } } } catch { const m = /"message"\s*:\s*"((?:[^"\\]|\\.)+)"/.exec(slice); if (m && m[1]) { const unescaped = m[1].replace(/\\"/g, '"').replace(/\\n/g, ' ').trim(); if (unescaped.length >= 4) return unescaped; } }
  return undefined;
}
function shortenSingleLine(text: string): { summary: string; truncated: boolean; } {
  const normalized = text.replace(/\s+/g, ' ').trim(); if (normalized.length <= SUMMARY_MAX) { return { summary: normalized, truncated: false }; } const windowText = normalized.slice(0, SUMMARY_MAX + 2); let searchOffset = 0; while (searchOffset < windowText.length) { const sub = windowText.slice(searchOffset); const m = SENTENCE_END_RE.exec(sub); if (!m || m.index === undefined) break; const punctEnd = searchOffset + m.index + m[0].trimEnd().length; if (punctEnd >= 24 && punctEnd <= SUMMARY_MAX) { return { summary: normalized.slice(0, punctEnd).trim(), truncated: true }; } searchOffset += m.index + Math.max(1, m[0].length); } const semiIdx = normalized.indexOf('; '); if (semiIdx >= 32 && semiIdx <= SUMMARY_MAX) { return { summary: `${normalized.slice(0, semiIdx).trim()}…`, truncated: true }; } const spaceIdx = normalized.lastIndexOf(' ', SUMMARY_MAX); if (spaceIdx >= 120) { return { summary: `${normalized.slice(0, spaceIdx).trim()}…`, truncated: true }; } return { summary: `${normalized.slice(0, SUMMARY_MAX).trim()}…`, truncated: true };
}
const CHAT_ERROR_CACHE_MAX = 128;
const CHAT_ERROR_CACHE_MAX_LEN = 4096;
const chatErrorCache = new Map<string, ParsedChatError>();
export function parseChatError(input: string): ParsedChatError {
  const raw = String(input || '').trim(); if (!raw) { return { summary: '', raw: '', hasDetails: false }; }
  const canCache = raw.length <= CHAT_ERROR_CACHE_MAX_LEN;
  if (canCache) {
    const hit = chatErrorCache.get(raw);
    if (hit !== undefined) return hit;
  }
  let rest = raw; let strippedContext = false; let routineName: string | undefined; let routineKind: ParsedChatErrorRoutineKind | undefined; let taskKind: ParsedChatErrorTaskKind | undefined;
  const firstChar = rest.charCodeAt(0);
  if (firstChar === 82 || firstChar === 114) {
    const rtFailed = ROUTINE_FAILED_PREFIX_RE.exec(rest);
    if (rtFailed) {
      const name = unescapeQuotedRoutineName(rtFailed[1]);
      if (name) {
        routineName = name;
        routineKind = 'failed';
        rest = rest.slice(rtFailed[0].length).trim();
      }
    }
  } else if (firstChar === 65 || firstChar === 97) {
    const rtHealed = ROUTINE_AUTO_HEALED_PREFIX_RE.exec(rest);
    if (rtHealed) {
      const name = unescapeQuotedRoutineName(rtHealed[1]);
      if (name) {
        routineName = name;
        routineKind = 'auto_healed';
        rest = rest.slice(rtHealed[0].length).trim();
      }
    }
  } else if (firstChar === 84 || firstChar === 116) {
    const tf = TASK_FAILED_PREFIX_RE.exec(rest);
    if (tf) {
      taskKind = 'failed';
      rest = rest.slice(tf[0].length).trim();
    } else {
      const tc = TASK_CANCELLED_PREFIX_RE.exec(rest);
      if (tc) {
        taskKind = 'cancelled';
        rest = rest.slice(tc[0].length).trim();
      }
    }
  }
  const enExec = EN_EXEC_PREFIX_RE.exec(rest); if (enExec) { if (enExec[1]) strippedContext = true; rest = rest.slice(enExec[0].length).trim(); } else { const zhExec = ZH_EXEC_PREFIX_RE.exec(rest); if (zhExec) { if (zhExec[1]) strippedContext = true; rest = rest.slice(zhExec[0].length).trim(); } } let source: string | undefined; const harnessMatch = HARNESS_PREFIX_RE.exec(rest); if (harnessMatch) { source = harnessMatch[1].toLowerCase(); rest = rest.slice(harnessMatch[0].length).trim(); } let code: string | undefined; let hadTrailingSubcode = false; const trailingHttp = TRAILING_HTTP_RE.exec(rest);
  if (trailingHttp) { code = trailingHttp[1].replace(/\s+/g, ' ').toUpperCase(); if (trailingHttp[2] && trailingHttp[2].trim()) { hadTrailingSubcode = true; } const stripped = rest.slice(0, trailingHttp.index).trim(); if (stripped) { rest = stripped; } } else { const inlineHttp = INLINE_HTTP_RE.exec(rest) || PHRASE_HTTP_RE.exec(rest); if (inlineHttp && inlineHttp[1]) { code = `HTTP ${inlineHttp[1]}`; } } let candidate = rest; let transformed = false; const jsonMsg = extractJsonErrorMessage(candidate); if (jsonMsg) { candidate = jsonMsg; transformed = true; } const lines = candidate .split(/\r?\n/) .map((line) => line.trim()) .filter(Boolean); if (lines.length > 1) { transformed = true; if (GENERIC_FIRST_LINE_RE.test(lines[0])) { candidate = lines.find((line, idx) => idx > 0 && !line.startsWith('at ')) || lines[1]; } else { candidate = lines[0]; } } else if (lines.length === 1) { candidate = lines[0]; } const shortened = shortenSingleLine(candidate); if (shortened.truncated) { transformed = true; } const summary = shortened.summary || raw; const interruptedShutdown = summary.toLowerCase() === 'interrupted by hub shutdown'; const hasDetails = transformed || raw.includes('\n') || strippedContext || hadTrailingSubcode;
  const result: ParsedChatError = { source, code, summary, raw, hasDetails, ...(routineName ? { routineName, routineKind } : {}), ...(taskKind ? { taskKind } : {}), ...(interruptedShutdown ? { interruptedShutdown: true } : {}) };
  if (canCache) {
    if (chatErrorCache.size >= CHAT_ERROR_CACHE_MAX) {
      const oldest = chatErrorCache.keys().next().value;
      if (oldest !== undefined) chatErrorCache.delete(oldest);
    }
    chatErrorCache.set(raw, result);
  }
  return result;
}
export type ChatErrorTranslator = (key: string, vars?: Record<string, string | number>) => string;
export function formatChatErrorTitle(parsed: ParsedChatError, t: ChatErrorTranslator, notice?: LocalizedNotice | null): string {
  if (notice?.code === 'routine_failed' && notice.params?.name) {
    return t('chatErrorRoutineFailedTitle', { name: notice.params.name });
  }
  if (notice?.code === 'task_failed' || parsed.taskKind === 'failed') {
    return t('chatErrorTaskFailedTitle');
  }
  if (notice?.code === 'task_cancelled' || parsed.taskKind === 'cancelled') {
    return t('chatErrorTaskCancelledTitle');
  }
  if (parsed.routineName && parsed.routineKind === 'failed') {
    return t('chatErrorRoutineFailedTitle', { name: parsed.routineName });
  }
  if (parsed.routineName && parsed.routineKind === 'auto_healed') {
    return t('chatErrorRoutineAutoHealedTitle', { name: parsed.routineName });
  }
  return t('chatErrorTitle');
}
export function formatChatErrorPill(parsed: ParsedChatError, t: ChatErrorTranslator, notice?: LocalizedNotice | null): string {
  if (notice?.code === 'execution_interrupted_shutdown' || parsed.interruptedShutdown) {
    return t('chatErrorInterruptedShutdown');
  }
  if (notice?.code === 'routine_failed' && notice.params?.name) {
    const sum = parsed.summary || notice.params.detail || '';
    return sum
      ? t('chatErrorRoutineFailed', { name: notice.params.name, summary: sum })
      : t('chatErrorRoutineFailedTitle', { name: notice.params.name });
  }
  if (notice?.code === 'task_failed' || parsed.taskKind === 'failed') {
    const reason = (notice?.params?.reasonCode ? formatTaskReasonCode(notice.params.reasonCode, notice.params, t) : null) || localizeTaskReasonText(parsed.summary, t);
    return reason ? t('chatErrorTaskFailed', { summary: reason }) : t('chatErrorTaskFailedTitle');
  }
  if (notice?.code === 'task_cancelled' || parsed.taskKind === 'cancelled') {
    const reason = (notice?.params?.reasonCode ? formatTaskReasonCode(notice.params.reasonCode, notice.params, t) : null) || localizeTaskReasonText(parsed.summary, t);
    return reason ? t('chatErrorTaskCancelled', { summary: reason }) : t('chatErrorTaskCancelledTitle');
  }
  if (parsed.routineName && parsed.routineKind === 'failed') {
    return parsed.summary
      ? t('chatErrorRoutineFailed', { name: parsed.routineName, summary: parsed.summary })
      : t('chatErrorRoutineFailedTitle', { name: parsed.routineName });
  }
  if (parsed.routineName && parsed.routineKind === 'auto_healed') {
    return parsed.summary
      ? t('chatErrorRoutineAutoHealed', { name: parsed.routineName, summary: parsed.summary })
      : t('chatErrorRoutineAutoHealedTitle', { name: parsed.routineName });
  }
  return localizeTaskReasonText(parsed.summary, t) || t('chatErrorTitle');
}
export function localizeRoutineReceiptText(text: string, t: ChatErrorTranslator): string {
  const trimmed = String(text || '').trim();
  if (!trimmed || (trimmed.charCodeAt(0) !== 65 && trimmed.charCodeAt(0) !== 97)) return text;
  const parsed = parseChatError(trimmed);
  if (parsed.routineKind === 'auto_healed' && parsed.routineName) {
    return formatChatErrorPill(parsed, t);
  }
  return text;
}
