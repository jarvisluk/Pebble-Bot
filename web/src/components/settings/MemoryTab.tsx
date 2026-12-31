import React, { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ConfirmOptions,
  MemoryResponse,
  MemoryStatus,
  MemoryStatusFilter,
  ResolvedLang,
  SettingsData,
} from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import { fetchMemoryStatus, listMemories, MEMORY_KINDS } from '../../lib/memoryApi';
import { formatSemanticBadgeLabel, isSemanticReady } from '../../lib/localEmbed';
import { MemoryAddForm } from '../memory/MemoryAddForm';
import { MemoryImportWizard } from '../memory/MemoryImportWizard';
import { MemoryIndexEditor } from '../memory/MemoryIndexEditor';
import { MemoryItemRow } from '../memory/MemoryItemRow';
import { MemorySettingsCard } from '../memory/MemorySettingsCard';
import { CacheWindowsCard, type CacheProbeEvent } from './CacheWindowsCard';
import { ContextReceiptsCard } from './ContextReceiptsCard';
import { ContextTab } from './ContextTab';

export type MemorySubTab = 'items' | 'profile' | 'policy' | 'context' | 'diagnostics';

interface MemoryTabProps {
  active: boolean;
  subTab?: MemorySubTab;
  onSubTabChange?: (sub: MemorySubTab) => void;
  showDeveloperSettings: boolean;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  cacheProbeEvent: CacheProbeEvent | null;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onSettingsUpdated: (s: SettingsData) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<string[]>;
  onPreloadAllModels: (list: SettingsData['harnesses'] | undefined, force?: boolean) => void;
  onOpenModelsSettings?: () => void;
  onOpenDevicesMaintenance?: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onContextDirtyChange?: (dirty: boolean) => void;
  onContextSavingChange?: (saving: boolean) => void;
  saveRef: React.MutableRefObject<(() => Promise<boolean>) | null>;
  resetRef: React.MutableRefObject<(() => void) | null>;
}

const STATUS_TABS: readonly [MemoryStatusFilter, string][] = [
  ['active', 'memStatusActive'],
  ['candidate', 'memStatusCandidate'],
  ['superseded', 'memStatusSuperseded'],
  ['archived', 'memStatusArchived'],
  ['all', 'memStatusAll'],
] as const;

export const MemoryTab: React.FC<MemoryTabProps> = ({
  active,
  subTab: controlledSubTab,
  onSubTabChange,
  showDeveloperSettings,
  settings,
  models,
  modelNames = {},
  cacheProbeEvent,
  lang,
  onToast,
  onConfirm,
  onSettingsUpdated,
  onLoadModels,
  onPreloadAllModels,
  onOpenModelsSettings,
  onOpenDevicesMaintenance,
  onDirtyChange,
  onContextDirtyChange,
  onContextSavingChange,
  saveRef,
  resetRef,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const baseUserMd = settings?.sharedUserMd || '';
  const [sharedUserMd, setSharedUserMd] = useState(baseUserMd);
  const [userMdTouched, setUserMdTouched] = useState(false);
  const [userMdSaving, setUserMdSaving] = useState(false);
  const [userMdErr, setUserMdErr] = useState('');
  const [memConfigDirty, setMemConfigDirty] = useState(false);
  const [ctxDirty, setCtxDirty] = useState(false);
  const memConfigSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const memConfigResetRef = useRef<(() => void) | null>(null);
  const ctxSaveRef = useRef<(() => Promise<boolean>) | null>(null);
  const ctxResetRef = useRef<(() => void) | null>(null);
  const [memData, setMemData] = useState<MemoryResponse | null>(null);
  const [memStatusData, setMemStatusData] = useState<MemoryStatus | null>(null);
  const [memLoading, setMemLoading] = useState(false);
  const [memStatus, setMemStatus] = useState('');
  const [memStatusClass, setMemStatusClass] = useState('');
  const [memScope, setMemScope] = useState<'all' | 'global' | 'bot'>('all');
  const [memStatusFilter, setMemStatusFilter] = useState<MemoryStatusFilter>('active');
  const [memFilterKind, setMemFilterKind] = useState('');
  const [memQuery, setMemQuery] = useState('');
  const [indexRefreshSeq, setIndexRefreshSeq] = useState(0);
  const [memAddOpen, setMemAddOpen] = useState(false);
  const [memImportOpen, setMemImportOpen] = useState(false);
  const [memErr, setMemErr] = useState('');
  const [localSubTab, setLocalSubTab] = useState<MemorySubTab>('items');
  const rawSubTab = controlledSubTab ?? localSubTab;
  const memSubTab: MemorySubTab = !showDeveloperSettings && rawSubTab === 'diagnostics' ? 'context' : rawSubTab;
  const setMemSubTab = (next: MemorySubTab) => {
    setLocalSubTab(next);
    onSubTabChange?.(next);
  };

  const userMdDirty = Boolean(
    settings && userMdTouched && sharedUserMd.replace(/\s+$/, '') !== baseUserMd.replace(/\s+$/, ''),
  );
  const userMdRecMax = settings?.sharedUserMdStats?.recommendedMax || 4000;
  const userMdChars = Array.from(sharedUserMd.trim()).length;
  const userMdOverLimit = userMdChars > userMdRecMax;
  const anyDirty = userMdDirty || memConfigDirty || ctxDirty;

  useEffect(() => {
    if (!userMdTouched) setSharedUserMd(baseUserMd);
  }, [baseUserMd, userMdTouched]);

  useEffect(() => {
    onDirtyChange(anyDirty);
  }, [anyDirty, onDirtyChange]);

  useEffect(() => {
    onContextDirtyChange?.(ctxDirty);
  }, [ctxDirty, onContextDirtyChange]);

  useEffect(() => () => {
    onDirtyChange(false);
    onContextDirtyChange?.(false);
  }, [onDirtyChange, onContextDirtyChange]);

  const resetUserMd = useCallback(() => {
    setUserMdTouched(false);
    setSharedUserMd(baseUserMd);
    setUserMdErr('');
  }, [baseUserMd]);

  const saveUserMd = useCallback(async (): Promise<boolean> => {
    setUserMdSaving(true);
    setUserMdErr('');
    try {
      const next = await api<SettingsData>('/api/settings', { method: 'PUT', body: { sharedUserMd } });
      onSettingsUpdated(next);
      setUserMdTouched(false);
      onToast(translate(lang, 'settingsSavedToast'));
      return true;
    } catch (e) {
      if (e instanceof Error && e.message !== 'unauthorized') {
        setUserMdErr(e.message);
        onToast(e.message);
      }
      return false;
    } finally {
      setUserMdSaving(false);
    }
  }, [lang, sharedUserMd, onSettingsUpdated, onToast]);

  const saveAllDirty = useCallback(async (): Promise<boolean> => {
    let ok = true;
    if (ok && userMdDirty) {
      ok = await saveUserMd();
    }
    if (ok && memConfigDirty && memConfigSaveRef.current) {
      ok = await memConfigSaveRef.current();
    }
    if (ok && ctxDirty && ctxSaveRef.current) {
      ok = await ctxSaveRef.current();
    }
    return ok;
  }, [userMdDirty, memConfigDirty, ctxDirty, saveUserMd]);

  const resetAll = useCallback(() => {
    resetUserMd();
    memConfigResetRef.current?.();
    ctxResetRef.current?.();
  }, [resetUserMd]);

  useEffect(() => {
    saveRef.current = saveAllDirty;
    resetRef.current = resetAll;
    return () => {
      saveRef.current = null;
      resetRef.current = null;
    };
  }, [saveRef, resetRef, saveAllDirty, resetAll]);

  const loadGlobalMemories = useCallback(
    async (override?: { scope?: 'all' | 'global' | 'bot'; status?: MemoryStatusFilter; kind?: string; query?: string }) => {
      setMemErr('');
      setMemLoading(true);
      setMemStatus(translate(lang, 'loading'));
      setMemStatusClass('');
      try {
        const sc = override?.scope ?? memScope;
        const st = override?.status ?? memStatusFilter;
        const kd = override?.kind !== undefined ? override.kind : memFilterKind;
        const q = (override?.query !== undefined ? override.query : memQuery).trim();
        const d = await listMemories({
          scope: sc,
          status: st,
          kind: kd || undefined,
          query: q || undefined,
          limit: 50,
        });
        setMemData(d);
        if (d.available === false) {
          setMemStatus(translate(lang, 'notConnected'));
          setMemStatusClass('bad');
        } else {
          const count = (d.items || []).length;
          setMemStatus(
            q && d.semantic?.active
              ? translate(lang, 'memSemanticMatches', { n: count })
              : translate(lang, 'itemsCount', { n: count }),
          );
          setMemStatusClass('ok');
        }
      } catch (e) {
        setMemStatus(translate(lang, 'failed'));
        setMemStatusClass('bad');
        if (e instanceof Error && e.message !== 'unauthorized') setMemErr(e.message);
      } finally {
        setMemLoading(false);
      }
    },
    [lang, memScope, memStatusFilter, memFilterKind, memQuery],
  );

  const loadMemoryStatus = useCallback(async () => {
    try {
      const st = await fetchMemoryStatus();
      setMemStatusData(st);
    } catch {}
  }, []);

  const refreshAll = useCallback(async () => {
    await Promise.all([loadGlobalMemories(), loadMemoryStatus()]);
    setIndexRefreshSeq((s) => s + 1);
  }, [loadGlobalMemories, loadMemoryStatus]);

  useEffect(() => {
    if (!active) return;
    void loadGlobalMemories();
    void loadMemoryStatus();
  }, [active, loadGlobalMemories, loadMemoryStatus]);

  const counts = memData?.counts ?? memStatusData?.counts;
  const candidateCount = counts?.candidate ?? 0;
  const semanticInfo = memData?.semantic ?? memStatusData?.semantic;
  const hasScopeCounts = memData?.counts?.scopeAll !== undefined;
  const fallbackScopeCounts = memStatusData?.counts ?? memData?.counts;
  const scopeAllCount = hasScopeCounts ? memData?.counts?.scopeAll : fallbackScopeCounts?.total;
  const scopeGlobalCount = hasScopeCounts ? memData?.counts?.scopeGlobal : fallbackScopeCounts?.global;
  const scopeBotCount = hasScopeCounts ? memData?.counts?.scopeBot : fallbackScopeCounts?.bot;
  const formatScopeLabel = (key: string, n?: number) => (n !== undefined ? `${t(key)} (${n})` : t(key));

  return (
    <div id="sTabMemory" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('scopeHintGlobal')}</p>

      <div className="set-sub-bar" role="tablist" aria-label={t('tabMemoryCtx')}>
        <button
          type="button"
          id="sMemSubItems"
          role="tab"
          aria-selected={memSubTab === 'items'}
          className={`set-sub-btn${memSubTab === 'items' ? ' on' : ''}`}
          onClick={() => setMemSubTab('items')}
        >
          <span>{t('memorySubItems')}</span>
          {candidateCount > 0 && <span className="mem-badge-n">{candidateCount}</span>}
        </button>
        <button
          type="button"
          id="sMemSubProfile"
          role="tab"
          aria-selected={memSubTab === 'profile'}
          className={`set-sub-btn${memSubTab === 'profile' ? ' on' : ''}`}
          onClick={() => setMemSubTab('profile')}
        >
          {t('memorySubProfile')}
        </button>
        <button
          type="button"
          id="sMemSubPolicy"
          role="tab"
          aria-selected={memSubTab === 'policy'}
          className={`set-sub-btn${memSubTab === 'policy' ? ' on' : ''}`}
          onClick={() => setMemSubTab('policy')}
        >
          {t('memorySubPolicy')}
        </button>
        <button
          type="button"
          id="sMemSubContext"
          role="tab"
          aria-selected={memSubTab === 'context'}
          className={`set-sub-btn${memSubTab === 'context' ? ' on' : ''}`}
          onClick={() => setMemSubTab('context')}
        >
          {t('memorySubContext')}
        </button>
        {showDeveloperSettings && (
          <button
            type="button"
            id="sMemSubDiagnostics"
            role="tab"
            aria-selected={memSubTab === 'diagnostics'}
            className={`set-sub-btn${memSubTab === 'diagnostics' ? ' on' : ''}`}
            onClick={() => setMemSubTab('diagnostics')}
          >
            {t('memorySubDiagnostics')}
          </button>
        )}
      </div>

      <div className="set-sub-pane" hidden={memSubTab !== 'items'}>
        <section className="set-card" id="sMemCard">
          <div className="set-card-hd">
            <div>
              <h2>{t('pebbleMemTitle')}</h2>
            </div>
            <div className="mem-card-hd-acts">
              {isSemanticReady(semanticInfo) && (
                <span id="sMemSemanticBadge" className="st-txt ok">
                  {formatSemanticBadgeLabel(semanticInfo, t)}
                </span>
              )}
              <span id="sMemStatus" className={`st-txt${memStatusClass ? ` ${memStatusClass}` : ''}`}>
                {memStatus || t('notLoaded')}
              </span>
              <button type="button" id="sMemRefresh" className="mp" disabled={memLoading} onClick={() => void refreshAll()}>
                {t('refresh')}
              </button>
              <button
                type="button"
                id="sMemImportToggle"
                className="mp"
                onClick={() => {
                  setMemImportOpen((v) => !v);
                  setMemAddOpen(false);
                }}
              >
                {t('memImportOpenBtn')}
              </button>
              <button
                type="button"
                id="sMemAddToggle"
                className="mp go"
                onClick={() => {
                  setMemAddOpen((v) => !v);
                  setMemImportOpen(false);
                }}
              >
                {t('addMemoryBtn')}
              </button>
            </div>
          </div>
          {memImportOpen && (
            <MemoryImportWizard
              lang={lang}
              onClose={() => setMemImportOpen(false)}
              onToast={onToast}
              onMutated={refreshAll}
            />
          )}
          {memAddOpen && (
            <MemoryAddForm
              lang={lang}
              onError={setMemErr}
              onCancel={() => {
                setMemAddOpen(false);
                setMemErr('');
              }}
              onSaved={async (similarLen) => {
                setMemAddOpen(false);
                onToast(similarLen > 0 ? t('memSimilarHint', { n: similarLen }) : t('globalMemSaved'));
                await refreshAll();
              }}
            />
          )}

          <div className="mem-filters">
            <div className="mem-scope-seg" role="group" aria-label={t('memScopeAria')}>
              <button
                type="button"
                id="sMemScopeAll"
                className={`mp${memScope === 'all' ? ' on' : ''}`}
                onClick={() => {
                  setMemScope('all');
                  void loadGlobalMemories({ scope: 'all' });
                }}
              >
                {formatScopeLabel('memScopeAll', scopeAllCount)}
              </button>
              <button
                type="button"
                id="sMemScopeGlobal"
                className={`mp${memScope === 'global' ? ' on' : ''}`}
                onClick={() => {
                  setMemScope('global');
                  void loadGlobalMemories({ scope: 'global' });
                }}
              >
                {formatScopeLabel('memScopeGlobal', scopeGlobalCount)}
              </button>
              <button
                type="button"
                id="sMemScopeBot"
                className={`mp${memScope === 'bot' ? ' on' : ''}`}
                onClick={() => {
                  setMemScope('bot');
                  void loadGlobalMemories({ scope: 'bot' });
                }}
              >
                {formatScopeLabel('memScopeBot', scopeBotCount)}
              </button>
            </div>
            <select
              id="sMemFilterKind"
              aria-label={t('memType')}
              value={memFilterKind}
              onChange={(e) => {
                const next = e.target.value;
                setMemFilterKind(next);
                void loadGlobalMemories({ kind: next });
              }}
            >
              <option value="">{t('memKindAll')}</option>
              {MEMORY_KINDS.map(([k, lblKey]) => (
                <option key={k} value={k}>
                  {t(lblKey)}
                </option>
              ))}
            </select>
          </div>

          <div className="mem-scope-seg self-start" role="group" aria-label={t('memStatusAria')}>
            {STATUS_TABS.map(([st, lblKey]) => (
              <button
                key={st}
                type="button"
                id={`sMemStatus_${st}`}
                className={`mp${memStatusFilter === st ? ' on' : ''}`}
                onClick={() => {
                  setMemStatusFilter(st);
                  void loadGlobalMemories({ status: st });
                }}
              >
                <span>{t(lblKey)}</span>
                {st === 'candidate' && candidateCount > 0 && <span className="mem-badge-n">{candidateCount}</span>}
              </button>
            ))}
          </div>

          <div className="mem-bar">
            <input
              id="sMemQuery"
              className="note-in"
              placeholder={semanticInfo?.active ? t('searchSemanticMemPh') : t('searchGlobalMemPh')}
              value={memQuery}
              onChange={(e) => setMemQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void loadGlobalMemories();
                }
              }}
            />
            {memQuery.trim() !== '' && (
              <button
                type="button"
                id="sMemClearBtn"
                className="mp"
                onClick={() => {
                  setMemQuery('');
                  void loadGlobalMemories({ query: '' });
                }}
              >
                {t('memClearSearch')}
              </button>
            )}
            <button type="button" id="sMemSearchBtn" className="mp" onClick={() => void loadGlobalMemories()}>
              {t('search')}
            </button>
          </div>

          <div id="sMemList" className="stack6">
            {memLoading && !memData ? (
              <div className="set-card-desc">{t('loadingEllipsis')}</div>
            ) : memData?.available === false ? (
              <div className="set-card-desc">
                {t('memUnavailable')} {memData.error ? `: ${memData.error}` : ''}
              </div>
            ) : !(memData?.items || []).length ? (
              <div className="set-card-desc">{t('memEmpty')}</div>
            ) : (
              (memData?.items || []).map((it) => (
                <MemoryItemRow
                  key={it.id}
                  item={it}
                  lang={lang}
                  showScope
                  showStatus={memStatusFilter === 'all'}
                  onMutated={refreshAll}
                  onToast={onToast}
                  onError={setMemErr}
                />
              ))
            )}
          </div>
          <div id="sMemErr" className="msg-err">{memErr}</div>
        </section>
      </div>

      <div className="set-sub-pane" hidden={memSubTab !== 'profile'}>
        <section className="set-card">
          <div className="set-card-hd">
            <div>
              <h2>{t('globalSharedMem')}</h2>
              <span className="set-card-desc">{t('globalSharedMemDesc')}</span>
            </div>
            <button
              type="button"
              id="sUserMdSave"
              className="mp go"
              disabled={!userMdDirty || userMdSaving}
              onClick={() => void saveUserMd()}
            >
              {userMdSaving ? t('saving') : t('save')}
            </button>
          </div>
          <div className="fld">
            <textarea
              id="sUserMd"
              rows={8}
              className="ta-lg"
              spellCheck={false}
              placeholder={t('userMdPh')}
              value={sharedUserMd}
              onChange={(e) => {
                const nextVal = e.target.value;
                if (nextVal === sharedUserMd) return;
                setUserMdTouched(true);
                setSharedUserMd(nextVal);
              }}
            />
            {userMdChars > 0 && (
              <div className={`set-char-meta${userMdOverLimit ? ' warn' : ''}`}>
                {t('userMdCharCount', { chars: userMdChars, max: userMdRecMax })}
              </div>
            )}
          </div>
          {userMdOverLimit && (
            <div className="set-warn-banner" role="status">
              {t('userMdOverLimitWarn', { chars: userMdChars, max: userMdRecMax })}
            </div>
          )}
          {userMdErr && <div className="msg-err">{userMdErr}</div>}
        </section>

        <MemoryIndexEditor
          scope="global"
          active={active && memSubTab === 'profile'}
          refreshSeq={indexRefreshSeq}
          lang={lang}
          onToast={onToast}
        />
      </div>

      <div className="set-sub-pane" hidden={memSubTab !== 'policy'}>
        <MemorySettingsCard
          active={active && memSubTab === 'policy'}
          settings={settings}
          memStatus={memStatusData}
          lang={lang}
          onToast={onToast}
          onSettingsUpdated={onSettingsUpdated}
          onOpenModelsSettings={onOpenModelsSettings}
          onOpenDevicesMaintenance={onOpenDevicesMaintenance}
          onRefreshAll={refreshAll}
          onConfigDirtyChange={setMemConfigDirty}
          saveConfigRef={memConfigSaveRef}
          resetConfigRef={memConfigResetRef}
        />
      </div>

      <div className="set-sub-pane" hidden={memSubTab !== 'context'}>
        <ContextTab
          active={active && memSubTab === 'context'}
          embedded
          subTab="policy"
          onSubTabChange={() => {}}
          showDeveloperSettings={showDeveloperSettings}
          settings={settings}
          models={models}
          modelNames={modelNames}
          cacheProbeEvent={cacheProbeEvent}
          lang={lang}
          onToast={onToast}
          onConfirm={onConfirm}
          onSettingsUpdated={onSettingsUpdated}
          onLoadModels={onLoadModels}
          onPreloadAllModels={onPreloadAllModels}
          onDirtyChange={setCtxDirty}
          onSavingChange={(s) => onContextSavingChange?.(s)}
          saveRef={ctxSaveRef}
          resetRef={ctxResetRef}
        />
      </div>

      {showDeveloperSettings && (
        <div className="set-sub-pane" hidden={memSubTab !== 'diagnostics'}>
          <CacheWindowsCard
            active={active && memSubTab === 'diagnostics'}
            settings={settings}
            models={models}
            modelNames={modelNames}
            lang={lang}
            cacheProbeEvent={cacheProbeEvent}
            onToast={onToast}
            onConfirm={onConfirm}
            onLoadModels={onLoadModels}
          />
          <ContextReceiptsCard active={active && memSubTab === 'diagnostics'} lang={lang} onToast={onToast} />
        </div>
      )}
    </div>
  );
};
