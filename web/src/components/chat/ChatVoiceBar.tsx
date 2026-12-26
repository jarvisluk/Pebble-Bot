import React, { useEffect, useRef } from 'react';
import type { ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { useWebVoiceInput, type WebVoiceState } from '../../hooks/useWebVoiceInput';

export interface ChatVoiceHandle {
  start: () => Promise<void>;
  stop: () => void;
  cancel: () => void;
}

interface ChatVoiceBarProps {
  enabled: boolean;
  contextualHotwords: string[];
  lang: ResolvedLang;
  startSeq: number;
  actionsRef: React.MutableRefObject<ChatVoiceHandle | null>;
  onStateChange: (state: WebVoiceState) => void;
  onTranscript: (text: string) => void;
}

export const ChatVoiceBar: React.FC<ChatVoiceBarProps> = ({
  enabled,
  contextualHotwords,
  lang,
  startSeq,
  actionsRef,
  onStateChange,
  onTranscript,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const voice = useWebVoiceInput({
    enabled,
    contextualHotwords,
    permissionErrorText: t('voicePermissionRequired'),
    noSpeechText: t('voiceNoSpeechDetected'),
    onTranscript,
  });

  const handledStartSeqRef = useRef(0);

  useEffect(() => {
    actionsRef.current = {
      start: voice.start,
      stop: voice.stop,
      cancel: voice.cancel,
    };
  }, [actionsRef, voice.cancel, voice.start, voice.stop]);

  useEffect(() => {
    return () => {
      actionsRef.current = null;
      onStateChange('idle');
    };
  }, [actionsRef, onStateChange]);

  useEffect(() => {
    onStateChange(voice.state);
  }, [onStateChange, voice.state]);

  useEffect(() => {
    if (startSeq > handledStartSeqRef.current) {
      handledStartSeqRef.current = startSeq;
      void voice.start();
    }
  }, [startSeq, voice]);

  if (voice.state === 'idle' && !voice.error && !voice.notice) {
    return null;
  }

  return (
    <div className={`composer-voice-bar${voice.error ? ' is-err' : ''}`} role="status" aria-live="polite">
      <span className={`composer-voice-dot${voice.state === 'recording' ? ' live' : ''}`} aria-hidden="true" />
      <span className="composer-voice-status">
        {voice.error
          ? voice.error
          : voice.state === 'recording'
            ? t('voiceListening')
            : voice.state === 'transcribing'
              ? t('voiceTranscribing')
              : voice.state === 'polishing'
                ? t('voicePolishPolishing')
                : t('voicePolishFallbackNotice')}
      </span>
      <div className="composer-voice-actions">
        {voice.state === 'recording' && (
          <>
            <button
              type="button"
              className="composer-voice-act"
              aria-label={t('voiceCancelDictation')}
              title={t('voiceCancelDictation')}
              onClick={() => voice.cancel()}
            >
              {t('cancel')}
            </button>
            <button
              type="button"
              className="composer-voice-act primary"
              aria-label={t('voiceStopDictation')}
              title={t('voiceStopDictation')}
              onClick={() => voice.stop()}
            >
              {t('done')}
            </button>
          </>
        )}
        {(voice.state === 'transcribing' || voice.state === 'polishing') && (
          <button
            type="button"
            className="composer-voice-act"
            aria-label={t('voiceCancelDictation')}
            onClick={() => voice.cancel()}
          >
            {t('cancel')}
          </button>
        )}
        {voice.state === 'idle' && (voice.error || voice.notice) && (
          <button
            type="button"
            className="composer-voice-act"
            aria-label={t('close')}
            onClick={() => voice.dismissError()}
          >
            ×
          </button>
        )}
      </div>
    </div>
  );
};
