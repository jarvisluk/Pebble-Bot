import '../../styles/features/chat-text-att.css';
import React, { useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import type { MessageMedia, PendingAttachment, ResolvedLang } from '../../types';
import { fetchMediaText } from '../../lib/api';
import { chatOutboxStore, isPendingOutboxMediaId } from '../../lib/chatOutbox';
import { translate } from '../../lib/i18n';
import { renderMarkdownHtml } from '../../lib/markdown';
import {
  MAX_TEXT_PREVIEW_CHARS,
  canRevertPastedTextToDraft,
  countTextLines,
  getTextAttachmentBadgeLabel,
  isMarkdownAttachment,
} from '../../lib/pastedTextAttachment';
import { getSyntaxHighlighterVersion, subscribeSyntaxHighlighter } from '../../lib/syntaxHighlightLoader';

export type TextAttachmentPreviewTarget =
  | { kind: 'staged'; attachment: PendingAttachment }
  | { kind: 'media'; media: MessageMedia };

export interface TextAttachmentRevertResult {
  ok: boolean;
  count?: number;
  limit?: number;
}

export interface TextAttachmentPreviewModalProps {
  target: TextAttachmentPreviewTarget | null;
  lang: ResolvedLang;
  currentDraftLength?: number;
  onClose: () => void;
  onRevertToText?: (attachmentId: string) => TextAttachmentRevertResult | void;
  onRemoveStaged?: (attachmentId: string) => void;
}

const NOOP_HL_SUBSCRIBE = () => () => {};
const ZERO_HL_VERSION = () => 0;

function triggerBlobDownload(fileName: string, text: string, mimeType: string): void {
  const blob = new Blob([text], { type: mimeType || 'text/plain; charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = fileName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export const TextAttachmentPreviewModal: React.FC<TextAttachmentPreviewModalProps> = ({
  target,
  lang,
  currentDraftLength = 0,
  onClose,
  onRevertToText,
  onRemoveStaged,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang],
  );
  const titleId = useId();
  const [content, setContent] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [loadErr, setLoadErr] = useState('');
  const [viewMode, setViewMode] = useState<'rendered' | 'source'>('rendered');
  const [copied, setCopied] = useState(false);
  const [revertWarn, setRevertWarn] = useState<{ count: number; limit: number } | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  const fileName = useMemo(() => {
    if (!target) return '';
    if (target.kind === 'staged') {
      return target.attachment.name || target.attachment.media?.name || target.attachment.file?.name || 'text.txt';
    }
    return target.media.name || target.media.id || 'text.txt';
  }, [target]);

  const mimeType = useMemo(() => {
    if (!target) return '';
    if (target.kind === 'staged') {
      return target.attachment.mimeType || target.attachment.media?.mimeType || target.attachment.file?.type || '';
    }
    return target.media.mimeType || '';
  }, [target]);

  const isMarkdown = useMemo(
    () =>
      Boolean(
        target &&
          isMarkdownAttachment({
            name: fileName,
            mimeType,
            url: target.kind === 'media' ? target.media.url : target.attachment.media?.url,
          }),
      ),
    [target, fileName, mimeType],
  );

  const badgeLabel = useMemo(() => getTextAttachmentBadgeLabel(fileName, mimeType), [fileName, mimeType]);

  const targetKey = useMemo(() => {
    if (!target) return '';
    if (target.kind === 'staged') {
      const hasLocalSource = typeof target.attachment.pastedText === 'string' || Boolean(target.attachment.file);
      return hasLocalSource
        ? `staged:${target.attachment.id}`
        : `staged:${target.attachment.id}:${target.attachment.media?.url || ''}`;
    }
    return `media:${target.media.id}:${target.media.url || ''}:${target.media.localBlobKey || ''}`;
  }, [target]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!target) return;
    setViewMode(isMarkdown ? 'rendered' : 'source');
    setCopied(false);
    setRevertWarn(null);
    setLoadErr('');

    if (target.kind === 'staged') {
      const att = target.attachment;
      if (typeof att.pastedText === 'string') {
        setContent(att.pastedText);
        setLoading(false);
        return;
      }
      let cancelled = false;
      const ctrl = new AbortController();
      setLoading(true);
      setContent('');
      (async () => {
        try {
          if (att.file && typeof att.file.text === 'function') {
            const text = await att.file.text();
            if (!cancelled) setContent(text);
            return;
          }
          if (att.media?.url && att.media.url.startsWith('/api/media/')) {
            const res = await fetchMediaText(att.media.url, ctrl.signal);
            if (!cancelled) setContent(res.text);
            return;
          }
          if (!cancelled) setLoadErr(t('attachmentLoadFailed'));
        } catch (err) {
          if (cancelled || ctrl.signal.aborted) return;
          setLoadErr(err instanceof Error && err.message ? err.message : t('attachmentLoadFailed'));
        } finally {
          if (!cancelled) setLoading(false);
        }
      })();
      return () => {
        cancelled = true;
        ctrl.abort();
      };
    }

    const media = target.media;
    let cancelled = false;
    const ctrl = new AbortController();
    setLoading(true);
    setContent('');
    (async () => {
      try {
        const canFetchRemote =
          Boolean(media.url) && media.url.startsWith('/api/media/') && !isPendingOutboxMediaId(media.id);
        if (canFetchRemote) {
          const res = await fetchMediaText(media.url, ctrl.signal);
          if (!cancelled) setContent(res.text);
          return;
        }
        if (media.localBlobKey) {
          const localText = await chatOutboxStore.getBlobText(media.localBlobKey);
          if (localText !== null) {
            if (!cancelled) setContent(localText);
            return;
          }
        }
        if (!cancelled) setLoadErr(t('attachmentLoadFailed'));
      } catch (err) {
        if (cancelled || ctrl.signal.aborted) return;
        setLoadErr(err instanceof Error && err.message ? err.message : t('attachmentLoadFailed'));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
      ctrl.abort();
    };
  }, [targetKey, isMarkdown, t]);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [target, onClose]);

  const totalChars = useMemo(() => {
    if (content) return content.length;
    if (target?.kind === 'staged' && typeof target.attachment.charCount === 'number') {
      return target.attachment.charCount;
    }
    return 0;
  }, [content, target]);

  const totalLines = useMemo(() => {
    if (content) return countTextLines(content);
    if (target?.kind === 'staged' && typeof target.attachment.lineCount === 'number') {
      return target.attachment.lineCount;
    }
    return 0;
  }, [content, target]);

  const isTruncated = content.length > MAX_TEXT_PREVIEW_CHARS;
  const previewText = useMemo(
    () => (isTruncated ? content.slice(0, MAX_TEXT_PREVIEW_CHARS) : content),
    [content, isTruncated],
  );

  const showRenderedMd = isMarkdown && viewMode === 'rendered' && !loading && !loadErr;
  const hasFencedCode = showRenderedMd && (previewText.includes('```') || previewText.includes('~~~'));
  const hlVer = useSyncExternalStore(
    hasFencedCode ? subscribeSyntaxHighlighter : NOOP_HL_SUBSCRIBE,
    hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
    hasFencedCode ? getSyntaxHighlighterVersion : ZERO_HL_VERSION,
  );

  const renderedHtml = useMemo(() => {
    if (!showRenderedMd) return '';
    void hlVer;
    return renderMarkdownHtml(previewText, t('copy'), {
      details: t('mdDetails'),
      image: t('mdImage'),
    });
  }, [showRenderedMd, previewText, t, hlVer]);

  const handleCopy = useCallback(async () => {
    if (!content) return;
    try {
      await navigator.clipboard.writeText(content);
      setCopied(true);
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
      copyTimerRef.current = window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Ignore clipboard failures
    }
  }, [content]);

  const handleDownload = useCallback(() => {
    if (!target || target.kind !== 'media') return;
    const media = target.media;
    const canDownloadRemote =
      Boolean(media.url) && media.url.startsWith('/api/media/') && !isPendingOutboxMediaId(media.id);
    if (canDownloadRemote) {
      const sep = media.url.includes('?') ? '&' : '?';
      const href = `${media.url}${sep}download=1&name=${encodeURIComponent(fileName)}`;
      const a = document.createElement('a');
      a.href = href;
      a.download = fileName;
      document.body.appendChild(a);
      a.click();
      a.remove();
      return;
    }
    if (content) {
      triggerBlobDownload(fileName, content, mimeType || 'text/plain; charset=utf-8');
    }
  }, [target, fileName, content, mimeType]);

  const handleRevert = useCallback(() => {
    if (!target || target.kind !== 'staged' || !onRevertToText) return;
    const pasted = target.attachment.pastedText;
    if (typeof pasted !== 'string') return;
    const check = canRevertPastedTextToDraft(pasted, currentDraftLength);
    if (!check.allowed) {
      setRevertWarn({ count: check.totalChars, limit: check.limit });
      return;
    }
    const res = onRevertToText(target.attachment.id);
    if (res && !res.ok) {
      setRevertWarn({ count: res.count ?? check.totalChars, limit: res.limit ?? check.limit });
      return;
    }
    onClose();
  }, [target, currentDraftLength, onRevertToText, onClose]);

  const handleRemove = useCallback(() => {
    if (!target || target.kind !== 'staged' || !onRemoveStaged) return;
    onRemoveStaged(target.attachment.id);
    onClose();
  }, [target, onRemoveStaged, onClose]);

  if (!target || typeof document === 'undefined') return null;

  const isStaged = target.kind === 'staged';
  const canShowRevert = isStaged && typeof target.attachment.pastedText === 'string' && Boolean(onRevertToText);

  return createPortal(
    <div
      className="dlg-wrap open text-att-modal"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="dlg wide text-att-dlg">
        <div className="dlg-h text-att-hd">
          <div className="text-att-hd-main">
            <div className="text-att-title-row">
              <span className="text-att-badge">{badgeLabel}</span>
              <h3 id={titleId} className="text-att-title" title={fileName}>
                {fileName}
              </h3>
            </div>
            {(totalChars > 0 || totalLines > 0) && (
              <p className="text-att-meta">
                {t('attachmentTextMeta', {
                  chars: totalChars.toLocaleString(),
                  lines: totalLines.toLocaleString(),
                })}
              </p>
            )}
          </div>

          <div className="text-att-hd-tools">
            {isMarkdown && !loading && !loadErr && (
              <div className="text-att-seg" role="group" aria-label={t('attachmentPreview')}>
                <button
                  type="button"
                  className={`text-att-seg-btn${viewMode === 'rendered' ? ' active' : ''}`}
                  aria-pressed={viewMode === 'rendered'}
                  onClick={() => setViewMode('rendered')}
                >
                  {t('previewRendered')}
                </button>
                <button
                  type="button"
                  className={`text-att-seg-btn${viewMode === 'source' ? ' active' : ''}`}
                  aria-pressed={viewMode === 'source'}
                  onClick={() => setViewMode('source')}
                >
                  {t('previewSource')}
                </button>
              </div>
            )}
            <button
              type="button"
              className="ghost text-att-close"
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

        <div className="dlg-b text-att-body">
          {revertWarn && (
            <div className="text-att-banner is-warn" role="alert">
              {t('attachmentRevertTooLong', {
                count: revertWarn.count.toLocaleString(),
                limit: revertWarn.limit.toLocaleString(),
              })}
            </div>
          )}

          {isTruncated && !loading && !loadErr && (
            <div className="text-att-banner is-info" role="status">
              {t('attachmentPreviewTruncated', {
                shown: MAX_TEXT_PREVIEW_CHARS.toLocaleString(),
                total: content.length.toLocaleString(),
              })}
            </div>
          )}

          {loading ? (
            <div className="text-att-state">{t('loading')}</div>
          ) : loadErr ? (
            <div className="text-att-state is-err" role="alert">
              <div>{t('attachmentLoadFailed')}</div>
              {loadErr !== t('attachmentLoadFailed') && <div className="text-att-err-detail">{loadErr}</div>}
            </div>
          ) : showRenderedMd ? (
            <div className="md text-att-md" dangerouslySetInnerHTML={{ __html: renderedHtml }} />
          ) : (
            <pre className="text-att-pre">
              <code>{previewText}</code>
            </pre>
          )}
        </div>

        <div className="dlg-f text-att-foot">
          <div className="text-att-foot-start">
            {canShowRevert && (
              <button type="button" className="btn" onClick={handleRevert}>
                {t('attachmentRevertToText')}
              </button>
            )}
            {isStaged && onRemoveStaged && (
              <button type="button" className="btn ghost-bad" onClick={handleRemove}>
                {t('attachmentRemove')}
              </button>
            )}
          </div>
          <div className="text-att-foot-end">
            <button
              type="button"
              className="btn"
              disabled={loading || Boolean(loadErr) || !content}
              onClick={() => void handleCopy()}
            >
              {copied ? t('contentCopied') : t('copyContent')}
            </button>
            {!isStaged && (
              <button
                type="button"
                className="btn"
                disabled={loading && !target.media.url}
                onClick={handleDownload}
              >
                {t('downloadFile')}
              </button>
            )}
            <button type="button" className="btn go" onClick={onClose}>
              {t('close')}
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
};
