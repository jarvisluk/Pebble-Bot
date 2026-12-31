import React, { useEffect, useRef } from 'react';
import type { ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { formatVoiceDuration, voiceASRErrorI18nKey } from '../../lib/voiceAudio';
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
  hostedAsrConfigured?: boolean;
  hostOffline?: boolean;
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
  hostedAsrConfigured,
  hostOffline = false,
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
    hostedAsrConfigured,
    hostOffline,
    contextualHotwords,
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

  const hasError = voice.errorKind !== null;
  const hasPending = voice.pendingRecording !== null;
  if (voice.state === 'idle' && !voice.polishingInBackground && !hasError && !voice.notice && !hasPending) {
    return null;
  }

  const isHoldMode = voice.state === 'recording' && voice.recordingMode === 'hold';
  const noticeText =
    voice.notice === 'host_offline_fallback'
      ? t('voiceAsrHostOfflineFallback')
      : voice.notice === 'backup_host_fallback'
        ? t('voiceAsrBackupHostFallback', { peer: voice.backupPeerName || 'Mesh' })
        : voice.notice === 'switched_to_system'
          ? t('voiceSwitchedToSystemHint')
          : voice.notice === 'polish_fallback'
            ? t('voicePolishFallbackNotice')
            : '';

  const statusLabel = hasError
    ? t(voiceASRErrorI18nKey(voice.errorKind!))
    : voice.state === 'recording'
      ? isHoldMode
        ? voice.isCancelPending
          ? t('voiceReleaseToCancel')
          : t('voiceReleaseToFinishSlideCancel')
        : noticeText || t('voiceTapDoneHint')
      : voice.state === 'transcribing'
        ? t('voiceTranscribing')
        : voice.state === 'polishing'
          ? t('voicePolishPolishing')
          : voice.polishingInBackground
            ? t('voicePolishingInline')
            : noticeText;

  const pendingHint =
    voice.state === 'idle' && voice.pendingRecording
      ? t('voiceRecordingSavedRetryHint', {
          duration: formatVoiceDuration(voice.pendingRecording.durationSec),
        })
      : '';

  const switchLabel =
    voice.activeEngineMode === 'hosted' ? t('voiceSwitchToSystem') : t('voiceSwitchToHosted');

  return (
    <div
      className={`composer-voice-bar${hasError || voice.isCancelPending ? ' is-err' : ''}${hasPending ? ' has-pending' : ''}`}
      role="status"
      aria-live="polite"
    >
      <span
        className={`composer-voice-dot${voice.state === 'recording' ? ' live' : ''}`}
        aria-hidden="true"
      />
      <span className="composer-voice-status">
        {statusLabel}
        {pendingHint && <span className="composer-voice-meta">{pendingHint}</span>}
      </span>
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
        {voice.state === 'idle' && !voice.polishingInBackground && hasPending && (
          <>
            <button
              type="button"
              className="composer-voice-act primary"
              onClick={() => void voice.retryPending()}
            >
              {t('voiceRetry')}
            </button>
            {voice.canSwitchEngine && (
              <button
                type="button"
                className="composer-voice-act"
                onClick={() => void voice.switchEngine()}
              >
                {switchLabel}
              </button>
            )}
            <button
              type="button"
              className="composer-voice-act"
              aria-label={t('voiceDiscardRecording')}
              onClick={() => voice.discardPending()}
            >
              {t('voiceDiscardRecording')}
            </button>
          </>
        )}
        {voice.state === 'idle' && !voice.polishingInBackground && !hasPending && (hasError || voice.notice) && (
          <>
            {hasError && voice.canSwitchEngine && (
              <button
                type="button"
                className="composer-voice-act"
                onClick={() => void voice.switchEngine()}
              >
                {switchLabel}
              </button>
            )}
            <button
              type="button"
              className="composer-voice-act"
              aria-label={t('close')}
              onClick={() => voice.dismissError()}
            >
              ×
            </button>
          </>
        )}
      </div>
    </div>
  );
};
