import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { HarnessInfo, ResolvedLang, SettingsData } from '../types';
import {
  formatCompactModelLabelWithLogo,
  formatCompactModelSummary,
  formatThinkingLevelLabel,
  resolveCatalogForModel,
  splitCompactModelDisplay,
} from '../lib/composerModel';
import { translate } from '../lib/i18n';
import { HarnessIcon } from './HarnessIcon';
import { UnifiedModelMenu } from './UnifiedModelMenu';

export interface ModelPickerFieldProps {
  id?: string;
  title: string;
  value: string;
  onChange?: (next: string) => void;
  onChangeHarnessModel?: (harness: string, model: string) => void;
  harness?: string;
  harnesses?: HarnessInfo[];
  settings?: SettingsData | null;
  defaultHarness?: string;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  placeholder: string;
  resolvedDefaultModel?: string;
  defaultRowModel?: string;
  allowDefault?: boolean;
  allowFollowParent?: boolean;
  followParentLabel?: string;
  followParentSub?: string;
  dropUp?: boolean;
  loading?: boolean;
  disabled?: boolean;
  onLoadModels?: (harness: string, force?: boolean) => Promise<unknown>;
  onFocus?: () => void;
}

function orderedHarnesses(
  harnesses: readonly HarnessInfo[],
  selectedHarness: string,
  defaultHarness: string,
  models: Readonly<Record<string, readonly string[]>>
): HarnessInfo[] {
  const seen = new Set<string>();
  const out: HarnessInfo[] = [];
  const anyInstalled = harnesses.some((h) => h.installed === true);
  const push = (h?: HarnessInfo) => {
    if (!h || !h.id || seen.has(h.id)) return;
    seen.add(h.id);
    out.push(h);
  };
  if (selectedHarness) {
    push(harnesses.find((h) => h.id === selectedHarness) || { id: selectedHarness, label: selectedHarness, installed: true });
  }
  const def = harnesses.find((h) => h.id === defaultHarness);
  if (def && (!anyInstalled || def.installed === true)) push(def);
  for (const h of harnesses) {
    if (!anyInstalled || h.installed === true) push(h);
  }
  for (const h of harnesses) {
    if (!anyInstalled || (h.installed === true && (models[h.id]?.length ?? 0) > 0)) push(h);
  }
  return out;
}

interface PopoverCoords {
  left: number;
  width: number;
  top?: number;
  bottom?: number;
  maxHeight: number;
}

const EMPTY_HARNESSES: HarnessInfo[] = [];
const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};

export const ModelPickerField: React.FC<ModelPickerFieldProps> = ({
  id,
  title,
  value,
  onChange,
  onChangeHarnessModel,
  harness = '',
  harnesses = EMPTY_HARNESSES,
  settings = null,
  defaultHarness = '',
  models,
  modelNames = EMPTY_MODEL_NAMES,
  lang,
  placeholder,
  resolvedDefaultModel = '',
  defaultRowModel,
  allowDefault = true,
  allowFollowParent = false,
  followParentLabel = '',
  followParentSub = '',
  dropUp = false,
  loading = false,
  disabled = false,
  onLoadModels,
  onFocus,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);
  const triggerWrapRef = useRef<HTMLDivElement | null>(null);
  const popRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<PopoverCoords | null>(null);

  const isUnified = Boolean(onChangeHarnessModel);
  const trimmedHarness = harness.trim();
  const trimmedValue = value.trim();
  const effectiveHarnessesList = useMemo(
    () => (harnesses.length > 0 ? harnesses : settings?.harnesses || EMPTY_HARNESSES),
    [harnesses, settings?.harnesses]
  );

  const pickerHarnesses = useMemo<HarnessInfo[]>(() => {
    if (isUnified) {
      return orderedHarnesses(effectiveHarnessesList, trimmedHarness, defaultHarness || settings?.defaultHarness || '', models);
    }
    if (trimmedHarness) {
      const found = effectiveHarnessesList.find((h) => h.id === trimmedHarness);
      return [found || { id: trimmedHarness, label: trimmedHarness, installed: true }];
    }
    return orderedHarnesses(effectiveHarnessesList, '', defaultHarness || settings?.defaultHarness || '', models);
  }, [isUnified, effectiveHarnessesList, trimmedHarness, defaultHarness, settings?.defaultHarness, models]);

  const resolvedCatalog = useMemo(
    () => resolveCatalogForModel(trimmedValue, trimmedHarness, pickerHarnesses, models, modelNames),
    [trimmedValue, trimmedHarness, pickerHarnesses, models, modelNames]
  );

  const compactDisplay = useMemo(
    () => splitCompactModelDisplay(trimmedValue, resolvedCatalog.catalog, trimmedValue, resolvedCatalog.displayNames),
    [trimmedValue, resolvedCatalog]
  );

  const logoShortLabel = useMemo(
    () => (isUnified && trimmedHarness ? formatCompactModelLabelWithLogo(compactDisplay.label, { harnessId: trimmedHarness }) : compactDisplay.label),
    [isUnified, trimmedHarness, compactDisplay.label]
  );
  const hasLogoShortLabel = Boolean(isUnified && trimmedHarness && logoShortLabel !== compactDisplay.label);

  const trimmedResolvedDefault = resolvedDefaultModel.trim();
  const defaultPlaceholderText = useMemo(() => {
    if (!trimmedResolvedDefault) return placeholder;
    const defCat = trimmedHarness ? models[trimmedHarness] : resolvedCatalog.catalog;
    const defNames = trimmedHarness ? modelNames[trimmedHarness] : resolvedCatalog.displayNames;
    const summary = formatCompactModelSummary(trimmedResolvedDefault, defCat, defNames, t);
    return summary ? t('defaultModelPh', { model: summary }) : placeholder;
  }, [trimmedResolvedDefault, placeholder, trimmedHarness, models, modelNames, resolvedCatalog, t]);

  const selectedHarnessInfo = useMemo(
    () => effectiveHarnessesList.find((h) => h.id === trimmedHarness),
    [effectiveHarnessesList, trimmedHarness]
  );
  const harnessTitle = selectedHarnessInfo?.label || trimmedHarness;

  useEffect(() => {
    if (!onLoadModels) return;
    if (trimmedHarness) {
      if (!models[trimmedHarness] || models[trimmedHarness].length === 0) {
        void onLoadModels(trimmedHarness, false);
      }
      return;
    }
    const primaryId = defaultHarness || settings?.defaultHarness || pickerHarnesses[0]?.id || '';
    if (primaryId && (!models[primaryId] || models[primaryId].length === 0)) {
      void onLoadModels(primaryId, false);
    }
  }, [trimmedHarness, defaultHarness, settings?.defaultHarness, pickerHarnesses, models, onLoadModels]);

  const updatePosition = useCallback(() => {
    const el = triggerWrapRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const margin = 12;
    const width = Math.min(360, vw - margin * 2);
    let left = rect.left;
    if (left + width > vw - margin) {
      left = rect.right - width;
    }
    left = Math.max(margin, Math.min(left, vw - width - margin));
    const spaceBelow = vh - rect.bottom - margin;
    const spaceAbove = rect.top - margin;
    const placeBelow =
      (!dropUp && spaceBelow >= 280) ||
      (!dropUp && spaceBelow >= spaceAbove) ||
      (dropUp && spaceAbove < 240 && spaceBelow > spaceAbove);
    if (placeBelow) {
      setCoords({ left, width, top: rect.bottom + 6, maxHeight: Math.max(220, Math.min(480, spaceBelow - 6)) });
    } else {
      setCoords({ left, width, bottom: vh - rect.top + 6, maxHeight: Math.max(220, Math.min(480, spaceAbove - 6)) });
    }
  }, [dropUp]);

  const openPicker = useCallback(() => {
    if (disabled) return;
    setOpen(true);
    onFocus?.();
  }, [disabled, onFocus]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const onResize = () => updatePosition();
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && popRef.current?.contains(e.target)) return;
      updatePosition();
    };
    window.addEventListener('resize', onResize);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      window.removeEventListener('resize', onResize);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const onMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (popRef.current?.contains(target)) return;
      if (triggerWrapRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onMouseDown);
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('mousedown', onMouseDown);
      document.removeEventListener('keydown', onKeyDown, true);
    };
  }, [open]);

  const handleConfirm = useCallback(
    (nextHarness: string, nextModel: string) => {
      const cleanHarness = nextHarness.trim();
      const cleanModel = nextModel.trim();
      if (onChangeHarnessModel) {
        onChangeHarnessModel(cleanHarness, cleanModel);
      } else {
        onChange?.(cleanModel);
      }
      setOpen(false);
    },
    [onChangeHarnessModel, onChange]
  );

  const canClear = isUnified
    ? allowFollowParent
      ? Boolean(trimmedHarness || trimmedValue)
      : Boolean(trimmedValue)
    : Boolean(trimmedValue);

  const handleClear = (e: React.MouseEvent) => {
    e.stopPropagation();
    if (onChangeHarnessModel) {
      if (allowFollowParent) {
        onChangeHarnessModel('', '');
      } else {
        onChangeHarnessModel(trimmedHarness, '');
      }
    } else {
      onChange?.('');
    }
  };

  const popoverStyle: React.CSSProperties | undefined = coords
    ? {
        left: coords.left,
        width: coords.width,
        ...(coords.top !== undefined ? { top: coords.top } : {}),
        ...(coords.bottom !== undefined ? { bottom: coords.bottom } : {}),
      }
    : undefined;

  const initialMenuHarness = isUnified
    ? trimmedHarness
    : resolvedCatalog.matchedHarnessId || trimmedHarness || defaultHarness || pickerHarnesses[0]?.id || '';

  return (
    <>
      <div ref={triggerWrapRef} className={`mpick${open ? ' open' : ''}${disabled ? ' disabled' : ''}`}>
        <button
          type="button"
          id={id}
          className="mpick-btn"
          disabled={disabled}
          aria-haspopup="dialog"
          aria-expanded={open}
          title={isUnified && harnessTitle ? `${harnessTitle}${trimmedValue ? ` · ${compactDisplay.label}` : ''}` : compactDisplay.label || trimmedValue || defaultPlaceholderText}
          aria-label={isUnified && harnessTitle ? `${title}: ${harnessTitle}${trimmedValue ? ` · ${compactDisplay.label}` : ''}` : undefined}
          onClick={() => {
            if (open) setOpen(false);
            else openPicker();
          }}
        >
          {isUnified ? (
            trimmedHarness ? (
              <>
                <HarnessIcon id={trimmedHarness} />
                <span className="mpick-harness">{harnessTitle}</span>
                <span className="mpick-sep" aria-hidden="true">
                  ·
                </span>
                {trimmedValue ? (
                  <>
                    {hasLogoShortLabel ? (
                      <>
                        <span className="mpick-label mpick-label-full">{compactDisplay.label}</span>
                        <span className="mpick-label mpick-label-short">{logoShortLabel}</span>
                      </>
                    ) : (
                      <span className="mpick-label">{compactDisplay.label}</span>
                    )}
                    {compactDisplay.thinkingLevel && (
                      <span className="mpick-level">{formatThinkingLevelLabel(compactDisplay.thinkingLevel, t)}</span>
                    )}
                  </>
                ) : (
                  <span className="mpick-placeholder">{defaultPlaceholderText}</span>
                )}
              </>
            ) : (
              <span className="mpick-placeholder">
                {allowFollowParent && followParentLabel
                  ? followParentSub
                    ? `${followParentLabel} · ${followParentSub}`
                    : followParentLabel
                  : defaultPlaceholderText}
              </span>
            )
          ) : trimmedValue ? (
            <>
              <span className="mpick-label">{compactDisplay.label}</span>
              {compactDisplay.thinkingLevel && (
                <span className="mpick-level">{formatThinkingLevelLabel(compactDisplay.thinkingLevel, t)}</span>
              )}
            </>
          ) : (
            <span className="mpick-placeholder">{defaultPlaceholderText}</span>
          )}
        </button>

        {canClear && !disabled && (
          <button
            type="button"
            className="mpick-clear"
            aria-label={t('clear')}
            title={t('clear')}
            onClick={handleClear}
          >
            ×
          </button>
        )}

        <button
          type="button"
          className="mpick-toggle"
          aria-label={title}
          disabled={disabled}
          tabIndex={-1}
          onClick={() => {
            if (open) setOpen(false);
            else openPicker();
          }}
        >
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M4.5 6.5L8 10l3.5-3.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </button>
      </div>

      {open &&
        typeof document !== 'undefined' &&
        createPortal(
          <div className="cset-layer cset-layer-portal" style={popoverStyle} role="presentation">
            <div className="cset-backdrop" aria-hidden="true" onClick={() => setOpen(false)} />
            <UnifiedModelMenu
              title={title}
              harnesses={pickerHarnesses}
              selectedHarness={initialMenuHarness}
              selectedModel={trimmedValue}
              settings={settings}
              models={models}
              modelNames={modelNames}
              lang={lang}
              unifiedHarnessMode={isUnified}
              allowFollowParent={allowFollowParent}
              followParentLabel={followParentLabel}
              followParentSub={followParentSub}
              allowDefault={allowDefault}
              defaultRowModel={defaultRowModel ?? resolvedDefaultModel}
              loading={loading}
              onConfirm={handleConfirm}
              onClose={() => setOpen(false)}
              onLoadModels={onLoadModels}
              popRef={popRef}
              popStyle={coords ? { maxHeight: coords.maxHeight } : undefined}
              testIdPrefix="modelPicker"
            />
          </div>,
          document.body
        )}
    </>
  );
};
