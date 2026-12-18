import type { ProjectAutoFastForward, ProjectBranchSyncStatus, ProjectRelayMode, ProjectStatus, ProjectSummary, ProjectSyncResponse, ResolvedLang } from '../types'; import { APIError } from './api.ts'; import { formatMonthDayTime, parseIsoMs } from './theme.ts'; const PROJECT_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/; export const KNOWN_PROJECT_ERROR_CODES: ReadonlySet<string> = new Set(['project_not_found', 'project_exists', 'mirror_not_found', 'root_commit_mismatch', 'repo_busy', 'dirty_worktree', 'not_fast_forward', 'namespace_forbidden', 'ref_forbidden', 'write_forbidden', 'upstream_push_forbidden', 'node_offline', 'invalid_project_id', 'invalid_node_id', 'invalid_url', 'invalid_remote_url', 'invalid_remote_name', 'invalid_ref_namespace', 'invalid_ref', 'invalid_cred_env_var', 'invalid_project_config', 'not_git_repo', 'payload_too_large', 'invalid_git_request', 'upstream_sync_failed', 'checkout_failed', 'git_command_failed']);
function endsWithAsciiIgnoreCase(s: string, suffix: string): boolean {
  const sLen = s.length;
  const sufLen = suffix.length;
  if (sLen < sufLen) return false;
  const offset = sLen - sufLen;
  for (let i = 0; i < sufLen; i += 1) {
    let c = s.charCodeAt(offset + i);
    if (c >= 65 && c <= 90) c += 32;
    if (c !== suffix.charCodeAt(i)) return false;
  }
  return true;
}

export function isValidProjectId(raw: string): boolean {
  const len = raw.length;
  if (len === 0 || len > 64) return false;
  if (raw.charCodeAt(0) <= 32 || raw.charCodeAt(len - 1) <= 32) return false;
  if (!PROJECT_ID_RE.test(raw)) return false;
  if (
    raw.charCodeAt(len - 1) === 46 ||
    raw.indexOf('..') >= 0 ||
    endsWithAsciiIgnoreCase(raw, '.git') ||
    endsWithAsciiIgnoreCase(raw, '.lock')
  ) {
    return false;
  }
  return true;
}

export function slugifyProjectId(rawName: string): string {
  const trimmed = rawName.trim();
  if (!trimmed) return '';
  const end = endsWithAsciiIgnoreCase(trimmed, '.git') ? trimmed.length - 4 : trimmed.length;
  let out = '';
  let prevDash = false;
  for (let i = 0; i < end; i += 1) {
    let c = trimmed.charCodeAt(i);
    if (c >= 65 && c <= 90) c += 32;
    if ((c >= 97 && c <= 122) || (c >= 48 && c <= 57)) {
      out += String.fromCharCode(c);
      prevDash = false;
      if (out.length === 64) break;
    } else if (out.length > 0 && !prevDash) {
      out += '-';
      prevDash = true;
      if (out.length === 64) break;
    }
  }
  if (out.length > 0 && out.charCodeAt(out.length - 1) === 45) {
    out = out.slice(0, -1);
  }
  return out;
} export function effectiveRelayMode(mode?: string): ProjectRelayMode { return (mode || '').trim().toLowerCase() === 'external' ? 'external' : 'hub_mirror'; } export function effectiveAutoFastForward(mode?: string): ProjectAutoFastForward { switch ((mode || '').trim().toLowerCase()) { case 'off': return 'off'; case 'non_current': return 'non_current'; case 'clean_current': return 'clean_current'; default: return 'clean_current'; } } export function formatProjectError(err: unknown, t: (k: string, vars?: Record<string, string | number>) => string): string { const code = err instanceof APIError ? err.code : err && typeof err === 'object' && 'code' in err && typeof (err as { code?: unknown; }).code === 'string' ? (err as { code: string; }).code : ''; if (code && KNOWN_PROJECT_ERROR_CODES.has(code)) { return t(`projectErr_${code}`); } if (err instanceof Error && err.message && err.message !== 'unauthorized') { return err.message; } if (typeof err === 'string' && err.trim()) { return err.trim(); } return t('projectErrGeneric'); }
export type ProjectStatusTone = 'ok' | 'warn' | 'bad' | 'neutral'; export function projectStatusTone(status: ProjectBranchSyncStatus | string): ProjectStatusTone { switch (status) { case 'synced': return 'ok'; case 'ahead': case 'behind': case 'busy': case 'deferred': return 'warn'; case 'diverged': case 'error': return 'bad'; case 'offline': default: return 'neutral'; } }
export function deriveProjectOverallStatus(summary: ProjectSummary): ProjectBranchSyncStatus {
  const mounts = summary.mounts;
  let allOffline = Boolean(mounts && mounts.length > 0);
  if (mounts) {
    for (let i = 0; i < mounts.length; i += 1) {
      const m = mounts[i];
      if (m.lastError && m.lastError.trim()) return 'error';
      if (m.online) allOffline = false;
    }
  }
  const comparisons = summary.mirror?.comparisons;
  let hasAhead = false;
  let hasBehind = false;
  if (comparisons) {
    for (let i = 0; i < comparisons.length; i += 1) {
      const c = comparisons[i];
      if (c.diverged) return 'diverged';
      const nodes = c.nodes;
      for (let j = 0; j < nodes.length; j += 1) {
        const st = nodes[j].status;
        if (st === 'diverged') return 'diverged';
        if (st === 'ahead') hasAhead = true;
        else if (st === 'behind') hasBehind = true;
      }
    }
  }
  if (hasAhead) return 'ahead';
  if (hasBehind) return 'behind';
  if (allOffline) return 'offline';
  return 'synced';
}
interface MirrorMetricsCache {
  comparisonsRef: ProjectStatus['comparisons'];
  comparisonsLen: number;
  upstreamRef: ProjectStatus['upstream'];
  nodesRef: ProjectStatus['nodes'];
  nodesLen: number;
  branchCount?: number;
  tagCount?: number;
  refs?: ProjectRefOption[];
}

const mirrorMetricsCache = new WeakMap<ProjectStatus, MirrorMetricsCache>();
const EMPTY_PROJECT_REFS: ProjectRefOption[] = [];

function getMirrorMetricsCache(mirror: ProjectStatus): MirrorMetricsCache {
  const comparisons = mirror.comparisons;
  const comparisonsLen = comparisons ? comparisons.length : 0;
  const upstream = mirror.upstream;
  const nodes = mirror.nodes;
  const nodesLen = nodes ? nodes.length : 0;
  const cached = mirrorMetricsCache.get(mirror);
  if (
    cached &&
    cached.comparisonsRef === comparisons &&
    cached.comparisonsLen === comparisonsLen &&
    cached.upstreamRef === upstream &&
    cached.nodesRef === nodes &&
    cached.nodesLen === nodesLen
  ) {
    return cached;
  }
  const fresh: MirrorMetricsCache = {
    comparisonsRef: comparisons,
    comparisonsLen,
    upstreamRef: upstream,
    nodesRef: nodes,
    nodesLen,
  };
  mirrorMetricsCache.set(mirror, fresh);
  return fresh;
}

export function countProjectBranches(mirror?: ProjectStatus | null): number {
  if (!mirror) return 0;
  const cache = getMirrorMetricsCache(mirror);
  if (cache.branchCount !== undefined) return cache.branchCount;
  const names = new Set<string>();
  const comparisons = mirror.comparisons;
  if (comparisons) {
    for (let i = 0; i < comparisons.length; i += 1) {
      const branch = comparisons[i].branch;
      if (branch) names.add(branch);
    }
  }
  const upBranches = mirror.upstream?.branches;
  if (upBranches) {
    for (let i = 0; i < upBranches.length; i += 1) {
      const name = upBranches[i].name;
      if (name) names.add(name);
    }
  }
  const nodes = mirror.nodes;
  if (nodes) {
    for (let i = 0; i < nodes.length; i += 1) {
      const branches = nodes[i].branches;
      if (!branches) continue;
      for (let j = 0; j < branches.length; j += 1) {
        const name = branches[j].name;
        if (name) names.add(name);
      }
    }
  }
  cache.branchCount = names.size;
  return cache.branchCount;
}

export function countProjectTags(mirror?: ProjectStatus | null): number {
  if (!mirror) return 0;
  const cache = getMirrorMetricsCache(mirror);
  if (cache.tagCount !== undefined) return cache.tagCount;
  const names = new Set<string>();
  const upTags = mirror.upstream?.tags;
  if (upTags) {
    for (let i = 0; i < upTags.length; i += 1) {
      const name = upTags[i].name;
      if (name) names.add(name);
    }
  }
  const nodes = mirror.nodes;
  if (nodes) {
    for (let i = 0; i < nodes.length; i += 1) {
      const tags = nodes[i].tags;
      if (!tags) continue;
      for (let j = 0; j < tags.length; j += 1) {
        const name = tags[j].name;
        if (name) names.add(name);
      }
    }
  }
  cache.tagCount = names.size;
  return cache.tagCount;
}

export function hasProjectWipRefs(summary: ProjectSummary): boolean { if (summary.config.sync?.shadowWip) return true; return (summary.mirror?.nodes || []).some((n) => (n.wipRefs?.length || 0) > 0); }
export function hasProjectDirtyMount(summary: ProjectSummary): boolean { return (summary.mounts || []).some((m) => Boolean(m.dirty)); }
export function latestProjectSyncTime(summary: ProjectSummary): string {
  let bestIso = '';
  let bestMs = -Infinity;
  const consider = (iso?: string) => {
    if (!iso) return;
    const ms = parseIsoMs(iso);
    if (!Number.isNaN(ms) && ms > bestMs) {
      bestMs = ms;
      bestIso = iso;
    }
  };
  const mounts = summary.mounts;
  if (mounts) {
    for (let i = 0; i < mounts.length; i += 1) consider(mounts[i].lastSyncAt);
  }
  consider(summary.mirror?.updatedAt);
  consider(summary.mirror?.upstream?.updatedAt);
  return bestIso;
}
export function formatProjectTime(iso: string | undefined, lang: ResolvedLang): string { return formatMonthDayTime(iso, lang); } export interface ProjectRefOption { fullRef: string; label: string; group: 'upstream' | 'node' | 'wip'; nodeId?: string; branch: string; sha: string; shortSha: string; }
export function collectProjectRefs(mirror?: ProjectStatus | null): ProjectRefOption[] {
  if (!mirror) return EMPTY_PROJECT_REFS;
  const cache = getMirrorMetricsCache(mirror);
  if (cache.refs !== undefined) return cache.refs;
  const seen = new Set<string>();
  const out: ProjectRefOption[] = [];
  const upBranches = mirror.upstream?.branches;
  if (upBranches) {
    for (let i = 0; i < upBranches.length; i += 1) {
      const b = upBranches[i];
      if (!b.fullRef || seen.has(b.fullRef)) continue;
      seen.add(b.fullRef);
      out.push({ fullRef: b.fullRef, label: `upstream/${b.name}`, group: 'upstream', branch: b.name, sha: b.sha, shortSha: b.shortSha || b.sha.slice(0, 7) });
    }
  }
  const nodes = mirror.nodes;
  if (nodes) {
    for (let i = 0; i < nodes.length; i += 1) {
      const n = nodes[i];
      const branches = n.branches;
      if (branches) {
        for (let j = 0; j < branches.length; j += 1) {
          const b = branches[j];
          if (!b.fullRef || seen.has(b.fullRef)) continue;
          seen.add(b.fullRef);
          out.push({ fullRef: b.fullRef, label: `${n.nodeId}/${b.name}`, group: 'node', nodeId: n.nodeId, branch: b.name, sha: b.sha, shortSha: b.shortSha || b.sha.slice(0, 7) });
        }
      }
      const wips = n.wipRefs;
      if (wips) {
        for (let j = 0; j < wips.length; j += 1) {
          const w = wips[j];
          if (!w.fullRef || seen.has(w.fullRef)) continue;
          seen.add(w.fullRef);
          out.push({ fullRef: w.fullRef, label: `${n.nodeId}/wip/${w.name}`, group: 'wip', nodeId: n.nodeId, branch: w.name, sha: w.sha, shortSha: w.shortSha || w.sha.slice(0, 7) });
        }
      }
    }
  }
  cache.refs = out.length > 0 ? out : EMPTY_PROJECT_REFS;
  return cache.refs;
}
export function formatDeltaLabel(ahead: number, behind: number, t: (k: string, vars?: Record<string, string | number>) => string): string { if (ahead > 0 && behind > 0) { return t('projectAheadBehind', { ahead, behind }); } if (ahead > 0) { return t('projectAheadOnly', { ahead }); } if (behind > 0) { return t('projectBehindOnly', { behind }); } return '0'; } export interface ProjectSyncOutcomeSummary { failedCount: number; deferredBusyOp: string; totalNodes: number; } export function summarizeProjectSyncResponse(res: ProjectSyncResponse): ProjectSyncOutcomeSummary { const nodes = res.nodes || []; let failedCount = 0; let deferredBusyOp = ''; for (const n of nodes) { if (!n.ok || (n.error && n.error.trim())) { failedCount += 1; } if (!deferredBusyOp) { if (n.push?.deferred) { deferredBusyOp = n.push.busyOp || 'git'; } else if (n.fetch?.deferred) { deferredBusyOp = n.fetch.busyOp || 'git'; } } } return { failedCount, deferredBusyOp, totalNodes: nodes.length }; }
