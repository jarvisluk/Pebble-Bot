import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ResolvedLang, WorkspaceFileContent } from '../types';
import { translate } from '../lib/i18n';
import { renderMarkdownHtml } from '../lib/markdown';
import {
  highlightLinesHtml,
  inferLanguageFromPath,
  normalizeHighlightLang,
  parseCsvRows,
} from '../lib/syntaxHighlight';
import { formatFileSize } from './ChatView';

export type EffectivePreviewKind =
  | 'image'
  | 'svg'
  | 'markdown'
  | 'html'
  | 'code'
  | 'csv'
  | 'diff'
  | 'pdf'
  | 'audio'
  | 'video'
  | 'text'
  | 'binary';

const CSV_EXT_RE = /\.(csv|tsv)$/i;
const TSV_EXT_RE = /\.tsv$/i;
const JSON_EXT_RE = /\.(json|jsonc)$/i;
const SVG_EXT_RE = /\.svg$/i;
const HTML_EXT_RE = /\.(html|htm|xhtml)$/i;
const DIFF_EXT_RE = /\.(diff|patch)$/i;
const MD_EXT_RE = /\.(md|markdown|mdx)$/i;
const PDF_EXT_RE = /\.pdf$/i;
const AUDIO_EXT_RE = /\.(mp3|wav|ogg|m4a|aac|flac|opus|weba)$/i;
const VIDEO_EXT_RE = /\.(mp4|webm|mov|m4v|ogv)$/i;

export function resolveEffectivePreviewKind(
  preview: WorkspaceFileContent,
  filePath: string
): EffectivePreviewKind {
  const kind = preview.kind;
  if (kind && kind !== 'text') return kind;

  const target = (preview.path || filePath || preview.name || '').trim();
  const mime = (preview.mimeType || '').split(';')[0].trim().toLowerCase();

  if (mime === 'image/svg+xml' || SVG_EXT_RE.test(target)) return 'svg';
  if (mime === 'text/html' || HTML_EXT_RE.test(target)) return 'html';
  if (mime === 'text/csv' || mime === 'text/tab-separated-values' || CSV_EXT_RE.test(target)) {
    return 'csv';
  }
  if (mime === 'text/x-diff' || mime === 'text/x-patch' || DIFF_EXT_RE.test(target)) {
    return 'diff';
  }
  if (mime === 'application/pdf' || PDF_EXT_RE.test(target)) return 'pdf';
  if (mime.startsWith('audio/') || AUDIO_EXT_RE.test(target)) return 'audio';
  if (mime.startsWith('video/') || VIDEO_EXT_RE.test(target)) return 'video';
  if (mime === 'text/markdown' || MD_EXT_RE.test(target)) return 'markdown';
  if (preview.language && normalizeHighlightLang(preview.language)) return 'code';
  if (inferLanguageFromPath(target, mime)) return 'code';
  return 'text';
}

function isJsonFile(preview: WorkspaceFileContent, filePath: string, lang: string): boolean {
  if (lang === 'json') return true;
  const target = preview.path || filePath || preview.name || '';
  const mime = (preview.mimeType || '').split(';')[0].trim().toLowerCase();
  return JSON_EXT_RE.test(target) || mime === 'application/json' || mime.endsWith('+json');
}

function isTsvFile(preview: WorkspaceFileContent, filePath: string): boolean {
  const target = preview.path || filePath || preview.name || '';
  const mime = (preview.mimeType || '').split(';')[0].trim().toLowerCase();
  return TSV_EXT_RE.test(target) || mime === 'text/tab-separated-values';
}

function tryFormatJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function highlightMatchesInHtml(html: string, query: string, activeLineMatch: boolean): string {
  if (!query) return html;
  const lowerQ = query.toLowerCase();
  const qLen = lowerQ.length;
  // Walk text nodes outside HTML tags and escape-aware wrap matches with <mark>
  let out = '';
  let i = 0;
  const n = html.length;
  let firstInLine = activeLineMatch;
  while (i < n) {
    const lt = html.indexOf('<', i);
    const textEnd = lt === -1 ? n : lt;
    if (textEnd > i) {
      const chunk = html.slice(i, textEnd);
      const lowerChunk = chunk.toLowerCase();
      let pos = 0;
      let idx = lowerChunk.indexOf(lowerQ, pos);
      while (idx !== -1) {
        out += chunk.slice(pos, idx);
        const cls = firstInLine ? 'fp-find-hit is-current' : 'fp-find-hit';
        out += `<mark class="${cls}">${chunk.slice(idx, idx + qLen)}</mark>`;
        firstInLine = false;
        pos = idx + qLen;
        idx = lowerChunk.indexOf(lowerQ, pos);
      }
      out += chunk.slice(pos);
    }
    if (lt === -1) break;
    const gt = html.indexOf('>', lt);
    if (gt === -1) {
      out += html.slice(lt);
      break;
    }
    out += html.slice(lt, gt + 1);
    i = gt + 1;
  }
  return out;
}

export interface FilePreviewContentProps {
  preview: WorkspaceFileContent;
  filePath: string;
  rawUrl: string;
  lang: ResolvedLang;
  loadingFull?: boolean;
  onDownload: () => void;
  onLoadFullFile?: () => void;
  onToast: (msg: string) => void;
}

export const FilePreviewContent: React.FC<FilePreviewContentProps> = React.memo(
  ({
    preview,
    filePath,
    rawUrl,
    lang,
    loadingFull = false,
    onDownload,
    onLoadFullFile,
    onToast,
  }) => {
    const t = useCallback(
      (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
      [lang]
    );

    const effectiveKind = useMemo(
      () => resolveEffectivePreviewKind(preview, filePath),
      [preview, filePath]
    );

    const detectedLang = useMemo(() => {
      if (effectiveKind === 'diff') return 'diff';
      const explicit = normalizeHighlightLang(preview.language);
      if (explicit) return explicit;
      return inferLanguageFromPath(preview.path || filePath || preview.name, preview.mimeType);
    }, [effectiveKind, preview.language, preview.path, preview.name, preview.mimeType, filePath]);

    const jsonCapable = useMemo(
      () =>
        (effectiveKind === 'code' || effectiveKind === 'text') &&
        isJsonFile(preview, filePath, detectedLang),
      [effectiveKind, preview, filePath, detectedLang]
    );

    const hasModeToggle =
      effectiveKind === 'markdown' ||
      effectiveKind === 'html' ||
      effectiveKind === 'svg' ||
      effectiveKind === 'csv';

    const [viewMode, setViewMode] = useState<'rendered' | 'source'>('rendered');
    const [wordWrap, setWordWrap] = useState(false);
    const [showLineNumbers, setShowLineNumbers] = useState(true);
    const [formatJson, setFormatJson] = useState(false);
    const [copied, setCopied] = useState(false);
    const [zoom, setZoom] = useState(1);
    const [imgSize, setImgSize] = useState<{ w: number; h: number } | null>(null);
    const [findOpen, setFindOpen] = useState(false);
    const [findQuery, setFindQuery] = useState('');
    const [findIndex, setFindIndex] = useState(0);

    const containerRef = useRef<HTMLDivElement>(null);
    const findInputRef = useRef<HTMLInputElement>(null);
    const copyTimerRef = useRef<number | null>(null);

    useEffect(() => {
      setViewMode('rendered');
      setFormatJson(false);
      setZoom(1);
      setImgSize(null);
      setFindOpen(false);
      setFindQuery('');
      setFindIndex(0);
    }, [preview.path, filePath, effectiveKind]);

    useEffect(() => {
      return () => {
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
      };
    }, []);

    const isSourceMode =
      effectiveKind === 'code' ||
      effectiveKind === 'text' ||
      effectiveKind === 'diff' ||
      (hasModeToggle && viewMode === 'source');

    const rawContent = preview.content || '';
    const displayContent = useMemo(() => {
      if (jsonCapable && formatJson && isSourceMode) {
        return tryFormatJson(rawContent);
      }
      return rawContent;
    }, [jsonCapable, formatJson, isSourceMode, rawContent]);

    const sourceLines = useMemo(
      () => (isSourceMode ? displayContent.split('\n') : []),
      [isSourceMode, displayContent]
    );

    const highlightedLines = useMemo(() => {
      if (!isSourceMode) return [];
      const langForHighlight =
        effectiveKind === 'diff'
          ? 'diff'
          : effectiveKind === 'svg'
            ? 'xml'
            : effectiveKind === 'html'
              ? 'html'
              : effectiveKind === 'markdown'
                ? ''
                : detectedLang;
      return highlightLinesHtml(displayContent, langForHighlight);
    }, [isSourceMode, effectiveKind, displayContent, detectedLang]);

    const matchLineIndices = useMemo(() => {
      const q = findQuery.trim().toLowerCase();
      if (!findOpen || !q || !isSourceMode) return [];
      const hits: number[] = [];
      for (let i = 0; i < sourceLines.length; i += 1) {
        if (sourceLines[i].toLowerCase().includes(q)) {
          hits.push(i);
        }
      }
      return hits;
    }, [findOpen, findQuery, isSourceMode, sourceLines]);

    useEffect(() => {
      setFindIndex(0);
    }, [findQuery]);

    useEffect(() => {
      if (!findOpen || matchLineIndices.length === 0) return;
      const clamped = ((findIndex % matchLineIndices.length) + matchLineIndices.length) % matchLineIndices.length;
      const lineIdx = matchLineIndices[clamped];
      const el = containerRef.current?.querySelector(`[data-fp-line="${lineIdx}"]`);
      if (el && typeof el.scrollIntoView === 'function') {
        el.scrollIntoView({ block: 'nearest' });
      }
    }, [findOpen, findIndex, matchLineIndices]);

    const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f' && isSourceMode) {
        e.preventDefault();
        setFindOpen(true);
        requestAnimationFrame(() => findInputRef.current?.focus());
      } else if (e.key === 'Escape' && findOpen) {
        e.preventDefault();
        setFindOpen(false);
      }
    };

    const handleCopyContent = async () => {
      try {
        await navigator.clipboard.writeText(displayContent);
        setCopied(true);
        onToast(t('contentCopied'));
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = window.setTimeout(() => setCopied(false), 1800);
      } catch {
        onToast(t('failed'));
      }
    };

    const markdownHtml = useMemo(
      () =>
        effectiveKind === 'markdown' && viewMode === 'rendered'
          ? renderMarkdownHtml(rawContent, t('copy'), {
              details: t('mdDetails'),
              image: t('mdImage'),
            })
          : '',
      [effectiveKind, viewMode, rawContent, t]
    );

    const svgDataUrl = useMemo(() => {
      if (effectiveKind !== 'svg') return '';
      return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(rawContent)}`;
    }, [effectiveKind, rawContent]);

    const csvRows = useMemo(() => {
      if (effectiveKind !== 'csv' || viewMode !== 'rendered') return [];
      const delim = isTsvFile(preview, filePath) ? '\t' : ',';
      return parseCsvRows(rawContent, delim);
    }, [effectiveKind, viewMode, preview, filePath, rawContent]);

    const activeMatchLine =
      matchLineIndices.length > 0
        ? matchLineIndices[((findIndex % matchLineIndices.length) + matchLineIndices.length) % matchLineIndices.length]
        : -1;

    const showToolbar =
      hasModeToggle ||
      isSourceMode ||
      effectiveKind === 'image';

    const showTruncationBanner =
      Boolean(preview.truncated) &&
      effectiveKind !== 'binary' &&
      effectiveKind !== 'image' &&
      effectiveKind !== 'pdf' &&
      effectiveKind !== 'audio' &&
      effectiveKind !== 'video';

    const safeFindIdx =
      matchLineIndices.length > 0
        ? ((findIndex % matchLineIndices.length) + matchLineIndices.length) % matchLineIndices.length
        : 0;

    if (effectiveKind === 'binary') {
      return (
        <div className="ws-binary-card">
          <div className="ws-binary-name">{preview.name}</div>
          <div className="ws-binary-meta">
            {preview.mimeType} · {formatFileSize(preview.size) || '0 B'}
          </div>
          <p className="ws-binary-hint">{t('binaryFileHint')}</p>
          <button type="button" className="btn go" onClick={onDownload}>
            {t('downloadFile')}
          </button>
        </div>
      );
    }

    return (
      <div
        ref={containerRef}
        className="fp-root"
        tabIndex={-1}
        onKeyDown={handleKeyDown}
      >
        {showToolbar && (
          <div className="fp-toolbar" role="toolbar" aria-label={preview.name}>
            <div className="fp-toolbar-left">
              {hasModeToggle && (
                <div className="fp-seg" role="group">
                  <button
                    type="button"
                    className={`fp-seg-btn${viewMode === 'rendered' ? ' active' : ''}`}
                    onClick={() => setViewMode('rendered')}
                  >
                    {effectiveKind === 'csv' ? t('previewTable') : t('previewRendered')}
                  </button>
                  <button
                    type="button"
                    className={`fp-seg-btn${viewMode === 'source' ? ' active' : ''}`}
                    onClick={() => setViewMode('source')}
                  >
                    {t('previewSource')}
                  </button>
                </div>
              )}

              {detectedLang && isSourceMode && (
                <span className="fp-lang-badge">{detectedLang}</span>
              )}

              {effectiveKind === 'image' && imgSize && (
                <span className="fp-meta-badge">
                  {imgSize.w} × {imgSize.h}
                </span>
              )}
            </div>

            <div className="fp-toolbar-right">
              {effectiveKind === 'image' && (
                <>
                  <button
                    type="button"
                    className="fp-btn"
                    aria-label="-"
                    onClick={() => setZoom((z) => Math.max(0.25, Math.round((z - 0.25) * 100) / 100))}
                  >
                    −
                  </button>
                  <button
                    type="button"
                    className="fp-btn fp-zoom-val"
                    title={t('zoomReset')}
                    onClick={() => setZoom(1)}
                  >
                    {Math.round(zoom * 100)}%
                  </button>
                  <button
                    type="button"
                    className="fp-btn"
                    aria-label="+"
                    onClick={() => setZoom((z) => Math.min(4, Math.round((z + 0.25) * 100) / 100))}
                  >
                    +
                  </button>
                </>
              )}

              {jsonCapable && isSourceMode && (
                <button
                  type="button"
                  className={`fp-btn${formatJson ? ' active' : ''}`}
                  onClick={() => setFormatJson((v) => !v)}
                >
                  {formatJson ? t('rawJson') : t('formatJson')}
                </button>
              )}

              {isSourceMode && (
                <>
                  <button
                    type="button"
                    className={`fp-btn${showLineNumbers ? ' active' : ''}`}
                    aria-pressed={showLineNumbers}
                    onClick={() => setShowLineNumbers((v) => !v)}
                  >
                    {t('lineNumbers')}
                  </button>
                  <button
                    type="button"
                    className={`fp-btn${wordWrap ? ' active' : ''}`}
                    aria-pressed={wordWrap}
                    onClick={() => setWordWrap((v) => !v)}
                  >
                    {t('wordWrap')}
                  </button>
                  <button
                    type="button"
                    className={`fp-btn${findOpen ? ' active' : ''}`}
                    aria-label={t('findInFile')}
                    title={t('findInFile')}
                    onClick={() => {
                      setFindOpen((prev) => {
                        const next = !prev;
                        if (next) {
                          requestAnimationFrame(() => findInputRef.current?.focus());
                        }
                        return next;
                      });
                    }}
                  >
                    {t('findInFile')}
                  </button>
                </>
              )}

              {(isSourceMode || hasModeToggle) && (
                <button
                  type="button"
                  className={`fp-btn${copied ? ' active' : ''}`}
                  onClick={() => void handleCopyContent()}
                >
                  {copied ? t('contentCopied') : t('copyContent')}
                </button>
              )}
            </div>
          </div>
        )}

        {findOpen && isSourceMode && (
          <div className="fp-find-bar">
            <input
              ref={findInputRef}
              type="search"
              className="fp-find-input"
              value={findQuery}
              placeholder={t('findInFilePh')}
              aria-label={t('findInFile')}
              onChange={(e) => setFindQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && matchLineIndices.length > 0) {
                  e.preventDefault();
                  setFindIndex((i) => (e.shiftKey ? i - 1 : i + 1));
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  setFindOpen(false);
                }
              }}
            />
            <span className="fp-find-count">
              {findQuery.trim()
                ? matchLineIndices.length > 0
                  ? t('findMatches', {
                      cur: safeFindIdx + 1,
                      total: matchLineIndices.length,
                    })
                  : t('findNoMatch')
                : ''}
            </span>
            <button
              type="button"
              className="fp-btn"
              disabled={matchLineIndices.length === 0}
              aria-label="Previous match"
              onClick={() => setFindIndex((i) => i - 1)}
            >
              ↑
            </button>
            <button
              type="button"
              className="fp-btn"
              disabled={matchLineIndices.length === 0}
              aria-label="Next match"
              onClick={() => setFindIndex((i) => i + 1)}
            >
              ↓
            </button>
            <button
              type="button"
              className="fp-btn"
              aria-label="Close find bar"
              onClick={() => setFindOpen(false)}
            >
              ✕
            </button>
          </div>
        )}

        {showTruncationBanner && (
          <div className="note ws-trunc-note fp-trunc-banner">
            <span>
              {t('fileTruncatedHint', {
                size: formatFileSize(preview.content?.length || 0) || '256 KB',
              })}
            </span>
            {onLoadFullFile && (
              <button
                type="button"
                className="btn fp-load-full-btn"
                disabled={loadingFull}
                onClick={onLoadFullFile}
              >
                {loadingFull ? t('loading') : t('loadFullFile')}
              </button>
            )}
          </div>
        )}

        <div className="fp-body">
          {effectiveKind === 'image' && (
            <div className="ws-img-wrap fp-img-wrap">
              {rawUrl && (
                <img
                  src={rawUrl}
                  alt={preview.name}
                  className="ws-img fp-img"
                  style={zoom !== 1 ? { width: `${Math.round(zoom * 100)}%`, maxWidth: 'none', maxHeight: 'none' } : undefined}
                  onLoad={(e) => {
                    const img = e.currentTarget;
                    if (img.naturalWidth && img.naturalHeight) {
                      setImgSize({ w: img.naturalWidth, h: img.naturalHeight });
                    }
                  }}
                  onClick={() => setZoom((z) => (z === 1 ? 2 : 1))}
                />
              )}
            </div>
          )}

          {effectiveKind === 'svg' && viewMode === 'rendered' && (
            <div className="fp-checkerboard">
              <img src={svgDataUrl} alt={preview.name} className="fp-svg-img" />
            </div>
          )}

          {effectiveKind === 'html' && viewMode === 'rendered' && (
            <div className="fp-frame-wrap">
              <iframe
                className="fp-html-frame"
                sandbox="allow-scripts"
                srcDoc={rawContent}
                title={preview.name}
              />
            </div>
          )}

          {effectiveKind === 'pdf' && (
            <div className="fp-frame-wrap">
              {rawUrl ? (
                <iframe className="fp-pdf-frame" src={rawUrl} title={preview.name} />
              ) : (
                <div className="ws-empty">{t('loading')}</div>
              )}
            </div>
          )}

          {effectiveKind === 'audio' && (
            <div className="fp-media-card">
              <div className="ws-binary-name">{preview.name}</div>
              {rawUrl ? (
                <audio className="fp-audio" controls src={rawUrl}>
                  {t('previewUnsupportedMedia')}
                </audio>
              ) : (
                <div className="ws-empty">{t('loading')}</div>
              )}
              <button type="button" className="btn" onClick={onDownload}>
                {t('downloadFile')}
              </button>
            </div>
          )}

          {effectiveKind === 'video' && (
            <div className="fp-media-card fp-media-video">
              {rawUrl ? (
                <video className="fp-video" controls playsInline src={rawUrl}>
                  {t('previewUnsupportedMedia')}
                </video>
              ) : (
                <div className="ws-empty">{t('loading')}</div>
              )}
              <button type="button" className="btn" onClick={onDownload}>
                {t('downloadFile')}
              </button>
            </div>
          )}

          {effectiveKind === 'markdown' && viewMode === 'rendered' && (
            <div
              className="md ws-md fp-md-pad"
              data-file-path={preview.path || filePath}
              dangerouslySetInnerHTML={{ __html: markdownHtml }}
            />
          )}

          {effectiveKind === 'csv' && viewMode === 'rendered' && (
            <div className="fp-csv-wrap">
              {csvRows.length === 0 ? (
                <div className="ws-empty">{t('emptyFolder')}</div>
              ) : (
                <table className="fp-csv-table">
                  <thead>
                    <tr>
                      {showLineNumbers && <th className="fp-csv-idx">#</th>}
                      {csvRows[0].map((cell, ci) => (
                        <th key={ci}>{cell}</th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {csvRows.slice(1).map((row, ri) => (
                      <tr key={ri}>
                        {showLineNumbers && <td className="fp-csv-idx">{ri + 1}</td>}
                        {csvRows[0].map((_, ci) => (
                          <td key={ci}>{row[ci] ?? ''}</td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          )}

          {isSourceMode && (
            <div className={`fp-code-wrap${wordWrap ? ' is-wrap' : ''}`}>
              <div className="fp-code-table" role="region" aria-label={preview.name}>
                {sourceLines.map((rawLine, idx) => {
                  const isDiff = effectiveKind === 'diff';
                  let rowCls = 'fp-line';
                  if (isDiff) {
                    if (rawLine.startsWith('@@')) rowCls += ' fp-diff-hunk';
                    else if (
                      rawLine.startsWith('+++') ||
                      rawLine.startsWith('---') ||
                      rawLine.startsWith('diff ') ||
                      rawLine.startsWith('index ')
                    ) {
                      rowCls += ' fp-diff-meta';
                    } else if (rawLine.startsWith('+')) {
                      rowCls += ' fp-diff-add';
                    } else if (rawLine.startsWith('-')) {
                      rowCls += ' fp-diff-del';
                    }
                  }
                  const q = findOpen ? findQuery.trim() : '';
                  const lineHtml = q
                    ? highlightMatchesInHtml(
                        highlightedLines[idx] ?? '',
                        q,
                        idx === activeMatchLine
                      )
                    : highlightedLines[idx] ?? '';
                  if (idx === activeMatchLine) rowCls += ' fp-line-match';
                  return (
                    <div key={idx} className={rowCls} data-fp-line={idx}>
                      {showLineNumbers && (
                        <span className="fp-ln" aria-hidden="true">
                          {idx + 1}
                        </span>
                      )}
                      <span
                        className="fp-code-cell"
                        dangerouslySetInnerHTML={{ __html: lineHtml || ' ' }}
                      />
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </div>
      </div>
    );
  }
);
