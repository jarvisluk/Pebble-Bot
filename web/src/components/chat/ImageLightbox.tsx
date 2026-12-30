import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import {
  DOUBLE_TAP_ZOOM_SCALE,
  MAX_ZOOM_SCALE,
  MIN_ZOOM_SCALE,
  canShareGalleryImage,
  clampPanOffset,
  clampZoomScale,
  copyGalleryImage,
  downloadGalleryImage,
  shareGalleryImage,
  type GalleryOffset,
  type ImageGalleryItem,
} from '../../lib/imageGallery';

export interface ImageLightboxProps {
  items: ImageGalleryItem[];
  initialIndex: number;
  lang: ResolvedLang;
  onClose: () => void;
  onForwardMessage?: (messageId: string) => void;
}

const DISMISS_DISTANCE_PX = 110;
const SWIPE_DISTANCE_PX = 64;

export const ImageLightbox: React.FC<ImageLightboxProps> = ({
  items,
  initialIndex,
  lang,
  onClose,
  onForwardMessage,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const safeInitial = items.length > 0 ? Math.min(Math.max(0, initialIndex), items.length - 1) : 0;
  const [index, setIndex] = useState(safeInitial);
  const [chromeVisible, setChromeVisible] = useState(true);
  const [scale, setScale] = useState(MIN_ZOOM_SCALE);
  const [offset, setOffset] = useState<GalleryOffset>({ x: 0, y: 0 });
  const [dragY, setDragY] = useState(0);
  const [swipeX, setSwipeX] = useState(0);
  const [isDragging, setIsDragging] = useState(false);
  const [animating, setAnimating] = useState(false);
  const [statusMap, setStatusMap] = useState<Record<string, 'loading' | 'loaded' | 'error'>>({});
  const [retryMap, setRetryMap] = useState<Record<string, number>>({});
  const [busyAction, setBusyAction] = useState<null | 'save' | 'copy' | 'share'>(null);
  const [feedback, setFeedback] = useState<null | { kind: 'ok' | 'err'; text: string }>(null);

  const stageRef = useRef<HTMLDivElement | null>(null);
  const imgRef = useRef<HTMLImageElement | null>(null);
  const closeBtnRef = useRef<HTMLButtonElement | null>(null);
  const feedbackTimerRef = useRef<number | null>(null);
  const scaleRef = useRef(scale);
  scaleRef.current = scale;
  const offsetRef = useRef(offset);
  offsetRef.current = offset;
  const indexRef = useRef(index);
  indexRef.current = index;

  const activePointersRef = useRef<Map<number, { x: number; y: number }>>(new Map());
  const pinchStartRef = useRef<{ dist: number; scale: number } | null>(null);
  const panStartRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    origOffset: GalleryOffset;
    mode: 'undecided' | 'pan' | 'dismiss' | 'swipe';
    moved: boolean;
    startedAt: number;
  } | null>(null);
  const lastTapRef = useRef<{ time: number; x: number; y: number } | null>(null);
  const singleTapTimerRef = useRef<number | null>(null);
  const gestureRafRef = useRef<number | null>(null);
  const pendingGestureRef = useRef<{
    scale?: number;
    offset?: GalleryOffset;
    dragY?: number;
    swipeX?: number;
  }>({});

  const flushPendingGesture = useCallback(() => {
    if (gestureRafRef.current !== null) {
      window.cancelAnimationFrame(gestureRafRef.current);
      gestureRafRef.current = null;
    }
    const pending = pendingGestureRef.current;
    pendingGestureRef.current = {};
    if (pending.scale !== undefined) setScale(pending.scale);
    if (pending.offset !== undefined) setOffset(pending.offset);
    if (pending.dragY !== undefined) setDragY(pending.dragY);
    if (pending.swipeX !== undefined) setSwipeX(pending.swipeX);
  }, []);

  const scheduleGestureUpdate = useCallback(
    (patch: { scale?: number; offset?: GalleryOffset; dragY?: number; swipeX?: number }) => {
      Object.assign(pendingGestureRef.current, patch);
      if (gestureRafRef.current !== null) return;
      gestureRafRef.current = window.requestAnimationFrame(() => {
        gestureRafRef.current = null;
        const pending = pendingGestureRef.current;
        pendingGestureRef.current = {};
        if (pending.scale !== undefined) setScale(pending.scale);
        if (pending.offset !== undefined) setOffset(pending.offset);
        if (pending.dragY !== undefined) setDragY(pending.dragY);
        if (pending.swipeX !== undefined) setSwipeX(pending.swipeX);
      });
    },
    [],
  );

  useEffect(() => {
    setIndex(items.length > 0 ? Math.min(Math.max(0, initialIndex), items.length - 1) : 0);
  }, [initialIndex, items.length]);

  useEffect(() => {
    if (items.length === 0) {
      onClose();
    } else if (index >= items.length) {
      setIndex(items.length - 1);
    }
  }, [items.length, index, onClose]);

  const current = items[index] ?? items[0];
  const currentKey = current ? `${current.id}#${retryMap[current.id] ?? 0}` : '';
  const currentStatus = current ? statusMap[currentKey] ?? 'loading' : 'loading';
  const showShare = useMemo(() => canShareGalleryImage(), []);

  const showFeedback = useCallback((kind: 'ok' | 'err', text: string) => {
    if (feedbackTimerRef.current) window.clearTimeout(feedbackTimerRef.current);
    setFeedback({ kind, text });
    feedbackTimerRef.current = window.setTimeout(() => {
      setFeedback(null);
      feedbackTimerRef.current = null;
    }, 1800);
  }, []);

  useEffect(() => {
    return () => {
      if (feedbackTimerRef.current) window.clearTimeout(feedbackTimerRef.current);
      if (singleTapTimerRef.current) window.clearTimeout(singleTapTimerRef.current);
      if (gestureRafRef.current !== null) window.cancelAnimationFrame(gestureRafRef.current);
    };
  }, []);

  const resetTransform = useCallback((withAnim = false) => {
    setAnimating(withAnim);
    setScale(MIN_ZOOM_SCALE);
    setOffset({ x: 0, y: 0 });
    setDragY(0);
    setSwipeX(0);
  }, []);

  const goTo = useCallback(
    (nextIdx: number) => {
      if (items.length <= 1) return;
      const clamped = Math.min(items.length - 1, Math.max(0, nextIdx));
      if (clamped === indexRef.current) return;
      resetTransform(false);
      setIndex(clamped);
    },
    [items.length, resetTransform],
  );

  const goPrev = useCallback(() => goTo(indexRef.current - 1), [goTo]);
  const goNext = useCallback(() => goTo(indexRef.current + 1), [goTo]);

  const clampCurrentOffset = useCallback((nextOffset: GalleryOffset, nextScale: number): GalleryOffset => {
    const stage = stageRef.current;
    const img = imgRef.current;
    if (!stage || !img) return { x: 0, y: 0 };
    return clampPanOffset(
      nextOffset,
      nextScale,
      stage.clientWidth,
      stage.clientHeight,
      img.offsetWidth,
      img.offsetHeight,
    );
  }, []);

  const applyZoom = useCallback(
    (targetScale: number, anchor?: { clientX: number; clientY: number }, withAnim = true) => {
      const nextScale = clampZoomScale(targetScale);
      setAnimating(withAnim);
      if (nextScale <= MIN_ZOOM_SCALE) {
        setScale(MIN_ZOOM_SCALE);
        setOffset({ x: 0, y: 0 });
        return;
      }
      let nextOffset = offsetRef.current;
      if (anchor && stageRef.current) {
        const rect = stageRef.current.getBoundingClientRect();
        const cx = anchor.clientX - (rect.left + rect.width / 2);
        const cy = anchor.clientY - (rect.top + rect.height / 2);
        const ratio = nextScale / scaleRef.current;
        nextOffset = {
          x: cx - (cx - offsetRef.current.x) * ratio,
          y: cy - (cy - offsetRef.current.y) * ratio,
        };
      }
      setScale(nextScale);
      setOffset(clampCurrentOffset(nextOffset, nextScale));
    },
    [clampCurrentOffset],
  );

  const handleSave = useCallback(async () => {
    if (!current || busyAction) return;
    setBusyAction('save');
    try {
      await downloadGalleryImage(current);
      showFeedback('ok', t('imgPreviewSaved'));
    } catch {
      showFeedback('err', t('imgPreviewSaveFailed'));
    } finally {
      setBusyAction(null);
    }
  }, [busyAction, current, showFeedback, t]);

  const handleCopy = useCallback(async () => {
    if (!current || busyAction) return;
    setBusyAction('copy');
    try {
      await copyGalleryImage(current);
      showFeedback('ok', t('imgPreviewCopied'));
    } catch {
      showFeedback('err', t('imgPreviewCopyFailed'));
    } finally {
      setBusyAction(null);
    }
  }, [busyAction, current, showFeedback, t]);

  const handleShare = useCallback(async () => {
    if (!current || busyAction) return;
    setBusyAction('share');
    try {
      await shareGalleryImage(current);
    } catch {
      showFeedback('err', t('imgPreviewShareFailed'));
    } finally {
      setBusyAction(null);
    }
  }, [busyAction, current, showFeedback, t]);

  const handleForward = useCallback(() => {
    if (!current?.canForward || !current.messageId || !onForwardMessage) return;
    const msgId = current.messageId;
    onClose();
    onForwardMessage(msgId);
  }, [current, onClose, onForwardMessage]);

  const handleRetry = useCallback(() => {
    if (!current) return;
    setRetryMap((prev) => ({ ...prev, [current.id]: (prev[current.id] ?? 0) + 1 }));
  }, [current]);

  useEffect(() => {
    closeBtnRef.current?.focus();
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.body.style.overflow = prevOverflow;
    };
  }, []);

  useEffect(() => {
    if (!current) return;
    const preloadUrls: string[] = [];
    if (index > 0 && items[index - 1]?.url) preloadUrls.push(items[index - 1].url);
    if (index + 1 < items.length && items[index + 1]?.url) preloadUrls.push(items[index + 1].url);
    const imgs = preloadUrls.map((u) => {
      const im = new Image();
      im.src = u;
      return im;
    });
    return () => {
      imgs.length = 0;
    };
  }, [current, index, items]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return;
      }
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        e.stopPropagation();
        goPrev();
        return;
      }
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        e.stopPropagation();
        goNext();
        return;
      }
      if (e.key === '+' || e.key === '=') {
        e.preventDefault();
        applyZoom(scaleRef.current + 0.5, undefined, true);
        return;
      }
      if (e.key === '-') {
        e.preventDefault();
        applyZoom(scaleRef.current - 0.5, undefined, true);
        return;
      }
      if (e.key === '0') {
        e.preventDefault();
        resetTransform(true);
        return;
      }
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey) {
        const lower = e.key.toLowerCase();
        if (lower === 's') {
          e.preventDefault();
          void handleSave();
        } else if (lower === 'c') {
          const sel = window.getSelection()?.toString() || '';
          if (!sel) {
            e.preventDefault();
            void handleCopy();
          }
        }
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [applyZoom, goNext, goPrev, handleCopy, handleSave, onClose, resetTransform]);

  const handleWheel = useCallback(
    (e: React.WheelEvent<HTMLDivElement>) => {
      e.preventDefault();
      const delta = -e.deltaY;
      const step = e.ctrlKey ? delta * 0.012 : delta > 0 ? 0.25 : -0.25;
      applyZoom(scaleRef.current + step, { clientX: e.clientX, clientY: e.clientY }, false);
    },
    [applyZoom],
  );

  const handlePointerDown = useCallback((e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 && e.pointerType === 'mouse') return;
    const target = e.target as HTMLElement | null;
    if (target?.closest('button, a')) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    activePointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

    if (activePointersRef.current.size === 2) {
      const pts = Array.from(activePointersRef.current.values());
      const dist = Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y);
      pinchStartRef.current = { dist: Math.max(dist, 1), scale: scaleRef.current };
      panStartRef.current = null;
      setAnimating(false);
      return;
    }

    if (activePointersRef.current.size === 1) {
      setAnimating(false);
      panStartRef.current = {
        pointerId: e.pointerId,
        startX: e.clientX,
        startY: e.clientY,
        origOffset: { ...offsetRef.current },
        mode: scaleRef.current > MIN_ZOOM_SCALE ? 'pan' : 'undecided',
        moved: false,
        startedAt: Date.now(),
      };
      if (scaleRef.current > MIN_ZOOM_SCALE) setIsDragging(true);
    }
  }, []);

  const handlePointerMove = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      if (!activePointersRef.current.has(e.pointerId)) return;
      activePointersRef.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

      if (activePointersRef.current.size === 2 && pinchStartRef.current) {
        const pts = Array.from(activePointersRef.current.values());
        const dist = Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y);
        const nextScale = clampZoomScale(pinchStartRef.current.scale * (dist / pinchStartRef.current.dist));
        scheduleGestureUpdate({
          scale: nextScale,
          offset: clampCurrentOffset(offsetRef.current, nextScale),
        });
        return;
      }

      const drag = panStartRef.current;
      if (!drag || drag.pointerId !== e.pointerId) return;
      const dx = e.clientX - drag.startX;
      const dy = e.clientY - drag.startY;
      if (!drag.moved && Math.hypot(dx, dy) > 6) {
        drag.moved = true;
      }
      if (!drag.moved) return;

      if (drag.mode === 'pan') {
        const nextOffset = clampCurrentOffset(
          { x: drag.origOffset.x + dx, y: drag.origOffset.y + dy },
          scaleRef.current,
        );
        scheduleGestureUpdate({ offset: nextOffset });
        return;
      }

      if (drag.mode === 'undecided') {
        if (Math.abs(dy) > Math.abs(dx) * 1.15 && dy > 0) {
          drag.mode = 'dismiss';
          setIsDragging(true);
        } else if (Math.abs(dx) > Math.abs(dy) * 1.15 && items.length > 1) {
          drag.mode = 'swipe';
          setIsDragging(true);
        } else {
          return;
        }
      }

      if (drag.mode === 'dismiss') {
        scheduleGestureUpdate({ dragY: Math.max(0, dy) });
      } else if (drag.mode === 'swipe') {
        scheduleGestureUpdate({ swipeX: dx });
      }
    },
    [clampCurrentOffset, items.length, scheduleGestureUpdate],
  );

  const handlePointerUp = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      flushPendingGesture();
      activePointersRef.current.delete(e.pointerId);
      if (activePointersRef.current.size < 2) {
        pinchStartRef.current = null;
      }

      const drag = panStartRef.current;
      if (!drag || drag.pointerId !== e.pointerId) return;
      panStartRef.current = null;
      setIsDragging(false);

      const dx = e.clientX - drag.startX;
      const dy = e.clientY - drag.startY;
      const elapsed = Math.max(1, Date.now() - drag.startedAt);

      if (drag.mode === 'dismiss') {
        const velocityY = dy / elapsed;
        if (dy > DISMISS_DISTANCE_PX || (dy > 48 && velocityY > 0.55)) {
          onClose();
        } else {
          setAnimating(true);
          setDragY(0);
        }
        return;
      }

      if (drag.mode === 'swipe') {
        const velocityX = Math.abs(dx) / elapsed;
        if (dx < -SWIPE_DISTANCE_PX || (dx < -28 && velocityX > 0.45)) {
          if (indexRef.current < items.length - 1) {
            goNext();
            return;
          }
        } else if (dx > SWIPE_DISTANCE_PX || (dx > 28 && velocityX > 0.45)) {
          if (indexRef.current > 0) {
            goPrev();
            return;
          }
        }
        setAnimating(true);
        setSwipeX(0);
        return;
      }

      if (!drag.moved) {
        const target = e.target as HTMLElement | null;
        const clickedImage = Boolean(target?.closest('.img-lb-img'));
        if (!clickedImage && scaleRef.current <= MIN_ZOOM_SCALE && e.pointerType === 'mouse') {
          onClose();
          return;
        }
        const now = Date.now();
        const prevTap = lastTapRef.current;
        if (prevTap && now - prevTap.time < 280 && Math.hypot(e.clientX - prevTap.x, e.clientY - prevTap.y) < 32) {
          if (singleTapTimerRef.current) {
            window.clearTimeout(singleTapTimerRef.current);
            singleTapTimerRef.current = null;
          }
          lastTapRef.current = null;
          const nextZoom = scaleRef.current > MIN_ZOOM_SCALE + 0.05 ? MIN_ZOOM_SCALE : DOUBLE_TAP_ZOOM_SCALE;
          applyZoom(nextZoom, { clientX: e.clientX, clientY: e.clientY }, true);
        } else {
          lastTapRef.current = { time: now, x: e.clientX, y: e.clientY };
          if (singleTapTimerRef.current) window.clearTimeout(singleTapTimerRef.current);
          singleTapTimerRef.current = window.setTimeout(() => {
            singleTapTimerRef.current = null;
            setChromeVisible((v) => !v);
          }, 220);
        }
      }
    },
    [applyZoom, flushPendingGesture, goNext, goPrev, items.length, onClose],
  );

  if (!current || typeof document === 'undefined') return null;

  const backdropAlpha = dragY > 0 ? Math.max(0.25, 1 - dragY / 360) : 1;
  const dismissScale = dragY > 0 ? Math.max(0.86, 1 - dragY / 1400) : 1;
  const effectiveScale = scale * dismissScale;
  const tx = offset.x + swipeX;
  const ty = offset.y + dragY;
  const retryEpoch = retryMap[current.id] ?? 0;
  const imgSrc =
    retryEpoch > 0 && !current.url.startsWith('blob:') && !current.url.startsWith('data:')
      ? `${current.url}${current.url.includes('?') ? '&' : '?'}_retry=${retryEpoch}`
      : current.url;
  const counterText = t('imgPreviewCounter', { current: index + 1, total: items.length });
  const altText = current.alt || current.fileName || t('imageAltFallback');

  return createPortal(
    <div
      className="img-lightbox"
      role="dialog"
      aria-modal="true"
      aria-label={t('imgPreviewTitle')}
      data-testid="chat.imageLightbox"
    >
      <div className="img-lb-backdrop" style={{ opacity: backdropAlpha }} />

      <div className={`img-lb-top${chromeVisible ? '' : ' is-hidden'}`}>
        <div className="img-lb-meta">
          {items.length > 1 && (
            <span className="img-lb-counter" data-testid="chat.imageLightbox.counter">
              {counterText}
            </span>
          )}
          <span className="img-lb-name" title={current.fileName}>
            {current.fileName}
          </span>
        </div>

        <div className="img-lb-top-acts">
          <div className="img-lb-zoom-group">
            <button
              type="button"
              className="img-lb-ico-btn"
              aria-label={t('imgPreviewZoomOut')}
              title={t('imgPreviewZoomOut')}
              disabled={scale <= MIN_ZOOM_SCALE}
              onClick={() => applyZoom(scale - 0.5, undefined, true)}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
                <path d="M5 12h14" />
              </svg>
            </button>
            <button
              type="button"
              className="img-lb-zoom-pct"
              aria-label={t('zoomReset')}
              title={t('zoomReset')}
              onClick={() => resetTransform(true)}
            >
              {`${Math.round(scale * 100)}%`}
            </button>
            <button
              type="button"
              className="img-lb-ico-btn"
              aria-label={t('imgPreviewZoomIn')}
              title={t('imgPreviewZoomIn')}
              disabled={scale >= MAX_ZOOM_SCALE}
              onClick={() => applyZoom(scale + 0.5, undefined, true)}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
                <path d="M12 5v14M5 12h14" />
              </svg>
            </button>
          </div>

          <button
            ref={closeBtnRef}
            type="button"
            className="img-lb-ico-btn"
            aria-label={t('close')}
            title={t('close')}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" aria-hidden="true">
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        </div>
      </div>

      {items.length > 1 && (
        <>
          <button
            type="button"
            className={`img-lb-nav is-prev${chromeVisible ? '' : ' is-hidden'}`}
            aria-label={t('imgPreviewPrev')}
            title={t('imgPreviewPrev')}
            disabled={index <= 0}
            onClick={goPrev}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="m15 18-6-6 6-6" />
            </svg>
          </button>
          <button
            type="button"
            className={`img-lb-nav is-next${chromeVisible ? '' : ' is-hidden'}`}
            aria-label={t('imgPreviewNext')}
            title={t('imgPreviewNext')}
            disabled={index >= items.length - 1}
            onClick={goNext}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="m9 18 6-6-6-6" />
            </svg>
          </button>
        </>
      )}

      <div
        ref={stageRef}
        className={`img-lb-stage${scale > MIN_ZOOM_SCALE ? ' is-zoomed' : ''}${isDragging ? ' is-dragging' : ''}`}
        onWheel={handleWheel}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onPointerCancel={handlePointerUp}
      >
        <div
          className={`img-lb-media-wrap${animating ? ' is-animating' : ''}`}
          style={{
            transform: `translate3d(${tx}px, ${ty}px, 0) scale(${effectiveScale})`,
          }}
        >
          {current.thumbUrl && currentStatus === 'loading' && (
            <img
              className="img-lb-img is-thumb-bg"
              src={current.thumbUrl}
              alt=""
              aria-hidden="true"
              draggable={false}
            />
          )}
          {currentStatus !== 'error' && (
            <img
              key={currentKey}
              ref={imgRef}
              className={`img-lb-img${currentStatus === 'loading' ? ' is-loading' : ''}`}
              src={imgSrc}
              alt={altText}
              draggable={false}
              onLoad={() => setStatusMap((prev) => (prev[currentKey] === 'loaded' ? prev : { ...prev, [currentKey]: 'loaded' }))}
              onError={() => setStatusMap((prev) => (prev[currentKey] === 'error' ? prev : { ...prev, [currentKey]: 'error' }))}
            />
          )}
        </div>

        {currentStatus === 'loading' && (
          <div className="img-lb-state" role="status" aria-live="polite">
            <span className="img-lb-spinner" aria-hidden="true" />
          </div>
        )}

        {currentStatus === 'error' && (
          <div className="img-lb-state is-interactive" role="alert">
            <span className="img-lb-err-text">{t('imgPreviewLoadFailed')}</span>
            <button type="button" className="img-lb-retry" onClick={handleRetry}>
              {t('imgPreviewRetry')}
            </button>
          </div>
        )}
      </div>

      {feedback && (
        <div className={`img-lb-toast${feedback.kind === 'err' ? ' is-err' : ''}`} role="status" aria-live="polite">
          {feedback.text}
        </div>
      )}

      <div className={`img-lb-bar${chromeVisible ? '' : ' is-hidden'}`}>
        <button
          type="button"
          className="img-lb-act"
          aria-label={t('save')}
          title={t('save')}
          disabled={busyAction !== null}
          onClick={() => void handleSave()}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M12 4v12m0 0-4-4m4 4 4-4M4 20h16" />
          </svg>
          <span className="img-lb-act-label">{t('save')}</span>
        </button>

        {current.canForward && current.messageId && onForwardMessage && (
          <button
            type="button"
            className="img-lb-act"
            aria-label={t('msgForward')}
            title={t('msgForward')}
            onClick={handleForward}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <polyline points="15 17 20 12 15 7" />
              <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
            </svg>
            <span className="img-lb-act-label">{t('msgForward')}</span>
          </button>
        )}

        {showShare && (
          <button
            type="button"
            className="img-lb-act"
            aria-label={t('imgPreviewShare')}
            title={t('imgPreviewShare')}
            disabled={busyAction !== null}
            onClick={() => void handleShare()}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M4 12v7a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7" />
              <polyline points="16 6 12 2 8 6" />
              <line x1="12" y1="2" x2="12" y2="15" />
            </svg>
            <span className="img-lb-act-label">{t('imgPreviewShare')}</span>
          </button>
        )}

        <button
          type="button"
          className="img-lb-act"
          aria-label={t('imgPreviewCopy')}
          title={t('imgPreviewCopy')}
          disabled={busyAction !== null}
          onClick={() => void handleCopy()}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <rect x="9" y="9" width="11" height="11" rx="2" />
            <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
          </svg>
          <span className="img-lb-act-label">{t('imgPreviewCopy')}</span>
        </button>
      </div>
    </div>,
    document.body,
  );
};
