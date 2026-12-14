import React, { useEffect, useState } from 'react';
import type {
  BotDetail,
  DesktopTarget,
  PermissionMode,
  ProjectSummary,
  ResolvedLang,
  SettingsData,
} from '../../types';
import {
  clampPermissionMode,
  harnessSupportsNativeSandbox,
  resolveDefaultModel,
  resolveHarnessPermissionModes,
} from '../../lib/composerModel';
import { harnessSelectionLabel, installedHarnesses as getInstalledHarnesses } from '../../lib/harnesses';
import { translate } from '../../lib/i18n';
import { ModelPickerField } from '../ModelPickerField';

interface BotTechDetailsSectionProps {
  open: boolean;
  detail: BotDetail;
  settings: SettingsData | null;
  models: Record<string, string[]>;
  modelNames?: Record<string, Record<string, string>>;
  desktopTargets: DesktopTarget[];
  projects: ProjectSummary[];
  editHarness: string;
  editModel: string;
  editDesktopTarget: string;
  editProjectTarget: string;
  editBrowserMode: string;
  editPermissionMode: PermissionMode;
  editWorkspaceSandbox: boolean;
  editRecentMessages: string;
  editPrivate: boolean;
  editInst: string;
  canBindDesktop: boolean;
  canIsolateBrowser: boolean;
  lang: ResolvedLang;
  onChangeHarness: (v: string) => void;
  onChangeModel: (v: string) => void;
  onChangeDesktopTarget: (v: string) => void;
  onChangeProjectTarget: (v: string) => void;
  onChangeBrowserMode: (v: string) => void;
  onChangePermissionMode: (v: PermissionMode) => void;
  onChangeWorkspaceSandbox: (v: boolean) => void;
  onChangeRecentMessages: (v: string) => void;
  onChangePrivate: (v: boolean) => void;
  onChangeInst: (v: string) => void;
  onLoadModels: (harness: string, force?: boolean) => Promise<unknown>;
  onOpenFiles?: (botId: string) => void;
}

export const BotTechDetailsSection: React.FC<BotTechDetailsSectionProps> = ({
  open,
  detail,
  settings,
  models,
  modelNames = {},
  desktopTargets,
  projects,
  editHarness,
  editModel,
  editDesktopTarget,
  editProjectTarget,
  editBrowserMode,
  editPermissionMode,
  editWorkspaceSandbox,
  editRecentMessages,
  editPrivate,
  editInst,
  canBindDesktop,
  canIsolateBrowser,
  lang,
  onChangeHarness,
  onChangeModel,
  onChangeDesktopTarget,
  onChangeProjectTarget,
  onChangeBrowserMode,
  onChangePermissionMode,
  onChangeWorkspaceSandbox,
  onChangeRecentMessages,
  onChangePrivate,
  onChangeInst,
  onLoadModels,
  onOpenFiles,
}) => {
  const t = (k: string, vars?: Record<string, string | number>) => translate(lang, k, vars);
  const [techOpen, setTechOpen] = useState(false);

  useEffect(() => {
    if (open && detail.id) {
      setTechOpen(false);
    }
  }, [open, detail.id]);

  const installed = getInstalledHarnesses(settings);

  return (
    <details
      id="pTechDetails"
      className="p-tech"
      open={techOpen}
      onToggle={(e) => setTechOpen(e.currentTarget.open)}
    >
      <summary>
        <span>{t('techDetails')}</span>
        <svg
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="m9 18 6-6-6-6" />
        </svg>
      </summary>
      <div className="p-tech-body">
        <dl className="kv">
          <div>
            <dt>ID</dt>
            <dd id="pId">{detail.id}</dd>
          </div>
          <div>
            <dt>Session</dt>
            <dd id="pSession">{detail.session?.sessionId || '—'}</dd>
          </div>
          <div>
            <dt>{t('archivedSessions')}</dt>
            <dd id="pArchived">
              {t('archivedCount', { n: detail.archivedSessions || 0 }) +
                (detail.privateSessions ? t('privateTag') : '')}
            </dd>
          </div>
          <div>
            <dt>Workspace</dt>
            <dd id="pWs">
              {onOpenFiles ? (
                <button
                  type="button"
                  className="ws-link-btn"
                  onClick={() => onOpenFiles(detail.id)}
                  title={t('workspaceFiles')}
                >
                  <span>{detail.workspace}</span>
                </button>
              ) : (
                detail.workspace
              )}
            </dd>
          </div>
        </dl>
        <div className="stack6 mt-10">
          <div className="fld">
            <label htmlFor="peHarness">{t('statHarness')}</label>
            <select
              id="peHarness"
              value={editHarness}
              disabled={installed.length === 0}
              onChange={(e) => {
                const nextH = e.target.value;
                if (nextH === editHarness) return;
                onChangeHarness(nextH);
                onChangeModel('');
                const nextSupported = resolveHarnessPermissionModes(nextH, settings?.harnesses);
                const nextMode = clampPermissionMode(editPermissionMode, nextSupported);
                if (nextMode !== editPermissionMode) {
                  onChangePermissionMode(nextMode);
                }
                if (!harnessSupportsNativeSandbox(nextH, settings?.harnesses) && editWorkspaceSandbox) {
                  onChangeWorkspaceSandbox(false);
                }
                void onLoadModels(nextH);
              }}
            >
              {installed.length === 0 ? (
                <option value={editHarness}>
                  {editHarness ? harnessSelectionLabel(editHarness, settings, t('notInstalled')) : t('notInstalled')}
                </option>
              ) : (
                <>
                  {editHarness && !installed.some((h) => h.id === editHarness) && (
                    <option value={editHarness} disabled>
                      {harnessSelectionLabel(editHarness, settings, t('notInstalled'))}
                    </option>
                  )}
                  {installed.map((h) => (
                    <option key={h.id} value={h.id}>
                      {h.label}
                    </option>
                  ))}
                </>
              )}
            </select>
          </div>
          <div className="fld">
            <label htmlFor="peModel">{t('model')}</label>
            {(() => {
              const per = settings?.defaultModels?.[editHarness]?.trim() || '';
              const def = per || resolveDefaultModel((settings?.defaultModel || '').trim(), editHarness, settings?.defaultHarness || '');
              return (
                <ModelPickerField
                  id="peModel"
                  title={t('model')}
                  value={editModel}
                  onChange={onChangeModel}
                  harness={editHarness}
                  harnesses={settings?.harnesses}
                  models={models}
                  modelNames={modelNames}
                  lang={lang}
                  placeholder={t('inheritGlobalPh')}
                  resolvedDefaultModel={def}
                  onLoadModels={onLoadModels}
                />
              );
            })()}
          </div>
        </div>
        {(() => {
          const seenProj = new Set<string>(['']);
          const projOpts: Array<{ value: string; label: string }> = [
            { value: '', label: t('botProjectTargetNone') },
          ];
          for (const proj of projects) {
            const pid = proj.config.id;
            const pname = proj.config.name || pid;
            if (!seenProj.has(pid)) {
              seenProj.add(pid);
              projOpts.push({ value: pid, label: pname });
            }
            for (const m of proj.mounts || []) {
              const val = `${pid}@${m.nodeId}`;
              if (!seenProj.has(val)) {
                seenProj.add(val);
                projOpts.push({ value: val, label: `${pname} @ ${m.nodeName || m.nodeId}` });
              }
            }
          }
          if (editProjectTarget && !seenProj.has(editProjectTarget)) {
            projOpts.push({
              value: editProjectTarget,
              label: t('botProjectTargetMissing', { target: editProjectTarget }),
            });
          }
          return (
            <div className="fld mt-10">
              <label htmlFor="peProjectTarget">{t('botProjectTarget')}</label>
              <select
                id="peProjectTarget"
                value={editProjectTarget}
                onChange={(e) => onChangeProjectTarget(e.target.value)}
              >
                {projOpts.map((opt) => (
                  <option key={opt.value || '_none'} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
              <div className="set-card-desc mt-4">{t('botProjectTargetHint')}</div>
            </div>
          );
        })()}
        {(() => {
          const seenOpts = new Set<string>(['', 'local']);
          const localEntry = desktopTargets.find((tr) => tr.id === 'local');
          const localRawName = (localEntry?.name || '').trim();
          const localLabel =
            localRawName && localRawName !== 'This Device' ? localRawName : t('localDesktopName');
          const screenOpts: Array<{ value: string; label: string }> = [
            { value: '', label: t('deskBindDefault') },
            { value: 'local', label: localLabel },
          ];
          if (localEntry?.virtualSupported) {
            const vId = `virtual:${detail.id}`;
            seenOpts.add(vId);
            screenOpts.push({ value: vId, label: t('deskBindLocalVirtual') });
          }
          for (const tr of desktopTargets) {
            if (tr.id === 'local') continue;
            if (!seenOpts.has(tr.id)) {
              seenOpts.add(tr.id);
              screenOpts.push({ value: tr.id, label: tr.name || tr.id });
            }
            if (!tr.virtual && tr.virtualSupported) {
              const rvId = `${tr.id}:virtual:${detail.id}`;
              if (!seenOpts.has(rvId)) {
                seenOpts.add(rvId);
                screenOpts.push({
                  value: rvId,
                  label: t('deskBindRemoteVirtual', { name: tr.name || tr.id }),
                });
              }
            }
          }
          if (editDesktopTarget && !seenOpts.has(editDesktopTarget)) {
            screenOpts.push({
              value: editDesktopTarget,
              label: t('deskBindOfflineTag', { id: editDesktopTarget }),
            });
          }
          if (!canBindDesktop && !canIsolateBrowser) return null;
          return (
            <div className="stack6 mt-10">
              {canBindDesktop && (
                <div className="fld">
                  <label htmlFor="peDesktopTarget">{t('botDesktopTarget')}</label>
                  <select
                    id="peDesktopTarget"
                    value={editDesktopTarget}
                    onChange={(e) => onChangeDesktopTarget(e.target.value)}
                  >
                    {screenOpts.map((opt) => (
                      <option key={opt.value || '_default'} value={opt.value}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                </div>
              )}
              {canIsolateBrowser && (
                <div className="fld">
                  <label htmlFor="peBrowserMode">{t('botBrowserMode')}</label>
                  <select
                    id="peBrowserMode"
                    value={editBrowserMode}
                    onChange={(e) => onChangeBrowserMode(e.target.value)}
                  >
                    <option value="">{t('browserModeAuto')}</option>
                    <option value="isolated">{t('browserModeIsolated')}</option>
                    <option value="attach">{t('browserModeAttach')}</option>
                  </select>
                </div>
              )}
              {(() => {
                const supported = resolveHarnessPermissionModes(editHarness, settings?.harnesses);
                const activeVal = clampPermissionMode(editPermissionMode, supported);
                return (
                  <div className="fld">
                    <label htmlFor="pePermissionMode">{t('permMode')}</label>
                    <select
                      id="pePermissionMode"
                      disabled={supported.length <= 1}
                      value={activeVal}
                      onChange={(e) => onChangePermissionMode(e.target.value as PermissionMode)}
                    >
                      {supported.map((m) => (
                        <option key={m} value={m}>
                          {t(`permMode_${m}`)}
                        </option>
                      ))}
                    </select>
                    <div className="set-card-desc mt-4">
                      {supported.length <= 1
                        ? t('permModeUnsupported', { mode: t(`permMode_${supported[0] || 'auto'}`) })
                        : t(`permDesc_${activeVal}`)}
                    </div>
                  </div>
                );
              })()}
            </div>
          );
        })()}
        <div className="fld mt-10">
          <label htmlFor="peRecentMessages">{t('botRecentMessages')}</label>
          <input
            id="peRecentMessages"
            type="number"
            min={0}
            max={100}
            className="mono"
            placeholder={t('botRecentMessagesPh', {
              n: settings?.sessionContext?.recentMessages ?? 16,
            })}
            value={editRecentMessages}
            onChange={(e) => onChangeRecentMessages(e.target.value)}
          />
          <div className="set-card-desc mt-4">{t('botRecentMessagesHint')}</div>
        </div>
        {(() => {
          const sandboxSupported = harnessSupportsNativeSandbox(editHarness, settings?.harnesses);
          return (
            <div className="stack6 mt-10">
              <label className={`perm self-start${!sandboxSupported ? ' disabled' : ''}`}>
                <input
                  type="checkbox"
                  id="peWorkspaceSandbox"
                  checked={sandboxSupported && editWorkspaceSandbox}
                  disabled={!sandboxSupported}
                  onChange={(e) => onChangeWorkspaceSandbox(e.target.checked)}
                />
                <span>{t('botWorkspaceSandbox')}</span>
              </label>
              <div className="set-card-desc">
                {sandboxSupported
                  ? t('botWorkspaceSandboxHint')
                  : t('botWorkspaceSandboxUnsupported')}
              </div>
            </div>
          );
        })()}
        <label className="perm self-start mt-10">
          <input
            type="checkbox"
            id="pePrivate"
            checked={editPrivate}
            onChange={(e) => onChangePrivate(e.target.checked)}
          />
          <span>{t('privateSessionsLabel')}</span>
        </label>
        <div className="sec">AGENTS.md</div>
        <textarea
          id="pInst"
          className="agents p-agents-in"
          rows={10}
          spellCheck={false}
          placeholder={t('agentsPh')}
          value={editInst}
          onChange={(e) => onChangeInst(e.target.value)}
        />
      </div>
    </details>
  );
};
