import React, { useCallback, useEffect, useState } from 'react';
import type { PaymentGrant, ResolvedLang, VaultItemSummary, VaultRevealedItem, VaultUpsertInput } from '../../types';
import { createVaultItem, deleteVaultItem, fetchPaymentGrants, revealVaultItem, revokePaymentGrant, updateVaultItem } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { formatAmountMinor, formatRemainingTTL, validateLuhn } from '../../lib/vaultPayment';

const DEFAULT_CLIPBOARD_CLEAR_SEC = 30;

export function VaultPaymentBadge({ item }: { item: VaultItemSummary }): React.ReactElement {
  if (item.kind === 'payment_card') {
    const brand = (item.cardBrand || 'card').toUpperCase();
    const exp = item.cardExpMonth && item.cardExpYear
      ? ` ${String(item.cardExpMonth).padStart(2, '0')}/${String(item.cardExpYear).slice(-2)}`
      : '';
    return <span className="mono">{`${brand} ••••${item.cardLast4 || '----'}${exp}`}</span>;
  }
  if (item.kind === 'bank_account') {
    return <span className="mono">{`${item.bankName || 'Bank'} ••••${item.accountLast4 || '----'}`}</span>;
  }
  return <span>{item.addrCitySummary || item.addrLabel || item.title}</span>;
}

interface VaultPaymentGrantsListProps {
  lang: ResolvedLang;
  refreshSeq: number;
  onToast: (msg: string) => void;
}

export const VaultPaymentGrantsList: React.FC<VaultPaymentGrantsListProps> = ({ lang, refreshSeq, onToast }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [grants, setGrants] = useState<PaymentGrant[]>([]);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [revokingId, setRevokingId] = useState<string | null>(null);

  const reload = useCallback(async () => {
    try {
      const list = await fetchPaymentGrants(true);
      setGrants(list);
    } catch {
      // ignore if host doesn't expose grants yet
    }
  }, []);

  useEffect(() => { void reload(); }, [reload, refreshSeq]);
  useEffect(() => {
    if (grants.length === 0) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [grants.length]);

  if (grants.length === 0) {
    return <div className="muted vlt-pay-empty">{t('vaultGrantsEmpty')}</div>;
  }

  return (
    <div className="vault-grants-list" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {grants.map((g) => {
        const ttl = formatRemainingTTL(g.expiresAt, nowMs);
        const allow = g.merchantAllowlist || [];
        const anyMerch = allow.length === 0 || allow.includes('*');
        return (
          <div key={g.id} className="ac-card vlt-pay-card">
            <div className="vlt-pay-row">
              <span className="mono vlt-pay-strong">{formatAmountMinor(g.maxAmountMinor, g.currency)}</span>
              <span className="muted vlt-pay-meta">
                {g.usedCount}/{g.maxUses} · {g.status} {ttl && g.status === 'active' ? `· ${ttl}` : ''}
              </span>
            </div>
            <div className="vlt-pay-sub">
              {anyMerch ? (
                <span className="vlt-pay-warn">⚠ {t('vaultGrantAnyMerchantWarning')}</span>
              ) : (
                <span className="muted">{allow.join(', ')}</span>
              )}
            </div>
            {g.status === 'active' ? (
              <div style={{ marginTop: 8, display: 'flex', justifyContent: 'flex-end' }}>
                <button
                  type="button"
                  className="btn ac-btn ac-btn-danger"
                  disabled={revokingId === g.id}
                  onClick={async () => {
                    setRevokingId(g.id);
                    try {
                      await revokePaymentGrant(g.id);
                      await reload();
                      onToast(t('vaultGrantStatusRevoked'));
                    } catch (e) {
                      onToast(e instanceof Error ? e.message : String(e));
                    } finally {
                      setRevokingId(null);
                    }
                  }}
                >
                  {t('vaultGrantRevoke')}
                </button>
              </div>
            ) : null}
          </div>
        );
      })}
    </div>
  );
};

interface VaultPaymentQuickPanelProps {
  items: VaultItemSummary[];
  kind: 'payment_card' | 'bank_account' | 'billing_address';
  lang: ResolvedLang;
  clipboardClearSeconds?: number;
  onChanged: () => void;
  onToast: (msg: string) => void;
}

export const VaultPaymentQuickPanel: React.FC<VaultPaymentQuickPanelProps> = ({
  items,
  kind,
  lang,
  clipboardClearSeconds = DEFAULT_CLIPBOARD_CLEAR_SEC,
  onChanged,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [revealed, setRevealed] = useState<Record<string, VaultRevealedItem>>({});
  const [editing, setEditing] = useState<VaultItemSummary | null>(null);
  const [showForm, setShowForm] = useState(false);

  const [title, setTitle] = useState('');
  const [pan, setPan] = useState('');
  const [cardholder, setCardholder] = useState('');
  const [expMonth, setExpMonth] = useState('12');
  const [expYear, setExpYear] = useState('2030');
  const [cvv, setCvv] = useState('');
  const [billingAddressId, setBillingAddressId] = useState('');
  const [bankName, setBankName] = useState('');
  const [accountNumber, setAccountNumber] = useState('');
  const [routingNumber, setRoutingNumber] = useState('');
  const [iban, setIban] = useState('');
  const [recipient, setRecipient] = useState('');
  const [line1, setLine1] = useState('');
  const [city, setCity] = useState('');
  const [country, setCountry] = useState('');
  const [formErr, setFormErr] = useState('');

  const billingAddresses = items.filter((it) => it.kind === 'billing_address');
  const filtered = items.filter((it) => it.kind === kind);

  const copyWithAutoClear = async (value: string) => {
    await navigator.clipboard.writeText(value);
    onToast(t('vaultClipboardAutoClear', { seconds: clipboardClearSeconds }));
    window.setTimeout(() => {
      void navigator.clipboard.writeText('').catch(() => {});
    }, clipboardClearSeconds * 1000);
  };

  const resetForm = () => {
    setEditing(null);
    setTitle(''); setPan(''); setCardholder(''); setExpMonth('12'); setExpYear('2030'); setCvv('');
    setBillingAddressId(''); setBankName(''); setAccountNumber(''); setRoutingNumber(''); setIban('');
    setRecipient(''); setLine1(''); setCity(''); setCountry(''); setFormErr('');
  };

  const handleSave = async () => {
    setFormErr('');
    if (!title.trim()) return;
    const payload: VaultUpsertInput = { kind, title: title.trim() };
    if (kind === 'payment_card') {
      if (pan.trim() && !validateLuhn(pan)) {
        setFormErr(t('vaultCardInvalidLuhn'));
        return;
      }
      if (pan.trim()) payload.pan = pan.trim();
      if (cardholder.trim()) payload.cardholder = cardholder.trim();
      if (expMonth) payload.expMonth = parseInt(expMonth, 10);
      if (expYear) payload.expYear = parseInt(expYear, 10);
      if (cvv.trim()) payload.cvv = cvv.trim();
      payload.billingAddressId = billingAddressId;
    } else if (kind === 'bank_account') {
      if (bankName.trim()) payload.bankName = bankName.trim();
      if (accountNumber.trim()) payload.accountNumber = accountNumber.trim();
      if (routingNumber.trim()) payload.routingNumber = routingNumber.trim();
      if (iban.trim()) payload.iban = iban.trim();
    } else {
      if (recipient.trim()) payload.recipient = recipient.trim();
      if (line1.trim()) payload.line1 = line1.trim();
      if (city.trim()) payload.city = city.trim();
      if (country.trim()) payload.country = country.trim();
    }
    try {
      if (editing) await updateVaultItem(editing.id, payload);
      else await createVaultItem(payload);
      setShowForm(false);
      resetForm();
      onChanged();
      onToast(t('vaultSavedToast'));
    } catch (e) {
      setFormErr(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
        <button type="button" className="btn go" onClick={() => { resetForm(); setShowForm((v) => !v); }}>
          + {kind === 'payment_card' ? t('vaultKindPaymentCard') : kind === 'bank_account' ? t('vaultKindBankAccount') : t('vaultKindBillingAddress')}
        </button>
      </div>

      {showForm ? (
        <div className="ac-card" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <input className="input" aria-label={t('vaultFieldTitle')} placeholder={t('vaultFieldTitle')} value={title} onChange={(e) => setTitle(e.target.value)} />
          {kind === 'payment_card' ? (
            <>
              <input className="input mono" aria-label={t('vaultCardNumber')} placeholder={t('vaultCardNumber')} value={pan} onChange={(e) => setPan(e.target.value)} />
              <input className="input" aria-label={t('vaultCardholder')} placeholder={t('vaultCardholder')} value={cardholder} onChange={(e) => setCardholder(e.target.value)} />
              <div style={{ display: 'flex', gap: 8 }}>
                <input className="input mono" aria-label="MM" placeholder="MM" value={expMonth} onChange={(e) => setExpMonth(e.target.value)} />
                <input className="input mono" aria-label="YYYY" placeholder="YYYY" value={expYear} onChange={(e) => setExpYear(e.target.value)} />
                <input className="input mono" aria-label={t('vaultCardCvv')} placeholder={t('vaultCardCvv')} value={cvv} onChange={(e) => setCvv(e.target.value)} />
              </div>
              <select className="input" aria-label={t('vaultCardBillingAddress')} value={billingAddressId} onChange={(e) => setBillingAddressId(e.target.value)}>
                <option value="">{t('vaultCardBillingAddress')}: {t('vaultCardNoBillingAddress')}</option>
                {billingAddresses.map((a) => (
                  <option key={a.id} value={a.id}>{a.addrLabel || a.title}</option>
                ))}
              </select>
            </>
          ) : kind === 'bank_account' ? (
            <>
              <input className="input" aria-label={t('vaultBankName')} placeholder={t('vaultBankName')} value={bankName} onChange={(e) => setBankName(e.target.value)} />
              <input className="input mono" aria-label={t('vaultBankAccountNumber')} placeholder={t('vaultBankAccountNumber')} value={accountNumber} onChange={(e) => setAccountNumber(e.target.value)} />
              <input className="input mono" aria-label={t('vaultBankRoutingNumber')} placeholder={t('vaultBankRoutingNumber')} value={routingNumber} onChange={(e) => setRoutingNumber(e.target.value)} />
              <input className="input mono" aria-label={t('vaultBankIban')} placeholder={t('vaultBankIban')} value={iban} onChange={(e) => setIban(e.target.value)} />
            </>
          ) : (
            <>
              <input className="input" aria-label={t('vaultAddrRecipient')} placeholder={t('vaultAddrRecipient')} value={recipient} onChange={(e) => setRecipient(e.target.value)} />
              <input className="input" aria-label={t('vaultAddrLine1')} placeholder={t('vaultAddrLine1')} value={line1} onChange={(e) => setLine1(e.target.value)} />
              <input className="input" aria-label={t('vaultAddrCity')} placeholder={t('vaultAddrCity')} value={city} onChange={(e) => setCity(e.target.value)} />
              <input className="input" aria-label={t('vaultAddrCountry')} placeholder={t('vaultAddrCountry')} value={country} onChange={(e) => setCountry(e.target.value)} />
            </>
          )}
          {formErr ? <div className="ac-err">{formErr}</div> : null}
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <button type="button" className="btn" onClick={() => setShowForm(false)}>{t('cancel')}</button>
            <button type="button" className="btn go" onClick={() => void handleSave()}>{t('save')}</button>
          </div>
        </div>
      ) : null}

      {filtered.map((item) => {
        const rev = revealed[item.id];
        return (
          <div key={item.id} className="ac-card" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
              <div>
                <div style={{ fontWeight: 600 }}>{item.title}</div>
                <div className="muted vlt-pay-meta"><VaultPaymentBadge item={item} /></div>
              </div>
              <div style={{ display: 'flex', gap: 6 }}>
                <button
                  type="button"
                  className="btn"
                  onClick={async () => {
                    if (rev) {
                      setRevealed((prev) => { const n = { ...prev }; delete n[item.id]; return n; });
                      return;
                    }
                    const res = await revealVaultItem(item.id);
                    setRevealed((prev) => ({ ...prev, [item.id]: res }));
                  }}
                >
                  {rev ? t('hide') : t('vaultReveal')}
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={async () => {
                    await deleteVaultItem(item.id);
                    onChanged();
                  }}
                >
                  {t('vaultActionDelete')}
                </button>
              </div>
            </div>
            {rev ? (
              <div className="mono vlt-pay-secret">
                {rev.secret.pan ? (
                  <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                    <span>PAN: {rev.secret.pan}</span>
                    <button type="button" className="btn" onClick={() => void copyWithAutoClear(rev.secret.pan || '')}>{t('copy')}</button>
                  </div>
                ) : null}
                {rev.secret.cvv ? (
                  <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                    <span>CVV: {rev.secret.cvv}</span>
                    <button type="button" className="btn" onClick={() => void copyWithAutoClear(rev.secret.cvv || '')}>{t('copy')}</button>
                  </div>
                ) : null}
                {rev.secret.accountNumber ? (
                  <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                    <span>Acct: {rev.secret.accountNumber}</span>
                    <button type="button" className="btn" onClick={() => void copyWithAutoClear(rev.secret.accountNumber || '')}>{t('copy')}</button>
                  </div>
                ) : null}
                {rev.secret.iban ? (
                  <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                    <span>IBAN: {rev.secret.iban}</span>
                    <button type="button" className="btn" onClick={() => void copyWithAutoClear(rev.secret.iban || '')}>{t('copy')}</button>
                  </div>
                ) : null}
                {rev.secret.line1 ? <div>{rev.secret.recipient} — {rev.secret.line1}, {rev.secret.city} {rev.secret.country}</div> : null}
              </div>
            ) : null}
          </div>
        );
      })}
    </div>
  );
};
