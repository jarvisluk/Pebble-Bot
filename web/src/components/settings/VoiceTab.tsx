import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ResolvedLang, SettingsData } from '../../types';
import { api } from '../../lib/api';
import { translate } from '../../lib/i18n';
import {
  loadWebVoicePrefs,
  parseVoiceVocabularyTerms,
  saveWebVoicePrefs,
  type WebVoiceLanguage,
  type WebVoicePrefs,
} from '../../lib/voiceAudio';

interface VoiceTabProps {
  lang: ResolvedLang;
  settings?: SettingsData | null;
  onSettingsUpdated?: (s: SettingsData) => void;
  onOpenModelsSettings?: () => void;
  onOpenDevicesMaintenance?: () => void;
}

export const VoiceTab: React.FC<VoiceTabProps> = ({
  lang,
  settings,
  onSettingsUpdated,
  onOpenModelsSettings,
  onOpenDevicesMaintenance,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [webPrefs, setWebPrefs] = useState<WebVoicePrefs>(() => loadWebVoicePrefs());
  const [syncing, setSyncing] = useState(false);
  const vocabTimerRef = useRef<number | null>(null);
  const vocabDirtyRef = useRef(false);

  // Sync globally persisted voicePrefs from Hub into local state/cache (global true-linkage).
  useEffect(() => {
    const vp = settings?.voicePrefs;
    if (!vp) return;
    setWebPrefs((prev) => {
      const nextLang = (vp.language === 'zh' || vp.language === 'en' ? vp.language : 'auto') as WebVoiceLanguage;
      const nextPolish = vp.polishEnabled !== false;
      const nextVocabRaw = vocabDirtyRef.current
        ? prev.customVocabularyRaw
        : (vp.customVocabulary || []).join('\n');
      const next: WebVoicePrefs = {
        language: nextLang,
        polishEnabled: nextPolish,
        customVocabularyRaw: nextVocabRaw,
      };
      saveWebVoicePrefs(next);
      return next;
    });
  }, [settings?.voicePrefs]);

  useEffect(() => () => {
    if (vocabTimerRef.current !== null) window.clearTimeout(vocabTimerRef.current);
  }, []);

  const persistGlobalVoicePrefs = useCallback(
    async (patch: { language?: WebVoiceLanguage; polishEnabled?: boolean; customVocabulary?: string[] }) => {
      setSyncing(true);
      try {
        const updated = await api<SettingsData>('/api/settings', {
          method: 'PATCH',
          body: { voicePrefs: patch },
        });
        onSettingsUpdated?.(updated);
      } catch {
        // Local cache already saved; ignore transient offline errors.
      } finally {
        setSyncing(false);
      }
    },
    [onSettingsUpdated],
  );

  const updateWebPrefs = useCallback(
    (patch: Partial<WebVoicePrefs>, syncGlobalNow = true) => {
      setWebPrefs((prev) => {
        const next = { ...prev, ...patch };
        saveWebVoicePrefs(next);
        if (syncGlobalNow) {
          const payload: { language?: WebVoiceLanguage; polishEnabled?: boolean; customVocabulary?: string[] } = {};
          if (patch.language !== undefined) payload.language = patch.language;
          if (patch.polishEnabled !== undefined) payload.polishEnabled = patch.polishEnabled;
          if (patch.customVocabularyRaw !== undefined) {
            payload.customVocabulary = parseVoiceVocabularyTerms(patch.customVocabularyRaw);
          }
          if (Object.keys(payload).length > 0) {
            void persistGlobalVoicePrefs(payload);
          }
        }
        return next;
      });
    },
    [persistGlobalVoicePrefs],
  );

  const handleVocabChange = useCallback(
    (raw: string) => {
      vocabDirtyRef.current = true;
      updateWebPrefs({ customVocabularyRaw: raw }, false);
      if (vocabTimerRef.current !== null) window.clearTimeout(vocabTimerRef.current);
      vocabTimerRef.current = window.setTimeout(() => {
        vocabTimerRef.current = null;
        vocabDirtyRef.current = false;
        void persistGlobalVoicePrefs({ customVocabulary: parseVoiceVocabularyTerms(raw) });
      }, 600);
    },
    [updateWebPrefs, persistGlobalVoicePrefs],
  );

  const vocabTerms = useMemo(
    () => parseVoiceVocabularyTerms(webPrefs.customVocabularyRaw),
    [webPrefs.customVocabularyRaw],
  );
  const asr = settings?.voiceAsr;

  return (
    <div id="sTabVoice" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('voicePrefsGlobalScopeHint')}</p>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceDictionaryTitle')}</h2>
          {syncing && <span className="mp">{t('saving')}</span>}
        </div>
        <section className="set-card">
          <div className="set-stack">
            <div className="set-row">
              <div className="set-row-main">
                <span className="set-row-lbl">{t('voiceLanguageLabel')}</span>
              </div>
              <div className="set-sub-bar" role="radiogroup" aria-label={t('voiceLanguageLabel')}>
                {(['auto', 'zh', 'en'] as WebVoiceLanguage[]).map((opt) => (
                  <button
                    key={opt}
                    type="button"
                    role="radio"
                    aria-checked={webPrefs.language === opt}
                    className={`set-sub-btn${webPrefs.language === opt ? ' on' : ''}`}
                    onClick={() => updateWebPrefs({ language: opt }, true)}
                  >
                    {t(opt === 'auto' ? 'voiceLangAuto' : opt === 'zh' ? 'voiceLangZh' : 'voiceLangEn')}
                  </button>
                ))}
              </div>
            </div>

            <div className="set-row">
              <div className="set-row-main">
                <label htmlFor="sVoiceWebPolish" className="set-row-lbl">{t('voicePolishToggle')}</label>
                <span className="set-row-sub">{t('voicePolishDesc')}</span>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  id="sVoiceWebPolish"
                  role="switch"
                  aria-checked={webPrefs.polishEnabled}
                  className={`sw${webPrefs.polishEnabled ? ' on' : ''}`}
                  onClick={() => updateWebPrefs({ polishEnabled: !webPrefs.polishEnabled }, true)}
                />
              </div>
            </div>

            <div className="fld">
              <div className="bg-model-key-row">
                <label htmlFor="sVoiceWebVocab">
                  {t('voiceDictionaryTitle')} · {t('voiceDictionaryCount', { n: vocabTerms.length })}
                </label>
                {webPrefs.customVocabularyRaw.trim() && (
                  <button
                    type="button"
                    className="mp"
                    onClick={() => {
                      vocabDirtyRef.current = false;
                      updateWebPrefs({ customVocabularyRaw: '' }, true);
                    }}
                  >
                    {t('voiceDictionaryClearBtn')}
                  </button>
                )}
              </div>
              <textarea
                id="sVoiceWebVocab"
                className="mono"
                rows={3}
                placeholder={t('voiceDictionaryPh')}
                value={webPrefs.customVocabularyRaw}
                onChange={(e) => handleVocabChange(e.target.value)}
              />
            </div>
            <div className="set-card-desc">{t('voiceDictionaryDesc')}</div>
          </div>
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceBackendMovedTitle')}</h2>
        </div>
        <section className="set-card set-card-rows">
          <div className="set-row">
            <div className="set-row-main">
              <span className="set-row-lbl">
                {asr?.available
                  ? t('voiceAsrRouteActive', {
                      peer: asr.routePeerName || asr.ownerHostName || asr.effectiveLabel || t('voiceEngineCustomApi'),
                    })
                  : asr?.hostOffline
                    ? t('voiceAsrHostOfflineFallback')
                    : t('voiceBackendMovedTitle')}
              </span>
              <span className="set-row-sub">{t('voiceBackendMovedDesc')}</span>
            </div>
            <div className="set-row-ctrl">
              {onOpenDevicesMaintenance && (
                <button
                  type="button"
                  id="sVoiceOpenDevicesBtn"
                  className="mp"
                  onClick={onOpenDevicesMaintenance}
                >
                  {t('memOpenDevicesBtn')}
                </button>
              )}
              {onOpenModelsSettings && (
                <button
                  type="button"
                  id="sVoiceOpenModelsBtn"
                  className="mp go"
                  onClick={onOpenModelsSettings}
                >
                  {t('voiceOpenModelsBtn')}
                </button>
              )}
            </div>
          </div>
        </section>
      </div>
    </div>
  );
};
