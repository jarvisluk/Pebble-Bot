import React, { Suspense, lazy, useEffect, useState } from 'react';
import ReactDOM from 'react-dom/client';
import './styles/app.css';
import App from './App';
import { ErrorBoundary } from './components/ErrorBoundary';
import { diagLogger } from './lib/diagnosticsLogger';
import { ensureI18nNamespaces, ensureLocaleLoaded, resolveLang } from './lib/i18n';

const DesktopSetup = lazy(() =>
  Promise.all([import('./components/DesktopSetup'), ensureI18nNamespaces(['desktop', 'cluster'])]).then(([m]) => m),
);
const WinWindowControls = lazy(() =>
  import('./components/WinWindowControls').then((m) => ({ default: m.WinWindowControls })),
);

function shouldLoadWinWindowControls(): boolean {
  if (typeof window === 'undefined' || typeof navigator === 'undefined') return false;
  if (typeof document !== 'undefined' && document.documentElement.classList.contains('win-app')) {
    return true;
  }
  const w = window as unknown as {
    __pebbleWinShell?: boolean;
    _wails?: unknown;
    chrome?: { webview?: unknown };
  };
  const isMobile = /iPhone|iPad|iPod|Android|Mobile/i.test(navigator.userAgent);
  const isWinOS = /Win/i.test(navigator.platform) || /Windows/i.test(navigator.userAgent);
  return !isMobile && isWinOS && Boolean(w.__pebbleWinShell || w._wails || w.chrome?.webview);
}

const WinShellChromeHost: React.FC = () => {
  const [enabled, setEnabled] = useState<boolean>(() => shouldLoadWinWindowControls());

  useEffect(() => {
    if (enabled || typeof document === 'undefined') return;
    const root = document.documentElement;
    const sync = () => {
      if (shouldLoadWinWindowControls()) setEnabled(true);
    };
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  }, [enabled]);

  if (!enabled) return null;
  return (
    <Suspense fallback={null}>
      <WinWindowControls />
    </Suspense>
  );
};

function summarizeStack(stack?: string): string {
  if (!stack) return '';
  return stack
    .split('\n')
    .slice(0, 6)
    .map((line) => line.trim())
    .filter(Boolean)
    .join(' | ')
    .slice(0, 500);
}

window.addEventListener('error', (event: ErrorEvent) => {
  const err = event.error instanceof Error ? event.error : null;
  const msg = event.message || err?.message || 'Uncaught window error';
  const fields: Record<string, string> = {};
  if (event.filename) fields.file = `${event.filename}:${event.lineno || 0}:${event.colno || 0}`;
  const stack = summarizeStack(err?.stack);
  if (stack) fields.stack = stack;
  diagLogger.log('error', 'crash', msg, fields);
});

window.addEventListener('unhandledrejection', (event: PromiseRejectionEvent) => {
  const reason = event.reason;
  const err = reason instanceof Error ? reason : null;
  const msg = err ? `${err.name}: ${err.message}` : String(reason ?? 'Unhandled promise rejection');
  const fields: Record<string, string> = {};
  const stack = summarizeStack(err?.stack);
  if (stack) fields.stack = stack;
  diagLogger.log('error', 'crash', `Unhandled rejection: ${msg}`, fields);
});

const isDesktopSetup =
  window.location.pathname === '/desktop-setup' ||
  new URLSearchParams(window.location.search).get('view') === 'desktop-setup';

const root = ReactDOM.createRoot(document.getElementById('root')!);

function renderApp() {
  root.render(
    <React.StrictMode>
      <ErrorBoundary>
        {isDesktopSetup ? (
          <Suspense fallback={null}>
            <DesktopSetup />
          </Suspense>
        ) : (
          <App />
        )}
        <WinShellChromeHost />
      </ErrorBoundary>
    </React.StrictMode>,
  );
}

void ensureLocaleLoaded(resolveLang()).then(renderApp, renderApp);
