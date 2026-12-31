import type { ResolvedLang } from '../types';
import { translate } from './i18n.ts';

export type RoutineTemplateId =
  | 'daily_branch_cleanup'
  | 'cross_bot_reconcile'
  | 'fleet_health_sentinel'
  | 'morning_briefing';

export interface RoutineTemplate {
  id: RoutineTemplateId;
  cron: string;
  nameKey: string;
  summaryKey: string;
  promptKey: string;
}

export interface RoutineTemplateDraft {
  templateId: RoutineTemplateId;
  name: string;
  mode: 'cron';
  cron: string;
  prompt: string;
}

export const ROUTINE_TEMPLATES: readonly RoutineTemplate[] = [
  {
    id: 'daily_branch_cleanup',
    cron: '0 21 * * *',
    nameKey: 'rtTplDailyBranchCleanupName',
    summaryKey: 'rtTplDailyBranchCleanupSummary',
    promptKey: 'rtTplDailyBranchCleanupPrompt',
  },
  {
    id: 'cross_bot_reconcile',
    cron: '30 12,20 * * *',
    nameKey: 'rtTplCrossBotReconcileName',
    summaryKey: 'rtTplCrossBotReconcileSummary',
    promptKey: 'rtTplCrossBotReconcilePrompt',
  },
  {
    id: 'fleet_health_sentinel',
    cron: '0 */2 * * *',
    nameKey: 'rtTplFleetHealthSentinelName',
    summaryKey: 'rtTplFleetHealthSentinelSummary',
    promptKey: 'rtTplFleetHealthSentinelPrompt',
  },
  {
    id: 'morning_briefing',
    cron: '30 8 * * 1-5',
    nameKey: 'rtTplMorningBriefingName',
    summaryKey: 'rtTplMorningBriefingSummary',
    promptKey: 'rtTplMorningBriefingPrompt',
  },
] as const;

export function resolveRoutineTemplateDraft(
  templateId: RoutineTemplateId,
  lang: ResolvedLang
): RoutineTemplateDraft | null {
  const tpl = ROUTINE_TEMPLATES.find((item) => item.id === templateId);
  if (!tpl) return null;
  return {
    templateId: tpl.id,
    name: translate(lang, tpl.nameKey),
    mode: 'cron',
    cron: tpl.cron,
    prompt: translate(lang, tpl.promptKey),
  };
}
