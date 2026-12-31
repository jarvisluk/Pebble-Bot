import { useCallback, useEffect, useRef, useState } from 'react';
import { polishVoiceTranscript, transcribeVoiceAudio } from '../lib/apiExtra';
import {
  blobToWav16kHz,
  loadWebVoicePrefs,
  mergeVoiceHotwords,
  parseVoiceVocabularyTerms,
} from '../lib/voiceAudio';

export type WebVoiceState = 'idle' | 'recording' | 'transcribing' | 'polishing';
export type WebVoiceRecordingMode = 'hold' | 'locked';

const WEB_TAIL_FLUSH_MS = 180;
const WEB_RECORDER_TIMESLICE_MS = 250;

interface UseWebVoiceInputOptions {
  enabled: boolean;
  hostedAsrAvailable?: boolean;
  contextualHotwords: string[];
  onTranscript: (text: string) => void;
  onPolishReplacement?: (rawText: string, polishedText: string) => void;
  permissionErrorText: string;
  noSpeechText: string;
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
  isCancelPending: boolean;
  polishingInBackground: boolean;
  error: string;
  notice: string;
  supported: boolean;
  start: (mode?: WebVoiceRecordingMode) => Promise<void>;
  stop: () => void;
  cancel: () => void;
  cancelBackgroundPolish: () => void;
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
  contextualHotwords,
  onTranscript,
  onPolishReplacement,
  permissionErrorText,
  noSpeechText,
}: UseWebVoiceInputOptions): WebVoiceController {
  const [state, setState] = useState<WebVoiceState>('idle');
  const [recordingMode, setRecordingModeState] = useState<WebVoiceRecordingMode>('locked');
  const [isCancelPending, setIsCancelPending] = useState(false);
  const [polishingInBackground, setPolishingInBackground] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const stateRef = useRef<WebVoiceState>('idle');
  stateRef.current = state;

  const recorderRef = useRef<MediaRecorder | null>(null);
  const browserRecRef = useRef<BrowserSpeechRecognitionLike | null>(null);
  const browserTranscriptRef = useRef('');
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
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
  const noSpeechRef = useRef(noSpeechText);
  noSpeechRef.current = noSpeechText;

  const hostedRecorderSupported =
    typeof navigator !== 'undefined' &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof MediaRecorder !== 'undefined';
  const supported = (hostedAsrAvailable && hostedRecorderSupported) || isBrowserSpeechRecognitionSupported();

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
      setError('');
      setNotice('');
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
      setRecordingModeState(mode);
      setIsCancelPending(false);
      setError('');
      setNotice('');
      setState('recording');

      // Seamless fallback to browser system speech recognition when primary ASR host is offline.
      if (!hostedAsrAvailable) {
        const brec = createBrowserSpeechRecognition();
        if (!brec) {
          setState('idle');
          setError(noSpeechRef.current);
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
          setError(ev.error === 'not-allowed' ? permissionErrorText : noSpeechRef.current);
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
            setError(noSpeechRef.current);
            return;
          }
          onTranscriptRef.current(text);
        };
        try {
          brec.start();
        } catch {
          browserRecRef.current = null;
          setState('idle');
          setError(permissionErrorText);
        }
        return;
      }

      let stream: MediaStream;
      try {
        stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      } catch (e) {
        if (!mountedRef.current || sessionIdRef.current !== sid) return;
        setState('idle');
        const name = e instanceof Error ? e.name : '';
        if (name === 'NotAllowedError' || name === 'PermissionDeniedError') {
          setError(permissionErrorText);
        } else {
          setError(e instanceof Error && e.message ? e.message : permissionErrorText);
        }
        return;
      }

      if (!mountedRef.current || sessionIdRef.current !== sid || cancelledRef.current) {
        for (const t of stream.getTracks()) t.stop();
        return;
      }

      streamRef.current = stream;
      const mimeType = pickRecorderMimeType();
      let recorder: MediaRecorder;
      try {
        recorder = mimeType ? new MediaRecorder(stream, { mimeType }) : new MediaRecorder(stream);
      } catch (e) {
        cleanupMedia();
        setState('idle');
        setError(e instanceof Error && e.message ? e.message : permissionErrorText);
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
        setError(permissionErrorText);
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
          setError(noSpeechRef.current);
          return;
        }

        setState('transcribing');
        const ctrl = new AbortController();
        abortRef.current = ctrl;

        void (async () => {
          try {
            const prefs = loadWebVoicePrefs();
            const mergedHotwords = mergeVoiceHotwords(
              parseVoiceVocabularyTerms(prefs.customVocabularyRaw),
              hotwordsRef.current,
            );
            const { blob, filename } = await blobToWav16kHz(rawBlob);
            if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;

            const res = await transcribeVoiceAudio(blob, {
              filename,
              language: prefs.language,
              hotwords: mergedHotwords,
              signal: ctrl.signal,
            });
            if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;

            const rawText = (res.text || '').trim();
            if (!rawText) {
              setState('idle');
              setError(noSpeechRef.current);
              return;
            }

            // Insert raw transcript immediately (0ms wait) so user can edit or send right away.
            setState('idle');
            setIsCancelPending(false);
            onTranscriptRef.current(rawText);

            // Run AI polish non-blockingly in the background and backfill smoothly if unchanged.
            if (prefs.polishEnabled && onPolishReplacementRef.current) {
              polishAbortRef.current?.abort();
              const polishCtrl = new AbortController();
              polishAbortRef.current = polishCtrl;
              polishGenRef.current += 1;
              const polishGen = polishGenRef.current;
              setPolishingInBackground(true);

              void (async () => {
                try {
                  const polished = await polishVoiceTranscript(rawText, {
                    language: prefs.language,
                    hotwords: mergedHotwords,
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
            }
          } catch (err) {
            if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;
            setState('idle');
            if (err instanceof Error && err.message !== 'unauthorized') {
              setError(err.message);
            }
          } finally {
            if (abortRef.current === ctrl) {
              abortRef.current = null;
            }
          }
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
        setError(e instanceof Error && e.message ? e.message : permissionErrorText);
      }
    },
    [cleanupMedia, clearTailTimer, enabled, permissionErrorText, stopRecorderAfterTail, supported],
  );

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
  }, [stopRecorderAfterTail]);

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
    setError('');
    setNotice('');
  }, []);

  return {
    state,
    recordingMode,
    isCancelPending,
    polishingInBackground,
    error,
    notice,
    supported,
    start,
    stop,
    cancel,
    cancelBackgroundPolish,
    setRecordingMode,
    setCancelPending,
    dismissError,
  };
}
