import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { BotStatus, ResolvedLang } from '../../types';
import { api, type CompactionBlock, type ContextReceipt, type ContextStatusResponse } from '../../lib/api';
import { expandCompactedBlock, getBotContextStatus, listBotCompactionBlocks, listBotContextReceipts } from '../../lib/apiExtra';
import { translate } from '../../lib/i18n';

interface ContextReceiptsCardProps {
  active: boolean;
  lang: ResolvedLang;
  onToast?: (msg: string) => void;
}

function summarizeReceiptJson(raw: string): string {
  if (!raw || !raw.trim()) return '—';
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const parts: string[] = [];
    if (Array.isArray(parsed.rules)) {
      parts.push(`${parsed.rules.length} rules`);
    } else if (typeof parsed.ruleCount === 'number') {
      parts.push(`${parsed.ruleCount} rules`);
    }
    if (typeof parsed.totalTokens === 'number') {
      parts.push(`${parsed.totalTokens} tok`);
    } else if (typeof parsed.estTokens === 'number') {
      parts.push(`~${parsed.estTokens} tok`);
    }
    if (typeof parsed.bytes === 'number') {
      parts.push(`${parsed.bytes} B`);
    }
    if (Array.isArray(parsed.layers)) {
      parts.push(`${parsed.layers.length} layers`);
    }
    if (parts.length > 0) return parts.join(' · ');
    const keys = Object.keys(parsed);
    return keys.length > 0 ? keys.slice(0, 4).join(', ') : '—';
  } catch {
    return raw.length > 60 ? `${raw.slice(0, 60)}…` : raw;
  }
}

export const ContextReceiptsCard: React.FC<ContextReceiptsCardProps> = ({ active, lang, onToast }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const [bots, setBots] = useState<BotStatus[]>([]);
  const [selectedBotId, setSelectedBotId] = useState('');
  const [status, setStatus] = useState<ContextStatusResponse | null>(null);
  const [receipts, setReceipts] = useState<ContextReceipt[]>([]);
  const [blocks, setBlocks] = useState<CompactionBlock[]>([]);
  const [loading, setLoading] = useState(false);
  const [err, setErr] = useState('');
  const [expandingId, setExpandingId] = useState<string | null>(null);
  const [expandedTextByBlock, setExpandedTextByBlock] = useState<Record<string, string>>({});
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const loadBots = useCallback(async () => {
    try {
      const data = await api<{ bots?: BotStatus[] }>('/api/bots');
      if (!mountedRef.current) return;
      const list = Array.isArray(data.bots) ? data.bots : [];
      setBots(list);
      setSelectedBotId((prev) => {
        if (prev && list.some((b) => b.id === prev)) return prev;
        return list[0]?.id || '';
      });
    } catch (e) {
      if (!mountedRef.current) return;
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    }
  }, []);

  const loadInspectorData = useCallback(async (botId: string) => {
    if (!botId) {
      setStatus(null);
      setReceipts([]);
      setBlocks([]);
      return;
    }
    setLoading(true);
    setErr('');
    try {
      const [ctxStatus, ctxReceipts, ctxBlocks] = await Promise.all([
        getBotContextStatus(botId).catch(() => null),
        listBotContextReceipts(botId, { limit: 20 }),
        listBotCompactionBlocks(botId, { activeOnly: true, limit: 20 }),
      ]);
      if (!mountedRef.current) return;
      setStatus(ctxStatus);
      setReceipts(ctxReceipts);
      setBlocks(ctxBlocks);
    } catch (e) {
      if (!mountedRef.current) return;
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!active) return;
    void loadBots();
  }, [active, loadBots]);

  useEffect(() => {
    if (!active || !selectedBotId) return;
    void loadInspectorData(selectedBotId);
  }, [active, selectedBotId, loadInspectorData]);

  const handleExpand = async (blockId: string) => {
    if (!selectedBotId || expandingId) return;
    setExpandingId(blockId);
    setErr('');
    try {
      const res = await expandCompactedBlock(selectedBotId, blockId, { mode: 'inline', maxChars: 2000 });
      if (!mountedRef.current) return;
      const lines: string[] = [];
      if (res.filePath) {
        lines.push(t('ctxInspectorFileLabel', { path: res.filePath }));
      }
      if (Array.isArray(res.messages) && res.messages.length > 0) {
        for (const msg of res.messages) {
          const role = msg.role || 'message';
          const body = typeof msg.text === 'string' ? msg.text : '';
          lines.push(`[${role}] ${body}`);
        }
      }
      if (res.truncated) {
        lines.push(t('ctxInspectorTruncated'));
      }
      const text = lines.length > 0 ? lines.join('\n\n') : JSON.stringify(res, null, 2);
      setExpandedTextByBlock((prev) => ({ ...prev, [blockId]: text }));
      onToast?.(t('ctxInspectorExpandedToast', { id: blockId }));
    } catch (e) {
      if (!mountedRef.current) return;
      if (e instanceof Error && e.message !== 'unauthorized') {
        setErr(e.message);
      }
    } finally {
      if (mountedRef.current) setExpandingId(null);
    }
  };

  return (
    <section id="sContextReceiptsCard" className="set-card" style={{ marginTop: 14 }}>
      <div className="set-card-hd">
        <h2>{t('ctxInspectorTitle')}</h2>
        <button
          type="button"
          id="sContextReceiptsRefresh"
          className="mp"
          disabled={loading || !selectedBotId}
          onClick={() => void loadInspectorData(selectedBotId)}
        >
          {loading ? t('ctxInspectorLoading') : t('ctxInspectorRefresh')}
        </button>
      </div>
      <p className="set-card-desc">{t('ctxInspectorDesc')}</p>

      <div className="fld">
        <label htmlFor="sCtxInspectorBot">{t('ctxInspectorBotLabel')}</label>
        <select
          id="sCtxInspectorBot"
          value={selectedBotId}
          disabled={bots.length === 0}
          onChange={(e) => {
            setSelectedBotId(e.target.value);
            setExpandedTextByBlock({});
          }}
        >
          {bots.length === 0 ? (
            <option value="">{t('ctxInspectorNoBots')}</option>
          ) : (
            bots.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name || b.id} ({b.id})
              </option>
            ))
          )}
        </select>
      </div>

      {status && (
        <div
          id="sCtxInspectorGate"
          className="note"
          style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center', marginTop: 8 }}
        >
          <span className={status.queueHeld ? 'mp warn' : 'mp ok'}>
            {t('ctxInspectorQueueLabel', {
              state: status.queueHeld ? t('ctxInspectorQueueHeld') : t('ctxInspectorQueueOpen'),
            })}
          </span>
          {status.gateState && (
            <span className="mp mono">
              {t('ctxInspectorGateLabel', { state: status.gateState })}
            </span>
          )}
          {status.compactionMode && (
            <span className="mp">
              {t('ctxInspectorModeLabel', { mode: status.compactionMode })}
            </span>
          )}
          <span className="mp mono">
            {t('ctxInspectorTokensLabel', {
              tokens:
                status.contextWindowTokens > 0
                  ? `${status.contextTokens} / ${status.contextWindowTokens}`
                  : String(status.contextTokens),
            })}
          </span>
          <span className="mp">
            {t('ctxInspectorActiveBlocks', {
              count: Array.isArray(status.activeBlocks) ? status.activeBlocks.length : 0,
            })}
          </span>
          {status.lastReceipt && (
            <span className="mp mono">
              {t('ctxInspectorLastTurn', {
                turn: status.lastReceipt.turn,
                state: status.lastReceipt.warmCacheHit
                  ? t('ctxInspectorLastTurnWarm')
                  : t('ctxInspectorLastTurnCold'),
              })}
            </span>
          )}
        </div>
      )}

      <div style={{ marginTop: 12 }}>
        <div className="cw-probe-hd">{t('ctxInspectorReceiptsTitle')}</div>
        {receipts.length === 0 ? (
          <div className="hint">{loading ? t('ctxInspectorReceiptsLoading') : t('ctxInspectorReceiptsEmpty')}</div>
        ) : (
          <div style={{ overflowX: 'auto' }}>
            <table className="ctx-receipts-table">
              <thead>
                <tr className="ctx-receipts-head-row">
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColTurn')}</th>
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColHarness')}</th>
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColCache')}</th>
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColColdReason')}</th>
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColPrefixHash')}</th>
                  <th className="ctx-receipts-cell">{t('ctxInspectorReceiptsColSummary')}</th>
                </tr>
              </thead>
              <tbody>
                {receipts.map((r) => (
                  <tr key={`${r.id}-${r.turn}`} className="ctx-receipts-row">
                    <td className="mono ctx-receipts-cell">#{r.turn}</td>
                    <td className="ctx-receipts-cell">{r.harness || '—'}</td>
                    <td className="ctx-receipts-cell">
                      <span className={r.warmCacheHit ? 'mp ok' : 'mp warn'}>
                        {r.warmCacheHit ? t('ctxInspectorWarmHit') : t('ctxInspectorCold')}
                      </span>
                    </td>
                    <td className="ctx-receipts-cell">{r.coldReason || '—'}</td>
                    <td className="mono ctx-receipts-cell">
                      {r.prefixHash ? r.prefixHash.slice(0, 12) : '—'}
                    </td>
                    <td className="mono ctx-receipts-cell" title={r.receiptJson}>
                      {summarizeReceiptJson(r.receiptJson)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div style={{ marginTop: 16 }}>
        <div className="cw-probe-hd">{t('ctxInspectorBlocksTitle')}</div>
        {blocks.length === 0 ? (
          <div className="hint">{loading ? t('ctxInspectorBlocksLoading') : t('ctxInspectorBlocksEmpty')}</div>
        ) : (
          <div className="cw-list" style={{ marginTop: 6 }}>
            {blocks.map((b) => {
              const expanded = expandedTextByBlock[b.id];
              const isExpanding = expandingId === b.id;
              return (
                <div key={b.id} className="cw-row" style={{ flexDirection: 'column', alignItems: 'stretch', gap: 6 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                    <div className="cw-title-row">
                      <span className="mp mono">{b.id}</span>
                      {b.tier > 0 && <span className="mp">T{b.tier}</span>}
                      {b.topic && <span className="cw-model">{b.topic}</span>}
                    </div>
                    <button
                      type="button"
                      className="mp"
                      disabled={isExpanding}
                      onClick={() => void handleExpand(b.id)}
                    >
                      {isExpanding ? t('ctxInspectorExpanding') : t('ctxInspectorExpand')}
                    </button>
                  </div>
                  {b.goal && (
                    <div className="ctx-receipts-block-detail">
                      <strong>{t('ctxInspectorGoal')}</strong> {b.goal}
                    </div>
                  )}
                  {Array.isArray(b.confirmedDecisions) && b.confirmedDecisions.length > 0 && (
                    <div className="ctx-receipts-block-detail">
                      <strong>{t('ctxInspectorConfirmedDecisions')}</strong>
                      <ul className="ctx-receipts-block-list">
                        {b.confirmedDecisions.map((d, i) => (
                          <li key={i}>{d}</li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {Array.isArray(b.activeErrors) && b.activeErrors.length > 0 && (
                    <div className="ctx-receipts-block-detail">
                      <strong>{t('ctxInspectorActiveErrors')}</strong>
                      <ul className="ctx-receipts-block-list">
                        {b.activeErrors.map((errItem, i) => (
                          <li key={i}>{errItem}</li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {expanded && (
                    <pre className="mono ctx-receipts-expanded">
                      {expanded}
                    </pre>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {err && <div id="contextReceiptsErr" className="msg-err" style={{ marginTop: 8 }}>{err}</div>}
    </section>
  );
};
