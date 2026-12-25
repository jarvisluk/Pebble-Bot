import { useEffect, useRef, useState } from 'react';

export const DEFAULT_DRIP_CHARS_PER_SEC = 54;

export interface DripStepResult {
  count: number;
  nextCarry: number;
}

export function computeDripStep(
  backlog: number,
  dtMs: number,
  carry = 0,
  baseCharsPerSec = DEFAULT_DRIP_CHARS_PER_SEC
): DripStepResult {
  if (backlog <= 0) return { count: 0, nextCarry: 0 };
  const clampedDt = Math.min(50, Math.max(1, Number.isFinite(dtMs) ? dtMs : 16.67));
  const safeBase = Math.max(10, Number.isFinite(baseCharsPerSec) ? baseCharsPerSec : DEFAULT_DRIP_CHARS_PER_SEC);
  let rate = safeBase;
  if (backlog > 96) {
    rate = Math.max(safeBase * 2.4, backlog * 15);
  } else if (backlog > 28) {
    rate = Math.max(safeBase * 1.5, 90);
  }
  const total = Math.max(0, carry) + (rate * clampedDt) / 1000;
  let count = Math.min(backlog, Math.floor(total));
  if (backlog > 96) {
    const maxBurstStep = Math.max(1, Math.ceil(backlog * 0.35));
    if (count > maxBurstStep) count = maxBurstStep;
  }
  const nextCarry = count >= backlog ? 0 : Math.min(1, Math.max(0, total - count));
  return { count, nextCarry };
}

function alignSurrogateBoundary(text: string, index: number): number {
  if (index <= 0 || index >= text.length) return index;
  const code = text.charCodeAt(index - 1);
  if (code >= 0xd800 && code <= 0xdbff) {
    return Math.min(text.length, index + 1);
  }
  return index;
}

export interface AdvanceDripOptions {
  isActive: boolean;
  reducedMotion: boolean;
  baseCharsPerSec?: number;
  skipPrefixCheck?: boolean;
}

export function advanceDripText(
  displayed: string,
  target: string,
  dtMs: number,
  carry: number,
  opts: AdvanceDripOptions
): { displayed: string; nextCarry: number; done: boolean } {
  if (!opts.isActive || opts.reducedMotion) {
    return { displayed: target, nextCarry: 0, done: true };
  }
  if (target.length <= displayed.length || (!opts.skipPrefixCheck && !target.startsWith(displayed))) {
    return { displayed: target, nextCarry: 0, done: true };
  }
  const backlog = target.length - displayed.length;
  const { count, nextCarry } = computeDripStep(backlog, dtMs, carry, opts.baseCharsPerSec);
  if (count <= 0) {
    return { displayed, nextCarry, done: false };
  }
  const nextEnd = alignSurrogateBoundary(target, displayed.length + count);
  return {
    displayed: target.slice(0, nextEnd),
    nextCarry: nextEnd >= target.length ? 0 : nextCarry,
    done: nextEnd >= target.length,
  };
}

let cachedReducedMotionQuery: MediaQueryList | null | undefined;
let cachedReducedMotionValue = false;

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  if (cachedReducedMotionQuery === undefined) {
    cachedReducedMotionQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
    cachedReducedMotionValue = Boolean(cachedReducedMotionQuery.matches);
    const onChange = (e: MediaQueryListEvent) => {
      cachedReducedMotionValue = e.matches;
    };
    if (typeof cachedReducedMotionQuery.addEventListener === 'function') {
      cachedReducedMotionQuery.addEventListener('change', onChange);
    } else if (typeof cachedReducedMotionQuery.addListener === 'function') {
      cachedReducedMotionQuery.addListener(onChange);
    }
  }
  return cachedReducedMotionValue;
}

function isDocumentHidden(): boolean {
  if (typeof document === 'undefined') return false;
  return Boolean(document.hidden || document.visibilityState === 'hidden');
}

export function shouldBypassDripAnimation(
  docHidden = isDocumentHidden(),
  reducedMotion = prefersReducedMotion()
): boolean {
  return Boolean(docHidden || reducedMotion);
}

function isLikelyMonotonicAppend(prev: string, next: string): boolean {
  if (next === prev) return true;
  const prevLen = prev.length;
  if (next.length < prevLen) return false;
  if (prevLen === 0) return true;
  // O(1) boundary sampling avoids full O(N) startsWith scans on every streaming chunk
  // while immediately falling back to exact reset/truncation when boundaries diverge.
  if (next.charCodeAt(0) !== prev.charCodeAt(0)) return false;
  if (next.charCodeAt(prevLen - 1) !== prev.charCodeAt(prevLen - 1)) return false;
  if (prevLen > 2) {
    const mid = prevLen >> 1;
    if (next.charCodeAt(mid) !== prev.charCodeAt(mid)) return false;
  }
  return true;
}

export function useStreamDrip(targetText: string, isActive: boolean): string {
  const [displayed, setDisplayed] = useState(() =>
    !isActive || shouldBypassDripAnimation() ? targetText : ''
  );
  const displayedRef = useRef(displayed);
  const targetRef = useRef(targetText);
  const prevTargetRef = useRef(targetText);
  const carryRef = useRef(0);
  const rafRef = useRef<number | null>(null);
  const lastTsRef = useRef<number>(0);

  displayedRef.current = displayed;
  targetRef.current = targetText;

  // Cancel any pending rAF only on component unmount so incoming targetText updates
  // do not cancel in-flight animation frames or reset elapsed frame dt.
  useEffect(() => {
    return () => {
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
    };
  }, []);

  // Flush buffered text immediately if the tab/window becomes hidden while streaming
  // (browsers suspend requestAnimationFrame while hidden).
  useEffect(() => {
    if (!isActive || typeof document === 'undefined') return;
    const onVisibilityChange = () => {
      if (!isDocumentHidden()) return;
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
      carryRef.current = 0;
      const curTarget = targetRef.current;
      if (displayedRef.current !== curTarget) {
        displayedRef.current = curTarget;
        setDisplayed(curTarget);
      }
    };
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [isActive]);

  useEffect(() => {
    const bypass = shouldBypassDripAnimation();
    if (!isActive || bypass) {
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
      carryRef.current = 0;
      prevTargetRef.current = targetText;
      if (displayedRef.current !== targetText) {
        displayedRef.current = targetText;
        setDisplayed(targetText);
      }
      return;
    }

    const prevTarget = prevTargetRef.current;
    prevTargetRef.current = targetText;
    const displayedCur = displayedRef.current;
    const isAppend = isLikelyMonotonicAppend(prevTarget, targetText);
    const displayedValid =
      targetText.length >= displayedCur.length &&
      (isAppend && displayedCur.length <= prevTarget.length
        ? true
        : targetText.startsWith(displayedCur));
    if (!isAppend || !displayedValid) {
      carryRef.current = 0;
      displayedRef.current = targetText;
      setDisplayed(targetText);
      return;
    }

    if (displayedRef.current.length >= targetText.length) {
      return;
    }

    if (rafRef.current !== null) return;

    lastTsRef.current = performance.now();
    const tick = (now: number) => {
      const dt = now - lastTsRef.current;
      lastTsRef.current = now;
      const curDisplayed = displayedRef.current;
      const curTarget = targetRef.current;
      const res = advanceDripText(curDisplayed, curTarget, dt, carryRef.current, {
        isActive: true,
        reducedMotion: shouldBypassDripAnimation(),
        skipPrefixCheck: true,
      });
      carryRef.current = res.nextCarry;
      if (res.displayed !== curDisplayed) {
        displayedRef.current = res.displayed;
        setDisplayed(res.displayed);
      }
      if (!res.done && displayedRef.current.length < targetRef.current.length) {
        rafRef.current = requestAnimationFrame(tick);
      } else {
        rafRef.current = null;
      }
    };
    rafRef.current = requestAnimationFrame(tick);
  }, [targetText, isActive]);

  return displayed;
}
