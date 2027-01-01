import type {
  HarnessQuota,
  HarnessQuotasResponse,
  QuotaBucket,
  QuotaCreditBalance,
  QuotaGroup,
  QuotaHistoryPoint,
} from '../types';
import { parseIsoMs } from './theme.ts';

export interface QuotaMachineInput {
  peerId: string;
  name: string;
  offline?: boolean;
  resp?: HarnessQuotasResponse;
  error?: string;
}

export type QuotaAccountIdentityKind = 'email' | 'team' | 'alias' | 'host';

export interface QuotaAccountIdentity {
  key: string;
  identityKind: QuotaAccountIdentityKind;
  accountDisplay: string;
  maskableAccount: boolean;
  sourceHostName?: string;
}

export interface QuotaAccountDevice {
  peerId: string;
  peerName: string;
  offline?: boolean;
  fetchedAt?: string;
}

export interface QuotaAccountIssue {
  peerId: string;
  peerName: string;
  harnessId: string;
  harnessLabel: string;
  status: 'needs_login' | 'error' | 'node_error' | string;
  account?: string;
  error?: string;
}

export interface QuotaAccountCard {
  key: string;
  harnessId: string;
  label: string;
  plan?: string;
  accountDisplay: string;
  maskableAccount: boolean;
  identityKind: QuotaAccountIdentityKind;
  sourceHostName?: string;
  devices: QuotaAccountDevice[];
  allOffline?: boolean;
  offlineHostNames?: string[];
  quota: HarnessQuota;
  fetchedAt?: string;
  partialIssues: QuotaAccountIssue[];
}

export interface QuotaAliasTarget {
  key: string;
  label: string;
}

export interface QuotaBottomIssuesSummary {
  uniqueDeviceCount: number;
  allNeedsLogin: boolean;
}

export interface QuotaAccountViewResult {
  cards: QuotaAccountCard[];
  bottomIssues: QuotaAccountIssue[];
  bottomIssuesSummary: QuotaBottomIssuesSummary;
  aliasTargets: QuotaAliasTarget[];
  latestFetchedAt: string;
  hasPendingMachines: boolean;
  allLoadedEmpty: boolean;
}

export function looksLikeEmail(raw: string): boolean {
  const s = raw.trim();
  if (!s || /[\s]/.test(s)) return false;
  const at = s.indexOf('@');
  if (at <= 0 || at !== s.lastIndexOf('@')) return false;
  const domain = s.slice(at + 1);
  const dot = domain.indexOf('.');
  return dot > 0 && dot < domain.length - 1;
}

function looksLikeSecretToken(raw: string): boolean {
  const lower = raw.trim().toLowerCase();
  return (
    lower.startsWith('sk-') ||
    lower.startsWith('xai-') ||
    lower.startsWith('pk-') ||
    lower.startsWith('rk-') ||
    lower.startsWith('ghp_') ||
    lower.startsWith('gho_') ||
    lower.startsWith('gsk_') ||
    lower.startsWith('aiza') ||
    lower.startsWith('bearer ')
  );
}

function stripHostPrefix(raw: string): string {
  const s = raw.trim();
  return s.toLowerCase().startsWith('host:') ? s.slice(5).trim() : s;
}

function parseGrokTeamId(raw: string): string {
  const s = raw.trim();
  if (!s.toLowerCase().startsWith('team:')) return '';
  return s.slice(5).trim();
}

export function lookupAccountAlias(
  aliases: Record<string, string> | undefined,
  peerId: string,
  harnessId: string,
): string {
  if (!aliases) return '';
  const pid = peerId.trim();
  const rawHid = harnessId.trim();
  const hid = rawHid.toLowerCase();
  if (!pid || !hid) return '';

  const exactLower = aliases[`${pid}:${hid}`];
  if (typeof exactLower === 'string' && exactLower.trim()) return exactLower.trim();
  if (rawHid && rawHid !== hid) {
    const exactRaw = aliases[`${pid}:${rawHid}`];
    if (typeof exactRaw === 'string' && exactRaw.trim()) return exactRaw.trim();
  }

  const wantLower = `${stripHostPrefix(pid).toLowerCase()}:${hid}`;
  for (const [k, v] of Object.entries(aliases)) {
    const ck = stripHostPrefix(k).toLowerCase();
    if (ck === wantLower && typeof v === 'string' && v.trim()) {
      return v.trim();
    }
  }
  return '';
}

export function resolveQuotaAccountIdentity(
  harnessId: string,
  peerId: string,
  peerName: string,
  rawAccount: string | undefined,
  accountAliases: Record<string, string> | undefined,
): QuotaAccountIdentity {
  const hid = harnessId.trim().toLowerCase();
  const pid = peerId.trim();
  const pName = peerName.trim() || pid;
  const acct = (rawAccount || '').trim();
  const alias = lookupAccountAlias(accountAliases, pid, harnessId);

  if (hid === 'grok') {
    const teamId = parseGrokTeamId(acct);
    if (teamId) {
      return {
        key: `${hid}:team:${teamId.toLowerCase()}`,
        identityKind: 'team',
        accountDisplay: alias || `team:${teamId}`,
        maskableAccount: true,
      };
    }
  }

  if (looksLikeEmail(acct) || ((hid === 'agy' || hid === 'codex') && acct.length > 0 && !looksLikeSecretToken(acct))) {
    return {
      key: `${hid}:acct:${acct.toLowerCase()}`,
      identityKind: 'email',
      accountDisplay: alias || acct,
      maskableAccount: true,
    };
  }

  if (alias.length > 0) {
    return {
      key: `${hid}:alias:${alias.toLowerCase()}`,
      identityKind: 'alias',
      accountDisplay: alias,
      maskableAccount: true,
    };
  }

  return {
    key: `${hid}:host:${pid.toLowerCase()}`,
    identityKind: 'host',
    accountDisplay: '',
    maskableAccount: false,
    sourceHostName: pName,
  };
}

interface LiveEntry {
  peerId: string;
  peerName: string;
  offline: boolean;
  quota: HarnessQuota;
  identity: QuotaAccountIdentity;
  fetchedAt?: string;
  fetchedAtMs: number;
  anySynthetic: boolean;
  allSynthetic: boolean;
  hasData: boolean;
}

function inspectSynthetic(q: HarnessQuota): { anySynthetic: boolean; allSynthetic: boolean } {
  let total = 0;
  let synthetic = 0;
  for (const g of q.groups || []) {
    for (const b of g.buckets || []) {
      total += 1;
      if (b.syntheticReset) synthetic += 1;
    }
  }
  return {
    anySynthetic: synthetic > 0,
    allSynthetic: total > 0 && synthetic === total,
  };
}

function compareLiveEntries(a: LiveEntry, b: LiveEntry): number {
  if (a.offline !== b.offline) return a.offline ? 1 : -1;
  if (a.anySynthetic !== b.anySynthetic) return a.anySynthetic ? 1 : -1;
  if (a.allSynthetic !== b.allSynthetic) return a.allSynthetic ? 1 : -1;
  if (a.hasData !== b.hasData) return a.hasData ? -1 : 1;
  if (a.fetchedAtMs !== b.fetchedAtMs) return b.fetchedAtMs - a.fetchedAtMs;
  const aCached = Boolean(a.quota.cached);
  const bCached = Boolean(b.quota.cached);
  if (aCached !== bCached) return aCached ? 1 : -1;
  return a.peerId.localeCompare(b.peerId);
}

function bucketMatchKey(g: QuotaGroup, b: QuotaBucket): string {
  const gk = (g.id || g.name || '').trim().toLowerCase();
  const bk = (b.id || b.label || '').trim().toLowerCase();
  return `${gk}::${bk}`;
}

export function mergeQuotaHistoryPoints(
  seriesList: ReadonlyArray<ReadonlyArray<QuotaHistoryPoint> | undefined>,
): QuotaHistoryPoint[] {
  const parsed: Array<{ ts: string; tsMs: number; pct: number }> = [];
  for (const series of seriesList) {
    if (!Array.isArray(series) || series.length === 0) continue;
    for (const pt of series) {
      if (!pt || typeof pt.ts !== 'string' || typeof pt.remainingPercent !== 'number' || !Number.isFinite(pt.remainingPercent)) {
        continue;
      }
      const tsMs = parseIsoMs(pt.ts);
      if (Number.isNaN(tsMs)) continue;
      const pct = Math.max(0, Math.min(100, pt.remainingPercent));
      parsed.push({ ts: pt.ts, tsMs, pct });
    }
  }
  if (parsed.length === 0) return [];
  parsed.sort((a, b) => (a.tsMs !== b.tsMs ? a.tsMs - b.tsMs : a.pct - b.pct));

  const out: QuotaHistoryPoint[] = [];
  let prevTsMs = Number.NaN;
  for (const item of parsed) {
    if (item.tsMs === prevTsMs && out.length > 0) {
      const last = out[out.length - 1];
      if (item.pct < last.remainingPercent) {
        out[out.length - 1] = { ts: item.ts, remainingPercent: item.pct };
      }
      continue;
    }
    prevTsMs = item.tsMs;
    out.push({ ts: item.ts, remainingPercent: item.pct });
  }
  return out;
}

function buildMergedQuota(sorted: LiveEntry[]): HarnessQuota {
  const primary = sorted[0].quota;
  if (sorted.length === 1) {
    return primary;
  }

  // Union groups and buckets across all contributing hosts in priority order
  // so no host's groups/buckets or burn history are lost during merging.
  const groupOrder: string[] = [];
  const groupTemplates = new Map<string, QuotaGroup>();
  const bucketOrderByGroup = new Map<string, string[]>();
  const bucketsByComposite = new Map<string, QuotaBucket[]>();
  const bucketsById = new Map<string, QuotaBucket[]>();
  for (const entry of sorted) {
    for (const g of entry.quota.groups || []) {
      const gk = (g.id || g.name || '').trim().toLowerCase();
      if (!groupTemplates.has(gk)) {
        groupOrder.push(gk);
        groupTemplates.set(gk, g);
        bucketOrderByGroup.set(gk, []);
      } else {
        const existing = groupTemplates.get(gk)!;
        if (!existing.description && g.description) {
          groupTemplates.set(gk, { ...existing, description: g.description });
        }
      }
      const bOrder = bucketOrderByGroup.get(gk)!;
      for (const b of g.buckets || []) {
        const compKey = bucketMatchKey(g, b);
        const list = bucketsByComposite.get(compKey);
        if (list) {
          list.push(b);
        } else {
          bucketsByComposite.set(compKey, [b]);
          bOrder.push(compKey);
        }

        const bid = (b.id || '').trim().toLowerCase();
        if (bid) {
          const idList = bucketsById.get(bid);
          if (idList) idList.push(b);
          else bucketsById.set(bid, [b]);
        }
      }
    }
  }

  const mergedGroups: QuotaGroup[] | undefined =
    groupOrder.length > 0
      ? groupOrder.map((gk) => {
          const template = groupTemplates.get(gk)!;
          const compKeys = bucketOrderByGroup.get(gk) || [];
          const buckets: QuotaBucket[] = [];
          for (const compKey of compKeys) {
            const compMatches = bucketsByComposite.get(compKey) || [];
            if (compMatches.length === 0) continue;
            const b = compMatches[0];
            const bid = (b.id || '').trim().toLowerCase();
            const idMatches = bid ? bucketsById.get(bid) || [] : [];
            const matches = compMatches.length >= idMatches.length ? compMatches : idMatches;

            // If the winning snapshot's bucket was synthetically reset, prefer the
            // highest-priority non-synthetic matching bucket from another host.
            const liveBase = b.syntheticReset
              ? matches.find((cand) => !cand.syntheticReset && typeof cand.remainingPercent === 'number') || b
              : b;

            const liveResetMs = liveBase.resetAt ? parseIsoMs(liveBase.resetAt) : Number.NaN;
            const nonSyntheticHistories = matches
              .filter((cand) => {
                if (cand.syntheticReset) return false;
                if (!Number.isNaN(liveResetMs) && cand.resetAt) {
                  const candResetMs = parseIsoMs(cand.resetAt);
                  if (!Number.isNaN(candResetMs) && candResetMs < liveResetMs - 300_000) {
                    return false;
                  }
                }
                return true;
              })
              .map((cand) => cand.history);
            const mergedHistory = mergeQuotaHistoryPoints(nonSyntheticHistories);

            buckets.push({
              ...liveBase,
              history: mergedHistory.length > 0 ? mergedHistory : liveBase.history,
            });
          }
          return {
            ...template,
            buckets,
          };
        })
      : primary.groups;

  let plan = primary.plan;
  if (!plan) {
    for (const entry of sorted) {
      if (entry.quota.plan) {
        plan = entry.quota.plan;
        break;
      }
    }
  }

  let credits: QuotaCreditBalance | undefined = primary.credits;
  if (!credits) {
    for (const entry of sorted) {
      if (entry.quota.credits) {
        credits = entry.quota.credits;
        break;
      }
    }
  }

  return {
    ...primary,
    plan,
    credits,
    groups: mergedGroups,
    fetchedAt: sorted[0].fetchedAt || primary.fetchedAt,
  };
}

export function buildQuotaAccountView(
  machines: ReadonlyArray<QuotaMachineInput>,
  accountAliases: Record<string, string> | undefined,
): QuotaAccountViewResult {
  const liveByKey = new Map<string, LiveEntry[]>();
  const pendingIssues: Array<{ key: string; issue: QuotaAccountIssue }> = [];
  const bottomIssues: QuotaAccountIssue[] = [];
  const aliasTargetMap = new Map<string, QuotaAliasTarget>();

  let latestFetchedAt = '';
  let latestFetchedMs = 0;
  let hasPendingMachines = false;

  for (const m of machines) {
    const resp = m.resp;
    const isOffline = Boolean(m.offline);
    const nodeErr = isOffline ? '' : (m.error || '').trim();
    if (!isOffline && !resp && !nodeErr) {
      hasPendingMachines = true;
    } else if (resp?.fetchedAt) {
      const ms = parseIsoMs(resp.fetchedAt);
      if (!Number.isNaN(ms) && ms > latestFetchedMs) {
        latestFetchedMs = ms;
        latestFetchedAt = resp.fetchedAt;
      }
    }

    if (nodeErr) {
      bottomIssues.push({
        peerId: m.peerId,
        peerName: m.name || m.peerId,
        harnessId: '',
        harnessLabel: '',
        status: 'node_error',
        error: nodeErr,
      });
    }

    for (const q of resp?.quotas || []) {
      if (!q.installed) continue;
      const identity = resolveQuotaAccountIdentity(
        q.harnessId,
        m.peerId,
        m.name || m.peerId,
        q.account,
        accountAliases,
      );

      if (q.status === 'ok') {
        if (identity.identityKind === 'host' || identity.identityKind === 'alias') {
          const targetKey = `${m.peerId}:${q.harnessId}`;
          if (!aliasTargetMap.has(targetKey)) {
            aliasTargetMap.set(targetKey, {
              key: targetKey,
              label: `${m.name || m.peerId} · ${q.label || q.harnessId}`,
            });
          }
        }

        const effectiveFetched = q.fetchedAt || resp?.fetchedAt;
        const parsedMs = effectiveFetched ? parseIsoMs(effectiveFetched) : Number.NaN;
        const fetchedAtMs = Number.isNaN(parsedMs) ? 0 : parsedMs;
        if (fetchedAtMs > latestFetchedMs && effectiveFetched) {
          latestFetchedMs = fetchedAtMs;
          latestFetchedAt = effectiveFetched;
        }
        const synth = inspectSynthetic(q);
        const entry: LiveEntry = {
          peerId: m.peerId,
          peerName: m.name || m.peerId,
          offline: isOffline,
          quota: q,
          identity,
          fetchedAt: effectiveFetched,
          fetchedAtMs,
          anySynthetic: synth.anySynthetic,
          allSynthetic: synth.allSynthetic,
          hasData: Boolean((q.groups && q.groups.length > 0) || q.credits),
        };
        const bucket = liveByKey.get(identity.key);
        if (bucket) bucket.push(entry);
        else liveByKey.set(identity.key, [entry]);
      } else if (!isOffline && (q.status === 'needs_login' || q.status === 'error')) {
        const trimmedAcct = (q.account || '').trim();
        pendingIssues.push({
          key: identity.key,
          issue: {
            peerId: m.peerId,
            peerName: m.name || m.peerId,
            harnessId: q.harnessId,
            harnessLabel: q.label || q.harnessId,
            status: q.status,
            account: trimmedAcct && !looksLikeSecretToken(trimmedAcct) ? trimmedAcct : undefined,
            error: (q.error || '').trim() || undefined,
          },
        });
      }
    }
  }

  const cardByKey = new Map<string, QuotaAccountCard>();
  const cards: QuotaAccountCard[] = [];

  for (const [key, entries] of liveByKey.entries()) {
    const sorted = [...entries].sort(compareLiveEntries);
    const primary = sorted[0];
    const mergedQuota = buildMergedQuota(sorted);

    const deviceMap = new Map<string, QuotaAccountDevice>();
    for (const e of sorted) {
      const dk = e.peerId.toLowerCase();
      if (!deviceMap.has(dk)) {
        deviceMap.set(dk, {
          peerId: e.peerId,
          peerName: e.peerName,
          offline: e.offline,
          fetchedAt: e.fetchedAt,
        });
      }
    }
    const devices = Array.from(deviceMap.values()).sort((a, b) =>
      (a.peerName || a.peerId).localeCompare(b.peerName || b.peerId),
    );
    const offlineHostNames = devices.filter((d) => d.offline).map((d) => d.peerName || d.peerId);
    const allOffline = devices.length > 0 && devices.every((d) => d.offline);

    const card: QuotaAccountCard = {
      key,
      harnessId: primary.quota.harnessId,
      label: primary.quota.label || primary.quota.harnessId,
      plan: mergedQuota.plan,
      accountDisplay: primary.identity.accountDisplay,
      maskableAccount: primary.identity.maskableAccount,
      identityKind: primary.identity.identityKind,
      sourceHostName: primary.identity.identityKind === 'host' ? primary.identity.sourceHostName : undefined,
      devices,
      allOffline,
      offlineHostNames,
      quota: mergedQuota,
      fetchedAt: primary.fetchedAt,
      partialIssues: [],
    };
    cardByKey.set(key, card);
    cards.push(card);
  }

  for (const { key, issue } of pendingIssues) {
    const matchedCard = cardByKey.get(key);
    if (matchedCard) {
      matchedCard.partialIssues.push(issue);
    } else {
      bottomIssues.push(issue);
    }
  }

  const compareIssues = (a: QuotaAccountIssue, b: QuotaAccountIssue): number => {
    const pCmp = (a.peerName || a.peerId).localeCompare(b.peerName || b.peerId);
    if (pCmp !== 0) return pCmp;
    const hCmp = (a.harnessLabel || a.harnessId).localeCompare(b.harnessLabel || b.harnessId);
    if (hCmp !== 0) return hCmp;
    return a.status.localeCompare(b.status);
  };

  for (const card of cards) {
    card.partialIssues.sort(compareIssues);
  }
  bottomIssues.sort(compareIssues);

  cards.sort((a, b) => {
    const lCmp = a.label.localeCompare(b.label, undefined, { sensitivity: 'base' });
    if (lCmp !== 0) return lCmp;
    const aSub = a.accountDisplay || a.sourceHostName || '';
    const bSub = b.accountDisplay || b.sourceHostName || '';
    const sCmp = aSub.localeCompare(bSub, undefined, { sensitivity: 'base' });
    if (sCmp !== 0) return sCmp;
    return a.key.localeCompare(b.key);
  });

  const uniqueIssueDevices = new Set(bottomIssues.map((i) => i.peerId.toLowerCase()));
  const bottomIssuesSummary: QuotaBottomIssuesSummary = {
    uniqueDeviceCount: uniqueIssueDevices.size,
    allNeedsLogin: bottomIssues.length > 0 && bottomIssues.every((i) => i.status === 'needs_login'),
  };

  const aliasTargets = Array.from(aliasTargetMap.values()).sort((a, b) => a.label.localeCompare(b.label));
  const allLoadedEmpty =
    machines.length > 0 &&
    !hasPendingMachines &&
    cards.length === 0 &&
    bottomIssues.length === 0;

  return {
    cards,
    bottomIssues,
    bottomIssuesSummary,
    aliasTargets,
    latestFetchedAt,
    hasPendingMachines,
    allLoadedEmpty,
  };
}
