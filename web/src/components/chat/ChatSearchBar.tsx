import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { BotStatus, ChatMessage, ResolvedLang } from '../../types';
import { api } from '../../lib/api';
import {
  annotateHits,
  chatSearchPath,
  hitPosition,
  splitHighlight,
  stepHit,
  type ChatSearchHit,
  type HistoryHit,
  type HistorySearchResult,
} from '../../lib/chatSearch';
import { translate } from '../../lib/i18n';
import { formatStamp } from '../../lib/theme';

interface ChatSearchBarProps {
  lang: ResolvedLang;
  bots: BotStatus[];
  activeBot: BotStatus;
  messages: ChatMessage[];
  inputRef: React.RefObject<HTMLInputElement | null>;
  onQueryChange: (query: string) => void;
  onJump: (messageId: string) => void;
  onClose: () => void;
}

type SearchState =
  | { status: 'idle' }
  | { status: 'loading'; query: string }
  | { status: 'done'; query: string; hits: HistoryHit[] }
  | { status: 'error'; query: string };

export const ChatSearchBar: React.FC<ChatSearchBarProps> = ({
  lang,
  bots,
  activeBot,
  messages,
  inputRef,
  onQueryChange,
  onJump,
  onClose,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [query, setQuery] = useState('');
  const [state, setState] = useState<SearchState>({ status: 'idle' });
  const [current, setCurrent] = useState(-1);
  const [listOpen, setListOpen] = useState(true);
  const wrapRef = useRef<HTMLDivElement>(null);

  const trimmed = query.trim();

  useEffect(() => {
    onQueryChange(trimmed);
  }, [trimmed, onQueryChange]);

  useEffect(() => {
    setCurrent(-1);
    if (!trimmed) {
      setState({ status: 'idle' });
      return;
    }
    const ctrl = new AbortController();
    const timer = window.setTimeout(() => {
      setState({ status: 'loading', query: trimmed });
      api<HistorySearchResult>(chatSearchPath(activeBot.id, trimmed), { signal: ctrl.signal })
        .then((res) => {
          if (ctrl.signal.aborted) return;
          setState({ status: 'done', query: trimmed, hits: Array.isArray(res.hits) ? res.hits : [] });
          setListOpen(true);
        })
        .catch(() => {
          if (ctrl.signal.aborted) return;
          setState({ status: 'error', query: trimmed });
        });
    }, 250);
    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [trimmed, activeBot.id]);

  const hits: ChatSearchHit[] = useMemo(
    () => (state.status === 'done' ? annotateHits(state.hits, messages) : []),
    [state, messages]
  );
  const pos = hitPosition(hits, current);

  useEffect(() => {
    if (!listOpen) return;
    const onDoc = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setListOpen(false);
    };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [listOpen]);

  const jumpTo = (idx: number) => {
    if (idx < 0 || !hits[idx]?.loaded) return;
    setCurrent(idx);
    setListOpen(false);
    onJump(hits[idx].messageId);
  };

  const step = (dir: 'older' | 'newer') => jumpTo(stepHit(hits, current, dir));

  const senderLabel = (h: HistoryHit): string => {
    if (h.role === 'user') return t('chatSearchYou');
    if (h.role === 'bot_in' || h.role === 'bot_out') {
      const peer = (h.role === 'bot_out' ? h.to || '' : h.from || '').replace(/^bot:/, '');
      return bots.find((b) => b.id === peer)?.name || peer || activeBot.name;
    }
    return activeBot.name;
  };

  let statusText = '';
  if (state.status === 'error') statusText = t('chatSearchFailed');
  else if (state.status === 'done' && hits.length === 0) statusText = t('chatSearchNoResults');

  const showList = listOpen && state.status === 'done' && hits.length > 0;

  useEffect(() => {
    const onGlobalKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (document.querySelector('.dlg-wrap.open, .img-lightbox, .panel.open, .cset-layer, .ctx-pop-layer')) return;
      e.preventDefault();
      e.stopPropagation();
      if (showList) setListOpen(false);
      else onClose();
    };
    document.addEventListener('keydown', onGlobalKey, true);
    return () => document.removeEventListener('keydown', onGlobalKey, true);
  }, [showList, onClose]);

  return (
    <div ref={wrapRef} className="chat-search" role="search">
      <div className="chat-search-row">
        <label className="chat-search-field">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref={inputRef}
            type="search"
            value={query}
            placeholder={t('chatSearchPh')}
            aria-label={t('chatSearch')}
            enterKeyHint="search"
            onChange={(e) => setQuery(e.target.value)}
            onFocus={() => setListOpen(true)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                if (showList) setListOpen(false);
                else onClose();
              } else if (e.key === 'Enter') {
                e.preventDefault();
                step(e.shiftKey ? 'newer' : 'older');
              } else if (e.key === 'ArrowDown' && pos.total > 0) {
                e.preventDefault();
                step('older');
              } else if (e.key === 'ArrowUp' && pos.total > 0) {
                e.preventDefault();
                step('newer');
              }
            }}
          />
          {query && (
            <button
              type="button"
              className="chat-search-clear"
              aria-label={t('clear')}
              title={t('clear')}
              onClick={() => {
                setQuery('');
                inputRef.current?.focus();
              }}
            >
              ×
            </button>
          )}
          {state.status === 'loading' ? (
            <span className="chat-search-count">…</span>
          ) : pos.total > 0 ? (
            <span className="chat-search-count">{`${pos.index}/${pos.total}`}</span>
          ) : statusText ? (
            <span className="chat-search-count">{statusText}</span>
          ) : null}
        </label>
        <button
          type="button"
          className="ghost"
          aria-label={t('chatSearchOlder')}
          title={t('chatSearchOlder')}
          disabled={pos.total === 0}
          onClick={() => step('older')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
            <path d="m6 15 6-6 6 6" />
          </svg>
        </button>
        <button
          type="button"
          className="ghost"
          aria-label={t('chatSearchNewer')}
          title={t('chatSearchNewer')}
          disabled={pos.total === 0}
          onClick={() => step('newer')}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
            <path d="m6 9 6 6 6-6" />
          </svg>
        </button>
        <button type="button" className="ghost" aria-label={t('close')} title={t('close')} onClick={onClose}>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <path d="M6 6l12 12M18 6 6 18" />
          </svg>
        </button>
      </div>
      {showList && (
        <ul className="chat-search-results" role="listbox" aria-label={t('chatSearch')}>
          {hits.map((h, idx) => (
            <li key={h.messageId} role="option" aria-selected={idx === current} aria-disabled={!h.loaded}>
              <button
                type="button"
                className={`chat-search-hit${idx === current ? ' on' : ''}`}
                disabled={!h.loaded}
                onClick={() => jumpTo(idx)}
              >
                <span className="chat-search-hit-meta">
                  <b>{senderLabel(h)}</b>
                  <span>{formatStamp(h.createdAt, lang)}</span>
                  {!h.loaded && <span className="chat-search-hit-tag">{t('chatSearchNotLoaded')}</span>}
                </span>
                <span className="chat-search-hit-text">
                  {splitHighlight(h.excerpt, state.status === 'done' ? state.query : '').map((seg, i) =>
                    seg.hit ? <mark key={i}>{seg.text}</mark> : <React.Fragment key={i}>{seg.text}</React.Fragment>
                  )}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
};
