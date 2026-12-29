import '../styles/features/cards.css';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  PendingSecretRequest,
  ResolvedLang,
  SecretRespondPayload,
  VaultApprovalCandidate,
  VaultConflictAction,
  VaultDuplicateDetectedPayload,
} from '../types';
import { translate } from '../lib/i18n';
import { useI18nNamespaces } from '../hooks/useI18nNamespace';
import {
  canSubmitSecretRequest,
  initialSecretFieldValues,
  isSecretFieldMasked,
  mergeSecretFieldPrefills,
  secretFieldAutoComplete,
} from '../lib/secretField';
import { formatVaultFieldLabel, formatVaultMatchReason, parseVaultDuplicateError } from '../lib/vaultDedup';
import { BotAvatar } from './BotAvatar';

interface SecretRequestCardProps {
  request: PendingSecretRequest;
  bots?: BotStatus[];
  lang: ResolvedLang;
  showTaskOrigin?: boolean;
  onInspectTask?: (taskId: string) => void;
  onRespond: (id: string, payload: SecretRespondPayload) => Promise<void>;
}

const VAULT_NS = ['vault'] as const;

function isLoginAutofillPreset(preset?: string): boolean {
  return preset === 'website_login' || preset === 'otp';
}

export const SecretRequestCard: React.FC<SecretRequestCardProps> = ({
  request,
  bots = [],
  lang,
  showTaskOrigin = false,
  onInspectTask,
  onRespond,
}) => {
  useI18nNamespaces(VAULT_NS, lang);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const vaultCandidates = useMemo<VaultApprovalCandidate[]>(() => {
    if (request.vaultCandidates && request.vaultCandidates.length > 0) {
      return request.vaultCandidates;
    }
    const matches = (request.providerMatches || []).filter((m) => m.provider === 'vault');
    return matches.map((m) => ({
      itemId: m.itemId,
      title: m.title,
      username: m.username,
      host: request.host,
      url: request.url,
    }));
  }, [request.vaultCandidates, request.providerMatches, request.host, request.url]);
  const isVaultApproveRequest = request.mode === 'vault_approve' && vaultCandidates.length > 0;
  const fields = request.fields || [];
  const isMultiField = fields.length > 0;
  const allowAutofill = isLoginAutofillPreset(request.preset);
  const resolvedVaultSave =
    request.vaultSave || (request.preset === 'otp' || request.defaultSaveToVault === false ? 'off' : 'default_on');
  const showSaveToVaultToggle = resolvedVaultSave !== 'off';
  const defaultSaveChecked = resolvedVaultSave === 'default_on';
  const [singleValue, setSingleValue] = useState('');
  const [fieldValues, setFieldValues] = useState<Record<string, string>>(() => initialSecretFieldValues(request));
  const [revealed, setRevealed] = useState<Record<string, boolean>>({});
  const [submitting, setSubmitting] = useState(false);
  const [copiedHost, setCopiedHost] = useState(false);
  const [saveToVault, setSaveToVault] = useState(defaultSaveChecked);
  const [localError, setLocalError] = useState('');
  const [dupConflict, setDupConflict] = useState<VaultDuplicateDetectedPayload | null>(null);
  const [manualMode, setManualMode] = useState(false);
  const [selectedCandidateId, setSelectedCandidateId] = useState(() => vaultCandidates[0]?.itemId || '');
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const dirtyFieldsRef = useRef<Set<string>>(new Set());
  const lastRequestIdRef = useRef(request.id);
  useEffect(() => {
    if (lastRequestIdRef.current !== request.id) {
      lastRequestIdRef.current = request.id;
      dirtyFieldsRef.current.clear();
      setSingleValue('');
      setFieldValues(initialSecretFieldValues(request));
      setRevealed({});
      setSubmitting(false);
      setCopiedHost(false);
      setSaveToVault(defaultSaveChecked);
      setLocalError('');
      setDupConflict(null);
      setManualMode(false);
      setSelectedCandidateId(vaultCandidates[0]?.itemId || '');
      return;
    }
    const nextPrefills = initialSecretFieldValues(request);
    setFieldValues((prev) => mergeSecretFieldPrefills(prev, nextPrefills, dirtyFieldsRef.current));
  }, [request.id, request.fields, request.providerMatches, defaultSaveChecked, vaultCandidates]);

  useEffect(() => {
    if (vaultCandidates.length > 0 && !vaultCandidates.some((c) => c.itemId === selectedCandidateId)) {
      setSelectedCandidateId(vaultCandidates[0].itemId);
    }
  }, [vaultCandidates, selectedCandidateId]);

  useEffect(() => {
    setSaveToVault(defaultSaveChecked);
  }, [request.id, defaultSaveChecked]);

  const selectedCandidate = vaultCandidates.find((c) => c.itemId === selectedCandidateId) || vaultCandidates[0] || null;
  const canSubmit = canSubmitSecretRequest(request, singleValue, fieldValues);

  const submitPayload = async (
    vaultConflictAction?: VaultConflictAction,
    vaultConflictTargetId?: string
  ) => {
    if (submitting || !canSubmit) return;
    setLocalError('');
    setSubmitting(true);
    const prevSingle = singleValue;
    const prevFields = { ...fieldValues };
    const saveOpt = showSaveToVaultToggle ? saveToVault : false;
    setSingleValue('');
    setFieldValues({});
    try {
      const payload: SecretRespondPayload = isMultiField
        ? { action: 'submit', values: prevFields, saveToVault: saveOpt }
        : { action: 'submit', value: prevSingle, saveToVault: saveOpt };
      if (vaultConflictAction) {
        payload.vaultConflictAction = vaultConflictAction;
      }
      if (vaultConflictTargetId) {
        payload.vaultConflictTargetId = vaultConflictTargetId;
      }
      await onRespond(request.id, payload);
      setDupConflict(null);
    } catch (err) {
      setSingleValue(prevSingle);
      setFieldValues(prevFields);
      const dup = parseVaultDuplicateError(err);
      if (dup) {
        setDupConflict(dup);
        setLocalError('');
      } else {
        setDupConflict(null);
        setLocalError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    await submitPayload();
  };

  const handleSimpleAction = async (action: 'decline' | 'takeover') => {
    if (submitting) return;
    setLocalError('');
    setDupConflict(null);
    setSubmitting(true);
    try {
      await onRespond(request.id, { action });
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleProviderFill = async (provider: string, itemId: string) => {
    if (submitting) return;
    setLocalError('');
    setDupConflict(null);
    setSubmitting(true);
    try {
      await onRespond(request.id, { action: 'provider', provider, itemId });
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleCopyHost = async () => {
    const host = request.host || request.url;
    if (!host) return;
    try {
      await navigator.clipboard.writeText(host);
      setCopiedHost(true);
      window.setTimeout(() => setCopiedHost(false), 1600);
    } catch {}
  };

  const handleImportFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      setSingleValue(text);
      setLocalError('');
      setDupConflict(null);
    } catch {}
  };

  const taskLabel = request.taskAlias
    ? `@${request.taskAlias.replace(/^@/, '')}`
    : request.taskTitle || request.taskId || '';
  const nodeLabel = request.nodeName || (request.nodeId && request.nodeId !== 'local' ? request.nodeId : '');
  const noAutofillProps = allowAutofill
    ? {}
    : {
        autoCorrect: 'off' as const,
        autoCapitalize: 'off' as const,
        spellCheck: false,
        'data-1p-ignore': 'true',
        'data-lpignore': 'true',
        'data-bwignore': 'true',
      };

  const topDupCandidate = dupConflict?.candidates?.[0] || null;
  const taskOriginEl = showTaskOrigin && request.taskId ? (
    <div className="sc-origin">
      <div className="sc-origin-left">
        <BotAvatar
          id={request.taskId}
          bots={bots}
          busy={false}
          subBot
          parentBotId={request.botId}
          className="sc-origin-av"
        />
        <span className="sc-origin-name">{taskLabel}</span>
      </div>
      {onInspectTask ? (
        <button type="button" className="sc-origin-link" onClick={() => onInspectTask(request.taskId!)}>
          {t('secretViewTask')}
          <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
            <path d="M5 11L11 5M6 5h5v5" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </button>
      ) : null}
    </div>
  ) : null;

  if (isVaultApproveRequest && !manualMode && selectedCandidate) {
    const isMultiCandidate = vaultCandidates.length > 1;
    const singleSite = (selectedCandidate.host || selectedCandidate.url || selectedCandidate.title || request.host || request.url || '').trim();
    const singleAccount = (selectedCandidate.username || '').trim();
    return (
      <form
        className="sc-card sc-vault-approve fresh"
        role="region"
        aria-label={request.label}
        onSubmit={(e) => {
          e.preventDefault();
          void handleProviderFill('vault', selectedCandidate.itemId);
        }}
      >
        {taskOriginEl}
        <div className="sc-hd">
          <div className="sc-hd-left">
            <svg className="sc-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
              <rect x="3" y="7" width="10" height="7" rx="2" />
              <path d="M5.5 7V5a2.5 2.5 0 015 0v2" strokeLinecap="round" />
            </svg>
            <span className="sc-title">{request.label}</span>
            <span className="sc-provider-badge">{t('vaultProviderBadge')}</span>
          </div>
          {nodeLabel ? <span className="sc-node-pill">{nodeLabel}</span> : null}
        </div>
        {request.reason ? <div className="sc-desc">{request.reason}</div> : null}
        <div className="sc-vault-hint">{t('vaultApproveReadHint')}</div>
        <div className="sc-vault-box">
          {isMultiCandidate ? (
            <div className="sc-vault-radios" role="radiogroup" aria-label={t('vaultProviderBadge')}>
              {vaultCandidates.map((cand) => {
                const siteText = (cand.host || cand.url || cand.title || '').trim();
                const acctText = (cand.username || '').trim();
                const checked = cand.itemId === selectedCandidate.itemId;
                return (
                  <label key={cand.itemId} className={`sc-vault-radio${checked ? ' on' : ''}`}>
                    <input
                      type="radio"
                      name={`sc-vault-${request.id}`}
                      checked={checked}
                      disabled={submitting}
                      onChange={() => {
                        setSelectedCandidateId(cand.itemId);
                        if (localError) setLocalError('');
                      }}
                    />
                    <span className="sc-vault-radio-body">
                      <span className="sc-vault-radio-top">
                        <span className="sc-vault-radio-site">{siteText || cand.title}</span>
                        {cand.hasOtp ? <span className="sc-vault-otp">OTP</span> : null}
                      </span>
                      {acctText ? <span className="sc-vault-radio-acct">{acctText}</span> : null}
                    </span>
                  </label>
                );
              })}
            </div>
          ) : (
            <dl className="sc-vault-kv">
              {singleSite ? (
                <div className="sc-vault-kv-row">
                  <dt>{t('vaultSiteLabel')}</dt>
                  <dd>
                    <span>{singleSite}</span>
                    {selectedCandidate.hasOtp ? <span className="sc-vault-otp">OTP</span> : null}
                  </dd>
                </div>
              ) : null}
              {singleAccount ? (
                <div className="sc-vault-kv-row">
                  <dt>{t('vaultAccountLabel')}</dt>
                  <dd className="mono">{singleAccount}</dd>
                </div>
              ) : null}
              {!singleSite && selectedCandidate.hasOtp ? (
                <div className="sc-vault-kv-row">
                  <dt>{t('vaultProviderBadge')}</dt>
                  <dd><span className="sc-vault-otp">OTP</span></dd>
                </div>
              ) : null}
            </dl>
          )}
        </div>
        {localError ? <div className="sc-err">{localError}</div> : null}
        <div className="sc-acts">
          <div className="sc-acts-left">
            <button type="button" className="sc-btn-text" disabled={submitting} onClick={() => void handleSimpleAction('decline')}>
              {t('secretDecline')}
            </button>
            <button type="button" className="sc-btn-text" disabled={submitting} onClick={() => { setLocalError(''); setManualMode(true); }}>
              {t('vaultEnterManually')}
            </button>
            {request.canTakeover ? (
              <button type="button" className="sc-btn-text" disabled={submitting} onClick={() => void handleSimpleAction('takeover')}>
                {t('secretUseRemoteDesktop')}
              </button>
            ) : null}
          </div>
          <button type="submit" className="sc-btn-primary" disabled={submitting}>
            {submitting ? t('vaultApproving') : t('vaultApproveRead')}
          </button>
        </div>
      </form>
    );
  }

  return (
    <form className="sc-card fresh" role="region" aria-label={request.label} onSubmit={(e) => void handleSubmit(e)}>
      {taskOriginEl}

      <div className="sc-hd">
        <div className="sc-hd-left">
          <svg className="sc-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
            <rect x="3" y="7" width="10" height="7" rx="2" />
            <path d="M5.5 7V5a2.5 2.5 0 015 0v2" strokeLinecap="round" />
          </svg>
          <span className="sc-title">{request.label}</span>
        </div>
        {nodeLabel ? <span className="sc-node-pill">{nodeLabel}</span> : null}
      </div>

      {isVaultApproveRequest && manualMode ? (
        <div className="sc-vault-back-row">
          <button
            type="button"
            className="sc-btn-text sc-vault-back-btn"
            disabled={submitting}
            onClick={() => {
              setLocalError('');
              setDupConflict(null);
              setManualMode(false);
            }}
          >
            {t('vaultBackToSaved')}
          </button>
        </div>
      ) : null}

      {request.reason || request.url ? (
        <div className="sc-sub">
          {request.reason ? <span className="sc-desc">{request.reason}</span> : null}{' '}
          {request.url ? (
            <div className="sc-url-group">
              <a
                className="sc-url-chip"
                href={request.url}
                target="_blank"
                rel="noopener noreferrer"
                title={request.url}
              >
                <span>{request.host || request.url}</span>
                <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
                  <path d="M5 11L11 5M6 5h5v5" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
              </a>
              <button
                type="button"
                className="sc-url-copy"
                aria-label={t('secretCopyHost')}
                title={t('secretCopyHost')}
                onClick={() => void handleCopyHost()}
              >
                {copiedHost ? t('secretCopied') : t('copy')}
              </button>
            </div>
          ) : null}
        </div>
      ) : null}

      {request.providerMatches && request.providerMatches.length > 0 ? (
        <div className="sc-providers">
          {request.providerMatches.map((m) => (
            <button
              key={`${m.provider}-${m.itemId}`}
              type="button"
              className="sc-provider-btn"
              disabled={submitting}
              onClick={() => void handleProviderFill(m.provider, m.itemId)}
            >
              <span className="sc-provider-badge">{m.provider === 'vault' ? t('vaultProviderBadge') : '1Password'}</span>
              <span className="sc-provider-name">{m.title}</span>
              {m.username ? <span className="sc-provider-user">{m.username}</span> : null}
            </button>
          ))}
        </div>
      ) : null}

      <div className="sc-fields">
        {isMultiField ? (
          fields.map((f) => {
            const fieldMasked = isSecretFieldMasked(f);
            const isMasked = fieldMasked && !revealed[f.name];
            const inputId = `sc-${request.id}-${f.name}`;
            const inputType = isMasked ? 'password' : f.kind === 'email' ? 'email' : 'text';
            return (
              <div key={f.name} className="sc-field">
                <div className="sc-lbl-row">
                  <label className="sc-lbl" htmlFor={inputId}>
                    {f.label}
                  </label>
                </div>
                <div className="sc-in-wrap">
                  <input
                    id={inputId}
                    type={inputType}
                    inputMode={f.kind === 'otp' ? 'numeric' : undefined}
                    autoComplete={secretFieldAutoComplete(f, allowAutofill)}
                    className={`sc-input${fieldMasked ? ' has-eye' : ''}${f.kind === 'token' || f.kind === 'otp' ? ' mono' : ''}`}
                    placeholder={f.placeholder || ''}
                    disabled={submitting}
                    value={fieldValues[f.name] || ''}
                    onChange={(e) => {
                      const val = e.target.value;
                      dirtyFieldsRef.current.add(f.name);
                      setFieldValues((prev) => ({ ...prev, [f.name]: val }));
                      if (localError) setLocalError('');
                      if (dupConflict) setDupConflict(null);
                    }}
                    {...noAutofillProps}
                  />
                  {fieldMasked ? (
                    <button
                      type="button"
                      className="sc-eye"
                      aria-label={revealed[f.name] ? t('secretHide') : t('secretShow')}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => setRevealed((prev) => ({ ...prev, [f.name]: !prev[f.name] }))}
                    >
                      {revealed[f.name] ? (
                        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
                          <path d="M2 8s2.2-4 6-4 6 4 6 4-2.2 4-6 4-6-4-6-4z" />
                          <path d="M3 13L13 3" strokeLinecap="round" />
                        </svg>
                      ) : (
                        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
                          <path d="M2 8s2.2-4 6-4 6 4 6 4-2.2 4-6 4-6-4-6-4z" />
                          <circle cx="8" cy="8" r="1.8" />
                        </svg>
                      )}
                    </button>
                  ) : null}
                </div>
              </div>
            );
          })
        ) : request.multiline ? (
          <div className="sc-field">
            <div className="sc-lbl-row">
              <label className="sc-lbl" htmlFor={`sc-${request.id}-single`}>
                {t('secretValueLabel')}
              </label>
              <button
                type="button"
                className="sc-import-btn"
                disabled={submitting}
                onClick={() => fileInputRef.current?.click()}
              >
                {t('secretImportFile')}
              </button>
              <input
                ref={fileInputRef}
                type="file"
                className="sc-file-hidden"
                aria-label={t('secretImportFile')}
                onChange={(e) => void handleImportFile(e)}
              />
            </div>
            <textarea
              id={`sc-${request.id}-single`}
              className="sc-textarea"
              placeholder={request.placeholder || t('secretPlaceholder')}
              disabled={submitting}
              value={singleValue}
              onChange={(e) => {
                setSingleValue(e.target.value);
                if (localError) setLocalError('');
                if (dupConflict) setDupConflict(null);
              }}
              {...noAutofillProps}
            />
          </div>
        ) : (
          <div className="sc-field">
            <div className="sc-in-wrap">
              <input
                id={`sc-${request.id}-single`}
                type={revealed.single ? 'text' : 'password'}
                inputMode={request.preset === 'otp' ? 'numeric' : undefined}
                autoComplete={
                  request.preset === 'otp' ? 'one-time-code' : allowAutofill ? 'current-password' : 'off'
                }
                className="sc-input has-eye mono"
                aria-label={request.label}
                placeholder={request.placeholder || t('secretPlaceholder')}
                disabled={submitting}
                value={singleValue}
                onChange={(e) => {
                  setSingleValue(e.target.value);
                  if (localError) setLocalError('');
                  if (dupConflict) setDupConflict(null);
                }}
                {...noAutofillProps}
              />
              <button
                type="button"
                className="sc-eye"
                aria-label={revealed.single ? t('secretHide') : t('secretShow')}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setRevealed((prev) => ({ ...prev, single: !prev.single }))}
              >
                {revealed.single ? (
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
                    <path d="M2 8s2.2-4 6-4 6 4 6 4-2.2 4-6 4-6-4-6-4z" />
                    <path d="M3 13L13 3" strokeLinecap="round" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
                    <path d="M2 8s2.2-4 6-4 6 4 6 4-2.2 4-6 4-6-4-6-4z" />
                    <circle cx="8" cy="8" r="1.8" />
                  </svg>
                )}
              </button>
            </div>
          </div>
        )}
      </div>

      {showSaveToVaultToggle ? (
        <label className="sc-save-vault">
          <input
            type="checkbox"
            checked={saveToVault}
            disabled={submitting}
            onChange={(e) => {
              setSaveToVault(e.target.checked);
              if (dupConflict) setDupConflict(null);
            }}
          />
          <span>{t('vaultSaveToVault')}</span>
        </label>
      ) : null}

      {dupConflict && topDupCandidate ? (
        <div className="sc-dup-box" role="alert">
          <div className="sc-dup-title">{t('vaultPreWriteDupTitle')}</div>
          <div className="sc-dup-desc">
            {t('vaultPreWriteDupDesc', { title: topDupCandidate.existing.title })}
          </div>
          <div className="sc-dup-meta">
            {[
              formatVaultMatchReason(topDupCandidate.matchReason, t),
              topDupCandidate.existing.subtitle || '',
              topDupCandidate.conflictFields && topDupCandidate.conflictFields.length > 0
                ? topDupCandidate.conflictFields.map((f) => formatVaultFieldLabel(f, t)).join(', ')
                : '',
            ]
              .filter(Boolean)
              .join(' · ')}
          </div>
          <div className="sc-dup-acts">
            <button
              type="button"
              className={dupConflict.recommendedAction !== 'merge_enrich' ? 'sc-btn-primary' : 'sc-dup-btn'}
              disabled={submitting}
              onClick={() => void submitPayload('overwrite', topDupCandidate.existing.id)}
            >
              {t('vaultPreWriteActionOverwrite')}
            </button>
            <button
              type="button"
              className={dupConflict.recommendedAction === 'merge_enrich' ? 'sc-btn-primary' : 'sc-dup-btn'}
              disabled={submitting}
              onClick={() => void submitPayload('merge_enrich', topDupCandidate.existing.id)}
            >
              {t('vaultPreWriteActionMergeEnrich')}
            </button>
            <button
              type="button"
              className="sc-dup-btn"
              disabled={submitting}
              onClick={() => void submitPayload('create_new')}
            >
              {t('vaultPreWriteActionCreateNew')}
            </button>
          </div>
        </div>
      ) : null}

      {localError ? <div className="sc-err">{localError}</div> : null}

      <div className="sc-acts">
        <div className="sc-acts-left">
          <button
            type="button"
            className="sc-btn-text"
            disabled={submitting}
            onClick={() => void handleSimpleAction('decline')}
          >
            {t('secretDecline')}
          </button>
          {request.canTakeover ? (
            <button
              type="button"
              className="sc-btn-text"
              disabled={submitting}
              onClick={() => void handleSimpleAction('takeover')}
            >
              {t('secretUseRemoteDesktop')}
            </button>
          ) : null}
        </div>
        <button type="submit" className="sc-btn-primary" disabled={submitting || !canSubmit}>
          {submitting ? t('secretSubmitting') : t('secretSubmit')}
        </button>
      </div>
    </form>
  );
};
