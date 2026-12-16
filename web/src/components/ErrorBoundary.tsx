import React from 'react';
import { diagLogger } from '../lib/diagnosticsLogger';
import { resolveLang, translate } from '../lib/i18n';

interface ErrorBoundaryProps {
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  hasError: boolean;
  message: string;
}

export class ErrorBoundary extends React.Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = { hasError: false, message: '' };
  }

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return {
      hasError: true,
      message: error?.message || String(error || ''),
    };
  }

  componentDidCatch(error: Error, info: React.ErrorInfo): void {
    const stack = (error?.stack || '')
      .split('\n')
      .slice(0, 8)
      .join(' | ')
      .slice(0, 600);
    const componentStack = (info?.componentStack || '')
      .trim()
      .split('\n')
      .slice(0, 8)
      .join(' | ')
      .slice(0, 600);
    const fields: Record<string, string> = {};
    if (error?.name) fields.name = error.name;
    if (stack) fields.stack = stack;
    if (componentStack) fields.componentStack = componentStack;
    diagLogger.log('error', 'crash', `React render error: ${error?.message || String(error)}`, fields);
    void diagLogger.flushNow(false);
  }

  render(): React.ReactNode {
    if (!this.state.hasError) {
      return this.props.children;
    }
    const lang = resolveLang();
    const t = (key: string) => translate(lang, key);
    return (
      <div className="dlg-wrap open" role="dialog" aria-modal="true" aria-labelledby="errorBoundaryTitle">
        <div className="dlg">
          <div className="dlg-h">
            <h3 id="errorBoundaryTitle">{t('failed')}</h3>
          </div>
          <div className="dlg-b">
            <p className="diag-err">{this.state.message || t('opFailed')}</p>
          </div>
          <div className="dlg-f">
            <button type="button" className="btn pri" onClick={() => window.location.reload()}>
              {t('stageBrowserReload')}
            </button>
          </div>
        </div>
      </div>
    );
  }
}
