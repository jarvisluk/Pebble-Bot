import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import type { CustomHarnessConfig, ResolvedLang, SettingsData } from '../../types';
import { api } from '../../lib/api';
import {
  formatCustomAcpArgs,
  formatCustomAcpEnv,
  parseCustomAcpArgs,
  parseCustomAcpEnv,
  upsertCustomHarness,
} from '../../lib/harnesses';
import { translate } from '../../lib/i18n';

interface CustomAcpModalProps {
  open: boolean;
  lang: ResolvedLang;
  initial: CustomHarnessConfig | null;
  existing: CustomHarnessConfig[];
  onClose: () => void;
  onSaved: () => Promise<void> | void;
}

export const CustomAcpModal: React.FC<CustomAcpModalProps> = ({
  open,
  lang,
  initial,
  existing,
  onClose,
  onSaved,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const isEditing = Boolean(initial);

  const [id, setId] = useState('');
  const [label, setLabel] = useState('');
  const [command, setCommand] = useState('');
  const [argsText, setArgsText] = useState('');
  const [envText, setEnvText] = useState('');
  const [configDirFlag, setConfigDirFlag] = useState('');
  const [configDir, setConfigDir] = useState('');
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState('');

  useEffect(() => {
    if (!open) return;
    setId(initial?.id || '');
    setLabel(initial?.label || '');
    setCommand(initial?.command || '');
    setArgsText(formatCustomAcpArgs(initial?.args));
    setEnvText(formatCustomAcpEnv(initial?.env));
    setConfigDirFlag(initial?.configDirFlag || '');
    setConfigDir(initial?.configDir || '');
    setSaving(false);
    setErr('');
  }, [open, initial]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        if (!saving) onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [open, saving, onClose]);

  if (!open || typeof document === 'undefined') return null;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (saving) return;

    const trimmedId = id.trim();
    const trimmedCommand = command.trim();
    if (!trimmedId || !trimmedCommand) {
      setErr(t('customAcpValidationRequired'));
      return;
    }

    const trimmedLabel = label.trim();
    const parsedArgs = parseCustomAcpArgs(argsText);
    const parsedEnv = parseCustomAcpEnv(envText);
    const trimmedFlag = configDirFlag.trim();
    const trimmedDir = configDir.trim();

    const nextEntry: CustomHarnessConfig = {
      id: trimmedId,
      command: trimmedCommand,
      ...(trimmedLabel ? { label: trimmedLabel } : {}),
      ...(parsedArgs.length > 0 ? { args: parsedArgs } : {}),
      ...(Object.keys(parsedEnv).length > 0 ? { env: parsedEnv } : {}),
      ...(trimmedFlag ? { configDirFlag: trimmedFlag } : {}),
      ...(trimmedDir ? { configDir: trimmedDir } : {}),
      ...(initial?.defaultModels && initial.defaultModels.length > 0
        ? { defaultModels: initial.defaultModels }
        : {}),
      ...(initial?.summary ? { summary: initial.summary } : {}),
    };

    const nextList = upsertCustomHarness(existing, nextEntry, initial?.id || null);

    setSaving(true);
    setErr('');
    try {
      await api<SettingsData>('/api/settings', {
        method: 'PUT',
        body: { customHarnesses: nextList },
      });
      await onSaved();
      onClose();
    } catch (error) {
      if (error instanceof Error && error.message === 'unauthorized') return;
      setErr(error instanceof Error && error.message ? error.message : t('failed'));
    } finally {
      setSaving(false);
    }
  };

  return createPortal(
    <div
      id="customAcpDlg"
      className="dlg-wrap open"
      role="dialog"
      aria-modal="true"
      aria-labelledby="customAcpDlgTitle"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && !saving) onClose();
      }}
    >
      <form className="dlg" autoComplete="off" noValidate onSubmit={(e) => void handleSubmit(e)}>
        <div className="dlg-h dlg-h-col">
          <h3 id="customAcpDlgTitle">{isEditing ? t('customAcpEdit') : t('customAcpAdd')}</h3>
          <p>{t('customAcpHint')}</p>
        </div>

        <div className="dlg-b">
          <div className="fld">
            <label htmlFor="customAcpId">{t('customAcpIdLabel')}</label>
            <input
              id="customAcpId"
              className="mono"
              spellCheck={false}
              disabled={saving || isEditing}
              placeholder={t('customAcpIdPlaceholder')}
              value={id}
              onChange={(e) => setId(e.target.value)}
            />
          </div>

          <div className="fld">
            <label htmlFor="customAcpLabel">{t('customAcpLabelLabel')}</label>
            <input
              id="customAcpLabel"
              disabled={saving}
              placeholder={t('customAcpLabelPlaceholder')}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </div>

          <div className="fld">
            <label htmlFor="customAcpCommand">{t('customAcpCommandLabel')}</label>
            <input
              id="customAcpCommand"
              className="mono"
              spellCheck={false}
              disabled={saving}
              placeholder={t('customAcpCommandPlaceholder')}
              value={command}
              onChange={(e) => setCommand(e.target.value)}
            />
          </div>

          <div className="fld">
            <label htmlFor="customAcpArgs">{t('customAcpArgsLabel')}</label>
            <input
              id="customAcpArgs"
              className="mono"
              spellCheck={false}
              disabled={saving}
              placeholder={t('customAcpArgsPlaceholder')}
              value={argsText}
              onChange={(e) => setArgsText(e.target.value)}
            />
          </div>

          <div className="fld">
            <label htmlFor="customAcpEnv">{t('customAcpEnvLabel')}</label>
            <textarea
              id="customAcpEnv"
              className="mono ta-sm"
              rows={3}
              spellCheck={false}
              disabled={saving}
              placeholder={t('customAcpEnvPlaceholder')}
              value={envText}
              onChange={(e) => setEnvText(e.target.value)}
            />
          </div>

          <div className="two">
            <div className="fld">
              <label htmlFor="customAcpConfigDirFlag">{t('customAcpConfigDirFlagLabel')}</label>
              <input
                id="customAcpConfigDirFlag"
                className="mono"
                spellCheck={false}
                disabled={saving}
                placeholder={t('customAcpConfigDirFlagPlaceholder')}
                value={configDirFlag}
                onChange={(e) => setConfigDirFlag(e.target.value)}
              />
            </div>

            <div className="fld">
              <label htmlFor="customAcpConfigDir">{t('customAcpConfigDirLabel')}</label>
              <input
                id="customAcpConfigDir"
                className="mono"
                spellCheck={false}
                disabled={saving}
                placeholder={t('customAcpConfigDirPlaceholder')}
                value={configDir}
                onChange={(e) => setConfigDir(e.target.value)}
              />
            </div>
          </div>

          {err && <div className="msg-err">{err}</div>}
        </div>

        <div className="dlg-f">
          <button type="button" className="btn" disabled={saving} onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" id="customAcpSaveBtn" className="btn go" disabled={saving}>
            {saving ? t('saving') : t('save')}
          </button>
        </div>
      </form>
    </div>,
    document.body
  );
};
