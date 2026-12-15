import React, { useEffect, useId, useRef, useState } from 'react';
import type {
  BotStatus,
  HarnessInfo,
  MentionCandidate,
  MessageReplyTo,
  PendingAttachment,
  PermissionMode,
  QueuedItem,
  ResolvedLang,
  RunningSendMode,
  SettingsData,
  SlashCommandItem,
} from '../../types';
import {
  resolveEffectiveBotModel,
  splitCompactModelDisplay,
} from '../../lib/composerModel';
import { extractClipboardFiles } from '../../lib/composerFiles';
import {
  DEFAULT_CONTEXT_WINDOW_TOKENS,
  computeCacheThermalState,
  computeContextFillState,
  formatDurationSec,
  formatTokenCount,
} from '../../lib/contextStats';
import { translate } from '../../lib/i18n';
import { HarnessIcon } from '../HarnessIcon';
import { ChatSettingsPopover, type BotRuntimePatch } from './ChatSettingsPopover';
import { ComposerReplyBar } from './MessageReplyUi';
import type { AcContext } from './useChatAutocomplete';

interface ChatComposerProps {
  composerWrapRef: React.RefObject<HTMLDivElement | null>;
  fileInputRef: React.RefObject<HTMLInputElement | null>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  acRef: React.RefObject<HTMLDivElement | null>;
  inDesktopSidebar: boolean;
  activeBot?: BotStatus;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  draft: string;
  dragging: boolean;
  showContextStats?: boolean;
  fallbackCacheTtlSec?: number;
  contextWindowTokens?: number;
  attachments: PendingAttachment[];
  canSend: boolean;
  stopMode: boolean;
  availableModes: PermissionMode[];
  currentMode: PermissionMode;
  modeBusy: boolean;
  acContext: AcContext | null;
  acOpen: boolean;
  acIndex: number;
  acListLen: number;
  canChangeMode: boolean;
  filteredCommands: SlashCommandItem[];
  mentionItems: MentionCandidate[];
  onSetDraft: (next: string) => void;
  onSetCursorPos: (pos: number) => void;
  onSetDragging: (v: boolean) => void;
  onSetAcDismissed: (v: boolean) => void;
  onSetAcIndex: React.Dispatch<React.SetStateAction<number>>;
  onUploadFiles: (files: FileList | File[]) => void;
  onRemoveAttachment: (id: string) => void;
  onRetryAttachment?: (id: string) => void;
  onSend: (mode?: RunningSendMode) => Promise<void>;
  onSwitchMode: (next: PermissionMode) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  onApplySlashCommand: (cmd: SlashCommandItem) => void;
  onApplyMention: (item: MentionCandidate) => void;
  placeholder?: string;
  openSettingsTrigger?: number;
  allowWorkspaceSandbox?: boolean;
  running?: boolean;
  supportsSteer?: boolean;
  queueHeld?: boolean;
  queuedCount?: number;
  queuedItems?: QueuedItem[];
  defaultRunningSendMode?: RunningSendMode;
  onResumeQueue?: () => Promise<void>;
  onSteerQueueItem?: (itemId: number) => Promise<void>;
  onEditQueueItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteQueueItem?: (itemId: number) => Promise<void>;
  topDock?: React.ReactNode;
  replyTo?: MessageReplyTo | null;
  onCancelReply?: () => void;
}

export const ChatComposer: React.FC<ChatComposerProps> = ({
  composerWrapRef,
  fileInputRef,
  inputRef,
  acRef,
  inDesktopSidebar,
  activeBot,
  settings,
  harnesses,
  models = {},
  modelNames = {},
  lang,
  draft,
  dragging,
  showContextStats = false,
  fallbackCacheTtlSec = 300,
  contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS,
  attachments,
  canSend,
  stopMode,
  availableModes,
  currentMode,
  modeBusy,
  acContext,
  acOpen,
  acIndex,
  acListLen,
  canChangeMode,
  filteredCommands,
  mentionItems,
  onSetDraft,
  onSetCursorPos,
  onSetDragging,
  onSetAcDismissed,
  onSetAcIndex,
  onUploadFiles,
  onRemoveAttachment,
  onRetryAttachment,
  onSend,
  onSwitchMode,
  onLoadModels,
  onUpdateBotRuntime,
  onApplySlashCommand,
  onApplyMention,
  placeholder,
  openSettingsTrigger,
  allowWorkspaceSandbox = true,
  running = false,
  supportsSteer = false,
  queueHeld = false,
  queuedCount = 0,
  queuedItems = [],
  defaultRunningSendMode,
  onResumeQueue,
  onSteerQueueItem,
  onEditQueueItem,
  onDeleteQueueItem,
  topDock,
  replyTo,
  onCancelReply,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const uid = useId();
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [ctxOpen, setCtxOpen] = useState(false);
  const [modifierHeld, setModifierHeld] = useState(false);
  const [modeMenuOpen, setModeMenuOpen] = useState(false);
  const [stopGuardActive, setStopGuardActive] = useState(false);
  const prevStopModeRef = useRef(stopMode);
  const sendMenuRef = useRef<HTMLDivElement | null>(null);
  const longPressTimerRef = useRef<number | null>(null);

  const hasDraftOrAtt = Boolean(draft.trim()) || attachments.some((a) => a.media?.id && !a.uploading && !a.error);
  const isSlashDraft = draft.trimStart().startsWith('/');
  const resolvedDefaultMode: RunningSendMode =
    defaultRunningSendMode || settings?.defaultRunningSendMode || 'steer';
  const resumeMode =
    !running && queueHeld && !hasDraftOrAtt && (queuedItems.length > 0 || queuedCount > 0) && Boolean(onResumeQueue);
  const runningWithContent = running && hasDraftOrAtt;
  const canFlipMode = runningWithContent && !isSlashDraft;
  const effectiveRunningMode: RunningSendMode = isSlashDraft
    ? 'queue'
    : modifierHeld
      ? resolvedDefaultMode === 'steer'
        ? 'queue'
        : 'steer'
      : resolvedDefaultMode;
  const oppositeRunningMode: RunningSendMode = effectiveRunningMode === 'steer' ? 'queue' : 'steer';

  useEffect(() => {
    if (stopMode && !prevStopModeRef.current) {
      setStopGuardActive(true);
      const timer = window.setTimeout(() => setStopGuardActive(false), 500);
      prevStopModeRef.current = stopMode;
      return () => window.clearTimeout(timer);
    }
    prevStopModeRef.current = stopMode;
    if (!stopMode) setStopGuardActive(false);
  }, [stopMode]);

  useEffect(() => {
    if (!canFlipMode) {
      setModifierHeld(false);
      setModeMenuOpen(false);
      return;
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Meta' || e.key === 'Control') setModifierHeld(true);
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (e.key === 'Meta' || e.key === 'Control') setModifierHeld(false);
    };
    const onBlur = () => setModifierHeld(false);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    window.addEventListener('blur', onBlur);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      window.removeEventListener('blur', onBlur);
    };
  }, [canFlipMode]);

  useEffect(() => {
    if (!modeMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (sendMenuRef.current && !sendMenuRef.current.contains(e.target as Node)) {
        setModeMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [modeMenuOpen]);
  const modelBtnRef = useRef<HTMLButtonElement | null>(null);
  const ctxBtnRef = useRef<HTMLButtonElement | null>(null);
  const ctxPopRef = useRef<HTMLDivElement | null>(null);

  const fill = computeContextFillState(activeBot?.session, contextWindowTokens);
  const trackThermal = showContextStats && Boolean(fill);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    if (!trackThermal) return;
    setNowMs(Date.now());
    const tick = () => {
      if (!document.hidden) setNowMs(Date.now());
    };
    const id = window.setInterval(tick, 15000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [trackThermal, activeBot?.id, activeBot?.session?.lastCacheTouchAt, activeBot?.session?.lastContextTokens]);

  const thermal = trackThermal
    ? computeCacheThermalState(activeBot?.session, fallbackCacheTtlSec, nowMs)
    : null;

  useEffect(() => {
    setSettingsOpen(false);
    setCtxOpen(false);
  }, [activeBot?.id]);

  useEffect(() => {
    if (openSettingsTrigger && openSettingsTrigger > 0) {
      onSetAcDismissed(true);
      setSettingsOpen(true);
    }
  }, [openSettingsTrigger, onSetAcDismissed]);

  useEffect(() => {
    if (!ctxOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (ctxPopRef.current?.contains(target)) return;
      if (ctxBtnRef.current?.contains(target)) return;
      setCtxOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setCtxOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [ctxOpen]);

  useEffect(() => {
    if (!fill) setCtxOpen(false);
  }, [fill]);

  useEffect(() => {
    if (acOpen) {
      setSettingsOpen(false);
      setCtxOpen(false);
    }
  }, [acOpen]);

  const effectiveHarnesses = harnesses ?? settings?.harnesses;
  const activeHarnessId = activeBot?.harness || settings?.defaultHarness || '';
  const activeHarnessInfo = effectiveHarnesses?.find((h) => h.id === activeHarnessId);
  const activeHarnessLabel =
    activeHarnessInfo?.label || activeHarnessId || t('defaultModelLabel');
  const effectiveRawModel = resolveEffectiveBotModel(activeBot, settings);
  const activeCatalog = models[activeHarnessId];
  const activeModelNames = modelNames[activeHarnessId];
  const compactDisplay = splitCompactModelDisplay(
    effectiveRawModel,
    activeCatalog,
    activeHarnessLabel,
    activeModelNames
  );

  useEffect(() => {
    if (
      activeHarnessId &&
      effectiveRawModel &&
      (!activeCatalog || activeCatalog.length === 0) &&
      onLoadModels
    ) {
      void onLoadModels(activeHarnessId, false);
    }
  }, [activeHarnessId, effectiveRawModel, activeCatalog, onLoadModels]);

  const modelTriggerTitle = activeBot
    ? [
        activeHarnessLabel,
        effectiveRawModel && effectiveRawModel !== activeHarnessLabel ? effectiveRawModel : '',
        compactDisplay.thinkingLevel
          ? `${t('thinkingLevel')}: ${t(`thinkingLevel_${compactDisplay.thinkingLevel}`)}`
          : '',
        `${t('permMode')}: ${t(`permMode_${currentMode}`)}`,
      ]
        .filter(Boolean)
        .join(' · ')
    : t('chatSettings');

  const CTX_RING_R = 7;
  const ctxCircumference = 2 * Math.PI * CTX_RING_R;
  const ctxRingRatio = fill ? (fill.fillRatio > 0 ? Math.max(fill.fillRatio, 0.04) : 0) : 0;
  const ctxDashOffset = ctxCircumference * (1 - ctxRingRatio);
  const ctxRingClass = fill
    ? fill.level === 'high'
      ? 'ctx-ring-high'
      : fill.level === 'warn'
        ? 'ctx-ring-warn'
        : 'ctx-ring-normal'
    : 'ctx-ring-normal';
  const ctxTitle = thermal
    ? thermal.isHot
      ? t('ctxFillThermalHotTitle', {
          used: formatTokenCount(fill!.usedTokens),
          window: formatTokenCount(fill!.windowTokens),
          pct: fill!.pct,
          rem: formatDurationSec(thermal.remainingSec),
          ttl: formatDurationSec(thermal.ttlSec),
        })
      : t('ctxFillThermalColdTitle', {
          used: formatTokenCount(fill!.usedTokens),
          window: formatTokenCount(fill!.windowTokens),
          pct: fill!.pct,
          ttl: formatDurationSec(thermal.ttlSec),
        })
    : fill
      ? t('ctxFillTitle', {
          used: formatTokenCount(fill.usedTokens),
          window: formatTokenCount(fill.windowTokens),
          pct: fill.pct,
        })
      : '';

  return (
    <div ref={composerWrapRef} className="composer-wrap">
      {topDock}
      {attachments.length > 0 && (
        <div className="composer-attachments">
          {(() => {
            let imgCounter = 0;
            return attachments.map((att) => {
              const imgIdx = att.kind === 'image' ? ++imgCounter : 0;
              return (
                <div
                  key={att.id}
                  className={`att-chip${att.kind === 'image' ? ' is-img' : ''}${att.error ? ' is-err' : ''}`}
                  title={att.error || att.name}
                >
                  {att.kind === 'image' && (att.previewUrl || att.media?.url) ? (
                    <>
                      <img src={att.previewUrl || att.media?.url} alt={att.name} className="att-thumb" />
                      <span className="att-img-idx">#{imgIdx}</span>
                    </>
                  ) : (
                    <span className="att-file-body">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
                        <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" />
                        <path d="M14 3v5h5" />
                      </svg>
                      <span className="att-name">{att.name}</span>
                    </span>
                  )}
                  {att.uploading && (
                    <>
                      <span className="att-status">
                        {typeof att.progress === 'number' && att.progress > 0 && att.progress < 100
                          ? `${att.progress}%`
                          : t('uploading')}
                      </span>
                      <progress
                        className="att-progress"
                        max={100}
                        value={typeof att.progress === 'number' ? att.progress : 0}
                        aria-label={t('uploading')}
                      />
                    </>
                  )}
                  {att.error && att.file && onRetryAttachment && (
                    <button
                      type="button"
                      className="att-retry"
                      aria-label={t('retryUpload')}
                      title={t('retryUpload')}
                      onClick={() => onRetryAttachment(att.id)}
                    >
                      ↻
                    </button>
                  )}
                  <button
                    type="button"
                    className="att-rm"
                    aria-label={t('removeAttachment')}
                    onClick={() => onRemoveAttachment(att.id)}
                  >
                    ×
                  </button>
                </div>
              );
            });
          })()}
        </div>
      )}
      <div
        className={`composer${dragging ? ' dragging' : ''}`}
        onClick={(e) => {
          const target = e.target as HTMLElement;
          if (target.closest('button, a, input, textarea, select, label, .att-chip, .ac-pop, .cset-layer, .ctx-pop-layer')) {
            return;
          }
          inputRef.current?.focus();
        }}
      >
        <input
          ref={fileInputRef}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            if (e.target.files && e.target.files.length > 0) {
              onUploadFiles(e.target.files);
              e.target.value = '';
            }
          }}
        />
        {replyTo && onCancelReply && (
          <ComposerReplyBar
            reply={replyTo}
            botName={activeBot?.name || 'Bot'}
            lang={lang}
            onCancel={onCancelReply}
          />
        )}
        <textarea
          ref={inputRef}
          id={inDesktopSidebar ? `${uid}-input` : 'input'}
          data-testid={inDesktopSidebar ? undefined : 'chat.composer.input'}
          rows={1}
          placeholder={placeholder ?? (activeBot ? t('msgBotPh', { name: activeBot.name }) : t('msgPh'))}
          value={draft}
          onChange={(e) => {
            onSetAcDismissed(false);
            onSetDraft(e.target.value);
            onSetCursorPos(e.target.selectionStart ?? e.target.value.length);
          }}
          onClick={(e) => {
            onSetCursorPos((e.target as HTMLTextAreaElement).selectionStart ?? draft.length);
          }}
          onKeyUp={(e) => {
            if (!['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'].includes(e.key)) {
              onSetCursorPos((e.target as HTMLTextAreaElement).selectionStart ?? draft.length);
            }
          }}
          onPaste={(e) => {
            const files = extractClipboardFiles(e.nativeEvent);
            if (files.length > 0) {
              e.preventDefault();
              onUploadFiles(files);
            }
          }}
          onKeyDown={(e) => {
            if (acOpen && !e.nativeEvent.isComposing) {
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                onSetAcIndex((i) => (i + 1) % acListLen);
                return;
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                onSetAcIndex((i) => (i - 1 + acListLen) % acListLen);
                return;
              }
              if (e.key === 'Escape') {
                e.preventDefault();
                onSetAcDismissed(true);
                return;
              }
              if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) {
                e.preventDefault();
                if (acContext?.kind === 'slash' && filteredCommands[acIndex]) {
                  onApplySlashCommand(filteredCommands[acIndex]);
                } else if (acContext?.kind === 'mention' && mentionItems[acIndex]) {
                  onApplyMention(mentionItems[acIndex]);
                }
                return;
              }
            }
            if (e.key === 'Escape' && !e.nativeEvent.isComposing && replyTo && onCancelReply) {
              e.preventDefault();
              onCancelReply();
              return;
            }
            if (
              e.key === 'Tab' &&
              e.shiftKey &&
              !draft &&
              !e.nativeEvent.isComposing &&
              canChangeMode &&
              availableModes.length > 1
            ) {
              e.preventDefault();
              const curIdx = availableModes.indexOf(currentMode);
              const nextMode = availableModes[(curIdx + 1) % availableModes.length];
              void onSwitchMode(nextMode);
              return;
            }
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              if (stopMode) {
                if (!stopGuardActive) void onSend();
              } else if (resumeMode) {
                void onResumeQueue?.();
              } else if (runningWithContent) {
                const mode: RunningSendMode = isSlashDraft
                  ? 'queue'
                  : e.metaKey || e.ctrlKey
                    ? resolvedDefaultMode === 'steer'
                      ? 'queue'
                      : 'steer'
                    : resolvedDefaultMode;
                void onSend(mode);
              } else {
                void onSend();
              }
            }
          }}
        />
        <div className="composer-bar">
          <button
            id={inDesktopSidebar ? `${uid}-plus` : 'plusBtn'}
            type="button"
            className="composer-plus"
            aria-label={t('attachFile')}
            title={t('attachFile')}
            disabled={!activeBot}
            onClick={() => fileInputRef.current?.click()}
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              <path d="M12 5v14M5 12h14" />
            </svg>
          </button>

          <div className="composer-bar-end">
            {fill && (
              <button
                ref={ctxBtnRef}
                data-testid={inDesktopSidebar ? undefined : 'chat.composer.contextRing'}
                type="button"
                className={`composer-ctx-btn${ctxOpen ? ' open' : ''}`}
                aria-label={t('ctxUsageLabel')}
                title={ctxTitle || t('ctxUsageLabel')}
                aria-haspopup="dialog"
                aria-expanded={ctxOpen}
                onClick={() => {
                  onSetAcDismissed(true);
                  setSettingsOpen(false);
                  setCtxOpen((v) => !v);
                }}
              >
                <svg
                  className={`ctx-ring ${ctxRingClass}`}
                  viewBox="0 0 18 18"
                  fill="none"
                  strokeWidth="2"
                  strokeLinecap="round"
                  aria-hidden="true"
                >
                  <circle cx="9" cy="9" r="7" className="ctx-ring-track" />
                  <circle
                    cx="9"
                    cy="9"
                    r="7"
                    className="ctx-ring-arc"
                    strokeDasharray={ctxCircumference}
                    strokeDashoffset={ctxDashOffset}
                  />
                </svg>
              </button>
            )}
            {activeBot && (
              <button
                ref={modelBtnRef}
                id={inDesktopSidebar ? undefined : 'composerModelBtn'}
                data-testid="chat.composer.modelTrigger"
                type="button"
                className={`composer-model-btn${settingsOpen ? ' open' : ''}`}
                aria-label={t('chatSettings')}
                aria-haspopup="dialog"
                aria-expanded={settingsOpen}
                title={modelTriggerTitle}
                disabled={modeBusy || !onUpdateBotRuntime}
                onClick={() => {
                  onSetAcDismissed(true);
                  setCtxOpen(false);
                  setSettingsOpen((v) => !v);
                }}
              >
                <HarnessIcon id={activeBot.harness || ''} />
                <span className="composer-model-label">{compactDisplay.label}</span>
                {compactDisplay.thinkingLevel && (
                  <span className="composer-model-level">
                    {t(`thinkingLevel_${compactDisplay.thinkingLevel}`)}
                  </span>
                )}
                {currentMode === 'plan' && (
                  <span className="composer-plan-tag">{t('permMode_plan')}</span>
                )}
                <svg
                  className="composer-model-chev"
                  viewBox="0 0 16 16"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="1.8"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  aria-hidden="true"
                >
                  <path d="M4.5 6.5L8 10l3.5-3.5" />
                </svg>
              </button>
            )}

            <div ref={sendMenuRef} className="send-wrap">
              {modeMenuOpen && canFlipMode && (
                <div className="send-mode-menu" role="menu">
                  <button
                    type="button"
                    role="menuitem"
                    className="send-mode-item"
                    onClick={() => {
                      setModeMenuOpen(false);
                      void onSend('steer');
                    }}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M12 19V5M5 12l7-7 7 7" />
                    </svg>
                    <span>{supportsSteer ? t('sendSteer') : t('sendSteerQueuedFront')}</span>
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    className="send-mode-item"
                    onClick={() => {
                      setModeMenuOpen(false);
                      void onSend('queue');
                    }}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M4 7h12M4 12h12M4 17h8" />
                      <path d="M18 14v6M15 17h6" />
                    </svg>
                    <span>{t('sendQueue')}</span>
                  </button>
                </div>
              )}
              <button
                id={inDesktopSidebar ? `${uid}-send` : 'sendBtn'}
                data-testid={inDesktopSidebar ? undefined : 'chat.composer.send'}
                type="button"
                className={`send${stopMode ? ' stop' : resumeMode ? ' resume' : runningWithContent && effectiveRunningMode === 'queue' ? ' queue' : ''}`}
                disabled={stopMode ? stopGuardActive : !(canSend || resumeMode)}
                aria-label={
                  stopMode
                    ? t('stop')
                    : resumeMode
                      ? t('sendResume')
                      : runningWithContent
                        ? effectiveRunningMode === 'queue'
                          ? t('sendQueue')
                          : supportsSteer
                            ? t('sendSteer')
                            : t('sendSteerQueuedFront')
                        : t('send')
                }
                title={
                  stopMode
                    ? t('stop')
                    : resumeMode
                      ? t('sendResume')
                      : canFlipMode
                        ? `${effectiveRunningMode === 'queue' ? t('sendQueue') : supportsSteer ? t('sendSteer') : t('sendSteerQueuedFront')} · ${t('steerModifierHint', { mode: oppositeRunningMode === 'queue' ? t('runningSendModeQueue') : t('runningSendModeSteer') })}`
                        : t('send')
                }
                onContextMenu={(e) => {
                  if (!canFlipMode) return;
                  e.preventDefault();
                  setModeMenuOpen((v) => !v);
                }}
                onTouchStart={() => {
                  if (!canFlipMode) return;
                  longPressTimerRef.current = window.setTimeout(() => {
                    setModeMenuOpen(true);
                  }, 420);
                }}
                onTouchEnd={() => {
                  if (longPressTimerRef.current !== null) {
                    window.clearTimeout(longPressTimerRef.current);
                    longPressTimerRef.current = null;
                  }
                }}
                onTouchCancel={() => {
                  if (longPressTimerRef.current !== null) {
                    window.clearTimeout(longPressTimerRef.current);
                    longPressTimerRef.current = null;
                  }
                }}
                onClick={(e) => {
                  setModeMenuOpen(false);
                  if (stopMode) {
                    if (stopGuardActive) return;
                    void onSend();
                    return;
                  }
                  if (resumeMode && onResumeQueue) {
                    void onResumeQueue();
                    return;
                  }
                  if (runningWithContent) {
                    const mode: RunningSendMode = isSlashDraft
                      ? 'queue'
                      : e.metaKey || e.ctrlKey
                        ? resolvedDefaultMode === 'steer'
                          ? 'queue'
                          : 'steer'
                        : effectiveRunningMode;
                    void onSend(mode);
                    return;
                  }
                  void onSend();
                }}
              >
                {stopMode ? (
                  <svg viewBox="0 0 24 24" fill="currentColor">
                    <rect x="7" y="7" width="10" height="10" rx="2" />
                  </svg>
                ) : resumeMode ? (
                  <svg viewBox="0 0 24 24" fill="currentColor">
                    <path d="M8 6.5v11l9-5.5-9-5.5z" />
                  </svg>
                ) : runningWithContent && effectiveRunningMode === 'queue' ? (
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2.1"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <path d="M4 7h12M4 12h12M4 17h8" />
                    <path d="M18 14v6M15 17h6" />
                  </svg>
                ) : (
                  <svg
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    strokeWidth="2.4"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  >
                    <path d="M12 19V5M5 12l7-7 7 7" />
                  </svg>
                )}
              </button>
            </div>
          </div>
        </div>

        {fill && ctxOpen && (
          <div ref={ctxPopRef} className="ctx-pop-layer" role="dialog" aria-label={t('ctxUsageLabel')}>
            <div className="ctx-pop">
              <div className="ctx-pop-row">
                <span className="ctx-pop-lbl">{t('ctxUsageLabel')}</span>
                <span className={`ctx-pop-val lvl-${fill.level}`}>
                  {formatTokenCount(fill.usedTokens)} / {formatTokenCount(fill.windowTokens)} · {fill.pct}%
                </span>
              </div>
              <div
                className="p-ctx-bar"
                role="progressbar"
                aria-valuenow={fill.pct}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-label={t('ctxUsageLabel')}
              >
                <div
                  className={`p-ctx-bar-fill lvl-${fill.level}`}
                  style={{ width: `${Math.round(fill.fillRatio * 100)}%` }}
                />
              </div>
              {thermal && (
                <div className="ctx-pop-foot">
                  <span className={`ctx-pill ${thermal.isHot ? 'hot' : 'cold'}`}>
                    <span className="ctx-pill-dot" aria-hidden="true" />
                    <span>
                      {thermal.isHot
                        ? t('ctxCacheHotRemaining', { rem: formatDurationSec(thermal.remainingSec) })
                        : t('ctxCacheColdLabel')}
                    </span>
                  </span>
                  <span className="ctx-pop-ttl">{formatDurationSec(thermal.ttlSec)}</span>
                </div>
              )}
            </div>
          </div>
        )}

        {activeBot && onUpdateBotRuntime && (
          <ChatSettingsPopover
            open={settingsOpen}
            activeBot={activeBot}
            settings={settings}
            harnesses={effectiveHarnesses}
            models={models}
            modelNames={modelNames}
            lang={lang}
            anchorRef={modelBtnRef}
            allowWorkspaceSandbox={allowWorkspaceSandbox}
            onLoadModels={onLoadModels}
            onUpdateBotRuntime={onUpdateBotRuntime}
            onClose={() => setSettingsOpen(false)}
          />
        )}

        {acOpen && (
          <div ref={acRef} className="ac-pop open" role="listbox">
            {acContext?.kind === 'slash'
              ? filteredCommands.map((cmd, idx) => {
                  const srcKey =
                    cmd.source === 'hub'
                      ? 'cmdSourceHub'
                      : cmd.source === 'skill'
                        ? 'cmdSourceSkill'
                        : cmd.source === 'workflow'
                          ? 'cmdSourceWorkflow'
                          : 'cmdSourceHarness';
                  return (
                    <button
                      key={`${cmd.source}-${cmd.name}`}
                      type="button"
                      role="option"
                      aria-selected={idx === acIndex}
                      className={`ac-item${idx === acIndex ? ' active' : ''}`}
                      onMouseEnter={() => onSetAcIndex(idx)}
                      onClick={() => onApplySlashCommand(cmd)}
                    >
                      <span className="ac-main">
                        <span className="ac-title">
                          /{cmd.name}
                          {cmd.argumentHint ? <span className="ac-hint"> {cmd.argumentHint}</span> : null}
                        </span>
                        {cmd.description ? <span className="ac-desc">{cmd.description}</span> : null}
                      </span>
                      <span className={`ac-tag src-${cmd.source}`}>{t(srcKey)}</span>
                    </button>
                  );
                })
              : mentionItems.map((item, idx) => {
                  const kindKey =
                    item.kind === 'bot'
                      ? 'mentionBot'
                      : item.kind === 'agent'
                        ? 'mentionAgent'
                        : 'mentionFile';
                  return (
                    <button
                      key={`${item.kind}-${item.value}`}
                      type="button"
                      role="option"
                      aria-selected={idx === acIndex}
                      className={`ac-item${idx === acIndex ? ' active' : ''}`}
                      onMouseEnter={() => onSetAcIndex(idx)}
                      onClick={() => onApplyMention(item)}
                    >
                      <span className="ac-main">
                        <span className="ac-title">
                          {item.kind === 'file' ? item.value : `@${item.value}`}
                        </span>
                        {item.description && item.description !== item.value ? (
                          <span className="ac-desc">{item.description}</span>
                        ) : null}
                      </span>
                      <span className={`ac-tag kind-${item.kind}`}>{t(kindKey)}</span>
                    </button>
                  );
                })}
          </div>
        )}
      </div>
    </div>
  );
};
