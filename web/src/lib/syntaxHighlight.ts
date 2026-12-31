export type HighlightTokenKind =
  | 'kw'
  | 'str'
  | 'num'
  | 'com'
  | 'fn'
  | 'type'
  | 'op'
  | 'attr'
  | 'tag'
  | 'add'
  | 'del'
  | 'hunk';

export function escapeHtml(raw: string): string {
  const len = raw.length;
  let out = '';
  let last = 0;
  for (let i = 0; i < len; i += 1) {
    const c = raw.charCodeAt(i);
    let rep: string;
    if (c === 38) rep = '&amp;';
    else if (c === 60) rep = '&lt;';
    else if (c === 62) rep = '&gt;';
    else if (c === 34) rep = '&quot;';
    else if (c === 39) rep = '&#39;';
    else continue;
    if (i > last) out += raw.slice(last, i);
    out += rep;
    last = i + 1;
  }
  if (last === 0) return raw;
  if (last < len) out += raw.slice(last);
  return out;
}

const LANG_ALIASES: Record<string, string> = {
  py: 'python',
  python3: 'python',
  python: 'python',
  go: 'go',
  golang: 'go',
  ts: 'typescript',
  tsx: 'typescript',
  typescript: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
  js: 'javascript',
  jsx: 'javascript',
  javascript: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  swift: 'swift',
  kt: 'kotlin',
  kts: 'kotlin',
  kotlin: 'kotlin',
  rs: 'rust',
  rust: 'rust',
  java: 'java',
  c: 'c',
  h: 'c',
  cc: 'cpp',
  cpp: 'cpp',
  cxx: 'cpp',
  hpp: 'cpp',
  hxx: 'cpp',
  hh: 'cpp',
  sh: 'shell',
  bash: 'shell',
  zsh: 'shell',
  shell: 'shell',
  fish: 'shell',
  console: 'shell',
  json: 'json',
  jsonc: 'json',
  json5: 'json',
  yaml: 'yaml',
  yml: 'yaml',
  toml: 'toml',
  sql: 'sql',
  css: 'css',
  scss: 'css',
  sass: 'css',
  less: 'css',
  html: 'html',
  htm: 'html',
  xml: 'xml',
  svg: 'xml',
  xhtml: 'html',
  dockerfile: 'dockerfile',
  docker: 'dockerfile',
  makefile: 'makefile',
  make: 'makefile',
  mk: 'makefile',
  diff: 'diff',
  patch: 'diff',
};

const EXT_TO_LANG: Record<string, string> = {
  py: 'python',
  pyi: 'python',
  go: 'go',
  ts: 'typescript',
  tsx: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
  js: 'javascript',
  jsx: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  swift: 'swift',
  kt: 'kotlin',
  kts: 'kotlin',
  rs: 'rust',
  java: 'java',
  c: 'c',
  h: 'c',
  cc: 'cpp',
  cpp: 'cpp',
  cxx: 'cpp',
  hpp: 'cpp',
  hxx: 'cpp',
  hh: 'cpp',
  sh: 'shell',
  bash: 'shell',
  zsh: 'shell',
  fish: 'shell',
  json: 'json',
  jsonc: 'json',
  yaml: 'yaml',
  yml: 'yaml',
  toml: 'toml',
  sql: 'sql',
  css: 'css',
  scss: 'css',
  less: 'css',
  html: 'html',
  htm: 'html',
  xml: 'xml',
  svg: 'xml',
  plist: 'xml',
  diff: 'diff',
  patch: 'diff',
  mk: 'makefile',
};

export function normalizeHighlightLang(lang?: string): string {
  const token = String(lang || '')
    .trim()
    .split(/\s+/)[0]
    ?.toLowerCase();
  if (!token) return '';
  return LANG_ALIASES[token] || '';
}

export function inferLanguageFromPath(filePath?: string, mimeType?: string): string {
  const path = String(filePath || '').trim();
  const base = path.split(/[\\/]/).pop() || '';
  const lowerBase = base.toLowerCase();
  if (lowerBase === 'dockerfile' || lowerBase.startsWith('dockerfile.')) return 'dockerfile';
  if (lowerBase === 'makefile' || lowerBase === 'gnumakefile' || lowerBase.startsWith('makefile.')) {
    return 'makefile';
  }
  const dotIdx = lowerBase.lastIndexOf('.');
  if (dotIdx > 0 && dotIdx < lowerBase.length - 1) {
    const ext = lowerBase.slice(dotIdx + 1);
    if (EXT_TO_LANG[ext]) return EXT_TO_LANG[ext];
  }
  const mime = String(mimeType || '').split(';')[0].trim().toLowerCase();
  if (mime === 'application/json' || mime.endsWith('+json')) return 'json';
  if (mime === 'text/html') return 'html';
  if (mime === 'image/svg+xml' || mime === 'application/xml' || mime === 'text/xml' || mime.endsWith('+xml')) {
    return 'xml';
  }
  if (mime === 'text/css') return 'css';
  if (mime === 'text/x-python') return 'python';
  if (mime === 'text/x-go') return 'go';
  if (mime === 'text/javascript' || mime === 'application/javascript') return 'javascript';
  if (mime === 'text/x-shellscript' || mime === 'application/x-sh') return 'shell';
  if (mime === 'text/x-diff' || mime === 'text/x-patch') return 'diff';
  if (mime === 'application/sql' || mime === 'text/x-sql') return 'sql';
  if (mime === 'application/x-yaml' || mime === 'text/yaml') return 'yaml';
  if (mime === 'application/toml' || mime === 'text/x-toml') return 'toml';
  return '';
}

interface LangSpec {
  keywords: Set<string>;
  types: Set<string>;
  lineComments: string[];
  blockComment?: [string, string];
  tripleQuotes?: boolean;
  backtickString?: boolean;
  singleQuoteString?: boolean;
  doubleQuoteString?: boolean;
  decorators?: boolean;
  caseInsensitiveKeywords?: boolean;
}

const makeSet = (words: string) => new Set(words.split(/\s+/).filter(Boolean));

const SPECS: Record<string, LangSpec> = {
  python: {
    keywords: makeSet('False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield match case'),
    types: makeSet('int float str bool bytes list dict set tuple object Any Optional Union List Dict Set Tuple Callable'),
    lineComments: ['#'],
    tripleQuotes: true,
    singleQuoteString: true,
    doubleQuoteString: true,
    decorators: true,
  },
  go: {
    keywords: makeSet('break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var nil true false iota'),
    types: makeSet('bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr any comparable'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    backtickString: true,
    singleQuoteString: true,
    doubleQuoteString: true,
  },
  typescript: {
    keywords: makeSet('as async await break case catch class const continue debugger default declare delete do else enum export extends false finally for from function get if implements import in instanceof interface is keyof let module namespace new null of override package private protected public readonly return set static super switch this throw true try type typeof undefined var void while with yield satisfies'),
    types: makeSet('any boolean bigint number object string symbol unknown never void Promise Array Record Map Set Partial Required Readonly Pick Omit Error Date RegExp'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    backtickString: true,
    singleQuoteString: true,
    doubleQuoteString: true,
    decorators: true,
  },
  javascript: {
    keywords: makeSet('async await break case catch class const continue debugger default delete do else export extends false finally for from function get if import in instanceof let new null of return set static super switch this throw true try typeof undefined var void while with yield'),
    types: makeSet('Promise Array Object Map Set Error Date RegExp Number String Boolean Symbol BigInt'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    backtickString: true,
    singleQuoteString: true,
    doubleQuoteString: true,
  },
  swift: {
    keywords: makeSet('actor associatedtype async await break case catch class continue default defer deinit do else enum extension fallthrough false fileprivate for func guard if import in init inout internal is lazy let mutating nil nonisolated open operator override private protocol public repeat rethrows return self Self some static struct subscript super switch throw throws true try typealias var where while'),
    types: makeSet('Any AnyObject Bool Character Double Float Int Int8 Int16 Int32 Int64 String UInt Data Date URL Error Result Array Dictionary Set Optional View'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    tripleQuotes: true,
    doubleQuoteString: true,
    decorators: true,
  },
  kotlin: {
    keywords: makeSet('abstract actual annotation as break by catch class companion const constructor continue crossinline data do else enum expect external false final finally for fun get if import in infix init inline inner interface internal is lateinit noinline null object open operator out override package private protected public reified return sealed set super suspend tailrec this throw true try typealias typeof val var vararg when where while'),
    types: makeSet('Any Boolean Byte Char Double Float Int Long Nothing Short String Unit Array List MutableList Map MutableMap Set MutableSet Pair Triple Result'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    tripleQuotes: true,
    singleQuoteString: true,
    doubleQuoteString: true,
    decorators: true,
  },
  rust: {
    keywords: makeSet('as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait true type unsafe use where while'),
    types: makeSet('bool char f32 f64 i8 i16 i32 i64 i128 isize str u8 u16 u32 u64 u128 usize String Vec Option Result Box Arc Rc HashMap HashSet BTreeMap BTreeSet'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    doubleQuoteString: true,
  },
  java: {
    keywords: makeSet('abstract assert break case catch class const continue default do else enum extends false final finally for goto if implements import instanceof interface native new null package private protected public record return sealed static strictfp super switch synchronized this throw throws transient true try var void volatile while permits'),
    types: makeSet('boolean byte char double float int long short String Object Integer Long Double Float Boolean List Map Set Optional Stream Void'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    tripleQuotes: true,
    singleQuoteString: true,
    doubleQuoteString: true,
    decorators: true,
  },
  c: {
    keywords: makeSet('auto break case const continue default do else enum extern for goto if inline register restrict return sizeof static struct switch typedef union volatile while NULL true false'),
    types: makeSet('void char short int long float double signed unsigned size_t ssize_t int8_t int16_t int32_t int64_t uint8_t uint16_t uint32_t uint64_t bool FILE'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    singleQuoteString: true,
    doubleQuoteString: true,
  },
  cpp: {
    keywords: makeSet('alignas alignof auto break case catch class const constexpr consteval constinit continue decltype default delete do else enum explicit export extern false final for friend goto if inline mutable namespace new noexcept nullptr operator override private protected public register reinterpret_cast return sizeof static static_assert static_cast dynamic_cast const_cast struct switch template this throw true try typedef typeid typename union using virtual volatile while co_await co_return co_yield requires concept'),
    types: makeSet('void bool char wchar_t char8_t char16_t char32_t short int long float double signed unsigned size_t int8_t int16_t int32_t int64_t uint8_t uint16_t uint32_t uint64_t string vector map unordered_map set optional variant unique_ptr shared_ptr'),
    lineComments: ['//'],
    blockComment: ['/*', '*/'],
    singleQuoteString: true,
    doubleQuoteString: true,
  },
  shell: {
    keywords: makeSet('if then else elif fi for while until do done case esac in function select time coproc export local readonly unset declare typeset return exit break continue shift trap eval exec source cd echo printf read test set true false'),
    types: new Set(),
    lineComments: ['#'],
    singleQuoteString: true,
    doubleQuoteString: true,
    backtickString: true,
  },
  sql: {
    keywords: makeSet('select from where insert into values update set delete create table alter drop index view join inner left right full outer cross on as and or not null is in like ilike between exists case when then else end group by order asc desc having limit offset union all distinct primary key foreign references unique default constraint begin commit rollback transaction with true false explain'),
    types: makeSet('int integer bigint smallint serial text varchar char boolean bool date time timestamp timestamptz numeric decimal float real double json jsonb uuid bytea blob'),
    lineComments: ['--'],
    blockComment: ['/*', '*/'],
    singleQuoteString: true,
    doubleQuoteString: true,
    caseInsensitiveKeywords: true,
  },
  css: {
    keywords: makeSet('important from to and or not only screen print all'),
    types: new Set(),
    lineComments: [],
    blockComment: ['/*', '*/'],
    singleQuoteString: true,
    doubleQuoteString: true,
    decorators: true,
  },
  dockerfile: {
    keywords: makeSet('from run cmd label maintainer expose env add copy entrypoint volume user workdir arg onbuild stopsignal healthcheck shell as'),
    types: new Set(),
    lineComments: ['#'],
    singleQuoteString: true,
    doubleQuoteString: true,
    caseInsensitiveKeywords: true,
  },
  makefile: {
    keywords: makeSet('ifeq ifneq ifdef ifndef else endif include define endef export unexport override private vpath phony default suffixes precious intermediate secondary'),
    types: new Set(),
    lineComments: ['#'],
    singleQuoteString: true,
    doubleQuoteString: true,
  },
};

let lastHighlightHasMultilineSpan = false;

function wrap(kind: HighlightTokenKind, text: string): string {
  if (!lastHighlightHasMultilineSpan && text.indexOf('\n') !== -1) {
    lastHighlightHasMultilineSpan = true;
  }
  return `<span class="tok-${kind}">${escapeHtml(text)}</span>`;
}

/**
 * Fast path for tokens whose lexer guarantees single-line ASCII characters
 * with no HTML-special chars (`&`, `<`, `>`, `"`, `'`, `\n`).
 */
function wrapRaw(kind: HighlightTokenKind, text: string): string {
  return `<span class="tok-${kind}">${text}</span>`;
}

function isIdentStart(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95 || c === 36;
}

function isIdentPart(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 36;
}

function isAsciiAlpha(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122);
}

function isWordChar(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95;
}

function isDigit(c: number): boolean {
  return c >= 48 && c <= 57;
}

function isDigitOrUnder(c: number): boolean {
  return (c >= 48 && c <= 57) || c === 95;
}

function isHexOrUnder(c: number): boolean {
  return (c >= 48 && c <= 57) || (c >= 65 && c <= 70) || (c >= 97 && c <= 102) || c === 95;
}

function isUpper(c: number): boolean {
  return c >= 65 && c <= 90;
}

function isJsonNumChar(c: number): boolean {
  return (c >= 48 && c <= 57) || c === 46 || c === 101 || c === 69 || c === 43 || c === 45;
}

function isKvNumChar(c: number): boolean {
  return isJsonNumChar(c) || c === 95 || c === 58;
}

function isMarkupNameChar(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 58 || c === 45 || c === 46;
}

function isCssIdentPart(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 45;
}

function isCssUnitChar(c: number): boolean {
  return isAsciiAlpha(c) || c === 37;
}

function hasLowerAscii(word: string): boolean {
  for (let i = 0; i < word.length; i += 1) {
    const c = word.charCodeAt(i);
    if (c >= 97 && c <= 122) return true;
  }
  return false;
}

function highlightDiff(code: string): string {
  const lines = code.split('\n');
  const out = new Array<string>(lines.length);
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (line.startsWith('@@')) {
      out[i] = wrap('hunk', line);
    } else if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('diff ') || line.startsWith('index ')) {
      out[i] = wrap('attr', line);
    } else if (line.startsWith('+')) {
      out[i] = wrap('add', line);
    } else if (line.startsWith('-')) {
      out[i] = wrap('del', line);
    } else {
      out[i] = escapeHtml(line);
    }
  }
  return out.join('\n');
}

function highlightJson(code: string): string {
  let out = '';
  let plainStart = -1;
  const n = code.length;
  let i = 0;
  const flushPlain = (end: number) => {
    if (plainStart !== -1) {
      out += escapeHtml(code.slice(plainStart, end));
      plainStart = -1;
    }
  };
  while (i < n) {
    const c = code.charCodeAt(i);
    if (c === 34) {
      flushPlain(i);
      let j = i + 1;
      while (j < n) {
        const ch = code.charCodeAt(j);
        if (ch === 92 && j + 1 < n) {
          j += 2;
          continue;
        }
        if (ch === 34) {
          j += 1;
          break;
        }
        j += 1;
      }
      let k = j;
      while (k < n && (code.charCodeAt(k) === 32 || code.charCodeAt(k) === 9)) k += 1;
      const token = code.slice(i, j);
      out += k < n && code.charCodeAt(k) === 58 ? wrap('attr', token) : wrap('str', token);
      i = j;
      continue;
    }
    if (isDigit(c) || (c === 45 && i + 1 < n && isDigit(code.charCodeAt(i + 1)))) {
      flushPlain(i);
      let j = i + 1;
      while (j < n && isJsonNumChar(code.charCodeAt(j))) j += 1;
      out += wrapRaw('num', code.slice(i, j));
      i = j;
      continue;
    }
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      if (word === 'true' || word === 'false' || word === 'null') {
        flushPlain(i);
        out += wrapRaw('kw', word);
      } else if (plainStart === -1) {
        plainStart = i;
      }
      i = j;
      continue;
    }
    if (plainStart === -1) plainStart = i;
    i += 1;
  }
  flushPlain(n);
  return out;
}

function highlightKvLine(line: string, isToml: boolean): string {
  const len = line.length;
  let trimmedStart = 0;
  while (trimmedStart < len) {
    const c = line.charCodeAt(trimmedStart);
    if (c !== 32 && c !== 9 && c !== 13) break;
    trimmedStart += 1;
  }
  if (trimmedStart === len) return escapeHtml(line);
  const indent = trimmedStart > 0 ? line.slice(0, trimmedStart) : '';
  const rest = trimmedStart > 0 ? line.slice(trimmedStart) : line;
  if (rest.charCodeAt(0) === 35) {
    return escapeHtml(indent) + wrap('com', rest);
  }
  if (isToml && rest.charCodeAt(0) === 91) {
    const close = rest.indexOf(']');
    if (close > 0) {
      return escapeHtml(indent) + wrap('tag', rest.slice(0, close + 1)) + highlightKvInline(rest.slice(close + 1));
    }
  }
  const sep = isToml ? '=' : ':';
  if (!isToml && rest.charCodeAt(0) === 45 && rest.length > 1 && (rest.charCodeAt(1) === 32 || rest.charCodeAt(1) === 9)) {
    let p = 2;
    while (p < rest.length && (rest.charCodeAt(p) === 32 || rest.charCodeAt(p) === 9)) p += 1;
    return escapeHtml(indent) + wrap('op', rest.slice(0, p)) + highlightKvLine(rest.slice(p), isToml);
  }
  const sepIdx = rest.indexOf(sep);
  if (sepIdx > 0) {
    const key = rest.slice(0, sepIdx);
    if (/^[A-Za-z0-9_.\-"']+\s*$/.test(key)) {
      return escapeHtml(indent) + wrap('attr', key) + wrap('op', sep) + highlightKvInline(rest.slice(sepIdx + 1));
    }
  }
  return escapeHtml(indent) + highlightKvInline(rest);
}

function highlightKvInline(text: string): string {
  let out = '';
  let plainStart = -1;
  const n = text.length;
  let i = 0;
  const flushPlain = (end: number) => {
    if (plainStart !== -1) {
      out += escapeHtml(text.slice(plainStart, end));
      plainStart = -1;
    }
  };
  while (i < n) {
    const c = text.charCodeAt(i);
    if (c === 35 && (i === 0 || text.charCodeAt(i - 1) === 32 || text.charCodeAt(i - 1) === 9)) {
      flushPlain(i);
      out += wrap('com', text.slice(i));
      return out;
    }
    if (c === 34 || c === 39) {
      flushPlain(i);
      const q = c;
      let j = i + 1;
      while (j < n) {
        const ch = text.charCodeAt(j);
        if (q === 34 && ch === 92 && j + 1 < n) {
          j += 2;
          continue;
        }
        if (ch === q) {
          j += 1;
          break;
        }
        j += 1;
      }
      out += wrap('str', text.slice(i, j));
      i = j;
      continue;
    }
    if (isDigit(c) || (c === 45 && i + 1 < n && isDigit(text.charCodeAt(i + 1)))) {
      flushPlain(i);
      let j = i + 1;
      while (j < n && isKvNumChar(text.charCodeAt(j))) j += 1;
      out += wrap('num', text.slice(i, j));
      i = j;
      continue;
    }
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(text.charCodeAt(j))) j += 1;
      const word = text.slice(i, j);
      if (word === 'true' || word === 'false' || word === 'null' || word === 'yes' || word === 'no') {
        flushPlain(i);
        out += wrap('kw', word);
      } else if (plainStart === -1) {
        plainStart = i;
      }
      i = j;
      continue;
    }
    if (plainStart === -1) plainStart = i;
    i += 1;
  }
  flushPlain(n);
  return out;
}

function highlightMarkup(code: string): string {
  let out = '';
  const n = code.length;
  let i = 0;
  while (i < n) {
    if (code.charCodeAt(i) === 60) {
      if (code.startsWith('<!--', i)) {
        const end = code.indexOf('-->', i + 4);
        const stop = end === -1 ? n : end + 3;
        out += wrap('com', code.slice(i, stop));
        i = stop;
        continue;
      }
      const next = i + 1 < n ? code.charCodeAt(i + 1) : 0;
      if (next === 47 || next === 33 || next === 63 || isAsciiAlpha(next)) {
        let j = i + 1;
        out += wrap('op', '<');
        if (j < n && (code.charCodeAt(j) === 47 || code.charCodeAt(j) === 33 || code.charCodeAt(j) === 63)) {
          out += wrap('op', code[j]);
          j += 1;
        }
        const nameStart = j;
        while (j < n && isMarkupNameChar(code.charCodeAt(j))) j += 1;
        if (j > nameStart) out += wrapRaw('tag', code.slice(nameStart, j));
        let attrPlainStart = -1;
        const flushAttrPlain = (end: number) => {
          if (attrPlainStart !== -1) {
            out += escapeHtml(code.slice(attrPlainStart, end));
            attrPlainStart = -1;
          }
        };
        while (j < n) {
          const ch = code.charCodeAt(j);
          if (ch === 62) {
            flushAttrPlain(j);
            out += wrap('op', '>');
            j += 1;
            break;
          }
          if (ch === 47 && j + 1 < n && code.charCodeAt(j + 1) === 62) {
            flushAttrPlain(j);
            out += wrap('op', '/>');
            j += 2;
            break;
          }
          if (ch === 34 || ch === 39) {
            flushAttrPlain(j);
            let k = j + 1;
            while (k < n && code.charCodeAt(k) !== ch) k += 1;
            if (k < n) k += 1;
            out += wrap('str', code.slice(j, k));
            j = k;
            continue;
          }
          if (ch === 61) {
            flushAttrPlain(j);
            out += wrap('op', '=');
            j += 1;
            continue;
          }
          if (isMarkupNameChar(ch)) {
            flushAttrPlain(j);
            let k = j + 1;
            while (k < n && isMarkupNameChar(code.charCodeAt(k))) k += 1;
            out += wrapRaw('attr', code.slice(j, k));
            j = k;
            continue;
          }
          if (attrPlainStart === -1) attrPlainStart = j;
          j += 1;
        }
        flushAttrPlain(j);
        i = j;
        continue;
      }
    }
    const nextLt = code.indexOf('<', i + 1);
    const stop = nextLt === -1 ? n : nextLt;
    out += escapeHtml(code.slice(i, stop));
    i = stop;
  }
  return out;
}

function highlightWithSpec(code: string, spec: LangSpec, lang: string): string {
  let out = '';
  let plainStart = -1;
  const n = code.length;
  let i = 0;

  const blockOpen = spec.blockComment?.[0] ?? '';
  const blockClose = spec.blockComment?.[1] ?? '';
  const blockOpen0 = blockOpen.length > 0 ? blockOpen.charCodeAt(0) : -1;
  const lc0 = spec.lineComments.length > 0 ? spec.lineComments[0] : '';
  const lc0Code = lc0.length > 0 ? lc0.charCodeAt(0) : -1;
  const isShell = lang === 'shell';
  const isCss = lang === 'css';
  const isCCpp = lang === 'c' || lang === 'cpp';
  const isMake = lang === 'makefile';
  const isCaseInsensitiveKw = Boolean(spec.caseInsensitiveKeywords);
  const checkUpperType =
    !isShell && lang !== 'sql' && lang !== 'dockerfile' && !isMake;

  const flushPlain = (end: number) => {
    if (plainStart !== -1) {
      out += escapeHtml(code.slice(plainStart, end));
      plainStart = -1;
    }
  };

  while (i < n) {
    const c = code.charCodeAt(i);

    // Block comment
    if (c === blockOpen0 && code.startsWith(blockOpen, i)) {
      flushPlain(i);
      const end = code.indexOf(blockClose, i + blockOpen.length);
      const stop = end === -1 ? n : end + blockClose.length;
      out += wrap('com', code.slice(i, stop));
      i = stop;
      continue;
    }

    // Line comments
    if (c === lc0Code && code.startsWith(lc0, i)) {
      if (!(lc0 === '#' && isShell && i > 0 && isIdentPart(code.charCodeAt(i - 1)))) {
        flushPlain(i);
        const nl = code.indexOf('\n', i);
        const stop = nl === -1 ? n : nl;
        out += wrap('com', code.slice(i, stop));
        i = stop;
        continue;
      }
    } else if (spec.lineComments.length > 1) {
      let matched = false;
      for (let m = 1; m < spec.lineComments.length; m += 1) {
        const lc = spec.lineComments[m];
        if (c === lc.charCodeAt(0) && code.startsWith(lc, i)) {
          flushPlain(i);
          const nl = code.indexOf('\n', i);
          const stop = nl === -1 ? n : nl;
          out += wrap('com', code.slice(i, stop));
          i = stop;
          matched = true;
          break;
        }
      }
      if (matched) continue;
    }

    // Triple-quoted strings
    if (
      spec.tripleQuotes &&
      (c === 34 || c === 39) &&
      i + 2 < n &&
      code.charCodeAt(i + 1) === c &&
      code.charCodeAt(i + 2) === c
    ) {
      flushPlain(i);
      let j = i + 3;
      while (j < n) {
        const ch = code.charCodeAt(j);
        if (ch === 92 && j + 1 < n) {
          j += 2;
          continue;
        }
        if (
          ch === c &&
          j + 2 < n &&
          code.charCodeAt(j + 1) === c &&
          code.charCodeAt(j + 2) === c
        ) {
          j += 3;
          break;
        }
        j += 1;
      }
      out += wrap('str', code.slice(i, j));
      i = j;
      continue;
    }

    // Quoted strings
    if (
      (c === 34 && spec.doubleQuoteString) ||
      (c === 39 && spec.singleQuoteString) ||
      (c === 96 && spec.backtickString)
    ) {
      flushPlain(i);
      const q = c;
      let j = i + 1;
      while (j < n) {
        const ch = code.charCodeAt(j);
        if (ch === 92 && j + 1 < n && !(q === 39 && isShell)) {
          j += 2;
          continue;
        }
        if (ch === q) {
          j += 1;
          break;
        }
        if (ch === 10 && q !== 96 && !spec.tripleQuotes && !isShell) {
          break;
        }
        j += 1;
      }
      out += wrap('str', code.slice(i, j));
      i = j;
      continue;
    }

    // Decorators / CSS at-rules / annotations
    if (spec.decorators && c === 64 && i + 1 < n && isIdentStart(code.charCodeAt(i + 1))) {
      flushPlain(i);
      let j = i + 1;
      while (j < n) {
        const ch = code.charCodeAt(j);
        if (!isIdentPart(ch) && ch !== 46 && ch !== 45) break;
        j += 1;
      }
      out += wrap('attr', code.slice(i, j));
      i = j;
      continue;
    }

    // C/C++ preprocessor directives
    if (isCCpp && c === 35 && i + 1 < n && isAsciiAlpha(code.charCodeAt(i + 1))) {
      flushPlain(i);
      let j = i + 1;
      while (j < n && isWordChar(code.charCodeAt(j))) j += 1;
      out += wrapRaw('kw', code.slice(i, j));
      i = j;
      continue;
    }

    // CSS property name
    if (isCss && (c === 45 || isAsciiAlpha(c))) {
      let j = i + 1;
      while (j < n && isCssIdentPart(code.charCodeAt(j))) j += 1;
      let k = j;
      while (k < n && (code.charCodeAt(k) === 32 || code.charCodeAt(k) === 9)) k += 1;
      const word = code.slice(i, j);
      if (k < n && code.charCodeAt(k) === 58 && word.charCodeAt(0) !== 58) {
        flushPlain(i);
        out += wrapRaw('attr', word);
      } else if (spec.keywords.has(word)) {
        flushPlain(i);
        out += wrapRaw('kw', word);
      } else if (plainStart === -1) {
        plainStart = i;
      }
      i = j;
      continue;
    }

    // Numbers
    if (isDigit(c)) {
      flushPlain(i);
      let j = i + 1;
      if (c === 48 && j < n) {
        const nc = code.charCodeAt(j);
        if (nc === 120 || nc === 88 || nc === 98 || nc === 66 || nc === 111 || nc === 79) {
          j += 1;
          while (j < n && isHexOrUnder(code.charCodeAt(j))) j += 1;
        } else {
          while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
          if (j + 1 < n && code.charCodeAt(j) === 46 && isDigit(code.charCodeAt(j + 1))) {
            j += 1;
            while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
          }
          if (j < n && (code.charCodeAt(j) === 101 || code.charCodeAt(j) === 69)) {
            j += 1;
            if (j < n && (code.charCodeAt(j) === 43 || code.charCodeAt(j) === 45)) j += 1;
            while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
          }
        }
      } else {
        while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
        if (j + 1 < n && code.charCodeAt(j) === 46 && isDigit(code.charCodeAt(j + 1))) {
          j += 1;
          while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
        }
        if (j < n && (code.charCodeAt(j) === 101 || code.charCodeAt(j) === 69)) {
          j += 1;
          if (j < n && (code.charCodeAt(j) === 43 || code.charCodeAt(j) === 45)) j += 1;
          while (j < n && isDigitOrUnder(code.charCodeAt(j))) j += 1;
        }
      }
      if (isCss) {
        while (j < n && isCssUnitChar(code.charCodeAt(j))) j += 1;
      }
      out += wrapRaw('num', code.slice(i, j));
      i = j;
      continue;
    }

    // Makefile special dot targets (.PHONY, .DEFAULT, etc.)
    if (isMake && c === 46 && i + 1 < n && isUpper(code.charCodeAt(i + 1))) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      if (spec.keywords.has(word.slice(1).toLowerCase())) {
        flushPlain(i);
        out += wrapRaw('kw', word);
      } else if (plainStart === -1) {
        plainStart = i;
      }
      i = j;
      continue;
    }

    // Identifiers, keywords, types, functions
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      const cmp = isCaseInsensitiveKw ? word.toLowerCase() : word;
      if (isCaseInsensitiveKw ? spec.keywords.has(cmp) : spec.keywords.has(word)) {
        flushPlain(i);
        out += wrapRaw('kw', word);
      } else if (spec.types.has(cmp) || (isCaseInsensitiveKw && spec.types.has(word))) {
        flushPlain(i);
        out += wrapRaw('type', word);
      } else {
        let k = j;
        while (k < n && (code.charCodeAt(k) === 32 || code.charCodeAt(k) === 9)) k += 1;
        if (k < n && code.charCodeAt(k) === 40 && !isShell) {
          flushPlain(i);
          out += wrapRaw('fn', word);
        } else if (checkUpperType && word.length > 1 && isUpper(c) && hasLowerAscii(word)) {
          flushPlain(i);
          out += wrapRaw('type', word);
        } else if (plainStart === -1) {
          plainStart = i;
        }
      }
      i = j;
      continue;
    }

    if (plainStart === -1) plainStart = i;
    i += 1;
  }
  flushPlain(n);
  return out;
}

export function highlightCodeHtml(code: string, lang?: string): string {
  lastHighlightHasMultilineSpan = false;
  const src = String(code ?? '');
  if (!src) return '';
  const norm = normalizeHighlightLang(lang);
  if (!norm) return escapeHtml(src);
  if (norm === 'diff') return highlightDiff(src);
  if (norm === 'json') return highlightJson(src);
  if (norm === 'yaml' || norm === 'toml') {
    const isToml = norm === 'toml';
    return src
      .split('\n')
      .map((line) => highlightKvLine(line, isToml))
      .join('\n');
  }
  if (norm === 'html' || norm === 'xml') return highlightMarkup(src);
  const spec = SPECS[norm];
  if (!spec) return escapeHtml(src);
  return highlightWithSpec(src, spec, norm);
}

/**
 * Splits highlighted HTML cleanly per line while keeping any multi-line
 * `<span class="tok-...">...</span>` balanced inside every line.
 */
export function highlightLinesHtml(code: string, lang?: string): string[] {
  const highlighted = highlightCodeHtml(code, lang);
  if (!highlighted) return [''];
  if (!lastHighlightHasMultilineSpan || highlighted.indexOf('<span') === -1) {
    return highlighted.split('\n');
  }
  const rawLines = highlighted.split('\n');
  const openStack: string[] = [];
  const closeTag = '</span>';
  for (let i = 0; i < rawLines.length; i += 1) {
    const line = rawLines[i];
    if (openStack.length === 0 && line.indexOf('<') === -1) {
      continue;
    }
    const prefix =
      openStack.length === 0
        ? ''
        : openStack.length === 1
          ? openStack[0]
          : openStack.join('');
    let pos = line.indexOf('<', 0);
    while (pos !== -1) {
      const c1 = line.charCodeAt(pos + 1);
      if (c1 === 47 && line.startsWith(closeTag, pos)) {
        openStack.pop();
        pos = line.indexOf('<', pos + 7);
      } else if (c1 === 115 && line.startsWith('<span class="tok-', pos)) {
        const gt = line.indexOf('>', pos + 17);
        if (gt === -1) break;
        openStack.push(line.slice(pos, gt + 1));
        pos = line.indexOf('<', gt + 1);
      } else {
        pos = line.indexOf('<', pos + 1);
      }
    }
    if (prefix || openStack.length > 0) {
      const suffix =
        openStack.length === 0
          ? ''
          : openStack.length === 1
            ? closeTag
            : closeTag.repeat(openStack.length);
      rawLines[i] = prefix + line + suffix;
    }
  }
  return rawLines;
}

/**
 * RFC-4180 aware CSV/TSV parser returning rows of unescaped cell strings.
 */
export function parseCsvRows(text: string, delimiter = ','): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = '';
  let segStart = 0;
  let inQuotes = false;
  const n = text.length;
  const delimCode = delimiter.charCodeAt(0);
  let i = 0;
  while (i < n) {
    if (inQuotes) {
      const nextQuote = text.indexOf('"', i);
      if (nextQuote === -1) {
        field += text.slice(segStart);
        segStart = n;
        break;
      }
      if (nextQuote + 1 < n && text.charCodeAt(nextQuote + 1) === 34) {
        field += text.slice(segStart, nextQuote + 1);
        i = nextQuote + 2;
        segStart = i;
      } else {
        field += text.slice(segStart, nextQuote);
        inQuotes = false;
        i = nextQuote + 1;
        segStart = i;
      }
      continue;
    }
    const ch = text.charCodeAt(i);
    if (ch === delimCode) {
      row.push(field.length === 0 ? text.slice(segStart, i) : field + text.slice(segStart, i));
      field = '';
      i += 1;
      segStart = i;
    } else if (ch === 34) {
      if (i > segStart) field += text.slice(segStart, i);
      inQuotes = true;
      i += 1;
      segStart = i;
    } else if (ch === 10) {
      row.push(field.length === 0 ? text.slice(segStart, i) : field + text.slice(segStart, i));
      rows.push(row);
      row = [];
      field = '';
      i += 1;
      segStart = i;
    } else if (ch === 13) {
      row.push(field.length === 0 ? text.slice(segStart, i) : field + text.slice(segStart, i));
      rows.push(row);
      row = [];
      field = '';
      i += i + 1 < n && text.charCodeAt(i + 1) === 10 ? 2 : 1;
      segStart = i;
    } else {
      i += 1;
    }
  }
  const tail = field.length === 0 ? text.slice(segStart) : field + text.slice(segStart);
  if (tail.length > 0 || row.length > 0) {
    row.push(tail);
    rows.push(row);
  }
  return rows;
}

const NAMED_HTML_ENTITIES: Record<string, string> = {
  amp: '&',
  lt: '<',
  gt: '>',
  quot: '"',
  apos: "'",
};

function decodeEntityAt(s: string, ampIdx: number): { ch: string; nextIdx: number } | null {
  const semi = s.indexOf(';', ampIdx + 1);
  if (semi === -1 || semi - ampIdx > 10) return null;
  const body = s.slice(ampIdx + 1, semi);
  if (body.length === 0) return null;
  if (body.charCodeAt(0) === 35) {
    const isHex = body.charCodeAt(1) === 120 || body.charCodeAt(1) === 88;
    const code = Number.parseInt(body.slice(isHex ? 2 : 1), isHex ? 16 : 10);
    if (Number.isInteger(code) && code >= 0 && code <= 0x10ffff) {
      return { ch: String.fromCodePoint(code), nextIdx: semi + 1 };
    }
    return null;
  }
  const named = NAMED_HTML_ENTITIES[body];
  if (named !== undefined) {
    return { ch: named, nextIdx: semi + 1 };
  }
  return null;
}

/**
 * Highlights case-insensitive query matches inside already-escaped HTML text nodes
 * without matching inside HTML tags or splitting HTML entities (e.g. `&lt;`, `&amp;`).
 */
export function highlightMatchesInHtml(html: string, query: string, activeLineMatch: boolean): string {
  if (!query || !html) return html;
  const lowerQ = query.toLowerCase();
  const qLen = lowerQ.length;
  let out = '';
  let i = 0;
  const n = html.length;
  let firstInLine = activeLineMatch;
  while (i < n) {
    const lt = html.indexOf('<', i);
    const textEnd = lt === -1 ? n : lt;
    if (textEnd > i) {
      const chunk = html.slice(i, textEnd);
      if (chunk.indexOf('&') === -1) {
        const lowerChunk = chunk.toLowerCase();
        if (lowerChunk.length === chunk.length) {
          let idx = lowerChunk.indexOf(lowerQ, 0);
          if (idx === -1) {
            out += chunk;
          } else {
            let pos = 0;
            while (idx !== -1) {
              out += chunk.slice(pos, idx);
              const cls = firstInLine ? 'fp-find-hit is-current' : 'fp-find-hit';
              out += `<mark class="${cls}">${chunk.slice(idx, idx + qLen)}</mark>`;
              firstInLine = false;
              pos = idx + qLen;
              idx = lowerChunk.indexOf(lowerQ, pos);
            }
            out += chunk.slice(pos);
          }
        } else {
          // Case-fold map when lowercasing changes string length (e.g. U+0130 -> "i\u0307").
          // Push one UTF-16 code unit per slot so decodedLower indices align with rawStarts/rawEnds.
          const decodedChars: string[] = [];
          const rawStarts: number[] = [];
          const rawEnds: number[] = [];
          const cLen = chunk.length;
          for (let p = 0; p < cLen; p += 1) {
            const lower = chunk[p].toLowerCase();
            const rEnd = p + 1;
            for (let c = 0; c < lower.length; c += 1) {
              decodedChars.push(lower[c]);
              rawStarts.push(p);
              rawEnds.push(rEnd);
            }
          }
          const decodedLower = decodedChars.join('');
          let idx = decodedLower.indexOf(lowerQ, 0);
          if (idx === -1) {
            out += chunk;
          } else {
            let rawPos = 0;
            while (idx !== -1 && idx + qLen <= rawEnds.length) {
              const matchStart = rawStarts[idx];
              const matchEnd = rawEnds[idx + qLen - 1];
              out += chunk.slice(rawPos, matchStart);
              const cls = firstInLine ? 'fp-find-hit is-current' : 'fp-find-hit';
              out += `<mark class="${cls}">${chunk.slice(matchStart, matchEnd)}</mark>`;
              firstInLine = false;
              rawPos = matchEnd;
              idx = decodedLower.indexOf(lowerQ, idx + qLen);
            }
            out += chunk.slice(rawPos);
          }
        }
      } else {
        // Entity-aware scan: decode entities to match actual characters while preserving entity markup.
        // Push one UTF-16 code unit per slot so decodedLower indices always align with rawStarts/rawEnds,
        // even for entities/characters that expand under toLowerCase() (e.g. U+0130) or surrogate pairs.
        const decodedChars: string[] = [];
        const rawStarts: number[] = [];
        const rawEnds: number[] = [];
        const pushLower = (lower: string, rStart: number, rEnd: number): void => {
          for (let c = 0; c < lower.length; c += 1) {
            decodedChars.push(lower[c]);
            rawStarts.push(rStart);
            rawEnds.push(rEnd);
          }
        };
        let p = 0;
        const cLen = chunk.length;
        while (p < cLen) {
          if (chunk.charCodeAt(p) === 38) {
            const dec = decodeEntityAt(chunk, p);
            if (dec) {
              pushLower(dec.ch.toLowerCase(), p, dec.nextIdx);
              p = dec.nextIdx;
              continue;
            }
          }
          pushLower(chunk[p].toLowerCase(), p, p + 1);
          p += 1;
        }
        const decodedLower = decodedChars.join('');
        let dPos = 0;
        let rawPos = 0;
        let idx = decodedLower.indexOf(lowerQ, dPos);
        while (idx !== -1 && idx + qLen <= rawEnds.length) {
          const matchStart = rawStarts[idx];
          const matchEnd = rawEnds[idx + qLen - 1];
          out += chunk.slice(rawPos, matchStart);
          const cls = firstInLine ? 'fp-find-hit is-current' : 'fp-find-hit';
          out += `<mark class="${cls}">${chunk.slice(matchStart, matchEnd)}</mark>`;
          firstInLine = false;
          rawPos = matchEnd;
          dPos = idx + qLen;
          idx = decodedLower.indexOf(lowerQ, dPos);
        }
        out += chunk.slice(rawPos);
      }
    }
    if (lt === -1) break;
    const gt = html.indexOf('>', lt);
    if (gt === -1) {
      out += html.slice(lt);
      break;
    }
    out += html.slice(lt, gt + 1);
    i = gt + 1;
  }
  return out;
}
