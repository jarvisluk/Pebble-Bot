import React, { useCallback, useEffect, useId, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ResolvedLang,
  VaultConflictResolutionStrategy,
  VaultFieldDiff,
  VaultSyncConflict,
} from '../../types';
import { listVaultConflicts, resolveVaultConflict } from '../../lib/apiVault';
import { translate } from '../../lib/i18n';
import { formatVaultFieldLabel } from '../../lib/vaultDedup';
import { formatStamp } from '../../lib/theme';

export interface VaultConflictModalProps {
  lang: ResolvedLang;
  initialConflicts?: VaultSyncConflict[];
  onClose: () => void;
  onResolved: () => Promise<void> | void;
  onToast: (msg: string) => void;
}

function conflictFieldValue(diff: VaultFieldDiff, side: 'local' | 'remote', fallbackRev: string): string {
  const map = diff.valuesByItemId || {};
  if (map[side] !== undefined) return map[side];
  if (fallbackRev && map[fallbackRev] !== undefined) return map[fallbackRev];
  return '';
}

export const VaultConflictModal: React.FC<VaultConflictModalProps> = ({
  lang,
  initialConflicts = [],
  onClose,
  onResolved,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const titleId = useId();
  const copyTitleInputId = useId();

  const [conflicts, setConflicts] = useState<VaultSyncConflict[]>(initialConflicts);
  const [selectedId, setSelectedId] = useState<string>(initialConflicts[0]?.conflictId || '');
  const [revealSecrets, setRevealSecrets] = useState(false);
  const [loading, setLoading] = useState(false);
  const [resolving, setResolving] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [fieldChoices, setFieldChoices] = useState<Record<string, 'local' | 'remote'>>({});
  const [copyTitle, setCopyTitle] = useState('');

  const loadConflicts = useCallback(
    async (reveal: boolean) => {
      setLoading(true);
      setErrMsg('');
      try {
        const res = await listVaultConflicts(reveal);
        setConflicts(res.conflicts);
        setSelectedId((prev) => {
          if (prev && res.conflicts.some((c) => c.conflictId === prev)) return prev;
          return res.conflicts[0]?.conflictId || '';
        });
      } catch (e) {
        setErrMsg(e instanceof Error ? e.message : String(e));
      } finally {
        setLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    void loadConflicts(revealSecrets);
  }, [revealSecrets, loadConflicts]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !resolving) onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [resolving, onClose]);

  const activeConflict = useMemo(
    () => conflicts.find((c) => c.conflictId === selectedId) || conflicts[0] || null,
    [conflicts, selectedId],
  );

  useEffect(() => {
    if (!activeConflict) {
      setFieldChoices({});
      setCopyTitle('');
      return;
    }
    const defaults: Record<string, 'local' | 'remote'> = {};
    for (const d of activeConflict.fieldDiffs || []) {
      defaults[d.field] = d.defaultSource === 'remote' ? 'remote' : 'local';
    }
    setFieldChoices(defaults);
    setCopyTitle('');
    setErrMsg('');
  }, [activeConflict?.conflictId]); // eslint-disable-line react-hooks/exhaustive-deps

  const handleResolve = async (strategy: VaultConflictResolutionStrategy) => {
    if (!activeConflict || resolving) return;
    setResolving(true);
    setErrMsg('');
    try {
      await resolveVaultConflict(activeConflict.conflictId, {
        strategy,
        fieldSelections: strategy === 'merge_fields' ? fieldChoices : undefined,
        copyTitle: strategy === 'save_as_copy' && copyTitle.trim() ? copyTitle.trim() : undefined,
      });
      onToast(t('vaultConflictResolvedToast'));
      await onResolved();
      const refreshed = await listVaultConflicts(revealSecrets);
      setConflicts(refreshed.conflicts);
      if (refreshed.conflicts.length === 0) {
        onClose();
      } else {
        setSelectedId(refreshed.conflicts[0].conflictId);
      }
    } catch (e) {
      setErrMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setResolving(false);
    }
  };

  const canMergeFields = Boolean(
    activeConflict &&
      !activeConflict.localVersion.isDeleted &&
      !activeConflict.remoteVersion.isDeleted &&
      (activeConflict.fieldDiffs?.length ?? 0) > 0,
  );
  const canSaveAsCopy = Boolean(
    activeConflict && !activeConflict.localVersion.isDeleted && !activeConflict.remoteVersion.isDeleted,
  );

  const localHostLabel =
    activeConflict?.localVersion.originHost?.trim() || t('vaultConflictLocalVersion');
  const remoteHostLabel =
    activeConflict?.remoteVersion.originHost?.trim() || t('vaultConflictRemoteVersion');

  const content = (
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onClick={(e) => {
        if (e.target === e.currentTarget && !resolving) onClose();
      }}
    >
      <div className="dlg vlt-conflict-dlg">
        <div className="dlg-hd">
          <h3 id={titleId}>{t('vaultSyncConflictsTitle')}</h3>
          <div className="vlt-conflict-hd-acts">
            <button
              type="button"
              className="mp"
              disabled={loading || resolving}
              onClick={() => setRevealSecrets((v) => !v)}
            >
              {revealSecrets ? t('vaultConflictHideSecrets') : t('vaultConflictRevealSecrets')}
            </button>
            <button
              type="button"
              className="mp"
              disabled={resolving}
              onClick={onClose}
              aria-label={t('close')}
            >
              {t('close')}
            </button>
          </div>
        </div>

        <div className="dlg-body vlt-conflict-body">
          {errMsg ? <div className="set-err">{errMsg}</div> : null}
          {loading && conflicts.length === 0 ? (
            <div className="set-card-desc">{t('loading')}</div>
          ) : !activeConflict ? (
            <div className="set-card-desc">{t('vaultSyncConflictsEmpty')}</div>
          ) : (
            <>
              {conflicts.length > 1 ? (
                <div className="vlt-conflict-tabs" role="tablist" aria-label={t('vaultSyncConflictsTitle')}>
                  {conflicts.map((c) => (
                    <button
                      key={c.conflictId}
                      type="button"
                      role="tab"
                      aria-selected={c.conflictId === activeConflict.conflictId}
                      className={`mp${c.conflictId === activeConflict.conflictId ? ' on' : ''}`}
                      onClick={() => setSelectedId(c.conflictId)}
                    >
                      {c.title || c.itemId}
                    </button>
                  ))}
                </div>
              ) : null}

              <div className="vlt-conflict-item-hd">
                <strong>{activeConflict.title || activeConflict.itemId}</strong>
                <span className="vlt-meta">{activeConflict.kind}</span>
              </div>

              <div className="vlt-conflict-columns">
                <div className="vlt-conflict-col">
                  <div className="vlt-conflict-col-hd">
                    <span className="vlt-badge">{t('vaultConflictLocalVersion')}</span>
                    <span className="vlt-meta">{localHostLabel}</span>
                    {activeConflict.localVersion.isDeleted ? (
                      <span className="vlt-badge warn">{t('vaultConflictDeletedTag')}</span>
                    ) : null}
                  </div>
                  <div className="vlt-meta">
                    {t('vaultConflictUpdatedAt', {
                      time: formatStamp(activeConflict.localVersion.updatedAt, lang) || activeConflict.localVersion.updatedAt,
                    })}
                  </div>
                </div>

                <div className="vlt-conflict-col">
                  <div className="vlt-conflict-col-hd">
                    <span className="vlt-badge">{t('vaultConflictRemoteVersion')}</span>
                    <span className="vlt-meta">{remoteHostLabel}</span>
                    {activeConflict.remoteVersion.isDeleted ? (
                      <span className="vlt-badge warn">{t('vaultConflictDeletedTag')}</span>
                    ) : null}
                  </div>
                  <div className="vlt-meta">
                    {t('vaultConflictUpdatedAt', {
                      time: formatStamp(activeConflict.remoteVersion.updatedAt, lang) || activeConflict.remoteVersion.updatedAt,
                    })}
                  </div>
                </div>
              </div>

              <div className="vlt-conflict-diffs">
                <div className="vlt-secret-k">{t('vaultConflictDiffFields')}</div>
                {!activeConflict.fieldDiffs || activeConflict.fieldDiffs.length === 0 ? (
                  <div className="set-card-desc">{t('vaultConflictNoDiffs')}</div>
                ) : (
                  activeConflict.fieldDiffs.map((diff) => {
                    const localVal = conflictFieldValue(diff, 'local', activeConflict.localVersion.revision);
                    const remoteVal = conflictFieldValue(diff, 'remote', activeConflict.remoteVersion.revision);
                    const choice = fieldChoices[diff.field] || 'local';
                    const fieldLabel = formatVaultFieldLabel(diff.field, t);
                    return (
                      <div
                        key={diff.field}
                        className={`vlt-conflict-diff-row${diff.conflict ? ' is-conflict' : ''}`}
                      >
                        <div className="vlt-conflict-diff-label">{fieldLabel}</div>
                        <div className="vlt-conflict-diff-grid">
                          <button
                            type="button"
                            className={`vlt-conflict-val-btn${choice === 'local' ? ' is-picked' : ''}`}
                            disabled={!canMergeFields || resolving}
                            onClick={() => setFieldChoices((prev) => ({ ...prev, [diff.field]: 'local' }))}
                          >
                            <span className="vlt-conflict-val-side">{t('vaultConflictLocalVersion')}</span>
                            <span className="vlt-conflict-val-text">{localVal || '—'}</span>
                          </button>
                          <button
                            type="button"
                            className={`vlt-conflict-val-btn${choice === 'remote' ? ' is-picked' : ''}`}
                            disabled={!canMergeFields || resolving}
                            onClick={() => setFieldChoices((prev) => ({ ...prev, [diff.field]: 'remote' }))}
                          >
                            <span className="vlt-conflict-val-side">{t('vaultConflictRemoteVersion')}</span>
                            <span className="vlt-conflict-val-text">{remoteVal || '—'}</span>
                          </button>
                        </div>
                      </div>
                    );
                  })
                )}
              </div>

              {canSaveAsCopy ? (
                <div className="vlt-conflict-copy-field">
                  <label htmlFor={copyTitleInputId} className="vlt-secret-k">
                    {t('vaultConflictCopyTitleLabel')}
                  </label>
                  <input
                    id={copyTitleInputId}
                    type="text"
                    className="vlt-search"
                    value={copyTitle}
                    placeholder={`${activeConflict.title || activeConflict.itemId} (${remoteHostLabel})`}
                    disabled={resolving}
                    onChange={(e) => setCopyTitle(e.target.value)}
                  />
                </div>
              ) : null}
            </>
          )}
        </div>

        {activeConflict ? (
          <div className="dlg-ft vlt-conflict-actions">
            <button
              type="button"
              className="mp"
              disabled={resolving}
              onClick={() => void handleResolve('keep_local')}
            >
              {t('vaultConflictKeepLocal')}
            </button>
            <button
              type="button"
              className="mp"
              disabled={resolving}
              onClick={() => void handleResolve('keep_remote')}
            >
              {t('vaultConflictKeepRemote')}
            </button>
            {canMergeFields ? (
              <button
                type="button"
                className="mp go"
                disabled={resolving}
                onClick={() => void handleResolve('merge_fields')}
              >
                {t('vaultConflictMergeFields')}
              </button>
            ) : null}
            {canSaveAsCopy ? (
              <button
                type="button"
                className="mp"
                disabled={resolving}
                onClick={() => void handleResolve('save_as_copy')}
              >
                {t('vaultConflictSaveAsCopy')}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );

  return createPortal(content, document.body);
};
