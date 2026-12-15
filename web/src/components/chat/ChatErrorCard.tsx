import React, { useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ResolvedLang } from '../../types';
import { parseChatError } from '../../lib/chatError';
import { translate } from '../../lib/i18n';

interface ChatErrorCardProps {
  text: string;
  lang: ResolvedLang;
  taskId?: string;
  onOpenTask?: (taskId: string) => void;
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export const ChatErrorCard: React.FC<ChatErrorCardProps> = ({ text, lang, taskId, onOpenTask }) => {
  const t = (k: string) => translate(lang, k);
  const parsed = useMemo(() => parseChatError(text), [text]);
  const [open, setOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (!open) {
      setCopied(false);
      return;
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open]);

  const meta = [parsed.source, parsed.code].filter(Boolean).join(' · ');
  const pillText = parsed.summary || t('chatErrorTitle');

  const handleCopy = async () => {
    const ok = await copyText(parsed.raw);
    if (!ok) return;
    setCopied(true);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      setCopied(false);
      timerRef.current = null;
    }, 1500);
  };

  return (
    <div className="err-wrap" role="status">
      <button
        type="button"
        className="err-pill"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={t('chatErrorShowDetails')}
        onClick={() => setOpen(true)}
      >
        <svg
          className="err-ico"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M10.3 3.9 1.8 18.2A2 2 0 0 0 3.5 21h17a2 2 0 0 0 1.7-2.8L13.7 3.9a2 2 0 0 0-3.4 0Z" />
          <path d="M12 9v4" />
          <path d="M12 17h.01" />
        </svg>
        <span className="err-pill-text">{pillText}</span>
        {parsed.code && <span className="err-pill-code">{parsed.code}</span>}
        <svg
          className="err-chev"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="m9 18 6-6-6-6" />
        </svg>
      </button>

      {open &&
        createPortal(
          <div
            className="dlg-wrap open"
            role="dialog"
            aria-modal="true"
            aria-label={t('chatErrorTitle')}
            onClick={(e) => {
              if (e.target === e.currentTarget) setOpen(false);
            }}
          >
            <div className="dlg err-dlg">
              <div className="dlg-h">
                <div className="err-dlg-ico" aria-hidden="true">
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2.2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <path d="M10.3 3.9 1.8 18.2A2 2 0 0 0 3.5 21h17a2 2 0 0 0 1.7-2.8L13.7 3.9a2 2 0 0 0-3.4 0Z" />
                    <path d="M12 9v4" />
                    <path d="M12 17h.01" />
                  </svg>
                </div>
                <div className="err-dlg-hd-text">
                  <h3>{t('chatErrorTitle')}</h3>
                  {meta && <p>{meta}</p>}
                </div>
              </div>

              <div className="dlg-b">
                {parsed.hasDetails && <div className="err-summary">{parsed.summary}</div>}
                <pre className="err-raw">{parsed.raw}</pre>
              </div>

              <div className="dlg-f">
                {taskId && onOpenTask && (
                  <button
                    type="button"
                    className="btn"
                    onClick={() => {
                      setOpen(false);
                      onOpenTask(taskId);
                    }}
                  >
                    {t('rtOpenTask')}
                  </button>
                )}
                <button
                  type="button"
                  className={`btn err-dlg-copy${copied ? ' is-copied' : ''}`}
                  onClick={() => void handleCopy()}
                >
                  {copied ? t('copied') : t('copy')}
                </button>
                <button type="button" className="btn go" onClick={() => setOpen(false)}>
                  {t('close')}
                </button>
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
};
