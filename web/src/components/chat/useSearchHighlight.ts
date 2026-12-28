import { useEffect, useRef } from 'react';
import { buildCaseFoldMap } from '../../lib/chatSearch.ts';
const HIGHLIGHT_NAME = 'chat-search';
const MAX_RANGES = 400;
const SKIP_SELECTOR = '.stamp, .foot, .code-h, .agent-reply-tool, .ctx-rot-divider';
interface HighlightRegistryLike { set(name: string, value: unknown): void; delete(name: string): void; }
function registry(): HighlightRegistryLike | null { const css = (globalThis as { CSS?: { highlights?: HighlightRegistryLike; } }).CSS; const Ctor = (globalThis as { Highlight?: unknown; }).Highlight; return css?.highlights && typeof Ctor === 'function' ? css.highlights : null; }
const SHOW_ELEMENT_OR_TEXT = 5; // NodeFilter.SHOW_ELEMENT (1) | NodeFilter.SHOW_TEXT (4)
const FILTER_ACCEPT = 1;
const FILTER_REJECT = 2;
const FILTER_SKIP = 3;

export interface SearchHighlightSpan<TNode = Node> {
  node: TNode;
  start: number;
  end: number;
}

const lowerTextCache = new WeakMap<Node, { raw: string; lower: string }>();

function getLowerText(node: Node, raw: string): string {
  const cached = lowerTextCache.get(node);
  if (cached && cached.raw === raw) return cached.lower;
  const lower = raw.toLowerCase();
  lowerTextCache.set(node, { raw, lower });
  return lower;
}

export function collectSearchHighlightSpans(
  root: Node,
  normalizedQuery: string,
  maxRanges = MAX_RANGES,
  doc: Pick<Document, 'createTreeWalker'> = document
): SearchHighlightSpan<Node>[] {
  const qLen = normalizedQuery.length;
  if (qLen === 0 || maxRanges <= 0) return [];
  const matches: Array<{ node: Node; raw: string; lower: string; firstIdx: number }> = [];
  const walker = doc.createTreeWalker(root, SHOW_ELEMENT_OR_TEXT, {
    acceptNode(node: Node): number {
      if (node.nodeType === 1) {
        return (node as Element).matches(SKIP_SELECTOR) ? FILTER_REJECT : FILTER_SKIP;
      }
      const val = node.nodeValue;
      return val && val.length >= qLen ? FILTER_ACCEPT : FILTER_SKIP;
    },
  });
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const val = node.nodeValue;
    if (!val || val.length < qLen) continue;
    const lower = getLowerText(node, val);
    const firstIdx = lower.indexOf(normalizedQuery);
    if (firstIdx >= 0) {
      matches.push({ node, raw: val, lower, firstIdx });
    }
  }
  const spans: SearchHighlightSpan<Node>[] = [];
  for (let i = matches.length - 1; i >= 0 && spans.length < maxRanges; i -= 1) {
    const { node, raw, lower, firstIdx } = matches[i];
    if (lower.length === raw.length) {
      let idx = firstIdx;
      while (idx >= 0 && spans.length < maxRanges) {
        spans.push({ node, start: idx, end: idx + qLen });
        idx = lower.indexOf(normalizedQuery, idx + qLen);
      }
    } else {
      const folded = buildCaseFoldMap(raw);
      let idx = folded.lower.indexOf(normalizedQuery);
      while (idx >= 0 && idx + qLen <= folded.rawEnds.length && spans.length < maxRanges) {
        spans.push({
          node,
          start: folded.rawStarts[idx],
          end: folded.rawEnds[idx + qLen - 1],
        });
        idx = folded.lower.indexOf(normalizedQuery, idx + qLen);
      }
    }
  }
  return spans;
}

export function useSearchHighlight(
  rootRef: React.RefObject<HTMLElement | null>, query: string, deps: unknown[]
): void {
  const hasHighlightRef = useRef(false);
  useEffect(() => {
    const reg = registry(); if (!reg) return;
    const q = query.trim().toLowerCase();
    const root = rootRef.current;
    if (!q || !root) {
      if (hasHighlightRef.current) {
        reg.delete(HIGHLIGHT_NAME);
        hasHighlightRef.current = false;
      }
      return;
    }
    let raf = 0;
    const timer = window.setTimeout(() => {
      raf = window.requestAnimationFrame(() => {
        const spans = collectSearchHighlightSpans(root, q, MAX_RANGES);
        const ranges: Range[] = new Array(spans.length);
        for (let i = 0; i < spans.length; i += 1) {
          const s = spans[i];
          const r = document.createRange();
          r.setStart(s.node, s.start);
          r.setEnd(s.node, s.end);
          ranges[i] = r;
        }
        const Ctor = (globalThis as unknown as { Highlight: new (...r: Range[]) => unknown; }).Highlight;
        reg.set(HIGHLIGHT_NAME, new Ctor(...ranges));
        hasHighlightRef.current = true;
      });
    }, 80);
    return () => { window.clearTimeout(timer); if (raf) window.cancelAnimationFrame(raf); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, rootRef, ...deps]);
  useEffect(() => () => {
    if (hasHighlightRef.current) {
      registry()?.delete(HIGHLIGHT_NAME);
      hasHighlightRef.current = false;
    }
  }, []);
}
