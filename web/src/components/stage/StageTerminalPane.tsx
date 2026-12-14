import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import type { ResolvedLang, TerminalSession, TerminalTarget } from '../../types';
import { handbackTerminal, terminalWSUrl } from '../../lib/api';
import { translate } from '../../lib/i18n';

interface StageTerminalPaneProps {
  terminalId: string;
  session?: TerminalSession;
  targets?: TerminalTarget[];
  switchingTarget?: boolean;
  onSelectTarget?: (nextTarget: string) => void;
  active: boolean;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
}

function decodeBase64Bytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
}

function readTerminalTheme() {
  const cs = getComputedStyle(document.documentElement);
  const bg = cs.getPropertyValue('--stage').trim() || undefined;
  const fg = cs.getPropertyValue('--stage-text').trim() || undefined;
  const cursor = cs.getPropertyValue('--stage-ok').trim() || fg;
  const selection = cs.getPropertyValue('--s3').trim() || undefined;
  return {
    background: bg,
    foreground: fg,
    cursor,
    selectionBackground: selection,
  };
}

export const StageTerminalPane: React.FC<StageTerminalPaneProps> = ({
  terminalId,
  session,
  targets = [],
  switchingTarget = false,
  onSelectTarget,
  active,
  lang,
  onToast,
}) => {
  const t = useCallback(
    (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars),
    [lang]
  );
  const hostRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const [connState, setConnState] = useState<'connecting' | 'open' | 'closed'>('connecting');
  const [exitCode, setExitCode] = useState<number | null>(
    session?.status === 'exited' ? (session.exitCode ?? 0) : null
  );
  const [handingBack, setHandingBack] = useState(false);
  const [reconnectSeq, setReconnectSeq] = useState(0);

  const sendFrame = useCallback((payload: Record<string, unknown>) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload));
    }
  }, []);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const monoFont =
      getComputedStyle(document.documentElement).getPropertyValue('--mono').trim() ||
      'ui-monospace, monospace';
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: monoFont,
      fontSize: 13,
      lineHeight: 1.4,
      scrollback: 3000,
      theme: readTerminalTheme(),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();
    termRef.current = term;
    fitRef.current = fit;

    const dataSub = term.onData((data) => {
      sendFrame({ type: 'input', data });
    });

    const ro = new ResizeObserver(() => {
      if (!hostRef.current || hostRef.current.clientWidth === 0) return;
      try {
        fit.fit();
        sendFrame({ type: 'resize', cols: term.cols, rows: term.rows });
      } catch {}
    });
    ro.observe(host);

    return () => {
      ro.disconnect();
      dataSub.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, [terminalId, sendFrame]);

  useEffect(() => {
    if (!terminalId) return;
    setConnState('connecting');
    const ws = new WebSocket(terminalWSUrl(terminalId));
    wsRef.current = ws;

    ws.onopen = () => {
      setConnState('open');
      const term = termRef.current;
      const fit = fitRef.current;
      if (term && fit) {
        try {
          fit.fit();
        } catch {}
        ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
      }
    };

    ws.onmessage = (ev) => {
      if (typeof ev.data !== 'string') return;
      try {
        const msg = JSON.parse(ev.data) as { type?: string; data?: string; exitCode?: number };
        if (msg.type === 'output' && msg.data) {
          termRef.current?.write(decodeBase64Bytes(msg.data));
        } else if (msg.type === 'exit') {
          setExitCode(typeof msg.exitCode === 'number' ? msg.exitCode : 0);
        }
      } catch {}
    };

    ws.onclose = () => {
      if (wsRef.current === ws) {
        wsRef.current = null;
        setConnState('closed');
      }
    };

    return () => {
      if (wsRef.current === ws) wsRef.current = null;
      ws.close();
    };
  }, [terminalId, reconnectSeq]);

  useEffect(() => {
    if (!active) {
      termRef.current?.blur();
      return;
    }
    const id = window.requestAnimationFrame(() => {
      const fit = fitRef.current;
      const term = termRef.current;
      if (fit && term) {
        try {
          fit.fit();
          sendFrame({ type: 'resize', cols: term.cols, rows: term.rows });
          const isCoarse =
            typeof window !== 'undefined' &&
            typeof window.matchMedia === 'function' &&
            window.matchMedia('(pointer: coarse)').matches;
          if (!isCoarse) {
            term.focus();
          }
        } catch {}
      }
    });
    return () => window.cancelAnimationFrame(id);
  }, [active, sendFrame]);

  const handleHandback = async () => {
    if (handingBack) return;
    setHandingBack(true);
    try {
      const selection = termRef.current?.getSelection() || '';
      await handbackTerminal(terminalId, selection ? { selection } : {});
      onToast(t('terminalHandbackDone'));
    } catch (e) {
      onToast(e instanceof Error ? e.message : String(e));
    } finally {
      setHandingBack(false);
    }
  };

  const handleClear = () => {
    termRef.current?.clear();
    sendFrame({ type: 'clear' });
    termRef.current?.focus();
  };

  const sendKey = (seq: string) => {
    sendFrame({ type: 'input', data: seq });
    termRef.current?.focus();
  };

  const currentTarget = session?.target || 'local';
  const targetOptions: TerminalTarget[] = (() => {
    const base =
      targets.length > 0
        ? targets
        : [{ id: 'local', name: session?.targetName || t('terminalTargetLocal'), local: true, online: true }];
    if (base.some((item) => item.id === currentTarget)) {
      return base;
    }
    return [
      ...base,
      {
        id: currentTarget,
        name: session?.targetName || currentTarget,
        local: currentTarget === 'local',
        online: true,
      },
    ];
  })();
  const cwdText = session?.cwd || '';
  const isRunning = exitCode === null && connState !== 'closed';

  return (
    <div className="stage-term-pane">
      <div className="stage-term-bar">
        <div className="stage-term-meta">
          <span className={`stage-term-dot${isRunning ? ' live' : ''}`} aria-hidden="true" />
          <select
            className="stage-term-target"
            aria-label={t('terminalTargetLabel')}
            title={t('terminalTargetLabel')}
            value={currentTarget}
            disabled={switchingTarget || !onSelectTarget || targetOptions.length <= 1}
            onChange={(e) => {
              const next = e.target.value;
              if (next && next !== currentTarget) {
                onSelectTarget?.(next);
              }
            }}
          >
            {targetOptions.map((item) => (
              <option key={item.id} value={item.id}>
                {item.local ? `${item.name} (${t('terminalTargetLocal')})` : item.name}
              </option>
            ))}
          </select>
          {switchingTarget ? (
            <span className="stage-term-cwd">{t('terminalSwitchingTarget')}</span>
          ) : (
            cwdText && (
              <span className="stage-term-cwd" title={cwdText}>
                {cwdText}
              </span>
            )
          )}
          {exitCode !== null && (
            <span className="stage-term-exit">{t('terminalExited', { code: exitCode })}</span>
          )}
        </div>
        <div className="stage-term-actions">
          {connState === 'closed' && exitCode === null && (
            <button
              type="button"
              className="stage-term-btn"
              onClick={() => setReconnectSeq((n) => n + 1)}
            >
              {t('terminalReconnect')}
            </button>
          )}
          <button
            type="button"
            className="stage-term-btn"
            disabled={handingBack}
            title={t('terminalHandbackHint')}
            aria-label={t('terminalHandbackHint')}
            onClick={() => void handleHandback()}
          >
            {t('terminalHandback')}
          </button>
          <button
            type="button"
            className="stage-term-icon"
            title={t('terminalClear')}
            aria-label={t('terminalClear')}
            onClick={handleClear}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6" />
            </svg>
          </button>
        </div>
      </div>

      <div className="stage-term-canvas" ref={hostRef} />

      <div className="stage-term-keys" role="toolbar" aria-label={t('stageTerminalTab')}>
        <button type="button" className="stage-term-key" onClick={() => sendKey('\x03')}>Ctrl+C</button>
        <button type="button" className="stage-term-key" onClick={() => sendKey('\t')}>Tab</button>
        <button type="button" className="stage-term-key" onClick={() => sendKey('\x1b')}>Esc</button>
        <button type="button" className="stage-term-key" onClick={() => sendKey('\x1b[A')} aria-label="Up">↑</button>
        <button type="button" className="stage-term-key" onClick={() => sendKey('\x1b[B')} aria-label="Down">↓</button>
      </div>
    </div>
  );
};
