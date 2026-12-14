import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type React from 'react';
import type { MentionCandidate, SlashCommandItem } from '../../types';
import { fetchBotCommands, fetchBotMentions } from '../../lib/api';

const COMMAND_CACHE_TTL_MS = 5 * 60_000;
const EMPTY_COMMANDS: SlashCommandItem[] = [];
const EMPTY_MENTIONS: MentionCandidate[] = [];

const botCommandsCache = new Map<string, { items: SlashCommandItem[]; fetchedAt: number }>();
const botCommandsInFlight = new Map<string, Promise<SlashCommandItem[]>>();

export function clearBotCommandsCache(botId?: string): void {
  if (botId) {
    botCommandsCache.delete(botId);
    botCommandsInFlight.delete(botId);
  } else {
    botCommandsCache.clear();
    botCommandsInFlight.clear();
  }
}

function loadCachedBotCommands(botId: string): Promise<SlashCommandItem[]> {
  const existing = botCommandsCache.get(botId);
  if (existing && Date.now() - existing.fetchedAt < COMMAND_CACHE_TTL_MS) {
    return Promise.resolve(existing.items);
  }
  const inflight = botCommandsInFlight.get(botId);
  if (inflight) return inflight;
  const req = fetchBotCommands(botId)
    .then((cmds) => {
      botCommandsCache.set(botId, { items: cmds, fetchedAt: Date.now() });
      return cmds;
    })
    .finally(() => {
      if (botCommandsInFlight.get(botId) === req) {
        botCommandsInFlight.delete(botId);
      }
    });
  botCommandsInFlight.set(botId, req);
  return req;
}

export interface AcContext {
  kind: 'slash' | 'mention';
  query: string;
  start: number;
  end: number;
}

export function useChatAutocomplete({
  botId,
  draft,
  cursorPos,
  inputRef,
  setDraft,
  setCursorPos,
}: {
  botId?: string;
  draft: string;
  cursorPos: number;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  setDraft: (next: string) => void;
  setCursorPos: (pos: number) => void;
}) {
  const [commands, setCommands] = useState<SlashCommandItem[]>(() => {
    if (!botId) return EMPTY_COMMANDS;
    const cached = botCommandsCache.get(botId);
    return cached && Date.now() - cached.fetchedAt < COMMAND_CACHE_TTL_MS ? cached.items : EMPTY_COMMANDS;
  });
  const [mentionItems, setMentionItems] = useState<MentionCandidate[]>(EMPTY_MENTIONS);
  const [acIndex, setAcIndex] = useState(0);
  const [acDismissed, setAcDismissed] = useState(false);
  const acRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setMentionItems(EMPTY_MENTIONS);
    setAcDismissed(false);
  }, [botId]);

  useEffect(() => {
    if (!botId) {
      setCommands(EMPTY_COMMANDS);
      return;
    }
    const cached = botCommandsCache.get(botId);
    if (cached && Date.now() - cached.fetchedAt < COMMAND_CACHE_TTL_MS) {
      setCommands(cached.items);
      return;
    }
    let cancelled = false;
    void loadCachedBotCommands(botId)
      .then((cmds) => {
        if (!cancelled) {
          setCommands(cmds);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [botId]);

  const acContext = useMemo(() => {
    if (acDismissed) return null;
    const before = draft.slice(0, Math.min(cursorPos, draft.length));
    const slashMatch = /^\/([^\s]*)$/.exec(before);
    if (slashMatch) {
      return {
        kind: 'slash' as const,
        query: slashMatch[1],
        start: 0,
        end: before.length,
      };
    }
    const mentionMatch = /(?:^|\s)@([^\s]*)$/.exec(before);
    if (mentionMatch) {
      const tokenStart = before.length - mentionMatch[1].length - 1;
      return {
        kind: 'mention' as const,
        query: mentionMatch[1],
        start: tokenStart,
        end: before.length,
      };
    }
    return null;
  }, [draft, cursorPos, acDismissed]);

  const filteredCommands = useMemo(() => {
    if (!acContext || acContext.kind !== 'slash') return EMPTY_COMMANDS;
    const q = acContext.query.toLowerCase();
    return commands.filter(
      (c) =>
        !q ||
        c.name.toLowerCase().includes(q) ||
        (c.description && c.description.toLowerCase().includes(q))
    );
  }, [acContext, commands]);

  useEffect(() => {
    if (!acContext || acContext.kind !== 'mention' || !botId) {
      setMentionItems((prev) => (prev.length === 0 ? prev : EMPTY_MENTIONS));
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void fetchBotMentions(botId, acContext.query)
        .then((items) => {
          if (!cancelled) setMentionItems(items);
        })
        .catch(() => {
          if (!cancelled) setMentionItems(EMPTY_MENTIONS);
        });
    }, 120);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [acContext, botId]);

  const acOpen = Boolean(
    acContext &&
      ((acContext.kind === 'slash' && filteredCommands.length > 0) ||
        (acContext.kind === 'mention' && mentionItems.length > 0))
  );

  const acListLen = acContext?.kind === 'slash' ? filteredCommands.length : mentionItems.length;

  useEffect(() => {
    setAcIndex(0);
  }, [acContext?.kind, acContext?.query, acListLen]);

  useEffect(() => {
    if (!acOpen || !acRef.current) return;
    const activeEl = acRef.current.querySelector<HTMLElement>('.ac-item.active');
    activeEl?.scrollIntoView({ block: 'nearest' });
  }, [acIndex, acOpen]);

  const draftRef = useRef(draft);
  draftRef.current = draft;
  const acContextRef = useRef(acContext);
  acContextRef.current = acContext;

  const applySlashCommand = useCallback(
    (cmd: SlashCommandItem) => {
      const immediateNoArg = new Set(['status', 'bots', 'reset', 'compact', 'clear', 'cost', 'context']);
      const nextText = immediateNoArg.has(cmd.name) && !cmd.argumentHint ? `/${cmd.name}` : `/${cmd.name} `;
      setAcDismissed(true);
      setDraft(nextText);
      setCursorPos(nextText.length);
      setTimeout(() => {
        const el = inputRef.current;
        if (el) {
          el.focus();
          el.setSelectionRange(nextText.length, nextText.length);
        }
      }, 0);
    },
    [inputRef, setCursorPos, setDraft]
  );

  const applyMention = useCallback(
    (item: MentionCandidate) => {
      const ctx = acContextRef.current;
      if (!ctx) return;
      const curDraft = draftRef.current;
      const inserted = `@${item.value} `;
      const nextText = curDraft.slice(0, ctx.start) + inserted + curDraft.slice(ctx.end);
      const nextCursor = ctx.start + inserted.length;
      setAcDismissed(true);
      setDraft(nextText);
      setCursorPos(nextCursor);
      setTimeout(() => {
        const el = inputRef.current;
        if (el) {
          el.focus();
          el.setSelectionRange(nextCursor, nextCursor);
        }
      }, 0);
    },
    [inputRef, setCursorPos, setDraft]
  );

  return {
    acRef,
    acContext,
    filteredCommands,
    mentionItems,
    acOpen,
    acIndex,
    setAcIndex,
    setAcDismissed,
    applySlashCommand,
    applyMention,
  };
}
