export function shallowPropsEqual<T extends object>(prev: T, next: T): boolean {
  if (prev === next) return true;
  const prevKeys = Object.keys(prev) as Array<keyof T>;
  const nextKeys = Object.keys(next) as Array<keyof T>;
  if (prevKeys.length !== nextKeys.length) return false;
  for (let i = 0; i < prevKeys.length; i += 1) {
    const k = prevKeys[i];
    if (!Object.is(prev[k], next[k])) return false;
  }
  return true;
}
