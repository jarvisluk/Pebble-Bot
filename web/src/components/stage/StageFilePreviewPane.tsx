import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { ResolvedLang, WorkspaceFileContent } from '../../types';
import { fetchMediaText } from '../../lib/api';
import { fetchMediaPreview, fetchWorkspaceFileContent, requestWorkspaceFileTicket, workspaceFileRawURL } from '../../lib/apiStage';
import { translate } from '../../lib/i18n';
import { FilePreviewContent, resolveEffectivePreviewKind } from '../FilePreviewContent';

interface StageFilePreviewPaneProps {
  botId: string;
  filePath: string;
  mediaUrl?: string;
  mediaTitle?: string;
  isPinned?: boolean;
  onTogglePin?: () => void;
  lang: ResolvedLang;
  isFullscreen?: boolean;
  onToggleFullscreen?: () => void;
  onQuotePath: (relPath: string) => void;
  onOpenDir?: (dirPath: string) => void;
  onToast: (msg: string) => void;
}

const FULL_FILE_MAX_BYTES = 4 * 1024 * 1024;

function needsRawTicket(doc: WorkspaceFileContent, filePath: string): boolean {
  const kind = resolveEffectivePreviewKind(doc, filePath);
  return kind === 'image' || kind === 'pdf' || kind === 'audio' || kind === 'video';
}

export const StageFilePreviewPane: React.FC<StageFilePreviewPaneProps> = React.memo(
  ({
    botId,
    filePath,
    mediaUrl,
    mediaTitle,
    isPinned = false,
    onTogglePin,
    lang,
    isFullscreen = false,
    onToggleFullscreen,
    onQuotePath,
    onOpenDir,
    onToast,
  }) => {
    const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
    const cleanMediaUrl = (mediaUrl || '').trim();
    const isMediaAttachment = cleanMediaUrl.startsWith('/api/media/');
    const displayPath = isMediaAttachment ? ((mediaTitle || '').trim() || filePath || 'file.txt') : filePath;
    const [preview, setPreview] = useState<WorkspaceFileContent | null>(null);
    const [loading, setLoading] = useState(false);
    const [loadingFull, setLoadingFull] = useState(false);
    const [err, setErr] = useState('');
    const [rawUrl, setRawUrl] = useState('');
    const seqRef = useRef(0);

    const loadFile = useCallback(
      async (maxBytes?: number) => {
        if (isMediaAttachment) {
          const seq = ++seqRef.current;
          if (maxBytes) setLoadingFull(true);
          else {
            setLoading(true);
            setErr('');
            setRawUrl('');
          }
          try {
            if (/\.xlsx$/i.test(displayPath) || /\.xlsx$/i.test(cleanMediaUrl.split('?')[0])) {
              const doc = await fetchMediaPreview(cleanMediaUrl, displayPath, Boolean(maxBytes));
              if (seq !== seqRef.current) return;
              setPreview({ ...doc, botId, path: displayPath, name: displayPath });
              return;
            }
            const res = await fetchMediaText(cleanMediaUrl);
            if (seq !== seqRef.current) return;
            const doc: WorkspaceFileContent = {
              botId,
              path: displayPath,
              name: displayPath,
              size: res.size,
              modTime: '',
              mimeType: res.mimeType || 'text/plain; charset=utf-8',
              kind: 'text',
              content: res.text,
              truncated: false,
            };
            const effective = resolveEffectivePreviewKind(doc, displayPath);
            setPreview({ ...doc, kind: effective });
          } catch (e) {
            if (seq !== seqRef.current) return;
            if (!maxBytes) {
              setPreview(null);
              setErr(e instanceof Error ? e.message : translate(lang, 'downloadFailed'));
            } else {
              onToast(e instanceof Error ? e.message : translate(lang, 'downloadFailed'));
            }
          } finally {
            if (seq === seqRef.current) {
              setLoading(false);
              setLoadingFull(false);
            }
          }
          return;
        }
        if (!botId || !filePath) return;
        const seq = ++seqRef.current;
        if (maxBytes) setLoadingFull(true);
        else {
          setLoading(true);
          setErr('');
          setRawUrl('');
        }
        try {
          const doc = await fetchWorkspaceFileContent(botId, filePath, maxBytes);
          if (seq !== seqRef.current) return;
          setPreview(doc);
          if (needsRawTicket(doc, filePath)) {
            const targetPath = doc.path || filePath;
            const tk = await requestWorkspaceFileTicket(botId, targetPath);
            if (seq !== seqRef.current) return;
            setRawUrl(workspaceFileRawURL(botId, tk.path || targetPath, tk.ticket, false));
          }
        } catch (e) {
          if (seq !== seqRef.current) return;
          const msg = e instanceof Error ? e.message : translate(lang, 'failed');
          if (onOpenDir && /path is a directory/i.test(msg)) {
            onOpenDir(filePath);
            return;
          }
          if (!maxBytes) {
            setPreview(null);
            setErr(msg);
          } else {
            onToast(msg);
          }
        } finally {
          if (seq === seqRef.current) {
            setLoading(false);
            setLoadingFull(false);
          }
        }
      },
      [botId, cleanMediaUrl, displayPath, filePath, isMediaAttachment, lang, onOpenDir, onToast]
    );

    useEffect(() => {
      setPreview(null);
      setErr('');
      setRawUrl('');
      setLoadingFull(false);
      if (!isMediaAttachment && (!botId || !filePath)) {
        seqRef.current += 1;
        setLoading(false);
        return;
      }
      void loadFile();
      return () => {
        seqRef.current += 1;
      };
    }, [botId, cleanMediaUrl, filePath, isMediaAttachment, loadFile]);

    const handleDownload = useCallback(async () => {
      try {
        if (isMediaAttachment) {
          const fileName = preview?.name || displayPath || 'preview.html';
          const sep = cleanMediaUrl.includes('?') ? '&' : '?';
          const url = `${cleanMediaUrl}${sep}download=1&name=${encodeURIComponent(fileName)}`;
          const a = document.createElement('a');
          a.href = url;
          a.download = fileName;
          document.body.appendChild(a);
          a.click();
          a.remove();
          return;
        }
        const targetPath = preview?.path || filePath;
        const tk = await requestWorkspaceFileTicket(botId, targetPath);
        const canonicalPath = tk.path || targetPath;
        const fileName = preview?.name || canonicalPath.split('/').pop() || 'file';
        const url = workspaceFileRawURL(botId, canonicalPath, tk.ticket, true);
        const a = document.createElement('a');
        a.href = url;
        a.download = fileName;
        document.body.appendChild(a);
        a.click();
        a.remove();
      } catch (e) {
        onToast(e instanceof Error ? e.message : t('failed'));
      }
    }, [botId, cleanMediaUrl, displayPath, filePath, isMediaAttachment, preview?.name, preview?.path, onToast, lang]);

    const handleCopyPath = async () => {
      try {
        await navigator.clipboard.writeText(filePath);
        onToast(t('pathCopied'));
      } catch {
        onToast(filePath);
      }
    };

    return (
      <div className={`stage-file-wrap${isFullscreen ? ' is-fullscreen' : ''}`}>
        <div className="ws-preview-col stage-file-card">
          {!isFullscreen && (
            <div className="ws-preview-hd">
              <div className="ws-preview-title" title={displayPath}>
                {displayPath}
              </div>
              <div className="ws-preview-acts">
                {onTogglePin && (
                  <button
                    type="button"
                    className={`ghost ws-icon-btn${isPinned ? ' active' : ''}`}
                    aria-label={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                    title={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                    onClick={onTogglePin}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M12 17v5" />
                      <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
                    </svg>
                  </button>
                )}
                {!isMediaAttachment && (
                  <>
                    <button type="button" className="btn" onClick={() => onQuotePath(filePath)}>
                      {t('insertToChat')}
                    </button>
                    <button type="button" className="btn" onClick={() => void handleCopyPath()}>
                      {t('copyPath')}
                    </button>
                  </>
                )}
                <button type="button" className="btn" onClick={() => void handleDownload()}>
                  {t('downloadFile')}
                </button>
                <button
                  type="button"
                  className="ghost ws-icon-btn"
                  aria-label={t('refreshFiles')}
                  title={t('refreshFiles')}
                  onClick={() => void loadFile()}
                >
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="1.9"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                    <path d="M21 3v6h-6" />
                  </svg>
                </button>
                {onToggleFullscreen && (
                  <button
                    type="button"
                    className="ghost ws-icon-btn"
                    aria-label={t('fullscreen')}
                    title={t('fullscreen')}
                    onClick={onToggleFullscreen}
                  >
                    <svg
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="1.9"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    >
                      <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
                    </svg>
                  </button>
                )}
              </div>
            </div>
          )}
          {isFullscreen && onToggleFullscreen && (
            <button
              type="button"
              className="ghost ws-icon-btn ws-fs-exit"
              aria-label={t('deskExitFullscreen')}
              title={t('deskExitFullscreen')}
              onClick={onToggleFullscreen}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.9"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M4 14h6v6M20 10h-6V4M14 10l7-7M10 14l-7 7" />
              </svg>
            </button>
          )}

          <div className="ws-preview-body fp-host-body">
            {loading ? (
              <div className="ws-empty">{t('loading')}</div>
            ) : err ? (
              <div className="ws-empty ws-err">
                <div>{err}</div>
                <button type="button" className="btn ws-retry-btn" onClick={() => void loadFile()}>
                  {t('refresh')}
                </button>
              </div>
            ) : preview ? (
              <FilePreviewContent
                preview={preview}
                filePath={displayPath}
                rawUrl={rawUrl}
                lang={lang}
                loadingFull={loadingFull}
                onDownload={() => void handleDownload()}
                onLoadFullFile={
                  !isMediaAttachment || /\.xlsx$/i.test(displayPath) || /\.xlsx$/i.test(cleanMediaUrl.split('?')[0])
                    ? () => void loadFile(FULL_FILE_MAX_BYTES)
                    : undefined
                }
                onToast={onToast}
              />
            ) : null}
          </div>
        </div>
      </div>
    );
  }
);
