import React, { useEffect, useState } from 'react';
import type { ChatCard, ChatCardAction, ResolvedLang } from '../types';
import { respondPaymentRequest } from '../lib/api';
import { translate } from '../lib/i18n';
import { computeBufferedAmountMinor, formatAmountMinor, formatRemainingTTL } from '../lib/vaultPayment';

interface PaymentGrantCardProps {
  card: ChatCard;
  action: ChatCardAction;
  dismissAction?: ChatCardAction;
  lang: ResolvedLang;
}

export const PaymentGrantCard: React.FC<PaymentGrantCardProps> = ({ card, action, dismissAction, lang }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const payload = (action.payload || {}) as Record<string, unknown>;
  const isGrantEnvelope = action.kind === 'approve_payment_grant';

  const cardBrand = typeof payload.cardBrand === 'string' ? payload.cardBrand.toUpperCase() : '';
  const cardLast4 = typeof payload.cardLast4 === 'string' ? payload.cardLast4 : '';
  const cardItemId = typeof payload.cardItemId === 'string' ? payload.cardItemId : '';
  const baseAmountMinor = typeof payload.maxAmountMinor === 'number' ? payload.maxAmountMinor : 0;
  const currency = typeof payload.currency === 'string' ? payload.currency.toUpperCase() : 'USD';
  const allowlist = Array.isArray(payload.merchantAllowlist)
    ? payload.merchantAllowlist.filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
    : [];
  const maxUses = typeof payload.maxUses === 'number' && payload.maxUses > 0 ? payload.maxUses : 1;
  const expiresAt = typeof payload.expiresAt === 'string' ? payload.expiresAt : '';
  const billingLabel = typeof payload.billingAddressLabel === 'string' && payload.billingAddressLabel.trim()
    ? payload.billingAddressLabel.trim()
    : (typeof payload.billingAddressId === 'string' ? payload.billingAddressId : '');

  const [bufferPct, setBufferPct] = useState<0 | 10 | 20>(0);
  const [submitting, setSubmitting] = useState<'approve' | 'decline' | null>(null);
  const [error, setError] = useState('');
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    if (!expiresAt) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [expiresAt]);

  const effectiveAmountMinor = isGrantEnvelope ? computeBufferedAmountMinor(baseAmountMinor, bufferPct) : baseAmountMinor;
  const ttlRaw = expiresAt ? formatRemainingTTL(expiresAt, nowMs) : '';
  const ttlLabel = ttlRaw === 'expired' ? t('vaultGrantExpired') : ttlRaw;
  const isAnyMerchant = allowlist.length === 0 || allowlist.some((h) => h.trim() === '*');

  const handleRespond = async (kind: 'approve' | 'decline') => {
    if (submitting) return;
    setError('');
    setSubmitting(kind);
    try {
      const targetActionId = kind === 'approve' ? action.id : (dismissAction?.id || 'dismiss');
      const values = kind === 'approve' && isGrantEnvelope ? { maxAmountMinor: effectiveAmountMinor } : undefined;
      await respondPaymentRequest(card.id, targetActionId, values);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSubmitting(null);
    }
  };

  return (
    <div className="ac-card" role="region" aria-label={card.title}>
      <div className="ac-hd">
        <h4 className="ac-title">{card.title}</h4>
      </div>
      <dl className="ac-fields">
        <div className="ac-field-row">
          <dt className="ac-field-lbl">{t('vaultGrantCardLabel')}</dt>
          <dd className="ac-field-val mono">
            {cardBrand || cardLast4 ? `${cardBrand} ••••${cardLast4}`.trim() : cardItemId}
          </dd>
        </div>
        <div className="ac-field-row">
          <dt className="ac-field-lbl">{t('vaultGrantCapLabel')}</dt>
          <dd className="ac-field-val mono">{formatAmountMinor(effectiveAmountMinor, currency)}</dd>
        </div>
        <div className="ac-field-row">
          <dt className="ac-field-lbl">{t('vaultGrantMerchantsLabel')}</dt>
          <dd className="ac-field-val">
            {isAnyMerchant ? (
              <span style={{ color: '#d97706', fontWeight: 600 }}>⚠ {t('vaultGrantAnyMerchantWarning')}</span>
            ) : (
              allowlist.join(', ')
            )}
          </dd>
        </div>
        <div className="ac-field-row">
          <dt className="ac-field-lbl">{t('vaultGrantMaxUsesLabel')}</dt>
          <dd className="ac-field-val mono">{maxUses}</dd>
        </div>
        {ttlLabel ? (
          <div className="ac-field-row">
            <dt className="ac-field-lbl">{t('vaultGrantTtlLabel')}</dt>
            <dd className="ac-field-val mono">{ttlLabel}</dd>
          </div>
        ) : null}
        {billingLabel ? (
          <div className="ac-field-row">
            <dt className="ac-field-lbl">{t('vaultGrantBillingLabel')}</dt>
            <dd className="ac-field-val">{billingLabel}</dd>
          </div>
        ) : null}
      </dl>

      {isGrantEnvelope && baseAmountMinor > 0 ? (
        <div className="ac-opts" style={{ display: 'flex', gap: 6, flexDirection: 'row', marginTop: 4 }}>
          {([0, 10, 20] as const).map((pct) => {
            const label = pct === 0 ? t('vaultGrantBufferExact') : pct === 10 ? t('vaultGrantBuffer10') : t('vaultGrantBuffer20');
            return (
              <button
                key={pct}
                type="button"
                className={`btn ac-btn ${bufferPct === pct ? 'ac-btn-primary' : 'ac-btn-ghost'}`}
                disabled={submitting !== null}
                onClick={() => setBufferPct(pct)}
              >
                {label}
              </button>
            );
          })}
        </div>
      ) : null}

      {error ? (
        <div className="ac-err" role="alert">
          <div className="ac-err-main">{`${t('cardFailedPrefix')}${error}`}</div>
        </div>
      ) : null}

      <div className="ac-acts">
        <button
          type="button"
          className="btn ac-btn ac-btn-ghost"
          disabled={submitting !== null}
          onClick={() => void handleRespond('decline')}
        >
          {t('vaultGrantDecline')}
        </button>
        <button
          type="button"
          className="btn go ac-btn ac-btn-primary"
          disabled={submitting !== null || ttlRaw === 'expired'}
          onClick={() => void handleRespond('approve')}
        >
          {submitting === 'approve' ? t('cardSubmitting') : t('vaultGrantApprove')}
        </button>
      </div>
    </div>
  );
};
