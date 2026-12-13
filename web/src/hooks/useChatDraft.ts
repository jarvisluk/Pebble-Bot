import { useCallback, useSyncExternalStore } from 'react';
import type { PendingAttachment } from '../types';
import { chatDraftStore } from '../lib/chatDrafts';

export function useChatDraft(
  key: string | null
): [string, (next: string | ((prev: string) => string)) => void] {
  const subscribe = useCallback(
    (listener: () => void) => chatDraftStore.subscribe(key, listener),
    [key]
  );
  const getSnapshot = useCallback(() => chatDraftStore.getText(key), [key]);
  const draft = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  const setDraft = useCallback(
    (next: string | ((prev: string) => string)) => {
      chatDraftStore.setText(key, next);
    },
    [key]
  );
  return [draft, setDraft];
}

export function useDraftAttachments(
  key: string | null
): [
  PendingAttachment[],
  (next: PendingAttachment[] | ((prev: PendingAttachment[]) => PendingAttachment[])) => void
] {
  const subscribe = useCallback(
    (listener: () => void) => chatDraftStore.subscribe(key, listener),
    [key]
  );
  const getSnapshot = useCallback(() => chatDraftStore.getAttachments(key), [key]);
  const attachments = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  const setAttachments = useCallback(
    (next: PendingAttachment[] | ((prev: PendingAttachment[]) => PendingAttachment[])) => {
      chatDraftStore.setAttachments(key, next);
    },
    [key]
  );
  return [attachments, setAttachments];
}
