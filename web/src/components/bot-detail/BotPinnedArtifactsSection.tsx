import React, { useEffect, useState } from 'react';
import type { PinnedArtifact, ResolvedLang } from '../../types';
import { fetchPinnedArtifacts } from '../../lib/apiStage';
import { translate } from '../../lib/i18n';
import { formatStamp } from '../../lib/theme';

interface BotPinnedArtifactsSectionProps {
  open: boolean;
  botId: string;
  artifacts: PinnedArtifact[];
  lang: ResolvedLang;
  listId?: string;
  onArtifactsLoaded?: (botId: string, items: PinnedArtifact[]) => void;
  onOpenArtifact: (botId: string, path: string, title?: string) => void;
  onUnpinArtifact: (botId: string, path: string) => Promise<void>;
}

function renderArtifactTypeIcon(path: string, mimeType?: string): React.ReactNode {
  const lower = path.toLowerCase();
  const mime = (mimeType || '').toLowerCase();
  if (/\.(xlsx|csv|tsv)$/i.test(lower) || mime.includes('spreadsheet') || mime === 'text/csv') {
    return (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <rect x="3" y="3" width="18" height="18" rx="2" />
        <path d="M3 9h18M3 15h18M9 3v18" />
      </svg>
    );
  }
  if (/\.(html|htm|xhtml|svg)$/i.test(lower) || mime.includes('html') || mime.includes('svg')) {
    return (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <polyline points="16 18 22 12 16 6" />
        <polyline points="8 6 2 12 8 18" />
      </svg>
    );
  }
  if (/\.(png|jpe?g|gif|webp|bmp|avif)$/i.test(lower) || mime.startsWith('image/')) {
    return (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <rect x="3" y="3" width="18" height="18" rx="2" />
        <circle cx="8.5" cy="8.5" r="1.5" />
        <path d="m21 15-5-5L5 21" />
      </svg>
    );
  }
  if (/\.pdf$/i.test(lower) || mime === 'application/pdf') {
    return (
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
        <path d="M14 2v6h6M8 13h8M8 17h5" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
      <path d="M14 3v5h5M9 13h6M9 17h4" />
    </svg>
  );
}

export const BotPinnedArtifactsSection: React.FC<BotPinnedArtifactsSectionProps> = ({
  open,
  botId,
  artifacts,
  lang,
  listId = 'pPinnedArtifacts',
  onArtifactsLoaded,
  onOpenArtifact,
  onUnpinArtifact,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [loading, setLoading] = useState(false);
  const [busyPath, setBusyPath] = useState('');

  useEffect(() => {
    if (!open || !botId || !onArtifactsLoaded) return;
    let alive = true;
    setLoading(true);
    fetchPinnedArtifacts(botId)
      .then((list) => {
        if (alive) onArtifactsLoaded(botId, list);
      })
      .catch(() => {})
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [open, botId, onArtifactsLoaded]);

  return (
    <>
      <div className="sec row-between">
        <span>{t('pinnedArtifacts')}</span>
        {artifacts.length > 0 && <span className="p-art-count">{artifacts.length}</span>}
      </div>

      <div id={listId} className="stack6">
        {loading && artifacts.length === 0 ? (
          <div className="set-card-desc">{t('loadingEllipsis')}</div>
        ) : artifacts.length === 0 ? (
          <div className="set-card-desc">{t('pinnedArtifactsEmpty')}</div>
        ) : (
          artifacts.map((art) => {
            const title = (art.title || '').trim() || art.path.split('/').pop() || art.path;
            const stampSource = art.fileModTime || art.updatedAt;
            const stamp = stampSource ? formatStamp(stampSource, lang) : '';
            const isBusy = busyPath === art.path;
            return (
              <div key={art.path} className={`p-art-row${art.missing ? ' is-missing' : ''}`}>
                <button
                  type="button"
                  className="p-art-main"
                  disabled={Boolean(art.missing)}
                  title={art.path}
                  onClick={() => onOpenArtifact(botId, art.path, title)}
                >
                  <span className="p-art-ico">{renderArtifactTypeIcon(art.path, art.mimeType)}</span>
                  <span className="p-art-meta">
                    <span className="p-art-title">{title}</span>
                    <span className="p-art-sub">
                      {art.missing ? (
                        <span className="p-art-missing-txt">{t('artifactFileMissing')}</span>
                      ) : (
                        stamp && <span>{stamp}</span>
                      )}
                    </span>
                  </span>
                </button>
                <button
                  type="button"
                  className="ghost p-art-unpin"
                  disabled={isBusy}
                  aria-label={t('unpinArtifact')}
                  title={t('unpinArtifact')}
                  onClick={() => {
                    setBusyPath(art.path);
                    void onUnpinArtifact(botId, art.path).finally(() => {
                      setBusyPath((cur) => (cur === art.path ? '' : cur));
                    });
                  }}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
                    <path d="M6 6l12 12M18 6 6 18" />
                  </svg>
                </button>
              </div>
            );
          })
        )}
      </div>
    </>
  );
};
