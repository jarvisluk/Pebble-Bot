import { highlightCodeHtml } from './syntaxHighlight.ts';

export function highlightCodeForMarkdown(code: string, lang?: string): string {
  return highlightCodeHtml(code, lang);
}

export function onSyntaxHighlighterReady(_cb: () => void): void {
  // Node/test environment loads syntaxHighlight synchronously.
}

export function getSyntaxHighlighterVersion(): number {
  return 1;
}

export function subscribeSyntaxHighlighter(_listener: () => void): () => void {
  return () => {};
}
