import React, { useEffect, useRef, useState } from 'react';
import type {
  BotStatus,
  ConfirmOptions,
  CreateBotRequest,
  PermissionMode,
  ProjectSummary,
  ResolvedLang,
  SettingsData,
} from '../types';
import { api, createBot, fetchProjects } from '../lib/api';
import {
  clampPermissionMode,
  harnessSupportsNativeSandbox,
  resolveDefaultModel,
  resolveHarnessPermissionModes,
} from '../lib/composerModel';
import { installedHarnesses } from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { BotAppearancePicker } from './BotAppearancePicker';
import { BotAvatar } from './BotAvatar';
import { ModelPickerField } from './ModelPickerField';
import {
  BotAllowedProjectsField,
  formatAllowedProjectsSummary,
  normalizeAllowedProjects,
  type AllowedProjectsMode,
} from './bot-detail/BotAllowedProjectsSection';

interface CreateBotModalProps {
  open: boolean;
  bots: BotStatus[];
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  lang: ResolvedLang;
  onClose: () => void;
  onCreated: (st: BotStatus) => Promise<void>;
  onLoadModels: (harness: string, force?: boolean) => Promise<unknown>;
}

const EMPTY_MODEL_NAMES: Record<string, Record<string, string>> = {};

const CreateBotModalInner: React.FC<CreateBotModalProps> = ({
  open,
  bots,
  settings,
  models,
  modelNames = EMPTY_MODEL_NAMES,
  lang,
  onClose,
  onCreated,
  onLoadModels,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [name, setName] = useState('');
  const [id, setId] = useState('');
  const [idTouched, setIdTouched] = useState(false);
  const [tag, setTag] = useState('');
  const [desc, setDesc] = useState('');
  const [avatar, setAvatar] = useState('');
  const [color, setColor] = useState('');
  const [harness, setHarness] = useState('');
  const [model, setModel] = useState('');
  const [permMode, setPermMode] = useState<PermissionMode>('auto');
  const [workspaceSandbox, setWorkspaceSandbox] = useState(false);
  const [inst, setInst] = useState('');
  const [priv, setPriv] = useState(false);
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [projectsMode, setProjectsMode] = useState<AllowedProjectsMode>('all');
  const [allowedProjects, setAllowedProjects] = useState<string[]>([]);
  const [err, setErr] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const installed = installedHarnesses(settings);

  useEffect(() => {
    if (!open) return;
    const preferred = settings?.defaultHarness || '';
    const defaultH = preferred && installed.some((h) => h.id === preferred) ? preferred : installed[0]?.id || '';
    setName('');
    setId('');
    setIdTouched(false);
    setTag('');
    setDesc('');
    setAvatar('');
    setColor('');
    setHarness(defaultH);
    setModel('');
    const defaultModes = resolveHarnessPermissionModes(defaultH, installed);
    setPermMode(clampPermissionMode(settings?.defaultPermissionMode || 'auto', defaultModes));
    setWorkspaceSandbox(false);
    setInst('');
    setPriv(false);
    setProjectsMode('all');
    setAllowedProjects([]);
    setErr('');
    if (defaultH) void onLoadModels(defaultH);
    void fetchProjects()
      .then((list) => setProjects(list))
      .catch(() => setProjects([]));
  }, [open]);

  const installedIdsKey = installed.map((h) => h.id).join(',');
  useEffect(() => {
    if (!open || installed.length === 0) return;
    if (harness && installed.some((h) => h.id === harness)) return;
    const preferred = settings?.defaultHarness || '';
    const defaultH = preferred && installed.some((h) => h.id === preferred) ? preferred : installed[0]?.id || '';
    if (!defaultH) return;
    setHarness(defaultH);
    const defaultModes = resolveHarnessPermissionModes(defaultH, installed);
    setPermMode(clampPermissionMode(settings?.defaultPermissionMode || 'auto', defaultModes));
    setErr((prev) => (prev === t('engineNoInstalled') ? '' : prev));
    void onLoadModels(defaultH);
  }, [open, installedIdsKey, settings?.defaultHarness, settings?.defaultPermissionMode, harness]);

  const selectedHarness = installed.find((h) => h.id === harness);
  const defModel =
    settings?.defaultModels?.[harness]?.trim() ||
    resolveDefaultModel((settings?.defaultModel || '').trim(), harness, settings?.defaultHarness || '') ||
    selectedHarness?.defaultModel ||
    '';
  const supportedModes = resolveHarnessPermissionModes(harness, installed);
  const effectivePermMode = clampPermissionMode(permMode, supportedModes);
  const sandboxSupported = harnessSupportsNativeSandbox(harness, settings?.harnesses ?? installed);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!harness || !installed.some((h) => h.id === harness)) {
      setErr(t('engineNoInstalled'));
      return;
    }
    setSubmitting(true);
    setErr('');
    try {
      const normalizedAllowed =
        projectsMode === 'selected' ? normalizeAllowedProjects(allowedProjects) : [];
      const req: CreateBotRequest = {
        id: id.trim(),
        name: name.trim(),
        tag: tag.trim() || undefined,
        description: desc.trim(),
        avatar,
        color,
        harness,
        model: model.trim(),
        permissionMode: effectivePermMode,
        workspaceSandbox: sandboxSupported ? workspaceSandbox : false,
        instructions: inst.trim(),
        privateSessions: priv,
      };
      if (normalizedAllowed.length > 0) {
        req.allowedProjects = normalizedAllowed;
      }
      const st = await createBot(req);
      await onCreated(st);
    } catch (error) {
      setErr(error instanceof Error ? error.message : String(error));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      id="createDlg"
      className={`dlg-wrap${open ? ' open' : ''}`}
      role="dialog"
      aria-modal="true"
      aria-labelledby="createDlgTitle"
      aria-hidden={!open}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <form id="createForm" className="dlg" autoComplete="off" onSubmit={handleSubmit}>
        <div className="dlg-h">
          <div id="cAv">
            <BotAvatar id={id || 'new'} bots={bots} avatar={avatar} color={color} />
          </div>
          <div>
            <h3 id="createDlgTitle">{t('newBot')}</h3>
            <p>{t('newBotSub')}</p>
          </div>
        </div>
        <div className="dlg-b">
          <div className="two">
            <div className="fld">
              <label htmlFor="fName">{t('name')}</label>
              <input
                id="fName"
                placeholder="Nix · Infra"
                required
                value={name}
                onChange={(e) => {
                  const v = e.target.value;
                  setName(v);
                  if (!idTouched) {
                    setId(
                      v
                        .trim()
                        .toLowerCase()
                        .replace(/[^a-z0-9_-]+/g, '-')
                        .replace(/^-+|-+$/g, '')
                    );
                  }
                }}
              />
            </div>
            <div className="fld">
              <label>
                ID <em>a-z 0-9 - _</em>
              </label>
              <input
                id="fId"
                className="mono"
                placeholder="nix"
                pattern="[A-Za-z0-9_-]+"
                required
                spellCheck={false}
                value={id}
                onChange={(e) => {
                  setIdTouched(true);
                  setId(e.target.value);
                }}
              />
            </div>
          </div>
          <div className="two">
            <div className="fld">
              <label htmlFor="fTag">{t('botTag')}</label>
              <input
                id="fTag"
                maxLength={16}
                placeholder={t('botTagPh')}
                value={tag}
                onChange={(e) => setTag(e.target.value.replace(/[\r\n\t]+/g, ' '))}
              />
            </div>
            <div className="fld">
              <label htmlFor="fDesc" dangerouslySetInnerHTML={{ __html: t('descOptional') }} />
              <input id="fDesc" placeholder={t('descPh')} value={desc} onChange={(e) => setDesc(e.target.value)} />
            </div>
          </div>
          <BotAppearancePicker
            botId={id || 'new'}
            bots={bots}
            avatar={avatar}
            color={color}
            lang={lang}
            onAvatarChange={setAvatar}
            onColorChange={setColor}
          />
          <div className="two">
            <div className="fld">
              <label>Harness</label>
              <select
                id="fHarness"
                value={harness}
                disabled={installed.length === 0}
                onChange={(e) => {
                  const nextH = e.target.value;
                  setHarness(nextH);
                  setModel('');
                  if (!harnessSupportsNativeSandbox(nextH, settings?.harnesses ?? installed)) {
                    setWorkspaceSandbox(false);
                  }
                  void onLoadModels(nextH);
                }}
              >
                {installed.length === 0 ? (
                  <option value="">{t('notInstalled')}</option>
                ) : (
                  installed.map((h) => (
                    <option key={h.id} value={h.id}>
                      {h.label}
                    </option>
                  ))
                )}
              </select>
              {installed.length === 0 && (
                <div className="set-card-desc mt-4">{t('engineNoInstalled')}</div>
              )}
            </div>
            <div className="fld">
              <label htmlFor="fModel" dangerouslySetInnerHTML={{ __html: t('modelDefaultOptional') }} />
              <ModelPickerField
                id="fModel"
                title={t('model')}
                value={model}
                onChange={setModel}
                harness={harness}
                harnesses={settings?.harnesses}
                models={models}
                modelNames={modelNames}
                lang={lang}
                placeholder={t('inheritGlobalPh')}
                resolvedDefaultModel={defModel}
                onLoadModels={onLoadModels}
              />
            </div>
          </div>
          <div className="fld">
            <label htmlFor="fPermMode">{t('permMode')}</label>
            <select
              id="fPermMode"
              disabled={supportedModes.length <= 1}
              value={effectivePermMode}
              onChange={(e) => setPermMode(e.target.value as PermissionMode)}
            >
              {supportedModes.map((m) => (
                <option key={m} value={m}>
                  {t(`permMode_${m}`)}
                </option>
              ))}
            </select>
            <div className="set-card-desc mt-4">
              {supportedModes.length <= 1
                ? t('permModeUnsupported', { mode: t(`permMode_${supportedModes[0] || 'auto'}`) })
                : t(`permDesc_${effectivePermMode}`)}
            </div>
          </div>
          <div className="stack6">
            <label className={`perm self-start${!sandboxSupported ? ' disabled' : ''}`}>
              <input
                type="checkbox"
                id="fWorkspaceSandbox"
                checked={sandboxSupported && workspaceSandbox}
                disabled={!sandboxSupported || submitting}
                onChange={(e) => setWorkspaceSandbox(e.target.checked)}
              />
              <span>{t('botWorkspaceSandbox')}</span>
            </label>
            <div className="set-card-desc">
              {sandboxSupported ? t('botWorkspaceSandboxHint') : t('botWorkspaceSandboxUnsupported')}
            </div>
          </div>
          <div className="fld">
            <label dangerouslySetInnerHTML={{ __html: t('agentsAutoOptional') }} />
            <textarea
              id="fInst"
              placeholder={t('agentsCreatePh')}
              spellCheck={false}
              value={inst}
              onChange={(e) => setInst(e.target.value)}
            />
          </div>
          <div className="fld">
            <label>
              <span>{t('botAllowedProjects')}</span>
              <em>{formatAllowedProjectsSummary(projectsMode, allowedProjects, t)}</em>
            </label>
            <BotAllowedProjectsField
              mode={projectsMode}
              selectedIds={allowedProjects}
              projects={projects}
              lang={lang}
              disabled={submitting}
              onChangeMode={setProjectsMode}
              onChangeSelectedIds={setAllowedProjects}
            />
          </div>
          <label className="perm self-start">
            <input type="checkbox" id="fPrivate" checked={priv} onChange={(e) => setPriv(e.target.checked)} />
            <span>{t('privateSessionsLabel')}</span>
          </label>
          <div id="createErr" className="msg-err">
            {err}
          </div>
        </div>
        <div className="dlg-f">
          <button type="button" className="btn" onClick={onClose}>
            {t('cancel')}
          </button>
          <button type="submit" id="createSubmit" className="btn go" disabled={submitting}>
            {t('create')}
          </button>
        </div>
      </form>
    </div>
  );
};

export const CreateBotModal = React.memo(CreateBotModalInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});

interface ConfirmModalProps {
  options: ConfirmOptions | null;
  lang: ResolvedLang;
  onClose: () => void;
  onToast?: (msg: string) => void;
}

const ConfirmModalInner: React.FC<ConfirmModalProps> = ({ options, lang, onClose, onToast }) => {
  const t = (k: string) => translate(lang, k);
  const [running, setRunning] = useState(false);
  const lastOptsRef = useRef<ConfirmOptions | null>(null);
  if (options) lastOptsRef.current = options;
  const shown = options ?? lastOptsRef.current;

  const reportError = (err: unknown) => {
    if (err instanceof Error) {
      if (err.message !== 'unauthorized') {
        onToast?.(err.message || t('failed'));
      }
      return;
    }
    onToast?.(String(err || t('failed')));
  };

  return (
    <div
      id="confirmDlg"
      className={`dlg-wrap${options ? ' open' : ''}`}
      role="dialog"
      aria-modal="true"
      aria-labelledby="confirmTitle"
      aria-hidden={!options}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="dlg sm">
        <div className="dlg-h">
          <div>
            <h3 id="confirmTitle">{shown?.title || t('confirmAction')}</h3>
          </div>
        </div>
        <div className="dlg-b">
          <p id="confirmText">{shown?.text || ''}</p>
        </div>
        <div className="dlg-f">
          <button type="button" id="confirmCancel" className="btn" onClick={onClose}>
            {t('cancel')}
          </button>
          {shown?.altText && shown?.onAlt && (
            <button
              type="button"
              id="confirmAlt"
              className={`btn ${shown.altClass ?? ''}`.trim()}
              disabled={running}
              onClick={async () => {
                if (!options?.onAlt) return;
                const fn = options.onAlt;
                onClose();
                setRunning(true);
                try {
                  await fn();
                } catch (err) {
                  reportError(err);
                } finally {
                  setRunning(false);
                }
              }}
            >
              {shown.altText}
            </button>
          )}
          <button
            type="button"
            id="confirmOk"
            className={`btn ${shown?.okClass ?? 'bad'}`}
            disabled={running}
            onClick={async () => {
              if (!options) return;
              const fn = options.onOk;
              onClose();
              setRunning(true);
              try {
                await fn();
              } catch (err) {
                reportError(err);
              } finally {
                setRunning(false);
              }
            }}
          >
            {shown?.okText || t('ok')}
          </button>
        </div>
      </div>
    </div>
  );
};

export const ConfirmModal = React.memo(ConfirmModalInner, (prev, next) => {
  if (!prev.options && !next.options) return true;
  if (Boolean(prev.options) !== Boolean(next.options)) return false;
  return shallowPropsEqual(prev, next);
});

interface LoginModalProps {
  open: boolean;
  lang: ResolvedLang;
  onSuccess: () => Promise<void>;
}

const LoginModalInner: React.FC<LoginModalProps> = ({ open, lang, onSuccess }) => {
  const t = (k: string) => translate(lang, k);
  const [token, setToken] = useState('');
  const [err, setErr] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr('');
    try {
      await api('/api/login', { method: 'POST', body: { token } });
      setToken('');
      await onSuccess();
    } catch (error) {
      setErr(error instanceof Error ? error.message : String(error));
    }
  };

  return (
    <div
      id="loginDlg"
      className={`dlg-wrap${open ? ' open' : ''}`}
      role="dialog"
      aria-modal="true"
      aria-labelledby="loginDlgTitle"
      aria-hidden={!open}
    >
      <form id="loginForm" className="dlg sm" onSubmit={handleSubmit}>
        <div className="dlg-h">
          <div>
            <h3 id="loginDlgTitle">{t('tokenRequired')}</h3>
            <p>{t('tokenHint')}</p>
          </div>
        </div>
        <div className="dlg-b">
          <div className="fld">
            <input
              id="loginToken"
              aria-label={t('tokenRequired')}
              className="mono"
              type="password"
              placeholder="token"
              autoComplete="current-password"
              required
              value={token}
              onChange={(e) => setToken(e.target.value)}
            />
          </div>
          <div id="loginErr" className="msg-err">
            {err}
          </div>
        </div>
        <div className="dlg-f">
          <button type="submit" className="btn go">
            {t('enter')}
          </button>
        </div>
      </form>
    </div>
  );
};

export const LoginModal = React.memo(LoginModalInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
