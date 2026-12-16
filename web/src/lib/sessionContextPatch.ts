import type { SessionContextConfig } from '../types';

function isEmptyFieldValue(value: unknown): boolean {
  if (value === undefined || value === null || value === '') return true;
  if (Array.isArray(value)) return value.length === 0;
  if (typeof value === 'object') {
    return Object.keys(value as Record<string, unknown>).length === 0;
  }
  return false;
}

export function buildBotSessionContextPatch(
  existing: SessionContextConfig | null | undefined,
  parsedRecent: number | null,
): { sessionContext?: SessionContextConfig; clearSessionContext?: boolean } {
  const next: Record<string, unknown> = existing ? { ...existing } : {};
  if (parsedRecent === null) {
    delete next.recentMessages;
  } else {
    next.recentMessages = parsedRecent;
  }
  for (const key of Object.keys(next)) {
    if (isEmptyFieldValue(next[key])) {
      delete next[key];
    }
  }
  if (Object.keys(next).length === 0) {
    return { clearSessionContext: true };
  }
  return { sessionContext: next as SessionContextConfig };
}
