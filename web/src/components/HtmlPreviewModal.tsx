import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { ResolvedLang } from '../types';
import { fetchMediaText } from '../lib/api';
import { translate } from '../lib/i18n';

export interface HtmlPreviewTarget {
  title: string;
  url: string;
}

interface HtmlPreviewModalProps {
  target: HtmlPreviewTarget | null;
  lang: ResolvedLang;
  onClose: () => void;
  onToast?: (msg: string) => void;
}

export const HtmlPreviewModal: React.FC<HtmlPreviewModalProps> = React.memo(
  ({ target, lang, onClose, onToast }) => {
    const t = useCallback(
      (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
      [lang]
    );
    const cleanUrl = (target?.url || '').trim();
    const displayTitle = (target?.title || '').trim() || 'preview.html';
    const [html, setHtml] = useState('');
    const [loading, setLoading] = useState(false);
    const [err, setErr] = useState('');
    const [reloadSeq, setReloadSeq] = useState(0);
    const [sharing, setSharing] = useState(false);
    const seqRef = useRef(0);

    const loadHtml = useCallback(async () => {
      if (!cleanUrl) return;
      const seq = ++seqRef.current;
      setLoading(true);
      setErr('');
      try {
        const res = await fetchMediaText(cleanUrl);
        if (seq !== seqRef.current) return;
        setHtml(res.text);
      } catch (e) {
        if (seq !== seqRef.current) return;
        setHtml('');
        setErr(e instanceof Error ? e.message : t('failed'));
      } finally {
        if (seq === seqRef.current) {
          setLoading(false);
        }
      }
    }, [cleanUrl, t]);

    useEffect(() => {
      if (!target || !cleanUrl) {
        seqRef.current += 1;
        setHtml('');
        setErr('');
        setLoading(false);
        return;
      }
      void loadHtml();
      return () => {
        seqRef.current += 1;
      };
    }, [target, cleanUrl, reloadSeq, loadHtml]);

    const triggerDownload = useCallback(() => {
      if (!cleanUrl) return;
      const sep = cleanUrl.includes('?') ? '&' : '?';
      const url = `${cleanUrl}${sep}download=1&name=${encodeURIComponent(displayTitle)}`;
      const a = document.createElement('a');
      a.href = url;
      a.download = displayTitle;
      document.body.appendChild(a);
      a.click();
      a.remove();
    }, [cleanUrl, displayTitle]);

    const handleShareOrDownload = useCallback(async () => {
      if (!cleanUrl || sharing) return;
      setSharing(true);
      try {
        const nav = typeof navigator !== 'undefined' ? navigator : undefined;
        if (html && nav && typeof nav.share === 'function' && typeof nav.canShare === 'function') {
          const file = new File([html], displayTitle, { type: 'text/html;charset=utf-8' });
          if (nav.canShare({ files: [file] })) {
            try {
              await nav.share({ files: [file], title: displayTitle });
              return;
            } catch (e) {
              if (e instanceof Error && e.name === 'AbortError') return;
            }
          }
        }
        triggerDownload();
      } catch (e) {
        onToast?.(e instanceof Error ? e.message : t('failed'));
      } finally {
        setSharing(false);
      }
    }, [cleanUrl, displayTitle, html, onToast, sharing, t, triggerDownload]);

    if (!target) return null;

    return (
      <div
        className="html-preview-overlay"
        role="dialog"
        aria-modal="true"
        aria-labelledby="htmlPreviewTitle"
      >
        <header className="html-preview-hd">
          <button
            type="button"
            className="ghost html-preview-btn"
            aria-label={t('close')}
            title={t('close')}
            onClick={onClose}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
              aria-hidden="true"
            >
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
          <h2 id="htmlPreviewTitle" className="html-preview-title" title={displayTitle}>
            {displayTitle}
          </h2>
          <div className="html-preview-acts">
            <button
              type="button"
              className="ghost html-preview-btn"
              aria-label={t('refresh')}
              title={t('refresh')}
              disabled={loading}
              onClick={() => setReloadSeq((n) => n + 1)}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                <path d="M21 3v6h-6" />
              </svg>
            </button>
            <button
              type="button"
              className="ghost html-preview-btn"
              aria-label={t('downloadFile')}
              title={t('downloadFile')}
              disabled={sharing}
              onClick={() => void handleShareOrDownload()}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M12 3v12" />
                <path d="m7 8 5-5 5 5" />
                <path d="M5 14v5a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-5" />
              </svg>
            </button>
          </div>
        </header>
        <div className="html-preview-body">
          {loading ? (
            <div className="ws-empty">{t('loading')}</div>
          ) : err ? (
            <div className="ws-empty ws-err">
              <div>{err}</div>
              <button
                type="button"
                className="btn ws-retry-btn"
                onClick={() => setReloadSeq((n) => n + 1)}
              >
                {t('refresh')}
              </button>
            </div>
          ) : (
            <iframe
              key={`${cleanUrl}:${reloadSeq}`}
              className="html-preview-frame"
              title={displayTitle}
              sandbox="allow-scripts"
              srcDoc={html}
            />
          )}
        </div>
      </div>
    );
  }
);
