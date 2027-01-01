import React, { Suspense, lazy, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'; import type { BotPermissionModeValue, BotStatus, ChatMessage, HarnessInfo, MessageMedia, MessageReplyTo, PendingAttachment, PendingForward, PermissionMode, QueuedItem, ResolvedLang, ResolvedUIMode, RunningSendMode, SettingsData, SlashCommandItem } from '../../types'; import { api, deleteStagedAttachment, uploadBotAttachment } from '../../lib/api'; import { chatDraftStore } from '../../lib/chatDrafts'; import { clearActiveComposerAttachmentDrag, copyAttachmentImage, cutAttachmentImage, populateComposerImageDragTransfer, setActiveComposerAttachmentDrag } from '../../lib/composerAttachmentActions'; import { readBrowserClipboardPayload } from '../../lib/composerAttachmentSheet'; import { extractClipboardFiles, isEditableTarget, isImageFile } from '../../lib/composerFiles'; import { DEFAULT_CONTEXT_WINDOW_TOKENS } from '../../lib/contextStats'; import { translate } from '../../lib/i18n'; import { insertImageTokens, removeImageTokenFromDraft } from '../../lib/inlineImages'; import { buildStagedImageGallery, isPreviewableImageMedia } from '../../lib/imageGallery'; import { MAX_TEXT_ATTACHMENT_BYTES, buildPastedTextFileName, canRevertPastedTextToDraft, countTextLines, detectPastedTextFormat, mergeRevertedTextIntoDraft, mimeTypeForPastedTextExt, shouldConvertPastedTextToAttachment } from '../../lib/pastedTextAttachment'; import { formatUploadError } from '../../lib/uploadError'; import { useChatDraft, useDraftAttachments, useDraftPendingForward } from '../../hooks/useChatDraft'; import { ChatComposer } from './ChatComposer'; import type { BotRuntimePatch } from './ChatSettingsPopover'; import type { TextAttachmentRevertResult } from './TextAttachmentPreviewModal'; import { useChatAutocomplete } from './useChatAutocomplete'; const ImageLightbox = lazy(() => import('./ImageLightbox').then((m) => ({ default: m.ImageLightbox }))); const TextAttachmentPreviewModal = lazy(() => import('./TextAttachmentPreviewModal').then((m) => ({ default: m.TextAttachmentPreviewModal }))); const EMPTY_QUEUED_ITEMS: QueuedItem[] = []; const EMPTY_COMMANDS: SlashCommandItem[] = []; const WAKEUP_SLASH_RE = /^\/(wait|after)(?:\s+([\s\S]*))?$/i; const MAX_COMPOSER_HEIGHT_PX = 200; const MAX_LINE_SCAN_CAP = 12;
export interface ChatComposerControllerProps {
  draftKey: string | null;
  scopeId?: string;
  uploadBotId?: string;
  acBotId?: string;
  pasteEnabled: boolean;
  pasteMode: 'chat' | 'subchat';
  optimisticClear?: boolean;
  composerWrapRef: React.RefObject<HTMLDivElement | null>;
  inputRef: React.RefObject<HTMLTextAreaElement | null>;
  uploadFilesRef: React.MutableRefObject<((files: FileList | File[]) => void) | null>;
  inDesktopSidebar: boolean;
  activeBot?: BotStatus;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  dragging: boolean;
  resolvedUiMode?: ResolvedUIMode;
  fallbackCacheTtlSec?: number;
  contextWindowTokens?: number;
  availableModes: PermissionMode[];
  currentMode: PermissionMode;
  modeBusy: boolean;
  canChangeMode: boolean;
  pendingInsert?: { seq: number; botId?: string; text: string; } | null;
  onConsumePendingInsert?: (seq: number) => void;
  onSetDragging: (v: boolean) => void;
  onBeforeSend?: () => void;
  onSendMessage: (
    text: string,
    mediaIds?: string[],
    mode?: 'steer' | 'queue',
    replyTo?: MessageReplyTo | null,
    attachments?: PendingAttachment[],
    pendingForward?: PendingForward | null
  ) => Promise<boolean | void>;
  replyTo?: MessageReplyTo | null;
  onCancelReply?: () => void;
  onRestoreReply?: (reply: MessageReplyTo) => void;
  onInterrupt: () => Promise<void>;
  onSwitchMode: (next: BotPermissionModeValue) => Promise<void>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onUpdateBotRuntime?: (botId: string, patch: BotRuntimePatch) => Promise<boolean>;
  placeholder?: string;
  openSettingsTrigger?: number;
  allowWorkspaceSandbox?: boolean;
  allowFollowGlobalPermMode?: boolean;
  allowRotate?: boolean;
  running?: boolean;
  supportsSteer?: boolean;
  queueHeld?: boolean;
  queuedCount?: number;
  queuedItems?: QueuedItem[];
  defaultRunningSendMode?: RunningSendMode;
  onResumeQueue?: () => Promise<void>;
  onSteerQueueItem?: (itemId: number) => Promise<{ appliedMode?: string } | void>;
  onEditQueueItem?: (itemId: number, text: string) => Promise<void>;
  onDeleteQueueItem?: (itemId: number) => Promise<void>;
  onOpenWakeup?: (initialPrompt: string, initialMode?: 'dep' | 'timer') => void;
  topDock?: React.ReactNode;
  latestVisibleMessage?: Pick<ChatMessage, 'id' | 'role' | 'card' | 'nextSteps'> | null;
  hasPendingInteraction?: boolean;
  onDismissComposerPrediction?: (botId: string) => void;
  onOpenModelsSettings?: () => void;
  onToast?: (msg: string) => void;
  onComposerResize?: () => void;
}
const ChatComposerControllerInner: React.FC<ChatComposerControllerProps> = ({ draftKey, scopeId, uploadBotId, acBotId, pasteEnabled, pasteMode, optimisticClear = false, composerWrapRef, inputRef, uploadFilesRef, inDesktopSidebar, activeBot, settings, harnesses, models, modelNames, lang, dragging, resolvedUiMode, fallbackCacheTtlSec = 300, contextWindowTokens = DEFAULT_CONTEXT_WINDOW_TOKENS, availableModes, currentMode, modeBusy, canChangeMode, pendingInsert, onConsumePendingInsert, onSetDragging, onBeforeSend, onSendMessage, replyTo, onCancelReply, onRestoreReply, onInterrupt, onSwitchMode, onLoadModels, onUpdateBotRuntime, placeholder, openSettingsTrigger, allowWorkspaceSandbox = true, allowFollowGlobalPermMode = true, allowRotate = true, running = false, supportsSteer = false, queueHeld = false, queuedCount = 0, queuedItems = EMPTY_QUEUED_ITEMS, defaultRunningSendMode, onResumeQueue, onSteerQueueItem, onEditQueueItem, onDeleteQueueItem, onOpenWakeup, topDock, latestVisibleMessage, hasPendingInteraction = false, onDismissComposerPrediction, onOpenModelsSettings, onToast, onComposerResize }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const [draft, setDraft] = useChatDraft(draftKey); const [cursorPos, setCursorPos] = useState(0); const [attachments, setAttachments] = useDraftAttachments(draftKey); const [pendingForward, setPendingForward] = useDraftPendingForward(draftKey); const handleCancelForward = useCallback(() => { setPendingForward(null); }, [setPendingForward]); const [sendingByScope, setSendingByScope] = useState<Record<string, number>>({});
  const [rotatingByScope, setRotatingByScope] = useState<Record<string, boolean>>({});
  const [rotateErrorByScope, setRotateErrorByScope] = useState<Record<string, string>>({});
  const sending = Boolean(scopeId && (sendingByScope[scopeId] ?? 0) > 0);
  const rotating = Boolean(scopeId && rotatingByScope[scopeId]);
  const rotateError = scopeId ? rotateErrorByScope[scopeId] : undefined; const [previewStagedId, setPreviewStagedId] = useState<string | null>(null); const fileInputRef = useRef<HTMLInputElement>(null); const uploadControllersRef = useRef<Map<string, AbortController>>(new Map()); const uploadPromisesRef = useRef<Map<string, Promise<{ media: MessageMedia }>>>(new Map()); const mountedRef = useRef(true); const scopeIdRef = useRef<string | undefined>(scopeId); scopeIdRef.current = scopeId; const draftRef = useRef(draft); draftRef.current = draft; const attachmentsRef = useRef(attachments); attachmentsRef.current = attachments; const clipboardPasteRef = useRef<((e: ClipboardEvent) => boolean) | null>(null); const stagePastedTextRef = useRef<((plainText: string) => boolean) | null>(null); const lastTaMetaRef = useRef({ len: 0, lines: 1, customHeight: false, atMaxHeight: false });
  const extraCommands = useMemo<SlashCommandItem[]>(() => (onOpenWakeup ? [{ name: 'wait', description: translate(lang, 'wakeupModeDep'), source: 'hub' }, { name: 'after', description: translate(lang, 'wakeupModeTimer'), source: 'hub' }] : EMPTY_COMMANDS), [onOpenWakeup, lang]);
  const { acRef, acContext, filteredCommands, mentionItems, acOpen, acIndex, setAcIndex, setAcDismissed, applySlashCommand: baseApplySlashCommand, applyMention } = useChatAutocomplete({ botId: acBotId, draft, cursorPos, inputRef, setDraft, setCursorPos, extraCommands }); const acListLen = acContext?.kind === 'slash' ? filteredCommands.length : mentionItems.length;
  const applySlashCommand = useCallback((cmd: SlashCommandItem) => {
    const lower = cmd.name.toLowerCase();
    if (onOpenWakeup && (lower === 'wait' || lower === 'after')) {
      setAcDismissed(true);
      setDraft('');
      setCursorPos(0);
      onOpenWakeup('', lower === 'after' ? 'timer' : 'dep');
      return;
    }
    baseApplySlashCommand(cmd);
  }, [baseApplySlashCommand, onOpenWakeup, setAcDismissed, setDraft]);
  useEffect(() => { mountedRef.current = true; return () => { mountedRef.current = false; }; }, []); useEffect(() => { setCursorPos(chatDraftStore.getText(draftKey).length); setAcDismissed(false); setPreviewStagedId(null); lastTaMetaRef.current = { len: 0, lines: 1, customHeight: true, atMaxHeight: false }; }, [draftKey, setAcDismissed]); useEffect(() => { const onDocClick = (e: MouseEvent) => { const target = e.target as HTMLElement | null; if (!target) return; if (pasteMode === 'subchat') { if (!target.closest('.ac-pop, .subchat-shell textarea')) { setAcDismissed(true); } return; } if (!acRef.current?.contains(target) && !inputRef.current?.contains(target)) { setAcDismissed(true); } }; document.addEventListener('click', onDocClick); return () => document.removeEventListener('click', onDocClick); }, [acRef, inputRef, pasteMode, setAcDismissed]);
  useLayoutEffect(() => {
    const ta = inputRef.current;
    if (!ta) return;
    const prev = lastTaMetaRef.current;
    if (!draft) {
      if (prev.customHeight) {
        ta.style.height = '';
        onComposerResize?.();
      }
      lastTaMetaRef.current = { len: 0, lines: 1, customHeight: false, atMaxHeight: false };
      return;
    }
    let lines = 1;
    for (let i = 0; i < draft.length; i += 1) {
      if (draft.charCodeAt(i) === 10) {
        lines += 1;
        if (lines >= MAX_LINE_SCAN_CAP) break;
      }
    }
    if (lines === 1 && draft.length < 32 && !prev.customHeight) {
      lastTaMetaRef.current = { len: draft.length, lines: 1, customHeight: false, atMaxHeight: false };
      return;
    }
    if (lines === 1 && !prev.customHeight && ta.scrollHeight <= ta.clientHeight) {
      lastTaMetaRef.current = { len: draft.length, lines: 1, customHeight: false, atMaxHeight: false };
      return;
    }
    if (prev.atMaxHeight && (draft.length >= prev.len || lines >= MAX_LINE_SCAN_CAP || ta.scrollHeight > MAX_COMPOSER_HEIGHT_PX)) {
      if (ta.style.height !== `${MAX_COMPOSER_HEIGHT_PX}px`) {
        ta.style.height = `${MAX_COMPOSER_HEIGHT_PX}px`;
      }
      lastTaMetaRef.current = { len: draft.length, lines, customHeight: true, atMaxHeight: true };
      return;
    }
    if (prev.customHeight && !prev.atMaxHeight && draft.length >= prev.len && lines === prev.lines && ta.scrollHeight <= ta.clientHeight) {
      lastTaMetaRef.current = { len: draft.length, lines, customHeight: true, atMaxHeight: false };
      return;
    }
    const prevHeightStyle = ta.style.height;
    const prevScrollTop = ta.scrollTop;
    ta.style.height = 'auto';
    const measuredScrollH = ta.scrollHeight;
    const nextHeight = Math.min(measuredScrollH, MAX_COMPOSER_HEIGHT_PX);
    const nextHeightStyle = `${nextHeight}px`;
    ta.style.height = nextHeightStyle;
    if (nextHeight >= MAX_COMPOSER_HEIGHT_PX && prevScrollTop > 0) {
      ta.scrollTop = prevScrollTop;
    }
    lastTaMetaRef.current = {
      len: draft.length,
      lines,
      customHeight: true,
      atMaxHeight: measuredScrollH >= MAX_COMPOSER_HEIGHT_PX,
    };
    if (nextHeightStyle !== prevHeightStyle) {
      onComposerResize?.();
    }
  }, [draft, inputRef, onComposerResize]);
  const startSingleUpload = (localId: string, file: File, targetBotId: string, targetScopeId: string) => {
    const prevCtrl = uploadControllersRef.current.get(localId); if (prevCtrl) prevCtrl.abort(); const ctrl = new AbortController(); uploadControllersRef.current.set(localId, ctrl);
    const p = uploadBotAttachment(targetBotId, file, { signal: ctrl.signal, onProgress: (pct) => { if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => (a.id === localId ? { ...a, progress: pct } : a))); } });
    uploadPromisesRef.current.set(localId, p);
    void p.then((res) => { uploadControllersRef.current.delete(localId); uploadPromisesRef.current.delete(localId); if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => a.id === localId ? { ...a, media: res.media, name: res.media.name || a.name, kind: res.media.kind === 'image' ? 'image' : 'file', uploading: false, progress: 100, error: undefined } : a)); }) .catch((err) => { uploadControllersRef.current.delete(localId); uploadPromisesRef.current.delete(localId); if (ctrl.signal.aborted) return; if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => a.id === localId ? { ...a, uploading: false, progress: undefined, error: formatUploadError(err, t) } : a)); });
  };
  const handleUploadFiles = (fileList: FileList | File[]) => {
    const targetBotId = uploadBotId; const targetScopeId = scopeId; if (!targetBotId || !targetScopeId) return; const files = Array.from(fileList); if (files.length === 0) return; const existingImages = attachmentsRef.current.filter((a) => a.kind === 'image').length; const addedImages = files.filter((f) => isImageFile(f)).length; if (addedImages > 0) { const pos = inputRef.current?.selectionStart ?? cursorPos; const { nextDraft, nextCursor } = insertImageTokens(draftRef.current, pos, existingImages + 1, addedImages); setDraft(nextDraft); setCursorPos(nextCursor); window.requestAnimationFrame(() => { const ta = inputRef.current; if (ta) { ta.focus(); ta.setSelectionRange(nextCursor, nextCursor); } }); }
    for (const file of files) { const localId = `tmp_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`; const isImg = isImageFile(file); const previewUrl = isImg ? URL.createObjectURL(file) : undefined; setAttachments((prev) => [...prev, { id: localId, name: file.name || 'file', kind: isImg ? 'image' : 'file', previewUrl, uploading: true, progress: 0, file, mimeType: file.type || undefined }]); startSingleUpload(localId, file, targetBotId, targetScopeId); }
  };
  const handleStagePastedText = (plainText: string): boolean => {
    const targetBotId = uploadBotId; const targetScopeId = scopeId; if (!targetBotId || !targetScopeId) return false;
    if (!shouldConvertPastedTextToAttachment(plainText, draftRef.current.length)) return false;
    const ext = detectPastedTextFormat(plainText);
    const existingNames = attachmentsRef.current.map((a) => a.name);
    const fileName = buildPastedTextFileName(plainText, ext, existingNames);
    const mimeType = mimeTypeForPastedTextExt(ext);
    const file = new File([plainText], fileName, { type: mimeType });
    const localId = `tmp_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;
    const charCount = plainText.length;
    const lineCount = countTextLines(plainText);
    if (file.size > MAX_TEXT_ATTACHMENT_BYTES) {
      setAttachments((prev) => [...prev, { id: localId, name: fileName, kind: 'file', uploading: false, file, error: t('uploadErrTooLarge'), pastedText: plainText, charCount, lineCount, mimeType }]);
      return true;
    }
    setAttachments((prev) => [...prev, { id: localId, name: fileName, kind: 'file', uploading: true, progress: 0, file, pastedText: plainText, charCount, lineCount, mimeType }]);
    startSingleUpload(localId, file, targetBotId, targetScopeId);
    window.requestAnimationFrame(() => { inputRef.current?.focus(); });
    return true;
  };
  const handleClipboardPaste = (e: ClipboardEvent): boolean => {
    const files = extractClipboardFiles(e);
    const plainText = e.clipboardData?.getData('text/plain') || '';
    const hasNonImageFiles = files.some((f) => !isImageFile(f));
    if (shouldConvertPastedTextToAttachment(plainText, draftRef.current.length) && (!hasNonImageFiles || files.length === 0)) {
      e.preventDefault();
      return handleStagePastedText(plainText);
    }
    if (files.length > 0) {
      e.preventDefault();
      handleUploadFiles(files);
      return true;
    }
    return false;
  };
  uploadFilesRef.current = handleUploadFiles;
  clipboardPasteRef.current = handleClipboardPaste;
  stagePastedTextRef.current = handleStagePastedText;
  const handlePasteFromClipboard = useCallback(async () => {
    try {
      const payload = await readBrowserClipboardPayload();
      if (payload.kind === 'files' && payload.files.length > 0) {
        uploadFilesRef.current?.(payload.files);
        return;
      }
      if (payload.kind === 'text' && payload.text) {
        if (!stagePastedTextRef.current?.(payload.text)) {
          const cur = draftRef.current;
          const ta = inputRef.current;
          const start = ta?.selectionStart ?? cur.length;
          const end = ta?.selectionEnd ?? start;
          const next = cur.slice(0, start) + payload.text + cur.slice(end);
          const nextPos = start + payload.text.length;
          setDraft(next);
          setCursorPos(nextPos);
          window.requestAnimationFrame(() => {
            const el = inputRef.current;
            if (el) {
              el.focus();
              el.setSelectionRange(nextPos, nextPos);
            }
          });
        }
        return;
      }
      onToast?.(translate(lang, 'clipboardEmpty'));
    } catch {
      onToast?.(translate(lang, 'clipboardReadFailed'));
    }
  }, [inputRef, lang, onToast, setDraft, uploadFilesRef]);
  const retryAttachment = (id: string) => {
    const targetBotId = uploadBotId; const targetScopeId = scopeId; if (!targetBotId || !targetScopeId) return; const target = attachments.find((a) => a.id === id); if (!target?.file) return; const file = target.file; setAttachments((prev) => prev.map((a) => a.id === id ? { ...a, uploading: true, progress: 0, error: undefined } : a)); const prevCtrl = uploadControllersRef.current.get(id); if (prevCtrl) prevCtrl.abort(); const ctrl = new AbortController(); uploadControllersRef.current.set(id, ctrl);
    const p = uploadBotAttachment(targetBotId, file, { signal: ctrl.signal, onProgress: (pct) => { if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => (a.id === id ? { ...a, progress: pct } : a))); } });
    uploadPromisesRef.current.set(id, p);
    void p.then((res) => { uploadControllersRef.current.delete(id); uploadPromisesRef.current.delete(id); if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => a.id === id ? { ...a, media: res.media, name: res.media.name || a.name, kind: res.media.kind === 'image' ? 'image' : 'file', uploading: false, progress: 100, error: undefined } : a)); }) .catch((err) => { uploadControllersRef.current.delete(id); uploadPromisesRef.current.delete(id); if (ctrl.signal.aborted) return; if (!mountedRef.current || scopeIdRef.current !== targetScopeId) return; setAttachments((prev) => prev.map((a) => a.id === id ? { ...a, uploading: false, progress: undefined, error: formatUploadError(err, t) } : a)); });
  };
  const removeAttachmentRef = useRef<(id: string) => void>(() => {});
  const removeAttachment = (id: string) => { const ctrl = uploadControllersRef.current.get(id); if (ctrl) { ctrl.abort(); uploadControllersRef.current.delete(id); } uploadPromisesRef.current.delete(id); const target = attachmentsRef.current.find((a) => a.id === id); if (target?.media?.id && uploadBotId) { void deleteStagedAttachment(uploadBotId, target.media.id); } if (target?.kind === 'image') { const imgList = attachmentsRef.current.filter((a) => a.kind === 'image'); const removedIdx = imgList.findIndex((a) => a.id === id) + 1; if (removedIdx > 0) { setDraft((prev) => removeImageTokenFromDraft(prev, removedIdx)); } } setPreviewStagedId((cur) => (cur === id ? null : cur)); setAttachments((prev) => { const found = prev.find((a) => a.id === id); if (found?.previewUrl) URL.revokeObjectURL(found.previewUrl); return prev.filter((a) => a.id !== id); }); };
  removeAttachmentRef.current = removeAttachment;
  const handleCopyImageAttachment = useCallback((att: PendingAttachment) => {
    void copyAttachmentImage(att)
      .then(() => {
        onToast?.(translate(lang, 'composerImageCopied'));
      })
      .catch(() => {
        onToast?.(translate(lang, 'composerImageCopyFailed'));
      });
  }, [lang, onToast]);
  const handleCutImageAttachment = useCallback((att: PendingAttachment) => {
    void cutAttachmentImage(att, (id) => removeAttachmentRef.current(id))
      .then(() => {
        onToast?.(translate(lang, 'composerImageCut'));
      })
      .catch(() => {
        onToast?.(translate(lang, 'composerImageCutFailed'));
      });
  }, [lang, onToast]);
  const handleDragStartImageAttachment = useCallback((e: React.DragEvent<HTMLElement>, att: PendingAttachment) => {
    if (!draftKey) return;
    const payload = {
      attachmentId: att.id,
      sourceDraftKey: draftKey,
      sourceBotId: pasteMode === 'chat' ? uploadBotId : undefined,
      attachment: att,
      onRemoveSource: (id: string) => removeAttachmentRef.current(id),
    };
    setActiveComposerAttachmentDrag(payload);
    populateComposerImageDragTransfer(e.dataTransfer, payload);
    const imgEl = e.currentTarget.querySelector('img');
    if (imgEl && typeof e.dataTransfer?.setDragImage === 'function') {
      try {
        e.dataTransfer.setDragImage(imgEl, Math.round(imgEl.width / 2), Math.round(imgEl.height / 2));
      } catch {}
    }
  }, [draftKey, pasteMode, uploadBotId]);
  const handleDragEndImageAttachment = useCallback((id: string) => {
    clearActiveComposerAttachmentDrag(id);
  }, []);
  const handleRevertAttachment = (id: string): TextAttachmentRevertResult => {
    const target = attachmentsRef.current.find((a) => a.id === id);
    if (!target || typeof target.pastedText !== 'string') {
      return { ok: false };
    }
    const check = canRevertPastedTextToDraft(target.pastedText, draftRef.current.length);
    if (!check.allowed) {
      return { ok: false, count: check.totalChars, limit: check.limit };
    }
    const nextDraft = mergeRevertedTextIntoDraft(draftRef.current, target.pastedText);
    setDraft(nextDraft);
    setCursorPos(nextDraft.length);
    removeAttachment(id);
    window.requestAnimationFrame(() => {
      const ta = inputRef.current;
      if (ta) {
        ta.focus();
        ta.setSelectionRange(nextDraft.length, nextDraft.length);
      }
    });
    return { ok: true };
  };
  const previewStagedAtt = useMemo(() => (previewStagedId ? attachments.find((a) => a.id === previewStagedId) ?? null : null), [attachments, previewStagedId]);
  const previewStagedIsImage = useMemo(() => {
    if (!previewStagedAtt) return false;
    return (
      previewStagedAtt.kind === 'image' ||
      isPreviewableImageMedia({
        id: previewStagedAtt.media?.id || previewStagedAtt.id,
        kind: previewStagedAtt.media?.kind || previewStagedAtt.kind,
        name: previewStagedAtt.name,
        mimeType: previewStagedAtt.mimeType || previewStagedAtt.media?.mimeType || previewStagedAtt.file?.type,
        url: previewStagedAtt.previewUrl || previewStagedAtt.media?.url || '',
      })
    );
  }, [previewStagedAtt]);
  const stagedImageGallery = useMemo(
    () => (previewStagedIsImage ? buildStagedImageGallery(attachments, translate(lang, 'imageAltFallback')) : []),
    [previewStagedIsImage, attachments, lang],
  );
  const stagedImageIndex = useMemo(() => {
    if (!previewStagedAtt || stagedImageGallery.length === 0) return -1;
    return stagedImageGallery.findIndex((it) => it.id === `staged:${previewStagedAtt.id}`);
  }, [previewStagedAtt, stagedImageGallery]);
  useEffect(() => { if (!pendingInsert || !pendingInsert.text) return; if (pendingInsert.botId && pendingInsert.botId !== scopeId) return; setDraft((prev) => { const needsSpace = prev.length > 0 && !/\s$/.test(prev); return prev + (needsSpace ? ' ' : '') + pendingInsert.text; }); onConsumePendingInsert?.(pendingInsert.seq); window.requestAnimationFrame(() => inputRef.current?.focus()); }, [pendingInsert?.seq, scopeId]);
  useEffect(() => { if (!pasteEnabled) return; const onDocPaste = (e: ClipboardEvent) => { if (e.defaultPrevented) return; const active = document.activeElement; if (active === inputRef.current) return; if (active instanceof Element && active.closest('.stage-term-pane, .xterm')) return; if (isEditableTarget(active) || isEditableTarget(e.target)) return; if (pasteMode === 'subchat') { if (document.querySelector('.dlg-wrap.open, .img-lightbox, .subchat-sheet-shade')) return; if (active instanceof Element && active.closest('#deskChatSide')) return; } else { if (document.querySelector('.dlg-wrap.open, .img-lightbox, .panel.open')) return; if (inDesktopSidebar) { const inSideChat = active instanceof Element && Boolean(active.closest('#deskChatSide')); const hasVisibleSubchat = Boolean(document.querySelector('.stage-body .subchat-shell')); if (!inSideChat && hasVisibleSubchat) return; } } clipboardPasteRef.current?.(e); }; document.addEventListener('paste', onDocPaste); return () => document.removeEventListener('paste', onDocPaste); }, [pasteEnabled, pasteMode, inDesktopSidebar, inputRef]);
  const sendableAttachments = attachments.filter((a) => !a.error && (Boolean(a.media?.id) || Boolean(a.file))); const readyMediaIds = sendableAttachments.map((a) => a.media?.id || '').filter(Boolean); const hasBlockingRead = attachments.some((a) => a.uploading && !a.media?.id && !a.file); const hasContent = Boolean(draft.trim()) || sendableAttachments.length > 0 || Boolean(pendingForward); const stopMode = running && !hasContent; const canSend = stopMode || (hasContent && !hasBlockingRead && !sending && Boolean(activeBot));
  const handleSend = useCallback(
    async (mode?: 'steer' | 'queue') => {
      if (stopMode) { await onInterrupt(); return; } const rawDraft = draft; const text = rawDraft.trim(); const sentForward = pendingForward ?? null;
      if (!sentForward && onOpenWakeup && text) {
        const m = WAKEUP_SLASH_RE.exec(text);
        if (m) {
          const modeKind = m[1].toLowerCase() === 'after' ? 'timer' : 'dep';
          const rest = (m[2] || '').trim();
          setDraft('');
          setCursorPos(0);
          setAcDismissed(false);
          onOpenWakeup(rest, modeKind);
          return;
        }
      }
      if ((!text && sendableAttachments.length === 0 && !sentForward) || hasBlockingRead || (!optimisticClear && sending) || !scopeId || !activeBot) return; const sendScopeId = scopeId; const sentMediaIds = [...readyMediaIds]; const sentAttachments: PendingAttachment[] = sendableAttachments.map((a) => { const inFlight = !a.media?.id ? uploadPromisesRef.current.get(a.id) : undefined; if (inFlight) { uploadControllersRef.current.delete(a.id); uploadPromisesRef.current.delete(a.id); return { ...a, uploadPromise: inFlight }; } return a; }); const sentAttIds = new Set(sendableAttachments.map((a) => a.id)); const sentReply = sentForward ? null : (replyTo ?? null); const optimisticCleared = optimisticClear && scopeIdRef.current === sendScopeId; onBeforeSend?.(); if (optimisticCleared) { setDraft(''); setCursorPos(0); setAcDismissed(false); if (sentReply) onCancelReply?.(); if (sentForward) setPendingForward(null); if (sentAttIds.size > 0) { setAttachments((prev) => { const kept: PendingAttachment[] = []; for (const a of prev) { if (sentAttIds.has(a.id)) { if (a.previewUrl) URL.revokeObjectURL(a.previewUrl); } else { kept.push(a); } } return kept; }); } void Promise.resolve(onSendMessage(text, sentMediaIds, mode, sentReply, sentAttachments, sentForward)).catch(() => {}); return; } setSendingByScope((prev) => ({ ...prev, [sendScopeId]: (prev[sendScopeId] ?? 0) + 1 })); let ok = false;
      try { const res = await onSendMessage(text, sentMediaIds, mode, sentReply, sentAttachments, sentForward); ok = res !== false; } catch { ok = false; } finally { if (mountedRef.current) { setSendingByScope((prev) => { const nextCount = (prev[sendScopeId] ?? 1) - 1; if (nextCount <= 0) { if (!(sendScopeId in prev)) return prev; const next = { ...prev }; delete next[sendScopeId]; return next; } return { ...prev, [sendScopeId]: nextCount }; }); } } if (!mountedRef.current || scopeIdRef.current !== sendScopeId) return; if (!ok) { return; } setDraft(''); setCursorPos(0); setAcDismissed(false); if (sentReply) onCancelReply?.(); if (sentForward) setPendingForward(null); setAttachments((prev) => { const kept: PendingAttachment[] = []; for (const a of prev) { if (sentAttIds.has(a.id)) { if (a.previewUrl) URL.revokeObjectURL(a.previewUrl); } else { kept.push(a); } } return kept; });
    },
    [activeBot, draft, hasBlockingRead, onBeforeSend, onCancelReply, onInterrupt, onOpenWakeup, onRestoreReply, onSendMessage, optimisticClear, pendingForward, readyMediaIds, replyTo, scopeId, sendableAttachments, sending, setAcDismissed, setAttachments, setDraft, setPendingForward, stopMode]
  );
  const handleCompactNow = useCallback(async () => {
    if (!scopeId || !activeBot || sending || running || activeBot.busy || activeBot.compacting) return;
    const sendScopeId = scopeId;
    onBeforeSend?.();
    setSendingByScope((prev) => ({ ...prev, [sendScopeId]: (prev[sendScopeId] ?? 0) + 1 }));
    try {
      await onSendMessage('/compact');
    } catch {
      // Handled by onSendMessage
    } finally {
      if (mountedRef.current) {
        setSendingByScope((prev) => {
          const nextCount = (prev[sendScopeId] ?? 1) - 1;
          if (nextCount <= 0) {
            if (!(sendScopeId in prev)) return prev;
            const next = { ...prev };
            delete next[sendScopeId];
            return next;
          }
          return { ...prev, [sendScopeId]: nextCount };
        });
      }
    }
  }, [activeBot, onBeforeSend, onSendMessage, running, scopeId, sending]);
  const clearRotateError = useCallback(() => {
    if (!scopeId) return;
    setRotateErrorByScope((prev) => {
      if (!(scopeId in prev)) return prev;
      const next = { ...prev };
      delete next[scopeId];
      return next;
    });
  }, [scopeId]);
  const handleRotateNow = useCallback(async (): Promise<boolean> => {
    if (!scopeId || !activeBot || sending || rotating || running || activeBot.busy || activeBot.compacting) return false;
    const sendScopeId = scopeId;
    const targetBotId = activeBot.id;
    setRotateErrorByScope((prev) => {
      if (!(sendScopeId in prev)) return prev;
      const next = { ...prev };
      delete next[sendScopeId];
      return next;
    });
    setRotatingByScope((prev) => ({ ...prev, [sendScopeId]: true }));
    try {
      await api(`/api/bots/${encodeURIComponent(targetBotId)}/rotate`, {
        method: 'POST',
        body: { handoffNote: '', defer: false },
      });
      return true;
    } catch (e) {
      if (mountedRef.current) {
        const msg = e instanceof Error && e.message ? e.message : t('ctxRotateFailed');
        setRotateErrorByScope((prev) => ({ ...prev, [sendScopeId]: msg }));
      }
      return false;
    } finally {
      if (mountedRef.current) {
        setRotatingByScope((prev) => {
          if (!(sendScopeId in prev)) return prev;
          const next = { ...prev };
          delete next[sendScopeId];
          return next;
        });
      }
    }
  }, [activeBot, rotating, running, scopeId, sending, t]);
  return (
    <>
      <ChatComposer
        topDock={topDock} latestVisibleMessage={latestVisibleMessage} hasPendingInteraction={hasPendingInteraction} allowComposerPrediction={pasteMode === 'chat'} onDismissComposerPrediction={onDismissComposerPrediction} onOpenModelsSettings={onOpenModelsSettings} replyTo={pendingForward ? null : replyTo} onCancelReply={onCancelReply} pendingForward={pendingForward} onCancelForward={handleCancelForward} running={running} supportsSteer={supportsSteer} queueHeld={queueHeld} queuedCount={queuedCount} queuedItems={queuedItems} defaultRunningSendMode={defaultRunningSendMode} onResumeQueue={onResumeQueue} onSteerQueueItem={onSteerQueueItem} onEditQueueItem={onEditQueueItem} onDeleteQueueItem={onDeleteQueueItem} onOpenWakeup={onOpenWakeup} composerWrapRef={composerWrapRef} fileInputRef={fileInputRef} inputRef={inputRef} acRef={acRef} inDesktopSidebar={inDesktopSidebar} activeBot={activeBot} settings={settings} harnesses={harnesses} models={models} modelNames={modelNames} lang={lang} draft={draft} dragging={dragging} resolvedUiMode={resolvedUiMode} fallbackCacheTtlSec={fallbackCacheTtlSec} contextWindowTokens={contextWindowTokens} attachments={attachments} canSend={canSend} stopMode={stopMode} availableModes={availableModes} currentMode={currentMode} modeBusy={modeBusy} acContext={acContext} acOpen={acOpen} acIndex={acIndex} acListLen={acListLen} canChangeMode={canChangeMode} filteredCommands={filteredCommands} mentionItems={mentionItems}
        placeholder={placeholder} openSettingsTrigger={openSettingsTrigger} allowWorkspaceSandbox={allowWorkspaceSandbox} allowFollowGlobalPermMode={allowFollowGlobalPermMode} allowRotate={allowRotate} onSetDraft={setDraft} onSetCursorPos={setCursorPos} onSetDragging={onSetDragging} onSetAcDismissed={setAcDismissed} onSetAcIndex={setAcIndex} onUploadFiles={handleUploadFiles} onPasteClipboard={handleClipboardPaste} onPasteFromClipboard={handlePasteFromClipboard} onPreviewAttachment={(att) => setPreviewStagedId(att.id)} onRemoveAttachment={removeAttachment} onRetryAttachment={retryAttachment} onCopyImageAttachment={handleCopyImageAttachment} onCutImageAttachment={handleCutImageAttachment} onDragStartImageAttachment={draftKey ? handleDragStartImageAttachment : undefined} onDragEndImageAttachment={handleDragEndImageAttachment} onSend={handleSend} onCompactNow={handleCompactNow} compactBusy={sending} onRotateNow={allowRotate ? handleRotateNow : undefined} rotateBusy={rotating} rotateError={rotateError} onClearRotateError={clearRotateError} onSwitchMode={onSwitchMode} onLoadModels={onLoadModels} onUpdateBotRuntime={onUpdateBotRuntime} onApplySlashCommand={applySlashCommand} onApplyMention={applyMention}
      />
      {previewStagedAtt && previewStagedIsImage && stagedImageIndex >= 0 && (
        <Suspense fallback={null}>
          <ImageLightbox
            items={stagedImageGallery}
            initialIndex={stagedImageIndex}
            lang={lang}
            onClose={() => {
              const closedId = previewStagedAtt.id;
              setPreviewStagedId(null);
              window.requestAnimationFrame(() => {
                const btn = composerWrapRef.current?.querySelector<HTMLElement>(`.att-thumb-btn[data-att-id="${CSS.escape ? CSS.escape(closedId) : closedId}"]`);
                btn?.focus();
              });
            }}
          />
        </Suspense>
      )}
      {previewStagedAtt && !previewStagedIsImage && (
        <Suspense fallback={null}>
          <TextAttachmentPreviewModal
            target={{ kind: 'staged', attachment: previewStagedAtt }}
            lang={lang}
            currentDraftLength={draft.length}
            onClose={() => setPreviewStagedId(null)}
            onRevertToText={handleRevertAttachment}
            onRemoveStaged={removeAttachment}
          />
        </Suspense>
      )}
    </>
  );
};
export const ChatComposerController = React.memo(ChatComposerControllerInner);
