import { useEffect } from 'react';

const HIGHLIGHT_NAME = 'chat-search';
const MAX_RANGES = 400;

interface HighlightRegistryLike {
  set(name: string, value: unknown): void;
  delete(name: string): void;
}

function registry(): HighlightRegistryLike | null {
  const css = (globalThis as { CSS?: { highlights?: HighlightRegistryLike } }).CSS;
  const Ctor = (globalThis as { Highlight?: unknown }).Highlight;
  return css?.highlights && typeof Ctor === 'function' ? css.highlights : null;
}

/**
 * Paints case-insensitive matches of `query` inside `root` via the CSS Custom
 * Highlight API, so rendered markdown is never mutated. No-op where the API is
 * unavailable.
 */
export function useSearchHighlight(
  rootRef: React.RefObject<HTMLElement | null>,
  query: string,
  deps: unknown[]
): void {
  useEffect(() => {
    const reg = registry();
    if (!reg) return;
    const q = query.trim().toLowerCase();
    const root = rootRef.current;
    if (!q || !root) {
      reg.delete(HIGHLIGHT_NAME);
      return;
    }
    let raf = 0;
    const timer = window.setTimeout(() => {
      raf = window.requestAnimationFrame(() => {
        const nodes: Node[] = [];
        const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
          acceptNode(node) {
            const parent = node.parentElement;
            if (!parent) return NodeFilter.FILTER_REJECT;
            if (parent.closest('.stamp, .foot, .code-h, .agent-reply-tool, .ctx-rot-divider')) {
              return NodeFilter.FILTER_REJECT;
            }
            return NodeFilter.FILTER_ACCEPT;
          },
        });
        for (let node = walker.nextNode(); node; node = walker.nextNode()) {
          nodes.push(node);
        }
        const ranges: Range[] = [];
        for (let i = nodes.length - 1; i >= 0 && ranges.length < MAX_RANGES; i--) {
          const node = nodes[i];
          const text = node.nodeValue?.toLowerCase() || '';
          let idx = text.indexOf(q);
          while (idx >= 0 && ranges.length < MAX_RANGES) {
            const r = document.createRange();
            r.setStart(node, idx);
            r.setEnd(node, idx + q.length);
            ranges.push(r);
            idx = text.indexOf(q, idx + q.length);
          }
        }
        const Ctor = (globalThis as unknown as { Highlight: new (...r: Range[]) => unknown }).Highlight;
        reg.set(HIGHLIGHT_NAME, new Ctor(...ranges));
      });
    }, 80);
    return () => {
      window.clearTimeout(timer);
      if (raf) window.cancelAnimationFrame(raf);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query, rootRef, ...deps]);

  useEffect(() => () => registry()?.delete(HIGHLIGHT_NAME), []);
}
