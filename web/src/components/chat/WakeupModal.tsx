import '../../styles/features/chat-wakeup.css';
import React, { useEffect, useId, useMemo, useRef, useState } from 'react';
import type { BotStatus, BotTask, DeferredWakeup, ResolvedLang, WakeupWaitTarget } from '../../types';
import { createWakeup } from '../../lib/apiExtra';
import { translate } from '../../lib/i18n';
import { isCrossBotTask, isTaskTerminal, subBotLabel } from '../../lib/tasks';

export interface WakeupModalProps {
  open: boolean;
  targetKind: 'bot' | 'task';
  targetId: string;
  bots: BotStatus[];
  tasksMap: Record<string, BotTask[]>;
  initialPrompt?: string;
  initialMode?: 'dep' | 'timer';
  lang: ResolvedLang;
  onClose: () => void;
  onCreated: (wakeup: DeferredWakeup, firedImmediately?: boolean) => void;
}

const DELAY_PRESETS: Array<{ minutes: number; label: string }> = [
  { minutes: 5, label: '5m' },
  { minutes: 15, label: '15m' },
  { minutes: 30, label: '30m' },
  { minutes: 60, label: '1h' },
];

const TIMEOUT_OPTIONS: Array<{ minutes: number; label?: string }> = [
  { minutes: 0 },
  { minutes: 15, label: '15m' },
  { minutes: 30, label: '30m' },
  { minutes: 60, label: '1h' },
  { minutes: 120, label: '2h' },
  { minutes: 360, label: '6h' },
];

interface TargetCandidate {
  key: string;
  kind: 'bot' | 'task';
  id: string;
  label: string;
  botId?: string;
  meta?: string;
  busy?: boolean;
}

export const WakeupModal: React.FC<WakeupModalProps> = ({
  open,
  targetKind,
  targetId,
  bots,
  tasksMap,
  initialPrompt = '',
  initialMode = 'dep',
  lang,
  onClose,
  onCreated,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const titleId = useId();
  const timeoutId = useId();
  const delayId = useId();
  const promptId = useId();

  const [mode, setMode] = useState<'dep' | 'timer'>(initialMode);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [waitMode, setWaitMode] = useState<'all' | 'any'>('all');
  const [timeoutMin, setTimeoutMin] = useState<number>(60);
  const [delayMin, setDelayMin] = useState<string>('15');
  const [prompt, setPrompt] = useState<string>(initialPrompt);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const promptRef = useRef<HTMLTextAreaElement | null>(null);

  const botNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const b of bots) {
      map.set(b.id, b.name || b.id);
    }
    return map;
  }, [bots]);

  const candidates = useMemo<TargetCandidate[]>(() => {
    const list: TargetCandidate[] = [];
    for (const b of bots) {
      if (targetKind === 'bot' && b.id === targetId) continue;
      list.push({
        key: `bot:${b.id}`,
        kind: 'bot',
        id: b.id,
        label: b.name || b.id,
        botId: b.id,
        meta: b.tag || undefined,
        busy: Boolean(b.busy || b.compacting),
      });
    }
    const seenTaskIds = new Set<string>();
    for (const tasks of Object.values(tasksMap)) {
      if (!Array.isArray(tasks)) continue;
      for (const tk of tasks) {
        if (!tk?.id || seenTaskIds.has(tk.id)) continue;
        if (isCrossBotTask(tk)) continue;
        if (targetKind === 'task' && tk.id === targetId) continue;
        if (isTaskTerminal(tk.status)) continue;
        seenTaskIds.add(tk.id);
        const parentName = tk.botId ? botNameById.get(tk.botId) || tk.botId : '';
        list.push({
          key: `task:${tk.id}`,
          kind: 'task',
          id: tk.id,
          label: subBotLabel(tk),
          botId: tk.botId,
          meta: parentName || undefined,
          busy: tk.status === 'running' || tk.status === 'queued',
        });
      }
    }
    return list;
  }, [bots, tasksMap, targetKind, targetId, botNameById]);

  useEffect(() => {
    if (!open) return;
    setMode(initialMode);
    setSelectedKeys([]);
    setWaitMode('all');
    setTimeoutMin(60);
    setDelayMin('15');
    setPrompt(initialPrompt);
    setSubmitting(false);
    setError('');
    const raf = window.requestAnimationFrame(() => {
      promptRef.current?.focus();
    });
    return () => window.cancelAnimationFrame(raf);
  }, [open, initialMode, initialPrompt, targetKind, targetId]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !submitting) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, submitting, onClose]);

  if (!open) return null;

  const toggleKey = (key: string) => {
    setSelectedKeys((prev) => (prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]));
  };

  const parsedDelayMin = Number(delayMin);
  const validDelay = Number.isFinite(parsedDelayMin) && parsedDelayMin >= 1 && parsedDelayMin <= 10080;
  const trimmedPrompt = prompt.trim();
  const canSubmit =
    !submitting &&
    Boolean(trimmedPrompt) &&
    (mode === 'dep' ? selectedKeys.length > 0 : validDelay);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!canSubmit) return;
    setSubmitting(true);
    setError('');
    try {
      const now = Date.now();
      if (mode === 'dep') {
        const selectedSet = new Set(selectedKeys);
        const waitTargets: WakeupWaitTarget[] = candidates
          .filter((c) => selectedSet.has(c.key))
          .map((c) => ({
            kind: c.kind,
            id: c.id,
            label: c.label,
            botId: c.botId,
          }));
        const res = await createWakeup({
          targetKind,
          targetId,
          waitTargets,
          waitMode: waitTargets.length > 1 ? waitMode : 'all',
          timeoutAt: timeoutMin > 0 ? new Date(now + timeoutMin * 60_000).toISOString() : undefined,
          prompt: trimmedPrompt,
          passSummary: true,
        });
        onCreated(res.wakeup, res.firedImmediately);
        onClose();
      } else {
        const res = await createWakeup({
          targetKind,
          targetId,
          fireAt: new Date(now + Math.round(parsedDelayMin * 60) * 1000).toISOString(),
          prompt: trimmedPrompt,
        });
        onCreated(res.wakeup, res.firedImmediately);
        onClose();
      }
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') {
        setError(ex.message);
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      onClick={(e) => {
        if (e.target === e.currentTarget && !submitting) onClose();
      }}
    >
      <form className="dlg wakeup-dlg" onSubmit={(e) => void handleSubmit(e)}>
        <div className="dlg-h">
          <h3 id={titleId}>{t('wakeupTitle')}</h3>
        </div>

        <div className="dlg-b">
          <div className="wakeup-seg" role="tablist" aria-label={t('wakeupTitle')}>
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'dep'}
              className={`wakeup-seg-btn${mode === 'dep' ? ' on' : ''}`}
              onClick={() => setMode('dep')}
            >
              {t('wakeupModeDep')}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'timer'}
              className={`wakeup-seg-btn${mode === 'timer' ? ' on' : ''}`}
              onClick={() => setMode('timer')}
            >
              {t('wakeupModeTimer')}
            </button>
          </div>
          <p className="set-card-desc wakeup-scope-hint">{t('wakeupScopeHint')}</p>

          {mode === 'dep' ? (
            <>
              <div className="fld">
                <label>{t('wakeupSelectTargets')}</label>
                {candidates.length === 0 ? (
                  <div className="wakeup-empty">{t('wakeupNoTargets')}</div>
                ) : (
                  <div className="wakeup-target-list" role="group" aria-label={t('wakeupSelectTargets')}>
                    {candidates.map((c) => {
                      const checked = selectedKeys.includes(c.key);
                      return (
                        <label key={c.key} className={`wakeup-target-row${checked ? ' sel' : ''}`}>
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={() => toggleKey(c.key)}
                          />
                          <span className="wakeup-target-name">{c.label}</span>
                          {c.meta && <span className="wakeup-target-meta">{c.meta}</span>}
                          {c.busy && <span className="wakeup-target-dot" aria-hidden="true" />}
                        </label>
                      );
                    })}
                  </div>
                )}
              </div>

              {selectedKeys.length > 1 && (
                <div className="fld">
                  <label>{t('wakeupWaitRule')}</label>
                  <div className="wakeup-seg is-compact" role="radiogroup" aria-label={t('wakeupWaitRule')}>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={waitMode === 'all'}
                      className={`wakeup-seg-btn${waitMode === 'all' ? ' on' : ''}`}
                      onClick={() => setWaitMode('all')}
                    >
                      {t('wakeupWaitAll')}
                    </button>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={waitMode === 'any'}
                      className={`wakeup-seg-btn${waitMode === 'any' ? ' on' : ''}`}
                      onClick={() => setWaitMode('any')}
                    >
                      {t('wakeupWaitAny')}
                    </button>
                  </div>
                </div>
              )}

              <div className="fld">
                <label htmlFor={timeoutId}>{t('wakeupTimeout')}</label>
                <select
                  id={timeoutId}
                  value={timeoutMin}
                  onChange={(e) => setTimeoutMin(Number(e.target.value))}
                >
                  {TIMEOUT_OPTIONS.map((opt) => (
                    <option key={opt.minutes} value={opt.minutes}>
                      {opt.minutes === 0 ? t('wakeupTimeoutNone') : opt.label}
                    </option>
                  ))}
                </select>
              </div>
            </>
          ) : (
            <div className="fld">
              <label htmlFor={delayId}>{t('wakeupDelayLabel')}</label>
              <div className="wakeup-delay-row">
                <div className="wakeup-chips">
                  {DELAY_PRESETS.map((preset) => {
                    const active = Number(delayMin) === preset.minutes;
                    return (
                      <button
                        key={preset.minutes}
                        type="button"
                        className={`wakeup-chip${active ? ' on' : ''}`}
                        onClick={() => setDelayMin(String(preset.minutes))}
                      >
                        {preset.label}
                      </button>
                    );
                  })}
                </div>
                <div className="wakeup-custom-delay">
                  <input
                    id={delayId}
                    type="number"
                    min={1}
                    max={10080}
                    step={1}
                    inputMode="numeric"
                    value={delayMin}
                    onChange={(e) => setDelayMin(e.target.value)}
                  />
                  <span className="wakeup-delay-unit">m</span>
                </div>
              </div>
            </div>
          )}

          <div className="fld">
            <label htmlFor={promptId}>{t('wakeupPromptLabel')}</label>
            <textarea
              ref={promptRef}
              id={promptId}
              className="ta-sm ta-font"
              rows={3}
              placeholder={t('wakeupPromptPlaceholder')}
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
            />
          </div>

          {error && <div className="msg-err" role="alert">{error}</div>}
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" disabled={submitting} onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" className="btn go" disabled={!canSubmit}>
            {t('wakeupConfirm')}
          </button>
        </div>
      </form>
    </div>
  );
};
