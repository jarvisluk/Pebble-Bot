import '../../styles/features/projects.css';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  ConfirmOptions,
  NodeInfo,
  ResolvedLang,
  VaultConflictAction,
  VaultDedupMergeResponse,
  VaultDuplicateDetectedPayload,
  VaultExportFormat,
  VaultImportConflictPolicy,
  VaultImportFormat,
  VaultImportPreviewItem,
  VaultImportResult,
  VaultImportSource,
  VaultInstallAgentResult,
  VaultItemSummary,
  VaultOTPType,
  VaultRevealedItem,
  VaultStatus,
  VaultUpsertInput,
} from '../../types';
import { APIError } from '../../lib/api';
import { createVaultItemWithDedup, deleteVaultItem, exportVaultItems, fetchVaultItemsWithMeta, fetchVaultOTP, fetchVaultStatus, importVaultItems, installVaultExternalAgent, revealVaultItem, updateVaultConfig, updateVaultItem } from '../../lib/apiVault';
import { translate } from '../../lib/i18n';
import { canSelectForManualMerge, formatVaultFieldLabel, formatVaultMatchReason, parseVaultDuplicateError } from '../../lib/vaultDedup';
import { buildVaultSearchIndex, filterVaultSearchEntries, type VaultFilterKind } from '../../lib/vaultSearch';
import { VaultDedupWizardModal } from './VaultDedupWizardModal';
import { VaultMergeCompareDialog } from './VaultMergeCompareDialog';

export interface VaultTabProps {
  active: boolean;
  vaultRefreshSeq?: number;
  selfHostId?: string;
  nodes: NodeInfo[];
  lang: ResolvedLang;
  onToast: (msg: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
}

type VaultSubTab = 'credentials' | 'bridge';
type FilterKind = VaultFilterKind;
type FormCategory = 'website_login' | 'passkey' | 'ssh_key' | 'os_password' | 'api_env' | 'personal_info';

interface CustomFieldDraft {
  id: string;
  key: string;
  value: string;
}

const CUSTOM_FIELD_PRESET_KEYS = [
  'vaultCustomFieldPresetFullName',
  'vaultCustomFieldPresetPhone',
  'vaultCustomFieldPresetEmail',
  'vaultCustomFieldPresetIdNumber',
  'vaultCustomFieldPresetBirthDate',
  'vaultCustomFieldPresetAddress',
] as const;

let customFieldDraftSeq = 1;
function newCustomFieldDraft(key = '', value = ''): CustomFieldDraft {
  customFieldDraftSeq += 1;
  return { id: `cf_${customFieldDraftSeq}`, key, value };
}

function customFieldsToDrafts(fields?: Record<string, string>): CustomFieldDraft[] {
  if (!fields) return [newCustomFieldDraft()];
  const keys = Object.keys(fields).sort();
  if (keys.length === 0) return [newCustomFieldDraft()];
  return keys.map((k) => newCustomFieldDraft(k, fields[k] ?? ''));
}

function draftsToCustomFields(drafts: CustomFieldDraft[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const row of drafts) {
    const k = row.key.trim();
    if (!k) continue;
    out[k] = row.value.trim();
  }
  return out;
}

function parseVaultSubFromHash(hash: string): VaultSubTab | null {
  const qIdx = hash.indexOf('?');
  if (qIdx < 0) return null;
  const params = new URLSearchParams(hash.slice(qIdx + 1));
  const raw = (params.get('sub') || '').trim().toLowerCase();
  if (raw === 'credentials' || raw === 'bridge') return raw;
  return null;
}

function parseEnvLines(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const rawLine of text.split(/\r?\n/)) {
    let line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    if (line.startsWith('export ')) line = line.slice(7).trim();
    const eq = line.indexOf('=');
    if (eq <= 0) continue;
    const key = line.slice(0, eq).trim();
    let val = line.slice(eq + 1).trim();
    if (
      val.length >= 2 &&
      ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'")))
    ) {
      val = val.slice(1, -1);
    }
    if (key) out[key] = val;
  }
  return out;
}

function formatEnvLines(env?: Record<string, string>): string {
  if (!env) return '';
  return Object.keys(env)
    .sort()
    .map((k) => `${k}=${env[k]}`)
    .join('\n');
}

function parseRecoveryLines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

function formatPasskeyAlg(alg?: number): string {
  if (alg === -8) return 'EdDSA';
  if (alg === -257) return 'RS256';
  return 'ES256';
}

function downloadBlobText(filename: string, mimeType: string, content: string): void {
  const blob = new Blob([content], { type: mimeType || 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => URL.revokeObjectURL(url), 2000);
}

export const VaultTab: React.FC<VaultTabProps> = ({
  active,
  vaultRefreshSeq = 0,
  selfHostId = '',
  nodes,
  lang,
  onToast,
  onConfirm,
}) => {
  const t = useCallback((k: string, vars?: Record<string, string | number>) => translate(lang, k, vars), [lang]);

  const [subTab, setSubTab] = useState<VaultSubTab>(() => {
    if (typeof window !== 'undefined') {
      return parseVaultSubFromHash(window.location.hash) || 'credentials';
    }
    return 'credentials';
  });
  const [status, setStatus] = useState<VaultStatus | null>(null);
  const [items, setItems] = useState<VaultItemSummary[]>([]);
  const [protectedItemIds, setProtectedItemIds] = useState<Record<string, string>>({});
  const [boundRefCounts, setBoundRefCounts] = useState<Record<string, number>>({});
  const [loading, setLoading] = useState(false);
  const [dedupWizardOpen, setDedupWizardOpen] = useState(false);
  const [selectMode, setSelectMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [manualMergeOpen, setManualMergeOpen] = useState(false);
  const [createDupConflict, setCreateDupConflict] = useState<VaultDuplicateDetectedPayload | null>(null);
  const [pendingCreateInput, setPendingCreateInput] = useState<VaultUpsertInput | null>(null);
  const [filter, setFilter] = useState<FilterKind>('all');
  const [query, setQuery] = useState('');
  const [revealedMap, setRevealedMap] = useState<Record<string, VaultRevealedItem>>({});
  const [revealingId, setRevealingId] = useState<string | null>(null);
  const [advancingOtpId, setAdvancingOtpId] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const [agentInstallInfo, setAgentInstallInfo] = useState<VaultInstallAgentResult | null>(null);
  const [installingAgent, setInstallingAgent] = useState(false);

  const [editorOpen, setEditorOpen] = useState(false);
  const [editingItem, setEditingItem] = useState<VaultItemSummary | null>(null);
  const [formCategory, setFormCategory] = useState<FormCategory>('website_login');
  const [formTitle, setFormTitle] = useState('');
  const [formUrl, setFormUrl] = useState('');
  const [formUsername, setFormUsername] = useState('');
  const [formPassword, setFormPassword] = useState('');
  const [formTotp, setFormTotp] = useState('');
  const [formOtpType, setFormOtpType] = useState<VaultOTPType>('totp');
  const [formRecoveryText, setFormRecoveryText] = useState('');
  const [formPasskeyRpId, setFormPasskeyRpId] = useState('');
  const [formPasskeyRpName, setFormPasskeyRpName] = useState('');
  const [formPasskeyAlg, setFormPasskeyAlg] = useState<number>(-7);
  const [formPasskeyGen, setFormPasskeyGen] = useState(true);
  const [formPasskeyPriv, setFormPasskeyPriv] = useState('');
  const [formEnvText, setFormEnvText] = useState('');
  const [formCustomFields, setFormCustomFields] = useState<CustomFieldDraft[]>(() => [newCustomFieldDraft()]);
  const [formSshGen, setFormSshGen] = useState(true);
  const [formPrivateKey, setFormPrivateKey] = useState('');
  const [formPassphrase, setFormPassphrase] = useState('');
  const [formSshHost, setFormSshHost] = useState('');
  const [formSshPort, setFormSshPort] = useState('22');
  const [formTargetNode, setFormTargetNode] = useState('');
  const [formNote, setFormNote] = useState('');
  const [formAutoApprove, setFormAutoApprove] = useState(true);
  const [formSaving, setFormSaving] = useState(false);
  const [formErr, setFormErr] = useState('');

  const [importOpen, setImportOpen] = useState(false);
  const [importFormat, setImportFormat] = useState<VaultImportFormat>('auto');
  const [importSource, setImportSource] = useState<VaultImportSource>('auto');
  const [importContent, setImportContent] = useState('');
  const [importFilename, setImportFilename] = useState('');
  const [importPassphrase, setImportPassphrase] = useState('');
  const [importDotEnvMode, setImportDotEnvMode] = useState<'group' | 'split'>('split');
  const [importTitle, setImportTitle] = useState('');
  const [importConflict, setImportConflict] = useState<VaultImportConflictPolicy>('merge');
  const [importRequireConfirm, setImportRequireConfirm] = useState(true);
  const [importPreview, setImportPreview] = useState<VaultImportResult | null>(null);
  const [importBusy, setImportBusy] = useState(false);
  const [importErr, setImportErr] = useState('');
  const importFileRef = useRef<HTMLInputElement | null>(null);

  const [exportOpen, setExportOpen] = useState(false);
  const [exportFormat, setExportFormat] = useState<VaultExportFormat>('pebble_vault');
  const [exportMode, setExportMode] = useState<'cluster_kem' | 'passphrase' | 'plain'>('cluster_kem');
  const [exportPassphrase, setExportPassphrase] = useState('');
  const [exportBusy, setExportBusy] = useState(false);
  const [exportErr, setExportErr] = useState('');

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const syncFromHash = () => {
      const parsed = parseVaultSubFromHash(window.location.hash);
      if (parsed) setSubTab(parsed);
    };
    syncFromHash();
    window.addEventListener('hashchange', syncFromHash);
    return () => window.removeEventListener('hashchange', syncFromHash);
  }, []);

  const reloadVault = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const [st, listRes] = await Promise.all([fetchVaultStatus(), fetchVaultItemsWithMeta()]);
        setStatus(st);
        setItems(listRes.items);
        setProtectedItemIds(listRes.protectedItemIds);
        setBoundRefCounts(listRes.boundRefCounts);
        setSelectedIds((prev) => {
          if (prev.length === 0) return prev;
          const valid = new Set(listRes.items.map((it) => it.id));
          const next = prev.filter((id) => valid.has(id));
          return next.length === prev.length ? prev : next;
        });
      } catch (e) {
        if (!silent && e instanceof Error && e.message !== 'unauthorized') {
          onToast(e.message);
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [onToast]
  );

  useEffect(() => {
    if (!active) return;
    void reloadVault(false);
  }, [active, vaultRefreshSeq, reloadVault]);

  const hasRevealedTotp = useMemo(
    () =>
      Object.values(revealedMap).some(
        (r) => Boolean(r.item.hasTotp) && (r.otpType || r.item.otpType || 'totp') !== 'hotp'
      ),
    [revealedMap]
  );

  const revealedMapRef = useRef(revealedMap);
  revealedMapRef.current = revealedMap;

  useEffect(() => {
    if (!active || !hasRevealedTotp) return;
    const pollTotp = () => {
      if (document.hidden) return;
      const snapshot = revealedMapRef.current;
      for (const id of Object.keys(snapshot)) {
        const cur = snapshot[id];
        if (!cur?.item.hasTotp || (cur.otpType || cur.item.otpType || 'totp') === 'hotp') continue;
        void revealVaultItem(id)
          .then((fresh) => {
            setRevealedMap((prev) => (prev[id] ? { ...prev, [id]: fresh } : prev));
          })
          .catch(() => {});
      }
    };
    const timer = window.setInterval(pollTotp, 5000);
    document.addEventListener('visibilitychange', pollTotp);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', pollTotp);
    };
  }, [active, hasRevealedTotp]);

  const searchIndex = useMemo(() => buildVaultSearchIndex(items), [items]);
  const filteredItems = useMemo(
    () => filterVaultSearchEntries(searchIndex, filter, query),
    [searchIndex, filter, query]
  );
  const selectedItems = useMemo(() => {
    if (selectedIds.length === 0) return [];
    const byId = new Map(items.map((it) => [it.id, it]));
    return selectedIds.map((id) => byId.get(id)).filter((it): it is VaultItemSummary => Boolean(it));
  }, [items, selectedIds]);
  const selectedIdSet = useMemo(() => new Set(selectedIds), [selectedIds]);

  const toggleSelectItem = (item: VaultItemSummary) => {
    setSelectedIds((prev) => {
      if (prev.includes(item.id)) {
        return prev.filter((id) => id !== item.id);
      }
      const curSelected = prev
        .map((id) => items.find((it) => it.id === id))
        .filter((it): it is VaultItemSummary => Boolean(it));
      const check = canSelectForManualMerge(item, curSelected, protectedItemIds);
      if (!check.allowed) return prev;
      return [...prev, item.id];
    });
  };

  const notifyMergeToast = useCallback(
    (res: VaultDedupMergeResponse) => {
      const refs = res.refMigrations?.totalRefs || 0;
      const key = res.sshConfigSynced ? 'vaultDedupMergeSuccessSshToast' : 'vaultDedupMergeSuccessToast';
      onToast(
        t(key, {
          groups: res.mergedGroups,
          removed: res.eliminatedItems,
          refs,
        })
      );
    },
    [onToast, t]
  );

  const deviceOptions = useMemo(() => {
    const opts: Array<{ id: string; label: string }> = [];
    const seen = new Set<string>();
    if (selfHostId) {
      seen.add(selfHostId);
      opts.push({ id: selfHostId, label: selfHostId });
    }
    for (const n of nodes) {
      if (!seen.has(n.id)) {
        seen.add(n.id);
        opts.push({ id: n.id, label: n.name || n.id });
      }
    }
    return opts;
  }, [nodes, selfHostId]);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const copyText = async (val: string, key?: string) => {
    if (!val) return;
    try {
      await navigator.clipboard.writeText(val);
      if (key) {
        setCopiedKey(key);
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = window.setTimeout(() => {
          copyTimerRef.current = null;
          setCopiedKey((cur) => (cur === key ? null : cur));
        }, 1200);
      }
      onToast(t('copied'));
    } catch {}
  };

  const handleToggleReveal = async (item: VaultItemSummary) => {
    if (revealedMap[item.id]) {
      setRevealedMap((prev) => {
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
      return;
    }
    setRevealingId(item.id);
    try {
      const rev = await revealVaultItem(item.id);
      setRevealedMap((prev) => ({ ...prev, [item.id]: rev }));
    } catch (e) {
      if (e instanceof Error) onToast(e.message);
    } finally {
      setRevealingId(null);
    }
  };

  const handleAdvanceHotp = async (item: VaultItemSummary) => {
    if (advancingOtpId === item.id) return;
    setAdvancingOtpId(item.id);
    try {
      const res = await fetchVaultOTP({ itemId: item.id, advanceCounter: true });
      setRevealedMap((prev) => {
        const cur = prev[item.id];
        if (!cur) return prev;
        return {
          ...prev,
          [item.id]: {
            ...cur,
            totpCode: res.code,
            totpNextCode: res.nextCode,
            otpType: res.otpType,
            item: {
              ...cur.item,
              otpCounter: res.counter ?? cur.item.otpCounter,
            },
          },
        };
      });
      await reloadVault(true);
    } catch (e) {
      if (e instanceof Error) onToast(e.message);
    } finally {
      setAdvancingOtpId(null);
    }
  };

  const openCreateModal = () => {
    setEditingItem(null);
    const defaultCat: FormCategory =
      filter === 'ssh_key'
        ? 'ssh_key'
        : filter === 'passkey'
          ? 'passkey'
          : filter === 'personal_info'
            ? 'personal_info'
            : filter === 'system_key'
              ? 'api_env'
              : 'website_login';
    setFormCategory(defaultCat);
    setFormTitle('');
    setFormUrl('');
    setFormUsername('');
    setFormPassword('');
    setFormTotp('');
    setFormOtpType('totp');
    setFormRecoveryText('');
    setFormPasskeyRpId('');
    setFormPasskeyRpName('');
    setFormPasskeyAlg(-7);
    setFormPasskeyGen(true);
    setFormPasskeyPriv('');
    setFormEnvText('');
    setFormCustomFields([newCustomFieldDraft()]);
    setFormSshGen(true);
    setFormPrivateKey('');
    setFormPassphrase('');
    setFormSshHost('');
    setFormSshPort('22');
    setFormTargetNode('');
    setFormNote('');
    setFormAutoApprove(true);
    setFormErr('');
    setCreateDupConflict(null);
    setPendingCreateInput(null);
    setEditorOpen(true);
  };

  const openEditModal = async (item: VaultItemSummary) => {
    setEditingItem(item);
    const cat: FormCategory =
      item.kind === 'ssh_key'
        ? 'ssh_key'
        : item.kind === 'passkey'
          ? 'passkey'
          : item.kind === 'personal_info'
            ? 'personal_info'
            : item.kind === 'website_login'
              ? 'website_login'
              : item.subkind === 'os_password'
                ? 'os_password'
                : 'api_env';
    setFormCategory(cat);
    setFormTitle(item.title);
    setFormUrl(item.url || '');
    setFormUsername(item.username || '');
    setFormPassword('');
    setFormTotp('');
    setFormOtpType((item.otpType as VaultOTPType) || 'totp');
    setFormRecoveryText('');
    setFormPasskeyRpId(item.passkeyRpId || '');
    setFormPasskeyRpName(item.passkeyRpName || '');
    setFormPasskeyAlg(item.passkeyAlgorithm || -7);
    setFormPasskeyGen(false);
    setFormPasskeyPriv('');
    setFormEnvText('');
    setFormCustomFields([newCustomFieldDraft()]);
    setFormSshGen(false);
    setFormPrivateKey('');
    setFormPassphrase('');
    setFormSshHost(item.sshHost || '');
    setFormSshPort(String(item.sshPort || 22));
    setFormTargetNode(item.targetNodeId || '');
    setFormNote('');
    setFormAutoApprove(item.autoApprove);
    setFormErr('');
    setCreateDupConflict(null);
    setPendingCreateInput(null);
    setEditorOpen(true);
    try {
      const rev = await revealVaultItem(item.id);
      setFormPassword(rev.secret.password || '');
      setFormTotp(rev.secret.totpSecret || '');
      setFormOtpType(((rev.secret.otpType || item.otpType || 'totp') as VaultOTPType) || 'totp');
      setFormRecoveryText((rev.secret.recoveryCodes || []).join('\n'));
      setFormPasskeyPriv(rev.secret.passkeyPrivateKey || '');
      setFormEnvText(formatEnvLines(rev.secret.env));
      setFormCustomFields(customFieldsToDrafts(rev.secret.customFields));
      setFormPrivateKey(rev.secret.privateKey || '');
      setFormPassphrase(rev.secret.passphrase || '');
      setFormNote(rev.secret.note || '');
    } catch {}
  };

  const handleSaveItem = async (e: React.FormEvent) => {
    e.preventDefault();
    if (formSaving) return;
    setFormErr('');
    setFormSaving(true);
    try {
      const kind =
        formCategory === 'website_login'
          ? 'website_login'
          : formCategory === 'passkey'
            ? 'passkey'
            : formCategory === 'personal_info'
              ? 'personal_info'
              : formCategory === 'ssh_key'
                ? 'ssh_key'
                : 'system_key';
      const input: VaultUpsertInput = {
        kind,
        subkind: formCategory === 'os_password' || formCategory === 'api_env' ? formCategory : undefined,
        title: formTitle.trim(),
        targetNodeId: formTargetNode.trim(),
        autoApprove: formAutoApprove,
        note: formNote,
      };
      if (formCategory === 'website_login') {
        input.url = formUrl.trim();
        input.username = formUsername.trim();
        if (!editingItem || formPassword !== '') input.password = formPassword;
        input.totpSecret = formTotp.trim();
        input.otpType = formOtpType;
        input.recoveryCodes = parseRecoveryLines(formRecoveryText);
      } else if (formCategory === 'passkey') {
        input.passkeyRpId = formPasskeyRpId.trim();
        input.passkeyRpName = formPasskeyRpName.trim();
        input.username = formUsername.trim();
        input.passkeyAlgorithm = formPasskeyAlg;
        if (!editingItem && formPasskeyGen) {
          input.generatePasskey = true;
        } else if (formPasskeyPriv.trim()) {
          input.passkeyPrivateKey = formPasskeyPriv.trim();
        }
      } else if (formCategory === 'personal_info') {
        input.customFields = draftsToCustomFields(formCustomFields);
      } else if (formCategory === 'os_password') {
        input.username = formUsername.trim();
        if (!editingItem || formPassword !== '') input.password = formPassword;
      } else if (formCategory === 'api_env') {
        input.env = parseEnvLines(formEnvText);
      } else if (formCategory === 'ssh_key') {
        input.username = formUsername.trim();
        input.sshHost = formSshHost.trim();
        input.sshPort = Number(formSshPort) || 22;
        if (!editingItem && formSshGen) {
          input.generateSsh = true;
        } else {
          if (formPrivateKey.trim()) input.privateKey = formPrivateKey;
          input.passphrase = formPassphrase;
        }
      }

      if (editingItem) {
        const updated = await updateVaultItem(editingItem.id, input);
        setRevealedMap((prev) => {
          const next = { ...prev };
          delete next[updated.id];
          return next;
        });
      } else {
        setCreateDupConflict(null);
        setPendingCreateInput(input);
        const res = await createVaultItemWithDedup({ ...input, checkDuplicate: true });
        if (res.reused) {
          onToast(t('vaultPreWriteReusedToast', { title: res.item.title }));
        } else if (res.item.kind === 'ssh_key' && res.item.sshPublicKey) {
          const rev = await revealVaultItem(res.item.id).catch(() => null);
          if (rev) setRevealedMap((prev) => ({ ...prev, [res.item.id]: rev }));
        }
      }
      setCreateDupConflict(null);
      setPendingCreateInput(null);
      setEditorOpen(false);
      await reloadVault(true);
    } catch (err) {
      const dup = parseVaultDuplicateError(err);
      if (dup && !editingItem) {
        setCreateDupConflict(dup);
        setFormErr('');
      } else {
        setFormErr(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setFormSaving(false);
    }
  };

  const handleResolveCreateDuplicate = async (mode: VaultConflictAction, targetId?: string) => {
    if (formSaving || !pendingCreateInput) return;
    setFormErr('');
    setFormSaving(true);
    try {
      const res = await createVaultItemWithDedup({
        ...pendingCreateInput,
        dedupMode: mode,
        dedupTargetId: targetId,
      });
      if (mode === 'overwrite') {
        onToast(t('vaultPreWriteUpdatedToast', { title: res.item.title }));
      } else if (mode === 'merge_enrich') {
        onToast(t('vaultPreWriteEnrichedToast', { title: res.item.title }));
      } else if (res.item.kind === 'ssh_key' && res.item.sshPublicKey) {
        const rev = await revealVaultItem(res.item.id).catch(() => null);
        if (rev) setRevealedMap((prev) => ({ ...prev, [res.item.id]: rev }));
      }
      setCreateDupConflict(null);
      setPendingCreateInput(null);
      setEditorOpen(false);
      await reloadVault(true);
    } catch (err) {
      setFormErr(err instanceof Error ? err.message : String(err));
    } finally {
      setFormSaving(false);
    }
  };

  const handleDeleteItem = (item: VaultItemSummary) => {
    onConfirm({
      title: t('vaultDeleteConfirmTitle'),
      text: t('vaultDeleteConfirmBody', { title: item.title }),
      okText: t('vaultActionDelete'),
      okClass: 'bad',
      onOk: async () => {
        try {
          await deleteVaultItem(item.id);
          setRevealedMap((prev) => {
            const next = { ...prev };
            delete next[item.id];
            return next;
          });
          await reloadVault(true);
        } catch (e) {
          if (e instanceof Error) onToast(e.message);
        }
      },
    });
  };

  const formatVaultApiError = useCallback(
    (err: unknown): string => {
      if (err instanceof APIError) {
        switch (err.code) {
          case 'owner_auth_cancelled':
            return t('ownerAuthCancelled');
          case 'owner_auth_failed':
          case 'owner_auth_locked':
            return t('ownerAuthFailed');
          case 'owner_auth_unavailable':
            return t('ownerAuthUnavailable');
        }
      }
      return err instanceof Error ? err.message : String(err);
    },
    [t]
  );

  const handleToggleConfig = async (patch: { externalAgentEnabled?: boolean; sshAgentSockEnabled?: boolean }) => {
    try {
      const next = await updateVaultConfig(patch);
      setStatus(next);
    } catch (e) {
      onToast(formatVaultApiError(e));
    }
  };

  const handleInstallAgent = async () => {
    if (installingAgent) return;
    setInstallingAgent(true);
    try {
      const res = await installVaultExternalAgent();
      setAgentInstallInfo(res);
      onToast(t('vaultInstallAgentDone'));
      await reloadVault(true);
    } catch (e) {
      if (e instanceof Error) onToast(e.message);
    } finally {
      setInstallingAgent(false);
    }
  };

  const handleImportFilePick = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      setImportFilename(file.name);
      setImportContent(text);
      setImportPreview(null);
      setImportErr('');
    } catch {}
  };

  const runImport = async (dryRun: boolean) => {
    if (importBusy || !importContent.trim()) return;
    setImportBusy(true);
    setImportErr('');
    try {
      const res = await importVaultItems({
        format: importFormat === 'auto' ? undefined : importFormat,
        source: importSource === 'auto' ? undefined : importSource,
        content: importContent,
        filename: importFilename,
        passphrase: importPassphrase,
        keyPassphrase: importPassphrase,
        title: importTitle,
        dotEnvMode: importDotEnvMode,
        onConflict: importConflict,
        autoApprove: !importRequireConfirm,
        dryRun,
      });
      if (dryRun) {
        setImportPreview(res);
      } else {
        onToast(t('vaultImportSuccess', { added: res.added, updated: res.updated, skipped: res.skipped }));
        setImportOpen(false);
        await reloadVault(true);
      }
    } catch (e) {
      setImportErr(e instanceof Error ? e.message : String(e));
    } finally {
      setImportBusy(false);
    }
  };

  const handleRunExport = async (e: React.FormEvent) => {
    e.preventDefault();
    if (exportBusy) return;
    setExportBusy(true);
    setExportErr('');
    try {
      const res = await exportVaultItems({
        format: exportFormat,
        mode: exportFormat === 'pebble_vault' ? exportMode : undefined,
        passphrase: exportFormat === 'pebble_vault' && exportMode === 'passphrase' ? exportPassphrase : undefined,
      });
      downloadBlobText(res.filename, res.mimeType, res.content);
      setExportOpen(false);
    } catch (err) {
      setExportErr(formatVaultApiError(err));
    } finally {
      setExportBusy(false);
    }
  };

  const renderCategoryLabel = (item: VaultItemSummary) => {
    if (item.kind === 'passkey') return t('vaultKindPasskey');
    if (item.kind === 'personal_info') return t('vaultKindPersonalInfo');
    if (item.kind === 'ssh_key') return t('vaultKindSshKey');
    if (item.kind === 'website_login') return t('vaultKindWebsiteLogin');
    if (item.subkind === 'os_password') return t('vaultKindOsPassword');
    return t('vaultKindApiEnv');
  };

  const renderOtpBadge = (item: VaultItemSummary): string => {
    if (!item.hasTotp) return '';
    if (item.otpType === 'hotp') return t('vaultBadgeHotp');
    if (item.otpType === 'steam') return t('vaultBadgeSteam');
    return t('vaultBadgeTotp');
  };

  const renderPreviewBadge = (p: VaultImportPreviewItem): { label: string; cls: string } => {
    const st = (p.matchStatus || (p.conflict ? 'conflict' : 'new')).toLowerCase();
    if (st === 'identical') return { label: t('vaultImportStatusIdentical'), cls: '' };
    if (st === 'enriched') return { label: t('vaultImportStatusEnriched'), cls: 'ok' };
    if (st === 'conflict') return { label: t('vaultImportStatusConflict'), cls: 'warn' };
    return { label: t('vaultImportStatusNew'), cls: 'ok' };
  };

  const externalEnabled = status?.externalAgentEnabled !== false;
  const sshSockEnabled = Boolean(status?.sshAgentSockEnabled);

  return (
    <div id="sTabVault" className="tab-pane tab-anim">
      <div className="set-sub-bar" role="tablist" aria-label={t('tabVault')}>
        <button
          type="button"
          id="sVaultSubCredentials"
          role="tab"
          aria-selected={subTab === 'credentials'}
          className={`set-sub-btn${subTab === 'credentials' ? ' on' : ''}`}
          onClick={() => setSubTab('credentials')}
        >
          {t('vaultSubCredentials')}
        </button>
        <button
          type="button"
          id="sVaultSubBridge"
          role="tab"
          aria-selected={subTab === 'bridge'}
          className={`set-sub-btn${subTab === 'bridge' ? ' on' : ''}`}
          onClick={() => setSubTab('bridge')}
        >
          {t('vaultSubBridge')}
        </button>
      </div>

      <div className="set-sub-pane" hidden={subTab !== 'credentials'}>
        <div className="set-group">
          <section className="set-card">
            <div className="set-card-hd">
              <div>
                <h2>{t('vaultTitle')}</h2>
              </div>
              <div className="mem-card-hd-acts">
                <span className="st-txt">{t('vaultCount', { n: items.length })}</span>
                <button type="button" className="mp" disabled={loading} onClick={() => void reloadVault(false)}>
                  {t('refresh')}
                </button>
                <button
                  type="button"
                  className="mp"
                  disabled={items.length < 2}
                  onClick={() => setDedupWizardOpen(true)}
                >
                  {t('vaultDedupFindBtn')}
                </button>
                <button
                  type="button"
                  className={`mp${selectMode ? ' on' : ''}`}
                  disabled={items.length < 2 && !selectMode}
                  onClick={() => {
                    setSelectMode((v) => {
                      if (v) setSelectedIds([]);
                      return !v;
                    });
                  }}
                >
                  {selectMode ? t('vaultDedupSelectDoneBtn') : t('vaultDedupSelectBtn')}
                </button>
                <button
                  type="button"
                  className="mp"
                  onClick={() => {
                    setImportFormat('auto');
                    setImportSource('auto');
                    setImportContent('');
                    setImportFilename('');
                    setImportPassphrase('');
                    setImportTitle('');
                    setImportConflict('merge');
                    setImportRequireConfirm(true);
                    setImportPreview(null);
                    setImportErr('');
                    setImportOpen(true);
                  }}
                >
                  {t('vaultImport')}
                </button>
                <button
                  type="button"
                  className="mp"
                  disabled={items.length === 0}
                  onClick={() => {
                    setExportPassphrase('');
                    setExportErr('');
                    setExportOpen(true);
                  }}
                >
                  {t('vaultExport')}
                </button>
                <button type="button" className="mp go" onClick={openCreateModal}>
                  {t('vaultAdd')}
                </button>
              </div>
            </div>

            {selectMode ? (
              <div className="vlt-select-bar">
                <div className="vlt-select-bar-main">
                  <span className="vlt-secret-k">{t('vaultDedupSelectedCount', { n: selectedIds.length })}</span>
                  <span className="vlt-meta">{t('vaultDedupSelectHint')}</span>
                </div>
                <div className="mem-acts">
                  <button
                    type="button"
                    className="mp go"
                    disabled={selectedItems.length < 2}
                    onClick={() => setManualMergeOpen(true)}
                  >
                    {t('vaultDedupMergeSelectedBtn', { n: selectedItems.length })}
                  </button>
                  <button
                    type="button"
                    className="mp"
                    onClick={() => {
                      setSelectMode(false);
                      setSelectedIds([]);
                    }}
                  >
                    {t('cancel')}
                  </button>
                </div>
              </div>
            ) : null}

            <div className="mem-scope-seg self-start" role="tablist" aria-label={t('vaultKindLabel')}>
              {(
                [
                  ['all', t('vaultFilterAll')],
                  ['personal_info', t('vaultFilterPersonal')],
                  ['system_key', t('vaultFilterSystem')],
                  ['ssh_key', t('vaultFilterSsh')],
                  ['website_login', t('vaultFilterLogin')],
                  ['passkey', t('vaultFilterPasskey')],
                ] as Array<[FilterKind, string]>
              ).map(([k, label]) => (
                <button
                  key={k}
                  type="button"
                  role="tab"
                  aria-selected={filter === k}
                  className={`mp${filter === k ? ' on' : ''}`}
                  onClick={() => setFilter(k)}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="mem-bar">
              <input
                type="search"
                className="vlt-search"
                value={query}
                aria-label={t('vaultSearchPh')}
                placeholder={t('vaultSearchPh')}
                onChange={(e) => setQuery(e.target.value)}
              />
            </div>

            {loading && items.length === 0 ? (
              <div className="set-card-desc">{t('loading')}</div>
            ) : items.length === 0 ? (
              <div className="vlt-empty">
                <div className="vlt-empty-hd">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
                    <circle cx="8" cy="15" r="4" />
                    <path d="M10.8 12.2L19 4m-3 3l2.5 2.5M18 5l2.5 2.5" strokeLinecap="round" />
                  </svg>
                  <strong>{t('vaultEmptyTitle')}</strong>
                </div>
                <p className="set-card-desc">{t('vaultEmptyDesc')}</p>
              </div>
            ) : filteredItems.length === 0 ? (
              <div className="set-card-desc">{t('vaultEmptyFiltered')}</div>
            ) : (
              <div className="vlt-list">
                {filteredItems.map((item) => {
                  const rev = revealedMap[item.id];
                  const otpBadge = renderOtpBadge(item);
                  const isProtected = Boolean(protectedItemIds[item.id]);
                  const refCount = boundRefCounts[item.id] || 0;
                  const isChecked = selectedIdSet.has(item.id);
                  const selCheck = selectMode
                    ? canSelectForManualMerge(item, selectedItems, protectedItemIds)
                    : { allowed: true };
                  const selDisabledTitle =
                    !selCheck.allowed && selCheck.reason === 'protected_conflict'
                      ? t('vaultDedupProtectedConflictDisabled')
                      : !selCheck.allowed
                        ? t('vaultDedupCrossKindDisabled')
                        : undefined;
                  const metaParts =
                    item.kind === 'passkey'
                      ? [
                          renderCategoryLabel(item),
                          item.passkeyRpId || '',
                          item.username || '',
                          t('vaultPasskeySignCount', { count: item.passkeySignCount || 0 }),
                          refCount > 0 ? t('vaultBoundRefsCount', { n: refCount }) : '',
                          item.externalSource ? t('vaultSourceBadge', { source: item.externalSource }) : '',
                          item.lastUsedBy ? t('vaultLastUsed', { actor: item.lastUsedBy }) : '',
                        ].filter(Boolean)
                      : [
                          renderCategoryLabel(item),
                          otpBadge,
                          item.hasRecoveryCodes ? t('vaultBadgeRecovery') : '',
                          item.subtitle || '',
                          refCount > 0 ? t('vaultBoundRefsCount', { n: refCount }) : '',
                          item.externalSource ? t('vaultSourceBadge', { source: item.externalSource }) : '',
                          item.targetNodeId ? item.targetNodeId : '',
                          item.lastUsedBy ? t('vaultLastUsed', { actor: item.lastUsedBy }) : '',
                        ].filter(Boolean);
                  const revOtpType = rev ? rev.otpType || rev.item.otpType || 'totp' : 'totp';
                  return (
                    <div key={item.id} className={`vlt-row${isChecked ? ' is-selected' : ''}`}>
                      <div className="vlt-row-top">
                        {selectMode ? (
                          <label className="vlt-row-check" title={selDisabledTitle}>
                            <input
                              type="checkbox"
                              checked={isChecked}
                              disabled={!isChecked && !selCheck.allowed}
                              aria-label={t('vaultDedupSelectItemAria', { title: item.title })}
                              onChange={() => toggleSelectItem(item)}
                            />
                          </label>
                        ) : null}
                        <div className="vlt-row-main">
                          <div className="vlt-title-line">
                            <span className="prj-list-name">{item.title}</span>
                            <div className="vlt-badges">
                              {isProtected ? (
                                <span className="vlt-badge warn">{t('vaultSystemManagedBadge')}</span>
                              ) : null}
                              {item.externalSource ? <span className="vlt-badge">{item.externalSource}</span> : null}
                              {otpBadge ? <span className="vlt-badge">{otpBadge}</span> : null}
                              {item.hasRecoveryCodes ? (
                                <span className="vlt-badge">{t('vaultBadgeRecovery')}</span>
                              ) : null}
                              <span className={`st-ind ${item.autoApprove ? 'ok' : 'mute'}`}>
                                {item.autoApprove && <span className="st-dot" />}{' '}
                                {item.autoApprove ? t('vaultBadgeAuto') : t('vaultBadgeConfirm')}
                              </span>
                            </div>
                          </div>
                          <div className="vlt-meta">{metaParts.join(' · ')}</div>
                        </div>
                        <div className="mem-acts">
                          {item.kind === 'ssh_key' && item.sshPublicKey ? (
                            <button
                              type="button"
                              className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:pub` ? ' copied' : ''}`}
                              onClick={() => void copyText(item.sshPublicKey!, `${item.id}:pub`)}
                            >
                              {t('vaultCopyPub')}
                            </button>
                          ) : null}
                          <button
                            type="button"
                            className="mem-act"
                            disabled={revealingId === item.id}
                            onClick={() => void handleToggleReveal(item)}
                          >
                            {rev ? t('vaultHide') : t('vaultReveal')}
                          </button>
                          <button type="button" className="mem-act" onClick={() => void openEditModal(item)}>
                            {t('vaultActionEdit')}
                          </button>
                          <button type="button" className="mem-act bad" onClick={() => handleDeleteItem(item)}>
                            {t('vaultActionDelete')}
                          </button>
                        </div>
                      </div>

                      {rev ? (
                        <div className="vlt-reveal-box">
                          {rev.totpCode ? (
                            <div className="vlt-secret-line">
                              <span className="vlt-secret-k">
                                {revOtpType === 'hotp'
                                  ? t('vaultOtpHotpLabel', { counter: rev.item.otpCounter ?? 0 })
                                  : t('vaultTotpLive', { seconds: rev.totpRemainingSec || 0 })}
                              </span>
                              <span className="vlt-totp-wrap">
                                {revOtpType !== 'hotp' ? (
                                  <svg
                                    className={`vlt-totp-ring${(rev.totpRemainingSec || 0) <= 5 ? ' low' : ''}`}
                                    viewBox="0 0 16 16"
                                    aria-hidden="true"
                                  >
                                    <circle className="vlt-totp-ring-bg" cx="8" cy="8" r="6" />
                                    <circle
                                      className="vlt-totp-ring-fg"
                                      cx="8"
                                      cy="8"
                                      r="6"
                                      strokeDasharray={37.7}
                                      strokeDashoffset={
                                        37.7 * (1 - Math.max(0, Math.min(30, rev.totpRemainingSec || 0)) / 30)
                                      }
                                    />
                                  </svg>
                                ) : null}
                                <code className="vlt-totp-code">{rev.totpCode}</code>
                              </span>
                              <div className="vlt-badges">
                                {revOtpType === 'hotp' ? (
                                  <button
                                    type="button"
                                    className="mem-act"
                                    disabled={advancingOtpId === item.id}
                                    onClick={() => void handleAdvanceHotp(item)}
                                  >
                                    {t('vaultOtpNextBtn')}
                                  </button>
                                ) : null}
                                <button
                                  type="button"
                                  className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:totp` ? ' copied' : ''}`}
                                  onClick={() => void copyText(rev.totpCode!, `${item.id}:totp`)}
                                >
                                  {t('vaultCopyTotp')}
                                </button>
                              </div>
                            </div>
                          ) : null}

                          {rev.secret.password ? (
                            <div className="vlt-secret-line">
                              <span className="vlt-secret-k">{t('vaultFieldPassword')}</span>
                              <code className="vlt-secret-v">{rev.secret.password}</code>
                              <button
                                type="button"
                                className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:pw` ? ' copied' : ''}`}
                                onClick={() => void copyText(rev.secret.password!, `${item.id}:pw`)}
                              >
                                {t('copy')}
                              </button>
                            </div>
                          ) : null}

                          {rev.secret.recoveryCodes && rev.secret.recoveryCodes.length > 0 ? (
                            <div className="vlt-env-block">
                              <div className="vlt-secret-line">
                                <span className="vlt-secret-k">
                                  {t('vaultRecoveryCodesLabel', { count: rev.secret.recoveryCodes.length })}
                                </span>
                                <button
                                  type="button"
                                  className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:rec` ? ' copied' : ''}`}
                                  onClick={() => void copyText(rev.secret.recoveryCodes!.join('\n'), `${item.id}:rec`)}
                                >
                                  {t('copy')}
                                </button>
                              </div>
                              <div className="vlt-recovery-list">
                                {rev.secret.recoveryCodes.map((code, idx) => (
                                  <code key={`${code}-${idx}`} className="vlt-badge">
                                    {code}
                                  </code>
                                ))}
                              </div>
                            </div>
                          ) : null}

                          {rev.item.kind === 'passkey' ? (
                            <>
                              {rev.item.passkeyRpId ? (
                                <div className="vlt-secret-line">
                                  <span className="vlt-secret-k">{t('vaultFieldPasskeyRpId')}</span>
                                  <code className="vlt-secret-v">{rev.item.passkeyRpId}</code>
                                  <span className="vlt-badge">{formatPasskeyAlg(rev.item.passkeyAlgorithm)}</span>
                                </div>
                              ) : null}
                              {rev.item.passkeyCredentialId ? (
                                <div className="vlt-secret-line">
                                  <span className="vlt-secret-k">{t('vaultPasskeyCredId')}</span>
                                  <code className="vlt-secret-v">{rev.item.passkeyCredentialId}</code>
                                  <button
                                    type="button"
                                    className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:cred` ? ' copied' : ''}`}
                                    onClick={() => void copyText(rev.item.passkeyCredentialId!, `${item.id}:cred`)}
                                  >
                                    {t('copy')}
                                  </button>
                                </div>
                              ) : null}
                              {rev.secret.passkeyPrivateKey ? (
                                <div className="vlt-secret-line">
                                  <span className="vlt-secret-k">{t('vaultPrivateKey')}</span>
                                  <code className="vlt-secret-v">
                                    {rev.secret.passkeyPrivateKey.split('\n').slice(0, 2).join(' ')}…
                                  </code>
                                  <button
                                    type="button"
                                    className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:pkpriv` ? ' copied' : ''}`}
                                    onClick={() => void copyText(rev.secret.passkeyPrivateKey!, `${item.id}:pkpriv`)}
                                  >
                                    {t('copy')}
                                  </button>
                                </div>
                              ) : null}
                            </>
                          ) : null}

                          {rev.secret.env && Object.keys(rev.secret.env).length > 0 ? (
                            <div className="vlt-env-block">
                              {Object.entries(rev.secret.env).map(([k, v]) => (
                                <div key={k} className="vlt-secret-line">
                                  <span className="vlt-secret-k">{k}</span>
                                  <code className="vlt-secret-v">{v}</code>
                                  <button
                                    type="button"
                                    className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:env:${k}` ? ' copied' : ''}`}
                                    onClick={() => void copyText(v, `${item.id}:env:${k}`)}
                                  >
                                    {t('copy')}
                                  </button>
                                </div>
                              ))}
                            </div>
                          ) : null}

                          {rev.secret.customFields && Object.keys(rev.secret.customFields).length > 0 ? (
                            <div className="vlt-env-block">
                              {Object.keys(rev.secret.customFields)
                                .sort()
                                .map((k) => {
                                  const v = rev.secret.customFields?.[k] ?? '';
                                  return (
                                    <div key={k} className="vlt-secret-line">
                                      <span className="vlt-secret-k">{k}</span>
                                      <code className="vlt-secret-v">{v}</code>
                                      <button
                                        type="button"
                                        className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:cf:${k}` ? ' copied' : ''}`}
                                        onClick={() => void copyText(v, `${item.id}:cf:${k}`)}
                                      >
                                        {t('copy')}
                                      </button>
                                    </div>
                                  );
                                })}
                            </div>
                          ) : null}

                          {rev.item.sshPublicKey ? (
                            <div className="vlt-secret-line">
                              <span className="vlt-secret-k">{t('vaultPublicKey')}</span>
                              <code className="vlt-secret-v">{rev.item.sshPublicKey}</code>
                              <button
                                type="button"
                                className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:sshpub` ? ' copied' : ''}`}
                                onClick={() => void copyText(rev.item.sshPublicKey!, `${item.id}:sshpub`)}
                              >
                                {t('copy')}
                              </button>
                            </div>
                          ) : null}

                          {rev.secret.privateKey ? (
                            <div className="vlt-secret-line">
                              <span className="vlt-secret-k">{t('vaultPrivateKey')}</span>
                              <code className="vlt-secret-v">
                                {rev.secret.privateKey.split('\n').slice(0, 2).join(' ')}…
                              </code>
                              <button
                                type="button"
                                className={`mem-act vlt-copy-btn${copiedKey === `${item.id}:sshpriv` ? ' copied' : ''}`}
                                onClick={() => void copyText(rev.secret.privateKey!, `${item.id}:sshpriv`)}
                              >
                                {t('copy')}
                              </button>
                            </div>
                          ) : null}

                          {rev.secret.note ? <div className="vlt-note">{rev.secret.note}</div> : null}
                        </div>
                      ) : null}
                    </div>
                  );
                })}
              </div>
            )}
          </section>
          <div className="set-group-ft">{t('vaultDesc')}</div>
        </div>
      </div>

      <div className="set-sub-pane" hidden={subTab !== 'bridge'}>
        <div className="set-group">
          <div className="set-group-hd">
            <h2>{t('vaultExternalTitle')}</h2>
          </div>
          <section className="set-card set-card-rows">
            <div className="set-row">
              <div className="set-row-main">
                <div className="set-row-lbl">{t('vaultExternalToggle')}</div>
                <div className="set-row-sub">{t('vaultExternalToggleDesc')}</div>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  role="switch"
                  aria-checked={externalEnabled}
                  aria-label={t('vaultExternalToggle')}
                  className={`sw${externalEnabled ? ' on' : ''}`}
                  onClick={() => void handleToggleConfig({ externalAgentEnabled: !externalEnabled })}
                />
              </div>
            </div>

            <div className="set-row">
              <div className="set-row-main">
                <div className="set-row-lbl">{t('vaultSshAgentToggle')}</div>
                <div className="set-row-sub">
                  {status?.sshAgentSockPath && sshSockEnabled
                    ? `SSH_AUTH_SOCK=${status.sshAgentSockPath}`
                    : t('vaultSshAgentDesc')}
                </div>
              </div>
              <div className="set-row-ctrl">
                <button
                  type="button"
                  role="switch"
                  aria-checked={sshSockEnabled}
                  aria-label={t('vaultSshAgentToggle')}
                  className={`sw${sshSockEnabled ? ' on' : ''}`}
                  onClick={() => void handleToggleConfig({ sshAgentSockEnabled: !sshSockEnabled })}
                />
              </div>
            </div>

            <div className="set-row-block">
              <button
                type="button"
                className="mp go self-start"
                disabled={installingAgent}
                onClick={() => void handleInstallAgent()}
              >
                {t('vaultInstallAgentBtn')}
              </button>
            </div>

            {agentInstallInfo ? (
              <div className="set-row-block">
                <div className="vlt-secret-line">
                  <span className="vlt-secret-k">{t('vaultMcpSnippetLabel')}</span>
                  <button
                    type="button"
                    className={`mem-act vlt-copy-btn${copiedKey === 'mcp' ? ' copied' : ''}`}
                    onClick={() => void copyText(agentInstallInfo.mcpConfigJson, 'mcp')}
                  >
                    {t('copy')}
                  </button>
                </div>
                <pre className="vlt-pre">{agentInstallInfo.mcpConfigJson}</pre>
              </div>
            ) : null}
          </section>
          <div className="set-group-ft">{t('vaultExternalDesc')}</div>
        </div>
      </div>

      {editorOpen && typeof document !== 'undefined'
        ? createPortal(
            <div
              className="dlg-wrap open"
              role="dialog"
              aria-modal="true"
              aria-labelledby="vaultEditorTitle"
              onMouseDown={(e) => {
                if (e.target === e.currentTarget && !formSaving) setEditorOpen(false);
              }}
            >
              <form
                className="dlg"
                onChange={() => {
                  if (createDupConflict) setCreateDupConflict(null);
                }}
                onSubmit={(e) => void handleSaveItem(e)}
              >
                <div className="dlg-h">
                  <h3 id="vaultEditorTitle">{editingItem ? t('vaultEdit') : t('vaultAdd')}</h3>
                </div>
                <div className="dlg-b vlt-dlg-b">
                  {!editingItem ? (
                    <div className="fld">
                      <label htmlFor="vltCatSelect">{t('vaultKindLabel')}</label>
                      <select
                        id="vltCatSelect"
                        value={formCategory}
                        onChange={(e) => setFormCategory(e.target.value as FormCategory)}
                      >
                        <option value="website_login">{t('vaultKindWebsiteLogin')}</option>
                        <option value="personal_info">{t('vaultKindPersonalInfo')}</option>
                        <option value="passkey">{t('vaultKindPasskey')}</option>
                        <option value="ssh_key">{t('vaultKindSshKey')}</option>
                        <option value="api_env">{t('vaultKindApiEnv')}</option>
                        <option value="os_password">{t('vaultKindOsPassword')}</option>
                      </select>
                    </div>
                  ) : null}

                  <div className="fld">
                    <label htmlFor="vltTitleInput">{t('vaultFieldTitle')}</label>
                    <input
                      id="vltTitleInput"
                      type="text"
                      value={formTitle}
                      placeholder={t('vaultFieldTitlePh')}
                      onChange={(e) => setFormTitle(e.target.value)}
                    />
                  </div>

                  {formCategory === 'website_login' ? (
                    <>
                      <div className="fld">
                        <label htmlFor="vltUrlInput">{t('vaultFieldUrl')}</label>
                        <input
                          id="vltUrlInput"
                          type="text"
                          value={formUrl}
                          placeholder="https://github.com"
                          onChange={(e) => setFormUrl(e.target.value)}
                        />
                      </div>
                      <div className="fld">
                        <label htmlFor="vltUserInput">{t('vaultFieldUsername')}</label>
                        <input
                          id="vltUserInput"
                          type="text"
                          value={formUsername}
                          onChange={(e) => setFormUsername(e.target.value)}
                        />
                      </div>
                      <div className="fld">
                        <label htmlFor="vltPassInput">{t('vaultFieldPassword')}</label>
                        <input
                          id="vltPassInput"
                          type="password"
                          value={formPassword}
                          placeholder={editingItem ? t('vaultFieldPasswordKeepPh') : ''}
                          onChange={(e) => setFormPassword(e.target.value)}
                        />
                      </div>
                      <div className="vlt-grid-2">
                        <div className="fld">
                          <label htmlFor="vltOtpTypeSelect">{t('vaultFieldOtpType')}</label>
                          <select
                            id="vltOtpTypeSelect"
                            value={formOtpType}
                            onChange={(e) => setFormOtpType(e.target.value as VaultOTPType)}
                          >
                            <option value="totp">{t('vaultOtpTypeTotp')}</option>
                            <option value="hotp">{t('vaultOtpTypeHotp')}</option>
                            <option value="steam">{t('vaultOtpTypeSteam')}</option>
                          </select>
                        </div>
                        <div className="fld">
                          <label htmlFor="vltTotpInput">{t('vaultFieldTotp')}</label>
                          <input
                            id="vltTotpInput"
                            type="text"
                            value={formTotp}
                            placeholder={t('vaultFieldTotpPh')}
                            onChange={(e) => setFormTotp(e.target.value)}
                          />
                        </div>
                      </div>
                      <div className="fld">
                        <label htmlFor="vltRecoveryArea">{t('vaultFieldRecoveryCodes')}</label>
                        <textarea
                          id="vltRecoveryArea"
                          rows={3}
                          value={formRecoveryText}
                          placeholder={t('vaultFieldRecoveryCodesPh')}
                          onChange={(e) => setFormRecoveryText(e.target.value)}
                        />
                      </div>
                    </>
                  ) : null}

                  {formCategory === 'passkey' ? (
                    <>
                      {!editingItem ? (
                        <div className="mem-scope-seg self-start" role="group">
                          <button
                            type="button"
                            className={`mp${formPasskeyGen ? ' on' : ''}`}
                            onClick={() => setFormPasskeyGen(true)}
                          >
                            {t('vaultFieldPasskeyModeGen')}
                          </button>
                          <button
                            type="button"
                            className={`mp${!formPasskeyGen ? ' on' : ''}`}
                            onClick={() => setFormPasskeyGen(false)}
                          >
                            {t('vaultFieldPasskeyModeImport')}
                          </button>
                        </div>
                      ) : null}

                      <div className="vlt-grid-2">
                        <div className="fld">
                          <label htmlFor="vltPkRpId">{t('vaultFieldPasskeyRpId')}</label>
                          <input
                            id="vltPkRpId"
                            type="text"
                            placeholder="github.com"
                            value={formPasskeyRpId}
                            onChange={(e) => setFormPasskeyRpId(e.target.value)}
                          />
                        </div>
                        <div className="fld">
                          <label htmlFor="vltPkRpName">{t('vaultFieldPasskeyRpName')}</label>
                          <input
                            id="vltPkRpName"
                            type="text"
                            placeholder="GitHub"
                            value={formPasskeyRpName}
                            onChange={(e) => setFormPasskeyRpName(e.target.value)}
                          />
                        </div>
                      </div>

                      <div className="vlt-grid-2">
                        <div className="fld">
                          <label htmlFor="vltPkUser">{t('vaultFieldUsername')}</label>
                          <input
                            id="vltPkUser"
                            type="text"
                            value={formUsername}
                            onChange={(e) => setFormUsername(e.target.value)}
                          />
                        </div>
                        <div className="fld">
                          <label htmlFor="vltPkAlg">{t('vaultFieldPasskeyAlg')}</label>
                          <select
                            id="vltPkAlg"
                            value={String(formPasskeyAlg)}
                            onChange={(e) => setFormPasskeyAlg(Number(e.target.value))}
                          >
                            <option value="-7">{t('vaultFieldPasskeyAlgES256')}</option>
                            <option value="-8">{t('vaultFieldPasskeyAlgEdDSA')}</option>
                          </select>
                        </div>
                      </div>

                      {editingItem || !formPasskeyGen ? (
                        <div className="fld">
                          <label htmlFor="vltPkPriv">{t('vaultFieldPasskeyPriv')}</label>
                          <textarea
                            id="vltPkPriv"
                            rows={4}
                            value={formPasskeyPriv}
                            placeholder="-----BEGIN PRIVATE KEY-----"
                            onChange={(e) => setFormPasskeyPriv(e.target.value)}
                          />
                        </div>
                      ) : null}
                    </>
                  ) : null}

                  {formCategory === 'personal_info' ? (
                    <div className="fld">
                      <div className="vlt-cf-head">
                        <label>{t('vaultCustomFieldsLabel')}</label>
                        <button
                          type="button"
                          className="mp"
                          onClick={() => setFormCustomFields((prev) => [...prev, newCustomFieldDraft()])}
                        >
                          {t('vaultCustomFieldAdd')}
                        </button>
                      </div>
                      <div className="vlt-cf-presets">
                        <span className="vlt-cf-preset-lbl">{t('vaultCustomFieldsQuickAdd')}</span>
                        {CUSTOM_FIELD_PRESET_KEYS.map((presetKey) => {
                          const label = t(presetKey);
                          return (
                            <button
                              key={presetKey}
                              type="button"
                              className="mem-act"
                              onClick={() =>
                                setFormCustomFields((prev) => {
                                  if (prev.some((r) => r.key.trim().toLowerCase() === label.toLowerCase())) {
                                    return prev;
                                  }
                                  const emptyIdx = prev.findIndex((r) => !r.key.trim() && !r.value.trim());
                                  if (emptyIdx >= 0) {
                                    return prev.map((r, i) => (i === emptyIdx ? { ...r, key: label } : r));
                                  }
                                  return [...prev, newCustomFieldDraft(label, '')];
                                })
                              }
                            >
                              + {label}
                            </button>
                          );
                        })}
                      </div>
                      {formCustomFields.length === 0 ? (
                        <div className="vlt-cf-empty">{t('vaultCustomFieldEmptyHint')}</div>
                      ) : (
                        <div className="vlt-cf-list">
                          {formCustomFields.map((row) => (
                            <div key={row.id} className="vlt-cf-row">
                              <input
                                type="text"
                                value={row.key}
                                placeholder={t('vaultCustomFieldNamePh')}
                                aria-label={t('vaultCustomFieldNamePh')}
                                onChange={(e) => {
                                  const val = e.target.value;
                                  setFormCustomFields((prev) =>
                                    prev.map((r) => (r.id === row.id ? { ...r, key: val } : r))
                                  );
                                }}
                              />
                              <input
                                type="text"
                                value={row.value}
                                placeholder={t('vaultCustomFieldValuePh')}
                                aria-label={t('vaultCustomFieldValuePh')}
                                onChange={(e) => {
                                  const val = e.target.value;
                                  setFormCustomFields((prev) =>
                                    prev.map((r) => (r.id === row.id ? { ...r, value: val } : r))
                                  );
                                }}
                              />
                              <button
                                type="button"
                                className="mem-act bad"
                                onClick={() =>
                                  setFormCustomFields((prev) => prev.filter((r) => r.id !== row.id))
                                }
                              >
                                {t('vaultCustomFieldRemove')}
                              </button>
                            </div>
                          ))}
                        </div>
                      )}
                      <div className="vlt-meta">{t('vaultCustomFieldsHint')}</div>
                    </div>
                  ) : null}

                  {formCategory === 'os_password' ? (
                    <>
                      <div className="fld">
                        <label htmlFor="vltOsNode">{t('vaultFieldTargetNode')}</label>
                        <select
                          id="vltOsNode"
                          value={formTargetNode}
                          onChange={(e) => setFormTargetNode(e.target.value)}
                        >
                          <option value="">{t('vaultAllNodes')}</option>
                          {deviceOptions.map((d) => (
                            <option key={d.id} value={d.id}>
                              {d.label}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div className="fld">
                        <label htmlFor="vltOsUser">{t('vaultFieldUsername')}</label>
                        <input
                          id="vltOsUser"
                          type="text"
                          value={formUsername}
                          onChange={(e) => setFormUsername(e.target.value)}
                        />
                      </div>
                      <div className="fld">
                        <label htmlFor="vltOsPass">{t('vaultFieldPassword')}</label>
                        <input
                          id="vltOsPass"
                          type="password"
                          value={formPassword}
                          placeholder={editingItem ? t('vaultFieldPasswordKeepPh') : ''}
                          onChange={(e) => setFormPassword(e.target.value)}
                        />
                      </div>
                    </>
                  ) : null}

                  {formCategory === 'api_env' ? (
                    <>
                      <div className="fld">
                        <label htmlFor="vltEnvNode">{t('vaultFieldTargetNode')}</label>
                        <select
                          id="vltEnvNode"
                          value={formTargetNode}
                          onChange={(e) => setFormTargetNode(e.target.value)}
                        >
                          <option value="">{t('vaultAllNodes')}</option>
                          {deviceOptions.map((d) => (
                            <option key={d.id} value={d.id}>
                              {d.label}
                            </option>
                          ))}
                        </select>
                      </div>
                      <div className="fld">
                        <label htmlFor="vltEnvArea">{t('vaultFieldEnvText')}</label>
                        <textarea
                          id="vltEnvArea"
                          rows={4}
                          value={formEnvText}
                          placeholder={t('vaultFieldEnvPh')}
                          onChange={(e) => setFormEnvText(e.target.value)}
                        />
                      </div>
                    </>
                  ) : null}

                  {formCategory === 'ssh_key' ? (
                    <>
                      {!editingItem ? (
                        <div className="mem-scope-seg self-start" role="group">
                          <button
                            type="button"
                            className={`mp${formSshGen ? ' on' : ''}`}
                            onClick={() => setFormSshGen(true)}
                          >
                            {t('vaultFieldSshModeGen')}
                          </button>
                          <button
                            type="button"
                            className={`mp${!formSshGen ? ' on' : ''}`}
                            onClick={() => setFormSshGen(false)}
                          >
                            {t('vaultFieldSshModeImport')}
                          </button>
                        </div>
                      ) : null}

                      {editingItem || !formSshGen ? (
                        <>
                          <div className="fld">
                            <label htmlFor="vltSshPriv">{t('vaultFieldPrivateKey')}</label>
                            <textarea
                              id="vltSshPriv"
                              rows={4}
                              value={formPrivateKey}
                              placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                              onChange={(e) => setFormPrivateKey(e.target.value)}
                            />
                          </div>
                          <div className="fld">
                            <label htmlFor="vltSshPass">{t('vaultFieldPassphrase')}</label>
                            <input
                              id="vltSshPass"
                              type="password"
                              value={formPassphrase}
                              onChange={(e) => setFormPassphrase(e.target.value)}
                            />
                          </div>
                        </>
                      ) : null}

                      <div className="vlt-grid-2">
                        <div className="fld">
                          <label htmlFor="vltSshUser">{t('vaultFieldUsername')}</label>
                          <input
                            id="vltSshUser"
                            type="text"
                            placeholder="ubuntu"
                            value={formUsername}
                            onChange={(e) => setFormUsername(e.target.value)}
                          />
                        </div>
                        <div className="fld">
                          <label htmlFor="vltSshPort">{t('vaultFieldSshPort')}</label>
                          <input
                            id="vltSshPort"
                            type="number"
                            value={formSshPort}
                            onChange={(e) => setFormSshPort(e.target.value)}
                          />
                        </div>
                      </div>
                      <div className="fld">
                        <label htmlFor="vltSshHost">{t('vaultFieldSshHost')}</label>
                        <input
                          id="vltSshHost"
                          type="text"
                          placeholder="10.0.0.2"
                          value={formSshHost}
                          onChange={(e) => setFormSshHost(e.target.value)}
                        />
                      </div>
                    </>
                  ) : null}

                  <div className="fld">
                    <label htmlFor="vltNoteInput">{t('vaultFieldNote')}</label>
                    <input
                      id="vltNoteInput"
                      type="text"
                      value={formNote}
                      onChange={(e) => setFormNote(e.target.value)}
                    />
                  </div>

                  <div className="vlt-sw-box">
                    <div className="set-row-main">
                      <div className="set-row-lbl">{t('vaultAutoApprove')}</div>
                      <div className="set-row-sub">{t('vaultAutoApproveDesc')}</div>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={formAutoApprove}
                      aria-label={t('vaultAutoApprove')}
                      className={`sw${formAutoApprove ? ' on' : ''}`}
                      onClick={() => setFormAutoApprove((v) => !v)}
                    />
                  </div>

                  {createDupConflict && createDupConflict.candidates.length > 0 ? (
                    <div className="vlt-prewrite-dup" role="alert">
                      <div className="vlt-secret-k">{t('vaultPreWriteDupTitle')}</div>
                      <div className="vlt-meta">
                        {t('vaultPreWriteDupDesc', { title: createDupConflict.candidates[0].existing.title })}
                      </div>
                      <div className="vlt-meta">
                        {[
                          formatVaultMatchReason(createDupConflict.candidates[0].matchReason, t),
                          createDupConflict.candidates[0].existing.subtitle || '',
                          createDupConflict.candidates[0].conflictFields &&
                          createDupConflict.candidates[0].conflictFields.length > 0
                            ? createDupConflict.candidates[0].conflictFields
                                .map((f) => formatVaultFieldLabel(f, t))
                                .join(', ')
                            : '',
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                      </div>
                      <div className="vlt-prewrite-acts">
                        <button
                          type="button"
                          className={`mp${createDupConflict.recommendedAction !== 'merge_enrich' ? ' go' : ''}`}
                          disabled={formSaving}
                          onClick={() =>
                            void handleResolveCreateDuplicate(
                              'overwrite',
                              createDupConflict.candidates[0].existing.id
                            )
                          }
                        >
                          {t('vaultPreWriteActionOverwrite')}
                        </button>
                        <button
                          type="button"
                          className={`mp${createDupConflict.recommendedAction === 'merge_enrich' ? ' go' : ''}`}
                          disabled={formSaving}
                          onClick={() =>
                            void handleResolveCreateDuplicate(
                              'merge_enrich',
                              createDupConflict.candidates[0].existing.id
                            )
                          }
                        >
                          {t('vaultPreWriteActionMergeEnrich')}
                        </button>
                        <button
                          type="button"
                          className="mp"
                          disabled={formSaving}
                          onClick={() => void handleResolveCreateDuplicate('create_new')}
                        >
                          {t('vaultPreWriteActionCreateNew')}
                        </button>
                      </div>
                    </div>
                  ) : null}

                  {formErr ? <div className="msg-err">{formErr}</div> : null}
                </div>
                <div className="dlg-f">
                  <button
                    type="button"
                    className="btn"
                    disabled={formSaving}
                    onClick={() => {
                      setCreateDupConflict(null);
                      setPendingCreateInput(null);
                      setEditorOpen(false);
                    }}
                  >
                    {t('cancel')}
                  </button>
                  <button type="submit" className="btn go" disabled={formSaving}>
                    {formSaving ? t('saving') : t('save')}
                  </button>
                </div>
              </form>
            </div>,
            document.body
          )
        : null}

      {importOpen && typeof document !== 'undefined'
        ? createPortal(
            <div
              className="dlg-wrap open"
              role="dialog"
              aria-modal="true"
              aria-labelledby="vaultImportModalTitle"
              onMouseDown={(e) => {
                if (e.target === e.currentTarget && !importBusy) setImportOpen(false);
              }}
            >
              <div className="dlg">
                <div className="dlg-h">
                  <h3 id="vaultImportModalTitle">{t('vaultImportTitle')}</h3>
                </div>
                <div className="dlg-b vlt-dlg-b">
                  <div>
                    <button type="button" className="mp" onClick={() => importFileRef.current?.click()}>
                      {importFilename || t('vaultImportFileBtn')}
                    </button>
                    <input
                      ref={importFileRef}
                      type="file"
                      className="sc-file-hidden"
                      aria-label={t('vaultImportFileBtn')}
                      onChange={(e) => void handleImportFilePick(e)}
                    />
                  </div>

                  <div className="fld">
                    <textarea
                      id="vltImportArea"
                      aria-label={t('vaultImportTitle')}
                      rows={5}
                      value={importContent}
                      placeholder={t('vaultImportContentPh')}
                      onChange={(e) => {
                        setImportContent(e.target.value);
                        setImportPreview(null);
                      }}
                    />
                  </div>

                  <div className="vlt-grid-2">
                    <div className="fld">
                      <label htmlFor="vltImpFormat">{t('vaultImportFormatLabel')}</label>
                      <select
                        id="vltImpFormat"
                        value={importFormat}
                        onChange={(e) => {
                          setImportFormat(e.target.value as VaultImportFormat);
                          setImportPreview(null);
                        }}
                      >
                        <option value="auto">{t('vaultImportFormatAuto')}</option>
                        <option value="cxf">{t('vaultImportFormatCxf')}</option>
                        <option value="csv">{t('vaultImportFormatCsv')}</option>
                        <option value="pebble_vault">{t('vaultImportFormatVault')}</option>
                        <option value="dotenv">{t('vaultImportFormatDotEnv')}</option>
                        <option value="ssh_key">{t('vaultImportFormatSsh')}</option>
                      </select>
                    </div>
                    <div className="fld">
                      <label htmlFor="vltImpSource">{t('vaultImportSourceLabel')}</label>
                      <select
                        id="vltImpSource"
                        value={importSource}
                        onChange={(e) => {
                          setImportSource(e.target.value as VaultImportSource);
                          setImportPreview(null);
                        }}
                      >
                        <option value="auto">{t('vaultImportSourceAuto')}</option>
                        <option value="icloud">{t('vaultImportSourceICloud')}</option>
                        <option value="chrome">{t('vaultImportSourceChrome')}</option>
                        <option value="edge">{t('vaultImportSourceEdge')}</option>
                        <option value="1password">{t('vaultImportSource1Password')}</option>
                        <option value="bitwarden">{t('vaultImportSourceBitwarden')}</option>
                      </select>
                    </div>
                  </div>

                  <div className="fld">
                    <label htmlFor="vltImpPass">{t('vaultImportPassphrase')}</label>
                    <input
                      id="vltImpPass"
                      type="password"
                      value={importPassphrase}
                      onChange={(e) => {
                        setImportPassphrase(e.target.value);
                        setImportPreview(null);
                      }}
                    />
                  </div>

                  <div className="vlt-grid-2">
                    <div className="fld">
                      <label htmlFor="vltImpConflict">{t('vaultConflictLabel')}</label>
                      <select
                        id="vltImpConflict"
                        value={importConflict}
                        onChange={(e) => {
                          setImportConflict(e.target.value as VaultImportConflictPolicy);
                          setImportPreview(null);
                        }}
                      >
                        <option value="merge">{t('vaultConflictMerge')}</option>
                        <option value="skip">{t('vaultConflictSkip')}</option>
                        <option value="overwrite">{t('vaultConflictOverwrite')}</option>
                        <option value="duplicate">{t('vaultConflictDuplicate')}</option>
                      </select>
                    </div>
                    <div className="fld">
                      <label htmlFor="vltImpEnvMode">{t('vaultDotEnvModeLabel')}</label>
                      <select
                        id="vltImpEnvMode"
                        value={importDotEnvMode}
                        onChange={(e) => {
                          setImportDotEnvMode(e.target.value as 'group' | 'split');
                          setImportPreview(null);
                        }}
                      >
                        <option value="split">{t('vaultDotEnvSplit')}</option>
                        <option value="group">{t('vaultDotEnvGroup')}</option>
                      </select>
                    </div>
                  </div>

                  {importDotEnvMode === 'group' ? (
                    <div className="fld">
                      <label htmlFor="vltImpTitle">{t('vaultFieldTitle')}</label>
                      <input
                        id="vltImpTitle"
                        type="text"
                        value={importTitle}
                        placeholder="Project .env"
                        onChange={(e) => setImportTitle(e.target.value)}
                      />
                    </div>
                  ) : null}

                  <div className="vlt-sw-box">
                    <div className="set-row-main">
                      <div className="set-row-lbl">{t('vaultImportRequireConfirm')}</div>
                      <div className="set-row-sub">{t('vaultImportRequireConfirmDesc')}</div>
                    </div>
                    <button
                      type="button"
                      role="switch"
                      aria-checked={importRequireConfirm}
                      aria-label={t('vaultImportRequireConfirm')}
                      className={`sw${importRequireConfirm ? ' on' : ''}`}
                      onClick={() => {
                        setImportRequireConfirm((v) => !v);
                        setImportPreview(null);
                      }}
                    />
                  </div>

                  {importPreview ? (
                    <div className="vlt-reveal-box">
                      <div className="vlt-meta">
                        {t('vaultImportSummaryDetail', {
                          format: importPreview.detectedFormat,
                          total: importPreview.total,
                          added: importPreview.added,
                          enriched: importPreview.enriched ?? 0,
                          identical: importPreview.identical ?? 0,
                          conflicts: importPreview.conflicts,
                        })}
                      </div>
                      {importPreview.preview && importPreview.preview.length > 0 ? (
                        <div className="vlt-preview-list">
                          {importPreview.preview.map((p, idx) => {
                            const badge = renderPreviewBadge(p);
                            return (
                              <div key={`${p.title}-${idx}`} className="vlt-preview-row">
                                <div className="vlt-preview-top">
                                  <span className="vlt-preview-title">{p.title}</span>
                                  <span className={`vlt-badge${badge.cls ? ` ${badge.cls}` : ''}`}>{badge.label}</span>
                                </div>
                                {p.subtitle ? <div className="vlt-preview-sub">{p.subtitle}</div> : null}
                                {p.mergedFields && p.mergedFields.length > 0 ? (
                                  <div className="vlt-preview-sub">+ {p.mergedFields.join(', ')}</div>
                                ) : null}
                                {p.conflictReason ? <div className="vlt-preview-sub">{p.conflictReason}</div> : null}
                              </div>
                            );
                          })}
                        </div>
                      ) : null}
                    </div>
                  ) : null}

                  {importErr ? <div className="msg-err">{importErr}</div> : null}
                </div>
                <div className="dlg-f">
                  <button type="button" className="btn" disabled={importBusy} onClick={() => setImportOpen(false)}>
                    {t('cancel')}
                  </button>
                  {!importPreview ? (
                    <button
                      type="button"
                      className="btn go"
                      disabled={importBusy || !importContent.trim()}
                      onClick={() => void runImport(true)}
                    >
                      {t('vaultPreviewBtn')}
                    </button>
                  ) : (
                    <button type="button" className="btn go" disabled={importBusy} onClick={() => void runImport(false)}>
                      {t('vaultApplyImportBtn', { count: importPreview.total })}
                    </button>
                  )}
                </div>
              </div>
            </div>,
            document.body
          )
        : null}

      {exportOpen && typeof document !== 'undefined'
        ? createPortal(
            <div
              className="dlg-wrap open"
              role="dialog"
              aria-modal="true"
              aria-labelledby="vaultExportModalTitle"
              onMouseDown={(e) => {
                if (e.target === e.currentTarget && !exportBusy) setExportOpen(false);
              }}
            >
              <form className="dlg" onSubmit={(e) => void handleRunExport(e)}>
                <div className="dlg-h">
                  <h3 id="vaultExportModalTitle">{t('vaultExportTitle')}</h3>
                </div>
                <div className="dlg-b vlt-dlg-b">
                  <div className="fld">
                    <label htmlFor="vltExpFmt">{t('vaultExportFormatLabel')}</label>
                    <select
                      id="vltExpFmt"
                      value={exportFormat}
                      onChange={(e) => setExportFormat(e.target.value as VaultExportFormat)}
                    >
                      <option value="pebble_vault">{t('vaultExportFormatVault')}</option>
                      <option value="cxf">{t('vaultExportFormatCxf')}</option>
                      <option value="csv">{t('vaultExportFormatCsv')}</option>
                      <option value="dotenv">{t('vaultExportFormatDotEnv')}</option>
                    </select>
                  </div>

                  {exportFormat === 'pebble_vault' ? (
                    <>
                      <div className="fld">
                        <label htmlFor="vltExpMode">{t('vaultExportModeLabel')}</label>
                        <select
                          id="vltExpMode"
                          value={exportMode}
                          onChange={(e) => setExportMode(e.target.value as 'cluster_kem' | 'passphrase' | 'plain')}
                        >
                          <option value="cluster_kem">{t('vaultExportModeCluster')}</option>
                          <option value="passphrase">{t('vaultExportModePassphrase')}</option>
                          <option value="plain">{t('vaultExportModePlain')}</option>
                        </select>
                      </div>
                      {exportMode === 'passphrase' ? (
                        <div className="fld">
                          <label htmlFor="vltExpPass">{t('vaultExportPassphrasePh')}</label>
                          <input
                            id="vltExpPass"
                            type="password"
                            required
                            value={exportPassphrase}
                            placeholder={t('vaultExportPassphrasePh')}
                            onChange={(e) => setExportPassphrase(e.target.value)}
                          />
                        </div>
                      ) : null}
                      {exportMode === 'plain' ? (
                        <div className="set-card-desc">{t('vaultExportPlainWarn')}</div>
                      ) : null}
                    </>
                  ) : null}

                  {exportErr ? <div className="msg-err">{exportErr}</div> : null}
                </div>
                <div className="dlg-f">
                  <button type="button" className="btn" disabled={exportBusy} onClick={() => setExportOpen(false)}>
                    {t('cancel')}
                  </button>
                  <button
                    type="submit"
                    className="btn go"
                    disabled={
                      exportBusy ||
                      (exportFormat === 'pebble_vault' && exportMode === 'passphrase' && !exportPassphrase.trim())
                    }
                  >
                    {t('vaultExportDownloadBtn')}
                  </button>
                </div>
              </form>
            </div>,
            document.body
          )
        : null}
      {dedupWizardOpen ? (
        <VaultDedupWizardModal
          items={items}
          protectedItemIds={protectedItemIds}
          boundRefCounts={boundRefCounts}
          lang={lang}
          onClose={() => setDedupWizardOpen(false)}
          onToast={onToast}
          onConfirm={onConfirm}
          onMutated={() => reloadVault(true)}
        />
      ) : null}

      {manualMergeOpen && selectedItems.length >= 2 ? (
        <VaultMergeCompareDialog
          items={selectedItems}
          protectedItemIds={protectedItemIds}
          boundRefCounts={boundRefCounts}
          lang={lang}
          onClose={() => setManualMergeOpen(false)}
          onMerged={async (res) => {
            setManualMergeOpen(false);
            setSelectMode(false);
            setSelectedIds([]);
            notifyMergeToast(res);
            await reloadVault(true);
          }}
        />
      ) : null}
    </div>
  );
};
