import React, { useState } from 'react';
import type {
  MemoryImportCommitResponse,
  MemoryImportPreviewResponse,
  MemoryImportSource,
  MemoryImportStrategy,
  ResolvedLang,
} from '../../types';
import { translate } from '../../lib/i18n';
import {
  commitMemoryImport,
  MEMORY_KIND_LABEL_MAP,
  previewMemoryImport,
  rollbackMemoryImport,
} from '../../lib/memoryApi';

interface MemoryImportWizardProps {
  lang: ResolvedLang;
  onClose: () => void;
  onToast: (msg: string) => void;
  onMutated: () => Promise<void>;
}

const SOURCES: readonly [MemoryImportSource, string][] = [
  ['chatgpt', 'memImportSourceChatgpt'],
  ['claude', 'memImportSourceClaude'],
  ['gemini', 'memImportSourceGemini'],
  ['other', 'memImportSourceOther'],
] as const;

export const MemoryImportWizard: React.FC<MemoryImportWizardProps> = ({
  lang,
  onClose,
  onToast,
  onMutated,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [source, setSource] = useState<MemoryImportSource>('chatgpt');
  const [strategy, setStrategy] = useState<MemoryImportStrategy>('append');
  const [raw, setRaw] = useState('');
  const [preview, setPreview] = useState<MemoryImportPreviewResponse | null>(null);
  const [commitRes, setCommitRes] = useState<MemoryImportCommitResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');

  const handleCopyPrompt = async () => {
    try {
      await navigator.clipboard.writeText(t('memImportPromptTemplate'));
      onToast(t('memImportPromptCopied'));
    } catch {
      onToast(t('copyFailed'));
    }
  };

  const handlePreview = async () => {
    if (!raw.trim()) {
      setErr(t('memImportEmptyErr'));
      return;
    }
    setBusy(true);
    setErr('');
    setCommitRes(null);
    try {
      const res = await previewMemoryImport({ raw, source, strategy, scope: 'global' });
      setPreview(res);
      setStep(3);
    } catch (e) {
      setErr(e instanceof Error ? e.message : t('failed'));
    } finally {
      setBusy(false);
    }
  };

  const handleCommit = async () => {
    setBusy(true);
    setErr('');
    try {
      const res = await commitMemoryImport({ raw, source, strategy, scope: 'global' });
      setCommitRes(res);
      onToast(
        t('memImportCommitted', {
          imported: res.imported,
          skipped: res.skipped,
          blocked: res.blocked,
        }),
      );
      await onMutated();
    } catch (e) {
      setErr(e instanceof Error ? e.message : t('failed'));
    } finally {
      setBusy(false);
    }
  };

  const handleRollback = async () => {
    const snapId = commitRes?.snapshotId;
    if (!snapId) return;
    setBusy(true);
    setErr('');
    try {
      const res = await rollbackMemoryImport(snapId);
      setCommitRes(null);
      setPreview(null);
      setStep(2);
      onToast(t('memImportRolledBack', { removed: res.removed }));
      await onMutated();
    } catch (e) {
      setErr(e instanceof Error ? e.message : t('failed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div id="sMemImportWizard" className="mem-add-box stack6">
      <div className="set-card-hd">
        <strong>{t('memImportTitle')}</strong>
        <button type="button" className="mp" onClick={onClose}>
          {t('close')}
        </button>
      </div>

      <div className="mem-scope-seg self-start" role="tablist" aria-label={t('memImportTitle')}>
        <button type="button" className={`mp${step === 1 ? ' on' : ''}`} onClick={() => setStep(1)}>
          {t('memImportStep1')}
        </button>
        <button type="button" className={`mp${step === 2 ? ' on' : ''}`} onClick={() => setStep(2)}>
          {t('memImportStep2')}
        </button>
        <button
          type="button"
          className={`mp${step === 3 ? ' on' : ''}`}
          disabled={!preview && !commitRes}
          onClick={() => setStep(3)}
        >
          {t('memImportStep3')}
        </button>
      </div>

      <div className="set-card-desc">{t('memImportSafetyNote')}</div>

      {step === 1 && (
        <div className="stack6">
          <textarea
            id="sMemImportPrompt"
            className="ta-lg"
            rows={8}
            readOnly
            value={t('memImportPromptTemplate')}
          />
          <div className="mem-card-hd-acts">
            <button type="button" id="sMemImportCopyBtn" className="mp go" onClick={() => void handleCopyPrompt()}>
              {t('memImportCopyPrompt')}
            </button>
            <button type="button" id="sMemImportStep1Next" className="mp" onClick={() => setStep(2)}>
              {t('memImportNextBtn')}
            </button>
          </div>
        </div>
      )}

      {step === 2 && (
        <div className="stack6">
          <div className="mem-filters">
            <div className="mem-scope-seg" role="group" aria-label={t('memImportSourceLabel')}>
              {SOURCES.map(([val, lblKey]) => (
                <button
                  key={val}
                  type="button"
                  id={`sMemImportSrc_${val}`}
                  className={`mp${source === val ? ' on' : ''}`}
                  onClick={() => setSource(val)}
                >
                  {t(lblKey)}
                </button>
              ))}
            </div>
          </div>

          <div className="stack6">
            <div className="mem-scope-seg self-start" role="group" aria-label={t('memImportStrategyLabel')}>
              <button
                type="button"
                id="sMemImportStratAppend"
                className={`mp${strategy === 'append' ? ' on' : ''}`}
                onClick={() => setStrategy('append')}
              >
                {t('memImportStrategyAppend')}
              </button>
              <button
                type="button"
                id="sMemImportStratMerge"
                className={`mp${strategy === 'merge' ? ' on' : ''}`}
                onClick={() => setStrategy('merge')}
              >
                {t('memImportStrategyMerge')}
              </button>
            </div>
            <div className="set-card-desc">
              {strategy === 'append' ? t('memImportStrategyAppendDesc') : t('memImportStrategyMergeDesc')}
            </div>
          </div>

          <div className="fld">
            <label htmlFor="sMemImportRaw">{t('memImportPasteLabel')}</label>
            <textarea
              id="sMemImportRaw"
              className="ta-lg"
              rows={7}
              spellCheck={false}
              placeholder={t('memImportPastePh')}
              value={raw}
              onChange={(e) => {
                setRaw(e.target.value);
                setErr('');
              }}
            />
          </div>

          <div className="mem-card-hd-acts">
            <button type="button" className="mp" onClick={() => setStep(1)}>
              {t('memImportBackBtn')}
            </button>
            <button
              type="button"
              id="sMemImportPreviewBtn"
              className="mp go"
              disabled={busy}
              onClick={() => void handlePreview()}
            >
              {busy ? t('loadingEllipsis') : t('memImportPreviewBtn')}
            </button>
          </div>
        </div>
      )}

      {step === 3 && (
        <div className="stack6">
          {preview && (
            <div className="set-card-desc" id="sMemImportSummary">
              {t('memImportSummary', {
                parsed: preview.counts.parsed,
                add: preview.counts.add,
                duplicate: preview.counts.duplicate,
                blocked: preview.counts.blocked,
              })}
            </div>
          )}

          {commitRes?.fallbackUsed && (
            <div className="st-txt bad" id="sMemImportFallbackHint">
              {t('memImportFallbackHint')}
            </div>
          )}

          {commitRes && (
            <div className="st-txt ok" id="sMemImportCommitted">
              {t('memImportCommitted', {
                imported: commitRes.imported,
                skipped: commitRes.skipped,
                blocked: commitRes.blocked,
              })}
              {commitRes.snapshotId ? ` · ${t('memImportSnapshotLabel', { id: commitRes.snapshotId })}` : ''}
            </div>
          )}

          {preview && preview.items.length > 0 ? (
            <div className="stack6" id="sMemImportDiffList">
              {preview.items.map((it) => {
                const badgeClass =
                  it.action === 'add' ? 'ok' : it.action === 'blocked' ? 'bad' : '';
                const badgeText =
                  it.action === 'add'
                    ? t('memImportStatusAdd')
                    : it.action === 'blocked'
                      ? t('memImportStatusBlocked')
                      : t('memImportStatusDuplicate');
                const kindKey = MEMORY_KIND_LABEL_MAP[it.kind] || 'kindFact';
                return (
                  <div
                    key={`${it.index}-${it.title}`}
                    className="mem-item-row"
                  >
                    <div className="set-card-hd">
                      <strong>
                        [{t(kindKey)}] {it.title}
                      </strong>
                      <span className={`st-txt${badgeClass ? ` ${badgeClass}` : ''}`}>
                        {badgeText}
                        {it.action === 'blocked' && it.secretKind ? ` (${it.secretKind})` : ''}
                      </span>
                    </div>
                    <div className="set-card-desc">
                      {it.action === 'blocked' ? t('memImportBlockedHint') : it.text}
                    </div>
                  </div>
                );
              })}
            </div>
          ) : (
            <div className="set-card-desc">{t('memImportNoItemsToImport')}</div>
          )}

          <div className="mem-card-hd-acts">
            {!commitRes ? (
              <>
                <button type="button" className="mp" disabled={busy} onClick={() => setStep(2)}>
                  {t('memImportBackBtn')}
                </button>
                <button
                  type="button"
                  id="sMemImportCommitBtn"
                  className="mp go"
                  disabled={busy || !preview || preview.counts.add === 0}
                  onClick={() => void handleCommit()}
                >
                  {busy ? t('loadingEllipsis') : t('memImportCommitBtn')}
                </button>
              </>
            ) : (
              <>
                {commitRes.snapshotId && (
                  <button
                    type="button"
                    id="sMemImportRollbackBtn"
                    className="mp"
                    disabled={busy}
                    onClick={() => void handleRollback()}
                  >
                    {t('memImportRollbackBtn')}
                  </button>
                )}
                <button type="button" id="sMemImportDoneBtn" className="mp go" onClick={onClose}>
                  {t('memImportDoneBtn')}
                </button>
              </>
            )}
          </div>
        </div>
      )}

      {err && <div className="msg-err">{err}</div>}
    </div>
  );
};
