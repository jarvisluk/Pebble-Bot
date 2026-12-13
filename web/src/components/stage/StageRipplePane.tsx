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
  isWorktreeUnlandedError,
  landRippleMember,
  postRippleBoard,
  retireRippleMember,
  updateRipple,
} from '../../lib/api';
import { translate } from '../../lib/i18n';
import { rippleDraftKey } from '../../lib/chatDrafts';
import { useChatDraft } from '../../hooks/useChatDraft';
import { renderMarkdownHtml } from '../../lib/markdown';
import {
  formatTaskPlacement,
  isRippleActive,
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

type RippleViewTab = 'board' | 'members' | 'graph';

interface GraphEdge {
  from: string;
  to: string;
  count: number;
  latest: boolean;
}

interface LandConflictInfo {
  alias: string;
  message: string;
  conflicts: string[];
  branch?: string;
}

interface RetireForcePrompt {
  alias: string;
  files: string[];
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

export const StageRipplePane: React.FC<StageRipplePaneProps> = ({
  rippleId,
  ripple: initialRipple,
  bots = [],
  nodes = [],
  rippleRefreshSeq,
  lang,
  onToast,
  onRippleUpdated,
  onOpenMemberTask,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);

  const [ripple, setRipple] = useState<Ripple | null>(initialRipple);
  const [posts, setPosts] = useState<RipplePost[]>([]);
  const [tab, setTab] = useState<RippleViewTab>('board');
  const [memberFilter, setMemberFilter] = useState('');
  const [draft, setDraft] = useChatDraft(rippleDraftKey(rippleId));
  const [posting, setPosting] = useState(false);
  const [busyAction, setBusyAction] = useState(false);
  const [err, setErr] = useState('');
  const [landConflict, setLandConflict] = useState<LandConflictInfo | null>(null);
  const [landPrompt, setLandPrompt] = useState<{ alias: string; branch?: string } | null>(null);
  const [landRemoveWorktree, setLandRemoveWorktree] = useState(true);
  const [retireForcePrompt, setRetireForcePrompt] = useState<RetireForcePrompt | null>(null);
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false);
  const [closeCleanupWorktrees, setCloseCleanupWorktrees] = useState(true);

  const [addOpen, setAddOpen] = useState(false);
  const [newAlias, setNewAlias] = useState('');
  const [newRole, setNewRole] = useState<'worker' | 'verifier' | 'reviewer'>('worker');
  const [newIsolation, setNewIsolation] = useState<'worktree' | 'current'>('worktree');
  const [newBrief, setNewBrief] = useState('');

  const [replayLive, setReplayLive] = useState(true);
  const [replayStep, setReplayStep] = useState(0);

  const lastSeqRef = useRef(0);
  const feedEndRef = useRef<HTMLDivElement | null>(null);
  const rippleInputRef = useRef<HTMLTextAreaElement | null>(null);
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
    setRetireForcePrompt(null);
    setCloseConfirmOpen(false);
    setCloseCleanupWorktrees(true);
    void loadAll(true);
  }, [rippleId, loadAll]);

  useEffect(() => {
    if (!landPrompt && !retireForcePrompt && !closeConfirmOpen) return;
    const onEsc = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busyAction) {
        e.stopPropagation();
        setLandPrompt(null);
        setRetireForcePrompt(null);
        setCloseConfirmOpen(false);
      }
    };
    document.addEventListener('keydown', onEsc, true);
    return () => document.removeEventListener('keydown', onEsc, true);
  }, [landPrompt, retireForcePrompt, closeConfirmOpen, busyAction]);

  useEffect(() => {
    if (rippleRefreshSeq > 0) {
      void loadAll(false);
    }
  }, [rippleRefreshSeq, loadAll]);

  useEffect(() => {
    if (replayLive) {
      setReplayStep(posts.length);
    }
  }, [posts.length, replayLive]);

  const members = useMemo(() => ripple?.members || [], [ripple?.members]);

  const memberGroups = useMemo(() => {
    const active: BotTask[] = [];
    const waiting: BotTask[] = [];
    const retired: BotTask[] = [];
    for (const m of members) {
      if (m.status === 'waiting' || m.status === 'paused_quota') {
        waiting.push(m);
      } else if (isTaskTerminal(m.status)) {
        retired.push(m);
      } else {
        active.push(m);
      }
    }
    return { active, waiting, retired };
  }, [members]);

  const memberAliases = useMemo(() => {
    const set = new Set<string>(['coordinator']);
    for (const m of members) {
      if (m.alias) set.add(m.alias);
    }
    return Array.from(set);
  }, [members]);

  const filteredPosts = useMemo(() => {
    if (!memberFilter) return posts;
    const needle = memberFilter.toLowerCase();
    return posts.filter(
      (p) =>
        (p.authorAlias || '').toLowerCase() === needle ||
        (p.mentions || []).some((m) => m.toLowerCase() === needle || m.toLowerCase() === 'all')
    );
  }, [posts, memberFilter]);

  const graphData = useMemo(() => {
    const sliceCount = replayLive ? posts.length : Math.min(Math.max(replayStep, 0), posts.length);
    const visible = posts.slice(0, sliceCount);
    const nodeSet = new Set<string>(['coordinator']);
    for (const m of members) {
      if (m.alias) nodeSet.add(m.alias);
    }
    const edgeMap = new Map<string, GraphEdge>();
    let lastEdgeKey = '';
    for (const p of visible) {
      const from = (p.authorAlias || p.authorKind || 'system').toLowerCase();
      if (from === 'system') continue;
      nodeSet.add(from);
      for (const rawTo of p.mentions || []) {
        const to = rawTo.toLowerCase();
        if (!to || to === 'all' || to === from) continue;
        nodeSet.add(to);
        const key = `${from}->${to}`;
        const prev = edgeMap.get(key);
        edgeMap.set(key, { from, to, count: (prev?.count || 0) + 1, latest: false });
        lastEdgeKey = key;
      }
    }
    if (lastEdgeKey && edgeMap.has(lastEdgeKey)) {
      edgeMap.get(lastEdgeKey)!.latest = true;
    }
    const nodes = Array.from(nodeSet);
    const cx = 300;
    const cy = 160;
    const rx = nodes.length <= 2 ? 150 : 210;
    const ry = nodes.length <= 2 ? 0 : 108;
    const pos: Record<string, { x: number; y: number }> = {};
    nodes.forEach((n, i) => {
      const angle = (Math.PI * 2 * i) / Math.max(nodes.length, 1) - Math.PI / 2;
      pos[n] = {
        x: Math.round(cx + rx * Math.cos(angle)),
        y: Math.round(cy + ry * Math.sin(angle)),
      };
    });
    return { nodes, pos, edges: Array.from(edgeMap.values()), sliceCount };
  }, [posts, members, replayLive, replayStep]);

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
      await loadAll(false);
      feedEndRef.current?.scrollIntoView({ behavior: 'smooth' });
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

  const handleRetire = async (alias: string, force = false, fallbackBranch?: string) => {
    if (!ripple || busyAction) return;
    setBusyAction(true);
    setErr('');
    try {
      await retireRippleMember(ripple.id, alias, force);
      if (force) setRetireForcePrompt(null);
      await loadAll(false);
    } catch (ex) {
      if (ex instanceof APIError && ex.message === 'unauthorized') return;
      if (!force && isWorktreeUnlandedError(ex)) {
        setRetireForcePrompt({
          alias,
          files: ex instanceof APIError && ex.files ? ex.files : [],
          branch: (ex instanceof APIError && ex.branch) || fallbackBranch,
        });
        return;
      }
      if (force) setRetireForcePrompt(null);
      if (ex instanceof Error && ex.message !== 'unauthorized') setErr(ex.message);
    } finally {
      setBusyAction(false);
    }
  };

  const authorDisplay = (p: RipplePost): string => {
    if (p.authorKind === 'user') return t('rippleRoleUser');
    if (p.authorKind === 'system') return t('rippleRoleSystem');
    if (p.authorAlias === 'coordinator') return `@coordinator · ${t('rippleRoleCoordinator')}`;
    return `@${p.authorAlias || p.authorKind}`;
  };

  const statusKey = ripple ? `rippleStatus_${ripple.status}` : '';
  const statusLabel = ripple
    ? translate(lang, statusKey) === statusKey
      ? ripple.status
      : t(statusKey)
    : '';
  const live = ripple ? isRippleActive(ripple.status) : false;
  const projectDir = ripple?.workdir || ripple?.repoRoot || '';

  const renderMemberRow = (m: BotTask) => {
    const tone = taskStatusTone(m.status);
    const sKey = `taskStatus_${m.status}`;
    const sLbl = translate(lang, sKey) === sKey ? m.status : t(sKey);
    const canLand =
      m.isolation === 'worktree' &&
      Boolean(m.worktreePath) &&
      (m.status === 'waiting' || m.status === 'completed' || m.status === 'paused_quota');
    const canRetire = !isTaskTerminal(m.status);
    const memberBranch = m.worktreeBranch || m.branch || '';
    const placement = formatTaskPlacement(m, nodes, t);

    return (
      <div key={m.id} className="ripple-member-row">
        <button type="button" className="ripple-member-main" onClick={() => onOpenMemberTask(m)}>
          <BotAvatar
            id={subBotAvatarSeed(m)}
            bots={bots}
            busy={isSubBotRunning(m.status)}
            subBot
            parentBotId={m.botId || ripple?.botId}
            className="ripple-member-av"
          />
          <div className="ripple-member-info">
            <div className="ripple-member-top">
              <span className="ripple-member-alias">@{m.alias || m.title || m.id}</span>
              {m.role && <span className="ripple-tag">{m.role}</span>}
              {m.isolation === 'worktree' && <span className="ripple-tag">worktree</span>}
              {memberBranch && (
                <span className="ripple-tag ripple-branch-tag" title={memberBranch}>
                  {memberBranch}
                </span>
              )}
              {placement && (
                <span
                  className={`task-pill${placement.isSplit || placement.mode === 'remote_same_peer' ? ' device' : ''}`}
                  title={placement.reason}
                >
                  {placement.modeLabel}
                </span>
              )}
              <span className={`task-pill ${tone}`}>
                {!isTaskTerminal(m.status) && m.status !== 'waiting' && <span className="task-dot pulse" />}
                <span>{sLbl}</span>
              </span>
            </div>
            <div className="ripple-member-meta">
              {placement?.isSplit && <span>{placement.summary}</span>}
              {!placement?.isSplit && placement?.mode === 'remote_same_peer' && placement.targetDeviceLabel && (
                <span>{placement.targetDeviceLabel}</span>
              )}
              <span>{[m.harness, m.model].filter(Boolean).join(' / ') || m.id}</span>
              {typeof m.costUsd === 'number' && m.costUsd > 0 && <span>${m.costUsd.toFixed(4)}</span>}
            </div>
          </div>
        </button>
        <div className="ripple-member-acts">
          {canLand && (
            <button
              type="button"
              className="mp ok"
              disabled={busyAction}
              onClick={() => openLandPrompt(m)}
            >
              {t('rippleLandAction')}
            </button>
          )}
          {canRetire && (
            <button
              type="button"
              className="mp bad"
              disabled={busyAction}
              onClick={() => void handleRetire(m.alias || m.id, false, memberBranch || undefined)}
            >
              {t('rippleRetireAction')}
            </button>
          )}
        </div>
      </div>
    );
  };

  return (
    <div className="ripple-pane">
      <div className="ripple-inner">
        <div className="ripple-hd-card">
          <div className="ripple-hd-top">
            <div className="ripple-hd-title-wrap">
              <h2 className="ripple-hd-title">{ripple?.title || rippleId}</h2>
              {ripple && (
                <span className={`task-pill ${live ? 'ok' : 'busy'}`}>
                  {ripple.status === 'active' && <span className="task-dot pulse" />}
                  <span>{statusLabel}</span>
                </span>
              )}
            </div>
            {ripple && live && (
              <div className="ripple-hd-acts">
                <button
                  type="button"
                  className="btn ripple-mini-btn"
                  disabled={busyAction}
                  onClick={() =>
                    void handleStatusChange(ripple.status === 'paused' ? 'active' : 'paused')
                  }
                >
                  {ripple.status === 'paused' ? t('rippleResumeAction') : t('ripplePauseAction')}
                </button>
                <button
                  type="button"
                  className="btn ghost-bad ripple-mini-btn"
                  disabled={busyAction}
                  onClick={() => {
                    setCloseCleanupWorktrees(true);
                    setCloseConfirmOpen(true);
                  }}
                >
                  {t('rippleCloseAction')}
                </button>
              </div>
            )}
          </div>
          {ripple?.goal && <p className="ripple-hd-goal">{ripple.goal}</p>}
          {ripple && (projectDir || ripple.targetBranch) && (
            <div className="ripple-hd-meta">
              {projectDir && (
                <span className="ripple-hd-meta-item" title={projectDir}>
                  <span className="ripple-hd-meta-lbl">{t('rippleProjectDir')}</span>
                  <span className="ripple-hd-meta-val">{projectDir}</span>
                </span>
              )}
              {ripple.targetBranch && (
                <span className="ripple-hd-meta-item" title={ripple.targetBranch}>
                  <span className="ripple-hd-meta-lbl">{t('rippleTargetBranch')}</span>
                  <span className="ripple-tag ripple-branch-tag">{ripple.targetBranch}</span>
                </span>
              )}
            </div>
          )}
          {ripple && (
            <div className="ripple-hd-stats">
              <span>
                {t('rippleStripSummary', {
                  active: ripple.activeCount || 0,
                  waiting: ripple.waitingCount || 0,
                  posts: ripple.postCount || posts.length,
                })}
              </span>
              <span>
                {ripple.totalTurns}/{ripple.maxTurns} turns
              </span>
              {ripple.totalCostUsd > 0 && <span>${ripple.totalCostUsd.toFixed(4)}</span>}
            </div>
          )}
        </div>

        <div className="ripple-seg-bar" role="tablist">
          <div className="ripple-seg-group">
            {(['board', 'members', 'graph'] as RippleViewTab[]).map((k) => (
              <button
                key={k}
                type="button"
                role="tab"
                aria-selected={tab === k}
                className={`ripple-seg-btn${tab === k ? ' active' : ''}`}
                onClick={() => setTab(k)}
              >
                {k === 'board'
                  ? t('rippleTabBoard')
                  : k === 'members'
                    ? `${t('rippleTabMembers')} (${members.length})`
                    : t('rippleTabGraph')}
              </button>
            ))}
          </div>

          {tab === 'board' && (
            <select
              className="ripple-filter-select"
              aria-label={t('rippleFilterAll')}
              value={memberFilter}
              onChange={(e) => setMemberFilter(e.target.value)}
            >
              <option value="">{t('rippleFilterAll')}</option>
              {memberAliases.map((al) => (
                <option key={al} value={al}>
                  @{al}
                </option>
              ))}
            </select>
          )}

          {tab === 'members' && live && (
            <button
              type="button"
              className="btn go ripple-mini-btn"
              onClick={() => setAddOpen((v) => !v)}
            >
              + {t('rippleAddMember')}
            </button>
          )}
        </div>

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

        {tab === 'board' && (
          <div className="ripple-board-wrap">
            <div className="ripple-feed">
              {filteredPosts.length === 0 ? (
                <div className="ripple-empty">{t('rippleBoardEmpty')}</div>
              ) : (
                filteredPosts.map((p) => (
                  <article
                    key={p.seq}
                    className={`ripple-post${p.authorKind === 'user' ? ' is-user' : ''}${
                      p.authorKind === 'system' ? ' is-system' : ''
                    }`}
                  >
                    <header className="ripple-post-hd">
                      {(p.authorKind === 'coordinator' || p.authorKind === 'member') && (
                        <BotAvatar
                          id={
                            p.authorKind === 'coordinator' && ripple?.botId
                              ? ripple.botId
                              : `${ripple?.botId || ''}:${p.authorAlias || p.authorId || p.seq}`
                          }
                          bots={bots}
                          subBot={p.authorKind === 'member'}
                          parentBotId={ripple?.botId}
                          busy={
                            p.authorKind === 'member' &&
                            members.some(
                              (m) =>
                                (m.id === p.authorId || (p.authorAlias && m.alias === p.authorAlias)) &&
                                isSubBotRunning(m.status)
                            )
                          }
                          className="ripple-post-av"
                        />
                      )}
                      <span className="ripple-post-author">{authorDisplay(p)}</span>
                      {(p.mentions || []).length > 0 && (
                        <span className="ripple-post-mentions">
                          {(p.mentions || []).map((m) => (
                            <span key={m} className="ripple-mention-pill">
                              @{m}
                            </span>
                          ))}
                        </span>
                      )}
                      <span className="ripple-post-meta">
                        #{p.seq} · {formatClockTime(p.createdAt)}
                      </span>
                    </header>
                    <div
                      className="ripple-post-body md"
                      dangerouslySetInnerHTML={{
                        __html: renderMarkdownHtml(p.body || '', t('copy'), {
                          details: t('mdDetails'),
                          image: t('mdImage'),
                        }),
                      }}
                    />
                  </article>
                ))
              )}
              <div ref={feedEndRef} />
            </div>

            {live && (
              <form
                className="ripple-composer"
                onSubmit={(e) => void handlePost(e)}
                onClick={(e) => {
                  const target = e.target as HTMLElement;
                  if (target.closest('button, a, input, textarea, select, label')) return;
                  rippleInputRef.current?.focus();
                }}
              >
                <textarea
                  ref={rippleInputRef}
                  className="ripple-composer-input"
                  aria-label={t('ripplePostPlaceholder')}
                  rows={2}
                  value={draft}
                  placeholder={t('ripplePostPlaceholder')}
                  onChange={(e) => setDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
                      void handlePost();
                    }
                  }}
                />
                <button
                  type="submit"
                  className="btn go ripple-send-btn"
                  disabled={posting || !draft.trim()}
                >
                  {t('ripplePostSend')}
                </button>
              </form>
            )}
          </div>
        )}

        {tab === 'members' && (
          <div className="ripple-members-wrap">
            {addOpen && (
              <form className="ripple-add-form" onSubmit={(e) => void handleAddMember(e)}>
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
                    <option value="verifier">{t('rippleRoleVerifier')}</option>
                    <option value="reviewer">{t('rippleRoleReviewer')}</option>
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
                <div className="ripple-add-acts">
                  <button
                    type="button"
                    className="btn ripple-mini-btn"
                    onClick={() => setAddOpen(false)}
                  >
                    {t('cancel')}
                  </button>
                  <button
                    type="submit"
                    className="btn go ripple-mini-btn"
                    disabled={busyAction || !newAlias.trim() || !newBrief.trim()}
                  >
                    {t('rippleAddMember')}
                  </button>
                </div>
              </form>
            )}

            {members.length === 0 ? (
              <div className="ripple-empty">{t('rippleMembersEmpty')}</div>
            ) : (
              <>
                {memberGroups.active.length > 0 && (
                  <section className="ripple-member-sec">
                    <div className="ripple-sec-title">
                      {t('rippleMembersActive')} ({memberGroups.active.length})
                    </div>
                    <div className="ripple-member-card">
                      {memberGroups.active.map(renderMemberRow)}
                    </div>
                  </section>
                )}
                {memberGroups.waiting.length > 0 && (
                  <section className="ripple-member-sec">
                    <div className="ripple-sec-title">
                      {t('rippleMembersWaiting')} ({memberGroups.waiting.length})
                    </div>
                    <div className="ripple-member-card">
                      {memberGroups.waiting.map(renderMemberRow)}
                    </div>
                  </section>
                )}
                {memberGroups.retired.length > 0 && (
                  <section className="ripple-member-sec">
                    <div className="ripple-sec-title">
                      {t('rippleMembersRetired')} ({memberGroups.retired.length})
                    </div>
                    <div className="ripple-member-card">
                      {memberGroups.retired.map(renderMemberRow)}
                    </div>
                  </section>
                )}
              </>
            )}
          </div>
        )}

        {tab === 'graph' && (
          <div className="ripple-graph-wrap">
            {posts.length === 0 ? (
              <div className="ripple-empty">{t('rippleGraphEmpty')}</div>
            ) : (
              <>
                <div className="ripple-graph-controls">
                  <button
                    type="button"
                    className={`ripple-seg-btn${replayLive ? ' active' : ''}`}
                    onClick={() => {
                      setReplayLive(true);
                      setReplayStep(posts.length);
                    }}
                  >
                    {t('rippleGraphLive')}
                  </button>
                  <input
                    type="range"
                    className="ripple-graph-slider"
                    aria-label={t('rippleTabGraph')}
                    min={1}
                    max={Math.max(posts.length, 1)}
                    value={Math.max(1, graphData.sliceCount)}
                    onChange={(e) => {
                      setReplayLive(false);
                      setReplayStep(Number(e.target.value));
                    }}
                  />
                  <span className="ripple-graph-step">
                    {t('rippleGraphStep', { step: graphData.sliceCount, total: posts.length })}
                  </span>
                </div>

                <div className="ripple-graph-card">
                  <svg className="ripple-graph-svg" viewBox="0 0 600 320" role="img" aria-label={t('rippleTabGraph')}>
                    <defs>
                      <marker id="ripple-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                        <path d="M 0 1 L 10 5 L 0 9 z" className="ripple-graph-arrow-head" />
                      </marker>
                      <marker id="ripple-arrow-active" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                        <path d="M 0 1 L 10 5 L 0 9 z" className="ripple-graph-arrow-head active" />
                      </marker>
                    </defs>

                    {graphData.edges.map((ed) => {
                      const a = graphData.pos[ed.from];
                      const b = graphData.pos[ed.to];
                      if (!a || !b) return null;
                      const dx = b.x - a.x;
                      const dy = b.y - a.y;
                      const dist = Math.hypot(dx, dy) || 1;
                      const pad = 40;
                      const sx = a.x + (dx / dist) * pad;
                      const sy = a.y + (dy / dist) * pad;
                      const ex = b.x - (dx / dist) * pad;
                      const ey = b.y - (dy / dist) * pad;
                      const nx = -dy / dist;
                      const ny = dx / dist;
                      const curve = 24;
                      const cx = (sx + ex) / 2 + nx * curve;
                      const cy = (sy + ey) / 2 + ny * curve;
                      const lx = (sx + 2 * cx + ex) / 4;
                      const ly = (sy + 2 * cy + ey) / 4;
                      return (
                        <g key={`${ed.from}->${ed.to}`}>
                          <path
                            d={`M ${sx} ${sy} Q ${cx} ${cy} ${ex} ${ey}`}
                            className={`ripple-graph-edge${ed.latest ? ' active' : ''}`}
                            strokeWidth={Math.min(1.5 + ed.count * 0.5, 4)}
                            markerEnd={ed.latest ? 'url(#ripple-arrow-active)' : 'url(#ripple-arrow)'}
                          />
                          <circle cx={lx} cy={ly} r="10" className="ripple-graph-badge-bg" />
                          <text x={lx} y={ly + 4} textAnchor="middle" className="ripple-graph-badge-txt">
                            {ed.count}
                          </text>
                        </g>
                      );
                    })}

                    {graphData.nodes.map((node) => {
                      const p = graphData.pos[node];
                      if (!p) return null;
                      const isCoord = node === 'coordinator';
                      return (
                        <g key={node} transform={`translate(${p.x}, ${p.y})`}>
                          <rect
                            x="-56"
                            y="-16"
                            width="112"
                            height="32"
                            rx="16"
                            className={`ripple-graph-node${isCoord ? ' is-coord' : ''}`}
                          />
                          <text x="0" y="4" textAnchor="middle" className="ripple-graph-node-txt">
                            @{node.length > 12 ? `${node.slice(0, 11)}…` : node}
                          </text>
                        </g>
                      );
                    })}
                  </svg>
                </div>
              </>
            )}
          </div>
        )}
      </div>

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

      {retireForcePrompt && ripple && (
        <div
          className="dlg-wrap open"
          role="dialog"
          aria-modal="true"
          aria-labelledby="rippleRetireForceTitle"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget && !busyAction) setRetireForcePrompt(null);
          }}
        >
          <div className="dlg sm">
            <div className="dlg-h">
              <div>
                <h3 id="rippleRetireForceTitle">
                  {t('rippleRetireForceTitle', {
                    alias: retireForcePrompt.alias.startsWith('@')
                      ? retireForcePrompt.alias
                      : `@${retireForcePrompt.alias}`,
                  })}
                </h3>
              </div>
            </div>
            <div className="dlg-b">
              <p>{t('rippleRetireForceDesc')}</p>
              {retireForcePrompt.branch && (
                <div className="worktree-dlg-meta">
                  <span>{t('taskWorktreeBranch')}</span>
                  <span className="ripple-tag ripple-branch-tag">{retireForcePrompt.branch}</span>
                </div>
              )}
              {retireForcePrompt.files.length > 0 && (
                <ul className="worktree-dlg-files">
                  {retireForcePrompt.files.map((filePath) => (
                    <li key={filePath}>{filePath}</li>
                  ))}
                </ul>
              )}
            </div>
            <div className="dlg-f">
              <button
                type="button"
                className="btn"
                disabled={busyAction}
                onClick={() => setRetireForcePrompt(null)}
              >
                {t('cancel')}
              </button>
              <button
                type="button"
                className="btn bad"
                disabled={busyAction}
                onClick={() =>
                  void handleRetire(retireForcePrompt.alias, true, retireForcePrompt.branch)
                }
              >
                {t('rippleRetireAction')}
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
