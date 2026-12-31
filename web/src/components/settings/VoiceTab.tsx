import React, { useCallback, useMemo, useState } from 'react';
import type { ResolvedLang } from '../../types';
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
  onOpenModelsSettings?: () => void;
}

export const VoiceTab: React.FC<VoiceTabProps> = ({ lang, onOpenModelsSettings }) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [webPrefs, setWebPrefs] = useState<WebVoicePrefs>(() => loadWebVoicePrefs());
  const updateWebPrefs = useCallback((patch: Partial<WebVoicePrefs>) => {
    setWebPrefs((prev) => {
      const next = { ...prev, ...patch };
      saveWebVoicePrefs(next);
      return next;
    });
  }, []);
  const vocabTerms = useMemo(
    () => parseVoiceVocabularyTerms(webPrefs.customVocabularyRaw),
    [webPrefs.customVocabularyRaw],
  );

  return (
    <div id="sTabVoice" className="tab-pane tab-anim">
      <p className="set-scope-hint">{t('scopeHintLocal')}</p>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceDictionaryTitle')}</h2>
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
                    onClick={() => updateWebPrefs({ language: opt })}
                  >
                    {t(opt === 'auto' ? 'voiceLangAuto' : opt === 'zh' ? 'voiceLangZh' : 'voiceLangEn')}
                  </button>
                ))}
              </div>
            </div>

            <div className="set-row">
              <div className="set-row-main">
                <label htmlFor="sVoiceWebPolish" className="set-row-lbl">{t('voicePolishToggle')}</label>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  id="sVoiceWebPolish"
                  role="switch"
                  aria-checked={webPrefs.polishEnabled}
                  className={`sw${webPrefs.polishEnabled ? ' on' : ''}`}
                  onClick={() => updateWebPrefs({ polishEnabled: !webPrefs.polishEnabled })}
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
                    onClick={() => updateWebPrefs({ customVocabularyRaw: '' })}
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
                onChange={(e) => updateWebPrefs({ customVocabularyRaw: e.target.value })}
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
              <span className="set-row-lbl">{t('voiceBackendMovedTitle')}</span>
              <span className="set-row-sub">{t('voiceBackendMovedDesc')}</span>
            </div>
            {onOpenModelsSettings && (
              <div className="set-row-ctrl">
                <button
                  type="button"
                  id="sVoiceOpenModelsBtn"
                  className="mp go"
                  onClick={onOpenModelsSettings}
                >
                  {t('voiceOpenModelsBtn')}
                </button>
              </div>
            )}
          </div>
        </section>
      </div>

      <div className="set-group">
        <div className="set-group-hd">
          <h2>{t('voiceWebLocalNoteTitle')}</h2>
        </div>
        <section className="set-card">
          <div className="set-card-desc">{t('voiceWebLocalNoteDesc')}</div>
        </section>
      </div>
    </div>
  );
};
