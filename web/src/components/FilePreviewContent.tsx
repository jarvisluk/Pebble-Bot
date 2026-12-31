import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ResolvedLang, WorkspaceFileContent, XlsxWorkbook } from '../types';
import { translate } from '../lib/i18n';
import { renderMarkdownHtml } from '../lib/markdown';
import {
  highlightLinesHtml,
  highlightMatchesInHtml,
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
  | 'xlsx'
  | 'diff'
  | 'pdf'
  | 'audio'
  | 'video'
  | 'text'
  | 'binary';

const CSV_EXT_RE = /\.(csv|tsv)$/i;
const XLSX_EXT_RE = /\.xlsx$/i;
const TSV_EXT_RE = /\.tsv$/i;
const JSON_EXT_RE = /\.(json|jsonc)$/i;
const SVG_EXT_RE = /\.svg$/i;
const HTML_EXT_RE = /\.(html|htm|xhtml)$/i;
const DIFF_EXT_RE = /\.(diff|patch)$/i;
const MD_EXT_RE = /\.(md|markdown|mdx)$/i;
const PDF_EXT_RE = /\.pdf$/i;
const AUDIO_EXT_RE = /\.(mp3|wav|ogg|m4a|aac|flac|opus|weba)$/i;
const VIDEO_EXT_RE = /\.(mp4|webm|mov|m4v|ogv)$/i;

const CODE_VIRT_THRESHOLD = 400;
const CODE_ROW_HEIGHT = 20;
const CODE_OVERSCAN = 30;
const WRAP_CHUNK_SIZE = 400;
const CSV_VIRT_THRESHOLD = 300;
const CSV_ROW_HEIGHT = 28;
const CSV_OVERSCAN = 20;
const FIND_DEBOUNCE_MS = 120;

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
  if (
    mime === 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' ||
    mime === 'application/vnd.ms-excel.sheet.macroenabled.12' ||
    XLSX_EXT_RE.test(target)
  ) {
    return 'xlsx';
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
    const [debouncedFindQuery, setDebouncedFindQuery] = useState('');
    const [findIndex, setFindIndex] = useState(0);
    const [codeScrollTop, setCodeScrollTop] = useState(0);
    const [codeViewportH, setCodeViewportH] = useState(600);
    const [wrapLimit, setWrapLimit] = useState(WRAP_CHUNK_SIZE);
    const [csvScrollTop, setCsvScrollTop] = useState(0);
    const [csvViewportH, setCsvViewportH] = useState(600);
    const [xlsxSheetIdx, setXlsxSheetIdx] = useState(0);

    const containerRef = useRef<HTMLDivElement>(null);
    const codeWrapRef = useRef<HTMLDivElement>(null);
    const csvWrapRef = useRef<HTMLDivElement>(null);
    const codeScrollRafRef = useRef<number | null>(null);
    const csvScrollRafRef = useRef<number | null>(null);
    const findInputRef = useRef<HTMLInputElement>(null);
    const copyTimerRef = useRef<number | null>(null);

    useEffect(() => {
      setViewMode('rendered');
      setFormatJson(false);
      setZoom(1);
      setImgSize(null);
      setFindOpen(false);
      setFindQuery('');
      setDebouncedFindQuery('');
      setFindIndex(0);
      setCodeScrollTop(0);
      setWrapLimit(WRAP_CHUNK_SIZE);
      setCsvScrollTop(0);
      setXlsxSheetIdx(0);
      if (codeWrapRef.current) codeWrapRef.current.scrollTop = 0;
      if (csvWrapRef.current) csvWrapRef.current.scrollTop = 0;
    }, [preview.path, filePath, effectiveKind]);

    useEffect(() => {
      return () => {
        if (copyTimerRef.current !== null) {
          window.clearTimeout(copyTimerRef.current);
        }
        if (codeScrollRafRef.current !== null) {
          window.cancelAnimationFrame(codeScrollRafRef.current);
        }
        if (csvScrollRafRef.current !== null) {
          window.cancelAnimationFrame(csvScrollRafRef.current);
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

    const isLargeSource = sourceLines.length > CODE_VIRT_THRESHOLD;
    const isCodeVirtualized = isSourceMode && !wordWrap && isLargeSource;
    const isWrapChunked = isSourceMode && wordWrap && isLargeSource;

    const langForHighlight = useMemo(() => {
      if (effectiveKind === 'diff') return 'diff';
      if (effectiveKind === 'svg') return 'xml';
      if (effectiveKind === 'html') return 'html';
      if (effectiveKind === 'markdown') return '';
      return detectedLang;
    }, [effectiveKind, detectedLang]);

    // Cached strictly per (displayContent, langForHighlight) so find/wrap/line-number toggles never re-highlight.
    const highlightedLines = useMemo(() => {
      if (!isSourceMode) return [];
      return highlightLinesHtml(displayContent, langForHighlight);
    }, [isSourceMode, displayContent, langForHighlight]);

    // Debounce find-in-file queries for large files so typing remains responsive.
    useEffect(() => {
      if (!findOpen) {
        setDebouncedFindQuery('');
        return;
      }
      if (!isLargeSource) {
        setDebouncedFindQuery(findQuery);
        return;
      }
      const timer = window.setTimeout(() => {
        setDebouncedFindQuery(findQuery);
      }, FIND_DEBOUNCE_MS);
      return () => window.clearTimeout(timer);
    }, [findOpen, findQuery, isLargeSource]);

    // Lazy lowercase cache computed only when find bar is open.
    const lowerSourceLines = useMemo(() => {
      if (!findOpen || !isSourceMode) return null;
      return sourceLines.map((line) => line.toLowerCase());
    }, [findOpen, isSourceMode, sourceLines]);

    const matchLineIndices = useMemo(() => {
      const q = debouncedFindQuery.trim().toLowerCase();
      if (!findOpen || !q || !lowerSourceLines) return [];
      const hits: number[] = [];
      for (let i = 0; i < lowerSourceLines.length; i += 1) {
        if (lowerSourceLines[i].includes(q)) {
          hits.push(i);
        }
      }
      return hits;
    }, [findOpen, debouncedFindQuery, lowerSourceLines]);

    useEffect(() => {
      setFindIndex(0);
    }, [debouncedFindQuery]);

    const activeMatchLine =
      matchLineIndices.length > 0
        ? matchLineIndices[((findIndex % matchLineIndices.length) + matchLineIndices.length) % matchLineIndices.length]
        : -1;

    useEffect(() => {
      if (!isSourceMode) return;
      const el = codeWrapRef.current;
      if (!el) return;
      const measure = () => {
        if (el.clientHeight > 0) setCodeViewportH(el.clientHeight);
      };
      measure();
      if (typeof ResizeObserver === 'undefined') return;
      const ro = new ResizeObserver(measure);
      ro.observe(el);
      return () => ro.disconnect();
    }, [isSourceMode, wordWrap]);

    const xlsxWorkbook = useMemo<XlsxWorkbook | null>(() => {
      if (effectiveKind !== 'xlsx' || !rawContent) return null;
      try {
        const parsed = JSON.parse(rawContent) as XlsxWorkbook;
        if (parsed && Array.isArray(parsed.sheets)) return parsed;
      } catch {
        return null;
      }
      return null;
    }, [effectiveKind, rawContent]);

    const activeXlsxSheet = useMemo(() => {
      if (!xlsxWorkbook || xlsxWorkbook.sheets.length === 0) return null;
      const safeIdx = Math.min(Math.max(0, xlsxSheetIdx), xlsxWorkbook.sheets.length - 1);
      return xlsxWorkbook.sheets[safeIdx] || null;
    }, [xlsxWorkbook, xlsxSheetIdx]);

    const csvRows = useMemo(() => {
      if (effectiveKind === 'xlsx') {
        return activeXlsxSheet?.rows || [];
      }
      if (effectiveKind !== 'csv' || viewMode !== 'rendered') return [];
      const delim = isTsvFile(preview, filePath) ? '\t' : ',';
      return parseCsvRows(rawContent, delim);
    }, [effectiveKind, viewMode, preview, filePath, rawContent, activeXlsxSheet]);

    const csvBodyRows = useMemo(() => (csvRows.length > 1 ? csvRows.slice(1) : []), [csvRows]);
    const isTableView =
      (effectiveKind === 'csv' && viewMode === 'rendered') || effectiveKind === 'xlsx';
    const isCsvVirtualized = isTableView && csvBodyRows.length > CSV_VIRT_THRESHOLD;

    useEffect(() => {
      if (!isCsvVirtualized) return;
      const el = csvWrapRef.current;
      if (!el) return;
      const measure = () => {
        if (el.clientHeight > 0) setCsvViewportH(el.clientHeight);
      };
      measure();
      if (typeof ResizeObserver === 'undefined') return;
      const ro = new ResizeObserver(measure);
      ro.observe(el);
      return () => ro.disconnect();
    }, [isCsvVirtualized]);

    useEffect(() => {
      if (!findOpen || activeMatchLine < 0) return;
      if (isCodeVirtualized && codeWrapRef.current) {
        const targetTop = Math.max(
          0,
          activeMatchLine * CODE_ROW_HEIGHT - Math.floor(codeViewportH / 2) + CODE_ROW_HEIGHT
        );
        codeWrapRef.current.scrollTop = targetTop;
        setCodeScrollTop(targetTop);
        return;
      }
      if (isWrapChunked && activeMatchLine >= wrapLimit) {
        setWrapLimit(Math.min(sourceLines.length, activeMatchLine + WRAP_CHUNK_SIZE));
        requestAnimationFrame(() => {
          const el = containerRef.current?.querySelector(`[data-fp-line="${activeMatchLine}"]`);
          if (el && typeof el.scrollIntoView === 'function') {
            el.scrollIntoView({ block: 'nearest' });
          }
        });
        return;
      }
      const el = containerRef.current?.querySelector(`[data-fp-line="${activeMatchLine}"]`);
      if (el && typeof el.scrollIntoView === 'function') {
        el.scrollIntoView({ block: 'nearest' });
      }
    }, [findOpen, activeMatchLine, isCodeVirtualized, isWrapChunked, wrapLimit, sourceLines.length, codeViewportH]);

    const handleCodeScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
      const target = e.currentTarget;
      const nextTop = target.scrollTop;
      const nearBottom = target.scrollHeight - (nextTop + target.clientHeight) < 400;
      if (codeScrollRafRef.current !== null) return;
      codeScrollRafRef.current = window.requestAnimationFrame(() => {
        codeScrollRafRef.current = null;
        if (isCodeVirtualized) {
          setCodeScrollTop(nextTop);
        }
        if (isWrapChunked && nearBottom) {
          setWrapLimit((prev) =>
            prev < sourceLines.length ? Math.min(sourceLines.length, prev + WRAP_CHUNK_SIZE) : prev
          );
        }
      });
    }, [isCodeVirtualized, isWrapChunked, sourceLines.length]);

    const handleCsvScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
      const nextTop = e.currentTarget.scrollTop;
      if (csvScrollRafRef.current !== null) return;
      csvScrollRafRef.current = window.requestAnimationFrame(() => {
        csvScrollRafRef.current = null;
        setCsvScrollTop(nextTop);
      });
    }, []);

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

    const showToolbar =
      hasModeToggle ||
      isSourceMode ||
      effectiveKind === 'image' ||
      effectiveKind === 'xlsx';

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

              {effectiveKind === 'xlsx' && xlsxWorkbook && (
                <div className="fp-xlsx-sheets" role="tablist" aria-label={t('previewSpreadsheet')}>
                  {xlsxWorkbook.sheets.map((sh, idx) => {
                    const isActive = idx === Math.min(xlsxSheetIdx, xlsxWorkbook.sheets.length - 1);
                    return (
                      <button
                        key={`${sh.name}-${idx}`}
                        type="button"
                        role="tab"
                        aria-selected={isActive}
                        className={`fp-xlsx-sheet-btn${isActive ? ' active' : ''}`}
                        onClick={() => {
                          setXlsxSheetIdx(idx);
                          setCsvScrollTop(0);
                          if (csvWrapRef.current) csvWrapRef.current.scrollTop = 0;
                        }}
                      >
                        {sh.name}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="fp-toolbar-right">
              {effectiveKind === 'xlsx' && activeXlsxSheet && (
                <span className="fp-meta-badge">
                  {t('xlsxSheetsCount', { n: xlsxWorkbook?.sheetCount || xlsxWorkbook?.sheets.length || 1 })}
                  {activeXlsxSheet.totalRows > 0 ? ` · ${activeXlsxSheet.totalRows}×${activeXlsxSheet.totalCols}` : ''}
                </span>
              )}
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
              {effectiveKind === 'xlsx' && activeXlsxSheet
                ? t('xlsxTruncatedHint', {
                    rows: activeXlsxSheet.rows.length,
                    cols: Math.max(...activeXlsxSheet.rows.map((r) => r.length), 0),
                  })
                : t('fileTruncatedHint', {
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

          {isTableView && (() => {
            const header = csvRows[0] || [];
            const maxCols = Math.max(
              header.length,
              ...csvBodyRows.slice(0, 50).map((r) => r.length)
            );
            const paddedHeader = Array.from({ length: maxCols }, (_, i) => header[i] ?? '');
            const colCount = paddedHeader.length + (showLineNumbers ? 1 : 0);
            const totalCsvRows = csvBodyRows.length;
            const csvStart = isCsvVirtualized
              ? Math.max(0, Math.floor(csvScrollTop / CSV_ROW_HEIGHT) - CSV_OVERSCAN)
              : 0;
            const csvEnd = isCsvVirtualized
              ? Math.min(
                  totalCsvRows,
                  Math.ceil((csvScrollTop + csvViewportH) / CSV_ROW_HEIGHT) + CSV_OVERSCAN
                )
              : totalCsvRows;
            const csvTopPad = isCsvVirtualized ? csvStart * CSV_ROW_HEIGHT : 0;
            const csvBottomPad = isCsvVirtualized ? (totalCsvRows - csvEnd) * CSV_ROW_HEIGHT : 0;
            const visibleCsvRows = isCsvVirtualized ? csvBodyRows.slice(csvStart, csvEnd) : csvBodyRows;
            return (
              <div
                ref={csvWrapRef}
                className={`fp-csv-wrap${isCsvVirtualized ? ' is-virtual' : ''}`}
                onScroll={isCsvVirtualized ? handleCsvScroll : undefined}
              >
                {csvRows.length === 0 ? (
                  <div className="ws-empty">
                    {effectiveKind === 'xlsx' ? t('xlsxEmptySheet') : t('emptyFolder')}
                  </div>
                ) : (
                  <table className="fp-csv-table">
                    <thead>
                      <tr>
                        {showLineNumbers && <th className="fp-csv-idx">#</th>}
                        {paddedHeader.map((cell, ci) => (
                          <th key={ci}>{cell}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {csvTopPad > 0 && (
                        <tr className="fp-virt-spacer-row" aria-hidden="true">
                          <td colSpan={colCount} style={{ height: csvTopPad }} />
                        </tr>
                      )}
                      {visibleCsvRows.map((row, offset) => {
                        const ri = csvStart + offset;
                        return (
                          <tr key={ri}>
                            {showLineNumbers && <td className="fp-csv-idx">{ri + 1}</td>}
                            {paddedHeader.map((_, ci) => (
                              <td key={ci}>{row[ci] ?? ''}</td>
                            ))}
                          </tr>
                        );
                      })}
                      {csvBottomPad > 0 && (
                        <tr className="fp-virt-spacer-row" aria-hidden="true">
                          <td colSpan={colCount} style={{ height: csvBottomPad }} />
                        </tr>
                      )}
                    </tbody>
                  </table>
                )}
              </div>
            );
          })()}

          {isSourceMode && (() => {
            const totalLines = sourceLines.length;
            const codeStart = isCodeVirtualized
              ? Math.max(0, Math.floor(codeScrollTop / CODE_ROW_HEIGHT) - CODE_OVERSCAN)
              : 0;
            const codeEnd = isCodeVirtualized
              ? Math.min(
                  totalLines,
                  Math.ceil((codeScrollTop + codeViewportH) / CODE_ROW_HEIGHT) + CODE_OVERSCAN
                )
              : isWrapChunked
                ? Math.min(totalLines, wrapLimit)
                : totalLines;
            const codeTopPad = isCodeVirtualized ? codeStart * CODE_ROW_HEIGHT : 0;
            const codeBottomPad = isCodeVirtualized ? (totalLines - codeEnd) * CODE_ROW_HEIGHT : 0;
            const isDiff = effectiveKind === 'diff';
            const q = findOpen ? debouncedFindQuery.trim().toLowerCase() : '';
            const rows: React.ReactNode[] = [];
            for (let idx = codeStart; idx < codeEnd; idx += 1) {
              const rawLine = sourceLines[idx];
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
              const lineHtml = q
                ? highlightMatchesInHtml(
                    highlightedLines[idx] ?? '',
                    q,
                    idx === activeMatchLine
                  )
                : highlightedLines[idx] ?? '';
              if (idx === activeMatchLine) rowCls += ' fp-line-match';
              rows.push(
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
            }
            return (
              <div
                ref={codeWrapRef}
                className={`fp-code-wrap${wordWrap ? ' is-wrap' : ''}${isCodeVirtualized ? ' is-virtual' : ''}`}
                onScroll={isCodeVirtualized || isWrapChunked ? handleCodeScroll : undefined}
              >
                <div className="fp-code-table" role="region" aria-label={preview.name}>
                  {codeTopPad > 0 && <div aria-hidden="true" style={{ height: codeTopPad }} />}
                  {rows}
                  {codeBottomPad > 0 && <div aria-hidden="true" style={{ height: codeBottomPad }} />}
                </div>
                {isWrapChunked && codeEnd < totalLines && (
                  <div className="fp-virt-more">
                    <button
                      type="button"
                      className="fp-btn"
                      onClick={() =>
                        setWrapLimit((prev) => Math.min(totalLines, prev + WRAP_CHUNK_SIZE))
                      }
                    >
                      {`${codeEnd} / ${totalLines}`}
                    </button>
                  </div>
                )}
              </div>
            );
          })()}
        </div>
      </div>
    );
  }
);
