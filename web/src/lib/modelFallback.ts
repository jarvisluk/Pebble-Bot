import type { HarnessInfo, ModelFallbackInfo } from '../types';
import { formatThinkingLevelLabel, splitCompactModelDisplay } from './composerModel.ts';

export type ModelFallbackTranslator = (key: string, vars?: Record<string, string | number>) => string;

export interface FormatModelFallbackOptions {
  t: ModelFallbackTranslator;
  harnesses?: readonly Pick<HarnessInfo, 'id' | 'label'>[] | null;
  models?: Readonly<Record<string, readonly string[]>> | null;
  modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>> | null;
  includeRoutineName?: boolean;
}

function trimStr(raw?: string | null): string {
  return typeof raw === 'string' ? raw.trim() : '';
}

function hasModelFallbackContent(info?: ModelFallbackInfo | null): info is ModelFallbackInfo {
  if (!info) return false;
  return Boolean(
    trimStr(info.fromModel) ||
      trimStr(info.fromDisplayName) ||
      trimStr(info.toModel) ||
      trimStr(info.toDisplayName) ||
      trimStr(info.fromHarness) ||
      trimStr(info.toHarness) ||
      trimStr(info.tier),
  );
}

function resolveHarnessLabel(
  harnessId: string,
  harnesses?: readonly Pick<HarnessInfo, 'id' | 'label'>[] | null,
): string {
  const id = trimStr(harnessId);
  if (!id) return '';
  if (harnesses) {
    const low = id.toLowerCase();
    for (let i = 0; i < harnesses.length; i += 1) {
      if (harnesses[i].id.toLowerCase() === low && trimStr(harnesses[i].label)) {
        return trimStr(harnesses[i].label);
      }
    }
  }
  return id;
}

function resolveSideLabel(
  explicitDisplay: string | undefined,
  rawModel: string | undefined,
  rawHarness: string | undefined,
  models?: Readonly<Record<string, readonly string[]>> | null,
  modelNames?: Readonly<Record<string, Readonly<Record<string, string>>>> | null,
): { label: string; thinkingLevel: string | null } {
  const direct = trimStr(explicitDisplay);
  const model = trimStr(rawModel);
  const harness = trimStr(rawHarness);
  const catalog = harness && models ? models[harness] : undefined;
  const names = harness && modelNames ? modelNames[harness] : undefined;
  if (direct) {
    const split = model ? splitCompactModelDisplay(model, catalog, '', names) : null;
    return { label: direct, thinkingLevel: split?.thinkingLevel ?? null };
  }
  if (!model) {
    return { label: '', thinkingLevel: null };
  }
  const split = splitCompactModelDisplay(model, catalog, model, names);
  return { label: split.label || model, thinkingLevel: split.thinkingLevel };
}

export function formatModelFallbackNotice(
  info: ModelFallbackInfo | null | undefined,
  opts: FormatModelFallbackOptions,
): string {
  if (!hasModelFallbackContent(info)) return '';
  const fromSide = resolveSideLabel(
    info.fromDisplayName,
    info.fromModel,
    info.fromHarness,
    opts.models,
    opts.modelNames,
  );
  const toSide = resolveSideLabel(
    info.toDisplayName,
    info.toModel,
    info.toHarness,
    opts.models,
    opts.modelNames,
  );

  let fromLabel = fromSide.label;
  let toLabel = toSide.label;

  if (fromLabel && toLabel && fromLabel.toLowerCase() === toLabel.toLowerCase()) {
    if (fromSide.thinkingLevel !== toSide.thinkingLevel) {
      if (fromSide.thinkingLevel) {
        fromLabel = `${fromLabel} (${formatThinkingLevelLabel(fromSide.thinkingLevel, opts.t)})`;
      }
      if (toSide.thinkingLevel) {
        toLabel = `${toLabel} (${formatThinkingLevelLabel(toSide.thinkingLevel, opts.t)})`;
      }
    }
    if (fromLabel.toLowerCase() === toLabel.toLowerCase()) {
      const fromH = resolveHarnessLabel(info.fromHarness || '', opts.harnesses);
      const toH = resolveHarnessLabel(info.toHarness || '', opts.harnesses);
      if (fromH && toH && fromH.toLowerCase() !== toH.toLowerCase()) {
        fromLabel = `${fromLabel} (${fromH})`;
        toLabel = `${toLabel} (${toH})`;
      }
    }
  }

  let body: string;
  if (fromLabel && toLabel) {
    body = opts.t('msgModelFallback', { from: fromLabel, to: toLabel });
  } else if (toLabel) {
    body = opts.t('msgModelFallbackTo', { to: toLabel });
  } else {
    body = opts.t('msgModelFallbackDefault');
  }

  const routineName = opts.includeRoutineName ? trimStr(info.routineName) : '';
  return routineName ? `${routineName} · ${body}` : body;
}
