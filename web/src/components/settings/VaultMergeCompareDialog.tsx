import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ResolvedLang,
  VaultDedupMergeResponse,
  VaultDedupPreviewResponse,
  VaultFieldDiff,
  VaultItemSummary,
} from '../../types';
import { ignoreVaultDuplicateGroup, mergeVaultItems, previewVaultMerge } from '../../lib/apiVault';
import { translate } from '../../lib/i18n';
import {
  buildInitialFieldSelections,
  formatRefMigrationParts,
  formatVaultDedupError,
  formatVaultFieldLabel,
  lockedProtectedWinnerId,
  pickDefaultWinnerId,
} from '../../lib/vaultDedup';

export interface VaultMergeCompareDialogProps {
  items: VaultItemSummary[];
  recommendedWinnerId?: string;
  matchKeyDigest?: string;
  canIgnore?: boolean;
  protectedItemIds: Record<string, string>;
  boundRefCounts: Record<string, number>;
  lang: ResolvedLang;
  onClose: () => void;
  onMerged: (res: VaultDedupMergeResponse) => Promise<void> | void;
  onIgnored?: () => Promise<void> | void;
}

export const VaultMergeCompareDialog: React.FC<VaultMergeCompareDialogProps> = ({
  items,
  recommendedWinnerId,
  matchKeyDigest,
  canIgnore = false,
  protectedItemIds,
  boundRefCounts,
  lang,
  onClose,
  onMerged,
  onIgnored,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const itemIds = useMemo(() => items.map((it) => it.id), [items]);
  const itemIdsKey = itemIds.join(',');
  const lockedWinner = useMemo(
    () => lockedProtectedWinnerId(items, protectedItemIds),
    [items, protectedItemIds]
  );

  const [winnerId, setWinnerId] = useState<string>(() =>
    pickDefaultWinnerId(items, recommendedWinnerId, protectedItemIds, boundRefCounts)
  );
  const [fieldSelections, setFieldSelections] = useState<Record<string, string>>({});
  const [seededDefaults, setSeededDefaults] = useState(false);
  const [revealSecrets, setRevealSecrets] = useState(false);
  const [confirmSameSlot, setConfirmSameSlot] = useState(false);
  const [preview, setPreview] = useState<VaultDedupPreviewResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [merging, setMerging] = useState(false);
  const [ignoring, setIgnoring] = useState(false);
  const [errMsg, setErrMsg] = useState('');

  useEffect(() => {
    setWinnerId(pickDefaultWinnerId(items, recommendedWinnerId, protectedItemIds, boundRefCounts));
    setFieldSelections({});
    setSeededDefaults(false);
    setRevealSecrets(false);
    setConfirmSameSlot(false);
    setErrMsg('');
  }, [itemIdsKey, recommendedWinnerId]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !merging && !ignoring) {
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [ignoring, merging, onClose]);

  useEffect(() => {
    if (itemIds.length < 2) return;
    let cancelled = false;
    setLoading(true);
    setErrMsg('');
    void previewVaultMerge({
      mode: 'manual',
      itemIds,
      winnerId: lockedWinner || winnerId || undefined,
      fieldSelections: Object.keys(fieldSelections).length > 0 ? fieldSelections : undefined,
      revealSecrets,
      confirmSystemManagedSameSlot: confirmSameSlot,
    })
      .then((res) => {
        if (cancelled) return;
        setPreview(res);
        const firstPlan = res.groups?.[0];
        if (!seededDefaults && firstPlan?.fieldDiffs?.length) {
          const defaults = buildInitialFieldSelections(firstPlan.fieldDiffs);
          setSeededDefaults(true);
          if (Object.keys(defaults).length > 0) {
            setFieldSelections((prev) => ({ ...defaults, ...prev }));
          }
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setErrMsg(formatVaultDedupError(err, t));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [confirmSameSlot, fieldSelections, itemIds, lockedWinner, revealSecrets, seededDefaults, t, winnerId]);

  const plan = preview?.groups?.[0] || null;
  const fieldDiffs: VaultFieldDiff[] = plan?.fieldDiffs || [];
  const hasSensitiveDiff = useMemo(() => fieldDiffs.some((fd) => fd.sensitive), [fieldDiffs]);
  const conflictDiffs = useMemo(() => fieldDiffs.filter((fd) => fd.conflict), [fieldDiffs]);
  const needsSameSlotConfirm = useMemo(
    () => Boolean(preview?.warnings?.some((w) => w.code === 'system_managed_same_slot')),
    [preview]
  );

  const unresolvedConflictCount = useMemo(() => {
    let count = 0;
    for (const fd of conflictDiffs) {
      if (!fieldSelections[fd.field]) count += 1;
    }
    return count;
  }, [conflictDiffs, fieldSelections]);

  const effectiveWinnerId = lockedWinner || plan?.winnerId || winnerId;
  const refParts = useMemo(() => formatRefMigrationParts(plan?.refMigrations, t), [plan, t]);

  const handleSelectAllFrom = (sourceItemId: string) => {
    setFieldSelections((prev) => {
      const next = { ...prev };
      for (const fd of conflictDiffs) {
        if (fd.valuesByItemId && sourceItemId in fd.valuesByItemId) {
          next[fd.field] = sourceItemId;
        }
      }
      return next;
    });
  };

  const handleMerge = async () => {
    if (merging || ignoring || loading || !plan) return;
    if (unresolvedConflictCount > 0) {
      setErrMsg(t('vaultMergeUnresolvedHint'));
      return;
    }
    if (needsSameSlotConfirm && !confirmSameSlot) {
      return;
    }
    setMerging(true);
    setErrMsg('');
    try {
      const res = await mergeVaultItems({
        mode: 'manual',
        itemIds,
        winnerId: effectiveWinnerId,
        fieldSelections: Object.keys(fieldSelections).length > 0 ? fieldSelections : undefined,
        confirmSystemManagedSameSlot: confirmSameSlot || undefined,
      });
      await onMerged(res);
    } catch (err) {
      setErrMsg(formatVaultDedupError(err, t));
    } finally {
      setMerging(false);
    }
  };

  const handleIgnore = async () => {
    if (merging || ignoring) return;
    setIgnoring(true);
    setErrMsg('');
    try {
      await ignoreVaultDuplicateGroup(itemIds, matchKeyDigest);
      await onIgnored?.();
    } catch (err) {
      setErrMsg(formatVaultDedupError(err, t));
    } finally {
      setIgnoring(false);
    }
  };

  if (typeof document === 'undefined') return null;

  const canSubmit =
    !loading &&
    !merging &&
    !ignoring &&
    Boolean(plan) &&
    unresolvedConflictCount === 0 &&
    (!needsSameSlotConfirm || confirmSameSlot);

  return createPortal(
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="vaultMergeCompareTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !merging && !ignoring) onClose();
      }}
    >
      <div className="dlg vlt-merge-dlg">
        <div className="dlg-h">
          <h3 id="vaultMergeCompareTitle">{t('vaultMergeTitle')}</h3>
        </div>
        <div className="dlg-b vlt-dlg-b">
          <div className="vlt-dedup-sec">
            <div className="vlt-dedup-sec-hd">
              <span className="vlt-dedup-sec-title">{t('vaultMergeKeepLabel')}</span>
              {hasSensitiveDiff ? (
                <button
                  type="button"
                  className="mem-act"
                  disabled={loading || merging}
                  onClick={() => setRevealSecrets((v) => !v)}
                >
                  {revealSecrets ? t('vaultMergeHideSecrets') : t('vaultMergeRevealSecrets')}
                </button>
              ) : null}
            </div>
            <div className="vlt-keep-grid" role="radiogroup" aria-label={t('vaultMergeKeepLabel')}>
              {items.map((it) => {
                const isSelected = effectiveWinnerId === it.id;
                const isProtected = Boolean(protectedItemIds[it.id]);
                const disabled = Boolean(lockedWinner && lockedWinner !== it.id) || merging;
                const refs = boundRefCounts[it.id] || 0;
                const subParts = [
                  it.subtitle || '',
                  it.targetNodeId || '',
                  refs > 0 ? t('vaultBoundRefsCount', { n: refs }) : '',
                ].filter(Boolean);
                return (
                  <button
                    key={it.id}
                    type="button"
                    role="radio"
                    aria-checked={isSelected}
                    disabled={disabled}
                    className={`vlt-keep-opt${isSelected ? ' on' : ''}`}
                    onClick={() => setWinnerId(it.id)}
                  >
                    <div className="vlt-keep-opt-top">
                      <span className="vlt-keep-opt-title">{it.title}</span>
                      {isProtected ? <span className="vlt-badge warn">{t('vaultSystemManagedBadge')}</span> : null}
                    </div>
                    {subParts.length > 0 ? <div className="vlt-meta">{subParts.join(' · ')}</div> : null}
                  </button>
                );
              })}
            </div>
            {lockedWinner ? <div className="vlt-meta">{t('vaultMergeKeepLockedHint')}</div> : null}
          </div>

          <div className="vlt-dedup-sec">
            {loading && !plan ? (
              <div className="set-card-desc">{t('loading')}</div>
            ) : fieldDiffs.length === 0 ? (
              <div className="vlt-reveal-box">
                <div className="vlt-meta">{t('vaultMergeNoDiffHint')}</div>
              </div>
            ) : (
              <>
                <div className="vlt-meta">{t('vaultMergeDiffOnlyHint')}</div>
                {conflictDiffs.length > 0 ? (
                  <div className="vlt-quick-pick-row">
                    {items.map((it) => (
                      <button
                        key={it.id}
                        type="button"
                        className="mem-act"
                        disabled={merging}
                        onClick={() => handleSelectAllFrom(it.id)}
                      >
                        {t('vaultMergeKeepAllFrom', { title: it.title })}
                      </button>
                    ))}
                  </div>
                ) : null}
                <div className="vlt-diff-list">
                  {fieldDiffs.map((fd) => {
                    const selectedSource = fieldSelections[fd.field] || '';
                    const isUnresolved = fd.conflict && !selectedSource;
                    return (
                      <div key={fd.field} className={`vlt-diff-card${isUnresolved ? ' is-conflict' : ''}`}>
                        <div className="vlt-diff-card-hd">
                          <span className="vlt-diff-field-lbl">{formatVaultFieldLabel(fd.field, t)}</span>
                          <span className={`st-ind ${fd.conflict ? (isUnresolved ? 'warn' : 'ok') : 'ok'}`}>
                            {fd.conflict ? t('vaultMergeFieldConflict') : t('vaultMergeFieldEnrich')}
                          </span>
                        </div>
                        <div
                          className="vlt-diff-cols"
                          role={fd.conflict ? 'radiogroup' : undefined}
                          aria-label={formatVaultFieldLabel(fd.field, t)}
                        >
                          {items.map((it) => {
                            const rawVal = fd.valuesByItemId?.[it.id] ?? '';
                            const displayVal = rawVal.trim() ? rawVal : t('vaultMergeEmptyVal');
                            const isEmpty = !rawVal.trim();
                            if (fd.conflict) {
                              const picked = selectedSource === it.id;
                              return (
                                <button
                                  key={it.id}
                                  type="button"
                                  role="radio"
                                  aria-checked={picked}
                                  disabled={merging}
                                  className={`vlt-diff-choice${picked ? ' on' : ''}`}
                                  onClick={() =>
                                    setFieldSelections((prev) => ({
                                      ...prev,
                                      [fd.field]: it.id,
                                    }))
                                  }
                                >
                                  <span className="vlt-diff-choice-src">{it.title}</span>
                                  <code className={`vlt-diff-val${isEmpty ? ' is-empty' : ''}`}>{displayVal}</code>
                                </button>
                              );
                            }
                            return (
                              <div key={it.id} className="vlt-diff-readonly">
                                <span className="vlt-diff-choice-src">{it.title}</span>
                                <code className={`vlt-diff-val${isEmpty ? ' is-empty' : ''}`}>{displayVal}</code>
                              </div>
                            );
                          })}
                        </div>
                        {!fd.conflict && fd.mergedPreview ? (
                          <div className="vlt-meta">
                            {t('vaultMergeAutoResult', { value: fd.mergedPreview })}
                          </div>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              </>
            )}
          </div>

          {plan ? (
            <div className="vlt-reveal-box">
              <div className="vlt-secret-k">
                {t('vaultRefMigrateTitle', { n: plan.refMigrations?.totalRefs || 0 })}
              </div>
              {refParts.length > 0 ? (
                <ul className="vlt-ref-list">
                  {refParts.map((part) => (
                    <li key={part} className="vlt-meta">
                      {part}
                    </li>
                  ))}
                </ul>
              ) : (
                <div className="vlt-meta">{t('vaultRefMigrateNone')}</div>
              )}
              {plan.kind === 'ssh_key' ? <div className="vlt-meta">{t('vaultRefMigrateSshSync')}</div> : null}
            </div>
          ) : null}

          {needsSameSlotConfirm ? (
            <div className="vlt-warn-box">
              {preview?.warnings?.map((w) => (
                <div key={w.code} className="vlt-warn-txt">
                  {w.message}
                </div>
              ))}
              <label className="vlt-check-lbl">
                <input
                  type="checkbox"
                  checked={confirmSameSlot}
                  disabled={merging}
                  onChange={(e) => setConfirmSameSlot(e.target.checked)}
                />
                <span>{t('vaultMergeConfirmSameSlot')}</span>
              </label>
            </div>
          ) : null}

          {unresolvedConflictCount > 0 ? (
            <div className="vlt-meta">{t('vaultMergeUnresolvedHint')}</div>
          ) : null}

          {errMsg ? <div className="msg-err">{errMsg}</div> : null}
        </div>
        <div className="dlg-f vlt-merge-dlg-f">
          <div className="vlt-merge-dlg-f-left">
            {canIgnore ? (
              <button
                type="button"
                className="btn"
                disabled={merging || ignoring}
                onClick={() => void handleIgnore()}
              >
                {t('vaultDedupIgnoreBtn')}
              </button>
            ) : null}
          </div>
          <div className="vlt-merge-dlg-f-right">
            <button type="button" className="btn" disabled={merging || ignoring} onClick={onClose}>
              {t('cancel')}
            </button>
            <button
              type="button"
              className="btn go"
              disabled={!canSubmit}
              onClick={() => void handleMerge()}
            >
              {merging ? t('vaultMergeApplying') : t('vaultMergeApplyBtn')}
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body
  );
};
