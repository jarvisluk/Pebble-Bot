import { useCallback, useEffect, useRef, useState } from 'react';
import { polishVoiceTranscript, transcribeVoiceAudio } from '../lib/apiExtra';
import {
  blobToWav16kHz,
  loadWebVoicePrefs,
  mergeVoiceHotwords,
  parseVoiceVocabularyTerms,
} from '../lib/voiceAudio';

export type WebVoiceState = 'idle' | 'recording' | 'transcribing' | 'polishing';

interface UseWebVoiceInputOptions {
  enabled: boolean;
  contextualHotwords: string[];
  onTranscript: (text: string) => void;
  permissionErrorText: string;
  noSpeechText: string;
}

export interface WebVoiceController {
  state: WebVoiceState;
  error: string;
  notice: string;
  supported: boolean;
  start: () => Promise<void>;
  stop: () => void;
  cancel: () => void;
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
  contextualHotwords,
  onTranscript,
  permissionErrorText,
  noSpeechText,
}: UseWebVoiceInputOptions): WebVoiceController {
  const [state, setState] = useState<WebVoiceState>('idle');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const recorderRef = useRef<MediaRecorder | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const cancelledRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const sessionIdRef = useRef(0);
  const mountedRef = useRef(true);

  const onTranscriptRef = useRef(onTranscript);
  onTranscriptRef.current = onTranscript;
  const hotwordsRef = useRef(contextualHotwords);
  hotwordsRef.current = contextualHotwords;
  const noSpeechRef = useRef(noSpeechText);
  noSpeechRef.current = noSpeechText;

  const supported =
    typeof navigator !== 'undefined' &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof MediaRecorder !== 'undefined';

  const cleanupMedia = useCallback(() => {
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
  }, []);

  const cancel = useCallback(() => {
    sessionIdRef.current += 1;
    cancelledRef.current = true;
    abortRef.current?.abort();
    abortRef.current = null;
    chunksRef.current = [];
    cleanupMedia();
    if (mountedRef.current) {
      setState('idle');
      setError('');
      setNotice('');
    }
  }, [cleanupMedia]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      cancelledRef.current = true;
      abortRef.current?.abort();
      cleanupMedia();
    };
  }, [cleanupMedia]);

  useEffect(() => {
    if (!enabled && state !== 'idle') {
      cancel();
    }
  }, [enabled, state, cancel]);

  const start = useCallback(async () => {
    if (!enabled || !supported || state !== 'idle') return;
    sessionIdRef.current += 1;
    const sid = sessionIdRef.current;
    cancelledRef.current = false;
    chunksRef.current = [];
    setError('');
    setNotice('');

    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch (e) {
      if (!mountedRef.current || sessionIdRef.current !== sid) return;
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

          let finalText = (res.text || '').trim();
          if (!finalText) {
            setState('idle');
            setError(noSpeechRef.current);
            return;
          }

          if (prefs.polishEnabled) {
            setState('polishing');
            try {
              const polished = await polishVoiceTranscript(finalText, {
                language: prefs.language,
                hotwords: mergedHotwords,
              });
              if (ctrl.signal.aborted || !mountedRef.current || sessionIdRef.current !== sid) return;
              const trimmed = (polished.text || '').trim();
              if (trimmed) finalText = trimmed;
            } catch {
              if (!mountedRef.current || sessionIdRef.current !== sid) return;
              setNotice('polish_fallback');
            }
          }

          setState('idle');
          onTranscriptRef.current(finalText);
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
      recorder.start();
      setState('recording');
    } catch (e) {
      cleanupMedia();
      setError(e instanceof Error && e.message ? e.message : permissionErrorText);
    }
  }, [cleanupMedia, enabled, permissionErrorText, state, supported]);

  const stop = useCallback(() => {
    const rec = recorderRef.current;
    if (rec && rec.state === 'recording') {
      try {
        rec.stop();
      } catch {
        cleanupMedia();
        setState('idle');
      }
    }
  }, [cleanupMedia]);

  const dismissError = useCallback(() => {
    setError('');
    setNotice('');
  }, []);

  return { state, error, notice, supported, start, stop, cancel, dismissError };
}
