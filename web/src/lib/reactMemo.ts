export function shallowPropsEqual<T extends object>(prev: T, next: T): boolean {
  if (prev === next) return true;
  let prevCount = 0;
  for (const k in prev) {
    if (!Object.prototype.hasOwnProperty.call(prev, k)) continue;
    prevCount += 1;
    if (
      !Object.prototype.hasOwnProperty.call(next, k) ||
      !Object.is(prev[k], next[k])
    ) {
      return false;
    }
  }
  let nextCount = 0;
  for (const k in next) {
    if (!Object.prototype.hasOwnProperty.call(next, k)) continue;
    nextCount += 1;
    if (nextCount > prevCount) return false;
  }
  return nextCount === prevCount;
}
