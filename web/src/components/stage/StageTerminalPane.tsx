import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import type { ResolvedLang, TerminalSession, TerminalTarget } from '../../types';
import { handbackTerminal, terminalWSUrl } from '../../lib/apiStage';
import { translate } from '../../lib/i18n';
import { TerminalWriteBatcher, decodeBase64Bytes } from '../../lib/terminalWriteBatcher';
import { useSoftKeyboard } from '../../hooks/useSoftKeyboard';
import { shouldShowTouchAccessoryBar } from '../../lib/softKeyboard';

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

const IS_APPLE_PLATFORM =
  typeof navigator !== 'undefined' &&
  /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent || '');

function readTerminalTheme() {
  const cs = getComputedStyle(document.documentElement);
  const bg = cs.getPropertyValue('--stage').trim() || undefined;
  const fg = cs.getPropertyValue('--stage-text').trim() || undefined;
  const cursor = cs.getPropertyValue('--stage-ok').trim() || fg;
  const selection = cs.getPropertyValue('--s3').trim() || undefined;
  return { background: bg, foreground: fg, cursor, selectionBackground: selection };
}

async function writeClipboardText(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to execCommand fallback for non-HTTPS / WebView contexts.
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.readOnly = true;
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    ta.style.opacity = '0';
    ta.style.fontSize = '16px';
    document.body.appendChild(ta);
    ta.focus({ preventScroll: true });
    ta.select();
    ta.setSelectionRange(0, text.length);
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

async function readClipboardText(): Promise<{ ok: boolean; text: string }> {
  try {
    if (typeof navigator !== 'undefined' && typeof navigator.clipboard?.readText === 'function') {
      const text = await navigator.clipboard.readText();
      return { ok: true, text };
    }
  } catch {
    return { ok: false, text: '' };
  }
  return { ok: false, text: '' };
}

const StageTerminalPaneInner: React.FC<StageTerminalPaneProps> = ({
  terminalId,
  session,
  targets = [],
  switchingTarget = false,
  onSelectTarget,
  active,
  lang,
  onToast,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const hostRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const softKeyboard = useSoftKeyboard();
  const [termFocused, setTermFocused] = useState(false);
  const writeBatcherRef = useRef<TerminalWriteBatcher | null>(null);
  const lastSizeRef = useRef<{ cols: number; rows: number } | null>(null);
  const lastNativePasteTsRef = useRef(0);
  const pasteFallbackTimerRef = useRef<number | null>(null);

  const [connState, setConnState] = useState<'connecting' | 'open' | 'closed'>('connecting');
  const [exitCode, setExitCode] = useState<number | null>(
    session?.status === 'exited' ? (session.exitCode ?? 0) : null
  );
  const [disconnectReason, setDisconnectReason] = useState<string>(
    session?.status === 'disconnected' ? (session.disconnectReason || 'host_offline') : ''
  );
  const [handingBack, setHandingBack] = useState(false);
  const [reconnectSeq, setReconnectSeq] = useState(0);
  const [hasSelection, setHasSelection] = useState(false);

  const sendFrame = useCallback((payload: Record<string, unknown>) => {
    const ws = wsRef.current;
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload));
    }
  }, []);

  const fitAndResize = useCallback(
    (force = false) => {
      const host = hostRef.current;
      const fit = fitRef.current;
      const term = termRef.current;
      if (!host || !fit || !term || host.clientWidth === 0 || host.clientHeight === 0) return;
      try {
        fit.fit();
        const prev = lastSizeRef.current;
        if (force || !prev || prev.cols !== term.cols || prev.rows !== term.rows) {
          lastSizeRef.current = { cols: term.cols, rows: term.rows };
          sendFrame({ type: 'resize', cols: term.cols, rows: term.rows });
        }
      } catch {
        // Ignore fit errors during transient layout collapse.
      }
    },
    [sendFrame]
  );

  const focusTerminal = useCallback((allowCoarse = false) => {
    const term = termRef.current;
    if (!term) return;
    if (!allowCoarse) {
      const isCoarse =
        typeof window !== 'undefined' &&
        typeof window.matchMedia === 'function' &&
        window.matchMedia('(pointer: coarse)').matches;
      if (isCoarse) return;
    }
    term.focus();
  }, []);

  const copySelection = useCallback(
    async (clearAfter = false) => {
      const term = termRef.current;
      const selection = term?.getSelection() || '';
      if (!selection) {
        onToast(t('terminalCopyEmpty'));
        focusTerminal(false);
        return false;
      }
      const ok = await writeClipboardText(selection);
      if (ok) {
        if (clearAfter) {
          term?.clearSelection();
        }
        onToast(t('copied'));
      } else {
        onToast(t('copyFailed'));
      }
      focusTerminal(false);
      return ok;
    },
    [focusTerminal, onToast, t]
  );

  const pasteFromClipboard = useCallback(
    async (opts?: { silentEmpty?: boolean; silentError?: boolean }) => {
      const term = termRef.current;
      if (!term) return false;
      const res = await readClipboardText();
      if (!res.ok) {
        if (!opts?.silentError) {
          onToast(t('terminalPasteFailed'));
        }
        term.focus();
        return false;
      }
      if (!res.text) {
        if (!opts?.silentEmpty) {
          onToast(t('terminalPasteEmpty'));
        }
        term.focus();
        return false;
      }
      term.paste(res.text);
      term.focus();
      return true;
    },
    [onToast, t]
  );

  const copySelectionRef = useRef(copySelection);
  copySelectionRef.current = copySelection;
  const pasteFromClipboardRef = useRef(pasteFromClipboard);
  pasteFromClipboardRef.current = pasteFromClipboard;

  // Sync exitCode / disconnectReason when switching terminalId or when session updates.
  useEffect(() => {
    if (session?.status === 'disconnected') {
      setExitCode(null);
      setDisconnectReason(session.disconnectReason || 'host_offline');
    } else if (session?.status === 'exited') {
      setDisconnectReason('');
      setExitCode(session.exitCode ?? 0);
    } else {
      setDisconnectReason('');
      setExitCode(null);
    }
  }, [terminalId, session?.status, session?.exitCode, session?.disconnectReason]);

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
    termRef.current = term;
    fitRef.current = fit;
    lastSizeRef.current = null;
    setHasSelection(false);
    fitAndResize(true);

    const dataSub = term.onData((data) => {
      sendFrame({ type: 'input', data });
    });
    const selSub = term.onSelectionChange(() => {
      setHasSelection(term.hasSelection());
    });

    term.attachCustomKeyEventHandler((e: KeyboardEvent) => {
      // Never intercept IME composition keys (CJK input).
      if (e.isComposing || e.keyCode === 229) return true;
      if (e.type !== 'keydown') return true;

      const key = e.key.toLowerCase();
      const isMac = IS_APPLE_PLATFORM;
      const hasMeta = e.metaKey && !e.ctrlKey && !e.altKey;
      const hasCtrl = e.ctrlKey && !e.metaKey && !e.altKey;

      // Copy: Cmd+C (Mac), Ctrl+Shift+C (all), or Ctrl+C when text is selected.
      if ((isMac && hasMeta && !e.shiftKey && key === 'c') || (hasCtrl && e.shiftKey && key === 'c')) {
        if (term.hasSelection()) {
          e.preventDefault();
          void copySelectionRef.current(true);
        }
        return false;
      }
      if (hasCtrl && !e.shiftKey && key === 'c' && term.hasSelection()) {
        e.preventDefault();
        void copySelectionRef.current(true);
        return false;
      }

      // Paste: Ctrl+Shift+V (explicit clipboard read).
      if (hasCtrl && e.shiftKey && key === 'v') {
        e.preventDefault();
        void pasteFromClipboardRef.current({ silentEmpty: true });
        return false;
      }

      // Paste: Cmd+V (Mac) or Ctrl+V (non-Mac).
      // Return false so xterm does not emit raw \x16, allowing the browser's native
      // paste event to fire without permission prompts; if the host WebView (e.g. Wails)
      // does not synthesize a native paste event, fall back to navigator.clipboard.readText().
      if ((isMac && hasMeta && !e.shiftKey && key === 'v') || (!isMac && hasCtrl && !e.shiftKey && key === 'v')) {
        const triggerTs = performance.now();
        if (pasteFallbackTimerRef.current !== null) {
          window.clearTimeout(pasteFallbackTimerRef.current);
        }
        pasteFallbackTimerRef.current = window.setTimeout(() => {
          pasteFallbackTimerRef.current = null;
          if (lastNativePasteTsRef.current < triggerTs) {
            void pasteFromClipboardRef.current({ silentEmpty: true });
          }
        }, 60);
        return false;
      }

      // Clear scrollback: Cmd+K (Mac).
      if (isMac && hasMeta && !e.shiftKey && key === 'k') {
        e.preventDefault();
        writeBatcherRef.current?.reset();
        term.clear();
        sendFrame({ type: 'clear' });
        return false;
      }

      // Select all: Cmd+A (Mac) or Ctrl+Shift+A.
      if ((isMac && hasMeta && !e.shiftKey && key === 'a') || (hasCtrl && e.shiftKey && key === 'a')) {
        e.preventDefault();
        term.selectAll();
        return false;
      }

      return true;
    });

    const onHostPaste = (e: ClipboardEvent) => {
      lastNativePasteTsRef.current = performance.now();
      if (pasteFallbackTimerRef.current !== null) {
        window.clearTimeout(pasteFallbackTimerRef.current);
        pasteFallbackTimerRef.current = null;
      }
      const target = e.target as HTMLElement | null;
      if (!target?.classList?.contains('xterm-helper-textarea')) {
        const text = e.clipboardData?.getData('text/plain') || e.clipboardData?.getData('text') || '';
        if (text) {
          e.preventDefault();
          e.stopPropagation();
          term.paste(text);
        }
      }
    };
    const onTermFocus = () => setTermFocused(true);
    const onTermBlur = () => setTermFocused(false);
    const termTextarea = term.textarea ?? host.querySelector('textarea');
    termTextarea?.addEventListener('focus', onTermFocus);
    termTextarea?.addEventListener('blur', onTermBlur);
    host.addEventListener('paste', onHostPaste, true);

    const onHostContextMenu = (e: MouseEvent) => {
      // Respect TUI mouse reporting unless Shift is held.
      if (term.modes.mouseTrackingMode !== 'none' && !e.shiftKey) return;
      if (term.hasSelection()) {
        e.preventDefault();
        void copySelectionRef.current(true);
        return;
      }
      if (typeof navigator !== 'undefined' && typeof navigator.clipboard?.readText === 'function') {
        e.preventDefault();
        void pasteFromClipboardRef.current({ silentEmpty: true });
      }
    };
    host.addEventListener('contextmenu', onHostContextMenu);

    let resizeRaf = 0;
    const ro = new ResizeObserver(() => {
      if (resizeRaf) return;
      resizeRaf = window.requestAnimationFrame(() => {
        resizeRaf = 0;
        fitAndResize(false);
      });
    });
    ro.observe(host);

    let lastTheme = term.options.theme;
    let themeRaf = 0;
    const mo = new MutationObserver(() => {
      if (themeRaf) return;
      themeRaf = window.requestAnimationFrame(() => {
        themeRaf = 0;
        const nextTheme = readTerminalTheme();
        if (
          !lastTheme ||
          nextTheme.background !== lastTheme.background ||
          nextTheme.foreground !== lastTheme.foreground ||
          nextTheme.cursor !== lastTheme.cursor ||
          nextTheme.selectionBackground !== lastTheme.selectionBackground
        ) {
          lastTheme = nextTheme;
          term.options.theme = nextTheme;
        }
      });
    });
    mo.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'data-theme', 'style'],
    });

    return () => {
      if (resizeRaf) {
        window.cancelAnimationFrame(resizeRaf);
        resizeRaf = 0;
      }
      if (themeRaf) {
        window.cancelAnimationFrame(themeRaf);
        themeRaf = 0;
      }
      if (pasteFallbackTimerRef.current !== null) {
        window.clearTimeout(pasteFallbackTimerRef.current);
        pasteFallbackTimerRef.current = null;
      }
      termTextarea?.removeEventListener('focus', onTermFocus);
      termTextarea?.removeEventListener('blur', onTermBlur);
      setTermFocused(false);
      host.removeEventListener('paste', onHostPaste, true);
      host.removeEventListener('contextmenu', onHostContextMenu);
      ro.disconnect();
      mo.disconnect();
      selSub.dispose();
      dataSub.dispose();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
      lastSizeRef.current = null;
    };
  }, [terminalId, sendFrame, fitAndResize]);

  useEffect(() => {
    if (!terminalId) return;
    setConnState('connecting');
    const ws = new WebSocket(terminalWSUrl(terminalId));
    wsRef.current = ws;
    const batcher = new TerminalWriteBatcher((chunk) => {
      termRef.current?.write(chunk);
    });
    writeBatcherRef.current = batcher;
    ws.onopen = () => {
      setConnState('open');
      lastSizeRef.current = null;
      fitAndResize(true);
    };
    ws.onmessage = (ev) => {
      if (typeof ev.data !== 'string') return;
      try {
        const msg = JSON.parse(ev.data) as {
          type?: string;
          data?: string;
          exitCode?: number;
          reason?: string;
        };
        if (msg.type === 'output' && msg.data) {
          batcher.enqueue(decodeBase64Bytes(msg.data));
        } else if (msg.type === 'disconnected') {
          batcher.flushNow();
          setExitCode(null);
          setDisconnectReason(msg.reason || 'host_offline');
          setConnState('closed');
        } else if (msg.type === 'exit') {
          batcher.flushNow();
          setDisconnectReason('');
          setExitCode(typeof msg.exitCode === 'number' ? msg.exitCode : 0);
        }
      } catch {}
    };
    ws.onclose = () => {
      batcher.flushNow();
      if (wsRef.current === ws) {
        wsRef.current = null;
        setConnState('closed');
      }
    };
    return () => {
      batcher.dispose();
      if (writeBatcherRef.current === batcher) writeBatcherRef.current = null;
      if (wsRef.current === ws) wsRef.current = null;
      ws.close();
    };
  }, [terminalId, reconnectSeq, fitAndResize]);

  useEffect(() => {
    if (!active) {
      setTermFocused(false);
      termRef.current?.blur();
      return;
    }
    const rafId = window.requestAnimationFrame(() => {
      fitAndResize(false);
      focusTerminal(false);
    });
    const settleId = window.setTimeout(() => {
      fitAndResize(false);
    }, 120);
    return () => {
      window.cancelAnimationFrame(rafId);
      window.clearTimeout(settleId);
    };
  }, [active, fitAndResize, focusTerminal]);

  useEffect(() => {
    if (!softKeyboard.pageVisible || !softKeyboard.windowFocused) {
      setTermFocused(false);
      termRef.current?.blur();
    }
  }, [softKeyboard.pageVisible, softKeyboard.windowFocused]);

  const showTouchKeyBar = shouldShowTouchAccessoryBar({
    isCoarsePointer: softKeyboard.isCoarsePointer,
    isActive: active,
    isPageVisible: softKeyboard.pageVisible,
    isSoftKeyboardOpen: softKeyboard.open,
    isInputFocused: termFocused,
  });
  const softKbdStyle = useMemo(
    () => ({ '--soft-kbd-offset': `${softKeyboard.offsetBottom}px` }) as React.CSSProperties,
    [softKeyboard.offsetBottom]
  );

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
      focusTerminal(false);
    }
  };

  const handleClear = () => {
    writeBatcherRef.current?.reset();
    termRef.current?.clear();
    sendFrame({ type: 'clear' });
    termRef.current?.focus();
  };

  const sendKey = (seq: string) => {
    sendFrame({ type: 'input', data: seq });
    termRef.current?.focus();
  };

  const preventFocusSteal = (e: React.MouseEvent) => {
    e.preventDefault();
  };

  const currentTarget = session?.target || targets[0]?.id || '';
  const sessionTargetName = session?.targetName;
  const targetOptions = useMemo<TerminalTarget[]>(() => {
    const base =
      targets.length > 0
        ? targets
        : currentTarget
          ? [{ id: currentTarget, name: sessionTargetName || currentTarget, local: false, online: true }]
          : [];
    if (!currentTarget || base.some((item) => item.id === currentTarget)) {
      return base;
    }
    return [
      ...base,
      { id: currentTarget, name: sessionTargetName || currentTarget, local: false, online: true },
    ];
  }, [currentTarget, sessionTargetName, targets]);
  const cwdText = session?.cwd || '';
  const isDisconnected = Boolean(disconnectReason) || session?.status === 'disconnected';
  const isRunning = exitCode === null && !isDisconnected && connState !== 'closed';
  const disconnectedLabel =
    disconnectReason === 'host_offline' || session?.disconnectReason === 'host_offline'
      ? t('terminalHostOffline')
      : t('terminalDisconnected');

  const handleReconnect = () => {
    if (isDisconnected && currentTarget && onSelectTarget) {
      onSelectTarget(currentTarget);
      return;
    }
    setDisconnectReason('');
    setReconnectSeq((n) => n + 1);
  };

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
                {item.name}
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
          {isDisconnected ? (
            <span className="stage-term-exit">{disconnectedLabel}</span>
          ) : exitCode !== null ? (
            <span className="stage-term-exit">{t('terminalExited', { code: exitCode })}</span>
          ) : connState === 'closed' ? (
            <span className="stage-term-exit">{t('terminalDisconnected')}</span>
          ) : null}
        </div>
        <div className="stage-term-actions">
          {(connState === 'closed' || isDisconnected) && exitCode === null && (
            <button
              type="button"
              className="stage-term-btn"
              onMouseDown={preventFocusSteal}
              onClick={handleReconnect}
            >
              {t('terminalReconnect')}
            </button>
          )}
          <button
            type="button"
            className={`stage-term-icon${hasSelection ? ' is-accent' : ''}`}
            title={t('terminalCopy')}
            aria-label={t('terminalCopy')}
            onMouseDown={preventFocusSteal}
            onClick={() => void copySelection(true)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <rect x="9" y="9" width="13" height="13" rx="2" />
              <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
            </svg>
          </button>
          <button
            type="button"
            className="stage-term-icon"
            title={t('terminalPaste')}
            aria-label={t('terminalPaste')}
            onMouseDown={preventFocusSteal}
            onClick={() => void pasteFromClipboard()}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2" />
              <rect x="8" y="2" width="8" height="4" rx="1" />
            </svg>
          </button>
          <button
            type="button"
            className="stage-term-btn"
            disabled={handingBack}
            title={t('terminalHandbackHint')}
            aria-label={t('terminalHandbackHint')}
            onMouseDown={preventFocusSteal}
            onClick={() => void handleHandback()}
          >
            {t('terminalHandback')}
          </button>
          <button
            type="button"
            className="stage-term-icon"
            title={t('terminalClear')}
            aria-label={t('terminalClear')}
            onMouseDown={preventFocusSteal}
            onClick={handleClear}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6" />
            </svg>
          </button>
        </div>
      </div>

      <div
        className="stage-term-canvas"
        ref={hostRef}
        onClick={(e) => {
          if (e.target === hostRef.current && !termRef.current?.hasSelection()) {
            termRef.current?.focus();
          }
        }}
      />

      {showTouchKeyBar && (
        <div
          className="stage-term-keys is-visible"
          role="toolbar"
          aria-label={t('stageTerminalTab')}
          style={softKbdStyle}
        >
          <button
            type="button"
            className={`stage-term-key${hasSelection ? ' is-accent' : ''}`}
            onMouseDown={preventFocusSteal}
            onClick={() => void copySelection(true)}
          >
            {t('terminalCopy')}
          </button>
          <button
            type="button"
            className="stage-term-key"
            onMouseDown={preventFocusSteal}
            onClick={() => void pasteFromClipboard()}
          >
            {t('terminalPaste')}
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x03')}>
            Ctrl+C
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\t')}>
            Tab
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x1b')}>
            Esc
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x1b[A')} aria-label="Up">
            ↑
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x1b[B')} aria-label="Down">
            ↓
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x1b[D')} aria-label="Left">
            ←
          </button>
          <button type="button" className="stage-term-key" onMouseDown={preventFocusSteal} onClick={() => sendKey('\x1b[C')} aria-label="Right">
            →
          </button>
        </div>
      )}
    </div>
  );
};

export const StageTerminalPane = React.memo(StageTerminalPaneInner);
