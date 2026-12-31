import React, { useEffect, useRef } from 'react';
import type { ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import {
  useWebVoiceInput,
  type WebVoiceRecordingMode,
  type WebVoiceState,
} from '../../hooks/useWebVoiceInput';

export interface ChatVoiceHandle {
  start: (mode?: WebVoiceRecordingMode) => Promise<void>;
  stop: () => void;
  cancel: () => void;
  cancelBackgroundPolish: () => void;
  setRecordingMode: (mode: WebVoiceRecordingMode) => void;
  setCancelPending: (pending: boolean) => void;
}

interface ChatVoiceBarProps {
  enabled: boolean;
  hostedAsrAvailable?: boolean;
  contextualHotwords: string[];
  lang: ResolvedLang;
  startSeq: number;
  initialMode?: WebVoiceRecordingMode;
  actionsRef: React.MutableRefObject<ChatVoiceHandle | null>;
  onStateChange: (state: WebVoiceState) => void;
  onTranscript: (text: string) => void;
  onPolishReplacement?: (rawText: string, polishedText: string) => void;
}

export const ChatVoiceBar: React.FC<ChatVoiceBarProps> = ({
  enabled,
  hostedAsrAvailable = true,
  contextualHotwords,
  lang,
  startSeq,
  initialMode = 'locked',
  actionsRef,
  onStateChange,
  onTranscript,
  onPolishReplacement,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const voice = useWebVoiceInput({
    enabled,
    hostedAsrAvailable,
    contextualHotwords,
    permissionErrorText: t('voicePermissionRequired'),
    noSpeechText: t('voiceNoSpeechDetected'),
    onTranscript,
    onPolishReplacement,
  });

  const handledStartSeqRef = useRef(0);

  useEffect(() => {
    actionsRef.current = {
      start: voice.start,
      stop: voice.stop,
      cancel: voice.cancel,
      cancelBackgroundPolish: voice.cancelBackgroundPolish,
      setRecordingMode: voice.setRecordingMode,
      setCancelPending: voice.setCancelPending,
    };
  }, [
    actionsRef,
    voice.cancel,
    voice.cancelBackgroundPolish,
    voice.setCancelPending,
    voice.setRecordingMode,
    voice.start,
    voice.stop,
  ]);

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
      void voice.start(initialMode);
    }
  }, [initialMode, startSeq, voice]);

  if (voice.state === 'idle' && !voice.polishingInBackground && !voice.error && !voice.notice) {
    return null;
  }

  const isHoldMode = voice.state === 'recording' && voice.recordingMode === 'hold';
  const statusLabel = voice.error
    ? voice.error
    : voice.state === 'recording'
      ? isHoldMode
        ? voice.isCancelPending
          ? t('voiceReleaseToCancel')
          : t('voiceReleaseToFinishSlideCancel')
        : t('voiceTapDoneHint')
      : voice.state === 'transcribing'
        ? t('voiceTranscribing')
        : voice.state === 'polishing'
          ? t('voicePolishPolishing')
          : voice.polishingInBackground
            ? t('voicePolishingInline')
            : t('voicePolishFallbackNotice');

  return (
    <div
      className={`composer-voice-bar${voice.error || voice.isCancelPending ? ' is-err' : ''}`}
      role="status"
      aria-live="polite"
    >
      <span
        className={`composer-voice-dot${voice.state === 'recording' ? ' live' : ''}`}
        aria-hidden="true"
      />
      <span className="composer-voice-status">{statusLabel}</span>
      <div className="composer-voice-actions">
        {voice.state === 'recording' && !isHoldMode && (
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
        {voice.state === 'idle' && !voice.polishingInBackground && (voice.error || voice.notice) && (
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
