import React, { useMemo } from 'react'; import type { MessageMedia, MessageSendStatus, ResolvedLang } from '../../types'; import type { DurableUserMessageStatus } from '../../lib/chatTimeline'; import { translate } from '../../lib/i18n'; import { renderMarkdownHtml } from '../../lib/markdown'; import { formatStamp } from '../../lib/theme'; import { isImageMedia, MessageAttachments, UserImageThumbs, UserMessageText } from '../chat/MessageAttachments'; export interface StepEntry { seq: number; eventType: string; toolName?: string; text: string; time: string; isError: boolean; } export type ChatStreamItem = | { kind: 'user'; id: string; clientMsgId?: string; text: string; media?: MessageMedia[]; time: string; createdAt: string; delegated?: boolean; steered?: boolean; botReadAt?: string; appliedMode?: string; sendStatus?: MessageSendStatus; sendError?: string; } | { kind: 'assistant'; id: string; text: string; media?: MessageMedia[]; time: string; createdAt: string; } | { kind: 'steps'; id: string; tools: string[]; entries: StepEntry[]; createdAt: string; } | { kind: 'error'; id: string; text: string; time: string; createdAt: string; };
interface StageTaskStreamRowProps { item: ChatStreamItem; taskId: string; userStatus?: DurableUserMessageStatus; showUserStatus?: boolean; showStamp: boolean; canUseTerminal: boolean; lang: ResolvedLang; stepsOpen: boolean; isCopied: boolean; onToggleSteps: (id: string) => void; onCopyReply: (id: string, text: string) => void; onPreviewImage: (media: MessageMedia) => void; onPreviewTextAttachment?: (media: MessageMedia) => void; onOpenFileInStage?: (file: MessageMedia) => void; onRetryFailed?: (clientMsgId: string) => void; onDeleteFailed?: (clientMsgId: string) => void; }
const StageTaskStreamRowInner: React.FC<StageTaskStreamRowProps> = ({ item, taskId, userStatus, showUserStatus = true, showStamp, canUseTerminal, lang, stepsOpen, isCopied, onToggleSteps, onCopyReply, onPreviewImage, onPreviewTextAttachment, onOpenFileInStage, onRetryFailed, onDeleteFailed }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const stampLabel = useMemo(() => (showStamp && item.createdAt ? formatStamp(item.createdAt, lang) : ''), [showStamp, item.createdAt, lang]); const assistantHtml = useMemo(() => { if (item.kind !== 'assistant' || !item.text) return ''; return renderMarkdownHtml(item.text, translate(lang, 'copy'), { details: translate(lang, 'mdDetails'), image: translate(lang, 'mdImage'), run: canUseTerminal ? translate(lang, 'terminalRun') : undefined }); }, [item, lang, canUseTerminal]); const stampEl = stampLabel ? <div className="stamp">{stampLabel}</div> : null;
  if (item.kind === 'user') {
    const userImages = (item.media || []).filter(isImageMedia);
    const userFiles = (item.media || []).filter((x) => !isImageMedia(x));
    const hasText = Boolean(item.text && item.text.trim());
    const showBox = hasText || userFiles.length > 0;
    const isSending = item.sendStatus === 'sending';
    const isFailed = item.sendStatus === 'failed';
    const isQueued = item.sendStatus === 'accepted_queued';
    const failedControls = isFailed && item.clientMsgId ? (
      <span className="subchat-failed-acts">
        <button
          type="button"
          className="subchat-failed-btn"
          title={item.sendError || t('msgSendFailed')}
          onClick={() => onRetryFailed?.(item.clientMsgId!)}
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="9.5" />
            <path d="M12 7.5v5.5" />
            <circle cx="12" cy="16.2" r="0.9" fill="currentColor" stroke="none" />
          </svg>
          <span>{t('msgSendFailedTapRetry')}</span>
        </button>
        <button
          type="button"
          className="subchat-failed-del"
          onClick={() => onDeleteFailed?.(item.clientMsgId!)}
        >
          {t('msgDeleteFailed')}
        </button>
      </span>
    ) : null;
    const statusEl = item.delegated || (!isFailed && !showUserStatus) ? null : isSending ? (
      <span className="msg-steer-status is-inline is-sending" role="status">
        <span className="msg-sending-spin" aria-hidden="true" />
        <span>{t('msgSending')}</span>
      </span>
    ) : isFailed ? (
      failedControls
    ) : isQueued ? (
      <span className="msg-steer-status is-inline is-queued">
        <span className="msg-queued-dot" aria-hidden="true" />
        <span>{t(item.appliedMode === 'queued_front' ? 'msgStatusQueuedFront' : 'queueItemQueued')}</span>
      </span>
    ) : item.sendStatus === 'accepted_durable_pending' ? (
      <span className="msg-steer-status is-inline is-delivered">
        <span>{t('msgStatusDelivered')}</span>
      </span>
    ) : userStatus === 'replied' ? (
      <span className="msg-steer-status is-inline is-replied">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M5 13l4.5 4.5L19 8" />
        </svg>
        <span>{t('msgStatusReplied')}</span>
      </span>
    ) : userStatus === 'processing' ? (
      <span className="msg-steer-status is-inline is-processing">
        <span>{t('msgStatusProcessing')}</span>
      </span>
    ) : (
      <span className="msg-steer-status is-inline is-delivered">
        <span>{t('msgStatusDelivered')}</span>
      </span>
    );
    return (
      <>
        {stampEl}
        <div className={`subchat-turn me${isSending ? ' is-sending' : ''}${isFailed ? ' is-failed' : ''}`} data-send-status={item.sendStatus || undefined}>
          {userImages.length > 0 && (<UserImageThumbs media={item.media} lang={lang} align="start" onPreviewImage={onPreviewImage} />)}
          {showBox ? (
            <div className={`subchat-prompt-box${isSending ? ' is-sending' : ''}${isFailed ? ' is-failed' : ''}${isQueued ? ' is-queued-user' : ''}`}>
              <div className="subchat-prompt-hd">
                <span className="subchat-prompt-who">{item.delegated ? t('subBotRoleDelegated') : t('subBotYou')}</span>
                {statusEl}
                {item.time && <span className="subchat-prompt-time">{item.time}</span>}
              </div>
              {hasText && (userImages.length > 0 ? (<div className="subchat-prompt-text"><UserMessageText text={item.text} media={item.media} lang={lang} onPreviewImage={onPreviewImage} /></div>) : (<div className="subchat-prompt-text">{item.text}</div>))}
              {userFiles.length > 0 && (<MessageAttachments media={userFiles} hideImages lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenFileInStage} />)}
            </div>
          ) : (
            <div className="subchat-turn-foot">
              <span>{item.delegated ? t('subBotRoleDelegated') : t('subBotYou')}</span>
              {statusEl}
              {item.time && <span>{item.time}</span>}
            </div>
          )}
        </div>
      </>
    );
  }
  if (item.kind === 'steps') { const uniqTools = Array.from(new Set(item.tools)); const summary = uniqTools.length > 0 ? t('subBotToolsSummary', { n: item.tools.length, preview: uniqTools.slice(0, 3).join(', ') }) : t('subBotStepsSummary', { n: item.entries.length }); return (<>{stampEl}<div className="subchat-steps"><button type="button" className={`subchat-steps-btn${stepsOpen ? ' open' : ''}`} aria-expanded={stepsOpen} onClick={() => onToggleSteps(item.id)}><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="m9 18 6-6-6-6" /></svg><span>{summary}</span></button>{stepsOpen && (<div className="subchat-steps-list">{item.entries.map((e) => (<div key={e.seq} className="subchat-step-row"><span className="subchat-step-txt">{e.text}</span><span className="subchat-step-time">{e.time}</span></div>))}</div>)}</div></>); } if (item.kind === 'error') { return (<>{stampEl}<div className="task-drawer-err">{item.text}</div></>); }
  return (<>{stampEl}<div className="subchat-turn bot">{item.text && (<div className="subchat-prose md" data-task-id={taskId} dangerouslySetInnerHTML={{ __html: assistantHtml }} />)} {item.media && item.media.length > 0 && (<MessageAttachments media={item.media} lang={lang} onPreviewImage={onPreviewImage} onPreviewTextAttachment={onPreviewTextAttachment} onOpenFileInStage={onOpenFileInStage} />)} {(item.time || item.text) && (<div className="subchat-turn-foot">{item.time && <span>{item.time}</span>} {item.text && (<button type="button" className="subchat-copy-btn" onClick={() => onCopyReply(item.id, item.text)}>{isCopied ? t('copied') : t('copy')}</button>)}</div>)}</div></>);
};
export const StageTaskStreamRow = React.memo(StageTaskStreamRowInner);
