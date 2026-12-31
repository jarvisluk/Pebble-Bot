import React, { useCallback, useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ConfigSnapshotDiff,
  ConfigSnapshotEntry,
  ConfigSnapshotStatus,
  ConfirmOptions,
  ResolvedLang,
} from '../../types';
import {
  createConfigSnapshot,
  diffConfigSnapshot,
  fetchConfigSnapshots,
  rollbackConfigSnapshot,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatMonthDayTime } from '../../lib/theme';

interface ConfigSnapshotsSectionProps {
  peerId?: string;
  readOnly?: boolean;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm?: (opts: ConfirmOptions) => void;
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
  peerId,
  readOnly = false,
  lang,
  onToast,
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

  const [rollbackConfirmTarget, setRollbackConfirmTarget] = useState<ConfigSnapshotEntry | null>(null);
  const [rollbackConfirmDiff, setRollbackConfirmDiff] = useState<ConfigSnapshotDiff | null>(null);
  const [rollbackConfirmLoading, setRollbackConfirmLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadFailed(false);
    try {
      const resp = await fetchConfigSnapshots(20, peerId);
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
  }, [peerId]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleCreate = async () => {
    if (readOnly) return;
    setCreating(true);
    try {
      const resp = await createConfigSnapshot('', peerId);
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
      const resp = await diffConfigSnapshot(item.rev, peerId);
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
      const resp = await rollbackConfigSnapshot(item.rev, { dryRun: false }, peerId);
      if (resp?.changed) {
        onToast(t('cfgSnapRollbackSuccess', { rev: resp.shortRev || item.shortRev }));
      } else {
        onToast(t('cfgSnapRollbackUnchanged', { rev: resp?.shortRev || item.shortRev }));
      }
      setDiffOpen(false);
      setRollbackConfirmTarget(null);
      setRollbackConfirmDiff(null);
      await load();
      await onReloadSettings?.(true);
      await onReloadBots?.();
    } catch {
      onToast(t('cfgSnapRollbackFailed'));
    } finally {
      setRollingRev(null);
    }
  };

  const requestRollback = async (item: ConfigSnapshotEntry, preloadedDiff?: ConfigSnapshotDiff | null) => {
    if (readOnly) return;
    setRollbackConfirmTarget(item);
    if (preloadedDiff && preloadedDiff.rev === item.rev) {
      setRollbackConfirmDiff(preloadedDiff);
      setRollbackConfirmLoading(false);
      return;
    }
    setRollbackConfirmDiff(null);
    setRollbackConfirmLoading(true);
    try {
      const diff = await diffConfigSnapshot(item.rev, peerId);
      setRollbackConfirmDiff(diff);
    } catch {
      setRollbackConfirmDiff(null);
    } finally {
      setRollbackConfirmLoading(false);
    }
  };

  const triggerLabel = (raw?: string): string => {
    if (!raw) return '';
    return KNOWN_TRIGGERS.has(raw) ? t(`cfgSnapTrigger_${raw}`) : raw;
  };

  const renderImpactTags = (diff: ConfigSnapshotDiff | null) => {
    if (!diff) return null;
    const botsAffected =
      (diff.botsAdded?.length || 0) +
      (diff.botsRemoved?.length || 0) +
      (diff.botsChanged?.length || 0);
    const hasStructured =
      diff.settingsChanged || diff.meshScheduleChanged || diff.projectsChanged || botsAffected > 0;
    const summaryList = diff.impact?.globalFieldsChanged || diff.globalImpactSummary || [];
    if (!hasStructured && summaryList.length === 0) return null;
    return (
      <div className="cfgsnap-pills">
        {diff.settingsChanged && <span className="mp warn">{t('cfgSnapImpactGlobalSettings')}</span>}
        {diff.meshScheduleChanged && <span className="mp warn">{t('cfgSnapImpactMeshSchedule')}</span>}
        {diff.projectsChanged && <span className="mp warn">{t('cfgSnapImpactProjects')}</span>}
        {botsAffected > 0 && <span className="mp warn">{t('cfgSnapImpactBots', { count: botsAffected })}</span>}
        {!hasStructured &&
          summaryList.map((entry, idx) => (
            <span key={idx} className="mp warn">{entry}</span>
          ))}
      </div>
    );
  };

  const items = status?.items || [];
  const onlinePeers =
    rollbackConfirmDiff?.impact?.onlinePeerCount ??
    rollbackConfirmDiff?.onlinePeerCount ??
    status?.onlinePeerCount ??
    0;

  return (
    <div className="set-group">
      <div className="set-group-hd">
        <h2>{t('cfgSnapTitle')}</h2>
        <div className="set-row-ctrl">
          <button
            type="button"
            className="btn-link"
            onClick={() => void handleCreate()}
            disabled={readOnly || creating || loading || status?.enabled === false}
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
                    onClick={() => void requestRollback(item)}
                    disabled={readOnly || rollingRev !== null}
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

      {diffOpen && diffTarget && typeof document !== 'undefined' &&
        createPortal(
          <div
            className="dlg-wrap open"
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
                {diffData?.hasChanges && !readOnly && (
                  <button
                    type="button"
                    className="mp bad"
                    disabled={rollingRev !== null}
                    onClick={() => void requestRollback(diffTarget, diffData)}
                  >
                    {rollingRev === diffTarget.rev ? t('cfgSnapRollingBack') : t('cfgSnapRollbackBtn')}
                  </button>
                )}
              </div>
            </div>
          </div>,
          document.body,
        )}

      {rollbackConfirmTarget && typeof document !== 'undefined' &&
        createPortal(
          <div
            className="dlg-wrap open"
            role="dialog"
            aria-modal="true"
            aria-labelledby="cfgSnapRollbackConfirmHeading"
            onClick={(e) => {
              if (e.target === e.currentTarget && rollingRev === null) {
                setRollbackConfirmTarget(null);
              }
            }}
          >
            <div className="dlg sm">
              <div className="dlg-h">
                <h3 id="cfgSnapRollbackConfirmHeading">{t('cfgSnapRollbackConfirmTitle')}</h3>
              </div>
              <div className="dlg-b set-stack">
                <p>{t('cfgSnapRollbackConfirmMsg', { rev: rollbackConfirmTarget.shortRev })}</p>
                <div className="cfgsnap-global-warn">
                  <div className="cfgsnap-global-warn-title">{t('cfgSnapGlobalWarnTitle')}</div>
                  {rollbackConfirmLoading ? (
                    <p className="set-row-sub">{t('cfgSnapDiffLoading')}</p>
                  ) : (
                    <>
                      <p className="set-row-sub">
                        {onlinePeers > 0
                          ? t('cfgSnapGlobalWarnBody', { count: onlinePeers })
                          : t('cfgSnapGlobalWarnLocalBody')}
                      </p>
                      {renderImpactTags(rollbackConfirmDiff)}
                    </>
                  )}
                </div>
              </div>
              <div className="dlg-f">
                <button
                  type="button"
                  className="btn"
                  disabled={rollingRev !== null}
                  onClick={() => setRollbackConfirmTarget(null)}
                >
                  {t('cancel')}
                </button>
                <button
                  type="button"
                  className="btn bad"
                  disabled={rollbackConfirmLoading || rollingRev !== null}
                  onClick={() => void executeRollback(rollbackConfirmTarget)}
                >
                  {rollingRev === rollbackConfirmTarget.rev ? t('cfgSnapRollingBack') : t('cfgSnapRollbackConfirmBtn')}
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
};
