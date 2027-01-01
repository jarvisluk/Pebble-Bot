import '../styles/features/cards.css';
import React, { useEffect, useState } from 'react';
import type { ChatCard, ChatCardAction, ChatCardItem, HarnessInfo, ResolvedLang, SettingsData } from '../types';
import { translate } from '../lib/i18n';
import { APIError } from '../lib/api';
import {
  formatVaultAutoReuseText,
  isCardItemResolved,
  isVaultAutoReusedReceipt,
  resolveActionCardItems,
  resolveCardActionLabel,
  resolveCardEyebrow,
  resolveCardItemStatusLabel,
  resolveCardTaskAttribution,
  resolveSystemCardCopy,
  resolveSystemFieldLabel,
  resolveSystemFieldValue,
  resolveTakeoverOpenDesktopInvocation,
  resolveTakeoverTerminalState,
  resolveTaskCardTerminalDetail,
  resolveTaskCardTerminalState,
  resolveVaultCardErrorText,
  resolveVaultSaveTerminalState,
} from '../lib/actionCardModel';
import { ActionCardSettings, buildInitialSettingValues, formatAppliedSettingsSummary, resolveCardScopeLabel } from './ActionCardSettings';

interface ActionCardProps {
  card: ChatCard;
  lang: ResolvedLang;
  activeBotId?: string;
  messageOriginHost?: string;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onOpenDesktopTarget?: (target: string, botId?: string) => void;
  onRespond?: (cardId: string, actionId: string, selectedOption?: string, values?: Record<string, unknown>, itemId?: string) => Promise<void>;
}

function statusLabelKey(status: string, isSettings: boolean): string {
  switch (status) {
    case 'confirmed': return isSettings ? 'cardStatusApplied' : 'cardStatusConfirmed';
    case 'dismissed': return 'cardStatusDismissed';
    case 'failed': return 'cardStatusFailed';
    default: return 'cardStatusPending';
  }
}

function actionBtnClass(act: ChatCardAction): string {
  if (act.kind === 'takeover_open_desktop') return 'btn ac-btn ac-btn-takeover';
  switch (act.style) {
    case 'primary': return 'btn go ac-btn ac-btn-primary';
    case 'danger': return 'btn ac-btn ac-btn-danger';
    default: return 'btn ac-btn ac-btn-ghost';
  }
}

const ActionCardInner: React.FC<ActionCardProps> = ({
  card,
  lang,
  activeBotId,
  messageOriginHost,
  settings,
  harnesses,
  models,
  modelNames,
  onLoadModels,
  onOpenDesktopTarget,
  onRespond,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const items = resolveActionCardItems(card);
  const hasItems = items.length > 0;
  const options = hasItems ? [] : (card.options || []);
  const fields = card.fields || [];
  const settingsItems = card.settings || [];
  const actions = hasItems ? [] : (card.actions || []);
  const initialOpt = card.selectedOption || options[0]?.id || '';
  const isSettingsCard = card.kind === 'settings' || settingsItems.length > 0;
  const [selectedOpt, setSelectedOpt] = useState<string>(initialOpt);
  const [draftValues, setDraftValues] = useState<Record<string, unknown>>(() => buildInitialSettingValues(settingsItems));
  const [submittingActionId, setSubmittingActionId] = useState<string | null>(null);
  const [submittingItemKey, setSubmittingItemKey] = useState<string | null>(null);
  const [localError, setLocalError] = useState<string>('');
  const [itemErrors, setItemErrors] = useState<Record<string, string>>({});

  useEffect(() => {
    setSelectedOpt(card.selectedOption || (card.options?.[0]?.id ?? ''));
    setDraftValues(buildInitialSettingValues(card.settings || []));
    setLocalError('');
    setItemErrors({});
  }, [card.id, card.selectedOption, card.status, card.errorText]);

  const takeoverTerminal = resolveTakeoverTerminalState(card);
  const vaultSaveTerminal = resolveVaultSaveTerminalState(card);
  const taskTerminal = resolveTaskCardTerminalState(card);
  const isTerminal = !hasItems && (card.status === 'confirmed' || card.status === 'dismissed' || takeoverTerminal !== null);
  const busy = submittingActionId !== null;
  const effectiveError = localError || (!hasItems && card.status === 'failed' ? card.errorText || '' : '');
  const sysCopy = resolveSystemCardCopy(card, t);
  const explicitBadge = sysCopy.badge;
  const displayTitle = sysCopy.title;
  const displayDesc = sysCopy.description;
  const taskOrigin = card.taskAlias?.trim() ? `@${card.taskAlias.trim()}` : (card.taskTitle?.trim() || '');
  const scopeLabel = isSettingsCard ? resolveCardScopeLabel(card, lang) : '';
  const eyebrow = resolveCardEyebrow(card, explicitBadge);

  const handleItemAction = async (item: ChatCardItem, act: ChatCardAction) => {
    if (isCardItemResolved(item) || !onRespond) return;
    const itemKey = `${item.id}::${act.id}`;
    if (submittingItemKey !== null) return;
    setItemErrors((prev) => {
      if (!prev[item.id]) return prev;
      const next = { ...prev };
      delete next[item.id];
      return next;
    });
    setSubmittingItemKey(itemKey);
    try {
      await onRespond(card.id, act.id, undefined, undefined, item.id);
    } catch (e) {
      const code = e instanceof APIError ? e.code : undefined;
      const fallback = e instanceof Error ? e.message : String(e);
      setItemErrors((prev) => ({ ...prev, [item.id]: resolveVaultCardErrorText(code, fallback, t) }));
    } finally {
      setSubmittingItemKey(null);
    }
  };

  const handleAction = async (act: ChatCardAction) => {
    if (isTerminal) return;
    if (act.kind === 'takeover_open_desktop') {
      if (!onOpenDesktopTarget) return;
      const { target, botId } = resolveTakeoverOpenDesktopInvocation(act, { messageOriginHost, activeBotId });
      onOpenDesktopTarget(target, botId);
      return;
    }
    if (!onRespond || busy) return;
    setLocalError('');
    setSubmittingActionId(act.id);
    try {
      const sendValues = act.kind === 'apply_settings' && settingsItems.length > 0 ? draftValues : undefined;
      await onRespond(card.id, act.id, options.length > 0 ? selectedOpt : undefined, sendValues);
    } catch (e) {
      const code = e instanceof APIError ? e.code : undefined;
      const fallback = e instanceof Error ? e.message : String(e);
      setLocalError(resolveVaultCardErrorText(code, fallback, t));
    } finally {
      setSubmittingActionId(null);
    }
  };

  if (isVaultAutoReusedReceipt(card)) {
    const autoText = formatVaultAutoReuseText(card, t);
    return (
      <div className="sc-vault-auto-receipt" role="status" aria-label={autoText} data-card-code="vault_auto_reused" data-tier="L1">
        <svg className="sc-vault-auto-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
          <path d="m9 12 2 2 4-4" />
        </svg>
        <span className="sc-vault-auto-txt">
          <span className="sc-vault-auto-em">{autoText}</span>
          {taskOrigin ? <span className="sc-vault-auto-origin">{` · ${taskOrigin}`}</span> : null}
        </span>
      </div>
    );
  }

  const renderTerminalIcon = (tone: string) => {
    if (tone === 'confirmed') {
      return (
        <span className="ac-l1-ico confirmed" aria-hidden="true">
          <svg viewBox="0 0 16 16" fill="none">
            <path d="M3.2 8.4 6.5 11.7 12.8 4.6" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </span>
      );
    }
    if (tone === 'failed') {
      return (
        <span className="ac-l1-ico failed" aria-hidden="true">
          <svg viewBox="0 0 16 16" fill="none">
            <path d="M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
          </svg>
        </span>
      );
    }
    if (tone === 'warn') {
      return <span className="ac-dot warn" aria-hidden="true" />;
    }
    return (
      <span className="ac-l1-ico dismissed" aria-hidden="true">
        <svg viewBox="0 0 16 16" fill="none">
          <path d="M3.5 8h9" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
        </svg>
      </span>
    );
  };

  if (card.kind === 'secret_receipt') {
    const statusKey = card.resolvedActionId === 'saved'
      ? 'secretReceiptSaved'
      : card.resolvedActionId === 'declined'
        ? 'secretReceiptDeclined'
        : card.resolvedActionId === 'takeover_requested'
          ? 'secretReceiptTakeover'
          : card.resolvedActionId === 'timed_out'
            ? 'secretReceiptTimedOut'
            : 'secretReceiptCancelled';
    const toneClass = card.resolvedActionId === 'saved' ? 'confirmed' : 'dismissed';
    return (
      <div className="ac-card is-terminal sc-receipt" role="region" aria-label={displayTitle} data-tier="L1">
        <div className="ac-term-hd">
          {renderTerminalIcon(toneClass)}
          <span className="ac-term-text">
            <span className="ac-term-title">{displayTitle}</span>
            {card.badge ? <span className="ac-term-meta">{` · ${card.badge}`}</span> : null}
            <span className={`ac-term-status ${toneClass}`}>{` · ${t(statusKey)}`}</span>
          </span>
        </div>
      </div>
    );
  }

  if (isTerminal) {
    if (vaultSaveTerminal) {
      const detail = (card.resultSummary || card.title || '').trim();
      const extraMeta = [detail && detail !== displayTitle ? detail : '', t(vaultSaveTerminal.key)].filter(Boolean).join(' · ');
      return (
        <div className="ac-card is-terminal ac-vault-terminal" role="region" aria-label={displayTitle} data-card-code={card.code} data-tier="L1">
          <div className="ac-term-hd">
            {renderTerminalIcon(vaultSaveTerminal.tone)}
            <span className="ac-term-text">
              <span className="ac-term-title">{displayTitle}</span>
              {extraMeta ? <span className={`ac-term-status ${vaultSaveTerminal.tone}`}>{` · ${extraMeta}`}</span> : null}
            </span>
          </div>
        </div>
      );
    }
    if (takeoverTerminal) {
      const detail = (card.resultSummary || card.description || '').trim();
      return (
        <div className="ac-card is-terminal ac-takeover-terminal" role="region" aria-label={displayTitle} data-card-code="takeover_progress" data-tier="L1">
          <div className="ac-term-hd">
            {renderTerminalIcon(takeoverTerminal.tone)}
            <span className="ac-term-text">
              <span className="ac-term-title">{displayTitle}</span>
              {eyebrow ? <span className="ac-term-meta">{` · ${eyebrow}`}</span> : null}
              <span className={`ac-term-status ${takeoverTerminal.tone}`}>{` · ${t(takeoverTerminal.key)}`}</span>
            </span>
          </div>
          {detail ? <div className="ac-term-detail">{detail}</div> : null}
        </div>
      );
    }
    if (taskTerminal) {
      const taskOriginLabel = resolveCardTaskAttribution(card);
      const detail = resolveTaskCardTerminalDetail(card, taskTerminal, t);
      const termAriaLabel = taskOriginLabel ? `${displayTitle} · ${taskOriginLabel}` : displayTitle;
      return (
        <div
          className="ac-card is-terminal ac-task-terminal"
          role="region"
          aria-label={termAriaLabel}
          data-card-code={card.code}
          data-resolve-reason={taskTerminal.reason || undefined}
          data-tier="L1"
        >
          <div className="ac-term-hd">
            {renderTerminalIcon(taskTerminal.tone)}
            <span className="ac-term-text">
              <span className="ac-term-title">{displayTitle}</span>
              {taskOriginLabel ? <span className="ac-term-meta">{` · ${taskOriginLabel}`}</span> : null}
              <span className={`ac-term-status ${taskTerminal.tone}`}>{` · ${t(taskTerminal.key)}`}</span>
            </span>
          </div>
          {detail ? <div className="ac-term-detail">{detail}</div> : null}
        </div>
      );
    }
    const settingsDetail = card.status === 'confirmed' && settingsItems.length > 0
      ? formatAppliedSettingsSummary(settingsItems, lang, settings, harnesses, scopeLabel)
      : '';
    const detail = card.status === 'confirmed'
      ? (settingsDetail || card.resultSummary || card.resolvedLabel || '').trim()
      : '';
    return (
      <div className="ac-card is-terminal" role="region" aria-label={displayTitle} data-tier="L1">
        <div className="ac-term-hd">
          {renderTerminalIcon(card.status)}
          <span className="ac-term-text">
            <span className="ac-term-title">{displayTitle}</span>
            <span className={`ac-term-status ${card.status}`}>{` · ${t(statusLabelKey(card.status, isSettingsCard))}`}</span>
          </span>
        </div>
        {detail ? <div className="ac-term-detail">{detail}</div> : null}
      </div>
    );
  }

  return (
    <div
      className={`ac-card${sysCopy.isWarn ? ' is-warn' : ''}${sysCopy.isTakeover ? ' is-takeover' : ''}`}
      role="region"
      aria-label={displayTitle}
      data-card-code={card.code || undefined}
      data-tier="L4"
    >
      {eyebrow ? (
        <div className={`ac-eyebrow${sysCopy.isTakeover ? ' is-takeover' : ''}${sysCopy.isVaultSave ? ' is-vault' : ''}${sysCopy.isWarn || sysCopy.isVaultOverwrite ? ' is-warn' : ''}`}>
          {sysCopy.isTakeover ? (
            <svg className="ac-takeover-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 11V6a2 2 0 0 0-4 0v4" />
              <path d="M14 10V4a2 2 0 0 0-4 0v6" />
              <path d="M10 10.5V6a2 2 0 0 0-4 0v8" />
              <path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.9-5.7-2.8L3.4 14a2 2 0 0 1 3.1-2.5L6 12" />
            </svg>
          ) : sysCopy.isVaultSave ? (
            <svg className="ac-vault-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              <circle cx="12" cy="11" r="2" />
              <path d="M12 13v3" />
            </svg>
          ) : (
            <span className={`ac-eyebrow-dot${sysCopy.isWarn ? ' is-warn' : ''}`} aria-hidden="true" />
          )}
          <span className="ac-eyebrow-txt" title={eyebrow}>{eyebrow}</span>
        </div>
      ) : null}

      <div className="ac-hd">
        <h4 className="ac-title">{displayTitle}</h4>
        {scopeLabel ? <span className="ac-scope-pill">{scopeLabel}</span> : null}
        {card.status === 'failed' ? (
          <span className="ac-status failed">
            <span className="ac-status-dot" aria-hidden="true" />
            {t('cardStatusFailed')}
          </span>
        ) : null}
      </div>

      {sysCopy.isVaultOverwrite ? (
        <div className="ac-warn-banner" role="note">
          <svg className="ac-warn-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z" />
            <line x1="12" y1="9" x2="12" y2="13" />
            <line x1="12" y1="17" x2="12.01" y2="17" />
          </svg>
          <span>{t('cardVaultOverwriteWarning')}</span>
        </div>
      ) : null}

      {displayDesc ? <p className="ac-desc">{displayDesc}</p> : null}

      {fields.length > 0 ? (
        <dl className="ac-fields">
          {fields.map((field, idx) => {
            const val = resolveSystemFieldValue(card.code, field.label, field.value, t);
            const isTaskField = field.label.trim().toLowerCase() === 'task';
            return (
              <div key={`${field.label}-${idx}`} className="ac-field-row">
                <dt className="ac-field-lbl">{resolveSystemFieldLabel(card.code, field.label, t)}</dt>
                <dd
                  className={`ac-field-val${field.mono ? ' mono' : ''}${isTaskField ? ' is-clamp' : ''}`}
                  title={isTaskField ? val : undefined}
                >
                  {val}
                </dd>
              </div>
            );
          })}
        </dl>
      ) : null}

      {settingsItems.length > 0 ? (
        <ActionCardSettings
          items={settingsItems}
          values={draftValues}
          disabled={busy}
          lang={lang}
          settings={settings}
          harnesses={harnesses}
          models={models}
          modelNames={modelNames}
          onLoadModels={onLoadModels}
          onChange={(slot, nextVal) => {
            setDraftValues((prev) => ({ ...prev, [slot]: nextVal }));
            if (localError) setLocalError('');
          }}
        />
      ) : null}

      {hasItems ? (
        <div className="ac-items" role="list" aria-label={displayTitle}>
          {items.map((item) => {
            const resolved = isCardItemResolved(item);
            const itemActs = item.actions || [];
            const itemErr = itemErrors[item.id] || (item.status === 'failed' ? item.errorText || '' : '');
            const statusText = resolved ? resolveCardItemStatusLabel(item, t) : '';
            const isItemBusy = submittingItemKey !== null && submittingItemKey.startsWith(`${item.id}::`);
            return (
              <div
                key={item.id}
                role="listitem"
                className={`ac-item${resolved ? ' is-resolved' : ''}`}
                data-item-status={item.status || 'pending'}
              >
                <div className="ac-item-top">
                  <div className="ac-item-hd">
                    <span className="ac-item-title">{item.title}</span>
                    {item.badge ? <span className="ac-item-badge">{item.badge}</span> : null}
                  </div>
                  {resolved ? (
                    <span className="ac-item-status">{statusText}</span>
                  ) : null}
                </div>
                {item.description ? <p className="ac-item-desc">{item.description}</p> : null}
                {itemErr ? (
                  <div className="ac-item-err" role="alert">
                    {`${t('cardFailedPrefix')}${itemErr}`}
                  </div>
                ) : null}
                {!resolved && itemActs.length > 0 ? (
                  <div className="ac-item-acts">
                    {itemActs.map((act) => {
                      const thisBusy = submittingItemKey === `${item.id}::${act.id}`;
                      const btnKindCls = act.style === 'danger' ? 'ac-item-btn-danger' : 'ac-item-btn-ghost';
                      return (
                        <button
                          key={act.id}
                          type="button"
                          disabled={submittingItemKey !== null || !onRespond}
                          aria-busy={isItemBusy || undefined}
                          className={`btn ac-item-btn ${btnKindCls}`}
                          onClick={() => void handleItemAction(item, act)}
                        >
                          {thisBusy ? t('cardSubmitting') : resolveCardActionLabel(act, t)}
                        </button>
                      );
                    })}
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}

      {options.length > 0 ? (
        <div className="ac-opts" role="radiogroup" aria-label={card.title}>
          {options.map((opt) => {
            const checked = selectedOpt === opt.id;
            return (
              <button
                key={opt.id}
                type="button"
                role="radio"
                aria-checked={checked}
                disabled={busy}
                className={`ac-opt${checked ? ' on' : ''}`}
                onClick={() => {
                  setSelectedOpt(opt.id);
                  if (localError) setLocalError('');
                }}
              >
                <span className="ac-opt-radio" aria-hidden="true">
                  <span className="ac-opt-dot" />
                </span>
                <span className="ac-opt-main">
                  <span className="ac-opt-top">
                    <span className="ac-opt-lbl">{opt.label}</span>
                    {opt.badge ? <span className="ac-opt-badge">{opt.badge}</span> : null}
                  </span>
                  {opt.description ? <span className="ac-opt-desc">{opt.description}</span> : null}
                </span>
              </button>
            );
          })}
        </div>
      ) : null}

      {effectiveError ? (
        <div className="ac-err" role="alert">
          <div className="ac-err-main">{`${t('cardFailedPrefix')}${effectiveError}`}</div>
          <div className="ac-err-hint">{t('cardRetryHint')}</div>
        </div>
      ) : null}

      {actions.length > 0 ? (
        <div className="ac-acts">
          {actions.map((act) => {
            const isThisBusy = submittingActionId === act.id;
            const isClientOpenDesktop = act.kind === 'takeover_open_desktop';
            const disabled = isClientOpenDesktop ? !onOpenDesktopTarget : (busy || !onRespond);
            return (
              <button
                key={act.id}
                type="button"
                disabled={disabled}
                className={actionBtnClass(act)}
                onClick={() => void handleAction(act)}
              >
                {isThisBusy ? t('cardSubmitting') : resolveCardActionLabel(act, t)}
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
};

export const ActionCard = React.memo(ActionCardInner);
