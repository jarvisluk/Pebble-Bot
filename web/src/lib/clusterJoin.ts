import type {
  BotMergeItem,
  ClusterJoinPreviewResponse,
  JoinMergePlan,
  JoinResolutionChoice,
  ProjectMergeItem,
} from '../types';

export function isBotCollision(item: BotMergeItem): boolean {
  return item.classification === 'collision';
}

export function isProjectCollision(item: ProjectMergeItem): boolean {
  return (
    item.classification === 'id_collision_different_repo' ||
    item.classification === 'same_repo_different_id'
  );
}

export function projectResolutionKey(item: ProjectMergeItem): string {
  if (item.classification === 'same_repo_different_id') {
    return item.remoteProjectId || item.localProjectId || item.projectId;
  }
  return item.projectId || item.remoteProjectId || item.localProjectId || '';
}

export function strategyRequiresNewId(strategy?: string): boolean {
  return strategy === 'rename_local' || strategy === 'rename_remote';
}

export function botStrategyOptions(item: BotMergeItem): string[] {
  if (item.strategyOptions && item.strategyOptions.length > 0) {
    return [...item.strategyOptions];
  }
  return ['merge', 'keep_remote', 'rename_local', 'keep_local'];
}

export function projectStrategyOptions(item: ProjectMergeItem): string[] {
  if (item.strategyOptions && item.strategyOptions.length > 0) {
    return [...item.strategyOptions];
  }
  if (item.classification === 'same_repo_different_id') {
    return ['unify_remote_id', 'unify_local_id', 'skip'];
  }
  return ['keep_local', 'rename_local', 'rename_remote', 'skip'];
}

export function initJoinResolutions(plan: JoinMergePlan): {
  botResolutions: Record<string, JoinResolutionChoice>;
  projectResolutions: Record<string, JoinResolutionChoice>;
} {
  const botResolutions: Record<string, JoinResolutionChoice> = {};
  for (const item of plan.bots || []) {
    if (!isBotCollision(item)) continue;
    const opts = botStrategyOptions(item);
    botResolutions[item.botId] = {
      strategy: item.defaultStrategy || opts[0] || 'merge',
      newId: item.suggestedRenameId || '',
    };
  }

  const projectResolutions: Record<string, JoinResolutionChoice> = {};
  for (const item of plan.projects || []) {
    if (!isProjectCollision(item)) continue;
    const key = projectResolutionKey(item);
    if (!key) continue;
    const opts = projectStrategyOptions(item);
    projectResolutions[key] = {
      strategy: item.defaultStrategy || opts[0] || 'keep_local',
      newId: item.suggestedRenameId || '',
    };
  }

  return { botResolutions, projectResolutions };
}

export function buildJoinResolutionsPayload(
  plan: JoinMergePlan,
  botResolutions: Record<string, JoinResolutionChoice>,
  projectResolutions: Record<string, JoinResolutionChoice>
): {
  botResolutions?: Record<string, JoinResolutionChoice>;
  projectResolutions?: Record<string, JoinResolutionChoice>;
} {
  const botsOut: Record<string, JoinResolutionChoice> = {};
  for (const item of plan.bots || []) {
    if (!isBotCollision(item)) continue;
    const cur = botResolutions[item.botId];
    const strategy = (cur?.strategy || item.defaultStrategy || botStrategyOptions(item)[0] || 'merge').trim();
    const choice: JoinResolutionChoice = { strategy };
    if (strategyRequiresNewId(strategy)) {
      const nextId = (cur?.newId ?? '').trim();
      if (nextId) choice.newId = nextId;
    }
    botsOut[item.botId] = choice;
  }

  const projectsOut: Record<string, JoinResolutionChoice> = {};
  for (const item of plan.projects || []) {
    if (!isProjectCollision(item)) continue;
    const key = projectResolutionKey(item);
    if (!key) continue;
    const cur = projectResolutions[key];
    const strategy = (cur?.strategy || item.defaultStrategy || projectStrategyOptions(item)[0] || 'keep_local').trim();
    const choice: JoinResolutionChoice = { strategy };
    if (strategyRequiresNewId(strategy)) {
      const nextId = (cur?.newId ?? '').trim();
      if (nextId) choice.newId = nextId;
    }
    projectsOut[key] = choice;
  }

  return {
    botResolutions: Object.keys(botsOut).length > 0 ? botsOut : undefined,
    projectResolutions: Object.keys(projectsOut).length > 0 ? projectsOut : undefined,
  };
}

export function summarizeJoinPlan(plan: JoinMergePlan): {
  newCount: number;
  localCount: number;
  identicalCount: number;
  conflictsCount: number;
} {
  const s = plan.summary;
  const newCount =
    (s?.botsAddFromRemote || 0) +
    (s?.projectsAddFromRemote || 0) +
    (s?.projectsUpdateFromRemote || 0);
  const localCount = (s?.botsKeepLocalOnly || 0) + (s?.projectsKeepLocalOnly || 0);
  const identicalCount = (s?.botsIdentical || 0) + (s?.projectsIdentical || 0);
  const conflictsCount =
    (s?.botsCollision || 0) +
    (s?.projectsIdCollisionDifferentRepo || 0) +
    (s?.projectsSameRepoDifferentId || 0);
  return { newCount, localCount, identicalCount, conflictsCount };
}

export function resolveRemoteHostLabel(
  preview: ClusterJoinPreviewResponse,
  fallbackLabel?: string,
  fallbackUrl?: string
): string {
  const label = (fallbackLabel || '').trim();
  if (label) return label;
  const targetId = (preview.remoteHostId || preview.plan?.remoteHostId || '').trim();
  if (targetId && preview.remoteManifest?.hosts) {
    const match = preview.remoteManifest.hosts.find((h) => h.hostId === targetId);
    if (match?.name?.trim()) return match.name.trim();
  }
  if (targetId) return targetId;
  return (fallbackUrl || '').trim();
}
