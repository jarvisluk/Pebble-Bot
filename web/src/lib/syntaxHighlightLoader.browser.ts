type HighlightFn = (code: string, lang?: string) => string;

let highlighter: HighlightFn | null = null;
let loadPromise: Promise<void> | null = null;
let version = 0;
const readyCallbacks = new Set<() => void>();
const listeners = new Set<() => void>();

function escapeHtmlFallback(raw: string): string {
  const len = raw.length;
  let out = '';
  let last = 0;
  for (let i = 0; i < len; i += 1) {
    const c = raw.charCodeAt(i);
    let rep: string;
    if (c === 38) rep = '&amp;';
    else if (c === 60) rep = '&lt;';
    else if (c === 62) rep = '&gt;';
    else if (c === 34) rep = '&quot;';
    else if (c === 39) rep = '&#39;';
    else continue;
    if (i > last) out += raw.slice(last, i);
    out += rep;
    last = i + 1;
  }
  if (last === 0) return raw;
  if (last < len) out += raw.slice(last);
  return out;
}

function ensureSyntaxHighlighterLoaded(): void {
  if (highlighter || loadPromise) return;
  loadPromise = import('./syntaxHighlight.ts')
    .then((m) => {
      highlighter = m.highlightCodeHtml;
      version += 1;
      for (const cb of readyCallbacks) cb();
      for (const listener of listeners) listener();
    })
    .catch(() => {
      loadPromise = null;
    });
}

export function highlightCodeForMarkdown(code: string, lang?: string): string {
  if (highlighter) {
    return highlighter(code, lang);
  }
  ensureSyntaxHighlighterLoaded();
  return escapeHtmlFallback(code);
}

export function onSyntaxHighlighterReady(cb: () => void): void {
  readyCallbacks.add(cb);
}

export function getSyntaxHighlighterVersion(): number {
  return version;
}

export function subscribeSyntaxHighlighter(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
