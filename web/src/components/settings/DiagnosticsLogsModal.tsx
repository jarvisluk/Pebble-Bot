import React, { useCallback, useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import {
  clearDebugLogs,
  diagLogger,
  fetchDebugLogs,
  type DiagLogEntry,
} from '../../lib/diagnosticsLogger';

interface DiagnosticsLogsModalProps {
  open: boolean;
  lang: ResolvedLang;
  onClose: () => void;
  onToast: (msg: string) => void;
}

function formatTs(ts: number): string {
  const d = new Date(ts);
  const pad = (n: number, w = 2) => String(n).padStart(w, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

export const DiagnosticsLogsModal: React.FC<DiagnosticsLogsModalProps> = ({
  open,
  lang,
  onClose,
  onToast,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [entries, setEntries] = useState<DiagLogEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [sourceFilter, setSourceFilter] = useState('all');
  const [levelFilter, setLevelFilter] = useState('all');
  const [query, setQuery] = useState('');
  const [errorMsg, setErrorMsg] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setErrorMsg('');
    try {
      const res = await fetchDebugLogs({
        source: sourceFilter,
        level: levelFilter,
        query,
        limit: 250,
      });
      setEntries(res.entries || []);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : t('connFailed'));
    } finally {
      setLoading(false);
    }
  }, [sourceFilter, levelFilter, query, lang]);

  useEffect(() => {
    if (!open) return;
    void load();
  }, [open, load]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  if (!open) return null;

  const localizedSource = (src: string) => {
    switch (src.toLowerCase()) {
      case 'hub': return t('debugLogsSrcHub');
      case 'node': return t('debugLogsSrcNode');
      case 'ios': return t('debugLogsSrcIOS');
      case 'ipados': return t('debugLogsSrcIPadOS');
      case 'macos': return t('debugLogsSrcMacOS');
      case 'android': return t('debugLogsSrcAndroid');
      case 'web': return t('debugLogsSrcWeb');
      default: return src;
    }
  };

  const formatSource = (e: DiagLogEntry) => {
    const base = localizedSource(e.source);
    const name = (e.sourceName || '').trim();
    if (name && name.toLowerCase() !== e.source.toLowerCase()) {
      return `${base}·${name}`;
    }
    return base;
  };

  const handleUpload = async () => {
    setUploading(true);
    try {
      const n = await diagLogger.flushNow(true);
      onToast(t('debugLogsUploaded', { n }));
      await load();
    } finally {
      setUploading(false);
    }
  };

  const handleCopy = async () => {
    const lines = entries.map((e) => {
      const fieldStr = e.fields
        ? Object.keys(e.fields)
          .sort()
          .map((k) => `${k}=${e.fields?.[k] ?? ''}`)
          .join(' ')
        : '';
      return `[${formatTs(e.ts)}] [${e.level.toUpperCase()}] [${formatSource(e)}] [${e.category}] ${e.message}${fieldStr ? ` ${fieldStr}` : ''}`;
    });
    try {
      await navigator.clipboard.writeText(lines.join('\n'));
      onToast(t('debugLogsCopied'));
    } catch {
      onToast(t('connFailed'));
    }
  };

  const handleClear = async () => {
    setLoading(true);
    try {
      await clearDebugLogs();
      setEntries([]);
    } finally {
      setLoading(false);
    }
  };

  return createPortal(
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="diagLogsModalTitle"
      onClick={onClose}
    >
      <div className="dlg wide diag-dlg" onClick={(e) => e.stopPropagation()}>
        <div className="dlg-h">
          <h3 id="diagLogsModalTitle">{t('debugLogsTitle')}</h3>
        </div>
        <div className="dlg-b">
          <div className="diag-toolbar">
            <select
              aria-label={t('debugLogsSourceAll')}
              value={sourceFilter}
              onChange={(e) => setSourceFilter(e.target.value)}
            >
              <option value="all">{t('debugLogsSourceAll')}</option>
              <option value="hub">{t('debugLogsSrcHub')}</option>
              <option value="node">{t('debugLogsSrcNode')}</option>
              <option value="ios">{t('debugLogsSrcIOS')}</option>
              <option value="ipados">{t('debugLogsSrcIPadOS')}</option>
              <option value="macos">{t('debugLogsSrcMacOS')}</option>
              <option value="android">{t('debugLogsSrcAndroid')}</option>
              <option value="web">{t('debugLogsSrcWeb')}</option>
            </select>
            <select
              aria-label={t('debugLogsLevelAll')}
              value={levelFilter}
              onChange={(e) => setLevelFilter(e.target.value)}
            >
              <option value="all">{t('debugLogsLevelAll')}</option>
              <option value="debug">DEBUG</option>
              <option value="info">INFO</option>
              <option value="warn">WARN</option>
              <option value="error">ERROR</option>
            </select>
            <input
              type="search"
              className="diag-search"
              aria-label={t('debugLogsSearchPh')}
              placeholder={t('debugLogsSearchPh')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>

          <div className="diag-actions">
            <button type="button" className="btn" disabled={loading} onClick={() => void load()}>
              {t('debugLogsRefresh')}
            </button>
            <button type="button" className="btn pri" disabled={uploading} onClick={() => void handleUpload()}>
              {t('debugLogsUploadBtn')}
            </button>
            <button type="button" className="btn" disabled={entries.length === 0} onClick={() => void handleCopy()}>
              {t('debugLogsCopy')}
            </button>
            <button type="button" className="btn bad" disabled={loading} onClick={() => void handleClear()}>
              {t('debugLogsClear')}
            </button>
          </div>

          {errorMsg && <p className="diag-err">{errorMsg}</p>}

          <div className="diag-list">
            {loading && entries.length === 0 ? (
              <p className="diag-empty">{t('loading')}</p>
            ) : entries.length === 0 ? (
              <p className="diag-empty">{t('debugLogsEmpty')}</p>
            ) : (
              [...entries].reverse().map((e) => {
                const fieldStr = e.fields
                  ? Object.keys(e.fields)
                    .sort()
                    .map((k) => `${k}=${e.fields?.[k] ?? ''}`)
                    .join('  ')
                  : '';
                const lvlCls = e.level === 'error' ? 'bad' : e.level === 'warn' ? 'warn' : 'mute';
                return (
                  <div key={`${e.seq}-${e.ts}`} className="diag-row">
                    <div className="diag-meta">
                      <span className="diag-ts">{formatTs(e.ts)}</span>
                      <span className="diag-pill">{formatSource(e)}</span>
                      <span className={`diag-pill ${lvlCls}`}>{e.level.toUpperCase()}</span>
                      <span className="diag-cat">{e.category}</span>
                    </div>
                    <div className="diag-msg">{e.message}</div>
                    {fieldStr && <div className="diag-fields">{fieldStr}</div>}
                  </div>
                );
              })
            )}
          </div>
        </div>
        <div className="dlg-f">
          <button type="button" className="btn" onClick={onClose}>
            {t('close')}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
};
