import React, { useCallback, useEffect, useState } from 'react';
import type { ConfirmOptions, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatMonthDayTime } from '../../lib/theme';

interface ConfigSnapshotEntry {
  rev: string;
  shortRev: string;
  timestamp: string;
  subject: string;
  trigger?: string;
  actor?: string;
  contentHash?: string;
  files?: string[];
}

interface ConfigSnapshotStatus {
  enabled: boolean;
  repoDir?: string;
  items: ConfigSnapshotEntry[];
}

interface ConfigSnapshotBotDiff {
  id: string;
  changes: string[];
}

interface ConfigSnapshotDiff {
  rev: string;
  shortRev: string;
  timestamp?: string;
  subject?: string;
  hasChanges: boolean;
  settingsChanged: boolean;
  meshScheduleChanged: boolean;
  projectsChanged: boolean;
  botsAdded?: string[];
  botsRemoved?: string[];
  botsChanged?: ConfigSnapshotBotDiff[];
  unifiedDiff?: string;
}

interface ConfigSnapshotCreateResp {
  ok: boolean;
  created: boolean;
  snapshot: ConfigSnapshotEntry;
}

interface ConfigRollbackResult {
  applied: boolean;
  dryRun: boolean;
  rev: string;
  shortRev: string;
  preRollbackRev?: string;
  postRollbackRev?: string;
  changed: boolean;
  added?: string[];
  updated?: string[];
  deleted?: string[];
  diff: ConfigSnapshotDiff;
}

interface ConfigSnapshotsSectionProps {
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onReloadSettings?: (fresh?: boolean) => Promise<unknown>;
  onReloadBots?: () => Promise<void>;
}

const KNOWN_TRIGGERS = new Set(['manual', 'auto', 'rollback', 'startup']);

function diffLineClass(line: string): string {
  if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('diff ') || line.startsWith('index ')) {
    return 'cfgsnap-diff-meta';
  }
  if (line.startsWith('@@')) return 'cfgsnap-diff-hunk';
  if (line.startsWith('+')) return 'cfgsnap-diff-add';
  if (line.startsWith('-')) return 'cfgsnap-diff-del';
  return 'cfgsnap-diff-ctx';
}

export const ConfigSnapshotsSection: React.FC<ConfigSnapshotsSectionProps> = ({
  lang,
  onToast,
  onConfirm,
  onReloadSettings,
  onReloadBots,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [status, setStatus] = useState<ConfigSnapshotStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadFailed, setLoadFailed] = useState(false);
  const [creating, setCreating] = useState(false);
  const [rollingRev, setRollingRev] = useState<string | null>(null);

  const [diffOpen, setDiffOpen] = useState(false);
  const [diffTarget, setDiffTarget] = useState<ConfigSnapshotEntry | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [diffError, setDiffError] = useState('');
  const [diffData, setDiffData] = useState<ConfigSnapshotDiff | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadFailed(false);
    try {
      const resp = await api<ConfigSnapshotStatus>('/api/config/snapshots?limit=20');
      setStatus({
        enabled: Boolean(resp?.enabled),
        repoDir: resp?.repoDir,
        items: Array.isArray(resp?.items) ? resp.items : [],
      });
    } catch {
      setLoadFailed(true);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleCreate = async () => {
    setCreating(true);
    try {
      const resp = await api<ConfigSnapshotCreateResp>('/api/config/snapshots', {
        method: 'POST',
        body: { note: '' },
      });
      if (resp?.created) {
        onToast(t('cfgSnapCreated', { rev: resp.snapshot?.shortRev || '' }));
      } else {
        onToast(t('cfgSnapNoChanges'));
      }
      await load();
    } catch {
      onToast(t('cfgSnapCreateFailed'));
    } finally {
      setCreating(false);
    }
  };

  const handleOpenDiff = async (item: ConfigSnapshotEntry) => {
    setDiffTarget(item);
    setDiffOpen(true);
    setDiffLoading(true);
    setDiffError('');
    setDiffData(null);
    try {
      const resp = await api<ConfigSnapshotDiff>(`/api/config/snapshots/${encodeURIComponent(item.rev)}/diff`);
      setDiffData(resp);
    } catch {
      setDiffError(t('cfgSnapDiffFailed'));
    } finally {
      setDiffLoading(false);
    }
  };

  const executeRollback = async (item: ConfigSnapshotEntry) => {
    setRollingRev(item.rev);
    try {
      const resp = await api<ConfigRollbackResult>(`/api/config/snapshots/${encodeURIComponent(item.rev)}/rollback`, {
        method: 'POST',
        body: { dryRun: false },
      });
      if (resp?.changed) {
        onToast(t('cfgSnapRollbackSuccess', { rev: resp.shortRev || item.shortRev }));
      } else {
        onToast(t('cfgSnapRollbackUnchanged', { rev: resp?.shortRev || item.shortRev }));
      }
      setDiffOpen(false);
      await load();
      await onReloadSettings?.(true);
      await onReloadBots?.();
    } catch {
      onToast(t('cfgSnapRollbackFailed'));
    } finally {
      setRollingRev(null);
    }
  };

  const requestRollback = (item: ConfigSnapshotEntry) => {
    onConfirm({
      title: t('cfgSnapRollbackConfirmTitle'),
      text: t('cfgSnapRollbackConfirmMsg', { rev: item.shortRev }),
      okText: t('cfgSnapRollbackConfirmBtn'),
      okClass: 'bad',
      onOk: async () => {
        await executeRollback(item);
      },
    });
  };

  const triggerLabel = (raw?: string): string => {
    if (!raw) return '';
    return KNOWN_TRIGGERS.has(raw) ? t(`cfgSnapTrigger_${raw}`) : raw;
  };

  const items = status?.items || [];

  return (
    <div className="set-group">
      <div className="set-group-hd">
        <h2>{t('cfgSnapTitle')}</h2>
        <div className="set-row-ctrl">
          <button
            type="button"
            className="btn-link"
            onClick={() => void handleCreate()}
            disabled={creating || loading || status?.enabled === false}
          >
            {creating ? t('cfgSnapCreating') : t('cfgSnapCreateBtn')}
          </button>
          <button
            type="button"
            className="btn-link"
            onClick={() => void load()}
            disabled={loading}
          >
            {t('cfgSnapRefreshBtn')}
          </button>
        </div>
      </div>

      <section className="set-card set-card-rows">
        {loadFailed ? (
          <div className="set-row">
            <span className="update-err">{t('cfgSnapLoadFailed')}</span>
          </div>
        ) : status && !status.enabled ? (
          <div className="set-row">
            <span className="set-row-sub">{t('cfgSnapDisabled')}</span>
          </div>
        ) : items.length === 0 ? (
          <div className="set-row">
            <span className="set-row-sub">{loading ? t('loading') : t('cfgSnapEmpty')}</span>
          </div>
        ) : (
          items.map((item) => {
            const trig = triggerLabel(item.trigger);
            const metaParts = [
              item.timestamp ? formatMonthDayTime(item.timestamp, lang) : '',
              item.actor || '',
              item.files && item.files.length > 0 ? t('cfgSnapFilesCount', { count: item.files.length }) : '',
            ].filter(Boolean);
            const isRolling = rollingRev === item.rev;
            return (
              <div className="set-row cfgsnap-row" key={item.rev}>
                <div className="set-row-main">
                  <div className="cfgsnap-head">
                    <span className="cfgsnap-rev">{item.shortRev}</span>
                    {trig && <span className="mp">{trig}</span>}
                    <span className="set-row-lbl cfgsnap-subject">{item.subject}</span>
                  </div>
                  {metaParts.length > 0 && (
                    <span className="set-row-sub">{metaParts.join(' · ')}</span>
                  )}
                </div>
                <div className="set-row-ctrl">
                  <button
                    type="button"
                    className="mp"
                    onClick={() => void handleOpenDiff(item)}
                    disabled={isRolling}
                  >
                    {t('cfgSnapDiffBtn')}
                  </button>
                  <button
                    type="button"
                    className="mp"
                    onClick={() => requestRollback(item)}
                    disabled={rollingRev !== null}
                  >
                    {isRolling ? t('cfgSnapRollingBack') : t('cfgSnapRollbackBtn')}
                  </button>
                </div>
              </div>
            );
          })
        )}
      </section>
      <p className="set-group-ft">{t('cfgSnapDesc')}</p>

      {diffOpen && diffTarget && (
        <div
          className="dlg-wrap"
          role="dialog"
          aria-modal="true"
          aria-labelledby="cfgSnapDiffHeading"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDiffOpen(false);
          }}
        >
          <div className="dlg cfgsnap-dlg">
            <div className="dlg-hd">
              <h3 id="cfgSnapDiffHeading">{t('cfgSnapDiffTitle', { rev: diffTarget.shortRev })}</h3>
              <button type="button" className="btn-link" onClick={() => setDiffOpen(false)}>
                {t('close')}
              </button>
            </div>
            <div className="dlg-bd cfgsnap-dlg-bd">
              {diffLoading ? (
                <p className="set-row-sub">{t('cfgSnapDiffLoading')}</p>
              ) : diffError ? (
                <p className="update-err">{diffError}</p>
              ) : diffData && !diffData.hasChanges ? (
                <p className="set-row-sub">{t('cfgSnapDiffNoChanges')}</p>
              ) : diffData ? (
                <>
                  <div className="cfgsnap-pills">
                    {diffData.settingsChanged && <span className="mp">{t('cfgSnapDiffSettings')}</span>}
                    {diffData.meshScheduleChanged && <span className="mp">{t('cfgSnapDiffMesh')}</span>}
                    {diffData.projectsChanged && <span className="mp">{t('cfgSnapDiffProjects')}</span>}
                  </div>
                  {diffData.botsAdded && diffData.botsAdded.length > 0 && (
                    <p className="set-row-sub">{t('cfgSnapDiffBotsAdded', { ids: diffData.botsAdded.join(', ') })}</p>
                  )}
                  {diffData.botsRemoved && diffData.botsRemoved.length > 0 && (
                    <p className="set-row-sub">{t('cfgSnapDiffBotsRemoved', { ids: diffData.botsRemoved.join(', ') })}</p>
                  )}
                  {diffData.botsChanged && diffData.botsChanged.length > 0 && (
                    <p className="set-row-sub">
                      {t('cfgSnapDiffBotsChanged', { ids: diffData.botsChanged.map((b) => b.id).join(', ') })}
                    </p>
                  )}
                  {diffData.unifiedDiff && (
                    <pre className="cfgsnap-diff">
                      {diffData.unifiedDiff.split('\n').map((line, i) => (
                        <div key={i} className={diffLineClass(line)}>
                          {line || ' '}
                        </div>
                      ))}
                    </pre>
                  )}
                </>
              ) : null}
            </div>
            <div className="dlg-ft">
              <button type="button" className="mp" onClick={() => setDiffOpen(false)}>
                {t('close')}
              </button>
              {diffData?.hasChanges && (
                <button
                  type="button"
                  className="mp bad"
                  disabled={rollingRev !== null}
                  onClick={() => requestRollback(diffTarget)}
                >
                  {rollingRev === diffTarget.rev ? t('cfgSnapRollingBack') : t('cfgSnapRollbackBtn')}
                </button>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
