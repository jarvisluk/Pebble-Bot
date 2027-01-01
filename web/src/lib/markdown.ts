import { classifyMarkdownHref } from './workspaceLinks.ts';
import { highlightCodeForMarkdown, onSyntaxHighlighterReady } from './syntaxHighlightLoader.ts';
export function escHtml(s: unknown): string {
  const str = String(s ?? '');
  const len = str.length;
  let out = '';
  let last = 0;
  for (let i = 0; i < len; i += 1) {
    const c = str.charCodeAt(i);
    let rep: string;
    if (c === 38) rep = '&amp;';
    else if (c === 60) rep = '&lt;';
    else if (c === 62) rep = '&gt;';
    else if (c === 34) rep = '&quot;';
    else if (c === 39) rep = '&#39;';
    else continue;
    if (i > last) out += str.slice(last, i);
    out += rep;
    last = i + 1;
  }
  if (last === 0) return str;
  if (last < len) out += str.slice(last);
  return out;
}
const WORD_CHAR_RE = /[\p{L}\p{N}_]/u; const SPACE_CHAR_RE = /\s/; const NUMERIC_MATH_RE = /^\d+(?:[.,]\d+)?$/; const INLINE_MD_SPECIAL_RE = /[\\`<![$*_~]|https?:\/\//; const URL_PREV_RE = /[\s([:：，。、；！？（「『【《]/; // i18n:allow-cjk
const LINK_TITLE_RE = /\s+(?:"[^"]*"|'[^']*')\s*$/; const DETAILS_CLOSE_TAIL_RE = /<\/details>\s*$/i; const DETAILS_SUMMARY_RE = /<summary>([\s\S]*?)<\/summary>/i; const SPLIT_WS_RE = /\s+/;
const TRAILING_PUNCT_CHARS = '.,;:!?。，；：！？、）】」』》"\''; // i18n:allow-cjk
const TRAILING_PUNCT_CODE_SET = new Set<number>();
for (let i = 0; i < TRAILING_PUNCT_CHARS.length; i += 1) {
  TRAILING_PUNCT_CODE_SET.add(TRAILING_PUNCT_CHARS.charCodeAt(i));
}
const ESCAPABLE_PUNCT_LUT = new Uint8Array(128);
for (const ch of '\\`*_{}[]()#+-.!|>~$') ESCAPABLE_PUNCT_LUT[ch.charCodeAt(0)] = 1;
const INLINE_TRIGGER_LUT = new Uint8Array(128);
for (const ch of '\\`<![$*_~h') INLINE_TRIGGER_LUT[ch.charCodeAt(0)] = 1;
function isSpaceCode(code: number): boolean { return code <= 32 ? (code === 32 || (code >= 9 && code <= 13)) : (code >= 160 && SPACE_CHAR_RE.test(String.fromCharCode(code))); }
function isDigitCode(code: number): boolean { return code >= 48 && code <= 57; }
function isEscapablePunctCode(code: number): boolean { return code < 128 && ESCAPABLE_PUNCT_LUT[code] === 1; }
function isAsciiLetterCode(code: number): boolean { return (code >= 65 && code <= 90) || (code >= 97 && code <= 122); } function isSafeUrl(url: string, allowMailto: boolean): boolean { const lower = url.trim().toLowerCase(); if (lower.startsWith('http://') || lower.startsWith('https://')) return true; if (allowMailto && lower.startsWith('mailto:')) return true; return false; } function isWordChar(ch: string | undefined): boolean {
  if (!ch) return false;
  const c = ch.charCodeAt(0);
  if (c < 128) {
    return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95;
  }
  return WORD_CHAR_RE.test(ch);
}
const LATEX_SYMBOLS: Record<string, string> = {
  sum: '∑', prod: '∏', coprod: '∐', int: '∫', iint: '∬', oint: '∮', alpha: 'α', beta: 'β', gamma: 'γ', delta: 'δ', epsilon: 'ε', varepsilon: 'ε', zeta: 'ζ', eta: 'η', theta: 'θ', vartheta: 'ϑ', iota: 'ι', kappa: 'κ', lambda: 'λ', mu: 'μ', nu: 'ν', xi: 'ξ', pi: 'π', varpi: 'ϖ', rho: 'ρ', varrho: 'ϱ', sigma: 'σ', varsigma: 'ς', tau: 'τ', upsilon: 'υ', phi: 'φ', varphi: 'φ', chi: 'χ', psi: 'ψ', omega: 'ω', Gamma: 'Γ', Delta: 'Δ', Theta: 'Θ', Lambda: 'Λ', Xi: 'Ξ', Pi: 'Π', Sigma: 'Σ', Upsilon: 'Υ', Phi: 'Φ', Psi: 'Ψ', Omega: 'Ω', leq: '≤', le: '≤', geq: '≥', ge: '≥', neq: '≠', ne: '≠', approx: '≈', equiv: '≡', cong: '≅', sim: '∼', simeq: '≃', propto: '∝', ll: '≪', gg: '≫', prec: '≺', succ: '≻', times: '×', div: '÷', cdot: '·', pm: '±', mp: '∓', ast: '∗', star: '⋆', oplus: '⊕', otimes: '⊗', odot: '⊙', bullet: '•', infty: '∞', partial: '∂', nabla: '∇', forall: '∀', exists: '∃', nexists: '∄', in: '∈', notin: '∉', ni: '∋', subset: '⊂', subseteq: '⊆', supset: '⊃', supseteq: '⊇', nsubseteq: '⊈', cup: '∪', cap: '∩', setminus: '∖', empty: '∅', emptyset: '∅', varnothing: '∅', to: '→',
  rightarrow: '→', leftarrow: '←', leftrightarrow: '↔', Rightarrow: '⇒', Leftarrow: '⇐', Leftrightarrow: '⇔', mapsto: '↦', uparrow: '↑', downarrow: '↓', Uparrow: '⇑', Downarrow: '⇓', land: '∧', wedge: '∧', lor: '∨', vee: '∨', lnot: '¬', neg: '¬', therefore: '∴', because: '∵', implies: '⟹', iff: '⟺', dots: '…', ldots: '…', cdots: '⋯', vdots: '⋮', ddots: '⋱', angle: '∠', triangle: '△', perp: '⊥', parallel: '∥', mid: '∣', degree: '°', circ: '∘', prime: '′', aleph: 'ℵ', hbar: 'ℏ', ell: 'ℓ', Re: 'ℜ', Im: 'ℑ', wp: '℘', top: '⊤', bot: '⊥', models: '⊨', vdash: '⊢', langle: '⟨', rangle: '⟩', lfloor: '⌊', rfloor: '⌋', lceil: '⌈', rceil: '⌉', quad: '\u2003', qquad: '\u2003\u2003', ',': '\u2009', ';': '\u2005', ':': '\u2004', '!': '', '%': '%', '$': '$', '&': '&', '#': '#', '_': '_', '{': '{', '}': '}'
};
const LATEX_SYMBOLS_MAP = new Map<string, string>(Object.entries(LATEX_SYMBOLS));
const LATEX_ACCENTS: Record<string, string> = { hat: '\u0302', widehat: '\u0302', bar: '\u0304', overline: '\u0304', vec: '\u20d7', tilde: '\u0303', widetilde: '\u0303', dot: '\u0307', ddot: '\u0308' };
const LATEX_ACCENTS_MAP = new Map<string, string>(Object.entries(LATEX_ACCENTS));
const LATEX_MATH_FUNCS = new Set<string>(['sin', 'cos', 'tan', 'cot', 'sec', 'csc', 'log', 'ln', 'exp', 'lim', 'max', 'min', 'sup', 'inf', 'arg', 'det', 'dim', 'mod']);
const LATEX_SIZING_CMDS = new Set<string>(['left', 'right', 'big', 'Big', 'bigg', 'Bigg']);
function readLatexArg(src: string, pos: number): { arg: string; next: number; } { let p = pos; while (p < src.length && (src.charCodeAt(p) === 32 || src.charCodeAt(p) === 9)) p++; if (p >= src.length) return { arg: '', next: p }; if (src.charCodeAt(p) !== 123) { if (src.charCodeAt(p) === 92) { let end = p + 1; while (end < src.length && isAsciiLetterCode(src.charCodeAt(end))) end++; if (end === p + 1 && end < src.length) end++; return { arg: src.slice(p, end), next: end }; } return { arg: src[p], next: p + 1 }; } let depth = 0; const start = p + 1; for (let i = p; i < src.length; i++) { const c = src.charCodeAt(i); if (c === 92 && i + 1 < src.length) { i++; continue; } if (c === 123) depth++; else if (c === 125) { depth--; if (depth === 0) return { arg: src.slice(start, i), next: i + 1 }; } } return { arg: src.slice(start), next: src.length }; }
function renderMathHtml(expr: string, displayMode: boolean, depth = 0): string {
  if (!expr) return ''; if (depth > 8) return escHtml(expr); let out = ''; let plainStart = 0; let i = 0; const n = expr.length;
  while (i < n) {
    const c = expr.charCodeAt(i);
    if (c === 92) {
      if (i > plainStart) out += escHtml(expr.slice(plainStart, i)); if (i + 1 < n && expr.charCodeAt(i + 1) === 92) { out += displayMode ? '<br>' : ' '; i += 2; plainStart = i; continue; } if (i + 1 < n && !isAsciiLetterCode(expr.charCodeAt(i + 1))) { const sym = expr[i + 1]; const mapped = LATEX_SYMBOLS_MAP.get(sym); out += escHtml(mapped !== undefined ? mapped : sym); i += 2; plainStart = i; continue; } let end = i + 1; while (end < n && isAsciiLetterCode(expr.charCodeAt(end))) end++; const cmd = expr.slice(i + 1, end); i = end; if (LATEX_SIZING_CMDS.has(cmd)) { plainStart = i; continue; } if (cmd === 'frac' || cmd === 'dfrac' || cmd === 'tfrac') { const r1 = readLatexArg(expr, i); const r2 = readLatexArg(expr, r1.next); i = r2.next; out += `<span class="md-frac"><span class="md-frac-num">${renderMathHtml(r1.arg, false, depth + 1)}</span><span class="md-frac-den">${renderMathHtml(r2.arg, false, depth + 1)}</span></span>`; plainStart = i; continue; }
      if (cmd === 'sqrt') { if (i < n && expr.charCodeAt(i) === 91) { const closeIdx = expr.indexOf(']', i + 1); if (closeIdx !== -1) { const deg = expr.slice(i + 1, closeIdx); const r1 = readLatexArg(expr, closeIdx + 1); i = r1.next; out += `<sup class="md-math-deg">${renderMathHtml(deg, false, depth + 1)}</sup><span class="md-sqrt">√<span class="md-sqrt-rad">${renderMathHtml(r1.arg, false, depth + 1)}</span></span>`; plainStart = i; continue; } } const r1 = readLatexArg(expr, i); i = r1.next; out += `<span class="md-sqrt">√<span class="md-sqrt-rad">${renderMathHtml(r1.arg, false, depth + 1)}</span></span>`; plainStart = i; continue; } if (cmd === 'text' || cmd === 'mathrm' || cmd === 'operatorname' || cmd === 'textrm') { const r1 = readLatexArg(expr, i); i = r1.next; out += `<span class="md-math-rm">${escHtml(r1.arg)}</span>`; plainStart = i; continue; } if (cmd === 'mathbf' || cmd === 'boldsymbol' || cmd === 'textbf') { const r1 = readLatexArg(expr, i); i = r1.next; out += `<strong>${renderMathHtml(r1.arg, false, depth + 1)}</strong>`; plainStart = i; continue; } if (cmd === 'mathbb' || cmd === 'mathcal') { const r1 = readLatexArg(expr, i); i = r1.next; out += `<span class="md-math-rm">${escHtml(r1.arg)}</span>`; plainStart = i; continue; } const accent = LATEX_ACCENTS_MAP.get(cmd); if (accent !== undefined) { const r1 = readLatexArg(expr, i); i = r1.next; const inner = renderMathHtml(r1.arg, false, depth + 1); out += `${inner}${accent}`; plainStart = i; continue; } if (cmd === 'binom') { const r1 = readLatexArg(expr, i); const r2 = readLatexArg(expr, r1.next); i = r2.next; out += `(${renderMathHtml(r1.arg, false, depth + 1)} ; ${renderMathHtml(r2.arg, false, depth + 1)})`; plainStart = i; continue; }
      if (LATEX_MATH_FUNCS.has(cmd)) { out += `<span class="md-math-rm">${escHtml(cmd)}</span>`; plainStart = i; continue; } const symVal = LATEX_SYMBOLS_MAP.get(cmd); if (symVal !== undefined) { out += escHtml(symVal); } else { out += `<span class="md-math-rm">${escHtml(cmd)}</span>`; } plainStart = i; continue;
    }
    if (c === 94 || c === 95) { if (i > plainStart) out += escHtml(expr.slice(plainStart, i)); const r1 = readLatexArg(expr, i + 1); i = r1.next; const tag = c === 94 ? 'sup' : 'sub'; out += `<${tag}>${renderMathHtml(r1.arg, false, depth + 1)}</${tag}>`; plainStart = i; continue; } if (c === 123) { if (i > plainStart) out += escHtml(expr.slice(plainStart, i)); const r1 = readLatexArg(expr, i); i = r1.next; out += renderMathHtml(r1.arg, false, depth + 1); plainStart = i; continue; } if (c === 125) { if (i > plainStart) out += escHtml(expr.slice(plainStart, i)); i++; plainStart = i; continue; } if (c === 10) { if (i > plainStart) out += escHtml(expr.slice(plainStart, i)); out += displayMode ? '<br>' : ' '; i++; plainStart = i; continue; } i++;
  }
  if (plainStart === 0) return escHtml(expr); if (plainStart < n) out += escHtml(expr.slice(plainStart)); return out;
}
function findClosingDelimiter(src: string, from: number, delim: string, checkWordBoundary: boolean): number {
  const firstCode = delim.charCodeAt(0);
  const delimLen = delim.length;
  const maxIdx = src.length - delimLen;
  let noCloseTickMask = 0;
  let noCloseTickSet: Set<number> | null = null;
  let i = from;
  while (i <= maxIdx) {
    const code = src.charCodeAt(i);
    if (code === 92 && i + 1 < src.length) { i += 2; continue; }
    if (code === 96) {
      let ticks = 0;
      while (i + ticks < src.length && src.charCodeAt(i + ticks) === 96) ticks++;
      const knownUnclosed = ticks <= 30 ? (noCloseTickMask & (1 << (ticks - 1))) !== 0 : Boolean(noCloseTickSet?.has(ticks));
      if (!knownUnclosed) {
        const marker = ticks === 1 ? '`' : '`'.repeat(ticks);
        const end = src.indexOf(marker, i + ticks);
        if (end !== -1) { i = end + ticks; continue; }
        if (ticks <= 30) noCloseTickMask |= 1 << (ticks - 1);
        else { if (!noCloseTickSet) noCloseTickSet = new Set(); noCloseTickSet.add(ticks); }
      }
      i += ticks;
      continue;
    }
    if (code === firstCode && (delimLen === 1 || src.startsWith(delim, i))) {
      if (i > 0 && !isSpaceCode(src.charCodeAt(i - 1))) {
        if (!checkWordBoundary || !isWordChar(src[i + delimLen])) {
          return i;
        }
      }
    }
    i++;
  }
  return -1;
}
function buildLineParenMap(src: string, lineStart: number, lineEnd: number): Map<number, number> {
  const map = new Map<number, number>();
  const stack: number[] = [];
  for (let k = lineStart; k < lineEnd; k += 1) {
    const c = src.charCodeAt(k);
    if (c === 92 && k + 1 < lineEnd) { k += 1; continue; }
    if (c === 40) stack.push(k);
    else if (c === 41 && stack.length > 0) map.set(stack.pop()!, k);
  }
  return map;
}
function parseLinkTarget(rawInsideParens: string): string { const trimmed = rawInsideParens.trim(); if (!trimmed) return ''; if (trimmed.startsWith('<')) { const endAngle = trimmed.indexOf('>'); if (endAngle > 1) return trimmed.slice(1, endAngle).trim(); } const withoutTitle = trimmed.replace(LINK_TITLE_RE, '').trim(); if (withoutTitle.toLowerCase().startsWith('file://')) { return withoutTitle; } const spaceIdx = withoutTitle.search(SPACE_CHAR_RE); return spaceIdx === -1 ? withoutTitle : withoutTitle.slice(0, spaceIdx); }
function renderAnchorHtml(href: string, innerHtml: string): string | null { const kind = classifyMarkdownHref(href, true); if (kind === 'external') { const safe = escHtml(href); return `<a href="${safe}" target="_blank" rel="noopener noreferrer">${innerHtml}</a>`; } if (kind === 'file') { const safe = escHtml(href); return `<a href="#" class="md-file-link" data-md-href="${safe}" title="${safe}">${innerHtml}</a>`; } return null; } function splitTrailingPunct(url: string): { url: string; trailing: string; } {
  let end = url.length;
  let parenBalance: number | null = null;
  while (end > 0) {
    const code = url.charCodeAt(end - 1);
    if (TRAILING_PUNCT_CODE_SET.has(code)) {
      end -= 1;
    } else if (code === 41) {
      if (parenBalance === null) {
        let bal = 0;
        for (let k = 0; k < end; k += 1) {
          const c = url.charCodeAt(k);
          if (c === 40) bal += 1;
          else if (c === 41) bal -= 1;
        }
        parenBalance = bal;
      }
      if (parenBalance < 0) {
        end -= 1;
        parenBalance += 1;
      } else {
        break;
      }
    } else {
      break;
    }
  }
  if (end === url.length) return { url, trailing: '' };
  return { url: url.slice(0, end), trailing: url.slice(end) };
} const BR_TAG_Y_RE = /<br\s*\/?>/iy; const SAFE_INLINE_TAG_Y_RE = /<(sup|sub|u|s|del|b|strong|i|em|code|kbd|mark)>([\s\S]*?)<\/\1>/iy; const SAFE_ANCHOR_TAG_Y_RE = /<a\s+[^>]*href\s*=\s*(?:"([^">]+)"|'([^'>]+)')[^>]*>([\s\S]*?)<\/a>/iy; const HREF_SEARCH_RE = /href\s*=/ig; const AUTO_LINK_Y_RE = /<((?:https?:\/\/|mailto:|file:\/\/)[^>\s]+)>/iy; const FOOTNOTE_REF_Y_RE = /\[\^([^\]]+)\](?!:)/y; const BARE_URL_Y_RE = /https?:\/\/[^\s<]+/y; const RUNNABLE_SHELL_LANGS = new Set(['bash', 'sh', 'zsh', 'shell', 'console', 'fish', 'powershell', 'pwsh', 'cmd']);
export function isRunnableShellLang(lang: string): boolean { const token = String(lang || '').trim().split(SPLIT_WS_RE)[0]?.toLowerCase() || ''; return RUNNABLE_SHELL_LANGS.has(token); } export interface MarkdownLabels { details?: string; image?: string; run?: string; }
function inlineMd(src: string, depth = 0, imageLabel = 'Image'): string {
  if (!src) return ''; if (depth > 8 || !INLINE_MD_SPECIAL_RE.test(src)) return escHtml(src); let out = ''; let plainStart = 0; let i = 0; const n = src.length; let noCloseMask = 0; let noCloseTickMask = 0; let noCloseTickSet: Set<number> | null = null; let noCloseParenUntil = -1; let noCloseDollarUntil = -1; let parenMapLineStart = -1; let parenMapLineEnd = -1; let parenMap: Map<number, number> | null = null; let noCloseTagSet: Set<string> | null = null; let nextCloseBracket = -2; let invalidLinkBracket = -1; let nextGt = -2; let nextHref = -2; let lastAnchorClose = -2;
  const resolveMatchingParen = (openIdx: number): number => {
    if (parenMap !== null && openIdx >= parenMapLineStart && openIdx < parenMapLineEnd) {
      return parenMap.get(openIdx) ?? -1;
    }
    let d = 0;
    const limit = Math.min(n, openIdx + 64);
    let k = openIdx;
    while (k < limit) {
      const c = src.charCodeAt(k);
      if (c === 92 && k + 1 < n) { k += 2; continue; }
      if (c === 40) d += 1;
      else if (c === 41) { d -= 1; if (d === 0) return k; }
      else if (c === 10) return -1;
      k += 1;
    }
    if (k >= n) return -1;
    const ls = src.lastIndexOf('\n', openIdx);
    parenMapLineStart = ls === -1 ? 0 : ls + 1;
    const le = src.indexOf('\n', openIdx);
    parenMapLineEnd = le === -1 ? n : le;
    parenMap = buildLineParenMap(src, parenMapLineStart, parenMapLineEnd);
    return parenMap.get(openIdx) ?? -1;
  };
  while (i < n) {
    const code = src.charCodeAt(i);
    if (code >= 128 || INLINE_TRIGGER_LUT[code] === 0) { i++; continue; }
    const ch = src[i]; if (code === 92 && i + 1 < n && isEscapablePunctCode(src.charCodeAt(i + 1))) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += escHtml(src[i + 1]); i += 2; plainStart = i; continue; } if (ch === '`') { let ticks = 0; while (i + ticks < n && src[i + ticks] === '`') ticks++; const knownUnclosed = ticks <= 30 ? (noCloseTickMask & (1 << (ticks - 1))) !== 0 : Boolean(noCloseTickSet?.has(ticks)); if (!knownUnclosed) { const marker = ticks === 1 ? '`' : '`'.repeat(ticks); const end = src.indexOf(marker, i + ticks); if (end !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); let content = src.slice(i + ticks, end); if (ticks >= 2 && content.startsWith(' ') && content.endsWith(' ') && content.trim().length > 0) { content = content.slice(1, -1); } out += `<code>${escHtml(content)}</code>`; i = end + ticks; plainStart = i; continue; } if (ticks <= 30) noCloseTickMask |= 1 << (ticks - 1); else { if (!noCloseTickSet) noCloseTickSet = new Set(); noCloseTickSet.add(ticks); } } i += ticks; continue; }
    if (ch === '<' && i + 2 < n && isAsciiLetterCode(src.charCodeAt(i + 1))) {
      const c1 = src.charCodeAt(i + 1) | 32; if (c1 === 98) { BR_TAG_Y_RE.lastIndex = i; const brMatch = BR_TAG_Y_RE.exec(src); if (brMatch) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += '<br>'; i += brMatch[0].length; plainStart = i; continue; } } if ((noCloseMask & 1024) === 0) { let gt = -1; const gtLimit = Math.min(n, i + 8); for (let k = i + 2; k < gtLimit; k += 1) { if (src.charCodeAt(k) === 62) { gt = k; break; } } const openTag = gt > i + 1 ? src.slice(i + 1, gt).toLowerCase() : ''; if (openTag && (!noCloseTagSet || !noCloseTagSet.has(openTag))) { SAFE_INLINE_TAG_Y_RE.lastIndex = i; const safeTagMatch = SAFE_INLINE_TAG_Y_RE.exec(src); if (safeTagMatch) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); const tag = safeTagMatch[1].toLowerCase(); const inner = safeTagMatch[2]; const matchLen = safeTagMatch[0].length; const renderedInner = (tag === 'code' || tag === 'kbd') ? escHtml(inner) : inlineMd(inner, depth + 1, imageLabel); out += `<${tag}>${renderedInner}</${tag}>`; i += matchLen; plainStart = i; continue; } if (src.indexOf('</', gt + 1) === -1) { noCloseMask |= 1024; } else { if (!noCloseTagSet) noCloseTagSet = new Set(); noCloseTagSet.add(openTag); } } }
      if (c1 === 97 && i + 3 < n && isSpaceCode(src.charCodeAt(i + 2)) && (noCloseMask & 1024) === 0 && (!noCloseTagSet || !noCloseTagSet.has('a'))) { if (nextGt === -2 || (nextGt !== -1 && nextGt < i + 3)) { nextGt = src.indexOf('>', i + 3); } if (nextGt === -1) { noCloseMask |= 1024; } else { if (nextHref === -2 || (nextHref !== -1 && nextHref < i + 3)) { HREF_SEARCH_RE.lastIndex = i + 3; const hm = HREF_SEARCH_RE.exec(src); nextHref = hm ? hm.index : -1; } if (nextHref === -1) { if (!noCloseTagSet) noCloseTagSet = new Set(); noCloseTagSet.add('a'); } else if (nextHref < nextGt) { SAFE_ANCHOR_TAG_Y_RE.lastIndex = i; const anchorMatch = SAFE_ANCHOR_TAG_Y_RE.exec(src); if (anchorMatch) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); const href = (anchorMatch[1] ?? anchorMatch[2] ?? '').trim(); const inner = anchorMatch[3] ?? ''; const matchLen = anchorMatch[0].length; const renderedInner = inlineMd(inner, depth + 1, imageLabel); const anchorHtml = renderAnchorHtml(href, renderedInner); out += anchorHtml ?? renderedInner; i += matchLen; plainStart = i; continue; } if (lastAnchorClose === -2) { lastAnchorClose = -1; for (let k = n - 4; k >= i + 2; k -= 1) { if (src.charCodeAt(k) === 60 && src.charCodeAt(k + 1) === 47 && (src.charCodeAt(k + 2) | 32) === 97 && src.charCodeAt(k + 3) === 62) { lastAnchorClose = k; break; } } } if (lastAnchorClose <= i + 2) { if (!noCloseTagSet) noCloseTagSet = new Set(); noCloseTagSet.add('a'); } } } } if (c1 === 104 || c1 === 109 || c1 === 102) { AUTO_LINK_Y_RE.lastIndex = i; const autoMatch = AUTO_LINK_Y_RE.exec(src); if (autoMatch) { const url = autoMatch[1]; const anchorHtml = renderAnchorHtml(url, escHtml(url)); if (anchorHtml) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += anchorHtml; i += autoMatch[0].length; plainStart = i; continue; } } }
    }
    if (ch === '!' && i + 1 < n && src[i + 1] === '[' && (noCloseMask & 256) === 0) { if (nextCloseBracket === -2 || (nextCloseBracket !== -1 && nextCloseBracket < i + 2)) { nextCloseBracket = src.indexOf(']', i + 2); } const closeBracket = nextCloseBracket; if (closeBracket === -1) { noCloseMask |= 256; } else if (closeBracket + 1 < n && src[closeBracket + 1] === '(' && (noCloseMask & 512) === 0 && closeBracket + 1 >= noCloseParenUntil) { const closeParen = resolveMatchingParen(closeBracket + 1); if (closeParen !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); const alt = src.slice(i + 2, closeBracket).trim(); const url = parseLinkTarget(src.slice(closeBracket + 2, closeParen)); const isMediaImgUrl = url.trim().startsWith('/api/media/') && !url.includes('..'); if (isSafeUrl(url, false) || isMediaImgUrl) { const safeUrl = escHtml(url); const safeAlt = escHtml(alt || 'image'); out += `<a href="${safeUrl}" target="_blank" rel="noopener noreferrer"><img class="md-img" src="${safeUrl}" alt="${safeAlt}" loading="lazy"></a>`; } else { out += `<span class="md-img-fallback">${escHtml(alt ? `[${imageLabel}: ${alt}]` : `[${imageLabel}]`)}</span>`; } i = closeParen + 1; plainStart = i; continue; } else { const nextRp = src.indexOf(')', closeBracket + 2); if (nextRp === -1) { noCloseMask |= 512; } else { const nextNl = src.indexOf('\n', closeBracket + 2); if (nextNl !== -1 && nextRp > nextNl) noCloseParenUntil = nextNl; } } } }
    if (ch === '[' && (noCloseMask & 256) === 0) { if (i + 1 < n && src[i + 1] === '^') { FOOTNOTE_REF_Y_RE.lastIndex = i; const fnMatch = FOOTNOTE_REF_Y_RE.exec(src); if (fnMatch) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<sup class="md-fn-ref">${escHtml(fnMatch[1])}</sup>`; i += fnMatch[0].length; plainStart = i; continue; } } if (nextCloseBracket === -2 || (nextCloseBracket !== -1 && nextCloseBracket < i + 1)) { nextCloseBracket = src.indexOf(']', i + 1); } const closeBracket = nextCloseBracket; if (closeBracket === -1) { noCloseMask |= 256; } else if (closeBracket !== invalidLinkBracket && closeBracket + 1 < n && src[closeBracket + 1] === '(' && (noCloseMask & 512) === 0 && closeBracket + 1 >= noCloseParenUntil) { const closeParen = resolveMatchingParen(closeBracket + 1); if (closeParen !== -1) { const url = parseLinkTarget(src.slice(closeBracket + 2, closeParen)); const hrefKind = classifyMarkdownHref(url, true); if (hrefKind !== 'unsafe') { const label = src.slice(i + 1, closeBracket); const renderedLabel = inlineMd(label, depth + 1, imageLabel); const safe = escHtml(url); if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += hrefKind === 'external' ? `<a href="${safe}" target="_blank" rel="noopener noreferrer">${renderedLabel}</a>` : `<a href="#" class="md-file-link" data-md-href="${safe}" title="${safe}">${renderedLabel}</a>`; i = closeParen + 1; plainStart = i; continue; } invalidLinkBracket = closeBracket; } else { const nextRp = src.indexOf(')', closeBracket + 2); if (nextRp === -1) { noCloseMask |= 512; } else { const nextNl = src.indexOf('\n', closeBracket + 2); if (nextNl !== -1 && nextRp > nextNl) noCloseParenUntil = nextNl; } } } }
    if (ch === '$' && i >= noCloseDollarUntil && (i === 0 || src[i - 1] !== '$') && i + 1 < n && src[i + 1] !== '$' && !isSpaceCode(src.charCodeAt(i + 1))) { let end = -1; let sawDollar = false; let j = i + 1; for (; j < n; j++) { if (src[j] === '\\' && j + 1 < n) { j++; continue; } if (src[j] === '\n') break; if (src[j] === '$') { sawDollar = true; if (j > i + 1 && !isSpaceCode(src.charCodeAt(j - 1)) && !(j + 1 < n && isDigitCode(src.charCodeAt(j + 1)))) { end = j; } break; } } if (!sawDollar) { noCloseDollarUntil = j; } else if (end !== -1) { const expr = src.slice(i + 1, end); if (!NUMERIC_MATH_RE.test(expr)) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<span class="md-math-inline">${renderMathHtml(expr, false)}</span>`; i = end + 1; plainStart = i; continue; } } }
    if (ch === '*' || ch === '_') {
      const isUnder = ch === '_'; const bitBase = isUnder ? 3 : 0; if ((noCloseMask & (1 << bitBase)) === 0 && i + 3 < n && src[i + 1] === ch && src[i + 2] === ch && !isSpaceCode(src.charCodeAt(i + 3))) { const delim = isUnder ? '___' : '***'; if (!isUnder || !isWordChar(i > 0 ? src[i - 1] : undefined)) { const end = findClosingDelimiter(src, i + 3, delim, isUnder); if (end !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<strong><em>${inlineMd(src.slice(i + 3, end), depth + 1, imageLabel)}</em></strong>`; i = end + 3; plainStart = i; continue; } noCloseMask |= 1 << bitBase; } } if ((noCloseMask & (2 << bitBase)) === 0 && i + 2 < n && src[i + 1] === ch && !isSpaceCode(src.charCodeAt(i + 2))) { const delim = isUnder ? '__' : '**'; if (!isUnder || !isWordChar(i > 0 ? src[i - 1] : undefined)) { const end = findClosingDelimiter(src, i + 2, delim, isUnder); if (end !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<strong>${inlineMd(src.slice(i + 2, end), depth + 1, imageLabel)}</strong>`; i = end + 2; plainStart = i; continue; } noCloseMask |= 2 << bitBase; } }
      if ((noCloseMask & (4 << bitBase)) === 0 && i + 1 < n && !isSpaceCode(src.charCodeAt(i + 1)) && src[i + 1] !== ch) { if (!isUnder || !isWordChar(i > 0 ? src[i - 1] : undefined)) { const end = findClosingDelimiter(src, i + 1, ch, isUnder); if (end !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<em>${inlineMd(src.slice(i + 1, end), depth + 1, imageLabel)}</em>`; i = end + 1; plainStart = i; continue; } noCloseMask |= 4 << bitBase; } }
    }
    if (ch === '~' && (noCloseMask & 64) === 0 && i + 2 < n && src[i + 1] === '~' && !isSpaceCode(src.charCodeAt(i + 2))) { const end = findClosingDelimiter(src, i + 2, '~~', false); if (end !== -1) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); out += `<del>${inlineMd(src.slice(i + 2, end), depth + 1, imageLabel)}</del>`; i = end + 2; plainStart = i; continue; } noCloseMask |= 64; } if (ch === 'h' && (src.startsWith('https://', i) || src.startsWith('http://', i)) && (i === 0 || URL_PREV_RE.test(src[i - 1]))) { BARE_URL_Y_RE.lastIndex = i; const urlMatch = BARE_URL_Y_RE.exec(src); if (urlMatch) { const { url, trailing } = splitTrailingPunct(urlMatch[0]); if (url.length > 8) { if (i > plainStart) out += escHtml(src.slice(plainStart, i)); const safe = escHtml(url); out += `<a href="${safe}" target="_blank" rel="noopener noreferrer">${safe}</a>${escHtml(trailing)}`; i += urlMatch[0].length; plainStart = i; continue; } } } i++;
  }
  if (plainStart === 0) return escHtml(src); if (plainStart < n) out += escHtml(src.slice(plainStart)); return out;
}
function splitTableCells(line: string): string[] { let s = line.trim(); if (s.startsWith('|')) s = s.slice(1); if (s.endsWith('|') && !s.endsWith('\\|')) s = s.slice(0, -1); const cells: string[] = []; let segStart = 0; let acc = ''; for (let i = 0; i < s.length; i += 1) { const c = s.charCodeAt(i); if (c === 92 && i + 1 < s.length && s.charCodeAt(i + 1) === 124) { if (i > segStart) acc += s.slice(segStart, i); acc += '|'; i += 1; segStart = i + 1; } else if (c === 124) { const piece = acc ? acc + s.slice(segStart, i) : s.slice(segStart, i); cells.push(piece.trim()); acc = ''; segStart = i + 1; } } const tail = acc ? acc + s.slice(segStart) : s.slice(segStart); cells.push(tail.trim()); return cells; }
function parseTableAlignments(line: string): Array<'left' | 'center' | 'right'> | null {
  const len = line.length;
  let hasPipe = false;
  let hasDash = false;
  for (let i = 0; i < len; i += 1) {
    const c = line.charCodeAt(i);
    if (c === 124) hasPipe = true;
    else if (c === 45) hasDash = true;
    else if (c !== 58 && c !== 32 && c !== 9) return null;
  }
  if (!hasPipe || !hasDash) return null;
  const cells = splitTableCells(line);
  if (cells.length === 0) return null;
  const aligns: Array<'left' | 'center' | 'right'> = [];
  for (let k = 0; k < cells.length; k += 1) {
    const c = cells[k];
    const cLen = c.length;
    if (cLen < 3) return null;
    const startsColon = c.charCodeAt(0) === 58;
    const endsColon = c.charCodeAt(cLen - 1) === 58;
    const dashStart = startsColon ? 1 : 0;
    const dashEnd = endsColon ? cLen - 1 : cLen;
    if (dashEnd - dashStart < 3) return null;
    for (let d = dashStart; d < dashEnd; d += 1) {
      if (c.charCodeAt(d) !== 45) return null;
    }
    if (startsColon && endsColon) aligns.push('center');
    else if (endsColon) aligns.push('right');
    else aligns.push('left');
  }
  return aligns;
}
const BLOCK_FENCE_RE = /^(`{3,}|~{3,})(.*)$/; const BLOCK_DETAILS_OPEN_RE = /^<details(\s+open)?\s*>(.*)$/i; const BLOCK_DETAILS_CLOSE_RE = /<\/details>/i; const BLOCK_HEADING_RE = /^(#{1,6})\s+(.*)$/; const BLOCK_HR_RE = /^(?:-\s*){3,}$|^(?:\*\s*){3,}$|^(?:_\s*){3,}$/; const BLOCK_FN_DEF_RE = /^\[\^([^\]]+)\]:\s*(.*)$/; const LIST_LINE_RE = /^([ \t]*)(?:([-*+])|(\d+)[.)])\s+(.*)$/; const TASK_LINE_RE = /^\[([xX ])\]\s+(.*)$/;
function calcIndentLevel(leading: string): number {
  let spaces = 0;
  for (let i = 0; i < leading.length; i += 1) {
    spaces += leading.charCodeAt(i) === 9 ? 2 : 1;
  }
  return Math.min(4, spaces >> 1);
} interface ListItem { ordered: boolean; marker: string; task: boolean; checked: boolean; indent: number; text: string; } function parseListLine(line: string): ListItem | null { const m = LIST_LINE_RE.exec(line); if (!m) return null; const indent = calcIndentLevel(m[1] || ''); const ordered = Boolean(m[3]); const marker = ordered ? `${m[3]}.` : '•'; let text = m[4] || ''; let task = false; let checked = false; const tm = text.charCodeAt(0) === 91 ? TASK_LINE_RE.exec(text) : null; if (tm) { task = true; checked = tm[1].toLowerCase() === 'x'; text = tm[2]; } return { ordered, marker, task, checked, indent, text }; }
function isClosingFenceLine(line: string, fenceCode: number, fenceLen: number): boolean {
  let start = 0;
  let end = line.length;
  while (start < end && isSpaceCode(line.charCodeAt(start))) start += 1;
  while (end > start && isSpaceCode(line.charCodeAt(end - 1))) end -= 1;
  if (end - start < fenceLen) return false;
  for (let k = start; k < end; k += 1) {
    if (line.charCodeAt(k) !== fenceCode) return false;
  }
  return true;
}
function renderBlocks(lines: string[], copyLabel: string, labels: Required<MarkdownLabels>): string[] {
  const { details: detailsLabel, image: imageLabel, run: runLabel } = labels; const out: string[] = []; let para: string[] = []; let list: ListItem[] = []; let noDetailsClose = false; const flushPara = () => { const pLen = para.length; if (pLen === 0) return; if (pLen === 1) { out.push(`<p>${inlineMd(para[0], 0, imageLabel)}</p>`); para.length = 0; return; } let inner = inlineMd(para[0], 0, imageLabel); for (let pIdx = 1; pIdx < pLen; pIdx += 1) { inner += `<br>${inlineMd(para[pIdx], 0, imageLabel)}`; } out.push(`<p>${inner}</p>`); para.length = 0; }; const flushList = () => { if (!list.length) return; let rows = ''; for (let idx = 0; idx < list.length; idx += 1) { const item = list[idx]; let cls = 'md-li'; if (item.indent > 0) cls += ` md-indent-${item.indent}`; if (item.task) cls += item.checked ? ' md-task is-checked' : ' md-task'; const markerHtml = item.task ? `<span class="md-check${item.checked ? ' is-checked' : ''}" aria-hidden="true">${item.checked ? '✓' : ''}</span>` : `<span class="md-li-mark">${escHtml(item.marker)}</span>`; rows += `<div class="${cls}">${markerHtml}<div class="md-li-body">${inlineMd(item.text, 0, imageLabel)}</div></div>`; } out.push(`<div class="md-list">${rows}</div>`); list = []; }; let i = 0;
  while (i < lines.length) {
    const line = lines[i]; const trimmed = line.trim();
    if (!trimmed) { flushPara(); flushList(); i++; continue; }
    const c0 = trimmed.charCodeAt(0);
    if (c0 === 96 || c0 === 126) { const fenceMatch = BLOCK_FENCE_RE.exec(trimmed); if (fenceMatch) { flushPara(); flushList(); const fenceCode = fenceMatch[1].charCodeAt(0); const fenceLen = fenceMatch[1].length; const lang = fenceMatch[2].trim(); const codeLines: string[] = []; i++; while (i < lines.length) { if (isClosingFenceLine(lines[i], fenceCode, fenceLen)) { i++; break; } codeLines.push(lines[i]); i++; } const showRun = Boolean(runLabel) && isRunnableShellLang(lang); const actionsHtml = showRun ? `<div class="code-actions"><button type="button" class="code-run" data-run>${escHtml(runLabel)}</button><button type="button" data-copy>${escHtml(copyLabel)}</button></div>` : `<button type="button" data-copy>${escHtml(copyLabel)}</button>`; out.push(`<div class="code"><div class="code-h"><span>${escHtml(lang || 'code')}</span>${actionsHtml}</div><pre><code>${highlightCodeForMarkdown(codeLines.join('\n'), lang)}</code></pre></div>`); continue; } }
    if (c0 === 36 && trimmed.charCodeAt(1) === 36) { flushPara(); flushList(); if (trimmed.length > 4 && trimmed.endsWith('$$')) { out.push(`<div class="md-math">${renderMathHtml(trimmed.slice(2, -2).trim(), true)}</div>`); i++; continue; } const mathLines: string[] = []; const firstRest = trimmed.slice(2).trim(); if (firstRest) mathLines.push(firstRest); i++; while (i < lines.length) { const curTrim = lines[i].trim(); if (curTrim.endsWith('$$')) { const tail = curTrim.slice(0, -2).trim(); if (tail) mathLines.push(tail); i++; break; } mathLines.push(lines[i]); i++; } out.push(`<div class="md-math">${renderMathHtml(mathLines.join('\n').trim(), true)}</div>`); continue; }
    if (c0 === 60 && !noDetailsClose) {
      const detailsOpenMatch = BLOCK_DETAILS_OPEN_RE.exec(trimmed);
      if (detailsOpenMatch) {
        let hasEndOnSameOrLater = -1; for (let k = i; k < lines.length; k += 1) { if (BLOCK_DETAILS_CLOSE_RE.test(lines[k])) { hasEndOnSameOrLater = k; break; } } if (hasEndOnSameOrLater === -1) { noDetailsClose = true; } else { flushPara(); flushList(); const isOpen = Boolean(detailsOpenMatch[1]); const collected: string[] = []; if (detailsOpenMatch[2]) collected.push(detailsOpenMatch[2]); for (let k = i + 1; k <= hasEndOnSameOrLater; k++) { collected.push(lines[k]); } const rawBlock = collected.join('\n').replace(DETAILS_CLOSE_TAIL_RE, '').trim(); let summaryText = detailsLabel; let bodyText = rawBlock; const sumMatch = DETAILS_SUMMARY_RE.exec(rawBlock); if (sumMatch) { summaryText = sumMatch[1].trim() || detailsLabel; bodyText = rawBlock.replace(sumMatch[0], '').trim(); } const bodyHtml = bodyText ? renderBlocks(bodyText.split('\n'), copyLabel, labels).join('') : ''; out.push(`<details class="md-details"${isOpen ? ' open' : ''}><summary>${inlineMd(summaryText, 0, imageLabel)}</summary>${bodyHtml ? `<div class="md-details-body">${bodyHtml}</div>` : ''}</details>`); i = hasEndOnSameOrLater + 1; continue; }
      }
    }
    if (c0 === 35) { const hMatch = BLOCK_HEADING_RE.exec(trimmed); if (hMatch) { flushPara(); flushList(); const level = hMatch[1].length; out.push(`<h${level}>${inlineMd(hMatch[2], 0, imageLabel)}</h${level}>`); i++; continue; } }
    if ((c0 === 45 || c0 === 42 || c0 === 95) && BLOCK_HR_RE.test(trimmed)) { flushPara(); flushList(); out.push('<hr>'); i++; continue; }
    if (trimmed.includes('|') && i + 1 < lines.length) {
      const aligns = parseTableAlignments(lines[i + 1]); if (aligns) { const headers = splitTableCells(line); if (headers.length > 0) { flushPara(); flushList(); const colCount = Math.max(headers.length, aligns.length); let ths = ''; for (let idx = 0; idx < colCount; idx += 1) { const align = aligns[idx] || 'left'; ths += `<th style="text-align:${align}">${inlineMd(headers[idx] || '', 0, imageLabel)}</th>`; } const bodyRows: string[] = []; i += 2; while (i < lines.length) { const rowTrim = lines[i].trim(); if (!rowTrim || !rowTrim.includes('|')) break; if (parseTableAlignments(lines[i])) break; const cells = splitTableCells(lines[i]); let tds = ''; for (let idx = 0; idx < colCount; idx += 1) { const align = aligns[idx] || 'left'; tds += `<td style="text-align:${align}">${inlineMd(cells[idx] || '', 0, imageLabel)}</td>`; } bodyRows.push(`<tr>${tds}</tr>`); i++; } out.push(`<div class="md-table-wrap"><table><thead><tr>${ths}</tr></thead>${bodyRows.length ? `<tbody>${bodyRows.join('')}</tbody>` : ''}</table></div>`); continue; } }
    }
    if (c0 === 62) { flushPara(); flushList(); const quoteLines: string[] = []; while (i < lines.length) { const qt = lines[i].trim(); if (qt.charCodeAt(0) !== 62) break; quoteLines.push(qt.length > 1 && isSpaceCode(qt.charCodeAt(1)) ? qt.slice(2) : qt.slice(1)); i++; } out.push(`<blockquote>${renderBlocks(quoteLines, copyLabel, labels).join('')}</blockquote>`); continue; }
    if (c0 === 45 || c0 === 42 || c0 === 43 || (c0 >= 48 && c0 <= 57)) { const listItem = parseListLine(line); if (listItem) { flushPara(); list.push(listItem); i++; continue; } }
    if (c0 === 91 && trimmed.charCodeAt(1) === 94) { const fnDefMatch = BLOCK_FN_DEF_RE.exec(trimmed); if (fnDefMatch) { flushPara(); flushList(); out.push(`<div class="md-footnote"><span class="md-fn-id">${escHtml(fnDefMatch[1])}</span><div class="md-fn-body">${inlineMd(fnDefMatch[2], 0, imageLabel)}</div></div>`); i++; continue; } }
    flushList(); para.push(line); i++;
  }
  flushPara(); flushList(); return out;
}
const MD_CACHE_MAX = 512; const mdCacheByLabels = new Map<string, Map<string, string>>(); let mdCacheTotal = 0; const STREAM_MD_CACHE_MAX = 16; const STREAM_DETAILS_OPEN_RE = /^<details(\s+open)?\s*>/i; const STREAM_DETAILS_CLOSE_RE = /<\/details>/i;
export function clearMarkdownCache(): void {
  mdCacheByLabels.clear();
  mdCacheTotal = 0;
  streamMdCache.length = 0;
}
onSyntaxHighlighterReady(() => { clearMarkdownCache(); });
function renderCodeFenceOpenHtml(lang: string, copyLabel: string, runLabel: string): string {
  const showRun = Boolean(runLabel) && isRunnableShellLang(lang);
  const actionsHtml = showRun ? `<div class="code-actions"><button type="button" class="code-run" data-run>${escHtml(runLabel)}</button><button type="button" data-copy>${escHtml(copyLabel)}</button></div>` : `<button type="button" data-copy>${escHtml(copyLabel)}</button>`;
  return `<div class="code"><div class="code-h"><span>${escHtml(lang || 'code')}</span>${actionsHtml}</div><pre><code>`;
}
interface StreamScanState { safeSplit: number; scanOffset: number; fenceChar: string; fenceLen: number; openFenceStart: number; openFenceBodyStart: number; openFenceLang: string; inMath: boolean; inDetails: boolean; }
interface StreamMdEntry { labelsKey: string; stablePrefix: string; stableHtml: string; lastCharCode: number; lastFullText: string; lastTailHtml: string; lastFullHtml: string; scanOffset: number; fenceChar: string; fenceLen: number; openFenceStart: number; openFenceBodyStart: number; openFenceLang: string; openFencePreHtml: string; openFenceEscapedCode: string; openFenceEscapedEnd: number; openFencePendingEnd: number; openFenceLexMode: number; inMath: boolean; inDetails: boolean; }
const FENCE_MODE_NORMAL = 0;
const FENCE_MODE_BLOCK_COMMENT = 1;
const FENCE_MODE_SINGLE_QUOTE = 2;
const FENCE_MODE_DOUBLE_QUOTE = 3;
const FENCE_MODE_BACKTICK = 4;
const FENCE_MODE_TRIPLE_SINGLE = 5;
const FENCE_MODE_TRIPLE_DOUBLE = 6;
const FENCE_MODE_ALWAYS_MULTILINE = 7;
const FENCE_MODE_MARKUP_TAG = 8;
const FENCE_MODE_MARKUP_COMMENT = 9;
const FENCE_MODE_MARKUP_SINGLE_QUOTE = 10;
const FENCE_MODE_MARKUP_DOUBLE_QUOTE = 11;

const SLASH_COMMENT_LANGS = new Set([
  'js', 'jsx', 'mjs', 'cjs', 'javascript',
  'ts', 'tsx', 'mts', 'cts', 'typescript',
  'go', 'golang', 'rs', 'rust', 'java',
  'c', 'h', 'cc', 'cpp', 'cxx', 'hpp', 'hxx', 'hh',
  'swift', 'kt', 'kts', 'kotlin',
]);
const HASH_COMMENT_LANGS = new Set([
  'py', 'python', 'python3', 'sh', 'bash', 'zsh', 'shell', 'fish', 'console',
]);
const SHELL_LANGS = new Set(['sh', 'bash', 'zsh', 'shell', 'fish', 'console']);
const BLOCK_COMMENT_LANGS = new Set([
  'js', 'jsx', 'mjs', 'cjs', 'javascript',
  'ts', 'tsx', 'mts', 'cts', 'typescript',
  'go', 'golang', 'rs', 'rust', 'java',
  'c', 'h', 'cc', 'cpp', 'cxx', 'hpp', 'hxx', 'hh',
  'swift', 'kt', 'kts', 'kotlin',
  'sql', 'css', 'scss', 'sass', 'less',
]);
const TRIPLE_QUOTE_LANGS = new Set([
  'py', 'python', 'python3', 'swift', 'kt', 'kts', 'kotlin', 'java',
]);
const BACKTICK_LANGS = new Set([
  'go', 'golang',
  'js', 'jsx', 'mjs', 'cjs', 'javascript',
  'ts', 'tsx', 'mts', 'cts', 'typescript',
  'sh', 'bash', 'zsh', 'shell', 'fish', 'console',
]);
const JSON_LANGS = new Set(['json', 'jsonc', 'json5']);
const MARKUP_LANGS = new Set(['html', 'htm', 'xml', 'svg', 'xhtml']);
const SQL_LANGS = new Set(['sql']);

function isIdentPartCode(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 36;
}

function normalizeFenceLang(lang: string): string {
  const token = String(lang || '').trim().split(SPLIT_WS_RE)[0]?.toLowerCase() || '';
  return token;
}

function initialFenceLexMode(_lang: string): number {
  return FENCE_MODE_NORMAL;
}

function advanceMarkupLexMode(src: string, start: number, end: number, initialMode: number): number {
  let mode = initialMode;
  let i = start;
  while (i < end) {
    if (mode === FENCE_MODE_MARKUP_COMMENT) {
      const closeIdx = src.indexOf('-->', i);
      if (closeIdx === -1 || closeIdx >= end) return FENCE_MODE_MARKUP_COMMENT;
      i = closeIdx + 3;
      mode = FENCE_MODE_NORMAL;
      continue;
    }
    if (mode === FENCE_MODE_MARKUP_DOUBLE_QUOTE || mode === FENCE_MODE_MARKUP_SINGLE_QUOTE) {
      const q = mode === FENCE_MODE_MARKUP_DOUBLE_QUOTE ? '"' : "'";
      const closeIdx = src.indexOf(q, i);
      if (closeIdx === -1 || closeIdx >= end) return mode;
      i = closeIdx + 1;
      mode = FENCE_MODE_MARKUP_TAG;
      continue;
    }
    if (mode === FENCE_MODE_MARKUP_TAG) {
      const ch = src.charCodeAt(i);
      if (ch === 62) {
        i += 1;
        mode = FENCE_MODE_NORMAL;
        continue;
      }
      if (ch === 47 && i + 1 < end && src.charCodeAt(i + 1) === 62) {
        i += 2;
        mode = FENCE_MODE_NORMAL;
        continue;
      }
      if (ch === 34) {
        i += 1;
        mode = FENCE_MODE_MARKUP_DOUBLE_QUOTE;
        continue;
      }
      if (ch === 39) {
        i += 1;
        mode = FENCE_MODE_MARKUP_SINGLE_QUOTE;
        continue;
      }
      i += 1;
      continue;
    }
    // Normal mode
    const lt = src.indexOf('<', i);
    if (lt === -1 || lt >= end) return FENCE_MODE_NORMAL;
    if (
      lt + 3 < end &&
      src.charCodeAt(lt + 1) === 33 &&
      src.charCodeAt(lt + 2) === 45 &&
      src.charCodeAt(lt + 3) === 45
    ) {
      mode = FENCE_MODE_MARKUP_COMMENT;
      i = lt + 4;
      continue;
    }
    const next = lt + 1 < end ? src.charCodeAt(lt + 1) : 0;
    if (
      next === 47 ||
      next === 33 ||
      next === 63 ||
      (next >= 65 && next <= 90) ||
      (next >= 97 && next <= 122)
    ) {
      mode = FENCE_MODE_MARKUP_TAG;
      i = next === 47 || next === 33 || next === 63 ? lt + 2 : lt + 1;
      continue;
    }
    i = lt + 1;
  }
  return mode;
}

function advanceFenceLexMode(src: string, start: number, end: number, initialMode: number, lang: string): number {
  if (initialMode === FENCE_MODE_ALWAYS_MULTILINE) return FENCE_MODE_ALWAYS_MULTILINE;
  const lower = normalizeFenceLang(lang);
  if (MARKUP_LANGS.has(lower)) {
    return advanceMarkupLexMode(src, start, end, initialMode);
  }

  const isJson = JSON_LANGS.has(lower);
  const isShell = SHELL_LANGS.has(lower);
  const hasBlockComment = BLOCK_COMMENT_LANGS.has(lower);
  const hasTripleQuotes = TRIPLE_QUOTE_LANGS.has(lower);
  const hasBacktick = BACKTICK_LANGS.has(lower);
  const hasSlashComment = SLASH_COMMENT_LANGS.has(lower);
  const hasHashComment = HASH_COMMENT_LANGS.has(lower);
  const isSql = SQL_LANGS.has(lower);
  const canSpanNewlineQuoted = isShell || hasTripleQuotes || isJson;
  const hasAnyMultiline = hasBlockComment || hasTripleQuotes || hasBacktick || canSpanNewlineQuoted;
  if (!hasAnyMultiline) return FENCE_MODE_NORMAL;

  let mode = initialMode;
  let i = start;
  while (i < end) {
    const c = src.charCodeAt(i);
    if (mode === FENCE_MODE_BLOCK_COMMENT) {
      const closeIdx = src.indexOf('*/', i);
      if (closeIdx === -1 || closeIdx >= end) return FENCE_MODE_BLOCK_COMMENT;
      i = closeIdx + 2;
      mode = FENCE_MODE_NORMAL;
      continue;
    }
    if (mode === FENCE_MODE_TRIPLE_DOUBLE || mode === FENCE_MODE_TRIPLE_SINGLE) {
      const q = mode === FENCE_MODE_TRIPLE_DOUBLE ? 34 : 39;
      if (c === 92 && i + 1 < end) { i += 2; continue; }
      if (c === q && i + 2 < end && src.charCodeAt(i + 1) === q && src.charCodeAt(i + 2) === q) {
        i += 3;
        mode = FENCE_MODE_NORMAL;
        continue;
      }
      i += 1;
      continue;
    }
    if (mode === FENCE_MODE_SINGLE_QUOTE || mode === FENCE_MODE_DOUBLE_QUOTE || mode === FENCE_MODE_BACKTICK) {
      const q = mode === FENCE_MODE_SINGLE_QUOTE ? 39 : mode === FENCE_MODE_DOUBLE_QUOTE ? 34 : 96;
      if (c === 92 && i + 1 < end && !(q === 39 && isShell)) { i += 2; continue; }
      if (c === q) { i += 1; mode = FENCE_MODE_NORMAL; continue; }
      if (c === 10 && q !== 96 && !canSpanNewlineQuoted) { i += 1; mode = FENCE_MODE_NORMAL; continue; }
      i += 1;
      continue;
    }
    // Normal mode
    if (hasBlockComment && c === 47 && i + 1 < end && src.charCodeAt(i + 1) === 42) {
      mode = FENCE_MODE_BLOCK_COMMENT;
      i += 2;
      continue;
    }
    if (hasSlashComment && c === 47 && i + 1 < end && src.charCodeAt(i + 1) === 47) {
      const nl = src.indexOf('\n', i + 2);
      if (nl === -1 || nl >= end) return FENCE_MODE_NORMAL;
      i = nl + 1;
      continue;
    }
    if (hasHashComment && c === 35 && !(isShell && i > start && isIdentPartCode(src.charCodeAt(i - 1)))) {
      const nl = src.indexOf('\n', i + 1);
      if (nl === -1 || nl >= end) return FENCE_MODE_NORMAL;
      i = nl + 1;
      continue;
    }
    if (isSql && c === 45 && i + 1 < end && src.charCodeAt(i + 1) === 45) {
      const nl = src.indexOf('\n', i + 2);
      if (nl === -1 || nl >= end) return FENCE_MODE_NORMAL;
      i = nl + 1;
      continue;
    }
    if (hasTripleQuotes && (c === 34 || c === 39) && i + 2 < end && src.charCodeAt(i + 1) === c && src.charCodeAt(i + 2) === c) {
      mode = c === 34 ? FENCE_MODE_TRIPLE_DOUBLE : FENCE_MODE_TRIPLE_SINGLE;
      i += 3;
      continue;
    }
    if (c === 34 && (isJson || hasBlockComment || hasTripleQuotes || isShell)) {
      mode = FENCE_MODE_DOUBLE_QUOTE;
      i += 1;
      continue;
    }
    if (c === 39 && !isJson && (hasBlockComment || hasTripleQuotes || isShell) && lower !== 'rust' && lower !== 'rs' && lower !== 'swift') {
      mode = FENCE_MODE_SINGLE_QUOTE;
      i += 1;
      continue;
    }
    if (c === 96 && hasBacktick) {
      mode = FENCE_MODE_BACKTICK;
      i += 1;
      continue;
    }
    i += 1;
  }
  // End of complete line(s) followed by '\n': closes non-multiline quoted strings.
  if ((mode === FENCE_MODE_SINGLE_QUOTE || mode === FENCE_MODE_DOUBLE_QUOTE) && !canSpanNewlineQuoted) {
    return FENCE_MODE_NORMAL;
  }
  return mode;
}
const streamMdCache: StreamMdEntry[] = [];
function scanSafeMarkdownSplit(normalized: string, startPos: number, initialSafeSplit: number, initFenceChar: string, initFenceLen: number, initOpenFenceStart: number, initOpenFenceBodyStart: number, initOpenFenceLang: string, initInMath: boolean, initInDetails: boolean): StreamScanState {
  const n = normalized.length; let pos = startPos; let safeSplit = initialSafeSplit; let fenceChar = initFenceChar; let fenceCode = initFenceChar ? initFenceChar.charCodeAt(0) : 0; let fenceLen = initFenceLen; let openFenceStart = initOpenFenceStart; let openFenceBodyStart = initOpenFenceBodyStart; let openFenceLang = initOpenFenceLang; let inMath = initInMath; let inDetails = initInDetails;
  while (pos < n) {
    const nl = normalized.indexOf('\n', pos);
    if (nl === -1) break;
    const nextPos = nl + 1;
    let lStart = pos;
    let lEnd = nl;
    while (lStart < lEnd && isSpaceCode(normalized.charCodeAt(lStart))) lStart += 1;
    while (lEnd > lStart && isSpaceCode(normalized.charCodeAt(lEnd - 1))) lEnd -= 1;
    const trimmedLen = lEnd - lStart;
    if (fenceLen > 0) {
      if (trimmedLen >= fenceLen && normalized.charCodeAt(lStart) === fenceCode) {
        let allMatch = true;
        for (let k = lStart + 1; k < lEnd; k += 1) {
          if (normalized.charCodeAt(k) !== fenceCode) { allMatch = false; break; }
        }
        if (allMatch) { fenceChar = ''; fenceCode = 0; fenceLen = 0; openFenceStart = -1; openFenceBodyStart = -1; openFenceLang = ''; }
      }
    } else if (inMath) {
      if (trimmedLen >= 2 && normalized.charCodeAt(lEnd - 1) === 36 && normalized.charCodeAt(lEnd - 2) === 36) { inMath = false; }
    } else if (inDetails) {
      if (trimmedLen >= 10) {
        const closeHint = normalized.indexOf('</', lStart);
        if (closeHint !== -1 && closeHint < lEnd && STREAM_DETAILS_CLOSE_RE.test(normalized.slice(lStart, lEnd))) { inDetails = false; }
      }
    } else if (trimmedLen === 0) {
      safeSplit = nextPos;
    } else {
      const c0 = normalized.charCodeAt(lStart);
      if (c0 === 96 || c0 === 126) {
        let runEnd = lStart + 1;
        while (runEnd < lEnd && normalized.charCodeAt(runEnd) === c0) runEnd += 1;
        const runLen = runEnd - lStart;
        if (runLen >= 3) {
          fenceChar = c0 === 96 ? '`' : '~';
          fenceCode = c0;
          fenceLen = runLen;
          openFenceStart = pos;
          openFenceBodyStart = nextPos;
          openFenceLang = runEnd < lEnd ? normalized.slice(runEnd, lEnd).trim() : '';
        }
      } else if (c0 === 36 && trimmedLen >= 2 && normalized.charCodeAt(lStart + 1) === 36) {
        if (!(trimmedLen > 4 && normalized.charCodeAt(lEnd - 1) === 36 && normalized.charCodeAt(lEnd - 2) === 36)) { inMath = true; }
      } else if (c0 === 60 && trimmedLen >= 9) {
        const trimmed = normalized.slice(lStart, lEnd);
        if (STREAM_DETAILS_OPEN_RE.test(trimmed) && !STREAM_DETAILS_CLOSE_RE.test(trimmed)) { inDetails = true; }
      }
    }
    pos = nextPos;
  }
  return { safeSplit, scanOffset: pos, fenceChar, fenceLen, openFenceStart, openFenceBodyStart, openFenceLang, inMath, inDetails };
}
function isPartialTableSeparatorLine(line: string): boolean {
  const len = line.length;
  let hasDelim = false;
  for (let i = 0; i < len; i += 1) {
    const c = line.charCodeAt(i);
    if (c === 124 || c === 45 || c === 58) hasDelim = true;
    else if (c !== 32 && c !== 9) return false;
  }
  return hasDelim && parseTableAlignments(line) === null;
}
function renderStreamingTailBlocks(
  tail: string, copyLabel: string, labels: Required<MarkdownLabels>
): string {
  const lines = tail.split('\n');
  if (lines.length >= 2 && !tail.endsWith('\n')) {
    const lastLine = lines[lines.length - 1];
    const prevLine = lines[lines.length - 2];
    if (prevLine.includes('|') && isPartialTableSeparatorLine(lastLine)) {
      let insideExistingTable = false;
      for (let i = lines.length - 2; i >= 0; i -= 1) {
        const t = lines[i].trim();
        if (!t || !t.includes('|')) break;
        if (parseTableAlignments(lines[i]) !== null) {
          insideExistingTable = true;
          break;
        }
      }
      if (!insideExistingTable) {
        lines.pop();
      }
    }
  }
  return renderBlocks(lines, copyLabel, labels).join('');
}
export interface StreamingMarkdownParts { stableHtml: string; tailHtml: string; }
function renderStreamingMarkdownPartsInternal(
  normalized: string, labelsKey: string, copyLabel: string, resolved: Required<MarkdownLabels>
): StreamingMarkdownParts {
  // 1. O(1) exact-hit fast path for unchanged re-renders during streaming
  for (let i = 0; i < streamMdCache.length; i++) {
    const entry = streamMdCache[i];
    if (entry.labelsKey === labelsKey && entry.lastFullText.length === normalized.length && entry.lastFullText === normalized) {
      if (i > 0) { streamMdCache.splice(i, 1); streamMdCache.unshift(entry); }
      return { stableHtml: entry.stableHtml, tailHtml: entry.lastTailHtml };
    }
  }
  // 2. O(delta) continuation from lastFullText (resumes scanner checkpoint even with no blank lines yet)
  let contIdx = -1; let contLen = -1;
  for (let i = 0; i < streamMdCache.length; i++) {
    const entry = streamMdCache[i];
    const fLen = entry.lastFullText.length;
    if (fLen > contLen && fLen > 0 && entry.labelsKey === labelsKey && normalized.length > fLen && normalized.charCodeAt(fLen - 1) === entry.lastFullText.charCodeAt(fLen - 1) && normalized.startsWith(entry.lastFullText)) {
      contIdx = i; contLen = fLen;
    }
  }
  let matchedIdx = contIdx;
  let baseOffset = 0;
  let baseHtml = '';
  let scan: StreamScanState;
  const prevCont = contIdx !== -1 ? streamMdCache[contIdx] : null;
  if (prevCont) {
    baseOffset = prevCont.stablePrefix.length;
    baseHtml = prevCont.stableHtml;
    scan = scanSafeMarkdownSplit(normalized, prevCont.scanOffset, baseOffset, prevCont.fenceChar, prevCont.fenceLen, prevCont.openFenceStart, prevCont.openFenceBodyStart, prevCont.openFenceLang, prevCont.inMath, prevCont.inDetails);
  } else {
    // 3. Fallback: longest matching stablePrefix
    let matchedLen = 0;
    for (let i = 0; i < streamMdCache.length; i++) {
      const entry = streamMdCache[i];
      const pLen = entry.stablePrefix.length;
      if (pLen > matchedLen && entry.labelsKey === labelsKey && normalized.length >= pLen && normalized.charCodeAt(pLen - 1) === entry.lastCharCode && normalized.startsWith(entry.stablePrefix)) {
        matchedIdx = i; matchedLen = pLen;
      }
    }
    baseOffset = matchedIdx !== -1 ? matchedLen : 0;
    baseHtml = matchedIdx !== -1 ? streamMdCache[matchedIdx].stableHtml : '';
    scan = scanSafeMarkdownSplit(normalized, baseOffset, baseOffset, '', 0, -1, -1, '', false, false);
  }
  const nextSplit = scan.safeSplit;
  let stableHtml = baseHtml;
  let stablePrefix = matchedIdx !== -1 ? streamMdCache[matchedIdx].stablePrefix : '';
  let lastCharCode = matchedIdx !== -1 ? streamMdCache[matchedIdx].lastCharCode : -1;
  if (nextSplit > baseOffset) {
    const delta = normalized.slice(baseOffset, nextSplit);
    stableHtml = baseHtml + renderBlocks(delta.split('\n'), copyLabel, resolved).join('');
    stablePrefix = normalized.slice(0, nextSplit);
    lastCharCode = normalized.charCodeAt(nextSplit - 1);
  }
  let tailHtml = '';
  let openFencePreHtml = '';
  let openFenceEscapedCode = '';
  let openFenceEscapedEnd = -1;
  let openFencePendingEnd = -1;
  let openFenceLexMode = FENCE_MODE_NORMAL;
  if (scan.fenceLen > 0 && scan.openFenceBodyStart >= 0 && scan.openFenceStart >= nextSplit) {
    // Incremental O(delta) rendering for long unclosed streaming code fences.
    // Completed lines are committed as soon as the fence lexer returns to NORMAL state.
    const reuseFence = Boolean(prevCont && prevCont.openFenceBodyStart === scan.openFenceBodyStart && prevCont.openFenceStart === scan.openFenceStart && prevCont.openFencePreHtml);
    if (reuseFence && prevCont) {
      openFencePreHtml = prevCont.openFencePreHtml;
      openFenceEscapedCode = prevCont.openFenceEscapedCode;
      openFenceEscapedEnd = prevCont.openFenceEscapedEnd;
      openFencePendingEnd = prevCont.openFencePendingEnd;
      openFenceLexMode = prevCont.openFenceLexMode;
    } else {
      const beforeFenceHtml = scan.openFenceStart > nextSplit ? renderBlocks(normalized.slice(nextSplit, scan.openFenceStart - 1).split('\n'), copyLabel, resolved).join('') : '';
      openFencePreHtml = beforeFenceHtml + renderCodeFenceOpenHtml(scan.openFenceLang, copyLabel, resolved.run);
      openFenceEscapedCode = '';
      openFenceEscapedEnd = scan.openFenceBodyStart;
      openFencePendingEnd = scan.openFenceBodyStart;
      openFenceLexMode = initialFenceLexMode(scan.openFenceLang);
    }
    if (scan.scanOffset > scan.openFenceBodyStart) {
      const completeEnd = scan.scanOffset - 1;
      const isAtEnd = scan.scanOffset === normalized.length;
      const partial = isAtEnd ? '' : normalized.slice(scan.scanOffset);
      const partialClosesFence = !isAtEnd && isClosingFenceLine(partial, scan.fenceChar.charCodeAt(0), scan.fenceLen);
      if (completeEnd > openFencePendingEnd) {
        const scanStart = openFencePendingEnd === scan.openFenceBodyStart ? scan.openFenceBodyStart : openFencePendingEnd + 1;
        openFenceLexMode = advanceFenceLexMode(normalized, scanStart, completeEnd, openFenceLexMode, scan.openFenceLang);
        openFencePendingEnd = completeEnd;
      }
      if ((openFenceLexMode === FENCE_MODE_NORMAL || partialClosesFence) && completeEnd > openFenceEscapedEnd) {
        const deltaRaw = normalized.slice(openFenceEscapedEnd, completeEnd);
        const hasLeadingNl = deltaRaw.charCodeAt(0) === 10;
        const deltaLines = hasLeadingNl ? deltaRaw.slice(1) : deltaRaw;
        openFenceEscapedCode += (hasLeadingNl ? '\n' : '') + highlightCodeForMarkdown(deltaLines, scan.openFenceLang);
        openFenceEscapedEnd = completeEnd;
        if (partialClosesFence) {
          openFenceLexMode = FENCE_MODE_NORMAL;
        }
      }
      let codeHtml: string;
      if (partialClosesFence) {
        codeHtml = openFenceEscapedCode;
      } else if (openFenceEscapedEnd === completeEnd) {
        codeHtml = isAtEnd
          ? `${openFenceEscapedCode}\n`
          : `${openFenceEscapedCode}\n${highlightCodeForMarkdown(partial, scan.openFenceLang)}`;
      } else {
        const uncommittedRaw = normalized.slice(openFenceEscapedEnd, completeEnd);
        const hasLeadingNl = uncommittedRaw.charCodeAt(0) === 10;
        const uncommittedLines = hasLeadingNl ? uncommittedRaw.slice(1) : uncommittedRaw;
        const tailSource = isAtEnd ? `${uncommittedLines}\n` : `${uncommittedLines}\n${partial}`;
        codeHtml = `${openFenceEscapedCode}${hasLeadingNl ? '\n' : ''}${highlightCodeForMarkdown(tailSource, scan.openFenceLang)}`;
      }
      tailHtml = `${openFencePreHtml}${codeHtml}</code></pre></div>`;
    } else {
      let codeHtml = '';
      if (scan.scanOffset < normalized.length) {
        const partial = normalized.slice(scan.openFenceBodyStart);
        if (!isClosingFenceLine(partial, scan.fenceChar.charCodeAt(0), scan.fenceLen)) {
          codeHtml = highlightCodeForMarkdown(partial, scan.openFenceLang);
        }
      }
      tailHtml = `${openFencePreHtml}${codeHtml}</code></pre></div>`;
    }
  } else {
    const tail = nextSplit > 0 ? normalized.slice(nextSplit) : normalized;
    tailHtml = tail ? renderStreamingTailBlocks(tail, copyLabel, resolved) : '';
  }
  const updated: StreamMdEntry = {
    labelsKey,
    stablePrefix,
    stableHtml,
    lastCharCode,
    lastFullText: normalized,
    lastTailHtml: tailHtml,
    lastFullHtml: '',
    scanOffset: scan.scanOffset,
    fenceChar: scan.fenceChar,
    fenceLen: scan.fenceLen,
    openFenceStart: scan.openFenceStart,
    openFenceBodyStart: scan.openFenceBodyStart,
    openFenceLang: scan.openFenceLang,
    openFencePreHtml,
    openFenceEscapedCode,
    openFenceEscapedEnd,
    openFencePendingEnd,
    openFenceLexMode,
    inMath: scan.inMath,
    inDetails: scan.inDetails,
  };
  if (matchedIdx !== -1) {
    streamMdCache.splice(matchedIdx, 1);
  } else if (streamMdCache.length >= STREAM_MD_CACHE_MAX) {
    streamMdCache.pop();
  }
  streamMdCache.unshift(updated);
  return { stableHtml, tailHtml };
}
export function renderStreamingMarkdownParts(
  text: string, copyLabel: string, labels?: MarkdownLabels
): StreamingMarkdownParts {
  const raw = String(text || '');
  const detailsLabel = labels?.details || 'Details';
  const imageLabel = labels?.image || 'Image';
  const runLabel = labels?.run || '';
  const labelsKey = `${copyLabel}\u0000${detailsLabel}\u0000${imageLabel}\u0000${runLabel}`;
  const normalized = raw.includes('\r') ? raw.replace(/\r\n/g, '\n') : raw;
  const resolved: Required<MarkdownLabels> = { details: detailsLabel, image: imageLabel, run: runLabel };
  return renderStreamingMarkdownPartsInternal(normalized, labelsKey, copyLabel, resolved);
}
function renderStreamingMarkdownHtml(
  normalized: string, labelsKey: string, copyLabel: string, resolved: Required<MarkdownLabels>
): string {
  const parts = renderStreamingMarkdownPartsInternal(normalized, labelsKey, copyLabel, resolved);
  const top = streamMdCache[0];
  if (top && top.lastFullHtml) return top.lastFullHtml;
  const fullHtml = `<div class="md">${parts.stableHtml}${parts.tailHtml}</div>`;
  if (top) top.lastFullHtml = fullHtml;
  return fullHtml;
}
export function renderMarkdownHtml(
  text: string, copyLabel: string, labels?: MarkdownLabels, opts?: { uncached?: boolean; }
): string {
  const raw = String(text || ''); const detailsLabel = labels?.details || 'Details'; const imageLabel = labels?.image || 'Image'; const runLabel = labels?.run || ''; const uncached = Boolean(opts?.uncached); const labelsKey = `${copyLabel}\u0000${detailsLabel}\u0000${imageLabel}\u0000${runLabel}`; let bucket: Map<string, string> | undefined; if (!uncached) { bucket = mdCacheByLabels.get(labelsKey); if (bucket !== undefined) { const hit = bucket.get(raw); if (hit !== undefined) { bucket.delete(raw); bucket.set(raw, hit); return hit; } } } const normalized = raw.includes('\r') ? raw.replace(/\r\n/g, '\n') : raw; const resolved: Required<MarkdownLabels> = { details: detailsLabel, image: imageLabel, run: runLabel }; if (uncached) { return renderStreamingMarkdownHtml(normalized, labelsKey, copyLabel, resolved); } const html = `<div class="md">${renderBlocks(normalized.split('\n'), copyLabel, resolved).join('')}</div>`; if (bucket === undefined) { bucket = new Map<string, string>(); mdCacheByLabels.set(labelsKey, bucket); } if (mdCacheTotal >= MD_CACHE_MAX) { let evictBucket: Map<string, string> | undefined = bucket.size > 0 ? bucket : undefined; if (!evictBucket) { for (const b of mdCacheByLabels.values()) { if (b.size > 0) { evictBucket = b; break; } } } if (evictBucket) { const oldest = evictBucket.keys().next().value; if (oldest !== undefined) { evictBucket.delete(oldest); mdCacheTotal -= 1; } } } bucket.set(raw, html); mdCacheTotal += 1; return html;
}
