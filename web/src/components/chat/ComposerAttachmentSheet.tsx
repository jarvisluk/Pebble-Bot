import '../../styles/features/chat-attach-sheet.css';
import React, { useEffect, useMemo, useRef } from 'react';
import { createPortal } from 'react-dom';
import type { PendingAttachment, ResolvedLang } from '../../types';
import {
  canReadBrowserClipboard,
  getStagedMediaThumbnails,
  resolveAttachmentSheetGridActions,
  type AttachmentSheetGridAction,
} from '../../lib/composerAttachmentSheet';
import { translate } from '../../lib/i18n';

export interface ComposerAttachmentSheetProps {
  open: boolean;
  lang: ResolvedLang;
  attachments: readonly PendingAttachment[];
  onClose: () => void;
  onPickPhotos: () => void;
  onTakePhoto: () => void;
  onPickFiles: () => void;
  onScheduleWakeup?: () => void;
  onPasteClipboard?: () => void;
  onPreviewAttachment?: (att: PendingAttachment) => void;
  onRemoveAttachment: (id: string) => void;
}

function renderGridIcon(kind: AttachmentSheetGridAction): React.ReactNode {
  switch (kind) {
    case 'photos':
      return (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <rect x="3" y="4" width="18" height="16" rx="3" />
          <circle cx="8.5" cy="9.5" r="1.5" />
          <path d="m21 15-4.5-4.5a1.5 1.5 0 0 0-2.12 0L6 19" />
        </svg>
      );
    case 'camera':
      return (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M14.5 4h-5L7.5 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3.5L14.5 4z" />
          <circle cx="12" cy="13" r="3.5" />
        </svg>
      );
    case 'files':
      return (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M3 7a2 2 0 0 1 2-2h4.2a2 2 0 0 1 1.4.6l1.2 1.2a2 2 0 0 0 1.4.6H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z" />
        </svg>
      );
    case 'wakeup':
      return (
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <circle cx="12" cy="13" r="8" />
          <path d="M12 9v4l2.5 1.5" />
          <path d="M5 3 2 6" />
          <path d="m22 6-3-3" />
        </svg>
      );
  }
}

export const ComposerAttachmentSheet: React.FC<ComposerAttachmentSheetProps> = ({
  open,
  lang,
  attachments,
  onClose,
  onPickPhotos,
  onTakePhoto,
  onPickFiles,
  onScheduleWakeup,
  onPasteClipboard,
  onPreviewAttachment,
  onRemoveAttachment,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const touchStartYRef = useRef<number | null>(null);
  const closeBtnRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open, onClose]);

  const stagedMedia = useMemo(() => getStagedMediaThumbnails(attachments), [attachments]);
  const gridActions = useMemo(
    () => resolveAttachmentSheetGridActions({ hasWakeup: Boolean(onScheduleWakeup) }),
    [onScheduleWakeup],
  );
  const showClipboardAction = Boolean(onPasteClipboard) && canReadBrowserClipboard();

  if (!open || typeof document === 'undefined') return null;

  const getTileConfig = (kind: AttachmentSheetGridAction) => {
    switch (kind) {
      case 'photos':
        return {
          label: t('attachPhotosCard'),
          ariaLabel: t('attachPhotosCard'),
          testId: 'chat.attach.photos',
          onClick: () => {
            onClose();
            onPickPhotos();
          },
        };
      case 'camera':
        return {
          label: t('attachCameraCard'),
          ariaLabel: t('attachCameraCard'),
          testId: 'chat.attach.camera',
          onClick: () => {
            onClose();
            onTakePhoto();
          },
        };
      case 'files':
        return {
          label: t('stageFilesTab'),
          ariaLabel: t('chooseFile'),
          testId: 'chat.attach.files',
          onClick: () => {
            onClose();
            onPickFiles();
          },
        };
      case 'wakeup':
        return {
          label: t('wakeupConfirm'),
          ariaLabel: t('wakeupMenuLabel'),
          testId: 'chat.attach.wakeup',
          onClick: () => {
            onClose();
            onScheduleWakeup?.();
          },
        };
    }
  };

  return createPortal(
    <div
      className="attach-sheet-shade"
      role="dialog"
      aria-modal="true"
      aria-label={t('attachSheetTitle')}
      data-testid="chat.attach.backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className="attach-sheet"
        data-testid="chat.attach.sheet"
      >
        <div
          className="attach-sheet-hd"
          onTouchStart={(e) => {
            if (e.touches.length === 1) {
              touchStartYRef.current = e.touches[0].clientY;
            }
          }}
          onTouchEnd={(e) => {
            const startY = touchStartYRef.current;
            touchStartYRef.current = null;
            if (startY === null || e.changedTouches.length !== 1) return;
            if (e.changedTouches[0].clientY - startY > 48) {
              onClose();
            }
          }}
          onTouchCancel={() => {
            touchStartYRef.current = null;
          }}
        >
          <span className="attach-sheet-handle" aria-hidden="true" />
          <button
            ref={closeBtnRef}
            type="button"
            className="attach-sheet-close"
            data-testid="chat.attach.close"
            aria-label={t('close')}
            title={t('close')}
            onClick={onClose}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M18 6 6 18" />
              <path d="m6 6 12 12" />
            </svg>
          </button>
        </div>

        {stagedMedia.length > 0 && (
          <div
            className="attach-sheet-media"
            data-testid="chat.attach.stagedStrip"
            role="region"
            aria-label={t('attachPhotosCard')}
          >
            {stagedMedia.map(({ att, previewSrc, imageIndex }) => (
              <div
                key={att.id}
                className={`attach-sheet-thumb-item${att.error ? ' is-err' : ''}`}
              >
                <button
                  type="button"
                  className="attach-sheet-thumb-btn"
                  aria-label={onPreviewAttachment ? `${t('imgPreviewTitle')}: ${att.name}` : att.name}
                  title={att.error || att.name}
                  onClick={() => {
                    onClose();
                    onPreviewAttachment?.(att);
                  }}
                >
                  <img
                    src={previewSrc}
                    alt={att.name}
                    className="attach-sheet-thumb-img"
                    draggable={false}
                  />
                  <span className="att-img-idx">#{imageIndex}</span>
                </button>
                <button
                  type="button"
                  className="attach-sheet-thumb-rm"
                  aria-label={t('removeAttachment')}
                  title={t('removeAttachment')}
                  onClick={() => onRemoveAttachment(att.id)}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <path d="M18 6 6 18" />
                    <path d="m6 6 12 12" />
                  </svg>
                </button>
              </div>
            ))}
          </div>
        )}

        <div className="attach-sheet-grid" data-testid="chat.attach.grid">
          {gridActions.map((kind) => {
            const tile = getTileConfig(kind);
            return (
              <button
                key={kind}
                type="button"
                className="attach-sheet-tile"
                data-testid={tile.testId}
                aria-label={tile.ariaLabel}
                onClick={tile.onClick}
              >
                <span className="attach-sheet-tile-ico" aria-hidden="true">
                  {renderGridIcon(kind)}
                </span>
                <span className="attach-sheet-tile-lbl">{tile.label}</span>
              </button>
            );
          })}
        </div>

        {showClipboardAction && (
          <button
            type="button"
            className="attach-sheet-clip"
            data-testid="chat.attach.paste"
            onClick={() => {
              onClose();
              onPasteClipboard?.();
            }}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <rect x="8" y="2" width="8" height="4" rx="1" />
              <path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2" />
            </svg>
            <span>{t('pasteClipboard')}</span>
          </button>
        )}
      </div>
    </div>,
    document.body,
  );
};
