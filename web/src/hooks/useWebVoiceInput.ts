import { useCallback, useEffect, useRef, useState } from 'react';
import { polishVoiceTranscript, transcribeVoiceAudio } from '../lib/apiExtra';
import {
  blobToWav16kHz,
  classifyVoiceASRError,
  clearPersistedPendingVoiceRecording,
  estimateWavDurationSec,
  isOfflineOrTimeoutVoiceError,
  loadPersistedPendingVoiceRecording,
  loadWebVoicePrefs,
  mergeVoiceHotwords,
  parseVoiceVocabularyTerms,
  persistPendingVoiceRecording,
  type PendingVoiceRecording,
  type PendingVoiceRecordingMeta,
  type VoiceASRErrorKind,
  type WebVoiceLanguage,
} from '../lib/voiceAudio';

export type WebVoiceState = 'idle' | 'recording' | 'transcribing' | 'polishing';
export type WebVoiceRecordingMode = 'hold' | 'locked';
export type WebVoiceEngineMode = 'hosted' | 'browser';
export type WebVoiceNoticeKind =
  | ''
  | 'polish_fallback'
  | 'host_offline_fallback'
  | 'backup_host_fallback'
  | 'switched_to_system';

const WEB_TAIL_FLUSH_MS = 180;
const WEB_RECORDER_TIMESLICE_MS = 250;

interface UseWebVoiceInputOptions {
  enabled: boolean;
  hostedAsrAvailable?: boolean;
  hostedAsrConfigured?: boolean;
  hostOffline?: boolean;
  contextualHotwords: string[];
  onTranscript: (text: string) => void;
  onPolishReplacement?: (rawText: string, polishedText: string) => void;
}

interface BrowserSpeechRecognitionLike {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult: ((ev: { results: ArrayLike<{ isFinal?: boolean; 0?: { transcript?: string } }> }) => void) | null;
  onerror: ((ev: { error?: string }) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort: () => void;
}

function createBrowserSpeechRecognition(): BrowserSpeechRecognitionLike | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    SpeechRecognition?: new () => BrowserSpeechRecognitionLike;
    webkitSpeechRecognition?: new () => BrowserSpeechRecognitionLike;
  };
  const Ctor = w.SpeechRecognition || w.webkitSpeechRecognition;
  if (!Ctor) return null;
  try {
    return new Ctor();
  } catch {
    return null;
  }
}

export function isBrowserSpeechRecognitionSupported(): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as unknown as { SpeechRecognition?: unknown; webkitSpeechRecognition?: unknown };
  return Boolean(w.SpeechRecognition || w.webkitSpeechRecognition);
}

export interface WebVoiceController {
  state: WebVoiceState;
  recordingMode: WebVoiceRecordingMode;
  activeEngineMode: WebVoiceEngineMode;
  canSwitchEngine: boolean;
  isCancelPending: boolean;
  polishingInBackground: boolean;
  errorKind: VoiceASRErrorKind | null;
  notice: WebVoiceNoticeKind;
  backupPeerName: string;
  pendingRecording: PendingVoiceRecordingMeta | null;
  supported: boolean;
  start: (mode?: WebVoiceRecordingMode) => Promise<void>;
  stop: () => void;
  cancel: () => void;
  cancelBackgroundPolish: () => void;
  retryPending: () => Promise<void>;
  switchEngine: () => Promise<void>;
  discardPending: () => void;
  setRecordingMode: (mode: WebVoiceRecordingMode) => void;
  setCancelPending: (pending: boolean) => void;
  dismissError: () => void;
}

function pickRecorderMimeType(): string {
  if (typeof MediaRecorder === 'undefined' || typeof MediaRecorder.isTypeSupported !== 'function') {
    return '';
  }
  const candidates = [
    'audio/webm;codecs=opus',
    'audio/webm',
    'audio/mp4',
    'audio/ogg;codecs=opus',
  ];
  for (const c of candidates) {
    if (MediaRecorder.isTypeSupported(c)) return c;
  }
  return '';
}

export function useWebVoiceInput({
  enabled,
  hostedAsrAvailable = true,
  hostedAsrConfigured,
  hostOffline = false,
  contextualHotwords,
  onTranscript,
  onPolishReplacement,
}: UseWebVoiceInputOptions): WebVoiceController {
  const browserSupported = isBrowserSpeechRecognitionSupported();
  const hostedRecorderSupported =
    typeof navigator !== 'undefined' &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof MediaRecorder !== 'undefined';
  const effectiveHostedConfigured = hostedAsrConfigured ?? (hostedAsrAvailable || hostOffline);

  const [state, setState] = useState<WebVoiceState>('idle');
  const [recordingMode, setRecordingModeState] = useState<WebVoiceRecordingMode>('locked');
  const [engineOverride, setEngineOverride] = useState<WebVoiceEngineMode | null>(null);
  const [hostedTemporarilyDown, setHostedTemporarilyDown] = useState(false);
  const [isCancelPending, setIsCancelPending] = useState(false);
  const [polishingInBackground, setPolishingInBackground] = useState(false);
  const [errorKind, setErrorKind] = useState<VoiceASRErrorKind | null>(null);
  const [notice, setNotice] = useState<WebVoiceNoticeKind>('');
  const [backupPeerName, setBackupPeerName] = useState('');
  const [pendingMeta, setPendingMeta] = useState<PendingVoiceRecordingMeta | null>(null);

  const stateRef = useRef<WebVoiceState>('idle');
  stateRef.current = state;

  const recorderRef = useRef<MediaRecorder | null>(null);
  const browserRecRef = useRef<BrowserSpeechRecognitionLike | null>(null);
  const browserTranscriptRef = useRef('');
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const recordStartedAtRef = useRef<number>(0);
  const pendingRecRef = useRef<PendingVoiceRecording | null>(null);
  const cancelledRef = useRef(false);
  const stopRequestedRef = useRef(false);
  const tailTimerRef = useRef<number | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const polishAbortRef = useRef<AbortController | null>(null);
  const polishGenRef = useRef(0);
  const sessionIdRef = useRef(0);
  const mountedRef = useRef(true);

  const onTranscriptRef = useRef(onTranscript);
  onTranscriptRef.current = onTranscript;
  const onPolishReplacementRef = useRef(onPolishReplacement);
  onPolishReplacementRef.current = onPolishReplacement;
  const hotwordsRef = useRef(contextualHotwords);
  hotwordsRef.current = contextualHotwords;

  // Reset temporary down flag when Hub reports ASR is back online.
  useEffect(() => {
    if (hostedAsrAvailable && !hostOffline) {
      setHostedTemporarilyDown(false);
    }
  }, [hostedAsrAvailable, hostOffline]);

  const activeEngineMode: WebVoiceEngineMode = (() => {
    if (engineOverride === 'browser' && browserSupported) return 'browser';
    if (engineOverride === 'hosted' && effectiveHostedConfigured && hostedRecorderSupported) return 'hosted';
    if (hostedAsrAvailable && !hostedTemporarilyDown && hostedRecorderSupported) return 'hosted';
    if (browserSupported) return 'browser';
    return 'hosted';
  })();

  const canSwitchEngine =
    (activeEngineMode === 'hosted' && browserSupported) ||
    (activeEngineMode === 'browser' && effectiveHostedConfigured && hostedRecorderSupported);

  const supported =
    (effectiveHostedConfigured && hostedRecorderSupported) || browserSupported;

  const clearPendingAudio = useCallback(() => {
    pendingRecRef.current = null;
    if (mountedRef.current) {
      setPendingMeta(null);
    }
    void clearPersistedPendingVoiceRecording();
  }, []);

  const storePendingAudio = useCallback((rec: PendingVoiceRecording) => {
    pendingRecRef.current = rec;
    if (mountedRef.current) {
      setPendingMeta({
        id: rec.id,
        durationSec: rec.durationSec,
        errorKind: rec.errorKind,
        createdAt: rec.createdAt,
      });
    }
    void persistPendingVoiceRecording(rec);
  }, []);

  // Restore any unexpired failed recording from IndexedDB on mount.
  useEffect(() => {
    let active = true;
    void loadPersistedPendingVoiceRecording().then((rec) => {
      if (!active || !mountedRef.current || !rec || pendingRecRef.current) return;
      pendingRecRef.current = rec;
      setPendingMeta({
        id: rec.id,
        durationSec: rec.durationSec,
        errorKind: rec.errorKind,
        createdAt: rec.createdAt,
      });
      setErrorKind(rec.errorKind);
    });
    return () => {
      active = false;
    };
  }, []);

  const clearTailTimer = useCallback(() => {
    if (tailTimerRef.current !== null) {
      window.clearTimeout(tailTimerRef.current);
      tailTimerRef.current = null;
    }
  }, []);

  const cleanupMedia = useCallback(() => {
    clearTailTimer();
    const brec = browserRecRef.current;
    browserRecRef.current = null;
    if (brec) {
      try {
        brec.abort();
      } catch {
        // Ignore browser SpeechRecognition abort errors.
      }
    }
    const rec = recorderRef.current;
    recorderRef.current = null;
    if (rec && rec.state !== 'inactive') {
      try {
        rec.stop();
      } catch {
        // Ignore stop errors during cleanup.
      }
    }
    const stream = streamRef.current;
    streamRef.current = null;
    if (stream) {
      for (const track of stream.getTracks()) {
        try {
          track.stop();
        } catch {
          // Ignore track stop errors.
        }
      }
    }
  }, [clearTailTimer]);

  const cancelBackgroundPolish = useCallback(() => {
    polishGenRef.current += 1;
    polishAbortRef.current?.abort();
    polishAbortRef.current = null;
    if (mountedRef.current) {
      setPolishingInBackground(false);
    }
  }, []);

  const runBackgroundPolish = useCallback(
    (rawText: string, language: WebVoiceLanguage, hotwords: string[]) => {
      const prefs = loadWebVoicePrefs();
      if (!prefs.polishEnabled || !onPolishReplacementRef.current) return;
      polishAbortRef.current?.abort();
      const polishCtrl = new AbortController();
      polishAbortRef.current = polishCtrl;
      polishGenRef.current += 1;
      const polishGen = polishGenRef.current;
      setPolishingInBackground(true);

      void (async () => {
        try {
          const polished = await polishVoiceTranscript(rawText, {
            language,
            hotwords,
            signal: polishCtrl.signal,
          });
          if (polishCtrl.signal.aborted || !mountedRef.current || polishGenRef.current !== polishGen) {
            return;
          }
          const trimmed = (polished.text || '').trim();
          if (trimmed && trimmed !== rawText) {
            onPolishReplacementRef.current?.(rawText, trimmed);
          }
        } catch {
          if (polishCtrl.signal.aborted || !mountedRef.current || polishGenRef.current !== polishGen) {
            return;
          }
          setNotice('polish_fallback');
        } finally {
          if (polishAbortRef.current === polishCtrl) {
            polishAbortRef.current = null;
          }
          if (mountedRef.current && polishGenRef.current === polishGen) {
            setPolishingInBackground(false);
          }
        }
      })();
    },
    [],
  );

  const transcribeWavBlob = useCallback(
    async (
      blob: Blob,
      filename: string,
      durationSec: number,
      language: WebVoiceLanguage,
      hotwords: string[],
      sid: number,
    ) => {
      setState('transcribing');
      setErrorKind(null);
      setBackupPeerName('');
      const ctrl = new AbortController();
      abortRef.current = ctrl;

      try {
        const res = await transcribeVoiceAudio(blob, {
          filename,
          language,
          hotwords,
          signal: ctrl.signal,
        });
        if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;

        const rawText = (res.text || '').trim();
        if (!rawText) {
          setState('idle');
          storePendingAudio({
            id: `rec_${Date.now()}`,
            blob,
            filename,
            durationSec,
            language,
            hotwords,
            createdAt: Date.now(),
            errorKind: 'no_speech',
          });
          setErrorKind('no_speech');
          return;
        }

        // Transcription succeeded: immediately clean up any retained audio so storage never leaks.
        clearPendingAudio();
        setHostedTemporarilyDown(false);
        setState('idle');
        setIsCancelPending(false);
        if (res.fallbackUsed && res.routePeerName) {
          setBackupPeerName(res.routePeerName);
          setNotice('backup_host_fallback');
        } else {
          setNotice('');
        }
        onTranscriptRef.current(rawText);
        runBackgroundPolish(rawText, language, hotwords);
      } catch (err) {
        if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;
        setState('idle');
        if (err instanceof Error && err.message === 'unauthorized') {
          return;
        }
        const kind = classifyVoiceASRError(err);
        if (isOfflineOrTimeoutVoiceError(kind)) {
          setHostedTemporarilyDown(true);
        }
        storePendingAudio({
          id: `rec_${Date.now()}`,
          blob,
          filename,
          durationSec,
          language,
          hotwords,
          createdAt: Date.now(),
          errorKind: kind,
        });
        setErrorKind(kind);
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
        }
      }
    },
    [clearPendingAudio, runBackgroundPolish, storePendingAudio],
  );

  const cancel = useCallback(() => {
    sessionIdRef.current += 1;
    cancelledRef.current = true;
    stopRequestedRef.current = false;
    abortRef.current?.abort();
    abortRef.current = null;
    cancelBackgroundPolish();
    chunksRef.current = [];
    cleanupMedia();
    if (mountedRef.current) {
      setState('idle');
      setIsCancelPending(false);
      // Keep any previously saved failed recording untouched unless user explicitly discards it.
      if (!pendingRecRef.current) {
        setErrorKind(null);
        setNotice('');
      }
    }
  }, [cancelBackgroundPolish, cleanupMedia]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      cancelledRef.current = true;
      abortRef.current?.abort();
      polishAbortRef.current?.abort();
      cleanupMedia();
    };
  }, [cleanupMedia]);

  useEffect(() => {
    if (!enabled && state !== 'idle') {
      cancel();
    }
  }, [enabled, state, cancel]);

  const stopRecorderAfterTail = useCallback(
    (rec: MediaRecorder, sid: number) => {
      clearTailTimer();
      tailTimerRef.current = window.setTimeout(() => {
        tailTimerRef.current = null;
        if (sessionIdRef.current !== sid || cancelledRef.current) return;
        if (rec.state === 'recording') {
          try {
            rec.requestData();
          } catch {
            // Ignore requestData errors on browsers that flush automatically on stop.
          }
          try {
            rec.stop();
          } catch {
            cleanupMedia();
            if (mountedRef.current) setState('idle');
          }
        }
      }, WEB_TAIL_FLUSH_MS);
    },
    [cleanupMedia, clearTailTimer],
  );

  const start = useCallback(
    async (mode: WebVoiceRecordingMode = 'locked') => {
      if (!enabled || !supported || stateRef.current !== 'idle') return;
      sessionIdRef.current += 1;
      const sid = sessionIdRef.current;
      cancelledRef.current = false;
      stopRequestedRef.current = false;
      chunksRef.current = [];
      recordStartedAtRef.current = Date.now();
      setRecordingModeState(mode);
      setIsCancelPending(false);
      setErrorKind(null);
      setBackupPeerName('');
      setState('recording');

      const useBrowserSpeech = activeEngineMode === 'browser';
      if (useBrowserSpeech) {
        const isAutoOfflineFallback =
          engineOverride !== 'browser' && (hostOffline || hostedTemporarilyDown || !hostedAsrAvailable);
        setNotice(isAutoOfflineFallback && effectiveHostedConfigured ? 'host_offline_fallback' : '');
        const brec = createBrowserSpeechRecognition();
        if (!brec) {
          setState('idle');
          setErrorKind('generic');
          return;
        }
        const prefs = loadWebVoicePrefs();
        brec.lang = prefs.language === 'zh' ? 'zh-CN' : prefs.language === 'en' ? 'en-US' : (navigator.language || 'zh-CN');
        brec.continuous = true;
        brec.interimResults = true;
        browserTranscriptRef.current = '';
        browserRecRef.current = brec;
        brec.onresult = (ev) => {
          let combined = '';
          for (let i = 0; i < ev.results.length; i += 1) {
            const seg = ev.results[i]?.[0]?.transcript || '';
            if (seg) combined += seg;
          }
          browserTranscriptRef.current = combined.trim();
        };
        brec.onerror = (ev) => {
          if (!mountedRef.current || sessionIdRef.current !== sid) return;
          browserRecRef.current = null;
          setState('idle');
          setErrorKind(ev.error === 'not-allowed' ? 'permission' : ev.error === 'no-speech' ? 'no_speech' : 'generic');
        };
        brec.onend = () => {
          if (!mountedRef.current || sessionIdRef.current !== sid) return;
          browserRecRef.current = null;
          const text = browserTranscriptRef.current.trim();
          browserTranscriptRef.current = '';
          if (cancelledRef.current) {
            setState('idle');
            return;
          }
          setState('idle');
          setIsCancelPending(false);
          if (!text) {
            setErrorKind('no_speech');
            return;
          }
          clearPendingAudio();
          onTranscriptRef.current(text);
          const mergedHotwords = mergeVoiceHotwords(
            parseVoiceVocabularyTerms(prefs.customVocabularyRaw),
            hotwordsRef.current,
          );
          runBackgroundPolish(text, prefs.language, mergedHotwords);
        };
        try {
          brec.start();
        } catch {
          browserRecRef.current = null;
          setState('idle');
          setErrorKind('permission');
        }
        return;
      }

      setNotice('');
      let stream: MediaStream;
      try {
        stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      } catch (e) {
        if (!mountedRef.current || sessionIdRef.current !== sid) return;
        setState('idle');
        setErrorKind(classifyVoiceASRError(e));
        return;
      }

      if (!mountedRef.current || sessionIdRef.current !== sid || cancelledRef.current) {
        for (const t of stream.getTracks()) t.stop();
        return;
      }

      // Starting a fresh hosted recording replaces any stale failed recording.
      clearPendingAudio();
      streamRef.current = stream;
      const mimeType = pickRecorderMimeType();
      let recorder: MediaRecorder;
      try {
        recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
      } catch (e) {
        cleanupMedia();
        setState('idle');
        setErrorKind(classifyVoiceASRError(e));
        return;
      }

      recorderRef.current = recorder;
      recorder.ondataavailable = (ev) => {
        if (ev.data && ev.data.size > 0) {
          chunksRef.current.push(ev.data);
        }
      };
      recorder.onerror = () => {
        if (!mountedRef.current || sessionIdRef.current !== sid) return;
        cleanupMedia();
        setState('idle');
        setErrorKind('permission');
      };
      recorder.onstop = () => {
        clearTailTimer();
        const streamNow = streamRef.current;
        streamRef.current = null;
        if (streamNow) {
          for (const t of streamNow.getTracks()) {
            try {
              t.stop();
            } catch {}
          }
        }
        recorderRef.current = null;

        if (cancelledRef.current || !mountedRef.current || sessionIdRef.current !== sid) {
          chunksRef.current = [];
          return;
        }

        const rawBlob = new Blob(chunksRef.current, {
          type: recorder.mimeType || mimeType || 'audio/webm',
        });
        chunksRef.current = [];
        if (rawBlob.size === 0) {
          setState('idle');
          setErrorKind('no_speech');
          return;
        }

        const elapsedSec = Math.max(0.5, (Date.now() - recordStartedAtRef.current) / 1000);
        setState('transcribing');

        void (async () => {
          const prefs = loadWebVoicePrefs();
          const mergedHotwords = mergeVoiceHotwords(
            parseVoiceVocabularyTerms(prefs.customVocabularyRaw),
            hotwordsRef.current,
          );
          const { blob, filename } = await blobToWav16kHz(rawBlob);
          if (!mountedRef.current || sessionIdRef.current !== sid || cancelledRef.current) return;
          const durationSec = estimateWavDurationSec(blob, elapsedSec);
          await transcribeWavBlob(blob, filename, durationSec, prefs.language, mergedHotwords, sid);
        })();
      };

      try {
        recorder.start(WEB_RECORDER_TIMESLICE_MS);
        setState('recording');
        if (stopRequestedRef.current) {
          stopRequestedRef.current = false;
          stopRecorderAfterTail(recorder, sid);
        }
      } catch (e) {
        cleanupMedia();
        setState('idle');
        setErrorKind(classifyVoiceASRError(e));
      }
    },
    [
      activeEngineMode,
      cleanupMedia,
      clearPendingAudio,
      clearTailTimer,
      effectiveHostedConfigured,
      enabled,
      engineOverride,
      hostOffline,
      hostedAsrAvailable,
      hostedTemporarilyDown,
      runBackgroundPolish,
      stopRecorderAfterTail,
      supported,
      transcribeWavBlob,
    ],
  );

  const retryPending = useCallback(async () => {
    const rec = pendingRecRef.current;
    if (!rec || stateRef.current !== 'idle') return;
    sessionIdRef.current += 1;
    const sid = sessionIdRef.current;
    cancelledRef.current = false;
    await transcribeWavBlob(rec.blob, rec.filename, rec.durationSec, rec.language, rec.hotwords, sid);
  }, [transcribeWavBlob]);

  const switchEngine = useCallback(async () => {
    if (stateRef.current !== 'idle' || !canSwitchEngine) return;
    if (activeEngineMode === 'hosted' && browserSupported) {
      setEngineOverride('browser');
      setErrorKind(null);
      setNotice('switched_to_system');
      return;
    }
    if (activeEngineMode === 'browser' && effectiveHostedConfigured && hostedRecorderSupported) {
      setEngineOverride('hosted');
      setHostedTemporarilyDown(false);
      setNotice('');
      if (pendingRecRef.current) {
        const rec = pendingRecRef.current;
        sessionIdRef.current += 1;
        const sid = sessionIdRef.current;
        cancelledRef.current = false;
        await transcribeWavBlob(rec.blob, rec.filename, rec.durationSec, rec.language, rec.hotwords, sid);
      }
    }
  }, [
    activeEngineMode,
    browserSupported,
    canSwitchEngine,
    effectiveHostedConfigured,
    hostedRecorderSupported,
    transcribeWavBlob,
  ]);

  const discardPending = useCallback(() => {
    clearPendingAudio();
    setErrorKind(null);
    setNotice('');
    setBackupPeerName('');
  }, [clearPendingAudio]);

  const stop = useCallback(() => {
    const brec = browserRecRef.current;
    if (brec) {
      setState('transcribing');
      try {
        brec.stop();
      } catch {
        cleanupMedia();
        setState('idle');
      }
      return;
    }
    const rec = recorderRef.current;
    if (rec && rec.state === 'recording') {
      setState('transcribing');
      stopRecorderAfterTail(rec, sessionIdRef.current);
    } else if (stateRef.current === 'recording') {
      // User released while getUserMedia() is still opening: defer stop cleanly instead of dropping.
      stopRequestedRef.current = true;
    }
  }, [cleanupMedia, stopRecorderAfterTail]);

  const setRecordingMode = useCallback((mode: WebVoiceRecordingMode) => {
    setRecordingModeState(mode);
    if (mode === 'locked') {
      setIsCancelPending(false);
    }
  }, []);

  const setCancelPending = useCallback((pending: boolean) => {
    setIsCancelPending(pending);
  }, []);

  const dismissError = useCallback(() => {
    clearPendingAudio();
    setErrorKind(null);
    setNotice('');
    setBackupPeerName('');
  }, [clearPendingAudio]);

  return {
    state,
    recordingMode,
    activeEngineMode,
    canSwitchEngine,
    isCancelPending,
    polishingInBackground,
    errorKind,
    notice,
    backupPeerName,
    pendingRecording: pendingMeta,
    supported,
    start,
    stop,
    cancel,
    cancelBackgroundPolish,
    retryPending,
    switchEngine,
    discardPending,
    setRecordingMode,
    setCancelPending,
    dismissError,
  };
}
