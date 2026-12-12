import type { PriorityTier } from '../types';

export const PRIORITY_TIERS: readonly PriorityTier[] = [
  'primary',
  'standard',
  'on_demand',
  'client_only',
];

export function normalizePriorityTier(tier?: string | null): PriorityTier {
  const s = (tier || '').trim().toLowerCase();
  if (s === 'primary' || s === 'standard' || s === 'on_demand' || s === 'client_only') {
    return s;
  }
  return 'standard';
}

export function priorityTierLabelKey(tier?: string | null): string {
  switch (normalizePriorityTier(tier)) {
    case 'primary':
      return 'nodePriorityPrimary';
    case 'on_demand':
      return 'nodePriorityOnDemand';
    case 'client_only':
      return 'nodePriorityClientOnly';
    default:
      return 'nodePriorityStandard';
  }
}

export function priorityTierDescKey(tier?: string | null): string {
  switch (normalizePriorityTier(tier)) {
    case 'primary':
      return 'nodePriorityPrimaryDesc';
    case 'on_demand':
      return 'nodePriorityOnDemandDesc';
    case 'client_only':
      return 'nodePriorityClientOnlyDesc';
    default:
      return 'nodePriorityStandardDesc';
  }
}

export function resolveActiveTaskCount(node: {
  activeTaskCount?: number;
  activeTaskIds?: string[];
}): number {
  if (typeof node.activeTaskCount === 'number' && node.activeTaskCount > 0) {
    return node.activeTaskCount;
  }
  return node.activeTaskIds?.length || 0;
}
