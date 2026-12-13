import React, { useEffect, useRef, useState } from 'react';
import type { BotStatus, ResolvedLang } from '../../types';
import { translate } from '../../lib/i18n';
import { BotAvatar } from '../BotAvatar';

interface StageBotSwitcherProps {
  bots: BotStatus[];
  activeBotId: string;
  lang: ResolvedLang;
  onSelectBot: (id: string) => void;
  variant?: 'toolbar' | 'sidebar';
  buttonId?: string;
}

export const StageBotSwitcher: React.FC<StageBotSwitcherProps> = ({
  bots,
  activeBotId,
  lang,
  onSelectBot,
  variant = 'toolbar',
  buttonId,
}) => {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const activeBot = bots.find((b) => b.id === activeBotId) || bots[0] || null;

  useEffect(() => {
    setOpen(false);
  }, [activeBotId, bots.length]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  if (!activeBot) return null;

  return (
    <div
      ref={rootRef}
      className={`stage-bot-switcher${variant === 'sidebar' ? ' sidebar' : ''}`}
    >
      <button
        id={buttonId}
        type="button"
        className={`stage-bot-btn${variant === 'sidebar' ? ' sidebar' : ''}${open ? ' on' : ''}`}
        aria-label={t('deskSwitchBot')}
        title={t('deskSwitchBot')}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <BotAvatar
          id={activeBot.id}
          bots={bots}
          busy={activeBot.busy}
          className="stage-bot-btn-av"
        />
        <span className="stage-bot-btn-name">{activeBot.name}</span>
        {activeBot.tag ? <span className="bot-tag">{activeBot.tag}</span> : null}
        <svg
          className="stage-bot-btn-chev"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
        >
          <path d="M6 9l6 6 6-6" />
        </svg>
      </button>

      {open && (
        <div
          className="stage-bot-menu"
          role="listbox"
          aria-label={t('deskSwitchBot')}
        >
          {bots.map((bot) => {
            const selected = bot.id === activeBot.id;
            return (
              <button
                key={bot.id}
                type="button"
                role="option"
                aria-selected={selected}
                className={`stage-bot-menu-item${selected ? ' on' : ''}`}
                onClick={() => {
                  setOpen(false);
                  if (bot.id !== activeBot.id) {
                    onSelectBot(bot.id);
                  }
                }}
              >
                <BotAvatar
                  id={bot.id}
                  bots={bots}
                  busy={bot.busy}
                  className="stage-bot-menu-av"
                />
                <span className="stage-bot-menu-name">{bot.name}</span>
                {bot.tag ? <span className="bot-tag">{bot.tag}</span> : null}
                {selected && (
                  <svg
                    className="stage-bot-menu-check"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2.4"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M20 6L9 17l-5-5" />
                  </svg>
                )}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
};
