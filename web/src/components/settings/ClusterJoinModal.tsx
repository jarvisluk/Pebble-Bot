import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ClusterJoinPreviewResponse,
  ClusterJoinResponse,
  JoinResolutionChoice,
  ResolvedLang,
} from '../../types';
import { executeClusterJoin, previewClusterJoin } from '../../lib/api';
import {
  botStrategyOptions,
  buildJoinResolutionsPayload,
  initJoinResolutions,
  isBotCollision,
  isProjectCollision,
  projectResolutionKey,
  projectStrategyOptions,
  resolveRemoteHostLabel,
  strategyRequiresNewId,
  summarizeJoinPlan,
} from '../../lib/clusterJoin';
import { translate } from '../../lib/i18n';

interface ClusterJoinModalProps {
  open: boolean;
  lang: ResolvedLang;
  onClose: () => void;
  onToast: (msg: string) => void;
  onJoined: (res: ClusterJoinResponse) => Promise<void> | void;
}

export const ClusterJoinModal: React.FC<ClusterJoinModalProps> = ({
  open,
  lang,
  onClose,
  onToast,
  onJoined,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [step, setStep] = useState<'connect' | 'preview'>('connect');
  const [peerUrl, setPeerUrl] = useState('');
  const [peerToken, setPeerToken] = useState('');
  const [peerLabel, setPeerLabel] = useState('');
  const [preview, setPreview] = useState<ClusterJoinPreviewResponse | null>(null);
  const [botResolutions, setBotResolutions] = useState<Record<string, JoinResolutionChoice>>({});
  const [projectResolutions, setProjectResolutions] = useState<Record<string, JoinResolutionChoice>>({});
  const [previewing, setPreviewing] = useState(false);
  const [joining, setJoining] = useState(false);
  const [err, setErr] = useState('');

  const busy = previewing || joining;

  useEffect(() => {
    if (!open) return;
    setStep('connect');
    setPeerUrl('');
    setPeerToken('');
    setPeerLabel('');
    setPreview(null);
    setBotResolutions({});
    setProjectResolutions({});
    setPreviewing(false);
    setJoining(false);
    setErr('');
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (!busy) onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, busy, onClose]);

  if (!open || typeof document === 'undefined') return null;

  const statusLabel = (classification: string): string => {
    const key = `clusterJoinStatus_${classification}`;
    const label = translate(lang, key);
    return label === key ? classification : label;
  };

  const strategyLabel = (strategy: string): string => {
    const key = `clusterJoinStrategy_${strategy}`;
    const label = translate(lang, key);
    return label === key ? strategy : label;
  };

  const statusBadgeClass = (classification: string): string => {
    if (
      classification === 'collision' ||
      classification === 'id_collision_different_repo' ||
      classification === 'same_repo_different_id'
    ) {
      return 'mp warn';
    }
    if (classification === 'add_from_remote' || classification === 'update_from_remote') {
      return 'mp ok';
    }
    return 'mp cjoin-badge-neutral';
  };

  const handlePreview = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const url = peerUrl.trim();
    if (!url) {
      setErr(t('clusterJoinUrlRequired'));
      return;
    }
    setPreviewing(true);
    setErr('');
    try {
      const resp = await previewClusterJoin({
        peerUrl: url,
        peerToken: peerToken.trim() || undefined,
        peerLabel: peerLabel.trim() || undefined,
      });
      const init = initJoinResolutions(resp.plan);
      setPreview(resp);
      setBotResolutions(init.botResolutions);
      setProjectResolutions(init.projectResolutions);
      setStep('preview');
    } catch (error) {
      if (error instanceof Error && error.message === 'unauthorized') return;
      setErr(error instanceof Error && error.message ? error.message : t('clusterJoinFailed'));
    } finally {
      setPreviewing(false);
    }
  };

  const handleConfirmJoin = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy || !preview) return;
    setJoining(true);
    setErr('');
    try {
      const payload = buildJoinResolutionsPayload(
        preview.plan,
        botResolutions,
        projectResolutions
      );
      const res = await executeClusterJoin({
        peerUrl: peerUrl.trim(),
        peerToken: peerToken.trim() || undefined,
        peerId: preview.remoteHostId || undefined,
        peerLabel: peerLabel.trim() || undefined,
        botResolutions: payload.botResolutions,
        projectResolutions: payload.projectResolutions,
      });
      const hostName =
        res.peer?.label?.trim() ||
        res.peer?.id?.trim() ||
        resolveRemoteHostLabel(preview, peerLabel, peerUrl);
      onToast(t('clusterJoinSuccessToast', { host: hostName }));
      await onJoined(res);
      onClose();
    } catch (error) {
      if (error instanceof Error && error.message === 'unauthorized') return;
      setErr(error instanceof Error && error.message ? error.message : t('clusterJoinFailed'));
    } finally {
      setJoining(false);
    }
  };

  const plan = preview?.plan;
  const bots = plan?.bots || [];
  const projects = plan?.projects || [];
  const summaryCounts = plan ? summarizeJoinPlan(plan) : null;
  const remoteHostName = preview
    ? resolveRemoteHostLabel(preview, peerLabel, peerUrl)
    : '';
  const hasCollisions = Boolean(
    summaryCounts && (summaryCounts.conflictsCount > 0 || plan?.summary?.requiresResolution)
  );
  const isCompatBlocked = preview?.compatStatus === 'incompatible';
  const compatBlockedText = isCompatBlocked
    ? preview?.compatReason === 'local_version_too_old'
      ? t('clusterJoinCompatBlockedLocal', { min: preview?.requiredVersion || '' })
      : t('clusterJoinCompatBlockedPeer', {
          version: preview?.remoteVersion || '?',
          min: preview?.requiredVersion || '',
        })
    : '';
  const remoteHostWithVersion = preview?.remoteVersion
    ? `${remoteHostName} (v${preview.remoteVersion})`
    : remoteHostName;

  return createPortal(
    <div
      id="clusterJoinDlg"
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="clusterJoinTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) onClose();
      }}
    >
      {step === 'connect' ? (
        <form className="dlg" autoComplete="off" onSubmit={(e) => void handlePreview(e)}>
          <div className="dlg-h dlg-h-col">
            <h3 id="clusterJoinTitle">{t('clusterJoinTitle')}</h3>
            <p>{t('clusterJoinDesc')}</p>
          </div>
          <div className="dlg-b">
            <div className="fld">
              <label htmlFor="clusterJoinUrl">{t('clusterJoinUrlLabel')}</label>
              <input
                id="clusterJoinUrl"
                className="mono"
                placeholder={t('clusterJoinUrlPh')}
                spellCheck={false}
                required
                disabled={busy}
                value={peerUrl}
                onChange={(e) => setPeerUrl(e.target.value)}
              />
            </div>
            <div className="fld">
              <label htmlFor="clusterJoinToken">{t('clusterJoinTokenLabel')}</label>
              <input
                id="clusterJoinToken"
                type="password"
                className="mono"
                placeholder={t('clusterJoinTokenPh')}
                autoComplete="off"
                disabled={busy}
                value={peerToken}
                onChange={(e) => setPeerToken(e.target.value)}
              />
            </div>
            <div className="fld">
              <label htmlFor="clusterJoinLabel">{t('clusterJoinLabelField')}</label>
              <input
                id="clusterJoinLabel"
                placeholder={t('clusterJoinLabelPh')}
                disabled={busy}
                value={peerLabel}
                onChange={(e) => setPeerLabel(e.target.value)}
              />
            </div>
            {err && <div className="msg-err">{err}</div>}
          </div>
          <div className="dlg-f">
            <button type="button" className="btn" disabled={busy} onClick={onClose}>
              {t('cancel')}
            </button>
            <button type="submit" id="clusterJoinPreviewBtn" className="btn go" disabled={busy}>
              {previewing ? t('clusterJoinPreviewing') : t('clusterJoinPreviewBtn')}
            </button>
          </div>
        </form>
      ) : (
        <form className="dlg wide" autoComplete="off" onSubmit={(e) => void handleConfirmJoin(e)}>
          <div className="dlg-h dlg-h-col">
            <h3 id="clusterJoinTitle">{t('clusterJoinTitle')}</h3>
            <p>{t('clusterJoinRemoteHost', { host: remoteHostWithVersion })}</p>
          </div>
          <div className="dlg-b">
            {isCompatBlocked && (
              <div className="msg-err">{compatBlockedText}</div>
            )}
            {summaryCounts && (
              <div className="note cjoin-summary">
                <div className="cjoin-summary-counts">
                  {t('clusterJoinPreviewSummary', {
                    new: summaryCounts.newCount,
                    local: summaryCounts.localCount,
                    identical: summaryCounts.identicalCount,
                    conflicts: summaryCounts.conflictsCount,
                  })}
                </div>
                <div className={`cjoin-summary-hint${hasCollisions ? ' warn' : ''}`}>
                  {hasCollisions ? t('clusterJoinCollisionsHint') : t('clusterJoinNoCollisions')}
                </div>
              </div>
            )}

            {bots.length === 0 && projects.length === 0 ? (
              <div className="set-card-desc">{t('clusterJoinEmptyPlan')}</div>
            ) : (
              <>
                {bots.length > 0 && (
                  <div className="cjoin-section">
                    <div className="cjoin-section-hd">{t('clusterJoinBotsSection')}</div>
                    <div className="cjoin-list">
                      {bots.map((item) => {
                        const colliding = isBotCollision(item);
                        const opts = botStrategyOptions(item);
                        const choice = botResolutions[item.botId] || {
                          strategy: item.defaultStrategy || opts[0] || 'merge',
                          newId: item.suggestedRenameId || '',
                        };
                        const displayName = item.remoteName || item.localName || item.botId;
                        const nameChanged = Boolean(
                          item.localName && item.remoteName && item.localName !== item.remoteName
                        );
                        return (
                          <div key={item.botId} className="cjoin-item">
                            <div className="cjoin-item-hd">
                              <div className="cjoin-item-main">
                                <span className="cjoin-item-name">{displayName}</span>
                                <span className="cjoin-item-id">{item.botId}</span>
                              </div>
                              <span className={statusBadgeClass(item.classification)}>
                                {statusLabel(item.classification)}
                              </span>
                            </div>
                            {nameChanged && (
                              <div className="cjoin-item-meta">
                                {`${item.localName} ↔ ${item.remoteName}`}
                              </div>
                            )}
                            {item.diffFields && item.diffFields.length > 0 && (
                              <div className="cjoin-item-meta">
                                {t('clusterJoinDiffFields', { fields: item.diffFields.join(', ') })}
                              </div>
                            )}
                            {colliding && (
                              <div className="cjoin-resolve">
                                <div className="fld">
                                  <label htmlFor={`cjoin-bot-strat-${item.botId}`}>
                                    {t('clusterJoinStrategyLabel')}
                                  </label>
                                  <select
                                    id={`cjoin-bot-strat-${item.botId}`}
                                    disabled={busy}
                                    value={choice.strategy}
                                    onChange={(e) => {
                                      const nextStrategy = e.target.value;
                                      setBotResolutions((prev) => ({
                                        ...prev,
                                        [item.botId]: {
                                          strategy: nextStrategy,
                                          newId:
                                            prev[item.botId]?.newId ?? item.suggestedRenameId ?? '',
                                        },
                                      }));
                                    }}
                                  >
                                    {opts.map((opt) => (
                                      <option key={opt} value={opt}>
                                        {strategyLabel(opt)}
                                      </option>
                                    ))}
                                  </select>
                                </div>
                                {strategyRequiresNewId(choice.strategy) && (
                                  <div className="fld">
                                    <label htmlFor={`cjoin-bot-newid-${item.botId}`}>
                                      {t('clusterJoinRenameIdLabel')}
                                    </label>
                                    <input
                                      id={`cjoin-bot-newid-${item.botId}`}
                                      className="mono"
                                      spellCheck={false}
                                      disabled={busy}
                                      placeholder={t('clusterJoinRenameIdPh', {
                                        id: item.suggestedRenameId || `${item.botId}-local`,
                                      })}
                                      value={choice.newId || ''}
                                      onChange={(e) => {
                                        const val = e.target.value;
                                        setBotResolutions((prev) => ({
                                          ...prev,
                                          [item.botId]: {
                                            strategy: choice.strategy,
                                            newId: val,
                                          },
                                        }));
                                      }}
                                    />
                                  </div>
                                )}
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {projects.length > 0 && (
                  <div className="cjoin-section">
                    <div className="cjoin-section-hd">{t('clusterJoinProjectsSection')}</div>
                    <div className="cjoin-list">
                      {projects.map((item, idx) => {
                        const colliding = isProjectCollision(item);
                        const resKey = projectResolutionKey(item);
                        const rowKey = `${resKey || item.projectId}-${idx}`;
                        const opts = projectStrategyOptions(item);
                        const choice = projectResolutions[resKey] || {
                          strategy: item.defaultStrategy || opts[0] || 'keep_local',
                          newId: item.suggestedRenameId || '',
                        };
                        const displayName = item.remoteName || item.localName || item.projectId;
                        const idDisplay =
                          item.classification === 'same_repo_different_id' &&
                          item.localProjectId &&
                          item.remoteProjectId
                            ? `${item.localProjectId} ↔ ${item.remoteProjectId}`
                            : item.projectId;
                        return (
                          <div key={rowKey} className="cjoin-item">
                            <div className="cjoin-item-hd">
                              <div className="cjoin-item-main">
                                <span className="cjoin-item-name">{displayName}</span>
                                <span className="cjoin-item-id">{idDisplay}</span>
                              </div>
                              <span className={statusBadgeClass(item.classification)}>
                                {statusLabel(item.classification)}
                              </span>
                            </div>
                            {item.suggestion && (
                              <div className="cjoin-item-meta">{item.suggestion}</div>
                            )}
                            {colliding && (
                              <div className="cjoin-resolve">
                                <div className="fld">
                                  <label htmlFor={`cjoin-proj-strat-${rowKey}`}>
                                    {t('clusterJoinStrategyLabel')}
                                  </label>
                                  <select
                                    id={`cjoin-proj-strat-${rowKey}`}
                                    disabled={busy}
                                    value={choice.strategy}
                                    onChange={(e) => {
                                      const nextStrategy = e.target.value;
                                      setProjectResolutions((prev) => ({
                                        ...prev,
                                        [resKey]: {
                                          strategy: nextStrategy,
                                          newId:
                                            prev[resKey]?.newId ?? item.suggestedRenameId ?? '',
                                        },
                                      }));
                                    }}
                                  >
                                    {opts.map((opt) => (
                                      <option key={opt} value={opt}>
                                        {strategyLabel(opt)}
                                      </option>
                                    ))}
                                  </select>
                                </div>
                                {strategyRequiresNewId(choice.strategy) && (
                                  <div className="fld">
                                    <label htmlFor={`cjoin-proj-newid-${rowKey}`}>
                                      {t('clusterJoinRenameIdLabel')}
                                    </label>
                                    <input
                                      id={`cjoin-proj-newid-${rowKey}`}
                                      className="mono"
                                      spellCheck={false}
                                      disabled={busy}
                                      placeholder={t('clusterJoinRenameIdPh', {
                                        id: item.suggestedRenameId || `${item.projectId}-local`,
                                      })}
                                      value={choice.newId || ''}
                                      onChange={(e) => {
                                        const val = e.target.value;
                                        setProjectResolutions((prev) => ({
                                          ...prev,
                                          [resKey]: {
                                            strategy: choice.strategy,
                                            newId: val,
                                          },
                                        }));
                                      }}
                                    />
                                  </div>
                                )}
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}
              </>
            )}

            {err && <div className="msg-err">{err}</div>}
          </div>
          <div className="dlg-f">
            <button
              type="button"
              className="btn"
              disabled={busy}
              onClick={() => {
                setErr('');
                setStep('connect');
              }}
            >
              {t('clusterJoinBackBtn')}
            </button>
            <button type="button" className="btn" disabled={busy} onClick={onClose}>
              {t('cancel')}
            </button>
            <button
              type="submit"
              id="clusterJoinConfirmBtn"
              className="btn go"
              disabled={busy || isCompatBlocked}
            >
              {joining ? t('clusterJoinJoining') : t('clusterJoinConfirmBtn')}
            </button>
          </div>
        </form>
      )}
    </div>,
    document.body
  );
};
