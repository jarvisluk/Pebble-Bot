import type {
  ProjectAutoFastForward,
  ProjectBranchSyncStatus,
  ProjectRelayMode,
  ProjectStatus,
  ProjectSummary,
  ProjectSyncResponse,
  ResolvedLang,
} from '../types';
import { APIError } from './api.ts';

const PROJECT_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;

export const KNOWN_PROJECT_ERROR_CODES: ReadonlySet<string> = new Set([
  'project_not_found',
  'project_exists',
  'mirror_not_found',
  'root_commit_mismatch',
  'repo_busy',
  'dirty_worktree',
  'not_fast_forward',
  'namespace_forbidden',
  'ref_forbidden',
  'write_forbidden',
  'upstream_push_forbidden',
  'node_offline',
  'invalid_project_id',
  'invalid_node_id',
  'invalid_url',
  'invalid_remote_url',
  'invalid_remote_name',
  'invalid_ref_namespace',
  'invalid_ref',
  'invalid_cred_env_var',
  'invalid_project_config',
  'not_git_repo',
  'payload_too_large',
  'invalid_git_request',
  'upstream_sync_failed',
  'checkout_failed',
  'git_command_failed',
]);

export function isValidProjectId(raw: string): boolean {
  const id = raw;
  if (!id || id !== id.trim()) return false;
  if (!PROJECT_ID_RE.test(id)) return false;
  const lower = id.toLowerCase();
  if (
    id.includes('..') ||
    id.endsWith('.') ||
    lower.endsWith('.git') ||
    lower.endsWith('.lock')
  ) {
    return false;
  }
  return true;
}

export function slugifyProjectId(rawName: string): string {
  let lower = rawName.trim().toLowerCase();
  if (lower.endsWith('.git')) {
    lower = lower.slice(0, -4);
  }
  let out = '';
  let prevDash = false;
  for (const ch of lower) {
    const isAlnum = (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9');
    if (isAlnum) {
      out += ch;
      prevDash = false;
    } else if (out.length > 0 && !prevDash) {
      out += '-';
      prevDash = true;
    }
  }
  let slug = out.replace(/^[-_.]+|[-_.]+$/g, '');
  if (slug.length > 64) {
    slug = slug.slice(0, 64).replace(/[-_.]+$/g, '');
  }
  if (!slug || !isValidProjectId(slug)) {
    return '';
  }
  return slug;
}

export function effectiveRelayMode(mode?: string): ProjectRelayMode {
  return (mode || '').trim().toLowerCase() === 'external' ? 'external' : 'hub_mirror';
}

export function effectiveAutoFastForward(mode?: string): ProjectAutoFastForward {
  switch ((mode || '').trim().toLowerCase()) {
    case 'off':
      return 'off';
    case 'non_current':
      return 'non_current';
    case 'clean_current':
      return 'clean_current';
    default:
      return 'clean_current';
  }
}

export function formatProjectError(
  err: unknown,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  const code =
    err instanceof APIError
      ? err.code
      : err && typeof err === 'object' && 'code' in err && typeof (err as { code?: unknown }).code === 'string'
        ? (err as { code: string }).code
        : '';
  if (code && KNOWN_PROJECT_ERROR_CODES.has(code)) {
    return t(`projectErr_${code}`);
  }
  if (err instanceof Error && err.message && err.message !== 'unauthorized') {
    return err.message;
  }
  if (typeof err === 'string' && err.trim()) {
    return err.trim();
  }
  return t('projectErrGeneric');
}

export type ProjectStatusTone = 'ok' | 'warn' | 'bad' | 'neutral';

export function projectStatusTone(status: ProjectBranchSyncStatus | string): ProjectStatusTone {
  switch (status) {
    case 'synced':
      return 'ok';
    case 'ahead':
    case 'behind':
    case 'busy':
    case 'deferred':
      return 'warn';
    case 'diverged':
    case 'error':
      return 'bad';
    case 'offline':
    default:
      return 'neutral';
  }
}

export function deriveProjectOverallStatus(summary: ProjectSummary): ProjectBranchSyncStatus {
  const mounts = summary.mounts || [];
  if (mounts.some((m) => Boolean(m.lastError && m.lastError.trim()))) {
    return 'error';
  }
  const comparisons = summary.mirror?.comparisons || [];
  if (comparisons.some((c) => c.diverged || c.nodes.some((n) => n.status === 'diverged'))) {
    return 'diverged';
  }
  if (comparisons.some((c) => c.nodes.some((n) => n.status === 'ahead'))) {
    return 'ahead';
  }
  if (comparisons.some((c) => c.nodes.some((n) => n.status === 'behind'))) {
    return 'behind';
  }
  if (mounts.length > 0 && mounts.every((m) => !m.online)) {
    return 'offline';
  }
  return 'synced';
}

export function countProjectBranches(mirror?: ProjectStatus | null): number {
  if (!mirror) return 0;
  const names = new Set<string>();
  for (const c of mirror.comparisons || []) {
    if (c.branch) names.add(c.branch);
  }
  for (const b of mirror.upstream?.branches || []) {
    if (b.name) names.add(b.name);
  }
  for (const n of mirror.nodes || []) {
    for (const b of n.branches || []) {
      if (b.name) names.add(b.name);
    }
  }
  return names.size;
}

export function countProjectTags(mirror?: ProjectStatus | null): number {
  if (!mirror) return 0;
  const names = new Set<string>();
  for (const tag of mirror.upstream?.tags || []) {
    if (tag.name) names.add(tag.name);
  }
  for (const n of mirror.nodes || []) {
    for (const tag of n.tags || []) {
      if (tag.name) names.add(tag.name);
    }
  }
  return names.size;
}

export function hasProjectWipRefs(summary: ProjectSummary): boolean {
  if (summary.config.sync?.shadowWip) return true;
  return (summary.mirror?.nodes || []).some((n) => (n.wipRefs?.length || 0) > 0);
}

export function hasProjectDirtyMount(summary: ProjectSummary): boolean {
  return (summary.mounts || []).some((m) => Boolean(m.dirty));
}

export function latestProjectSyncTime(summary: ProjectSummary): string {
  const candidates: string[] = [];
  for (const m of summary.mounts || []) {
    if (m.lastSyncAt) candidates.push(m.lastSyncAt);
  }
  if (summary.mirror?.updatedAt) candidates.push(summary.mirror.updatedAt);
  if (summary.mirror?.upstream?.updatedAt) candidates.push(summary.mirror.upstream.updatedAt);

  let bestIso = '';
  let bestMs = -Infinity;
  for (const iso of candidates) {
    const ms = Date.parse(iso);
    if (!Number.isNaN(ms) && ms > bestMs) {
      bestMs = ms;
      bestIso = iso;
    }
  }
  return bestIso;
}

export function formatProjectTime(iso: string | undefined, lang: ResolvedLang): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  try {
    return d.toLocaleString(lang === 'zh-CN' ? 'zh-CN' : 'en-US', {
      month: 'numeric',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
    });
  } catch {
    return iso;
  }
}

export interface ProjectRefOption {
  fullRef: string;
  label: string;
  group: 'upstream' | 'node' | 'wip';
  nodeId?: string;
  branch: string;
  sha: string;
  shortSha: string;
}

export function collectProjectRefs(mirror?: ProjectStatus | null): ProjectRefOption[] {
  if (!mirror) return [];
  const seen = new Set<string>();
  const out: ProjectRefOption[] = [];

  for (const b of mirror.upstream?.branches || []) {
    if (!b.fullRef || seen.has(b.fullRef)) continue;
    seen.add(b.fullRef);
    out.push({
      fullRef: b.fullRef,
      label: `upstream/${b.name}`,
      group: 'upstream',
      branch: b.name,
      sha: b.sha,
      shortSha: b.shortSha || b.sha.slice(0, 7),
    });
  }

  for (const n of mirror.nodes || []) {
    for (const b of n.branches || []) {
      if (!b.fullRef || seen.has(b.fullRef)) continue;
      seen.add(b.fullRef);
      out.push({
        fullRef: b.fullRef,
        label: `${n.nodeId}/${b.name}`,
        group: 'node',
        nodeId: n.nodeId,
        branch: b.name,
        sha: b.sha,
        shortSha: b.shortSha || b.sha.slice(0, 7),
      });
    }
    for (const w of n.wipRefs || []) {
      if (!w.fullRef || seen.has(w.fullRef)) continue;
      seen.add(w.fullRef);
      out.push({
        fullRef: w.fullRef,
        label: `${n.nodeId}/wip/${w.name}`,
        group: 'wip',
        nodeId: n.nodeId,
        branch: w.name,
        sha: w.sha,
        shortSha: w.shortSha || w.sha.slice(0, 7),
      });
    }
  }

  return out;
}

export function formatDeltaLabel(
  ahead: number,
  behind: number,
  t: (k: string, vars?: Record<string, string | number>) => string
): string {
  if (ahead > 0 && behind > 0) {
    return t('projectAheadBehind', { ahead, behind });
  }
  if (ahead > 0) {
    return t('projectAheadOnly', { ahead });
  }
  if (behind > 0) {
    return t('projectBehindOnly', { behind });
  }
  return '0';
}

export interface ProjectSyncOutcomeSummary {
  failedCount: number;
  deferredBusyOp: string;
  totalNodes: number;
}

export function summarizeProjectSyncResponse(res: ProjectSyncResponse): ProjectSyncOutcomeSummary {
  const nodes = res.nodes || [];
  let failedCount = 0;
  let deferredBusyOp = '';
  for (const n of nodes) {
    if (!n.ok || (n.error && n.error.trim())) {
      failedCount += 1;
    }
    if (!deferredBusyOp) {
      if (n.push?.deferred) {
        deferredBusyOp = n.push.busyOp || 'git';
      } else if (n.fetch?.deferred) {
        deferredBusyOp = n.fetch.busyOp || 'git';
      }
    }
  }
  return {
    failedCount,
    deferredBusyOp,
    totalNodes: nodes.length,
  };
}
