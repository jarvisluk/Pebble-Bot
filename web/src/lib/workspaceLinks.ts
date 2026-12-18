export type MarkdownHrefKind = 'external' | 'file' | 'unsafe'; export interface WorkspaceLinkContext { botId?: string; botWorkspace?: string; currentFilePath?: string; } export type ResolvedWorkspaceLink = | { kind: 'file' | 'files'; relPath: string; } | { kind: 'unmapped_file'; path: string; }; export interface ParsedLoopbackLink { port: number; path: string; hostname: string; rawUrl: string; } const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '0.0.0.0', '::1', '[::1]']);
export function parseLoopbackHttpLink(rawHref: string): ParsedLoopbackLink | null {
  const trimmed = String(rawHref || '').trim();
  const len = trimmed.length;
  if (len < 10) return null;
  let schemeLen = 0;
  if (startsWithAsciiCI(trimmed, 'http://', 0)) schemeLen = 7;
  else if (startsWithAsciiCI(trimmed, 'https://', 0)) schemeLen = 8;
  else return null;
  // Fast reject & zero-URL-alloc fast path for standard loopback hosts
  const c0 = trimmed.charCodeAt(schemeLen);
  let fastHost = '';
  let portStart = -1;
  if ((c0 === 108 || c0 === 76) && startsWithAsciiCI(trimmed, 'localhost:', schemeLen)) {
    fastHost = 'localhost';
    portStart = schemeLen + 10;
  } else if (c0 === 49 && trimmed.startsWith('127.0.0.1:', schemeLen)) {
    fastHost = '127.0.0.1';
    portStart = schemeLen + 10;
  } else if (c0 === 48 && trimmed.startsWith('0.0.0.0:', schemeLen)) {
    fastHost = '0.0.0.0';
    portStart = schemeLen + 8;
  } else if (c0 === 91 && trimmed.startsWith('[::1]:', schemeLen)) {
    fastHost = '::1';
    portStart = schemeLen + 6;
  }
  if (portStart !== -1) {
    let i = portStart;
    if (i < len) {
      const firstDigit = trimmed.charCodeAt(i);
      if (firstDigit >= 49 && firstDigit <= 57) {
        let port = firstDigit - 48;
        i += 1;
        while (i < len) {
          const d = trimmed.charCodeAt(i);
          if (d >= 48 && d <= 57) {
            port = port * 10 + (d - 48);
            i += 1;
            if (port > 65535) break;
          } else {
            break;
          }
        }
        if (port >= 1 && port <= 65535) {
          const nextCh = i < len ? trimmed.charCodeAt(i) : 0;
          if (i === len || nextCh === 47 || nextCh === 63 || nextCh === 35) {
            // Match WHATWG URL behavior: default ports (http:80, https:443) clear u.port.
            if ((schemeLen === 7 && port === 80) || (schemeLen === 8 && port === 443)) {
              return null;
            }
            if (i === len) {
              return { port, path: '/', hostname: fastHost, rawUrl: trimmed };
            }
            // Verify tail is clean printable ASCII without dot-segments or characters URL() would percent-encode.
            let fastPathOk = true;
            let inPath = nextCh === 47;
            for (let k = i; k < len; k += 1) {
              const cc = trimmed.charCodeAt(k);
              if (cc <= 32 || cc >= 127 || cc === 92 || cc === 34 || cc === 60 || cc === 62 || cc === 96) {
                fastPathOk = false;
                break;
              }
              if (inPath) {
                if (cc === 63 || cc === 35) {
                  inPath = false;
                } else if (cc === 46 && k > i && trimmed.charCodeAt(k - 1) === 47) {
                  // Potential /./ or /../ dot-segment; defer to URL parser for normalization.
                  fastPathOk = false;
                  break;
                }
              }
            }
            if (fastPathOk) {
              const tail = trimmed.slice(i);
              return {
                port,
                path: nextCh === 47 ? tail : `/${tail}`,
                hostname: fastHost,
                rawUrl: trimmed,
              };
            }
          }
        }
      }
    }
  } else {
    // Allow userinfo@loopback (rare) to fall through to URL parser
    const slashIdx = trimmed.indexOf('/', schemeLen);
    const atIdx = trimmed.indexOf('@', schemeLen);
    if (atIdx === -1 || (slashIdx !== -1 && atIdx > slashIdx)) return null;
  }
  try {
    const u = new URL(trimmed);
    const host = u.hostname.toLowerCase();
    if (!LOOPBACK_HOSTS.has(host)) return null;
    if (!u.port) return null;
    const port = Number(u.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
    const path = `${u.pathname || '/'}${u.search || ''}${u.hash || ''}`;
    return { port, path: path.startsWith('/') ? path : `/${path}`, hostname: host.replace(/^\[|\]$/g, ''), rawUrl: trimmed };
  } catch {
    return null;
  }
}
function startsWithAsciiCI(str: string, lowerPrefix: string, offset = 0): boolean {
  const plen = lowerPrefix.length;
  if (str.length - offset < plen) return false;
  for (let i = 0; i < plen; i += 1) {
    let c = str.charCodeAt(offset + i);
    if (c >= 65 && c <= 90) c |= 32;
    if (c !== lowerPrefix.charCodeAt(i)) return false;
  }
  return true;
}
export function classifyMarkdownHref(rawUrl: string, allowMailto = true): MarkdownHrefKind {
  const trimmed = typeof rawUrl === 'string' ? rawUrl.trim() : String(rawUrl || '').trim();
  const len = trimmed.length;
  if (len === 0) return 'unsafe';
  const raw0 = trimmed.charCodeAt(0);
  if (len >= 7) {
    if (raw0 === 104) {
      if (trimmed.startsWith('https://') || trimmed.startsWith('http://')) return 'external';
      if (startsWithAsciiCI(trimmed, 'https://') || startsWithAsciiCI(trimmed, 'http://')) return 'external';
    } else if (raw0 === 102) {
      if (trimmed.startsWith('file://') || startsWithAsciiCI(trimmed, 'file://')) return 'file';
    } else if (allowMailto && raw0 === 109) {
      if (trimmed.startsWith('mailto:') || startsWithAsciiCI(trimmed, 'mailto:')) return 'external';
    } else if (raw0 === 72) {
      if (startsWithAsciiCI(trimmed, 'https://') || startsWithAsciiCI(trimmed, 'http://')) return 'external';
    } else if (raw0 === 70) {
      if (startsWithAsciiCI(trimmed, 'file://')) return 'file';
    } else if (allowMailto && raw0 === 77) {
      if (startsWithAsciiCI(trimmed, 'mailto:')) return 'external';
    }
  }
  if (raw0 === 35 || (raw0 === 47 && len > 1 && trimmed.charCodeAt(1) === 47)) {
    return 'unsafe';
  }
  let seenDelimiter = false;
  for (let i = 0; i < len; i += 1) {
    const c = trimmed.charCodeAt(i);
    if (c <= 0x1f) return 'unsafe';
    if (!seenDelimiter) {
      if (c === 47 || c === 63 || c === 35) {
        seenDelimiter = true;
      } else if (c === 58) {
        return 'unsafe';
      }
    }
  }
  return 'file';
}
const RE_PCT_SEQ = /%[0-9a-fA-F]{2}(?:%[0-9a-fA-F]{2})*/g;
const RE_BACKSLASH = /\\/g;
const RE_MULTI_SLASH = /\/{2,}/g;
function safeDecodeURIComponent(s: string): string { if (s.indexOf('%') === -1) return s; return s.replace(RE_PCT_SEQ, (seq) => { try { return decodeURIComponent(seq); } catch { return seq; } }); }
function stripQueryAndHash(raw: string): string { const hashIdx = raw.indexOf('#'); const noHash = hashIdx === -1 ? raw : raw.slice(0, hashIdx); const qIdx = noHash.indexOf('?'); return qIdx === -1 ? noHash : noHash.slice(0, qIdx); }
function normalizeSlashes(p: string): string { if (p.indexOf('\\') === -1 && p.indexOf('//') === -1) return p; return p.replace(RE_BACKSLASH, '/').replace(RE_MULTI_SLASH, '/'); }
function stripLeadingSlashes(p: string): string { let i = 0; while (i < p.length && p.charCodeAt(i) === 47) i += 1; return i === 0 ? p : p.slice(i); }
function normalizePathSegments(rel: string): string | null { const parts = rel.split('/'); const out: string[] = []; for (let i = 0; i < parts.length; i += 1) { const part = parts[i]; if (!part || part === '.') continue; if (part === '..') { if (out.length === 0) return null; out.pop(); continue; } out.push(part); } return out.join('/'); }
function extractFileUrlPath(rawHref: string): string {
  const t = rawHref.trim();
  let rest = startsWithAsciiCI(t, 'file://', 0) ? t.slice(7) : t;
  if (startsWithAsciiCI(rest, 'localhost/', 0)) { rest = rest.slice(9); }
  rest = stripQueryAndHash(rest);
  rest = safeDecodeURIComponent(rest);
  rest = normalizeSlashes(rest);
  if (rest.length >= 3 && rest.charCodeAt(0) === 47 && rest.charCodeAt(2) === 58 && (rest.length === 3 || rest.charCodeAt(3) === 47)) {
    const d = rest.charCodeAt(1) | 32;
    if (d >= 97 && d <= 122 && rest.length >= 4 && rest.charCodeAt(3) === 47) { rest = rest.slice(1); }
  }
  return rest;
}
function trimTrailingSlash(p: string): string {
  if (p.length <= 1) return p;
  let end = p.length;
  while (end > 0 && p.charCodeAt(end - 1) === 47) end -= 1;
  return end === p.length ? p : p.slice(0, end);
}
function parentDirOf(p: string): string { const clean = trimTrailingSlash(p); const idx = clean.lastIndexOf('/'); if (idx <= 0) return ''; return clean.slice(0, idx); }
export function resolveWorkspaceLink(
  rawHref: string, ctx: WorkspaceLinkContext = {}
): ResolvedWorkspaceLink | null {
  const trimmed = String(rawHref || '').trim(); if (!trimmed) return null; const kind = classifyMarkdownHref(trimmed, true); if (kind !== 'file') return null; const isFileUrl = startsWithAsciiCI(trimmed, 'file://', 0); if (!isFileUrl) { const rawPath = safeDecodeURIComponent(stripQueryAndHash(trimmed)); const isExplicitDir = rawPath.endsWith('/') || rawPath === '.' || rawPath === './'; const baseDir = ctx.currentFilePath ? ctx.currentFilePath.includes('/') ? ctx.currentFilePath.slice(0, ctx.currentFilePath.lastIndexOf('/')) : '' : ''; const joined = rawPath.startsWith('/') || !baseDir ? stripLeadingSlashes(rawPath) : `${baseDir}/${rawPath}`; const cleanRel = normalizePathSegments(normalizeSlashes(joined)); if (cleanRel === null) { return { kind: 'unmapped_file', path: rawPath }; } if (!cleanRel || isExplicitDir) { return { kind: 'files', relPath: cleanRel }; } return { kind: 'file', relPath: cleanRel }; } const decoded = extractFileUrlPath(trimmed); const isExplicitDir = decoded.endsWith('/'); const cleanAbs = trimTrailingSlash(decoded);
  const wsNorm = ctx.botWorkspace ? trimTrailingSlash(normalizeSlashes(ctx.botWorkspace.trim())) : ''; const botId = (ctx.botId || '').trim(); let mappedRel: string | null = null; if (wsNorm) { if (cleanAbs === wsNorm) { mappedRel = ''; } else if (cleanAbs.startsWith(`${wsNorm}/`)) { mappedRel = cleanAbs.slice(wsNorm.length + 1); } else { const wsParent = parentDirOf(wsNorm); const sharedRoot = wsParent ? `${wsParent}/_shared` : ''; if (sharedRoot && cleanAbs === sharedRoot) { mappedRel = '_shared'; } else if (sharedRoot && cleanAbs.startsWith(`${sharedRoot}/`)) { mappedRel = `_shared/${cleanAbs.slice(sharedRoot.length + 1)}`; } } }
  if (mappedRel === null) { const sharedMarker = '/workspaces/_shared/'; const sharedIdx = cleanAbs.indexOf(sharedMarker); if (sharedIdx !== -1) { mappedRel = `_shared/${cleanAbs.slice(sharedIdx + sharedMarker.length)}`; } else if (cleanAbs.endsWith('/workspaces/_shared')) { mappedRel = '_shared'; } else if (botId) { const botMarker = `/workspaces/${botId}/`; const botIdx = cleanAbs.indexOf(botMarker); if (botIdx !== -1) { mappedRel = cleanAbs.slice(botIdx + botMarker.length); } else if (cleanAbs.endsWith(`/workspaces/${botId}`)) { mappedRel = ''; } } } if (mappedRel === null) { return { kind: 'unmapped_file', path: decoded }; } const cleanRel = normalizePathSegments(mappedRel); if (cleanRel === null) { return { kind: 'unmapped_file', path: decoded }; } if (isExplicitDir || cleanRel === '' || cleanRel === '_shared') { return { kind: 'files', relPath: cleanRel }; } return { kind: 'file', relPath: cleanRel };
}
