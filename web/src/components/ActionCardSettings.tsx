import React, { useEffect, useId, useMemo, useState } from 'react';
import type { ChatCard, ChatCardSetting, DesktopTarget, HarnessInfo, ProjectSummary, ResolvedLang, SettingsData } from '../types';
import { fetchDesktopTargets } from '../lib/apiExtra';
import { fetchProjects } from '../lib/apiProjects';
import { clampBotPermissionModeSelection, clampPermissionMode, harnessSupportsNativeSandbox, resolveHarnessPermissionModes } from '../lib/composerModel';
import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses } from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { ModelPickerField } from './ModelPickerField';

const NODE_PERMISSION_OPTIONS = [
  { id: 'agent', labelKey: 'permAgent' },
  { id: 'exec', labelKey: 'permExec' },
  { id: 'files', labelKey: 'permFiles' },
  { id: 'desktop', labelKey: 'permDesktop' },
] as const;

export function settingSlotKey(item: ChatCardSetting): string {
  const target = (item.target || '').trim();
  const key = (item.key || '').trim();
  return target ? `${target}::${key}` : key;
}

export function resolveCardScopeLabel(card: Pick<ChatCard, 'scope' | 'targetHostId' | 'targetHostName' | 'settings'>, lang: ResolvedLang): string {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const scope = (card.scope || '').trim().toLowerCase();
  const hostName = (card.targetHostName || card.targetHostId || '').trim();
  if (scope === 'host' && hostName) return t('cardScopeHost', { name: hostName });
  if (scope === 'global') return t('cardScopeGlobal');
  if (scope === 'bot') {
    const botTarget = (card.settings || []).map((s) => (s.targetName || s.target || '').trim()).find(Boolean) || '';
    return botTarget ? t('cardScopeBot', { name: botTarget }) : '';
  }
  if (scope === 'mixed') return t('cardScopeMixed');
  if (hostName) return t('cardScopeHost', { name: hostName });
  return '';
}

export function buildInitialSettingValues(items: readonly ChatCardSetting[]): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const item of items) {
    const slot = settingSlotKey(item);
    if (Array.isArray(item.value)) {
      out[slot] = [...item.value];
    } else if (item.value !== undefined) {
      out[slot] = item.value;
    } else if (item.control === 'bool') {
      out[slot] = false;
    } else if (item.control === 'harnesses' || item.control === 'projects' || item.control === 'permissions') {
      out[slot] = [];
    } else {
      out[slot] = '';
    }
  }
  return out;
}

function formatCardSettingValue(
  item: ChatCardSetting,
  raw: unknown,
  lang: ResolvedLang,
  allHarnesses: HarnessInfo[],
  emptyFallbackKey = 'cardSettingFollowDefault',
): string {
  const t = (k: string) => translate(lang, k);
  const harnessLabel = (id: string) => {
    const k = id.trim();
    if (!k) return '';
    return allHarnesses.find((h) => h.id === k)?.label || k;
  };
  const ctrl = item.control || 'text';
  if (ctrl === 'bool') return Boolean(raw) ? t('cardBoolOn') : t('cardBoolOff');
  if (ctrl === 'enum') {
    const s = String(raw ?? '').trim();
    const ch = (item.choices || []).find((c) => c.value === s);
    if (ch) {
      if (ch.labelKey) {
        const loc = t(ch.labelKey);
        if (loc && loc !== ch.labelKey) return loc;
      }
      if (ch.label) return ch.label;
    }
    return s || t(emptyFallbackKey);
  }
  if (ctrl === 'harness') {
    const s = String(raw ?? '').trim();
    if (!s) return item.key === 'desktop.harness' ? t('deskWorkerFollowBot') : t(emptyFallbackKey);
    return harnessLabel(s);
  }
  if (ctrl === 'int') {
    const s = String(raw ?? '').trim();
    if (!s) return t(emptyFallbackKey);
    return item.unit ? `${s}${item.unit}` : s;
  }
  if (Array.isArray(raw)) {
    const list = raw.map((x) => String(x).trim()).filter(Boolean);
    if (list.length === 0) return t('botProjectTargetNone');
    if (ctrl === 'permissions') {
      return list.map((id) => {
        const opt = NODE_PERMISSION_OPTIONS.find((o) => o.id === id);
        return opt ? t(opt.labelKey) : id;
      }).join(', ');
    }
    return list.join(', ');
  }
  const s = String(raw ?? '').trim();
  if (!s) return t(emptyFallbackKey);
  const first = s.split('\n')[0].trim();
  return first.length > 40 ? `${first.slice(0, 40)}…` : first;
}

export function formatAppliedSettingsSummary(
  items: readonly ChatCardSetting[], lang: ResolvedLang, settings?: SettingsData | null, harnesses?: HarnessInfo[], scopeLabel?: string,
): string {
  if (items.length === 0) return '';
  const t = (k: string) => translate(lang, k);
  const allHarnesses = settings?.harnesses && settings.harnesses.length > 0 ? settings.harnesses : harnesses || [];
  const harnessLabel = (id: string) => {
    const k = id.trim();
    if (!k) return '';
    return allHarnesses.find((h) => h.id === k)?.label || k;
  };
  const labelFor = (item: ChatCardSetting) => {
    const explicit = item.label?.trim();
    if (explicit) return explicit;
    if (item.labelKey) {
      const resolved = t(item.labelKey);
      if (resolved && resolved !== item.labelKey) return resolved;
    }
    return item.key;
  };
  const valueFor = (item: ChatCardSetting): string =>
    formatCardSettingValue(item, item.applied !== undefined ? item.applied : item.value, lang, allHarnesses);
  const prefix = scopeLabel?.trim() ? `[${scopeLabel.trim()}] ` : '';
  if (items.length === 2) {
    const [a, b] = items;
    if (
      (a.key === 'desktop.harness' && b.key === 'desktop.model') ||
      (a.key === 'defaults.harness' && b.key === 'defaults.model') ||
      (a.key === 'bot.harness' && b.key === 'bot.model')
    ) {
      const h = String(a.applied !== undefined ? a.applied : a.value ?? '').trim();
      const m = String(b.applied !== undefined ? b.applied : b.value ?? '').trim();
      if (h && m) return `${prefix}${harnessLabel(h)} / ${m}`;
      if (m) return `${prefix}${m}`;
      if (h) return `${prefix}${harnessLabel(h)}`;
    }
  }
  return prefix + items.map((it) => `${labelFor(it)}: ${valueFor(it)}`).join(' · ');
}

function normalizeStringList(val: unknown): string[] {
  if (!Array.isArray(val)) return [];
  return val.map((v) => String(v).trim()).filter(Boolean);
}

export interface ActionCardSettingsProps {
  items: ChatCardSetting[];
  values: Record<string, unknown>;
  disabled?: boolean;
  lang: ResolvedLang;
  settings?: SettingsData | null;
  harnesses?: HarnessInfo[];
  models?: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  onLoadModels?: (harness: string, force?: boolean) => Promise<string[]>;
  onChange: (slot: string, nextValue: unknown) => void;
}

export const ActionCardSettings: React.FC<ActionCardSettingsProps> = ({
  items, values, disabled = false, lang, settings, harnesses, models = {}, modelNames = {}, onLoadModels, onChange,
}) => {
  const baseId = useId();
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const labelFor = (item: ChatCardSetting): string => {
    const explicit = item.label?.trim();
    if (explicit) return explicit;
    if (item.labelKey) {
      const resolved = t(item.labelKey);
      if (resolved && resolved !== item.labelKey) return resolved;
    }
    return item.key;
  };
  const allHarnesses = useMemo<HarnessInfo[]>(() => (settings?.harnesses && settings.harnesses.length > 0 ? settings.harnesses : harnesses || []), [settings?.harnesses, harnesses]);
  const installedList = useMemo<HarnessInfo[]>(() => {
    const inst = settings ? getInstalledHarnesses(settings) : allHarnesses.filter((h) => h.installed === true);
    return inst.length > 0 ? inst : allHarnesses;
  }, [settings, allHarnesses]);
  const needsDesktopTargets = useMemo(() => items.some((it) => it.control === 'desktop_target'), [items]);
  const needsProjects = useMemo(() => items.some((it) => it.control === 'project_target' || it.control === 'projects'), [items]);
  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]);
  const [projects, setProjects] = useState<ProjectSummary[]>([]);

  useEffect(() => {
    if (!needsDesktopTargets) return;
    let alive = true;
    void fetchDesktopTargets().then((list) => { if (alive) setDesktopTargets(list); }).catch(() => {});
    return () => { alive = false; };
  }, [needsDesktopTargets]);

  useEffect(() => {
    if (!needsProjects) return;
    let alive = true;
    void fetchProjects({ includeMirror: false }).then((list) => { if (alive) setProjects(list); }).catch(() => {});
    return () => { alive = false; };
  }, [needsProjects]);

  const resolveLinkedHarness = (item: ChatCardSetting): string => {
    let h = (item.harness || '').trim();
    if (item.harnessKey) {
      const sibSlot = item.target ? `${item.target}::${item.harnessKey}` : item.harnessKey;
      const sibVal = values[sibSlot] ?? values[item.harnessKey];
      if (typeof sibVal === 'string') h = sibVal.trim();
    }
    return h;
  };

  const modelHarnessListKey = useMemo(() => {
    const set = new Set<string>();
    for (const item of items) {
      if (item.control !== 'model') continue;
      let h = (item.harness || '').trim();
      if (item.harnessKey) {
        const sibSlot = item.target ? `${item.target}::${item.harnessKey}` : item.harnessKey;
        const sibVal = values[sibSlot] ?? values[item.harnessKey];
        if (typeof sibVal === 'string') h = sibVal.trim();
      }
      if (h) set.add(h);
    }
    return Array.from(set).sort().join(',');
  }, [items, values]);

  useEffect(() => {
    if (!onLoadModels || !modelHarnessListKey) return;
    for (const h of modelHarnessListKey.split(',')) {
      if (h && !models[h]) void onLoadModels(h);
    }
  }, [modelHarnessListKey, models, onLoadModels]);

  const compactHarnessOptions = useMemo(() => {
    const hasFlag = allHarnesses.some((h) => typeof h.supportsCompact === 'boolean');
    const out: Array<{ id: string; label: string }> = [];
    const seen = new Set<string>();
    for (const h of allHarnesses) {
      const id = h.id.trim().toLowerCase();
      if (!id || seen.has(id)) continue;
      if (hasFlag && h.supportsCompact !== true) continue;
      seen.add(id);
      out.push({ id, label: h.label || h.id });
    }
    return out;
  }, [allHarnesses]);

  const handleHarnessChanged = (item: ChatCardSetting, slot: string, nextHarness: string) => {
    onChange(slot, nextHarness);
    const effHarness = nextHarness.trim() || (settings?.defaultHarness || '').trim();
    if (effHarness && onLoadModels) void onLoadModels(effHarness);
    const target = (item.target || '').trim();
    for (const it of items) {
      if (it.control === 'model' && it.harnessKey === item.key && (it.target || '').trim() === target) {
        const mSlot = settingSlotKey(it);
        if (values[mSlot]) onChange(mSlot, '');
      }
    }
    if (item.key === 'bot.harness') {
      const permItem = items.find((it) => it.key === 'bot.permissionMode' && (it.target || '').trim() === target);
      if (permItem) {
        const permSlot = settingSlotKey(permItem);
        const supported = resolveHarnessPermissionModes(effHarness, allHarnesses);
        const allowsFollowGlobal = Boolean(permItem.allowEmpty || (permItem.choices || []).some((ch) => ch.value === ''));
        const clamped = allowsFollowGlobal
          ? clampBotPermissionModeSelection(String(values[permSlot] ?? ''), supported)
          : clampPermissionMode(String(values[permSlot] ?? ''), supported);
        if (clamped !== values[permSlot]) onChange(permSlot, clamped);
      }
      const sbItem = items.find((it) => it.key === 'bot.workspaceSandbox' && (it.target || '').trim() === target);
      if (sbItem && !harnessSupportsNativeSandbox(effHarness, allHarnesses)) {
        const sbSlot = settingSlotKey(sbItem);
        if (values[sbSlot]) onChange(sbSlot, false);
      }
    }
  };

  const diffTextFor = (item: ChatCardSetting, nextVal: unknown): string => {
    if (!item.hasCurrent) return '';
    const before = formatCardSettingValue(item, item.currentValue, lang, allHarnesses, 'cardSettingNotSet');
    const after = formatCardSettingValue(item, nextVal, lang, allHarnesses, 'cardSettingNotSet');
    if (before === after) return t('cardSettingCurrentPrefix', { value: before });
    return t('cardSettingDiff', { before, after });
  };

  return (
    <div className="ac-settings">
      {items.map((item, idx) => {
        const slot = settingSlotKey(item);
        const curVal = values[slot];
        const inputId = `${baseId}-set-${idx}`;
        const label = labelFor(item);
        const control = item.control || 'text';
        const diffText = diffTextFor(item, curVal);

        if (control === 'bool') {
          const isSandbox = item.key === 'bot.workspaceSandbox';
          const linkedHarness = isSandbox ? resolveLinkedHarness(item) : '';
          const sandboxAllowed = !isSandbox || !linkedHarness || harnessSupportsNativeSandbox(linkedHarness, allHarnesses);
          const checked = sandboxAllowed && Boolean(curVal);
          return (
            <div key={slot} className="ac-set-bool-row">
              <div className="ac-set-bool-col">
                <label htmlFor={inputId} className="ac-set-lbl">{label}</label>
                {diffText ? <span className="ac-set-diff">{diffText}</span> : null}
              </div>
              <button
                id={inputId}
                type="button"
                role="switch"
                aria-checked={checked}
                disabled={disabled || !sandboxAllowed}
                className={`sw${checked ? ' on' : ''}`}
                onClick={() => onChange(slot, !checked)}
              />
            </div>
          );
        }

        const header = (
          <div className="ac-set-hd">
            <label htmlFor={inputId} className="ac-set-lbl">{label}</label>
            {diffText ? <span className="ac-set-diff">{diffText}</span> : null}
          </div>
        );

        if (control === 'harness') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const emptyLabel = item.key === 'desktop.harness' ? t('deskWorkerFollowBot') : t('cardSettingFollowDefault');
          const hasInInstalled = installedList.some((h) => h.id === strVal);
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select id={inputId} disabled={disabled} value={strVal} onChange={(e) => handleHarnessChanged(item, slot, e.target.value)}>
                {item.allowEmpty ? <option value="">{emptyLabel}</option> : null}
                {strVal && !hasInInstalled ? (<option value={strVal}>{harnessSelectionLabel(strVal, settings, t('notInstalled'))}</option>) : null}
                {installedList.map((h) => (<option key={h.id} value={h.id}>{h.label}</option>))}
              </select>
            </div>
          );
        }

        if (control === 'model') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const effectiveHarness = resolveLinkedHarness(item);
          const defaultH = settings?.defaultHarness || installedList[0]?.id || '';
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <div className={disabled ? 'ac-set-disabled' : undefined}>
                <ModelPickerField
                  id={inputId}
                  title={label}
                  value={strVal}
                  onChange={(next) => { if (!disabled) onChange(slot, next); }}
                  harness={effectiveHarness}
                  harnesses={installedList}
                  defaultHarness={defaultH}
                  models={models}
                  modelNames={modelNames}
                  lang={lang}
                  placeholder={item.allowEmpty ? t('rtModelPh') : t('model')}
                  allowDefault={item.allowEmpty !== false}
                  onLoadModels={onLoadModels}
                  onFocus={() => {
                    if (!onLoadModels) return;
                    if (effectiveHarness) {
                      void onLoadModels(effectiveHarness);
                    } else {
                      for (const h of installedList) {
                        if (!models[h.id]) void onLoadModels(h.id);
                      }
                    }
                  }}
                />
              </div>
            </div>
          );
        }

        if (control === 'enum') {
          let strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          if (item.key === 'bot.browserMode' && !strVal.trim()) strVal = 'auto';
          let choices = item.choices || [];
          let lockedSingle = false;
          if (item.key === 'bot.permissionMode') {
            const linkedH = resolveLinkedHarness(item);
            if (linkedH) {
              const supported = resolveHarnessPermissionModes(linkedH, allHarnesses);
              const allowsFollowGlobal = Boolean(item.allowEmpty || choices.some((ch) => ch.value === ''));
              choices = choices.filter((ch) => (allowsFollowGlobal && ch.value === '') || supported.includes(ch.value as never));
              strVal = allowsFollowGlobal
                ? clampBotPermissionModeSelection(strVal, supported)
                : clampPermissionMode(strVal, supported);
              lockedSingle = supported.length <= 1;
            }
          }
          const hasCurrentChoice = choices.some((c) => c.value === strVal);
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select id={inputId} disabled={disabled || lockedSingle} value={strVal} onChange={(e) => onChange(slot, e.target.value)}>
                {strVal && !hasCurrentChoice ? <option value={strVal}>{strVal}</option> : null}
                {choices.map((ch) => {
                  const txt = ch.labelKey ? t(ch.labelKey) : ch.label || ch.value;
                  return (<option key={ch.value} value={ch.value}>{txt === ch.labelKey ? ch.label || ch.value : txt}</option>);
                })}
              </select>
            </div>
          );
        }

        if (control === 'desktop_target') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const botId = (item.target || '').trim();
          const seen = new Set<string>(['']);
          const opts: Array<{ value: string; label: string }> = [{ value: '', label: t('deskBindDefault') }];
          for (const tr of desktopTargets) {
            const rawName = (tr.name || '').trim();
            const trLabel = rawName && rawName !== 'This Device' ? rawName : tr.hostId || tr.id.replace(/^host:/, '');
            if (!seen.has(tr.id)) {
              seen.add(tr.id);
              opts.push({ value: tr.id, label: trLabel });
            }
            if (!tr.virtual && tr.virtualSupported && botId) {
              const rvId = tr.id === 'local' ? `virtual:${botId}` : `${tr.id}:virtual:${botId}`;
              if (!seen.has(rvId)) {
                seen.add(rvId);
                opts.push({ value: rvId, label: t('deskBindRemoteVirtual', { name: trLabel }) });
              }
            }
          }
          if (strVal && !seen.has(strVal)) opts.push({ value: strVal, label: strVal });
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select id={inputId} disabled={disabled} value={strVal} onChange={(e) => onChange(slot, e.target.value)}>
                {opts.map((opt) => (<option key={opt.value || '_default'} value={opt.value}>{opt.label}</option>))}
              </select>
            </div>
          );
        }

        if (control === 'project_target') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const seen = new Set<string>(['']);
          const opts: Array<{ value: string; label: string }> = [{ value: '', label: t('botProjectTargetNone') }];
          for (const proj of projects) {
            const pid = proj.config.id;
            const pname = proj.config.name || pid;
            if (!seen.has(pid)) {
              seen.add(pid);
              opts.push({ value: pid, label: pname });
            }
            for (const m of proj.mounts || []) {
              const val = `${pid}@${m.nodeId}`;
              if (!seen.has(val)) {
                seen.add(val);
                opts.push({ value: val, label: `${pname} @ ${m.nodeName || m.nodeId}` });
              }
            }
          }
          if (strVal && !seen.has(strVal)) opts.push({ value: strVal, label: strVal });
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select id={inputId} disabled={disabled} value={strVal} onChange={(e) => onChange(slot, e.target.value)}>
                {opts.map((o) => (<option key={o.value || '_none'} value={o.value}>{o.label}</option>))}
              </select>
            </div>
          );
        }

        if (control === 'harnesses' || control === 'projects' || control === 'permissions') {
          const selected = normalizeStringList(curVal);
          const baseOpts = control === 'harnesses'
            ? (item.key.endsWith('autoCompactHarnesses') ? compactHarnessOptions : allHarnesses.map((h) => ({ id: h.id, label: h.label || h.id })))
            : control === 'permissions'
              ? NODE_PERMISSION_OPTIONS.map((o) => ({ id: o.id, label: t(o.labelKey) }))
              : projects.map((p) => ({ id: p.config.id, label: p.config.name || p.config.id }));
          const merged = [...baseOpts];
          for (const id of selected) {
            if (!merged.some((o) => o.id === id)) merged.push({ id, label: id });
          }
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <div className="perms ac-set-chips">
                {merged.map((opt) => {
                  const on = selected.includes(opt.id);
                  return (
                    <label key={opt.id} className="perm">
                      <input
                        type="checkbox"
                        disabled={disabled}
                        checked={on}
                        onChange={() => {
                          const next = on ? selected.filter((v) => v !== opt.id) : [...selected, opt.id];
                          onChange(slot, next);
                        }}
                      />
                      <span>{opt.label}</span>
                    </label>
                  );
                })}
              </div>
            </div>
          );
        }

        if (control === 'int') {
          const rawStr = curVal === undefined || curVal === null ? '' : String(curVal);
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <div className="ac-set-num-wrap">
                <input
                  id={inputId}
                  type="number"
                  className="mono"
                  disabled={disabled}
                  min={item.min}
                  max={item.max}
                  step={1}
                  value={rawStr}
                  onChange={(e) => {
                    const txt = e.target.value;
                    if (txt.trim() === '') {
                      onChange(slot, '');
                      return;
                    }
                    const n = Number(txt);
                    onChange(slot, Number.isFinite(n) ? Math.trunc(n) : txt);
                  }}
                />
                {item.unit ? <span className="ac-set-unit">{item.unit}</span> : null}
              </div>
            </div>
          );
        }

        if (control === 'time') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <input id={inputId} type="time" className="mono" disabled={disabled} value={strVal} onChange={(e) => onChange(slot, e.target.value)} />
            </div>
          );
        }

        if (control === 'textarea') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <textarea id={inputId} className="ta-sm" rows={3} disabled={disabled} value={strVal} onChange={(e) => onChange(slot, e.target.value)} />
            </div>
          );
        }

        const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
        return (
          <div key={slot} className="fld ac-set-row">
            {header}
            <input id={inputId} type="text" disabled={disabled} value={strVal} onChange={(e) => onChange(slot, e.target.value)} />
          </div>
        );
      })}
    </div>
  );
};
