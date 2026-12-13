import React, { useEffect, useId, useMemo, useState } from 'react';
import type {
  ChatCardSetting,
  DesktopTarget,
  HarnessInfo,
  ProjectSummary,
  ResolvedLang,
  SettingsData,
} from '../types';
import { api } from '../lib/api';
import {
  clampPermissionMode,
  harnessSupportsNativeSandbox,
  resolveHarnessPermissionModes,
} from '../lib/composerModel';
import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses } from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { ModelPickerField } from './ModelPickerField';

export function settingSlotKey(item: ChatCardSetting): string {
  const target = (item.target || '').trim();
  const key = (item.key || '').trim();
  return target ? `${target}::${key}` : key;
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
    } else if (item.control === 'harnesses' || item.control === 'projects') {
      out[slot] = [];
    } else {
      out[slot] = '';
    }
  }
  return out;
}

export function formatAppliedSettingsSummary(
  items: readonly ChatCardSetting[],
  lang: ResolvedLang,
  settings?: SettingsData | null,
  harnesses?: HarnessInfo[]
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
  const valueFor = (item: ChatCardSetting): string => {
    const v = item.applied !== undefined ? item.applied : item.value;
    const ctrl = item.control || 'text';
    if (ctrl === 'bool') return Boolean(v) ? t('cardBoolOn') : t('cardBoolOff');
    if (ctrl === 'enum') {
      const s = String(v ?? '').trim();
      const ch = (item.choices || []).find((c) => c.value === s);
      if (ch) {
        if (ch.labelKey) {
          const loc = t(ch.labelKey);
          if (loc && loc !== ch.labelKey) return loc;
        }
        if (ch.label) return ch.label;
      }
      return s;
    }
    if (ctrl === 'harness') {
      const s = String(v ?? '').trim();
      if (!s) return item.key === 'desktop.harness' ? t('deskWorkerFollowBot') : t('cardSettingFollowDefault');
      return harnessLabel(s);
    }
    if (ctrl === 'int') {
      const s = String(v ?? '').trim();
      return item.unit && s ? `${s}${item.unit}` : s;
    }
    if (Array.isArray(v)) {
      const list = v.map((x) => String(x).trim()).filter(Boolean);
      return list.length > 0 ? list.join(', ') : t('botProjectTargetNone');
    }
    const s = String(v ?? '').trim();
    if (!s) return t('cardSettingFollowDefault');
    const first = s.split('\n')[0].trim();
    return first.length > 48 ? `${first.slice(0, 48)}…` : first;
  };

  if (items.length === 2) {
    const [a, b] = items;
    if (
      (a.key === 'desktop.harness' && b.key === 'desktop.model') ||
      (a.key === 'defaults.harness' && b.key === 'defaults.model') ||
      (a.key === 'bot.harness' && b.key === 'bot.model')
    ) {
      const h = String(a.applied !== undefined ? a.applied : a.value ?? '').trim();
      const m = String(b.applied !== undefined ? b.applied : b.value ?? '').trim();
      if (h && m) return `${harnessLabel(h)} / ${m}`;
      if (m) return m;
      if (h) return harnessLabel(h);
    }
  }
  return items.map((it) => `${labelFor(it)}: ${valueFor(it)}`).join(' · ');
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
  items,
  values,
  disabled = false,
  lang,
  settings,
  harnesses,
  models = {},
  modelNames = {},
  onLoadModels,
  onChange,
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

  const allHarnesses = useMemo<HarnessInfo[]>(
    () => (settings?.harnesses && settings.harnesses.length > 0 ? settings.harnesses : harnesses || []),
    [settings?.harnesses, harnesses]
  );

  const installedList = useMemo<HarnessInfo[]>(() => {
    const inst = settings ? getInstalledHarnesses(settings) : allHarnesses.filter((h) => h.installed === true);
    return inst.length > 0 ? inst : allHarnesses;
  }, [settings, allHarnesses]);

  const needsDesktopTargets = useMemo(
    () => items.some((it) => it.control === 'desktop_target'),
    [items]
  );
  const needsProjects = useMemo(
    () => items.some((it) => it.control === 'project_target' || it.control === 'projects'),
    [items]
  );

  const [desktopTargets, setDesktopTargets] = useState<DesktopTarget[]>([]);
  const [projects, setProjects] = useState<ProjectSummary[]>([]);

  useEffect(() => {
    if (!needsDesktopTargets) return;
    let alive = true;
    void api<{ items?: DesktopTarget[] }>('/api/desktop/targets')
      .then((res) => {
        if (alive) setDesktopTargets(res.items || []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [needsDesktopTargets]);

  useEffect(() => {
    if (!needsProjects) return;
    let alive = true;
    void api<{ items?: ProjectSummary[] }>('/api/projects')
      .then((res) => {
        if (alive) setProjects(res.items || []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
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
    if (nextHarness && onLoadModels) void onLoadModels(nextHarness);
    if (item.key === 'bot.harness') {
      const target = (item.target || '').trim();
      const permItem = items.find(
        (it) => it.key === 'bot.permissionMode' && (it.target || '').trim() === target
      );
      if (permItem) {
        const permSlot = settingSlotKey(permItem);
        const supported = resolveHarnessPermissionModes(nextHarness, allHarnesses);
        const clamped = clampPermissionMode(String(values[permSlot] ?? ''), supported);
        if (clamped !== values[permSlot]) onChange(permSlot, clamped);
      }
      const sbItem = items.find(
        (it) => it.key === 'bot.workspaceSandbox' && (it.target || '').trim() === target
      );
      if (sbItem && !harnessSupportsNativeSandbox(nextHarness, allHarnesses)) {
        const sbSlot = settingSlotKey(sbItem);
        if (values[sbSlot]) onChange(sbSlot, false);
      }
    }
  };

  return (
    <div className="ac-settings">
      {items.map((item, idx) => {
        const slot = settingSlotKey(item);
        const curVal = values[slot];
        const inputId = `${baseId}-set-${idx}`;
        const label = labelFor(item);
        const control = item.control || 'text';

        if (control === 'bool') {
          const isSandbox = item.key === 'bot.workspaceSandbox';
          const linkedHarness = isSandbox ? resolveLinkedHarness(item) : '';
          const sandboxAllowed = !isSandbox || !linkedHarness || harnessSupportsNativeSandbox(linkedHarness, allHarnesses);
          const checked = sandboxAllowed && Boolean(curVal);
          return (
            <div key={slot} className="ac-set-bool-row">
              <label htmlFor={inputId} className="ac-set-lbl">
                {label}
              </label>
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
            <label htmlFor={inputId} className="ac-set-lbl">
              {label}
            </label>
          </div>
        );

        if (control === 'harness') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const emptyLabel = item.key === 'desktop.harness' ? t('deskWorkerFollowBot') : t('cardSettingFollowDefault');
          const hasInInstalled = installedList.some((h) => h.id === strVal);
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select
                id={inputId}
                disabled={disabled}
                value={strVal}
                onChange={(e) => handleHarnessChanged(item, slot, e.target.value)}
              >
                {item.allowEmpty ? <option value="">{emptyLabel}</option> : null}
                {strVal && !hasInInstalled ? (
                  <option value={strVal}>
                    {harnessSelectionLabel(strVal, settings, t('notInstalled'))}
                  </option>
                ) : null}
                {installedList.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.label}
                  </option>
                ))}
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
                  onChange={(next) => {
                    if (!disabled) onChange(slot, next);
                  }}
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
          if (item.key === 'bot.browserMode' && !strVal.trim()) {
            strVal = 'auto';
          }
          let choices = item.choices || [];
          let lockedSingle = false;
          if (item.key === 'bot.permissionMode') {
            const linkedH = resolveLinkedHarness(item);
            if (linkedH) {
              const supported = resolveHarnessPermissionModes(linkedH, allHarnesses);
              choices = choices.filter((ch) => supported.includes(ch.value as never));
              strVal = clampPermissionMode(strVal, supported);
              lockedSingle = choices.length <= 1;
            }
          }
          const hasCurrent = choices.some((c) => c.value === strVal);
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select
                id={inputId}
                disabled={disabled || lockedSingle}
                value={strVal}
                onChange={(e) => onChange(slot, e.target.value)}
              >
                {strVal && !hasCurrent ? <option value={strVal}>{strVal}</option> : null}
                {choices.map((ch) => {
                  const txt = ch.labelKey ? t(ch.labelKey) : ch.label || ch.value;
                  return (
                    <option key={ch.value} value={ch.value}>
                      {txt === ch.labelKey ? ch.label || ch.value : txt}
                    </option>
                  );
                })}
              </select>
            </div>
          );
        }

        if (control === 'desktop_target') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const botId = (item.target || '').trim();
          const seen = new Set<string>(['', 'local']);
          const localEntry = desktopTargets.find((tr) => tr.id === 'local');
          const localRawName = (localEntry?.name || '').trim();
          const localLabel =
            localRawName && localRawName !== 'This Device' ? localRawName : t('localDesktopName');
          const opts: Array<{ value: string; label: string }> = [
            { value: '', label: t('deskBindDefault') },
            { value: 'local', label: localLabel },
          ];
          if (localEntry?.virtualSupported && botId) {
            const vId = `virtual:${botId}`;
            seen.add(vId);
            opts.push({ value: vId, label: t('deskBindLocalVirtual') });
          }
          for (const tr of desktopTargets) {
            if (tr.id === 'local') continue;
            if (!seen.has(tr.id)) {
              seen.add(tr.id);
              opts.push({ value: tr.id, label: tr.name || tr.id });
            }
            if (!tr.virtual && tr.virtualSupported && botId) {
              const rvId = `${tr.id}:virtual:${botId}`;
              if (!seen.has(rvId)) {
                seen.add(rvId);
                opts.push({
                  value: rvId,
                  label: t('deskBindRemoteVirtual', { name: tr.name || tr.id }),
                });
              }
            }
          }
          if (strVal && !seen.has(strVal)) {
            opts.push({ value: strVal, label: strVal });
          }
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select
                id={inputId}
                disabled={disabled}
                value={strVal}
                onChange={(e) => onChange(slot, e.target.value)}
              >
                {opts.map((opt) => (
                  <option key={opt.value || '_default'} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
            </div>
          );
        }

        if (control === 'project_target') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          const seen = new Set<string>(['']);
          const opts: Array<{ value: string; label: string }> = [
            { value: '', label: t('botProjectTargetNone') },
          ];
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
          if (strVal && !seen.has(strVal)) {
            opts.push({ value: strVal, label: strVal });
          }
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <select
                id={inputId}
                disabled={disabled}
                value={strVal}
                onChange={(e) => onChange(slot, e.target.value)}
              >
                {opts.map((o) => (
                  <option key={o.value || '_none'} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </select>
            </div>
          );
        }

        if (control === 'harnesses') {
          const selected = normalizeStringList(curVal);
          const opts = item.key.endsWith('autoCompactHarnesses')
            ? compactHarnessOptions
            : allHarnesses.map((h) => ({ id: h.id, label: h.label || h.id }));
          const merged = [...opts];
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

        if (control === 'projects') {
          const selected = normalizeStringList(curVal);
          const merged: Array<{ id: string; label: string }> = projects.map((p) => ({
            id: p.config.id,
            label: p.config.name || p.config.id,
          }));
          for (const id of selected) {
            if (!merged.some((p) => p.id === id)) merged.push({ id, label: id });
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
              <input
                id={inputId}
                type="time"
                className="mono"
                disabled={disabled}
                value={strVal}
                onChange={(e) => onChange(slot, e.target.value)}
              />
            </div>
          );
        }

        if (control === 'textarea') {
          const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
          return (
            <div key={slot} className="fld ac-set-row">
              {header}
              <textarea
                id={inputId}
                className="ta-sm"
                rows={3}
                disabled={disabled}
                value={strVal}
                onChange={(e) => onChange(slot, e.target.value)}
              />
            </div>
          );
        }

        const strVal = typeof curVal === 'string' ? curVal : String(curVal ?? '');
        return (
          <div key={slot} className="fld ac-set-row">
            {header}
            <input
              id={inputId}
              type="text"
              disabled={disabled}
              value={strVal}
              onChange={(e) => onChange(slot, e.target.value)}
            />
          </div>
        );
      })}
    </div>
  );
};
