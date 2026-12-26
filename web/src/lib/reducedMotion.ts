let cachedQuery: MediaQueryList | null | undefined;
let cachedValue = false;

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  if (cachedQuery === undefined) {
    cachedQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
    cachedValue = Boolean(cachedQuery.matches);
    const onChange = (e: MediaQueryListEvent) => {
      cachedValue = e.matches;
    };
    if (typeof cachedQuery.addEventListener === 'function') {
      cachedQuery.addEventListener('change', onChange);
    } else if (typeof cachedQuery.addListener === 'function') {
      cachedQuery.addListener(onChange);
    }
  }
  return cachedValue;
}
