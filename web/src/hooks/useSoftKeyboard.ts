import { useEffect, useRef, useState } from 'react';
import { evaluateSoftKeyboardMetrics } from '../lib/softKeyboard';

export interface SoftKeyboardState {
  isCoarsePointer: boolean;
  open: boolean;
  offsetBottom: number;
  pageVisible: boolean;
  windowFocused: boolean;
}

interface NavigatorWithVirtualKeyboard extends Navigator {
  virtualKeyboard?: EventTarget & {
    boundingRect?: { height?: number };
  };
}

function detectCoarsePointer(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(pointer: coarse)').matches;
}

export function useSoftKeyboard(): SoftKeyboardState {
  const [state, setState] = useState<SoftKeyboardState>(() => ({
    isCoarsePointer: detectCoarsePointer(),
    open: false,
    offsetBottom: 0,
    pageVisible: typeof document === 'undefined' ? true : document.visibilityState === 'visible',
    windowFocused: typeof document === 'undefined' ? true : document.hasFocus(),
  }));

  const stateRef = useRef(state);
  stateRef.current = state;

  const baselineRef = useRef<{ width: number; height: number }>({
    width: typeof window === 'undefined' ? 0 : window.innerWidth,
    height: typeof window === 'undefined' ? 0 : window.innerHeight,
  });

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const vv = window.visualViewport ?? null;
    const vk = (navigator as NavigatorWithVirtualKeyboard).virtualKeyboard;
    const mq = typeof window.matchMedia === 'function' ? window.matchMedia('(pointer: coarse)') : null;
    let windowFocused = typeof document === 'undefined' ? true : document.hasFocus();
    let rafId = 0;

    const recompute = (forceFocus?: boolean) => {
      if (typeof forceFocus === 'boolean') {
        windowFocused = forceFocus;
      }
      const isCoarsePointer = mq ? mq.matches : detectCoarsePointer();
      const pageVisible = typeof document === 'undefined' ? true : document.visibilityState === 'visible';
      const layoutWidth = window.innerWidth;
      const layoutHeight = window.innerHeight;
      const visualHeight = vv ? vv.height : layoutHeight;
      const visualOffsetTop = vv ? vv.offsetTop : 0;
      const virtualKeyboardHeight = vk?.boundingRect?.height ?? 0;

      // Reset orientation baseline whenever viewport width changes significantly.
      if (Math.abs(layoutWidth - baselineRef.current.width) > 40) {
        baselineRef.current = {
          width: layoutWidth,
          height: Math.max(layoutHeight, visualHeight),
        };
      } else {
        const observedMax = Math.max(layoutHeight, visualHeight);
        if (observedMax > baselineRef.current.height) {
          baselineRef.current.height = observedMax;
        }
      }

      const evaluated = evaluateSoftKeyboardMetrics({
        isCoarsePointer,
        pageVisible,
        windowFocused,
        layoutHeight,
        baselineHeight: baselineRef.current.height,
        visualHeight,
        visualOffsetTop,
        virtualKeyboardHeight,
        wasOpen: stateRef.current.open,
      });

      const prev = stateRef.current;
      if (
        prev.isCoarsePointer !== isCoarsePointer ||
        prev.open !== evaluated.open ||
        prev.offsetBottom !== evaluated.offsetBottom ||
        prev.pageVisible !== pageVisible ||
        prev.windowFocused !== windowFocused
      ) {
        const next: SoftKeyboardState = {
          isCoarsePointer,
          open: evaluated.open,
          offsetBottom: evaluated.offsetBottom,
          pageVisible,
          windowFocused,
        };
        stateRef.current = next;
        setState(next);
      }
    };

    const scheduleRecompute = () => {
      if (rafId) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = 0;
        recompute();
      });
    };

    const onFocus = () => recompute(true);
    const onBlur = () => recompute(false);
    const onVisibilityChange = () => recompute();
    const onPageHide = () => recompute(false);
    const onMediaChange = () => recompute();

    recompute();

    vv?.addEventListener('resize', scheduleRecompute);
    vv?.addEventListener('scroll', scheduleRecompute);
    window.addEventListener('resize', scheduleRecompute);
    window.addEventListener('orientationchange', scheduleRecompute);
    window.addEventListener('focus', onFocus);
    window.addEventListener('blur', onBlur);
    window.addEventListener('pagehide', onPageHide);
    document.addEventListener('visibilitychange', onVisibilityChange);
    vk?.addEventListener?.('geometrychange', scheduleRecompute);
    mq?.addEventListener?.('change', onMediaChange);

    return () => {
      if (rafId) window.cancelAnimationFrame(rafId);
      vv?.removeEventListener('resize', scheduleRecompute);
      vv?.removeEventListener('scroll', scheduleRecompute);
      window.removeEventListener('resize', scheduleRecompute);
      window.removeEventListener('orientationchange', scheduleRecompute);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('pagehide', onPageHide);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      vk?.removeEventListener?.('geometrychange', scheduleRecompute);
      mq?.removeEventListener?.('change', onMediaChange);
    };
  }, []);

  return state;
}
