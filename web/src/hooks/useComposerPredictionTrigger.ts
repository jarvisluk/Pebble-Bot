import React, { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { BotStatus, ChatMessage, ComposerPrediction } from '../types';
import { isUnsupportedCapabilityError, triggerBotComposerPrediction } from '../lib/api';
import { botDraftKey, chatDraftStore } from '../lib/chatDrafts';
import { chatOutboxStore } from '../lib/chatOutbox';
import {
  ComposerPredictionTriggerController,
  resolveLatestVisibleMessageForTrigger,
} from '../lib/composerPrediction';

export interface UseComposerPredictionTriggerControllerOpts {
  scopeKey?: string;
  onPrediction: (botId: string, prediction: ComposerPrediction) => void;
}

export function useComposerPredictionTriggerController(
  opts: UseComposerPredictionTriggerControllerOpts,
): ComposerPredictionTriggerController {
  const onPredictionRef = useRef(opts.onPrediction);
  onPredictionRef.current = opts.onPrediction;

  const controllerRef = useRef<ComposerPredictionTriggerController | null>(null);
  if (controllerRef.current === null) {
    controllerRef.current = new ComposerPredictionTriggerController({
      trigger: (botId, sessionId, signal) =>
        triggerBotComposerPrediction(botId, { sessionId: sessionId || undefined, signal }),
      onPrediction: (botId, prediction) => {
        onPredictionRef.current(botId, prediction);
      },
      isUnsupportedError: isUnsupportedCapabilityError,
    });
  }

  const prevScopeKeyRef = useRef(opts.scopeKey);
  useEffect(() => {
    if (prevScopeKeyRef.current !== undefined && prevScopeKeyRef.current !== opts.scopeKey) {
      controllerRef.current?.reset();
    }
    prevScopeKeyRef.current = opts.scopeKey;
  }, [opts.scopeKey]);

  useEffect(() => {
    return () => {
      controllerRef.current?.dispose();
    };
  }, []);

  return controllerRef.current;
}

export interface ComposerPredictionTriggerBridgeProps {
  controller: ComposerPredictionTriggerController;
  enabled: boolean;
  backgroundModelConfigured?: boolean;
  viewingChat: boolean;
  activeBot?: BotStatus;
  messages: readonly ChatMessage[];
  fallbackLastMessage?: ChatMessage;
  detached?: boolean;
  messagesLoading?: boolean;
  hasPendingInteraction?: boolean;
}

const ComposerPredictionTriggerBridgeInner: React.FC<ComposerPredictionTriggerBridgeProps> = ({
  controller,
  enabled,
  backgroundModelConfigured,
  viewingChat,
  activeBot,
  messages,
  fallbackLastMessage,
  detached = false,
  messagesLoading = false,
  hasPendingInteraction = false,
}) => {
  const botId = activeBot?.id;
  const draftKey = botDraftKey(botId);

  const [pageVisible, setPageVisible] = useState<boolean>(() =>
    typeof document !== 'undefined' ? document.visibilityState === 'visible' : true,
  );

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const syncVisibility = () => {
      setPageVisible(document.visibilityState === 'visible');
    };
    syncVisibility();
    document.addEventListener('visibilitychange', syncVisibility);
    return () => {
      document.removeEventListener('visibilitychange', syncVisibility);
    };
  }, []);

  const subscribeDraft = useCallback(
    (listener: () => void) => chatDraftStore.subscribe(draftKey, listener),
    [draftKey],
  );
  const getComposerEmpty = useCallback(() => {
    if (!draftKey) return false;
    return (
      chatDraftStore.getText(draftKey).length === 0 &&
      chatDraftStore.getAttachments(draftKey).length === 0 &&
      !chatDraftStore.getPendingForward(draftKey)
    );
  }, [draftKey]);
  const composerEmpty = useSyncExternalStore(subscribeDraft, getComposerEmpty, getComposerEmpty);

  const subscribeOutbox = useCallback(
    (listener: () => void) => (botId ? chatOutboxStore.subscribe(`bot:${botId}`, listener) : () => {}),
    [botId],
  );
  const getHasPendingOutbox = useCallback(() => {
    if (!botId) return false;
    return chatOutboxStore.getBotItems(botId).some((item) => item.sendStatus !== 'failed');
  }, [botId]);
  const hasPendingOutbox = useSyncExternalStore(subscribeOutbox, getHasPendingOutbox, getHasPendingOutbox);

  const latestVisibleMessage = useMemo(
    () => resolveLatestVisibleMessageForTrigger(messages, fallbackLastMessage, { detached, messagesLoading }),
    [messages, fallbackLastMessage, detached, messagesLoading],
  );

  useEffect(() => {
    controller.update({
      enabled,
      backgroundModelConfigured,
      viewingChat,
      pageVisible,
      composerEmpty,
      activeBot,
      latestVisibleMessage,
      hasPendingOutbox,
      hasPendingInteraction,
    });
  }, [
    controller,
    enabled,
    backgroundModelConfigured,
    viewingChat,
    pageVisible,
    composerEmpty,
    activeBot,
    latestVisibleMessage,
    hasPendingOutbox,
    hasPendingInteraction,
  ]);

  useEffect(() => {
    return () => {
      controller.pause();
    };
  }, [controller]);

  return null;
};

export const ComposerPredictionTriggerBridge = React.memo(ComposerPredictionTriggerBridgeInner);
