import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { PinnedArtifact, ResolvedLang, WorkspaceFileEntry, WorkspaceListResult } from '../types';
import { fetchWorkspaceFiles } from '../lib/apiStage';
import { translate } from '../lib/i18n';
import { formatStamp } from '../lib/theme';
import { formatFileSize } from './ChatView';

interface WorkspaceFilesPaneProps {
  botId: string;
  initialDir?: string;
  openSeq?: number;
  selectedFilePath?: string;
  pinnedArtifacts?: PinnedArtifact[];
  onTogglePinFile?: (relPath: string, title?: string, currentlyPinned?: boolean) => void;
  lang: ResolvedLang;
  onOpenFileTab: (relPath: string) => void;
}

const CODE_EXT_RE = /\.(go|ts|tsx|mts|cts|js|jsx|mjs|cjs|py|pyi|rs|swift|kt|kts|java|c|h|cc|cpp|hpp|json|jsonc|yaml|yml|toml|sh|bash|zsh|sql|css|scss|less|html|htm|xml|svg|diff|patch|csv|tsv|mk)$/i;
const SHEET_EXT_RE = /\.(xlsx|csv|tsv)$/i;
const SPECIAL_CODE_NAME_RE = /^(Dockerfile|Makefile|GNUmakefile)(\..+)?$/i;

const WorkspaceFilesPaneInner: React.FC<WorkspaceFilesPaneProps> = ({
  botId,
  initialDir = '',
  openSeq = 0,
  selectedFilePath = '',
  pinnedArtifacts,
  onTogglePinFile,
  lang,
  onOpenFileTab,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [dirPath, setDirPath] = useState('');
  const [showHidden, setShowHidden] = useState(false);
  const [listData, setListData] = useState<WorkspaceListResult | null>(null);
  const [listLoading, setListLoading] = useState(false);
  const [listErr, setListErr] = useState('');
  const listSeqRef = useRef(0);
  const prevScopeRef = useRef('');

  const pinnedPathSet = useMemo(() => {
    const s = new Set<string>();
    if (pinnedArtifacts) {
      for (const a of pinnedArtifacts) {
        if (a.path) s.add(a.path);
      }
    }
    return s;
  }, [pinnedArtifacts]);

  const loadDir = useCallback(
    async (targetPath: string, hidden: boolean) => {
      if (!botId) return;
      const seq = ++listSeqRef.current;
      setListLoading(true);
      setListErr('');
      try {
        const res = await fetchWorkspaceFiles(botId, targetPath, hidden);
        if (seq !== listSeqRef.current) return;
        setListData(res);
        setDirPath(res.path || '');
      } catch (e) {
        if (seq !== listSeqRef.current) return;
        setListErr(e instanceof Error ? e.message : translate(lang, 'failed'));
      } finally {
        if (seq === listSeqRef.current) setListLoading(false);
      }
    },
    [botId, lang]
  );

  useEffect(() => {
    const scope = `${botId}\0${initialDir}`;
    if (prevScopeRef.current !== scope) {
      prevScopeRef.current = scope;
      setListData(null);
      setDirPath(initialDir);
      setListErr('');
    }
    if (!botId) {
      listSeqRef.current += 1;
      setListLoading(false);
      return;
    }
    void loadDir(initialDir, showHidden);
    return () => {
      listSeqRef.current += 1;
    };
  }, [botId, initialDir, openSeq]);

  const handleToggleHidden = () => {
    const next = !showHidden;
    setShowHidden(next);
    void loadDir(dirPath, next);
  };

  const handleEntryClick = (ent: WorkspaceFileEntry) => {
    if (ent.isDir) {
      void loadDir(ent.path, showHidden);
    } else {
      onOpenFileTab(ent.path);
    }
  };

  const segments = dirPath ? dirPath.split('/').filter(Boolean) : [];

  return (
    <div className="ws-browser-wrap">
      <div className="ws-tree-col ws-browser-card">
        <div className="ws-toolbar">
          <div className="ws-crumbs" role="navigation" aria-label={t('workspaceFiles')}>
            <button
              type="button"
              className={`ws-crumb${dirPath === '' ? ' cur' : ''}`}
              onClick={() => void loadDir('', showHidden)}
            >
              {t('rootWorkspace')}
            </button>
            {segments.map((seg, i) => {
              const segPath = segments.slice(0, i + 1).join('/');
              const isLast = i === segments.length - 1;
              return (
                <React.Fragment key={segPath}>
                  <span className="ws-crumb-sep">/</span>
                  <button
                    type="button"
                    className={`ws-crumb${isLast ? ' cur' : ''}`}
                    onClick={() => void loadDir(segPath, showHidden)}
                  >
                    {seg}
                  </button>
                </React.Fragment>
              );
            })}
          </div>
          <div className="ws-toolbar-acts">
            <button
              type="button"
              className={`ghost ws-icon-btn${showHidden ? ' active' : ''}`}
              aria-label={t('showHiddenFiles')}
              title={t('showHiddenFiles')}
              onClick={handleToggleHidden}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z" />
                <circle cx="12" cy="12" r="3" />
              </svg>
            </button>
            <button
              type="button"
              className="ghost ws-icon-btn"
              aria-label={t('refreshFiles')}
              title={t('refreshFiles')}
              onClick={() => void loadDir(dirPath, showHidden)}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                <path d="M21 3v6h-6" />
              </svg>
            </button>
          </div>
        </div>

        <div className="ws-list">
          {listLoading && !listData ? (
            <div className="ws-empty">{t('loading')}</div>
          ) : listErr ? (
            <div className="ws-empty ws-err">
              <div>{listErr}</div>
              <button type="button" className="btn ws-retry-btn" onClick={() => void loadDir(dirPath, showHidden)}>
                {t('refresh')}
              </button>
            </div>
          ) : !listData?.entries?.length ? (
            <div className="ws-empty">{t('emptyFolder')}</div>
          ) : (
            <>
              {dirPath !== '' && (
                <button type="button" className="ws-row" onClick={() => void loadDir(listData.parent || '', showHidden)}>
                  <span className="ws-row-ico">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M15 18l-6-6 6-6" />
                    </svg>
                  </span>
                  <span className="ws-row-main">
                    <span className="ws-row-name">..</span>
                  </span>
                </button>
              )}
              {listData.entries.map((ent) => {
                const active = !ent.isDir && ent.path === selectedFilePath;
                const isPinned = !ent.isDir && pinnedPathSet.has(ent.path);
                const icon = ent.isDir ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" />
                  </svg>
                ) : ent.mimeType?.startsWith('image/') ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <rect x="3" y="3" width="18" height="18" rx="2" />
                    <circle cx="8.5" cy="8.5" r="1.5" />
                    <path d="m21 15-5-5L5 21" />
                  </svg>
                ) : SHEET_EXT_RE.test(ent.name) ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <rect x="3" y="3" width="18" height="18" rx="2" />
                    <path d="M3 9h18M3 15h18M9 3v18" />
                  </svg>
                ) : CODE_EXT_RE.test(ent.name) || SPECIAL_CODE_NAME_RE.test(ent.name) ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="m8 9-4 3 4 3M16 9l4 3-4 3M13 6l-2 12" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                    <path d="M14 3v5h5" />
                  </svg>
                );

                return (
                  <div key={ent.path} className={`ws-row-wrap${active ? ' sel' : ''}${ent.isShared ? ' is-shared' : ''}`}>
                    <button
                      type="button"
                      className="ws-row ws-row-btn"
                      onClick={() => handleEntryClick(ent)}
                    >
                      <span className="ws-row-ico">{icon}</span>
                      <span className="ws-row-main">
                        <span className="ws-row-name">{ent.name}</span>
                        <span className="ws-row-meta">
                          {ent.isShared && <span className="ws-badge">{t('sharedBadge')}</span>}
                          {!ent.isDir && <span>{formatFileSize(ent.size) || '0 B'}</span>}
                          {ent.modTime && <span>{formatStamp(ent.modTime, lang)}</span>}
                        </span>
                      </span>
                      {!ent.isDir && (
                        <span className="ws-row-chev">
                          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <path d="m9 18 6-6-6-6" />
                          </svg>
                        </span>
                      )}
                    </button>
                    {!ent.isDir && onTogglePinFile && (
                      <button
                        type="button"
                        className={`ghost ws-pin-btn${isPinned ? ' active' : ''}`}
                        aria-label={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                        title={isPinned ? t('unpinArtifact') : t('pinToWorkspace')}
                        onClick={() => onTogglePinFile(ent.path, ent.name, isPinned)}
                      >
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                          <path d="M12 17v5" />
                          <path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z" />
                        </svg>
                      </button>
                    )}
                  </div>
                );
              })}
              {listData.truncated && <div className="ws-empty">{t('filesTruncatedHint')}</div>}
            </>
          )}
        </div>
      </div>
    </div>
  );
};

export const WorkspaceFilesPane = React.memo(WorkspaceFilesPaneInner);
