import '../styles/features/panel-settings.css';
import React, { useEffect, useState } from 'react';
import type { BotPermissionModeValue, BotStatus, CreateBotRequest, ProjectSummary, ResolvedLang, SettingsData } from '../types';
import { createBot } from '../lib/apiExtra';
import { fetchProjects } from '../lib/apiProjects';
import { clampBotPermissionModeSelection, formatFollowGlobalSummary, harnessSupportsNativeSandbox, resolveDefaultModel, resolveGlobalPermissionMode, resolveHarnessPermissionModes } from '../lib/composerModel';
import { installedHarnesses } from '../lib/harnesses';
import { translate } from '../lib/i18n';
import { shallowPropsEqual } from '../lib/reactMemo';
import { BotAppearancePicker } from './BotAppearancePicker';
import { BotAvatar } from './BotAvatar';
import { ModelPickerField } from './ModelPickerField';
import { BotAllowedProjectsField, formatAllowedProjectsSummary, normalizeAllowedProjects, type AllowedProjectsMode } from './bot-detail/BotAllowedProjectsSection';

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

const CreateBotModalInner: React.FC<CreateBotModalProps> = ({ open, bots, settings, models, modelNames = EMPTY_MODEL_NAMES, lang, onClose, onCreated, onLoadModels }) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars); const [name, setName] = useState(''); const [id, setId] = useState(''); const [idTouched, setIdTouched] = useState(false); const [tag, setTag] = useState(''); const [desc, setDesc] = useState(''); const [avatar, setAvatar] = useState(''); const [color, setColor] = useState(''); const [harness, setHarness] = useState(''); const [model, setModel] = useState(''); const [permMode, setPermMode] = useState<BotPermissionModeValue>(''); const [workspaceSandbox, setWorkspaceSandbox] = useState(false); const [inst, setInst] = useState(''); const [priv, setPriv] = useState(false); const [projects, setProjects] = useState<ProjectSummary[]>([]); const [projectsMode, setProjectsMode] = useState<AllowedProjectsMode>('all'); const [allowedProjects, setAllowedProjects] = useState<string[]>([]); const [err, setErr] = useState(''); const [submitting, setSubmitting] = useState(false); const installed = installedHarnesses(settings);
  useEffect(() => { if (!open) return; const preferred = settings?.defaultHarness || ''; const defaultH = preferred && installed.some((h) => h.id === preferred) ? preferred : installed[0]?.id || ''; setName(''); setId(''); setIdTouched(false); setTag(''); setDesc(''); setAvatar(''); setColor(''); setHarness(''); setModel(''); setPermMode(''); setWorkspaceSandbox(false); setInst(''); setPriv(false); setProjectsMode('all'); setAllowedProjects([]); setErr(''); if (defaultH) void onLoadModels(defaultH); void fetchProjects() .then((list) => setProjects(list)) .catch(() => setProjects([])); }, [open]); const installedIdsKey = installed.map((h) => h.id).join(','); useEffect(() => { if (!open || installed.length === 0) return; if (harness && !installed.some((h) => h.id === harness)) { setHarness(''); setModel(''); } const preferred = settings?.defaultHarness || ''; const defaultH = preferred && installed.some((h) => h.id === preferred) ? preferred : installed[0]?.id || ''; const effH = harness && installed.some((h) => h.id === harness) ? harness : defaultH; const defaultModes = resolveHarnessPermissionModes(effH, installed); setPermMode((cur) => clampBotPermissionModeSelection(cur, defaultModes)); setErr((prev) => (prev === t('engineNoInstalled') ? '' : prev)); if (effH) void onLoadModels(effH); }, [open, installedIdsKey, settings?.defaultHarness, harness]); const effectiveHarness = harness || settings?.defaultHarness || installed[0]?.id || ''; const selectedHarness = installed.find((h) => h.id === effectiveHarness); const defModel = settings?.defaultModels?.[effectiveHarness]?.trim() || resolveDefaultModel((settings?.defaultModel || '').trim(), effectiveHarness, settings?.defaultHarness || '') || selectedHarness?.defaultModel || ''; const globalFollowSummary = formatFollowGlobalSummary(settings, models, modelNames, t); const supportedModes = resolveHarnessPermissionModes(effectiveHarness, installed); const selectedPermMode = clampBotPermissionModeSelection(permMode, supportedModes); const globalPermMode = resolveGlobalPermissionMode(settings, supportedModes); const effectivePermMode = selectedPermMode || globalPermMode; const sandboxSupported = harnessSupportsNativeSandbox(effectiveHarness, settings?.harnesses ?? installed);
  const handleSubmit = async (e: React.FormEvent) => { e.preventDefault(); if (installed.length === 0 || (harness && !installed.some((h) => h.id === harness))) { setErr(t('engineNoInstalled')); return; } setSubmitting(true); setErr(''); try { const normalizedAllowed = projectsMode === 'selected' ? normalizeAllowedProjects(allowedProjects) : []; const req: CreateBotRequest = { id: id.trim(), name: name.trim(), tag: tag.trim() || undefined, description: desc.trim(), avatar, color, harness: harness.trim(), model: model.trim(), permissionMode: supportedModes.length <= 1 ? '' : selectedPermMode, workspaceSandbox: sandboxSupported ? workspaceSandbox : false, instructions: inst.trim(), privateSessions: priv }; if (normalizedAllowed.length > 0) { req.allowedProjects = normalizedAllowed; } const st = await createBot(req); await onCreated(st); } catch (error) { setErr(error instanceof Error ? error.message : String(error)); } finally { setSubmitting(false); } };
  return (
    <div id="createDlg" className={`dlg-wrap${open ? ' open' : ''}`} role="dialog" aria-modal="true" aria-labelledby="createDlgTitle" aria-hidden={!open} onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <form id="createForm" className="dlg" autoComplete="off" onSubmit={handleSubmit}>
        <div className="dlg-h"><div id="cAv"><BotAvatar id={id || 'new'} bots={bots} avatar={avatar} color={color} /></div><div><h3 id="createDlgTitle">{t('newBot')}</h3><p>{t('newBotSub')}</p></div></div>
        <div className="dlg-b">
          <div className="two"><div className="fld"><label htmlFor="fName">{t('name')}</label><input id="fName" placeholder="Nix · Infra" required value={name} onChange={(e) => { const v = e.target.value; setName(v); if (!idTouched) { setId(v .trim() .toLowerCase() .replace(/[^a-z0-9_-]+/g, '-') .replace(/^-+|-+$/g, '')); } }} /></div><div className="fld"><label> ID <em>a-z 0-9 - _</em></label><input id="fId" className="mono" placeholder="nix" pattern="[A-Za-z0-9_-]+" required spellCheck={false} value={id} onChange={(e) => { setIdTouched(true); setId(e.target.value); }} /></div></div>
          <div className="two"><div className="fld"><label htmlFor="fTag">{t('botTag')}</label><input id="fTag" maxLength={16} placeholder={t('botTagPh')} value={tag} onChange={(e) => setTag(e.target.value.replace(/[\r\n\t]+/g, ' '))} /></div><div className="fld"><label htmlFor="fDesc" dangerouslySetInnerHTML={{ __html: t('descOptional') }} /><input id="fDesc" placeholder={t('descPh')} value={desc} onChange={(e) => setDesc(e.target.value)} /></div></div>
          <BotAppearancePicker botId={id || 'new'} bots={bots} avatar={avatar} color={color} lang={lang} onAvatarChange={setAvatar} onColorChange={setColor} />
          <div className="fld">
            <label htmlFor="fModel" dangerouslySetInnerHTML={{ __html: t('modelDefaultOptional') }} />
            <ModelPickerField
              id="fModel"
              title={t('model')}
              value={model}
              harness={harness}
              harnesses={settings?.harnesses}
              settings={settings}
              models={models}
              modelNames={modelNames}
              lang={lang}
              placeholder={t('inheritGlobalPh')}
              resolvedDefaultModel={defModel}
              allowFollowParent
              followParentLabel={t('followGlobalDefault')}
              followParentSub={globalFollowSummary}
              disabled={installed.length === 0}
              onChangeHarnessModel={(nextH, nextM) => {
                const resolvedNextH = nextH || settings?.defaultHarness || installed[0]?.id || '';
                setHarness(nextH);
                setModel(nextM);
                if (resolvedNextH !== effectiveHarness) {
                  const nextModes = resolveHarnessPermissionModes(resolvedNextH, installed);
                  setPermMode((cur) => clampBotPermissionModeSelection(cur, nextModes));
                  if (!harnessSupportsNativeSandbox(resolvedNextH, settings?.harnesses ?? installed)) {
                    setWorkspaceSandbox(false);
                  }
                  if (resolvedNextH) void onLoadModels(resolvedNextH);
                }
              }}
              onLoadModels={onLoadModels}
            />
            {installed.length === 0 ? (
              <div className="set-card-desc mt-4">{t('engineNoInstalled')}</div>
            ) : (
              !harness && !model.trim() && (
                <div className="set-card-desc mt-4">{t('followGlobalHarnessModelHint')}</div>
              )
            )}
          </div>
          <div className="fld"><label htmlFor="fPermMode">{t('permMode')}</label><select id="fPermMode" disabled={supportedModes.length <= 1} value={supportedModes.length <= 1 ? (supportedModes[0] || 'auto') : selectedPermMode} onChange={(e) => setPermMode(e.target.value as BotPermissionModeValue)}>{supportedModes.length > 1 && (<option value="">{t('permModeFollowGlobal', { mode: t(`permMode_${globalPermMode}`) })}</option>)}{supportedModes.map((m) => (<option key={m} value={m}>{t(`permMode_${m}`)}</option>))}</select><div className="set-card-desc mt-4">{supportedModes.length <= 1 ? t('permModeUnsupported', { mode: t(`permMode_${supportedModes[0] || 'auto'}`) }) : t(`permDesc_${effectivePermMode}`)}</div></div>
          <div className="stack6"><label className={`perm self-start${!sandboxSupported ? ' disabled' : ''}`}><input type="checkbox" id="fWorkspaceSandbox" checked={sandboxSupported && workspaceSandbox} disabled={!sandboxSupported || submitting} onChange={(e) => setWorkspaceSandbox(e.target.checked)} /><span>{t('botWorkspaceSandbox')}</span></label><div className="set-card-desc">{sandboxSupported ? t('botWorkspaceSandboxHint') : t('botWorkspaceSandboxUnsupported')}</div></div>
          <div className="fld"><label dangerouslySetInnerHTML={{ __html: t('agentsAutoOptional') }} /><textarea id="fInst" placeholder={t('agentsCreatePh')} spellCheck={false} value={inst} onChange={(e) => setInst(e.target.value)} /></div>
          <div className="fld"><label><span>{t('botAllowedProjects')}</span><em>{formatAllowedProjectsSummary(projectsMode, allowedProjects, t)}</em></label><BotAllowedProjectsField mode={projectsMode} selectedIds={allowedProjects} projects={projects} lang={lang} disabled={submitting} onChangeMode={setProjectsMode} onChangeSelectedIds={setAllowedProjects} /></div>
          <label className="perm self-start"><input type="checkbox" id="fPrivate" checked={priv} onChange={(e) => setPriv(e.target.checked)} /><span>{t('privateSessionsLabel')}</span></label>
          <div id="createErr" className="msg-err">{err}</div>
        </div>
        <div className="dlg-f"><button type="button" className="btn" onClick={onClose}>{t('cancel')}</button><button type="submit" id="createSubmit" className="btn go" disabled={submitting}>{t('create')}</button></div>
      </form>
    </div>
  );
};

export const CreateBotModal = React.memo(CreateBotModalInner, (prev, next) => {
  if (!prev.open && !next.open) return true;
  if (prev.open !== next.open) return false;
  return shallowPropsEqual(prev, next);
});
