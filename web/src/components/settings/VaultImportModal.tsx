import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ResolvedLang,
  VaultBrowserImportResult,
  VaultImportConflictPolicy,
  VaultImportPreviewItem,
  VaultImportResult,
  VaultImportSource,
  VaultLocalBrowsersStatus,
} from '../../types';
import { fetchVaultImportBrowsers, importVaultFromBrowser, importVaultItems } from '../../lib/apiVault';
import { executeWithOwnerAuth, formatOwnerAuthError } from '../../lib/ownerAuth';
import { translate } from '../../lib/i18n';
import {
  formatVaultBrowserImportError,
  resolveVaultImportParams,
  summarizeVaultImportPreview,
  type VaultImportTab,
} from '../../lib/vaultImport';

export interface VaultImportModalProps {
  lang: ResolvedLang;
  isRemoteWeb: boolean;
  onClose: () => void;
  onImported: (res: VaultImportResult) => void;
}

export const VaultImportModal: React.FC<VaultImportModalProps> = ({
  lang,
  isRemoteWeb,
  onClose,
  onImported,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [tab, setTab] = useState<VaultImportTab>('apple');
  const [fileSource, setFileSource] = useState<VaultImportSource>('auto');
  const [devFormat, setDevFormat] = useState<'pebble_vault' | 'dotenv' | 'ssh_key'>('pebble_vault');
  const [content, setContent] = useState('');
  const [filename, setFilename] = useState('');
  const [showPaste, setShowPaste] = useState(false);
  const [passphrase, setPassphrase] = useState('');
  const [dotEnvMode, setDotEnvMode] = useState<'group' | 'split'>('split');
  const [groupTitle, setGroupTitle] = useState('');
  const [conflictPolicy, setConflictPolicy] = useState<VaultImportConflictPolicy>('merge');
  const [requireConfirm, setRequireConfirm] = useState(true);

  const [browserStatus, setBrowserStatus] = useState<VaultLocalBrowsersStatus | null>(null);
  const [browserLoading, setBrowserLoading] = useState(false);
  const [selectedBrowser, setSelectedBrowser] = useState<'chrome' | 'edge'>('chrome');
  const [selectedProfileId, setSelectedProfileId] = useState('');
  const [browserFallbackCsv, setBrowserFallbackCsv] = useState(false);
  const [browserScanMeta, setBrowserScanMeta] = useState<{
    scanned: number;
    decrypted: number;
    skipped: number;
  } | null>(null);

  const [preview, setPreview] = useState<VaultImportResult | null>(null);
  const [previewMode, setPreviewMode] = useState<'file' | 'browser' | null>(null);
  const [busy, setBusy] = useState(false);
  const [busyLabel, setBusyLabel] = useState('');
  const [err, setErr] = useState('');

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, []);

  const loadBrowsers = useCallback(async () => {
    setBrowserLoading(true);
    try {
      const status = await fetchVaultImportBrowsers();
      setBrowserStatus(status);
      const installed = status.browsers.filter((b) => b.installed && b.profiles.length > 0);
      if (installed.length > 0) {
        const preferred = installed.find((b) => b.browser === selectedBrowser) || installed[0];
        setSelectedBrowser(preferred.browser === 'edge' ? 'edge' : 'chrome');
        setSelectedProfileId(preferred.profiles[0]?.profileId || '');
      }
    } catch {
      setBrowserStatus({ supported: false, os: '', browsers: [] });
    } finally {
      setBrowserLoading(false);
    }
  }, [selectedBrowser]);

  useEffect(() => {
    if (tab === 'browser' && !browserStatus && !browserLoading) {
      void loadBrowsers();
    }
  }, [tab, browserStatus, browserLoading, loadBrowsers]);

  const installedBrowsers = useMemo(
    () => (browserStatus?.browsers || []).filter((b) => b.installed && b.profiles.length > 0),
    [browserStatus],
  );

  const activeBrowserInfo = useMemo(
    () => installedBrowsers.find((b) => b.browser === selectedBrowser) || installedBrowsers[0] || null,
    [installedBrowsers, selectedBrowser],
  );

  useEffect(() => {
    if (!activeBrowserInfo) return;
    if (!activeBrowserInfo.profiles.some((p) => p.profileId === selectedProfileId)) {
      setSelectedProfileId(activeBrowserInfo.profiles[0]?.profileId || '');
    }
  }, [activeBrowserInfo, selectedProfileId]);

  const resetPreview = () => {
    setPreview(null);
    setPreviewMode(null);
    setBrowserScanMeta(null);
    setErr('');
  };

  const handleSelectTab = (next: VaultImportTab) => {
    if (busy) return;
    setTab(next);
    setBrowserFallbackCsv(false);
    resetPreview();
  };

  const handleFilePick = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      setFilename(file.name);
      setContent(text);
      resetPreview();
    } catch {}
  };

  const runFileImport = async (dryRun: boolean) => {
    if (busy || !content.trim()) return;
    setBusy(true);
    setBusyLabel(dryRun ? t('vaultPreviewBtn') : t('vaultImportBrowserApplying'));
    setErr('');
    try {
      const { format, source } = resolveVaultImportParams(tab, fileSource, devFormat);
      const res = await importVaultItems({
        format,
        source,
        content,
        filename: filename || undefined,
        passphrase: passphrase || undefined,
        keyPassphrase: passphrase || undefined,
        title: groupTitle || undefined,
        dotEnvMode: tab === 'developer' && devFormat === 'dotenv' ? dotEnvMode : undefined,
        onConflict: conflictPolicy,
        autoApprove: !requireConfirm,
        dryRun,
      });
      if (dryRun) {
        setPreview(res);
        setPreviewMode('file');
      } else {
        onImported(res);
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
      setBusyLabel('');
    }
  };

  const runBrowserImport = async (dryRun: boolean) => {
    if (busy || !activeBrowserInfo) return;
    const ac = new AbortController();
    abortRef.current = ac;
    setBusy(true);
    setBusyLabel(dryRun ? t('vaultImportBrowserScanning') : t('vaultImportBrowserApplying'));
    setErr('');
    try {
      const res: VaultBrowserImportResult = await executeWithOwnerAuth(
        (ctx) =>
          importVaultFromBrowser(
            {
              browser: activeBrowserInfo.browser,
              profileId: selectedProfileId || activeBrowserInfo.profiles[0]?.profileId,
              onConflict: conflictPolicy,
              autoApprove: !requireConfirm,
              dryRun,
            },
            undefined,
            ctx,
          ),
        {
          title: t('vaultImportBrowserTitle'),
          isRemoteWeb,
          signal: ac.signal,
        },
      );
      setBrowserScanMeta({
        scanned: res.scannedRows,
        decrypted: res.decryptedRows,
        skipped: res.skippedEmpty + res.decryptFailed + res.appBoundSkipped,
      });
      if (dryRun) {
        setPreview(res);
        setPreviewMode('browser');
      } else {
        onImported(res);
      }
    } catch (e) {
      const msg = formatVaultBrowserImportError(e, t, (oe) => formatOwnerAuthError(oe, t, { isRemoteWeb }));
      if (msg) setErr(msg);
    } finally {
      if (abortRef.current === ac) abortRef.current = null;
      setBusy(false);
      setBusyLabel('');
    }
  };

  const handleClose = () => {
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
      setBusy(false);
      setBusyLabel('');
      setErr(t('ownerAuthCancelled'));
      return;
    }
    if (!busy) onClose();
  };

  const renderPreviewBadge = (p: VaultImportPreviewItem): { label: string; cls: string } => {
    const st = (p.matchStatus || (p.conflict ? 'conflict' : 'new')).toLowerCase();
    if (st === 'identical') return { label: t('vaultImportStatusIdentical'), cls: '' };
    if (st === 'enrichable' || st === 'enriched') return { label: t('vaultImportStatusEnriched'), cls: 'ok' };
    if (st === 'conflict') return { label: t('vaultImportStatusConflict'), cls: 'warn' };
    return { label: t('vaultImportStatusNew'), cls: 'ok' };
  };

  const previewSummary = useMemo(() => (preview ? summarizeVaultImportPreview(preview) : null), [preview]);

  const useBrowserDirect = tab === 'browser' && !browserFallbackCsv;
  const canPreviewFile = content.trim().length > 0;
  const canPreviewBrowser = Boolean(browserStatus?.supported && activeBrowserInfo);

  const tabs: Array<{ id: VaultImportTab; label: string }> = [
    { id: 'apple', label: t('vaultImportTabApple') },
    { id: 'browser', label: t('vaultImportTabBrowser') },
    { id: 'file', label: t('vaultImportTabFile') },
    { id: 'developer', label: t('vaultImportTabDev') },
  ];

  const fileAccept =
    tab === 'apple'
      ? '.json,.cxf,.csv,text/csv,application/json'
      : tab === 'developer'
        ? '.pebble-vault,.env,.txt,.pem,.key,*/*'
        : '.json,.cxf,.csv,text/csv,application/json';

  if (typeof document === 'undefined') return null;

  return createPortal(
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="vaultImportModalTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !busy) handleClose();
      }}
    >
      <div className="dlg vlt-imp-dlg">
        <div className="dlg-h">
          <h3 id="vaultImportModalTitle">{t('vaultImportTitle')}</h3>
        </div>
        <div className="dlg-b vlt-dlg-b">
          <div className="vlt-imp-tabs" role="tablist" aria-label={t('vaultImportSourceLabel')}>
            {tabs.map((item) => (
              <button
                key={item.id}
                type="button"
                role="tab"
                aria-selected={tab === item.id}
                className={`vlt-imp-tab${tab === item.id ? ' active' : ''}`}
                disabled={busy}
                onClick={() => handleSelectTab(item.id)}
              >
                {item.label}
              </button>
            ))}
          </div>

          {!preview ? (
            <>
              {tab === 'apple' ? (
                <div className="vlt-imp-card">
                  <div className="vlt-imp-card-title">{t('vaultImportAppleDirectTitle')}</div>
                  <p className="vlt-imp-card-desc">{t('vaultImportAppleDirectNonAppleHint')}</p>
                  <div className="vlt-imp-actions">
                    <button
                      type="button"
                      className="mp go"
                      disabled={busy}
                      onClick={() => fileInputRef.current?.click()}
                    >
                      {filename || t('vaultImportFileBtn')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      disabled={busy}
                      onClick={() => setShowPaste((v) => !v)}
                    >
                      {t('vaultImportPasteToggle')}
                    </button>
                  </div>
                </div>
              ) : null}

              {tab === 'browser' ? (
                <div className="vlt-imp-card">
                  <div className="vlt-imp-card-hd">
                    <div className="vlt-imp-card-title">{t('vaultImportBrowserTitle')}</div>
                    <button
                      type="button"
                      className="mp"
                      disabled={busy || browserLoading}
                      onClick={() => void loadBrowsers()}
                    >
                      {t('vaultImportBrowserRefreshBtn')}
                    </button>
                  </div>
                  <p className="vlt-imp-card-desc">{t('vaultImportBrowserDesc')}</p>

                  {browserLoading ? (
                    <div className="vlt-meta">{t('loading')}</div>
                  ) : !browserStatus?.supported ? (
                    <div className="vlt-meta">{t('vaultImportBrowserUnsupportedHost')}</div>
                  ) : installedBrowsers.length === 0 ? (
                    <div className="vlt-meta">{t('vaultImportBrowserNotInstalled')}</div>
                  ) : !browserFallbackCsv ? (
                    <>
                      <div className="vlt-grid-2">
                        <div className="fld">
                          <label htmlFor="vltImpBrowserSel">{t('vaultImportBrowserSelectLabel')}</label>
                          <select
                            id="vltImpBrowserSel"
                            value={activeBrowserInfo?.browser || ''}
                            onChange={(e) => {
                              setSelectedBrowser(e.target.value === 'edge' ? 'edge' : 'chrome');
                              resetPreview();
                            }}
                          >
                            {installedBrowsers.map((b) => (
                              <option key={b.browser} value={b.browser}>
                                {b.displayName}
                              </option>
                            ))}
                          </select>
                        </div>
                        <div className="fld">
                          <label htmlFor="vltImpBrowserProf">{t('vaultImportBrowserProfileLabel')}</label>
                          <select
                            id="vltImpBrowserProf"
                            value={selectedProfileId}
                            onChange={(e) => {
                              setSelectedProfileId(e.target.value);
                              resetPreview();
                            }}
                          >
                            {(activeBrowserInfo?.profiles || []).map((prof) => (
                              <option key={prof.profileId} value={prof.profileId}>
                                {prof.displayName}
                              </option>
                            ))}
                          </select>
                        </div>
                      </div>
                      <div className="vlt-meta">{t('vaultImportBrowserKeychainNote')}</div>
                    </>
                  ) : null}

                  <div className="vlt-imp-actions">
                    {installedBrowsers.length > 0 && browserStatus?.supported ? (
                      <button
                        type="button"
                        className="mp"
                        disabled={busy}
                        onClick={() => {
                          setBrowserFallbackCsv((v) => !v);
                          resetPreview();
                        }}
                      >
                        {browserFallbackCsv ? t('vaultImportBrowserTitle') : t('vaultImportBrowserFallbackCsv')}
                      </button>
                    ) : null}
                    {browserFallbackCsv || installedBrowsers.length === 0 || !browserStatus?.supported ? (
                      <button
                        type="button"
                        className="mp"
                        disabled={busy}
                        onClick={() => {
                          setBrowserFallbackCsv(true);
                          fileInputRef.current?.click();
                        }}
                      >
                        {filename || t('vaultImportFileBtn')}
                      </button>
                    ) : null}
                  </div>
                </div>
              ) : null}

              {tab === 'file' ? (
                <div className="vlt-imp-card">
                  <div className="fld">
                    <label htmlFor="vltImpSource">{t('vaultImportSourceLabel')}</label>
                    <select
                      id="vltImpSource"
                      value={fileSource}
                      onChange={(e) => {
                        setFileSource(e.target.value as VaultImportSource);
                        resetPreview();
                      }}
                    >
                      <option value="auto">{t('vaultImportSourceAuto')}</option>
                      <option value="1password">{t('vaultImportSource1Password')}</option>
                      <option value="bitwarden">{t('vaultImportSourceBitwarden')}</option>
                      <option value="chrome">{t('vaultImportSourceChrome')}</option>
                      <option value="edge">{t('vaultImportSourceEdge')}</option>
                      <option value="icloud">{t('vaultImportSourceICloud')}</option>
                    </select>
                  </div>
                  <div className="vlt-imp-actions">
                    <button
                      type="button"
                      className="mp go"
                      disabled={busy}
                      onClick={() => fileInputRef.current?.click()}
                    >
                      {filename || t('vaultImportFileBtn')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      disabled={busy}
                      onClick={() => setShowPaste((v) => !v)}
                    >
                      {t('vaultImportPasteToggle')}
                    </button>
                  </div>
                </div>
              ) : null}

              {tab === 'developer' ? (
                <div className="vlt-imp-card">
                  <div className="vlt-grid-2">
                    <div className="fld">
                      <label htmlFor="vltImpDevKind">{t('vaultImportDevKindLabel')}</label>
                      <select
                        id="vltImpDevKind"
                        value={devFormat}
                        onChange={(e) => {
                          setDevFormat(e.target.value as 'pebble_vault' | 'dotenv' | 'ssh_key');
                          resetPreview();
                        }}
                      >
                        <option value="pebble_vault">{t('vaultImportFormatVault')}</option>
                        <option value="dotenv">{t('vaultImportFormatDotEnv')}</option>
                        <option value="ssh_key">{t('vaultImportFormatSsh')}</option>
                      </select>
                    </div>
                    {devFormat === 'dotenv' ? (
                      <div className="fld">
                        <label htmlFor="vltImpEnvMode">{t('vaultDotEnvModeLabel')}</label>
                        <select
                          id="vltImpEnvMode"
                          value={dotEnvMode}
                          onChange={(e) => {
                            setDotEnvMode(e.target.value as 'group' | 'split');
                            resetPreview();
                          }}
                        >
                          <option value="split">{t('vaultDotEnvSplit')}</option>
                          <option value="group">{t('vaultDotEnvGroup')}</option>
                        </select>
                      </div>
                    ) : (
                      <div className="fld">
                        <label htmlFor="vltImpPass">{t('vaultImportPassphrase')}</label>
                        <input
                          id="vltImpPass"
                          type="password"
                          value={passphrase}
                          onChange={(e) => {
                            setPassphrase(e.target.value);
                            resetPreview();
                          }}
                        />
                      </div>
                    )}
                  </div>
                  {devFormat === 'dotenv' && dotEnvMode === 'group' ? (
                    <div className="fld">
                      <label htmlFor="vltImpTitle">{t('vaultFieldTitle')}</label>
                      <input
                        id="vltImpTitle"
                        type="text"
                        value={groupTitle}
                        placeholder="Project .env"
                        onChange={(e) => setGroupTitle(e.target.value)}
                      />
                    </div>
                  ) : null}
                  <div className="vlt-imp-actions">
                    <button
                      type="button"
                      className="mp go"
                      disabled={busy}
                      onClick={() => fileInputRef.current?.click()}
                    >
                      {filename || t('vaultImportFileBtn')}
                    </button>
                    <button
                      type="button"
                      className="mp"
                      disabled={busy}
                      onClick={() => setShowPaste((v) => !v)}
                    >
                      {t('vaultImportPasteToggle')}
                    </button>
                  </div>
                </div>
              ) : null}

              <input
                ref={fileInputRef}
                type="file"
                accept={fileAccept}
                className="sc-file-hidden"
                aria-label={t('vaultImportFileBtn')}
                onChange={(e) => void handleFilePick(e)}
              />

              {(!useBrowserDirect && (showPaste || tab === 'developer')) ? (
                <div className="fld">
                  <textarea
                    id="vltImportArea"
                    aria-label={t('vaultImportTitle')}
                    rows={4}
                    value={content}
                    placeholder={t('vaultImportContentPh')}
                    onChange={(e) => {
                      setContent(e.target.value);
                      resetPreview();
                    }}
                  />
                </div>
              ) : null}

              <div className="fld">
                <label htmlFor="vltImpConflict">{t('vaultConflictLabel')}</label>
                <select
                  id="vltImpConflict"
                  value={conflictPolicy}
                  onChange={(e) => {
                    setConflictPolicy(e.target.value as VaultImportConflictPolicy);
                    resetPreview();
                  }}
                >
                  <option value="merge">{t('vaultConflictMerge')}</option>
                  <option value="skip">{t('vaultConflictSkip')}</option>
                  <option value="overwrite">{t('vaultConflictOverwrite')}</option>
                  <option value="duplicate">{t('vaultConflictDuplicate')}</option>
                </select>
              </div>

              <div className="vlt-sw-box">
                <div className="set-row-main">
                  <div className="set-row-lbl">{t('vaultImportRequireConfirm')}</div>
                  <div className="set-row-sub">{t('vaultImportRequireConfirmDesc')}</div>
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={requireConfirm}
                  aria-label={t('vaultImportRequireConfirm')}
                  className={`sw${requireConfirm ? ' on' : ''}`}
                  onClick={() => {
                    setRequireConfirm((v) => !v);
                    resetPreview();
                  }}
                />
              </div>
            </>
          ) : (
            <div className="vlt-reveal-box">
              {previewSummary ? (
                <div className="vlt-imp-pills">
                  <span className="vlt-badge ok">
                    {t('vaultImportPreviewNewCount', { n: previewSummary.newCount })}
                  </span>
                  <span className="vlt-badge ok">
                    {t('vaultImportPreviewEnrichedCount', { n: previewSummary.enrichedCount })}
                  </span>
                  <span className="vlt-badge">
                    {t('vaultImportPreviewIdenticalCount', { n: previewSummary.identicalCount })}
                  </span>
                  <span className="vlt-badge warn">
                    {t('vaultImportPreviewConflictCount', { n: previewSummary.conflictCount })}
                  </span>
                </div>
              ) : null}

              {browserScanMeta ? (
                <div className="vlt-meta">{t('vaultImportBrowserScanSummary', browserScanMeta)}</div>
              ) : null}

              {preview.preview && preview.preview.length > 0 ? (
                <div className="vlt-preview-list">
                  {preview.preview.slice(0, 80).map((p, idx) => {
                    const badge = renderPreviewBadge(p);
                    return (
                      <div key={`${p.title}-${idx}`} className="vlt-preview-row">
                        <div className="vlt-preview-top">
                          <span className="vlt-preview-title">{p.title}</span>
                          <span className={`vlt-badge${badge.cls ? ` ${badge.cls}` : ''}`}>{badge.label}</span>
                        </div>
                        {p.subtitle ? <div className="vlt-preview-sub">{p.subtitle}</div> : null}
                        {p.mergedFields && p.mergedFields.length > 0 ? (
                          <div className="vlt-preview-sub">+ {p.mergedFields.join(', ')}</div>
                        ) : null}
                        {p.conflictReason ? <div className="vlt-preview-sub">{p.conflictReason}</div> : null}
                      </div>
                    );
                  })}
                </div>
              ) : (
                <div className="vlt-meta">
                  {previewMode === 'browser' ? t('vaultImportBrowserEmptyResult') : t('vaultImportPreviewEmpty')}
                </div>
              )}
            </div>
          )}

          {busy && busyLabel ? <div className="vlt-meta">{busyLabel}</div> : null}
          {err ? <div className="msg-err">{err}</div> : null}
        </div>
        <div className="dlg-f">
          {preview ? (
            <button type="button" className="btn" disabled={busy} onClick={resetPreview}>
              {t('vaultImportBackToEdit')}
            </button>
          ) : (
            <button type="button" className="btn" onClick={handleClose}>
              {t('cancel')}
            </button>
          )}
          {!preview ? (
            useBrowserDirect ? (
              <button
                type="button"
                className="btn go"
                disabled={busy || !canPreviewBrowser}
                onClick={() => void runBrowserImport(true)}
              >
                {busy ? busyLabel || t('loading') : t('vaultImportBrowserScanBtn')}
              </button>
            ) : (
              <button
                type="button"
                className="btn go"
                disabled={busy || !canPreviewFile}
                onClick={() => void runFileImport(true)}
              >
                {busy ? busyLabel || t('loading') : t('vaultPreviewBtn')}
              </button>
            )
          ) : (
            <button
              type="button"
              className="btn go"
              disabled={busy || preview.total === 0}
              onClick={() =>
                void (previewMode === 'browser' ? runBrowserImport(false) : runFileImport(false))
              }
            >
              {busy ? busyLabel || t('loading') : t('vaultApplyImportBtn', { count: preview.total })}
            </button>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
};
