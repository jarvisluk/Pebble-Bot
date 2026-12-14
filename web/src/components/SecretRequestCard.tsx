import React, { useEffect, useRef, useState } from 'react';
import type {
  BotStatus,
  PendingSecretRequest,
  ResolvedLang,
  SecretFieldSpec,
  SecretRespondPayload,
} from '../types';
import { translate } from '../lib/i18n';
import { BotAvatar } from './BotAvatar';

interface SecretRequestCardProps {
  request: PendingSecretRequest;
  bots?: BotStatus[];
  lang: ResolvedLang;
  showTaskOrigin?: boolean;
  onInspectTask?: (taskId: string) => void;
  onRespond: (id: string, payload: SecretRespondPayload) => Promise<void>;
}

function isLoginAutofillPreset(preset?: string): boolean {
  return preset === 'website_login' || preset === 'otp';
}

function fieldAutoComplete(field: SecretFieldSpec, allowAutofill: boolean): string {
  if (!allowAutofill) return 'off';
  switch (field.kind) {
    case 'username':
    case 'email':
      return 'username';
    case 'password':
      return 'current-password';
    case 'otp':
      return 'one-time-code';
    default:
      return 'off';
  }
}

export const SecretRequestCard: React.FC<SecretRequestCardProps> = ({
  request,
  bots = [],
  lang,
  showTaskOrigin = false,
  onInspectTask,
  onRespond,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const fields = request.fields || [];
  const isMultiField = fields.length > 0;
  const allowAutofill = isLoginAutofillPreset(request.preset);

  const [singleValue, setSingleValue] = useState('');
  const [fieldValues, setFieldValues] = useState<Record<string, string>>({});
  const [revealed, setRevealed] = useState<Record<string, boolean>>({});
  const [submitting, setSubmitting] = useState(false);
  const [copiedHost, setCopiedHost] = useState(false);
  const [saveToVault, setSaveToVault] = useState(request.defaultSaveToVault !== false);
  const [localError, setLocalError] = useState('');
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    setSingleValue('');
    setFieldValues({});
    setRevealed({});
    setSubmitting(false);
    setCopiedHost(false);
    setSaveToVault(request.defaultSaveToVault !== false);
    setLocalError('');
  }, [request.id, request.defaultSaveToVault]);

  const canSubmit = isMultiField
    ? fields.every((f) => !f.required || (fieldValues[f.name] || '').trim().length > 0)
    : singleValue.trim().length > 0;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (submitting || !canSubmit) return;
    setLocalError('');
    setSubmitting(true);
    const prevSingle = singleValue;
    const prevFields = { ...fieldValues };
    setSingleValue('');
    setFieldValues({});
    try {
      if (isMultiField) {
        await onRespond(request.id, { action: 'submit', values: prevFields, saveToVault });
      } else {
        await onRespond(request.id, { action: 'submit', value: prevSingle, saveToVault });
      }
    } catch (err) {
      setSingleValue(prevSingle);
      setFieldValues(prevFields);
      setLocalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleSimpleAction = async (action: 'decline' | 'takeover') => {
    if (submitting) return;
    setLocalError('');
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
    } catch {}
  };

  const taskLabel = request.taskAlias
    ? `@${request.taskAlias.replace(/^@/, '')}`
    : request.taskTitle || request.taskId || '';

  const nodeLabel =
    request.nodeName || (request.nodeId && request.nodeId !== 'local' ? request.nodeId : '');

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

  return (
    <form
      className="sc-card fresh"
      role="region"
      aria-label={request.label}
      onSubmit={(e) => void handleSubmit(e)}
    >
      {showTaskOrigin && request.taskId ? (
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
            <button
              type="button"
              className="sc-origin-link"
              onClick={() => onInspectTask(request.taskId!)}
            >
              {t('secretViewTask')}
              <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
                <path d="M5 11L11 5M6 5h5v5" strokeLinecap="round" strokeLinejoin="round" />
              </svg>
            </button>
          ) : null}
        </div>
      ) : null}

      <div className="sc-hd">
        <div className="sc-hd-left">
          <svg
            className="sc-icon"
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.6"
            aria-hidden="true"
          >
            <rect x="3" y="7" width="10" height="7" rx="2" />
            <path d="M5.5 7V5a2.5 2.5 0 015 0v2" strokeLinecap="round" />
          </svg>
          <span className="sc-title">{request.label}</span>
        </div>
        {nodeLabel ? <span className="sc-node-pill">{nodeLabel}</span> : null}
      </div>

      {request.reason || request.url ? (
        <div className="sc-sub">
          {request.reason ? <span className="sc-desc">{request.reason}</span> : null}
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
              <span className="sc-provider-badge">
                {m.provider === 'vault' ? t('vaultProviderBadge') : '1Password'}
              </span>
              <span className="sc-provider-name">{m.title}</span>
              {m.username ? <span className="sc-provider-user">{m.username}</span> : null}
            </button>
          ))}
        </div>
      ) : null}

      <div className="sc-fields">
        {isMultiField ? (
          fields.map((f) => {
            const isMasked = f.secret && !revealed[f.name];
            const inputId = `sc-${request.id}-${f.name}`;
            const inputType = isMasked
              ? 'password'
              : f.kind === 'email'
                ? 'email'
                : 'text';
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
                    autoComplete={fieldAutoComplete(f, allowAutofill)}
                    className={`sc-input${f.secret ? ' has-eye' : ''}${f.kind === 'token' || f.kind === 'otp' ? ' mono' : ''}`}
                    placeholder={f.placeholder || ''}
                    disabled={submitting}
                    value={fieldValues[f.name] || ''}
                    onChange={(e) => {
                      const val = e.target.value;
                      setFieldValues((prev) => ({ ...prev, [f.name]: val }));
                      if (localError) setLocalError('');
                    }}
                    {...noAutofillProps}
                  />
                  {f.secret ? (
                    <button
                      type="button"
                      className="sc-eye"
                      aria-label={revealed[f.name] ? t('secretHide') : t('secretShow')}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() =>
                        setRevealed((prev) => ({ ...prev, [f.name]: !prev[f.name] }))
                      }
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
                  request.preset === 'otp'
                    ? 'one-time-code'
                    : allowAutofill
                      ? 'current-password'
                      : 'off'
                }
                className="sc-input has-eye mono"
                aria-label={request.label}
                placeholder={request.placeholder || t('secretPlaceholder')}
                disabled={submitting}
                value={singleValue}
                onChange={(e) => {
                  setSingleValue(e.target.value);
                  if (localError) setLocalError('');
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

      {request.preset !== 'otp' && request.defaultSaveToVault !== false ? (
        <label className="sc-save-vault">
          <input
            type="checkbox"
            checked={saveToVault}
            disabled={submitting}
            onChange={(e) => setSaveToVault(e.target.checked)}
          />
          <span>{t('vaultSaveToVault')}</span>
        </label>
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
        <button
          type="submit"
          className="sc-btn-primary"
          disabled={submitting || !canSubmit}
        >
          {submitting ? t('secretSubmitting') : t('secretSubmit')}
        </button>
      </div>
    </form>
  );
};
