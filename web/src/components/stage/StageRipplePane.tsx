import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type {
  BotStatus,
  BotTask,
  NodeInfo,
  ResolvedLang,
  Ripple,
  RipplePost,
  TaskLandResult,
} from '../../types';
import {
  APIError,
  addRippleMembers,
  fetchRipple,
  fetchRipplePosts,
  landRippleMember,
  postRippleBoard,
  updateRipple,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import { rippleDraftKey } from '../../lib/chatDrafts';
import { useChatDraft } from '../../hooks/useChatDraft';
import {
  isRippleActive,
  isSubBotBlocked,
  isSubBotRunning,
  isTaskTerminal,
  subBotAvatarSeed,
  taskStatusTone,
} from '../../lib/tasks';
import { formatClockTime } from '../../lib/theme';
import { BotAvatar } from '../BotAvatar';

interface StageRipplePaneProps {
  rippleId: string;
  ripple: Ripple | null;
  bots?: BotStatus[];
  nodes?: NodeInfo[];
  rippleRefreshSeq: number;
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onRippleUpdated: (ripple: Ripple) => void;
  onOpenMemberTask: (task: BotTask) => void;
}

interface LandConflictInfo {
  alias: string;
  message: string;
  conflicts: string[];
  branch?: string;
}

function formatLandSuccessToast(
  res: TaskLandResult,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  if (res.clean) return t('taskLandClean');
  const count = res.appliedFiles?.length ?? 0;
  if (res.targetBranch) {
    return t('taskLandDoneBranch', { n: count, branch: res.targetBranch });
  }
  if (Array.isArray(res.appliedFiles)) {
    return t('taskLandDone', { n: count });
  }
  return t('taskLandOk');
}

function isReviewerRole(role?: string): boolean {
  const r = (role || '').trim().toLowerCase();
  return r === 'reviewer' || r === 'verifier';
}

function canLandMember(m: BotTask): boolean {
  return (
    m.isolation === 'worktree' &&
    Boolean(m.worktreePath) &&
    (m.status === 'completed' || m.status === 'waiting' || m.status === 'paused_quota')
  );
}

function firstReadableLine(text?: string, maxLen = 120): string {
  const raw = (text || '')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/[#>*_`]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
  if (!raw) return '';
  return raw.length > maxLen ? `${raw.slice(0, maxLen - 1)}…` : raw;
}

function memberDisplayName(m: BotTask): string {
  const alias = (m.alias || '').trim();
  const title = (m.title || '').trim();
  if (title && title !== `@${alias}` && title !== alias) return title;
  if (alias) return alias;
  return m.id;
}

function memberSummaryLine(
  m: BotTask,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  if (m.status === 'failed' && m.error) {
    return firstReadableLine(m.error, 110);
  }
  if (isSubBotRunning(m.status)) {
    const live = firstReadableLine(m.liveText, 110);
    if (live) return live;
  }
  const out = firstReadableLine(m.output, 110);
  if (out) return out;
  const prompt = firstReadableLine(m.prompt, 110);
  if (prompt && !prompt.startsWith('[Ripple Member Session]')) return prompt;
  return t('rippleNoSummary');
}

export const StageRipplePane: React.FC<StageRipplePaneProps> = ({
  rippleId,
  ripple: initialRipple,
  bots = [],
  rippleRefreshSeq,
  lang,
  onToast,
  onRippleUpdated,
  onOpenMemberTask,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [ripple, setRipple] = useState<Ripple | null>(initialRipple);
  const [posts, setPosts] = useState<RipplePost[]>([]);
  const [draft, setDraft] = useChatDraft(rippleDraftKey(rippleId));
  const [posting, setPosting] = useState(false);
  const [busyAction, setBusyAction] = useState(false);
  const [err, setErr] = useState('');
  const [landConflict, setLandConflict] = useState<LandConflictInfo | null>(null);
  const [landPrompt, setLandPrompt] = useState<{ alias: string; branch?: string } | null>(null);
  const [landRemoveWorktree, setLandRemoveWorktree] = useState(true);
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false);
  const [closeCleanupWorktrees, setCloseCleanupWorktrees] = useState(true);
  const [timelineOpen, setTimelineOpen] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);

  const [addOpen, setAddOpen] = useState(false);
  const [newAlias, setNewAlias] = useState('');
  const [newRole, setNewRole] = useState<'worker' | 'verifier' | 'reviewer'>('worker');
  const [newIsolation, setNewIsolation] = useState<'worktree' | 'current'>('worktree');
  const [newBrief, setNewBrief] = useState('');

  const lastSeqRef = useRef(0);
  const rippleInputRef = useRef<HTMLInputElement | null>(null);
  const moreMenuRef = useRef<HTMLDivElement | null>(null);
  const onRippleUpdatedRef = useRef(onRippleUpdated);
  onRippleUpdatedRef.current = onRippleUpdated;

  useEffect(() => {
    if (initialRipple && initialRipple.id === rippleId) {
      setRipple(initialRipple);
    }
  }, [initialRipple, rippleId]);

  const loadAll = useCallback(
    async (reset = false) => {
      if (!rippleId) return;
      try {
        const [rp, newPosts] = await Promise.all([
          fetchRipple(rippleId),
          fetchRipplePosts(rippleId, { afterSeq: reset ? 0 : lastSeqRef.current, limit: 300 }),
        ]);
        setRipple(rp);
        onRippleUpdatedRef.current(rp);
        if (reset) {
          setPosts(newPosts);
          lastSeqRef.current = newPosts.length > 0 ? newPosts[newPosts.length - 1].seq : 0;
        } else if (newPosts.length > 0) {
          setPosts((prev) => {
            const seen = new Set(prev.map((p) => p.seq));
            const merged = [...prev];
            for (const p of newPosts) {
              if (!seen.has(p.seq)) merged.push(p);
            }
            return merged;
          });
          lastSeqRef.current = newPosts[newPosts.length - 1].seq;
        }
      } catch (e) {
        if (e instanceof Error && e.message !== 'unauthorized') setErr(e.message);
      }
    },
    [rippleId]
  );

  useEffect(() => {
    lastSeqRef.current = 0;
    setPosts([]);
    setErr('');
    setLandConflict(null);
    setLandPrompt(null);
    setLandRemoveWorktree(true);
    setCloseConfirmOpen(false);
    setCloseCleanupWorktrees(true);
    setTimelineOpen(false);
    setMoreOpen(false);
    setAddOpen(false);
    void loadAll(true);
  }, [rippleId, loadAll]);

  useEffect(() => {
    if (!moreOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (moreMenuRef.current && !moreMenuRef.current.contains(e.target as Node)) {
        setMoreOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    return () => document.removeEventListener('mousedown', onPointerDown);
  }, [moreOpen]);

  useEffect(() => {
    if (!landPrompt && !closeConfirmOpen && !addOpen && !moreOpen) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busyAction) {
        e.stopPropagation();
        setLandPrompt(null);
        setCloseConfirmOpen(false);
        setAddOpen(false);
        setMoreOpen(false);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [landPrompt, closeConfirmOpen, addOpen, moreOpen, busyAction]);

  useEffect(() => {
    if (rippleRefreshSeq > 0) {
      void loadAll(false);
    }
  }, [rippleRefreshSeq, loadAll]);

  const members = useMemo(() => ripple?.members || [], [ripple?.members]);

  const { workers, reviews, blockedMembers, landableMembers } = useMemo(() => {
    const w: BotTask[] = [];
    const rv: BotTask[] = [];
    const blk: BotTask[] = [];
    const lnd: BotTask[] = [];
    for (const m of members) {
      if (isReviewerRole(m.role)) {
        rv.push(m);
      } else {
        w.push(m);
      }
      if (isSubBotBlocked(m.status)) {
        blk.push(m);
      }
      if (canLandMember(m)) {
        lnd.push(m);
      }
    }
    return { workers: w, reviews: rv, blockedMembers: blk, landableMembers: lnd };
  }, [members]);

  const completedWorkersCount = useMemo(
    () => workers.filter((m) => m.status === 'completed').length,
    [workers]
  );
  const runningReviewsCount = useMemo(
    () => reviews.filter((m) => isSubBotRunning(m.status)).length,
    [reviews]
  );
  const runningAnyCount = useMemo(
    () => members.filter((m) => isSubBotRunning(m.status)).length,
    [members]
  );

  const handlePost = async (e?: React.FormEvent) => {
    if (e) e.preventDefault();
    const body = draft.trim();
    if (!body || posting) return;
    setPosting(true);
    setErr('');
    try {
      await postRippleBoard(rippleId, {
        body,
        authorKind: 'user',
        authorAlias: 'user',
      });
      setDraft('');
      setTimelineOpen(true);
      await loadAll(false);
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setPosting(false);
    }
  };

  const handleStatusChange = async (nextStatus: string) => {
    if (!ripple || busyAction) return;
    setBusyAction(true);
    setErr('');
    setMoreOpen(false);
    try {
      const updated = await updateRipple(ripple.id, { status: nextStatus });
      setRipple(updated);
      onRippleUpdated(updated);
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setBusyAction(false);
    }
  };

  const handleCloseRipple = async (cleanupWorktrees: boolean) => {
    if (!ripple || busyAction) return;
    setBusyAction(true);
    setErr('');
    try {
      const updated = await updateRipple(ripple.id, {
        status: 'completed',
        cleanupWorktrees,
      });
      setCloseConfirmOpen(false);
      setRipple(updated);
      onRippleUpdated(updated);
      await loadAll(false);
    } catch (ex) {
      setCloseConfirmOpen(false);
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setBusyAction(false);
    }
  };

  const handleAddMember = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!ripple || busyAction || !newAlias.trim() || !newBrief.trim()) return;
    setBusyAction(true);
    setErr('');
    try {
      await addRippleMembers(ripple.id, {
        alias: newAlias.trim(),
        role: newRole,
        isolation: newIsolation,
        brief: newBrief.trim(),
      });
      setNewAlias('');
      setNewBrief('');
      setAddOpen(false);
      await loadAll(false);
    } catch (ex) {
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setBusyAction(false);
    }
  };

  const openLandPrompt = (m: BotTask) => {
    if (!ripple || busyAction) return;
    setLandRemoveWorktree(true);
    setLandPrompt({
      alias: m.alias || m.id,
      branch: m.worktreeBranch || m.branch,
    });
  };

  const executeLand = async (alias: string, removeWorktree: boolean, fallbackBranch?: string) => {
    if (!ripple || busyAction) return;
    setBusyAction(true);
    setErr('');
    setLandConflict(null);
    try {
      const res = await landRippleMember(ripple.id, alias, removeWorktree);
      setLandPrompt(null);
      onToast(formatLandSuccessToast(res, t));
      await loadAll(false);
    } catch (ex) {
      setLandPrompt(null);
      if (ex instanceof APIError && ex.message === 'unauthorized') return;
      if (ex instanceof APIError && ex.conflicts && ex.conflicts.length > 0) {
        setLandConflict({
          alias,
          message: ex.message,
          conflicts: ex.conflicts,
          branch: ex.branch || fallbackBranch,
        });
        return;
      }
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setBusyAction(false);
    }
  };

  const executeLandAll = async () => {
    if (!ripple || busyAction || landableMembers.length === 0) return;
    setBusyAction(true);
    setErr('');
    setLandConflict(null);
    let mergedCount = 0;
    try {
      for (const m of landableMembers) {
        const alias = m.alias || m.id;
        try {
          await landRippleMember(ripple.id, alias, true);
          mergedCount += 1;
        } catch (ex) {
          if (ex instanceof APIError && ex.message === 'unauthorized') return;
          if (ex instanceof APIError && ex.conflicts && ex.conflicts.length > 0) {
            setLandConflict({
              alias,
              message: ex.message,
              conflicts: ex.conflicts,
              branch: ex.branch || m.worktreeBranch || m.branch,
            });
            break;
          }
          if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
          break;
        }
      }
      if (mergedCount > 0) {
        onToast(t('rippleMergeDoneAll', { n: mergedCount }));
      }
      await loadAll(false);
    } finally {
      setBusyAction(false);
    }
  };

  const authorDisplay = (p: RipplePost): string => {
    if (p.authorKind === 'user') return t('rippleRoleUser');
    if (p.authorKind === 'system') return t('rippleRoleSystem');
    if (p.authorAlias === 'coordinator' || p.authorKind === 'coordinator') {
      return t('rippleRoleCoordinator');
    }
    return p.authorAlias || p.authorKind;
  };

  const live = ripple ? isRippleActive(ripple.status) : false;
  const projectDir = ripple?.workdir || ripple?.repoRoot || '';

  const headerStatus = useMemo(() => {
    if (!ripple) return { text: '', tone: 'mute' as const, pulse: false };
    if (!live) {
      const sKey = `rippleStatus_${ripple.status}`;
      const lbl = translate(lang, sKey) === sKey ? ripple.status : t(sKey);
      return {
        text: lbl,
        tone: ripple.status === 'completed' ? ('ok' as const) : ('mute' as const),
        pulse: false,
      };
    }
    if (blockedMembers.length > 0) {
      return {
        text: t('rippleBlockedCount', { n: blockedMembers.length }),
        tone: 'busy' as const,
        pulse: true,
      };
    }
    const parts: string[] = [];
    if (workers.length > 0) {
      parts.push(t('rippleProgressSummary', { done: completedWorkersCount, total: workers.length }));
    }
    if (runningReviewsCount > 0) {
      parts.push(t('rippleReviewingCount', { n: runningReviewsCount }));
    }
    if (parts.length > 0) {
      return {
        text: parts.join(' · '),
        tone: runningAnyCount > 0 ? ('ok' as const) : ('mute' as const),
        pulse: runningAnyCount > 0,
      };
    }
    const sKey = `rippleStatus_${ripple.status}`;
    const lbl = translate(lang, sKey) === sKey ? ripple.status : t(sKey);
    return {
      text: lbl,
      tone: ripple.status === 'paused' ? ('busy' as const) : ('ok' as const),
      pulse: ripple.status === 'active' && runningAnyCount > 0,
    };
  }, [
    ripple,
    live,
    lang,
    blockedMembers.length,
    workers.length,
    completedWorkersCount,
    runningReviewsCount,
    runningAnyCount,
  ]);

  const renderMemberRow = (m: BotTask) => {
    const running = isSubBotRunning(m.status);
    const blocked = isSubBotBlocked(m.status);
    const tone = taskStatusTone(m.status);
    const sKey = `taskStatus_${m.status}`;
    const sLbl = translate(lang, sKey) === sKey ? m.status : t(sKey);
    const statusClass = running
      ? 'is-ok'
      : blocked
        ? 'is-busy'
        : tone === 'bad'
          ? 'is-bad'
          : 'is-mute';
    const showLand = canLandMember(m);
    const isRev = isReviewerRole(m.role);

    return (
      <div key={m.id} className="ripple-ov-row">
        <button
          type="button"
          className="ripple-ov-row-btn"
          onClick={() => onOpenMemberTask(m)}
        >
          <BotAvatar
            id={subBotAvatarSeed(m)}
            bots={bots}
            busy={running}
            subBot
            parentBotId={m.botId || ripple?.botId}
            className="ripple-member-av"
          />
          <div className="ripple-ov-row-body">
            <div className="ripple-ov-row-top">
              <span className="ripple-ov-row-name">{memberDisplayName(m)}</span>
              {isRev && (
                <span className="ripple-ov-role-hint">
                  {m.role === 'verifier' ? t('rippleRoleVerifier') : t('rippleRoleReviewer')}
                </span>
              )}
            </div>
            <div className="ripple-ov-row-sub">{memberSummaryLine(m, t)}</div>
          </div>
          <span className={`ripple-ov-status ${statusClass}`}>
            {(running || blocked) && <span className={`ripple-ov-dot ${statusClass} pulse`} />}
            <span>{sLbl}</span>
          </span>
        </button>
        {showLand && (
          <button
            type="button"
            className="ripple-ov-row-land"
            disabled={busyAction}
            onClick={() => openLandPrompt(m)}
          >
            {t('rippleLandAction')}
          </button>
        )}
      </div>
    );
  };

  return (
    <div className="ripple-pane">
      <div className="ripple-inner">
        <header className="ripple-ov-head">
          <div className="ripple-ov-head-top">
            <h2 className="ripple-hd-title">{ripple?.title || rippleId}</h2>
            <div className="ripple-ov-head-acts">
              {live && (
                <button
                  type="button"
                  className="ripple-ov-end-btn"
                  disabled={busyAction}
                  onClick={() => {
                    setCloseCleanupWorktrees(true);
                    setCloseConfirmOpen(true);
                  }}
                >
                  {t('rippleCloseAction')}
                </button>
              )}
              <div className="ripple-more-wrap" ref={moreMenuRef}>
                <button
                  type="button"
                  className="ripple-more-btn"
                  aria-label={t('rippleMoreActions')}
                  aria-expanded={moreOpen}
                  onClick={() => setMoreOpen((v) => !v)}
                >
                  <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                    <circle cx="5" cy="12" r="1.8" />
                    <circle cx="12" cy="12" r="1.8" />
                    <circle cx="19" cy="12" r="1.8" />
                  </svg>
                </button>
                {moreOpen && ripple && (
                  <div className="ripple-more-pop" role="menu">
                    <div className="ripple-more-sec-hd">{t('rippleDetailsTitle')}</div>
                    {projectDir && (
                      <div className="ripple-more-meta">
                        <span className="ripple-more-k">{t('rippleProjectDir')}</span>
                        <span className="ripple-more-v" title={projectDir}>
                          {projectDir}
                        </span>
                      </div>
                    )}
                    {ripple.targetBranch && (
                      <div className="ripple-more-meta">
                        <span className="ripple-more-k">{t('rippleTargetBranch')}</span>
                        <span className="ripple-more-v" title={ripple.targetBranch}>
                          {ripple.targetBranch}
                        </span>
                      </div>
                    )}
                    <div className="ripple-more-meta">
                      <span className="ripple-more-k">{t('rippleTurnsLabel')}</span>
                      <span className="ripple-more-v">
                        {ripple.totalTurns}/{ripple.maxTurns}
                      </span>
                    </div>
                    {ripple.totalCostUsd > 0 && (
                      <div className="ripple-more-meta">
                        <span className="ripple-more-k">{t('rippleCostLabel')}</span>
                        <span className="ripple-more-v">${ripple.totalCostUsd.toFixed(4)}</span>
                      </div>
                    )}
                    {live && (
                      <>
                        <div className="ripple-more-div" />
                        <button
                          type="button"
                          role="menuitem"
                          className="ripple-more-item"
                          disabled={busyAction}
                          onClick={() =>
                            void handleStatusChange(
                              ripple.status === 'paused' ? 'active' : 'paused'
                            )
                          }
                        >
                          {ripple.status === 'paused'
                            ? t('rippleResumeAction')
                            : t('ripplePauseAction')}
                        </button>
                        <button
                          type="button"
                          role="menuitem"
                          className="ripple-more-item"
                          disabled={busyAction}
                          onClick={() => {
                            setMoreOpen(false);
                            setAddOpen(true);
                          }}
                        >
                          {t('rippleAddMember')}
                        </button>
                      </>
                    )}
                  </div>
                )}
              </div>
            </div>
          </div>

          {ripple?.goal && <p className="ripple-hd-goal">{ripple.goal}</p>}

          <div className="ripple-ov-summary-bar">
            <div className="ripple-ov-summary-left">
              {headerStatus.text && (
                <span className={`ripple-ov-status is-${headerStatus.tone}`}>
                  <span
                    className={`ripple-ov-dot is-${headerStatus.tone}${
                      headerStatus.pulse ? ' pulse' : ''
                    }`}
                  />
                  <span>{headerStatus.text}</span>
                </span>
              )}
              {members.length > 0 && (
                <span className="ripple-ov-meta-txt">
                  {t('rippleSubTasksCount', { n: members.length })}
                </span>
              )}
            </div>
            {landableMembers.length > 1 && (
              <button
                type="button"
                className="btn go ripple-mini-btn"
                disabled={busyAction}
                onClick={() => void executeLandAll()}
              >
                {t('rippleLandAllAction', { n: landableMembers.length })}
              </button>
            )}
          </div>
        </header>

        {err && <div className="ripple-err">{err}</div>}

        {landConflict && (
          <div className="worktree-conflict" role="alert">
            <div className="worktree-conflict-hd">
              <div className="row-inline-sm row-wrap flex-1">
                <span className="worktree-conflict-title">
                  {t('taskLandConflictTitle', { n: landConflict.conflicts.length })}
                </span>
                <span className="worktree-conflict-branch">@{landConflict.alias}</span>
                {landConflict.branch && (
                  <span className="worktree-conflict-branch" title={landConflict.branch}>
                    {landConflict.branch}
                  </span>
                )}
              </div>
              <button
                type="button"
                className="worktree-conflict-close"
                aria-label={t('close')}
                onClick={() => setLandConflict(null)}
              >
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2.2"
                  strokeLinecap="round"
                >
                  <path d="M18 6 6 18M6 6l12 12" />
                </svg>
              </button>
            </div>
            <ul className="worktree-conflict-files">
              {landConflict.conflicts.map((filePath) => (
                <li key={filePath}>{filePath}</li>
              ))}
            </ul>
            {landConflict.message && landConflict.message !== 'HTTP 409' && (
              <div className="worktree-conflict-detail">{landConflict.message}</div>
            )}
          </div>
        )}

        {blockedMembers.length > 0 && (
          <section className="ripple-ov-sec">
            <div className="ripple-sec-title">{t('rippleAttentionTitle')}</div>
            <div className="ripple-attention-list">
              {blockedMembers.map((m) => {
                const sKey = `taskStatus_${m.status}`;
                const sLbl = translate(lang, sKey) === sKey ? m.status : t(sKey);
                return (
                  <button
                    key={m.id}
                    type="button"
                    className="ripple-attention-row"
                    onClick={() => onOpenMemberTask(m)}
                  >
                    <span className="ripple-ov-dot is-busy pulse" />
                    <div className="ripple-attention-body">
                      <div className="ripple-attention-title">
                        {memberDisplayName(m)} · {sLbl}
                      </div>
                      <div className="ripple-attention-desc">{memberSummaryLine(m, t)}</div>
                    </div>
                    <span className="ripple-attention-cta">{t('rippleAttentionAction')}</span>
                  </button>
                );
              })}
            </div>
          </section>
        )}

        {members.length === 0 ? (
          <div className="ripple-empty">{t('rippleMembersEmpty')}</div>
        ) : (
          <>
            {workers.length > 0 && (
              <section className="ripple-ov-sec">
                <div className="ripple-sec-row">
                  <span className="ripple-sec-title">{t('rippleSectionWorkers')}</span>
                  <span className="ripple-sec-count">{workers.length}</span>
                </div>
                <div className="ripple-member-card">{workers.map(renderMemberRow)}</div>
              </section>
            )}

            {reviews.length > 0 && (
              <section className="ripple-ov-sec">
                <div className="ripple-sec-row">
                  <span className="ripple-sec-title">{t('rippleSectionReviews')}</span>
                  <span className="ripple-sec-count">{reviews.length}</span>
                </div>
                <div className="ripple-member-card">{reviews.map(renderMemberRow)}</div>
              </section>
            )}
          </>
        )}

        <section className="ripple-ov-sec">
          <button
            type="button"
            className="ripple-tl-toggle"
            aria-expanded={timelineOpen}
            onClick={() => setTimelineOpen((v) => !v)}
          >
            <span>{t('rippleTimelineTitle', { n: posts.length })}</span>
            <span>
              {timelineOpen ? t('rippleTimelineCollapse') : t('rippleTimelineExpand')}
            </span>
          </button>
          {timelineOpen && (
            <div className="ripple-tl-list">
              {posts.length === 0 ? (
                <div className="ripple-tl-empty">{t('rippleBoardEmpty')}</div>
              ) : (
                posts.map((p) => (
                  <div key={p.seq} className="ripple-tl-item">
                    <span className="ripple-tl-time">{formatClockTime(p.createdAt)}</span>
                    <span className="ripple-tl-who">{authorDisplay(p)}</span>
                    <span className="ripple-tl-msg">{firstReadableLine(p.body, 220)}</span>
                  </div>
                ))
              )}
            </div>
          )}
        </section>

        {live && (
          <form
            className="ripple-steer-bar"
            onSubmit={(e) => void handlePost(e)}
            onClick={(e) => {
              const target = e.target as HTMLElement;
              if (target.closest('button, input')) return;
              rippleInputRef.current?.focus();
            }}
          >
            <input
              ref={rippleInputRef}
              type="text"
              className="ripple-steer-input"
              aria-label={t('rippleSteerPlaceholder')}
              value={draft}
              placeholder={t('rippleSteerPlaceholder')}
              onChange={(e) => setDraft(e.target.value)}
            />
            <button
              type="submit"
              className="ripple-steer-send"
              aria-label={t('ripplePostSend')}
              disabled={posting || !draft.trim()}
            >
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                strokeWidth="2.3"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M12 19V5M5 12l7-7 7 7" />
              </svg>
            </button>
          </form>
        )}
      </div>

      {addOpen && ripple && (
        <div
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="rippleAddDialogTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busyAction) setAddOpen(false);
          }}
        >
          <div className="dlg sm">
            <div className="dlg-h">
              <div>
                <h3 id="rippleAddDialogTitle">{t('rippleAddMember')}</h3>
              </div>
            </div>
            <form onSubmit={(e) => void handleAddMember(e)}>
              <div className="dlg-b ripple-add-dlg-body">
                <div className="ripple-add-row">
                  <input
                    type="text"
                    aria-label={t('rippleAliasPh')}
                    value={newAlias}
                    placeholder={t('rippleAliasPh')}
                    onChange={(e) => setNewAlias(e.target.value)}
                    required
                  />
                  <select
                    aria-label={t('rippleRoleWorker')}
                    value={newRole}
                    onChange={(e) =>
                      setNewRole(e.target.value as 'worker' | 'verifier' | 'reviewer')
                    }
                  >
                    <option value="worker">{t('rippleRoleWorker')}</option>
                    <option value="reviewer">{t('rippleRoleReviewer')}</option>
                    <option value="verifier">{t('rippleRoleVerifier')}</option>
                  </select>
                  <select
                    aria-label={t('rippleIsolationWorktree')}
                    value={newIsolation}
                    onChange={(e) => setNewIsolation(e.target.value as 'worktree' | 'current')}
                  >
                    <option value="worktree">{t('rippleIsolationWorktree')}</option>
                    <option value="current">{t('rippleIsolationCurrent')}</option>
                  </select>
                </div>
                <textarea
                  rows={3}
                  aria-label={t('rippleBriefPh')}
                  value={newBrief}
                  placeholder={t('rippleBriefPh')}
                  onChange={(e) => setNewBrief(e.target.value)}
                  required
                />
              </div>
              <div className="dlg-f">
                <button
                  type="button"
                  className="btn"
                  disabled={busyAction}
                  onClick={() => setAddOpen(false)}
                >
                  {t('cancel')}
                </button>
                <button
                  type="submit"
                  className="btn go"
                  disabled={busyAction || !newAlias.trim() || !newBrief.trim()}
                >
                  {t('rippleAddMember')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {landPrompt && ripple && (
        <div
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="rippleLandConfirmTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busyAction) setLandPrompt(null);
          }}
        >
          <div className="dlg sm">
            <div className="dlg-h">
              <div>
                <h3 id="rippleLandConfirmTitle">
                  {t('taskLandConfirmTitle', { title: landPrompt.alias })}
                </h3>
              </div>
            </div>
            <div className="dlg-b">
              <p>{t('taskLandConfirmDesc')}</p>
              <label className="worktree-check">
                <input
                  type="checkbox"
                  checked={landRemoveWorktree}
                  disabled={busyAction}
                  onChange={(e) => setLandRemoveWorktree(e.target.checked)}
                />
                <span>{t('taskLandRemoveWorktree')}</span>
              </label>
            </div>
            <div className="dlg-f">
              <button
                type="button"
                className="btn"
                disabled={busyAction}
                onClick={() => setLandPrompt(null)}
              >
                {t('cancel')}
              </button>
              <button
                type="button"
                className="btn go"
                disabled={busyAction}
                onClick={() =>
                  void executeLand(landPrompt.alias, landRemoveWorktree, landPrompt.branch)
                }
              >
                {t('rippleLandAction')}
              </button>
            </div>
          </div>
        </div>
      )}

      {closeConfirmOpen && ripple && (
        <div
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="rippleCloseConfirmTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busyAction) setCloseConfirmOpen(false);
          }}
        >
          <div className="dlg sm">
            <div className="dlg-h">
              <div>
                <h3 id="rippleCloseConfirmTitle">
                  {t('rippleCloseConfirmTitle', { title: ripple.title || ripple.id })}
                </h3>
              </div>
            </div>
            <div className="dlg-b">
              <p>{t('rippleCloseConfirmDesc')}</p>
              <label className="worktree-check">
                <input
                  type="checkbox"
                  checked={closeCleanupWorktrees}
                  disabled={busyAction}
                  onChange={(e) => setCloseCleanupWorktrees(e.target.checked)}
                />
                <span>{t('rippleCloseCleanupWorktrees')}</span>
              </label>
            </div>
            <div className="dlg-f">
              <button
                type="button"
                className="btn"
                disabled={busyAction}
                onClick={() => setCloseConfirmOpen(false)}
              >
                {t('cancel')}
              </button>
              <button
                type="button"
                className="btn bad"
                disabled={busyAction}
                onClick={() => void handleCloseRipple(closeCleanupWorktrees)}
              >
                {t('rippleCloseAction')}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
