import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ConfirmOptions,
  ResolvedLang,
  VaultDedupGroup,
  VaultDedupMergeResponse,
  VaultDedupPreviewResponse,
  VaultDedupScanResponse,
  VaultItemSummary,
} from '../../types';
import {
  ignoreVaultDuplicateGroup,
  mergeVaultItems,
  previewVaultMerge,
  scanVaultDuplicates,
  unignoreVaultDuplicatePair,
} from '../../lib/apiVault';
import { translate } from '../../lib/i18n';
import {
  formatRefMigrationParts,
  formatVaultDedupError,
  formatVaultFieldLabel,
  formatVaultMatchReason,
} from '../../lib/vaultDedup';
import { VaultMergeCompareDialog } from './VaultMergeCompareDialog';

export interface VaultDedupWizardModalProps {
  items: VaultItemSummary[];
  protectedItemIds: Record<string, string>;
  boundRefCounts: Record<string, number>;
  lang: ResolvedLang;
  onClose: () => void;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onMutated: () => Promise<void> | void;
}

export const VaultDedupWizardModal: React.FC<VaultDedupWizardModalProps> = ({
  items,
  protectedItemIds,
  boundRefCounts,
  lang,
  onClose,
  onToast,
  onConfirm,
  onMutated,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [scanning, setScanning] = useState(true);
  const [scanResult, setScanResult] = useState<VaultDedupScanResponse | null>(null);
  const [safePreview, setSafePreview] = useState<VaultDedupPreviewResponse | null>(null);
  const [mergingAllSafe, setMergingAllSafe] = useState(false);
  const [busyGroupId, setBusyGroupId] = useState<string | null>(null);
  const [busyUnignoreKey, setBusyUnignoreKey] = useState<string | null>(null);
  const [showIgnored, setShowIgnored] = useState(false);
  const [activeGroup, setActiveGroup] = useState<VaultDedupGroup | null>(null);
  const [errMsg, setErrMsg] = useState('');

  const itemTitleById = useMemo(() => {
    const map: Record<string, string> = {};
    for (const it of items) {
      map[it.id] = it.title;
    }
    return map;
  }, [items]);

  const runScan = useCallback(async () => {
    setScanning(true);
    setErrMsg('');
    try {
      const scan = await scanVaultDuplicates({});
      setScanResult(scan);
      if (scan.safeGroups && scan.safeGroups.length > 0) {
        const prev = await previewVaultMerge({ mode: 'safe_all' }).catch(() => null);
        setSafePreview(prev);
      } else {
        setSafePreview(null);
      }
    } catch (err) {
      setErrMsg(formatVaultDedupError(err, t));
    } finally {
      setScanning(false);
    }
  }, [t]);

  useEffect(() => {
    void runScan();
  }, [runScan]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !activeGroup && !mergingAllSafe) {
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [activeGroup, mergingAllSafe, onClose]);

  const notifyMergeToast = useCallback(
    (res: VaultDedupMergeResponse) => {
      const refs = res.refMigrations?.totalRefs || 0;
      const key = res.sshConfigSynced ? 'vaultDedupMergeSuccessSshToast' : 'vaultDedupMergeSuccessToast';
      onToast(
        t(key, {
          groups: res.mergedGroups,
          removed: res.eliminatedItems,
          refs,
        })
      );
    },
    [onToast, t]
  );

  const handleMergeAllSafe = () => {
    if (!scanResult || scanResult.safeGroups.length === 0 || mergingAllSafe) return;
    const groupsCount = safePreview?.totalMergedGroups ?? scanResult.safeGroups.length;
    const removedCount =
      safePreview?.totalRemovedItems ??
      scanResult.safeGroups.reduce((acc, g) => acc + Math.max(0, g.items.length - 1), 0);
    const refsCount =
      safePreview?.refMigrations?.totalRefs ??
      scanResult.safeGroups.reduce((acc, g) => acc + (g.refMigrations?.totalRefs || 0), 0);

    onConfirm({
      title: t('vaultDedupSafeConfirmTitle'),
      text: t('vaultDedupSafeConfirmBody', {
        groups: groupsCount,
        removed: removedCount,
        refs: refsCount,
      }),
      okText: t('vaultDedupMergeAllSafeBtn', { n: groupsCount }),
      okClass: 'go',
      onOk: async () => {
        setMergingAllSafe(true);
        setErrMsg('');
        try {
          const res = await mergeVaultItems({ mode: 'safe_all' });
          notifyMergeToast(res);
          await onMutated();
          await runScan();
        } catch (err) {
          setErrMsg(formatVaultDedupError(err, t));
        } finally {
          setMergingAllSafe(false);
        }
      },
    });
  };

  const handleIgnoreGroup = async (group: VaultDedupGroup) => {
    if (busyGroupId) return;
    setBusyGroupId(group.groupId);
    setErrMsg('');
    try {
      await ignoreVaultDuplicateGroup(
        group.items.map((it) => it.id),
        group.matchKeyDigest
      );
      onToast(t('vaultDedupIgnoredToast'));
      await runScan();
    } catch (err) {
      setErrMsg(formatVaultDedupError(err, t));
    } finally {
      setBusyGroupId(null);
    }
  };

  const handleUnignorePair = async (itemIdA: string, itemIdB: string) => {
    const key = `${itemIdA}:${itemIdB}`;
    if (busyUnignoreKey) return;
    setBusyUnignoreKey(key);
    setErrMsg('');
    try {
      await unignoreVaultDuplicatePair(itemIdA, itemIdB);
      onToast(t('vaultDedupUnignoredToast'));
      await runScan();
    } catch (err) {
      setErrMsg(formatVaultDedupError(err, t));
    } finally {
      setBusyUnignoreKey(null);
    }
  };

  const safeGroups = scanResult?.safeGroups || [];
  const conflictGroups = scanResult?.conflictGroups || [];
  const ignoredPairs = scanResult?.ignoredPairs || [];
  const safeRefParts = useMemo(
    () => formatRefMigrationParts(safePreview?.refMigrations, t),
    [safePreview, t]
  );

  const renderGroupRow = (group: VaultDedupGroup, isSafe: boolean) => {
    const tierLabel =
      group.tier === 'safe_identical'
        ? t('vaultDedupTierIdentical')
        : group.tier === 'safe_enrichable'
          ? t('vaultDedupTierEnrichable')
          : t('vaultDedupTierConflict');
    const diffFields = isSafe ? group.enrichableFields || [] : group.conflictFields || [];
    const refsCount = group.refMigrations?.totalRefs || 0;
    const isProtected = Boolean(group.protectedItemIds && group.protectedItemIds.length > 0);
    const metaParts = [
      formatVaultMatchReason(group.matchReason, t),
      diffFields.length > 0 ? diffFields.map((f) => formatVaultFieldLabel(f, t)).join(', ') : '',
      refsCount > 0 ? t('vaultBoundRefsCount', { n: refsCount }) : '',
    ].filter(Boolean);

    return (
      <div key={group.groupId} className="vlt-dedup-group-row">
        <div className="vlt-dedup-group-main">
          <div className="vlt-dedup-group-top">
            <span className="vlt-preview-title">
              {group.items.map((it) => it.title).join(' / ')}
            </span>
            <span className={`st-ind ${isSafe ? 'ok' : 'warn'}`}>{tierLabel}</span>
            {isProtected ? <span className="vlt-badge warn">{t('vaultSystemManagedBadge')}</span> : null}
          </div>
          {metaParts.length > 0 ? <div className="vlt-meta">{metaParts.join(' · ')}</div> : null}
          <div className="vlt-dedup-chips">
            {group.items.map((it) => {
              const itemRefs = group.refUsageByItemId?.[it.id] ?? boundRefCounts[it.id] ?? 0;
              const chipSub = [
                it.username || it.subtitle || '',
                it.targetNodeId || '',
                itemRefs > 0 ? t('vaultBoundRefsCount', { n: itemRefs }) : '',
              ]
                .filter(Boolean)
                .join(' · ');
              return (
                <span key={it.id} className="vlt-dedup-item-chip">
                  <strong>{it.title}</strong>
                  {chipSub ? <span className="vlt-meta">{chipSub}</span> : null}
                </span>
              );
            })}
          </div>
        </div>
        <div className="mem-acts">
          <button
            type="button"
            className={`mem-act${isSafe ? '' : ' go'}`}
            disabled={mergingAllSafe || busyGroupId === group.groupId}
            onClick={() => setActiveGroup(group)}
          >
            {isSafe ? t('vaultDedupInspectBtn') : t('vaultDedupCompareMergeBtn')}
          </button>
          {!isSafe ? (
            <button
              type="button"
              className="mem-act"
              disabled={mergingAllSafe || busyGroupId === group.groupId}
              onClick={() => void handleIgnoreGroup(group)}
            >
              {t('vaultDedupIgnoreBtn')}
            </button>
          ) : null}
        </div>
      </div>
    );
  };

  if (typeof document === 'undefined') return null;

  return (
    <>
      {createPortal(
        <div
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="vaultDedupWizardTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !mergingAllSafe && !activeGroup) onClose();
          }}
        >
          <div className="dlg vlt-merge-dlg">
            <div className="dlg-h vlt-dedup-dlg-h">
              <h3 id="vaultDedupWizardTitle">{t('vaultDedupTitle')}</h3>
              <button
                type="button"
                className="mp"
                disabled={scanning || mergingAllSafe}
                onClick={() => void runScan()}
              >
                {t('vaultDedupRescanBtn')}
              </button>
            </div>
            <div className="dlg-b vlt-dlg-b">
              {scanning && !scanResult ? (
                <div className="set-card-desc">{t('vaultDedupScanning')}</div>
              ) : scanResult ? (
                <>
                  <div className="vlt-meta">
                    {t('vaultDedupSummaryLine', {
                      scanned: scanResult.summary.totalScanned,
                      safe: scanResult.summary.safeGroups,
                      conflict: scanResult.summary.conflictGroups,
                      reducible: scanResult.summary.reducibleItems,
                    })}
                  </div>

                  {safeGroups.length === 0 && conflictGroups.length === 0 ? (
                    <div className="vlt-empty">
                      <div className="vlt-empty-hd">
                        <strong>{t('vaultDedupEmptyTitle')}</strong>
                      </div>
                      <p className="set-card-desc">{t('vaultDedupEmptyDesc')}</p>
                    </div>
                  ) : null}

                  {safeGroups.length > 0 ? (
                    <section className="vlt-dedup-tier">
                      <div className="vlt-dedup-sec-hd">
                        <div>
                          <div className="vlt-dedup-sec-title">
                            {t('vaultDedupSafeSectionTitle', { n: safeGroups.length })}
                          </div>
                          <div className="vlt-meta">{t('vaultDedupSafeSectionDesc')}</div>
                        </div>
                        <button
                          type="button"
                          className="mp go"
                          disabled={mergingAllSafe || scanning}
                          onClick={handleMergeAllSafe}
                        >
                          {mergingAllSafe
                            ? t('vaultDedupMergingAllSafe')
                            : t('vaultDedupMergeAllSafeBtn', { n: safeGroups.length })}
                        </button>
                      </div>

                      {safePreview ? (
                        <div className="vlt-reveal-box">
                          <div className="vlt-secret-k">
                            {t('vaultDedupSafePreviewLine', {
                              groups: safePreview.totalMergedGroups,
                              removed: safePreview.totalRemovedItems,
                              refs: safePreview.refMigrations?.totalRefs || 0,
                            })}
                          </div>
                          {safeRefParts.length > 0 ? (
                            <ul className="vlt-ref-list">
                              {safeRefParts.map((part) => (
                                <li key={part} className="vlt-meta">
                                  {part}
                                </li>
                              ))}
                            </ul>
                          ) : null}
                        </div>
                      ) : null}

                      <div className="vlt-dedup-group-list">
                        {safeGroups.map((g) => renderGroupRow(g, true))}
                      </div>
                    </section>
                  ) : null}

                  {conflictGroups.length > 0 ? (
                    <section className="vlt-dedup-tier">
                      <div className="vlt-dedup-sec-hd">
                        <div>
                          <div className="vlt-dedup-sec-title">
                            {t('vaultDedupConflictSectionTitle', { n: conflictGroups.length })}
                          </div>
                          <div className="vlt-meta">{t('vaultDedupConflictSectionDesc')}</div>
                        </div>
                      </div>
                      <div className="vlt-dedup-group-list">
                        {conflictGroups.map((g) => renderGroupRow(g, false))}
                      </div>
                    </section>
                  ) : null}

                  {ignoredPairs.length > 0 ? (
                    <section className="vlt-dedup-tier">
                      <button
                        type="button"
                        className="vlt-ignored-toggle"
                        aria-expanded={showIgnored}
                        onClick={() => setShowIgnored((v) => !v)}
                      >
                        <span>{t('vaultDedupIgnoredSectionTitle', { n: ignoredPairs.length })}</span>
                        <span className="vlt-meta">{showIgnored ? '−' : '+'}</span>
                      </button>
                      {showIgnored ? (
                        <div className="vlt-dedup-group-list">
                          {ignoredPairs.map((pair) => {
                            const key = `${pair.itemIdMin}:${pair.itemIdMax}`;
                            const nameA = itemTitleById[pair.itemIdMin] || pair.itemIdMin;
                            const nameB = itemTitleById[pair.itemIdMax] || pair.itemIdMax;
                            return (
                              <div key={key} className="vlt-dedup-group-row">
                                <div className="vlt-dedup-group-main">
                                  <span className="vlt-preview-title">
                                    {nameA} / {nameB}
                                  </span>
                                </div>
                                <button
                                  type="button"
                                  className="mem-act"
                                  disabled={busyUnignoreKey === key}
                                  onClick={() => void handleUnignorePair(pair.itemIdMin, pair.itemIdMax)}
                                >
                                  {t('vaultDedupUnignoreBtn')}
                                </button>
                              </div>
                            );
                          })}
                        </div>
                      ) : null}
                    </section>
                  ) : null}
                </>
              ) : null}

              {errMsg ? <div className="msg-err">{errMsg}</div> : null}
            </div>
            <div className="dlg-f">
              <button type="button" className="btn" disabled={mergingAllSafe} onClick={onClose}>
                {t('close')}
              </button>
            </div>
          </div>
        </div>,
        document.body
      )}

      {activeGroup ? (
        <VaultMergeCompareDialog
          items={activeGroup.items}
          recommendedWinnerId={activeGroup.recommendedWinnerId}
          matchKeyDigest={activeGroup.matchKeyDigest}
          canIgnore={activeGroup.tier === 'conflict'}
          protectedItemIds={protectedItemIds}
          boundRefCounts={boundRefCounts}
          lang={lang}
          onClose={() => setActiveGroup(null)}
          onMerged={async (res) => {
            setActiveGroup(null);
            notifyMergeToast(res);
            await onMutated();
            await runScan();
          }}
          onIgnored={async () => {
            setActiveGroup(null);
            onToast(t('vaultDedupIgnoredToast'));
            await runScan();
          }}
        />
      ) : null}
    </>
  );
};
