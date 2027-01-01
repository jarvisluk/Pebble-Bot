import React, { Suspense, lazy, useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'; import type { BotPermissionModeValue, BotStatus, ChatMessage, HarnessInfo, MentionCandidate, MessageReplyTo, PendingAttachment, PendingForward, PermissionMode, QueuedItem, ResolvedLang, ResolvedUIMode, RunningSendMode, SettingsData, SlashCommandItem } from '../../types'; import { isImmediateSlashCommand } from '../../lib/chatAutocomplete'; import { createAttachmentLongPressTracker, resolveComposerAttachmentKeyAction } from '../../lib/composerAttachmentActions'; import { MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY, resolveComposerPlusMode } from '../../lib/composerAttachmentSheet'; import { COMPOSER_PRED_BG_HINT_DISMISSED_KEY, isImeComposingKeyEvent, resolveActiveComposerPrediction, shouldAcceptPredictionOnTab, shouldDismissPredictionOnEscape, shouldShowComposerPredictionBgModelHint } from '../../lib/composerPrediction'; import { formatCompactModelLabelWithLogo, formatThinkingLevelLabel, resolveActiveThinkingOption, resolveEffectiveBotHarness, resolveEffectiveBotModel, resolveExplicitBotPermissionMode, resolveGlobalPermissionMode, splitCompactModelDisplay } from '../../lib/composerModel'; import { extractClipboardFiles, isEditableTarget } from '../../lib/composerFiles'; import { DEFAULT_CONTEXT_WINDOW_TOKENS, computeCacheThermalState, computeContextFillState, formatDurationSec, formatTokenCount } from '../../lib/contextStats'; import { ensureI18nNamespaces, translate } from '../../lib/i18n'; import { formatCompactCharCount, getTextAttachmentBadgeLabel, isPreviewableTextAttachment } from '../../lib/pastedTextAttachment'; import { VOICE_HOLD_DURATION_MS, applyVoicePolishReplacement, createVoiceHoldMachine, saveWebVoicePrefs, type VoiceDraftPolishAnchor, type VoiceHoldAction, type WebVoiceLanguage } from '../../lib/voiceAudio'; import { isBrowserSpeechRecognitionSupported, type WebVoiceRecordingMode, type WebVoiceState } from '../../hooks/useWebVoiceInput'; import { HarnessIcon } from '../HarnessIcon'; import type { BotRuntimePatch } from './ChatSettingsPopover'; import type { ChatVoiceHandle } from './ChatVoiceBar'; import { ComposerAttachmentMenu, type ComposerAttachmentMenuState } from './ComposerAttachmentMenu'; import { ComposerAttachmentSheet } from './ComposerAttachmentSheet'; import { ComposerForwardBar, ComposerReplyBar } from './MessageReplyUi'; import type { AcContext } from './useChatAutocomplete';
const ChatSettingsPopover = lazy(() => Promise.all([import('./ChatSettingsPopover'), ensureI18nNamespaces(['bot'])]).then(([m]) => ({ default: m.ChatSettingsPopover })));
const loadChatVoiceBar = () => import('./ChatVoiceBar').then((m) => ({ default: m.ChatVoiceBar }));
const ChatVoiceBar = lazy(loadChatVoiceBar);
function isWebVoiceSupported(hostedAsrAvailable: boolean): boolean {
  const recorderReady =
    typeof navigator !== 'undefined' &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    typeof MediaRecorder !== 'undefined';
  return (hostedAsrAvailable && recorderReady) || isBrowserSpeechRecognitionSupported();
}
interface ChatComposerProps {
  composerWrapRef: React.RefObject<HTMLDivElement | null>; fileInputRef: React.RefObject<HTMLInputElement | null>; inputRef: React.RefObject<HTMLTextAreaElement | null>; acRef: React.RefObject<HTMLDivElement | null>; inDesktopSidebar: boolean; activeBot?: BotStatus; settings?: SettingsData | null; harnesses?: HarnessInfo[]; models?: Record<string, string[]>; modelNames?: Record<string, Record<string, string>>; lang: ResolvedLang; draft: string; dragging: boolean; resolvedUiMode?: ResolvedUIMode; fallbackCacheTtlSec?: number; contextWindowTokens?: number; attachments: PendingAttachment[]; canSend: boolean; stopMode: boolean; availableModes: PermissionMode[]; currentMode: PermissionMode; modeBusy: boolean; acContext: AcContext | null; acOpen: boolean; acIndex: number; acListLen: number; canChangeMode: boolean; filteredCommands: SlashCommandItem[]; mentionItems: MentionCandidate[]; onSetDraft: (next: string) => void; onSetCursorPos: (pos: number) => void; onSetDragging: (v: boolean) => void; onSetAcDismissed: (v: boolean) => void; onSetAcIndex: React.Dispatch<React.SetStateAction<number>>;
  onUploadFiles: (files: FileList | File[]) => void; onPasteClipboard?: (e: ClipboardEvent) => boolean; onPasteFromClipboard?: () => Promise<void> | void; onPreviewAttachment?: (att: PendingAttachment) => void; onRemoveAttachment: (id: string) => void; onRetryAttachment?: (id: string) => void; onCopyImageAttachment?: (att: PendingAttachment) => void; onCutImageAttachment?: (att: PendingAttachment) => void; onDragStartImageAttachment?: (e: React.DragEvent<HTMLElement>, att: PendingAttachment) => void; onDragEndImageAttachment?: (id: string) => void; onSend: (mode?: RunningSendMode) => Promise<void>; onCompactNow?: () => Promise<void>; compactBusy?: boolean; onRotateNow?: () => Promise<boolean>; rotateBusy?: boolean; rotateError?: string; onClearRotateError?: () => void; allowRotate?: boolean; onSwitchMode: (next: BotPermissionModeValue) => Promise<void>; onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>; onUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>; onApplySlashCommand: (cmd: SlashCommandItem) => void; onApplyMention: (item: MentionCandidate) => void; placeholder?: string; openSettingsTrigger?: number; allowWorkspaceSandbox?: boolean; allowFollowGlobalPermMode?: boolean; running?: boolean; supportsSteer?: boolean; queueHeld?: boolean; queuedCount?: number; queuedItems?: QueuedItem[]; defaultRunningSendMode?: RunningSendMode; onResumeQueue?: () => Promise<void>; onSteerQueueItem?: (itemId: number) => Promise<{ appliedMode?: string } | void>; onEditQueueItem?: (itemId: number, text: string) => Promise<void>; onDeleteQueueItem?: (itemId: number) => Promise<void>; onOpenWakeup?: (initialPrompt: string, initialMode?: 'dep' | 'timer') => void; topDock?: React.ReactNode; latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'card' | 'nextSteps'> | null; hasPendingInteraction?: boolean; allowComposerPrediction?: boolean; onDismissComposerPrediction?: (botId: string) => void; onOpenModelsSettings?: () => void; replyTo?: MessageReplyTo | null; onCancelReply?: () => void; pendingForward?: PendingForward | null; onCancelForward?: () => void;
}
export const ChatComposer: React.FC<ChatComposerProps> = ({ composerWrapRef, fileInputRef, inputRef, acRef, inDesktopSidebar, activeBot, settings, harnesses, models = {}, modelNames = {}, lang, draft, dragging, resolvedUiMode, fallbackCacheTtlSec = 300, contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS, attachments, canSend, stopMode, availableModes, currentMode, modeBusy, acContext, acOpen, acIndex, acListLen, canChangeMode, filteredCommands, mentionItems, onSetDraft, onSetCursorPos, onSetDragging, onSetAcDismissed, onSetAcIndex, onUploadFiles, onPasteClipboard, onPasteFromClipboard, onPreviewAttachment, onRemoveAttachment, onRetryAttachment, onCopyImageAttachment, onCutImageAttachment, onDragStartImageAttachment, onDragEndImageAttachment, onSend, onCompactNow, compactBusy = false, onRotateNow, rotateBusy = false, rotateError, onClearRotateError, allowRotate = true, onSwitchMode, onLoadModels, onUpdateBotRuntime, onApplySlashCommand, onApplyMention, placeholder, openSettingsTrigger, allowWorkspaceSandbox = true, allowFollowGlobalPermMode = true, running = false, supportsSteer = false, queueHeld = false, queuedCount = 0, queuedItems = [], defaultRunningSendMode, onResumeQueue, onSteerQueueItem, onEditQueueItem, onDeleteQueueItem, onOpenWakeup, topDock, latestVisibleMessage, hasPendingInteraction = false, allowComposerPrediction = false, onDismissComposerPrediction, onOpenModelsSettings, replyTo, onCancelReply, pendingForward, onCancelForward }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const showContextCache = !resolvedUiMode || Boolean(resolvedUiMode.chatFlags?.contextCache ?? resolvedUiMode.categories.usageCost); const defaultPermMode = resolveGlobalPermissionMode(settings, availableModes, activeBot?.permissionMode); const isPermModeInherited = Boolean(allowFollowGlobalPermMode && activeBot && resolveExplicitBotPermissionMode(activeBot) === ''); const showNonDefaultPermTag = currentMode === 'plan' || (!isPermModeInherited && currentMode !== defaultPermMode) || (currentMode === 'ask' && defaultPermMode !== 'ask'); const uid = useId(); const [settingsOpen, setSettingsOpen] = useState(false); const [settingsMounted, setSettingsMounted] = useState(false); if (settingsOpen && !settingsMounted) setSettingsMounted(true); const [ctxOpen, setCtxOpen] = useState(false); const [plusMenuOpen, setPlusMenuOpen] = useState(false); const plusMenuRef = useRef<HTMLDivElement | null>(null); const photoInputRef = useRef<HTMLInputElement | null>(null); const cameraInputRef = useRef<HTMLInputElement | null>(null); const [modifierHeld, setModifierHeld] = useState(false); const [modeMenuOpen, setModeMenuOpen] = useState(false); const [stopGuardActive, setStopGuardActive] = useState(false); const prevStopModeRef = useRef(stopMode); const sendMenuRef = useRef<HTMLDivElement | null>(null); const longPressTimerRef = useRef<number | null>(null); const hasDraftOrAtt = Boolean(draft.trim()) || attachments.some((a) => !a.error && (Boolean(a.media?.id) || Boolean(a.file))) || Boolean(pendingForward); const isSlashDraft = !pendingForward && draft.trimStart().startsWith('/'); const isImmediateSlashDraft = !pendingForward && isImmediateSlashCommand(draft); const resolvedDefaultMode: RunningSendMode = defaultRunningSendMode || settings?.defaultRunningSendMode || 'steer'; const resumeMode = !running && queueHeld && !hasDraftOrAtt && (queuedItems.length > 0 || queuedCount > 0) && Boolean(onResumeQueue); const runningWithContent = running && hasDraftOrAtt && !isImmediateSlashDraft; const canFlipMode = runningWithContent && !isSlashDraft;
  const effectiveRunningMode: RunningSendMode = isSlashDraft ? 'queue' : modifierHeld ? resolvedDefaultMode === 'steer' ? 'queue' : 'steer' : resolvedDefaultMode; const oppositeRunningMode: RunningSendMode = effectiveRunningMode === 'steer' ? 'queue' : 'steer'; useEffect(() => { if (stopMode && !prevStopModeRef.current) { setStopGuardActive(true); const timer = window.setTimeout(() => setStopGuardActive(false), 500); prevStopModeRef.current = stopMode; return () => window.clearTimeout(timer); } prevStopModeRef.current = stopMode; if (!stopMode) setStopGuardActive(false); }, [stopMode]);
  useEffect(() => { if (!canFlipMode) { setModifierHeld(false); setModeMenuOpen(false); return; } const onKeyDown = (e: KeyboardEvent) => { if (e.key === 'Meta' || e.key === 'Control') setModifierHeld(true); }; const onKeyUp = (e: KeyboardEvent) => { if (e.key === 'Meta' || e.key === 'Control') setModifierHeld(false); }; const onBlur = () => setModifierHeld(false); window.addEventListener('keydown', onKeyDown); window.addEventListener('keyup', onKeyUp); window.addEventListener('blur', onBlur); return () => { window.removeEventListener('keydown', onKeyDown); window.removeEventListener('keyup', onKeyUp); window.removeEventListener('blur', onBlur); }; }, [canFlipMode]); useEffect(() => { if (!modeMenuOpen) return; const onDown = (e: MouseEvent) => { if (sendMenuRef.current && !sendMenuRef.current.contains(e.target as Node)) { setModeMenuOpen(false); } }; document.addEventListener('mousedown', onDown); return () => document.removeEventListener('mousedown', onDown); }, [modeMenuOpen]); const modelBtnRef = useRef<HTMLButtonElement | null>(null); const barEndRef = useRef<HTMLDivElement | null>(null);
  const ctxBtnRef = useRef<HTMLButtonElement | null>(null); const ctxPopRef = useRef<HTMLDivElement | null>(null); const fill = computeContextFillState(activeBot?.session, contextWindowTokens); const ringFill = activeBot ? (fill ?? { usedTokens: 0, windowTokens: activeBot.session?.contextWindowTokens && activeBot.session.contextWindowTokens > 0 ? activeBot.session.contextWindowTokens : contextWindowTokens > 0 ? contextWindowTokens : DEFAULT_CONTEXT_WINDOW_TOKENS, pct: 0, fillRatio: 0, level: 'normal' as const }) : null; const trackThermal = showContextCache && Boolean(fill) && Boolean(activeBot?.session?.lastCacheTouchAt); const [nowMs, setNowMs] = useState(() => Date.now()); useEffect(() => { if (!trackThermal) return; setNowMs(Date.now()); const tick = () => { if (!document.hidden) setNowMs(Date.now()); }; const id = window.setInterval(tick, 15000); document.addEventListener('visibilitychange', tick); return () => { window.clearInterval(id); document.removeEventListener('visibilitychange', tick); }; }, [trackThermal, activeBot?.id, activeBot?.session?.lastCacheTouchAt, activeBot?.session?.lastContextTokens]); const thermal = trackThermal ? computeCacheThermalState(activeBot?.session, fallbackCacheTtlSec, nowMs) : null; useEffect(() => { setSettingsOpen(false); setCtxOpen(false); setPlusMenuOpen(false); }, [activeBot?.id]);
  const [isNarrowViewport, setIsNarrowViewport] = useState(() => typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia(MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY).matches : false); useEffect(() => { if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return; const mq = window.matchMedia(MOBILE_ATTACHMENT_SHEET_MEDIA_QUERY); const sync = () => setIsNarrowViewport(mq.matches); sync(); mq.addEventListener('change', sync); return () => mq.removeEventListener('change', sync); }, []); const plusMode = resolveComposerPlusMode({ isNarrowViewport, hasWakeup: Boolean(onOpenWakeup) }); useEffect(() => { setPlusMenuOpen(false); }, [isNarrowViewport]);
  useEffect(() => { if (!plusMenuOpen || plusMode !== 'popover') return; const onDown = (e: MouseEvent) => { if (plusMenuRef.current && !plusMenuRef.current.contains(e.target as Node)) { setPlusMenuOpen(false); } }; const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setPlusMenuOpen(false); } }; document.addEventListener('mousedown', onDown); document.addEventListener('keydown', onKey, true); return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey, true); }; }, [plusMenuOpen, plusMode]);
  useEffect(() => { if (openSettingsTrigger && openSettingsTrigger > 0) { onSetAcDismissed(true); setSettingsOpen(true); } }, [openSettingsTrigger, onSetAcDismissed]); useEffect(() => { if (!ctxOpen) return; const onMouseDown = (e: MouseEvent) => { const target = e.target as Node | null; if (!target) return; if (ctxPopRef.current?.contains(target)) return; if (ctxBtnRef.current?.contains(target)) return; setCtxOpen(false); }; const onKeyDown = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setCtxOpen(false); } }; document.addEventListener('mousedown', onMouseDown); document.addEventListener('keydown', onKeyDown, true); return () => { document.removeEventListener('mousedown', onMouseDown); document.removeEventListener('keydown', onKeyDown, true); }; }, [ctxOpen]); useEffect(() => { if (!ringFill) setCtxOpen(false); }, [ringFill]); useEffect(() => { if (acOpen) { setSettingsOpen(false); setCtxOpen(false); setPlusMenuOpen(false); } }, [acOpen]); const effectiveHarnesses = harnesses ?? settings?.harnesses;
  const activeHarnessId = resolveEffectiveBotHarness(activeBot, settings); const activeHarnessInfo = effectiveHarnesses?.find((h) => h.id === activeHarnessId); const activeHarnessLabel = activeHarnessInfo?.label || activeHarnessId || t('defaultModelLabel'); const effectiveRawModel = resolveEffectiveBotModel(activeBot, settings); const activeCatalog = models[activeHarnessId]; const activeModelNames = modelNames[activeHarnessId]; const compactDisplay = splitCompactModelDisplay(effectiveRawModel, activeCatalog, activeHarnessLabel, activeModelNames); const fullModelLabel = compactDisplay.label; const shortModelLabel = formatCompactModelLabelWithLogo(fullModelLabel, { harnessId: activeHarnessId }); const hasShortModelLabel = shortModelLabel !== fullModelLabel; const preferShortModelLabel = hasShortModelLabel && (inDesktopSidebar || isNarrowViewport); const activeThinkingValue = compactDisplay.thinkingLevel || resolveActiveThinkingOption(activeBot?.modelOptions, activeHarnessInfo?.modelOptions); const activeThinkingLabel = activeThinkingValue ? formatThinkingLevelLabel(activeThinkingValue, t) : ''; useEffect(() => { if (activeHarnessId && effectiveRawModel && (!activeCatalog || activeCatalog.length === 0) && onLoadModels) { void onLoadModels(activeHarnessId, false); } }, [activeHarnessId, effectiveRawModel, activeCatalog, onLoadModels]);
  const permTriggerText = isPermModeInherited ? t('permModeFollowGlobal', { mode: t(`permMode_${currentMode}`) }) : t(`permMode_${currentMode}`); const modelTriggerTitle = activeBot ? [activeHarnessLabel, fullModelLabel && fullModelLabel !== activeHarnessLabel ? fullModelLabel : (effectiveRawModel && effectiveRawModel !== activeHarnessLabel ? effectiveRawModel : ''), activeThinkingLabel ? `${t('thinkingLevel')}: ${activeThinkingLabel}` : '', `${t('permMode')}: ${permTriggerText}`] .filter(Boolean) .join(' · ') : t('chatSettings'); const CTX_RING_R = 7; const ctxCircumference = 2 * Math.PI * CTX_RING_R; const ctxRingRatio = ringFill ? (ringFill.fillRatio > 0 ? Math.max(ringFill.fillRatio, 0.04) : 0) : 0; const ctxDashOffset = ctxCircumference * (1 - ctxRingRatio); const ctxRingClass = ringFill ? ringFill.level === 'high' ? 'ctx-ring-high' : ringFill.level === 'warn' ? 'ctx-ring-warn' : 'ctx-ring-normal' : 'ctx-ring-normal';
  const ctxTitle = thermal && fill ? thermal.isHot ? t('ctxFillThermalHotTitle', { used: formatTokenCount(fill.usedTokens), window: formatTokenCount(fill.windowTokens), pct: fill.pct, rem: formatDurationSec(thermal.remainingSec), ttl: formatDurationSec(thermal.ttlSec) }) : t('ctxFillThermalColdTitle', { used: formatTokenCount(fill.usedTokens), window: formatTokenCount(fill.windowTokens), pct: fill.pct, ttl: formatDurationSec(thermal.ttlSec) }) : ringFill ? t('ctxFillTitle', { used: formatTokenCount(ringFill.usedTokens), window: formatTokenCount(ringFill.windowTokens), pct: ringFill.pct }) : '';
  const hostedAsrConfigured = Boolean(activeBot && settings?.voiceAsr?.configured);
  const hostedAsrHostOffline = Boolean(activeBot && settings?.voiceAsr?.hostOffline);
  const hostedAsrAvailable = Boolean(
    activeBot &&
      (settings?.voiceAsr?.available !== undefined
        ? settings.voiceAsr.available
        : settings?.voiceAsr?.configured),
  );
  const voiceAsrReady = Boolean(activeBot && (hostedAsrAvailable || hostedAsrConfigured || isBrowserSpeechRecognitionSupported()));
  const voiceSupported = isWebVoiceSupported(hostedAsrAvailable || hostedAsrConfigured);
  useEffect(() => {
    const vp = settings?.voicePrefs;
    if (!vp) return;
    const langVal: WebVoiceLanguage = vp.language === 'zh' || vp.language === 'en' ? vp.language : 'auto';
    saveWebVoicePrefs({
      language: langVal,
      polishEnabled: vp.polishEnabled !== false,
      customVocabularyRaw: (vp.customVocabulary || []).join('\n'),
    });
  }, [settings?.voicePrefs]);
  const voiceHotwords = activeBot ? [activeBot.name].filter((s): s is string => Boolean(s && s.trim())) : [];
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const [isComposing, setIsComposing] = useState(false);
  const isComposingRef = useRef(false);
  useEffect(() => {
    isComposingRef.current = false;
    setIsComposing(false);
  }, [activeBot?.id]);
  const [voiceMounted, setVoiceMounted] = useState(false);
  const [voiceStartSeq, setVoiceStartSeq] = useState(0);
  const [voiceInitialMode, setVoiceInitialMode] = useState<WebVoiceRecordingMode>('locked');
  const [voiceState, setVoiceState] = useState<WebVoiceState>('idle');
  const voiceStateRef = useRef<WebVoiceState>('idle');
  voiceStateRef.current = voiceState;
  const voiceActionsRef = useRef<ChatVoiceHandle | null>(null);
  const [bgModelHintDismissed, setBgModelHintDismissed] = useState<boolean>(() => {
    try {
      return localStorage.getItem(COMPOSER_PRED_BG_HINT_DISMISSED_KEY) === '1';
    } catch {
      return false;
    }
  });
  const dismissBgModelHint = useCallback(() => {
    setBgModelHintDismissed(true);
    try {
      localStorage.setItem(COMPOSER_PRED_BG_HINT_DISMISSED_KEY, '1');
    } catch {}
  }, []);
  const voicePolishAnchorRef = useRef<VoiceDraftPolishAnchor | null>(null);
  const voiceHoldMachineRef = useRef(createVoiceHoldMachine());
  const voiceHoldTimerRef = useRef<number | null>(null);
  const voicePointerStartRef = useRef<{ id: number; x: number; y: number } | null>(null);
  const voicePointerHandledClickRef = useRef(false);
  const dispatchWebVoiceAction = useCallback((action: VoiceHoldAction) => {
    switch (action.type) {
      case 'none':
      case 'cancelled':
        break;
      case 'pressStarted': {
        if (voiceActionsRef.current) {
          void voiceActionsRef.current.start('hold');
        } else {
          setVoiceInitialMode('hold');
          setVoiceMounted(true);
          setVoiceStartSeq((s) => s + 1);
        }
        if (voiceHoldTimerRef.current !== null) window.clearTimeout(voiceHoldTimerRef.current);
        voiceHoldTimerRef.current = window.setTimeout(() => {
          voiceHoldTimerRef.current = null;
          const next = voiceHoldMachineRef.current.onHoldTimerFired(
            action.pressId,
            voiceStateRef.current === 'recording' || voiceActionsRef.current === null,
          );
          dispatchWebVoiceAction(next);
        }, VOICE_HOLD_DURATION_MS);
        break;
      }
      case 'promotedToHold':
        voiceActionsRef.current?.setRecordingMode('hold');
        voiceActionsRef.current?.setCancelPending(action.isCancelPending);
        break;
      case 'cancelPendingChanged':
        voiceActionsRef.current?.setRecordingMode('hold');
        voiceActionsRef.current?.setCancelPending(action.isCancelPending);
        break;
      case 'tapLocked':
        setVoiceInitialMode('locked');
        voiceActionsRef.current?.setRecordingMode('locked');
        break;
      case 'tapStop':
        voiceActionsRef.current?.stop();
        break;
      case 'holdEnded':
        voiceActionsRef.current?.setCancelPending(false);
        if (action.shouldCancel) {
          voiceActionsRef.current?.cancel();
        } else {
          voiceActionsRef.current?.stop();
        }
        break;
    }
  }, []);
  useEffect(() => {
    return () => {
      if (voiceHoldTimerRef.current !== null) {
        window.clearTimeout(voiceHoldTimerRef.current);
        voiceHoldTimerRef.current = null;
      }
    };
  }, []);
  const ghostPrediction = allowComposerPrediction && !pendingForward
    ? resolveActiveComposerPrediction({
        enabled: settings?.composerPredictionsEnabled !== false,
        activeBot,
        draft,
        isComposing,
        attachmentCount: attachments.length,
        running: running || stopMode,
        voiceActive: voiceState !== 'idle',
        hasPendingInteraction,
        latestVisibleMessage,
      })
    : '';
  const showBgModelHint = shouldShowComposerPredictionBgModelHint({
    allowComposerPrediction,
    settings,
    activeBot,
    draft,
    isComposing,
    attachmentCount: attachments.length,
    running: running || stopMode,
    voiceActive: voiceState !== 'idle',
    pendingForward: Boolean(pendingForward),
    latestVisibleMessage,
    dismissed: bgModelHintDismissed,
  });
  const acceptPrediction = useCallback(() => {
    if (!ghostPrediction) return;
    onSetAcDismissed(false);
    onSetDraft(ghostPrediction);
    onSetCursorPos(ghostPrediction.length);
    window.requestAnimationFrame(() => {
      const ta = inputRef.current;
      if (ta) {
        ta.focus();
        ta.setSelectionRange(ghostPrediction.length, ghostPrediction.length);
        if (ta.scrollHeight > ta.clientHeight) ta.scrollTop = ta.scrollHeight;
      }
    });
  }, [ghostPrediction, inputRef, onSetAcDismissed, onSetCursorPos, onSetDraft]);
  const dismissPrediction = useCallback(() => {
    if (!ghostPrediction || !activeBot?.id || !onDismissComposerPrediction) return;
    onDismissComposerPrediction(activeBot.id);
  }, [activeBot?.id, ghostPrediction, onDismissComposerPrediction]);
  const handleVoiceTranscript = (text: string) => {
    const cur = draftRef.current;
    const needsSpace = cur.length > 0 && !/\s$/.test(cur);
    const prefix = needsSpace ? ' ' : '';
    const insertStart = cur.length + prefix.length;
    const next = cur + prefix + text;
    voicePolishAnchorRef.current = { insertionStartOffset: insertStart, rawText: text };
    onSetDraft(next);
    onSetCursorPos(next.length);
    window.requestAnimationFrame(() => {
      const ta = inputRef.current;
      if (ta) {
        ta.focus();
        ta.setSelectionRange(next.length, next.length);
        if (ta.scrollHeight > ta.clientHeight) ta.scrollTop = ta.scrollHeight;
      }
    });
  };
  const handleVoicePolishReplacement = (rawText: string, polishedText: string) => {
    const anchor = voicePolishAnchorRef.current;
    if (!anchor || anchor.rawText !== rawText) return;
    const updated = applyVoicePolishReplacement(draftRef.current, anchor, polishedText);
    if (updated !== null) {
      voicePolishAnchorRef.current = null;
      onSetDraft(updated);
      onSetCursorPos(updated.length);
    }
  };
  useLayoutEffect(() => {
    const barEnd = barEndRef.current; const btn = modelBtnRef.current; if (!barEnd || !btn || !activeBot) return;
    const syncFit = () => {
      const style = window.getComputedStyle(barEnd); const gap = parseFloat(style.columnGap || style.gap || '6') || 6;
      let otherWidth = 0; let siblingCount = 0;
      for (const child of Array.from(barEnd.children)) { if (child === btn) continue; otherWidth += (child as HTMLElement).offsetWidth; siblingCount += 1; }
      const availW = barEnd.clientWidth - otherWidth - gap * siblingCount;
      btn.classList.remove('is-short', 'is-compact', 'is-icon-only'); btn.classList.add('is-measuring');
      if (preferShortModelLabel) {
        btn.classList.add('is-short');
        if (btn.offsetWidth <= availW) { btn.classList.remove('is-measuring'); return; }
        if (activeThinkingLabel) {
          btn.classList.add('is-compact');
          if (btn.offsetWidth <= availW) { btn.classList.remove('is-measuring'); return; }
          btn.classList.remove('is-compact');
        }
        btn.classList.remove('is-short');
        btn.classList.add('is-icon-only'); btn.classList.remove('is-measuring');
        return;
      }
      if (btn.offsetWidth <= availW) { btn.classList.remove('is-measuring'); return; }
      if (hasShortModelLabel) {
        btn.classList.add('is-short');
        if (btn.offsetWidth <= availW) { btn.classList.remove('is-measuring'); return; }
      }
      if (activeThinkingLabel) {
        btn.classList.add('is-compact');
        if (btn.offsetWidth <= availW) { btn.classList.remove('is-measuring'); return; }
        btn.classList.remove('is-compact');
      }
      btn.classList.remove('is-short');
      btn.classList.add('is-icon-only'); btn.classList.remove('is-measuring');
    };
    syncFit();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(syncFit); ro.observe(barEnd);
    return () => ro.disconnect();
  }, [activeBot, fullModelLabel, shortModelLabel, hasShortModelLabel, preferShortModelLabel, activeThinkingLabel, currentMode, Boolean(fill)]);
  const [focusedAttId, setFocusedAttId] = useState<string | null>(null);
  const [draggingAttId, setDraggingAttId] = useState<string | null>(null);
  const [attMenu, setAttMenu] = useState<ComposerAttachmentMenuState | null>(null);
  const attLongPressRef = useRef(createAttachmentLongPressTracker());
  useEffect(() => {
    const tracker = attLongPressRef.current;
    return () => tracker.cancel();
  }, []);
  useEffect(() => {
    setFocusedAttId(null);
    setDraggingAttId(null);
    setAttMenu(null);
  }, [activeBot?.id]);
  useEffect(() => {
    if (focusedAttId && !attachments.some((a) => a.id === focusedAttId)) {
      setFocusedAttId(null);
    }
    if (attMenu && !attachments.some((a) => a.id === attMenu.att.id)) {
      setAttMenu(null);
    }
  }, [attachments, attMenu, focusedAttId]);
  const handleCloseAttMenu = useCallback(() => setAttMenu(null), []);
  const handleAttCopy = useCallback((att: PendingAttachment) => {
    onCopyImageAttachment?.(att);
  }, [onCopyImageAttachment]);
  const handleAttCut = useCallback((att: PendingAttachment) => {
    onCutImageAttachment?.(att);
  }, [onCutImageAttachment]);
  return (
    <div ref={composerWrapRef} className="composer-wrap">
      {topDock}
      {attachments.length > 0 && (
        <div className="composer-attachments">
          {(() => {
            let imgCounter = 0;
            return attachments.map((att) => {
              const imgIdx = att.kind === 'image' ? ++imgCounter : 0;
              const isImgAtt = att.kind === 'image' && Boolean(att.previewUrl || att.media?.url);
              const isImgFocused = isImgAtt && focusedAttId === att.id;
              const isImgDragging = isImgAtt && draggingAttId === att.id;
              const attMime = att.mimeType || att.media?.mimeType || att.file?.type;
              const isTextPreviewable =
                att.kind !== 'image' &&
                Boolean(onPreviewAttachment) &&
                (typeof att.pastedText === 'string' ||
                  isPreviewableTextAttachment({ name: att.name, mimeType: attMime, url: att.media?.url, kind: att.kind }));
              const pastedCharCount = typeof att.charCount === 'number' ? att.charCount : typeof att.pastedText === 'string' ? att.pastedText.length : 0;
              const pastedMeta =
                pastedCharCount > 0
                  ? `${getTextAttachmentBadgeLabel(att.name, attMime)} · ${formatCompactCharCount(pastedCharCount)}`
                  : '';
              return (
                <div
                  key={att.id}
                  className={`att-chip${att.kind === 'image' ? ' is-img' : ''}${att.error ? ' is-err' : ''}${isImgFocused ? ' is-focused' : ''}${isImgDragging ? ' is-dragging' : ''}`}
                  title={att.error || att.name}
                >
                  {isImgAtt ? (
                    <button
                      type="button"
                      tabIndex={0}
                      draggable={Boolean(onDragStartImageAttachment)}
                      data-att-id={att.id}
                      data-testid="chat.composer.imgThumb"
                      className="att-thumb-btn"
                      aria-label={onPreviewAttachment ? `${t('imgPreviewTitle')}: ${att.name}` : att.name}
                      title={att.error || (onPreviewAttachment ? `${att.name} · ${t('imgPreviewTitle')}` : att.name)}
                      onFocus={() => setFocusedAttId(att.id)}
                      onBlur={(e) => {
                        const next = e.relatedTarget as Node | null;
                        if (next && e.currentTarget.contains(next)) return;
                        setFocusedAttId((cur) => (cur === att.id ? null : cur));
                      }}
                      onMouseDown={(e) => {
                        if (e.button === 0 || e.button === 2) {
                          e.currentTarget.focus();
                        }
                      }}
                      onClick={() => {
                        if (attLongPressRef.current.shouldSuppressClick(att.id)) return;
                        onPreviewAttachment?.(att);
                      }}
                      onContextMenu={(e) => {
                        if (!onCopyImageAttachment && !onCutImageAttachment) return;
                        e.preventDefault();
                        e.stopPropagation();
                        attLongPressRef.current.cancel();
                        e.currentTarget.focus();
                        setFocusedAttId(att.id);
                        setAttMenu({ att, x: e.clientX, y: e.clientY });
                      }}
                      onTouchStart={(e) => {
                        if ((!onCopyImageAttachment && !onCutImageAttachment) || e.touches.length !== 1) return;
                        const touch = e.touches[0];
                        attLongPressRef.current.start(att.id, touch.clientX, touch.clientY, (_id, x, y) => {
                          setFocusedAttId(att.id);
                          setAttMenu({ att, x, y });
                        });
                      }}
                      onTouchMove={(e) => {
                        if (e.touches.length !== 1) {
                          attLongPressRef.current.cancel();
                          return;
                        }
                        const touch = e.touches[0];
                        attLongPressRef.current.move(touch.clientX, touch.clientY);
                      }}
                      onTouchEnd={(e) => {
                        if (attLongPressRef.current.end()) {
                          e.preventDefault();
                        }
                      }}
                      onTouchCancel={() => {
                        attLongPressRef.current.cancel();
                      }}
                      onKeyDown={(e) => {
                        const action = resolveComposerAttachmentKeyAction(
                          {
                            key: e.key,
                            metaKey: e.metaKey,
                            ctrlKey: e.ctrlKey,
                            altKey: e.altKey,
                            shiftKey: e.shiftKey,
                            isComposing: isImeComposingKeyEvent({ isComposing: e.nativeEvent.isComposing, key: e.key, keyCode: e.keyCode }, isComposingRef.current),
                          },
                          {
                            hasFocusedImageAttachment: true,
                            targetIsEditable: isEditableTarget(e.target),
                            activeElementIsEditable: isEditableTarget(document.activeElement),
                            selectedText: typeof window !== 'undefined' ? window.getSelection()?.toString() || '' : '',
                          },
                        );
                        if (action === 'copy' && onCopyImageAttachment) {
                          e.preventDefault();
                          e.stopPropagation();
                          onCopyImageAttachment(att);
                        } else if (action === 'cut' && onCutImageAttachment) {
                          e.preventDefault();
                          e.stopPropagation();
                          onCutImageAttachment(att);
                        }
                      }}
                      onDragStart={(e) => {
                        if (!onDragStartImageAttachment) return;
                        attLongPressRef.current.cancel();
                        setAttMenu(null);
                        setDraggingAttId(att.id);
                        onDragStartImageAttachment(e, att);
                      }}
                      onDragEnd={() => {
                        setDraggingAttId((cur) => (cur === att.id ? null : cur));
                        onDragEndImageAttachment?.(att.id);
                      }}
                    >
                      <img src={att.previewUrl || att.media?.url} alt={att.name} className="att-thumb" draggable={false} />
                      <span className="att-img-idx">#{imgIdx}</span>
                    </button>
                  ) : isTextPreviewable && onPreviewAttachment ? (
                    <button
                      type="button"
                      className="att-file-btn"
                      aria-label={`${t('attachmentPreview')}: ${att.name}`}
                      title={att.error || `${att.name} · ${t('attachmentPreview')}`}
                      onClick={() => onPreviewAttachment(att)}
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" /><path d="M14 3v5h5" /></svg>
                      <span className="att-file-info">
                        <span className="att-name">{att.name}</span>
                        {pastedMeta && <span className="att-meta">{pastedMeta}</span>}
                      </span>
                    </button>
                  ) : (
                    <span className="att-file-body">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" /><path d="M14 3v5h5" /></svg>
                      <span className="att-name">{att.name}</span>
                    </span>
                  )}
                  {att.uploading && (<><span className="att-status">{typeof att.progress === 'number' && att.progress > 0 && att.progress < 100 ? `${att.progress}%` : t('uploading')}</span><progress className="att-progress" max={100} value={typeof att.progress === 'number' ? att.progress : 0} aria-label={t('uploading')} /></>)}
                  {att.error && att.file && onRetryAttachment && (<button type="button" className="att-retry" aria-label={t('retryUpload')} title={t('retryUpload')} onClick={() => onRetryAttachment(att.id)}> ↻ </button>)}
                  <button type="button" className="att-rm" aria-label={t('removeAttachment')} onClick={() => onRemoveAttachment(att.id)}> × </button>
                </div>
              );
            });
          })()}
        </div>
      )}
      <div className={`composer${dragging ? ' dragging' : ''}`} onClick={(e) => { const target = e.target as HTMLElement; if (target.closest('button, a, input, textarea, select, label, .att-chip, .ac-pop, .cset-layer, .ctx-pop-layer, .composer-plus-menu, .composer-voice-bar')) { return; } inputRef.current?.focus(); }}>
        <input ref={fileInputRef} type="file" multiple hidden onChange={(e) => { if (e.target.files && e.target.files.length > 0) { onUploadFiles(e.target.files); e.target.value = ''; } }} />
        <input ref={photoInputRef} type="file" accept="image/*" multiple hidden onChange={(e) => { if (e.target.files && e.target.files.length > 0) { onUploadFiles(e.target.files); e.target.value = ''; } }} />
        <input ref={cameraInputRef} type="file" accept="image/*" capture="environment" hidden onChange={(e) => { if (e.target.files && e.target.files.length > 0) { onUploadFiles(e.target.files); e.target.value = ''; } }} />
        {voiceMounted && (
          <Suspense fallback={null}>
            <ChatVoiceBar
              enabled={voiceAsrReady}
              hostedAsrAvailable={hostedAsrAvailable}
              hostedAsrConfigured={hostedAsrConfigured}
              hostOffline={hostedAsrHostOffline}
              contextualHotwords={voiceHotwords}
              lang={lang}
              startSeq={voiceStartSeq}
              initialMode={voiceInitialMode}
              actionsRef={voiceActionsRef}
              onStateChange={setVoiceState}
              onTranscript={handleVoiceTranscript}
              onPolishReplacement={handleVoicePolishReplacement}
            />
          </Suspense>
        )}
        {pendingForward && onCancelForward ? (
          <ComposerForwardBar forward={pendingForward} lang={lang} onCancel={onCancelForward} />
        ) : replyTo && onCancelReply ? (
          <ComposerReplyBar reply={replyTo} botName={activeBot?.name || 'Bot'} lang={lang} onCancel={onCancelReply} />
        ) : null}
        {showBgModelHint && (
          <div className="composer-pred-hint" data-testid="chat.composer.bgModelHint">
            <span className="composer-pred-hint-text">{t('composerPredictionComposerHint')}</span>
            <span className="composer-pred-hint-acts">
              {onOpenModelsSettings && (
                <button
                  type="button"
                  className="composer-pred-hint-btn"
                  data-testid="chat.composer.bgModelHintOpen"
                  onClick={onOpenModelsSettings}
                >
                  {t('bgModelOpenModelsSettings')}
                </button>
              )}
              <button
                type="button"
                className="composer-pred-hint-dismiss"
                data-testid="chat.composer.bgModelHintDismiss"
                aria-label={t('composerPredictionHintDismiss')}
                title={t('composerPredictionHintDismiss')}
                onClick={dismissBgModelHint}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="M18 6 6 18" />
                  <path d="m6 6 12 12" />
                </svg>
              </button>
            </span>
          </div>
        )}
        <div className={`composer-input-wrap${ghostPrediction ? ' has-ghost' : ''}`}>
          <textarea
            ref={inputRef}
            id={inDesktopSidebar ? `${uid}-input` : 'input'}
            data-testid={inDesktopSidebar ? undefined : 'chat.composer.input'}
            rows={1}
            placeholder={ghostPrediction || isComposing ? '' : (pendingForward ? t('msgForwardCommentPh') : (placeholder ?? (activeBot ? t('msgBotPh', { name: activeBot.name }) : t('msgPh'))))}
            value={draft}
            onCompositionStart={() => {
              isComposingRef.current = true;
              setIsComposing(true);
            }}
            onCompositionEnd={(e) => {
              isComposingRef.current = false;
              setIsComposing(false);
              const val = e.currentTarget.value;
              if (val !== draftRef.current) {
                onSetDraft(val);
                onSetCursorPos(e.currentTarget.selectionStart ?? val.length);
              }
            }}
            onBlur={() => {
              if (isComposingRef.current) {
                isComposingRef.current = false;
                setIsComposing(false);
              }
            }}
            onChange={(e) => { onSetAcDismissed(false); onSetDraft(e.target.value); onSetCursorPos(e.target.selectionStart ?? e.target.value.length); }}
            onClick={(e) => { onSetCursorPos((e.target as HTMLTextAreaElement).selectionStart ?? draft.length); }}
            onKeyUp={(e) => { if (!isImeComposingKeyEvent({ isComposing: e.nativeEvent.isComposing, key: e.key, keyCode: e.keyCode }, isComposingRef.current) && !['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'].includes(e.key)) { onSetCursorPos((e.target as HTMLTextAreaElement).selectionStart ?? draft.length); } }}
            onPaste={(e) => {
              if (onPasteClipboard) {
                if (onPasteClipboard(e.nativeEvent)) {
                  e.preventDefault();
                }
                return;
              }
              const files = extractClipboardFiles(e.nativeEvent);
              if (files.length > 0) {
                e.preventDefault();
                onUploadFiles(files);
              }
            }}
            onKeyDown={(e) => {
              const composing = isImeComposingKeyEvent({ isComposing: e.nativeEvent.isComposing, key: e.key, keyCode: e.keyCode }, isComposingRef.current);
              if (acOpen && !composing) { if (e.key === 'ArrowDown') { e.preventDefault(); onSetAcIndex((i) => (i + 1) % acListLen); return; } if (e.key === 'ArrowUp') { e.preventDefault(); onSetAcIndex((i) => (i - 1 + acListLen) % acListLen); return; } if (e.key === 'Escape') { e.preventDefault(); onSetAcDismissed(true); return; } if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) { e.preventDefault(); if (acContext?.kind === 'slash' && filteredCommands[acIndex]) { onApplySlashCommand(filteredCommands[acIndex]); } else if (acContext?.kind === 'mention' && mentionItems[acIndex]) { onApplyMention(mentionItems[acIndex]); } return; } }
              if (shouldAcceptPredictionOnTab({ key: e.key, shiftKey: e.shiftKey, metaKey: e.metaKey, ctrlKey: e.ctrlKey, altKey: e.altKey, isComposing: composing, acOpen, draft, ghostPrediction })) { e.preventDefault(); acceptPrediction(); return; }
              if (shouldDismissPredictionOnEscape({ key: e.key, isComposing: composing, acOpen, hasReplyOrForward: Boolean(pendingForward || replyTo), draft, ghostPrediction }) && onDismissComposerPrediction && activeBot?.id) { e.preventDefault(); dismissPrediction(); return; }
              if (e.key === 'Escape' && !composing && pendingForward && onCancelForward) { e.preventDefault(); onCancelForward(); return; }
              if (e.key === 'Escape' && !composing && replyTo && onCancelReply) { e.preventDefault(); onCancelReply(); return; } if (e.key === 'Tab' && e.shiftKey && !draft && !composing && canChangeMode && availableModes.length > 1) { e.preventDefault(); const curIdx = availableModes.indexOf(currentMode); const nextMode = availableModes[(curIdx + 1) % availableModes.length]; void onSwitchMode(nextMode); return; }
              if (e.key === 'Enter' && !e.shiftKey && !composing) { e.preventDefault(); if (stopMode) { if (!stopGuardActive) void onSend(); } else if (resumeMode) { void onResumeQueue?.(); } else if (runningWithContent) { const mode: RunningSendMode = isSlashDraft ? 'queue' : e.metaKey || e.ctrlKey ? resolvedDefaultMode === 'steer' ? 'queue' : 'steer' : resolvedDefaultMode; void onSend(mode); } else { void onSend(); } }
            }}
          />
          {ghostPrediction && (
            <div className="composer-ghost" data-testid="chat.composer.ghost">
              <div className="composer-ghost-body">
                <span className="composer-ghost-text" aria-hidden="true">{ghostPrediction}</span>
              </div>
              <span className="composer-ghost-actions">
                <button
                  type="button"
                  className="composer-ghost-accept"
                  data-testid="chat.composer.ghostAccept"
                  aria-label={t('composerPredictionAccept')}
                  title={t('composerPredictionAccept')}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={acceptPrediction}
                >
                  <span className="composer-ghost-kbd" aria-hidden="true">Tab</span>
                  <svg className="composer-ghost-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M5 12h11" />
                    <path d="m12 7 5 5-5 5" />
                    <path d="M19 6v12" />
                  </svg>
                </button>
                {onDismissComposerPrediction && activeBot?.id && (
                  <button
                    type="button"
                    className="composer-ghost-dismiss"
                    data-testid="chat.composer.ghostDismiss"
                    aria-label={t('composerPredictionDismiss')}
                    title={t('composerPredictionDismiss')}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={dismissPrediction}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="M18 6 6 18" />
                      <path d="m6 6 12 12" />
                    </svg>
                  </button>
                )}
              </span>
            </div>
          )}
        </div>
        <div className="composer-bar">
          <div ref={plusMenuRef} className="composer-plus-wrap">
            {plusMenuOpen && plusMode === 'popover' && onOpenWakeup && (
              <div className="composer-plus-menu" role="menu" data-testid="chat.composer.plusMenu">
                <button
                  type="button"
                  role="menuitem"
                  className="send-mode-item send-mode-item-col"
                  onClick={() => {
                    setPlusMenuOpen(false);
                    fileInputRef.current?.click();
                  }}
                >
                  <span className="send-mode-item-row">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48" />
                    </svg>
                    <span>{t('chooseFile')}</span>
                  </span>
                  <span className="send-mode-item-desc">{t('chooseFileDesc')}</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="send-mode-item send-mode-item-col"
                  onClick={() => {
                    setPlusMenuOpen(false);
                    onOpenWakeup(draft, 'dep');
                  }}
                >
                  <span className="send-mode-item-row">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                      <circle cx="12" cy="12" r="9" />
                      <path d="M12 7v5l3 2" />
                    </svg>
                    <span>{t('wakeupMenuLabel')}</span>
                  </span>
                  <span className="send-mode-item-desc">{t('wakeupMenuDesc')}</span>
                </button>
              </div>
            )}
            <button
              id={inDesktopSidebar ? `${uid}-plus` : 'plusBtn'}
              data-testid={inDesktopSidebar ? undefined : 'chat.composer.attach'}
              type="button"
              className={`composer-plus${plusMenuOpen ? ' open' : ''}`}
              aria-label={plusMode === 'sheet' ? t('attachSheetTitle') : onOpenWakeup ? t('composerMoreActions') : t('attachFile')}
              title={plusMode === 'sheet' ? t('attachSheetTitle') : onOpenWakeup ? t('composerMoreActions') : t('attachFile')}
              aria-haspopup={plusMode === 'sheet' ? 'dialog' : plusMode === 'popover' ? 'menu' : undefined}
              aria-expanded={plusMode !== 'direct_file' ? plusMenuOpen : undefined}
              disabled={!activeBot}
              onClick={() => {
                if (plusMode === 'direct_file') {
                  fileInputRef.current?.click();
                  return;
                }
                onSetAcDismissed(true);
                setSettingsOpen(false);
                setCtxOpen(false);
                if (plusMode === 'sheet' && !plusMenuOpen) {
                  inputRef.current?.blur();
                }
                setPlusMenuOpen((v) => !v);
              }}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <path d="M12 5v14M5 12h14" />
              </svg>
            </button>
          </div>

          <div ref={barEndRef} className="composer-bar-end">
            {showContextCache && ringFill && (<button ref={ctxBtnRef} data-testid={inDesktopSidebar ? undefined : 'chat.composer.contextRing'} type="button" className={`composer-ctx-btn${ctxOpen ? ' open' : ''}`} aria-label={t('ctxUsageLabel')} title={ctxTitle || t('ctxUsageLabel')} aria-haspopup="dialog" aria-expanded={ctxOpen} onClick={() => { onSetAcDismissed(true); setSettingsOpen(false); setCtxOpen((v) => !v); }}><svg className={`ctx-ring ${ctxRingClass}`} viewBox="0 0 18 18" fill="none" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><circle cx="9" cy="9" r="7" className="ctx-ring-track" /><circle cx="9" cy="9" r="7" className="ctx-ring-arc" strokeDasharray={ctxCircumference} strokeDashoffset={ctxDashOffset} /></svg></button>)}
            {activeBot && (<button ref={modelBtnRef} id={inDesktopSidebar ? undefined : 'composerModelBtn'} data-testid="chat.composer.modelTrigger" type="button" className={`composer-model-btn${settingsOpen ? ' open' : ''}`} aria-label={modelTriggerTitle} aria-haspopup="dialog" aria-expanded={settingsOpen} title={modelTriggerTitle} disabled={modeBusy || !onUpdateBotRuntime} onClick={() => { onSetAcDismissed(true); setCtxOpen(false); setSettingsOpen((v) => !v); }}><HarnessIcon id={activeBot.harness || ''} />{hasShortModelLabel ? (<><span className="composer-model-label composer-model-label-full">{fullModelLabel}</span><span className="composer-model-label composer-model-label-short">{shortModelLabel}</span></>) : (<span className="composer-model-label">{fullModelLabel}</span>)}{activeThinkingLabel && (<span className="composer-model-level">{activeThinkingLabel}</span>)} {showNonDefaultPermTag && (<span className={`composer-plan-tag${currentMode === 'plan' ? '' : ' is-ask'}`}>{t(`permMode_${currentMode}`)}</span>)}<svg className="composer-model-chev" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M4.5 6.5L8 10l3.5-3.5" /></svg></button>)}

            {voiceAsrReady && voiceSupported && (
              <button
                type="button"
                data-testid={inDesktopSidebar ? undefined : 'chat.composer.voice'}
                className={`composer-voice-btn${voiceState === 'recording' ? ' recording' : ''}`}
                aria-label={voiceState === 'recording' ? t('voiceStopDictation') : t('voiceBtnAccessibility')}
                aria-pressed={voiceState === 'recording'}
                title={voiceState === 'recording' ? t('voiceStopDictation') : t('voiceBtnAccessibility')}
                disabled={voiceState === 'transcribing' || voiceState === 'polishing'}
                onPointerEnter={() => {
                  if (!voiceMounted) void loadChatVoiceBar();
                }}
                onFocus={() => {
                  if (!voiceMounted) void loadChatVoiceBar();
                }}
                onPointerDown={(e) => {
                  if (e.button !== 0 && e.pointerType === 'mouse') return;
                  voicePointerHandledClickRef.current = true;
                  voicePointerStartRef.current = { id: e.pointerId, x: e.clientX, y: e.clientY };
                  try {
                    e.currentTarget.setPointerCapture(e.pointerId);
                  } catch {
                    // Ignore capture errors on synthetic events.
                  }
                  dispatchWebVoiceAction(voiceHoldMachineRef.current.onPressDown(voiceStateRef.current === 'idle'));
                }}
                onPointerMove={(e) => {
                  const origin = voicePointerStartRef.current;
                  if (!origin || origin.id !== e.pointerId) return;
                  dispatchWebVoiceAction(
                    voiceHoldMachineRef.current.onMove(e.clientX - origin.x, e.clientY - origin.y),
                  );
                }}
                onPointerUp={(e) => {
                  const origin = voicePointerStartRef.current;
                  if (!origin || origin.id !== e.pointerId) return;
                  voicePointerStartRef.current = null;
                  if (voiceHoldTimerRef.current !== null) {
                    window.clearTimeout(voiceHoldTimerRef.current);
                    voiceHoldTimerRef.current = null;
                  }
                  dispatchWebVoiceAction(voiceHoldMachineRef.current.onRelease());
                }}
                onPointerCancel={(e) => {
                  const origin = voicePointerStartRef.current;
                  if (!origin || origin.id !== e.pointerId) return;
                  voicePointerStartRef.current = null;
                  if (voiceHoldTimerRef.current !== null) {
                    window.clearTimeout(voiceHoldTimerRef.current);
                    voiceHoldTimerRef.current = null;
                  }
                  dispatchWebVoiceAction(voiceHoldMachineRef.current.onInterrupted());
                }}
                onClick={() => {
                  if (voicePointerHandledClickRef.current) {
                    voicePointerHandledClickRef.current = false;
                    return;
                  }
                  if (voiceState === 'recording') {
                    voiceActionsRef.current?.stop();
                  } else if (voiceState === 'idle') {
                    if (voiceActionsRef.current) {
                      void voiceActionsRef.current.start('locked');
                    } else {
                      setVoiceInitialMode('locked');
                      setVoiceMounted(true);
                      setVoiceStartSeq((s) => s + 1);
                    }
                  }
                }}
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <rect x="9" y="2" width="6" height="12" rx="3" />
                  <path d="M5 10a7 7 0 0 0 14 0" />
                  <path d="M12 19v3" />
                </svg>
              </button>
            )}

            <div ref={sendMenuRef} className="send-wrap">
              {modeMenuOpen && canFlipMode && (<div className="send-mode-menu" role="menu"><button type="button" role="menuitem" className="send-mode-item" onClick={() => { setModeMenuOpen(false); void onSend('steer'); }}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7" /></svg><span>{supportsSteer ? t('sendSteer') : t('sendSteerQueuedFront')}</span></button><button type="button" role="menuitem" className="send-mode-item" onClick={() => { setModeMenuOpen(false); void onSend('queue'); }}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M4 7h12M4 12h12M4 17h8" /><path d="M18 14v6M15 17h6" /></svg><span>{t('sendQueue')}</span></button></div>)}
              <button
                id={inDesktopSidebar ? `${uid}-send` : 'sendBtn'} data-testid={inDesktopSidebar ? undefined : 'chat.composer.send'} type="button" className={`send${stopMode ? ' stop' : resumeMode ? ' resume' : runningWithContent && effectiveRunningMode === 'queue' ? ' queue' : ''}`} disabled={stopMode ? stopGuardActive : !(canSend || resumeMode)} aria-label={ stopMode ? t('stop') : resumeMode ? t('sendResume') : runningWithContent ? effectiveRunningMode === 'queue' ? t('sendQueue') : supportsSteer ? t('sendSteer') : t('sendSteerQueuedFront') : t('send') } title={ stopMode ? t('stop') : resumeMode ? t('sendResume') : canFlipMode ? `${effectiveRunningMode === 'queue' ? t('sendQueue') : supportsSteer ? t('sendSteer') : t('sendSteerQueuedFront')} · ${t('steerModifierHint', { mode: oppositeRunningMode === 'queue' ? t('runningSendModeQueue') : t('runningSendModeSteer') })}` : t('send') } onContextMenu={(e) => { if (!canFlipMode) return; e.preventDefault(); setModeMenuOpen((v) => !v); }}
                onTouchStart={() => { if (!canFlipMode) return; longPressTimerRef.current = window.setTimeout(() => { setModeMenuOpen(true); }, 420); }} onTouchEnd={() => { if (longPressTimerRef.current !== null) { window.clearTimeout(longPressTimerRef.current); longPressTimerRef.current = null; } }} onTouchCancel={() => { if (longPressTimerRef.current !== null) { window.clearTimeout(longPressTimerRef.current); longPressTimerRef.current = null; } }} onClick={(e) => { setModeMenuOpen(false); voicePolishAnchorRef.current = null; voiceActionsRef.current?.cancelBackgroundPolish(); if (stopMode) { if (stopGuardActive) return; void onSend(); return; } if (resumeMode && onResumeQueue) { void onResumeQueue(); return; } if (runningWithContent) { const mode: RunningSendMode = isSlashDraft ? 'queue' : e.metaKey || e.ctrlKey ? resolvedDefaultMode === 'steer' ? 'queue' : 'steer' : effectiveRunningMode; void onSend(mode); return; } void onSend(); }}
              >
                {stopMode ? (<svg viewBox="0 0 24 24" fill="currentColor"><rect x="7" y="7" width="10" height="10" rx="2" /></svg>) : resumeMode ? (<svg viewBox="0 0 24 24" fill="currentColor"><path d="M8 6.5v11l9-5.5-9-5.5z" /></svg>) : runningWithContent && effectiveRunningMode === 'queue' ? (<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round"><path d="M4 7h12M4 12h12M4 17h8" /><path d="M18 14v6M15 17h6" /></svg>) : (<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round"><path d="M12 19V5M5 12l7-7 7 7" /></svg>)}
              </button>
            </div>
          </div>
        </div>

        {showContextCache && ringFill && ctxOpen && (() => {
          const isCompacting = Boolean(activeBot?.compacting);
          const compactDisabled = !onCompactNow || !activeBot || compactBusy || rotateBusy || running || Boolean(activeBot?.busy) || isCompacting || ringFill.usedTokens <= 0;
          const rotateDisabled = !onRotateNow || !activeBot || compactBusy || rotateBusy || running || Boolean(activeBot?.busy) || isCompacting || ringFill.usedTokens <= 0;
          return (
            <div ref={ctxPopRef} className="ctx-pop-layer" role="dialog" aria-label={t('ctxUsageLabel')}>
              <div className="ctx-pop">
                <div className="ctx-pop-row"><span className="ctx-pop-lbl">{t('ctxUsageLabel')}</span><span className={`ctx-pop-val lvl-${ringFill.level}`}>{formatTokenCount(ringFill.usedTokens)} / {formatTokenCount(ringFill.windowTokens)} · {ringFill.pct}% </span></div>
                <div className="p-ctx-bar" role="progressbar" aria-valuenow={ringFill.pct} aria-valuemin={0} aria-valuemax={100} aria-label={t('ctxUsageLabel')}><div className={`p-ctx-bar-fill lvl-${ringFill.level}`} style={{ width: `${Math.round(ringFill.fillRatio * 100)}%` }} /></div>
                {thermal && (<div className="ctx-pop-foot"><span className={`ctx-pill ${thermal.isHot ? 'hot' : 'cold'}`}><span className="ctx-pill-dot" aria-hidden="true" /><span>{thermal.isHot ? t('ctxCacheHotRemaining', { rem: formatDurationSec(thermal.remainingSec) }) : t('ctxCacheColdLabel')}</span></span><span className="ctx-pop-ttl">{formatDurationSec(thermal.ttlSec)}</span></div>)}
                <div className="ctx-pop-actions">
                  <button
                    type="button"
                    className="ctx-compact-btn"
                    data-testid="ctx-compact-now-btn"
                    title={t('ctxCompactNowHint')}
                    disabled={compactDisabled}
                    onClick={() => {
                      if (compactDisabled) return;
                      onClearRotateError?.();
                      setCtxOpen(false);
                      void onCompactNow?.();
                    }}
                  >
                    {isCompacting ? t('compactingContext') : t('ctxCompactNow')}
                  </button>
                  {allowRotate && onRotateNow && (
                    <button
                      type="button"
                      className="ctx-compact-btn ctx-rotate-btn"
                      data-testid="ctx-rotate-now-btn"
                      title={t('ctxRotateNowHint')}
                      disabled={rotateDisabled}
                      onClick={() => {
                        if (rotateDisabled || !onRotateNow) return;
                        void onRotateNow().then((ok) => {
                          if (ok) setCtxOpen(false);
                        });
                      }}
                    >
                      {rotateBusy ? t('ctxRotatingStatus') : t('ctxRotateNow')}
                    </button>
                  )}
                  {rotateError ? <div className="ctx-pop-err" role="alert">{rotateError}</div> : null}
                </div>
              </div>
            </div>
          );
        })()}

        {settingsMounted && activeBot && onUpdateBotRuntime && (<Suspense fallback={null}><ChatSettingsPopover open={settingsOpen} activeBot={activeBot} settings={settings} harnesses={effectiveHarnesses} models={models} modelNames={modelNames} lang={lang} anchorRef={modelBtnRef} allowWorkspaceSandbox={allowWorkspaceSandbox} allowFollowGlobalPermMode={allowFollowGlobalPermMode} onLoadModels={onLoadModels} onUpdateBotRuntime={onUpdateBotRuntime} onClose={() => setSettingsOpen(false)} /></Suspense>)}

        {acOpen && (
          <div ref={acRef} className="ac-pop open" role="listbox">
            {acContext?.kind === 'slash'
              ? filteredCommands.map((cmd, idx) => { const srcKey = cmd.source === 'hub' ? 'cmdSourceHub' : cmd.source === 'skill' ? 'cmdSourceSkill' : cmd.source === 'workflow' ? 'cmdSourceWorkflow' : 'cmdSourceHarness'; return (<button key={`${cmd.source}-${cmd.name}`} type="button" role="option" aria-selected={idx === acIndex} className={`ac-item${idx === acIndex ? ' active' : ''}`} onMouseEnter={() => onSetAcIndex(idx)} onClick={() => onApplySlashCommand(cmd)}><span className="ac-main"><span className="ac-title"> /{cmd.name} {cmd.argumentHint ? <span className="ac-hint"> {cmd.argumentHint}</span> : null}</span>{cmd.description ? <span className="ac-desc">{cmd.description}</span> : null}</span><span className={`ac-tag src-${cmd.source}`}>{t(srcKey)}</span></button>); })
              : (() => {
                  const collabEntries: Array<{ item: MentionCandidate; idx: number }> = [];
                  const fileEntries: Array<{ item: MentionCandidate; idx: number }> = [];
                  mentionItems.forEach((item, idx) => {
                    if (item.kind === 'file') fileEntries.push({ item, idx });
                    else collabEntries.push({ item, idx });
                  });
                  const renderMentionBtn = (item: MentionCandidate, idx: number) => {
                    const isFile = item.kind === 'file';
                    const badgeLabel = isFile
                      ? t('mentionActionFile')
                      : `${t(item.kind === 'bot' ? 'mentionBot' : 'mentionAgent')} · ${t('mentionActionCollab')}`;
                    return (
                      <button key={`${item.kind}-${item.value}`} type="button" role="option" aria-selected={idx === acIndex} className={`ac-item${idx === acIndex ? ' active' : ''}`} onMouseEnter={() => onSetAcIndex(idx)} onClick={() => onApplyMention(item)}>
                        <span className="ac-main">
                          <span className="ac-title">{isFile ? item.value : `@${item.value}`}</span>
                          {item.description && item.description !== item.value ? (<span className="ac-desc">{item.description}</span>) : null}
                        </span>
                        <span className={`ac-tag kind-${item.kind}`}>{badgeLabel}</span>
                      </button>
                    );
                  };
                  return (
                    <>
                      {collabEntries.length > 0 && (
                        <>
                          <div className="ac-group-hd" role="presentation">{t('mentionGroupCollab')}</div>
                          {collabEntries.map(({ item, idx }) => renderMentionBtn(item, idx))}
                        </>
                      )}
                      {fileEntries.length > 0 && (
                        <>
                          <div className={`ac-group-hd${collabEntries.length > 0 ? ' has-sep' : ''}`} role="presentation">{t('mentionGroupFiles')}</div>
                          {fileEntries.map(({ item, idx }) => renderMentionBtn(item, idx))}
                        </>
                      )}
                    </>
                  );
                })()}
          </div>
        )}
      </div>
      {plusMode === 'sheet' && plusMenuOpen && (
        <ComposerAttachmentSheet
          open={plusMenuOpen}
          lang={lang}
          attachments={attachments}
          onClose={() => setPlusMenuOpen(false)}
          onPickPhotos={() => photoInputRef.current?.click()}
          onTakePhoto={() => cameraInputRef.current?.click()}
          onPickFiles={() => fileInputRef.current?.click()}
          onScheduleWakeup={onOpenWakeup ? () => onOpenWakeup(draft, 'dep') : undefined}
          onPasteClipboard={onPasteFromClipboard ? () => { void onPasteFromClipboard(); } : undefined}
          onPreviewAttachment={onPreviewAttachment}
          onRemoveAttachment={onRemoveAttachment}
        />
      )}
      {(onCopyImageAttachment || onCutImageAttachment) && attMenu && (
        <ComposerAttachmentMenu
          menu={attMenu}
          lang={lang}
          onCopy={handleAttCopy}
          onCut={handleAttCut}
          onClose={handleCloseAttMenu}
        />
      )}
    </div>
  );
};
