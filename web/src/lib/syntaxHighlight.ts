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

function wrap(kind: HighlightTokenKind, text: string): string {
  return `<span class="tok-${kind}">${escapeHtml(text)}</span>`;
}

function isIdentStart(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95 || c === 36;
}

function isIdentPart(c: number): boolean {
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 36;
}

function isDigit(c: number): boolean {
  return c >= 48 && c <= 57;
}

function isUpper(c: number): boolean {
  return c >= 65 && c <= 90;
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
  const n = code.length;
  let i = 0;
  while (i < n) {
    const c = code.charCodeAt(i);
    if (c === 34) {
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
      if (k < n && code.charCodeAt(k) === 58) {
        out += wrap('attr', token);
      } else {
        out += wrap('str', token);
      }
      i = j;
      continue;
    }
    if (isDigit(c) || (c === 45 && i + 1 < n && isDigit(code.charCodeAt(i + 1)))) {
      let j = i + 1;
      while (j < n && /[0-9.eE+\-]/.test(code[j])) j += 1;
      out += wrap('num', code.slice(i, j));
      i = j;
      continue;
    }
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      if (word === 'true' || word === 'false' || word === 'null') {
        out += wrap('kw', word);
      } else {
        out += escapeHtml(word);
      }
      i = j;
      continue;
    }
    out += escapeHtml(code[i]);
    i += 1;
  }
  return out;
}

function highlightKvLine(line: string, isToml: boolean): string {
  const trimmedStart = line.search(/\S/);
  if (trimmedStart === -1) return escapeHtml(line);
  const indent = line.slice(0, trimmedStart);
  const rest = line.slice(trimmedStart);
  if (rest.startsWith('#')) {
    return escapeHtml(indent) + wrap('com', rest);
  }
  if (isToml && rest.startsWith('[') && rest.includes(']')) {
    const close = rest.indexOf(']');
    const tail = rest.slice(close + 1);
    return escapeHtml(indent) + wrap('tag', rest.slice(0, close + 1)) + highlightKvInline(tail);
  }
  const sep = isToml ? '=' : ':';
  const listPrefix = !isToml && /^-\s+/.exec(rest);
  if (listPrefix) {
    return escapeHtml(indent) + wrap('op', listPrefix[0]) + highlightKvLine(rest.slice(listPrefix[0].length), isToml);
  }
  const sepIdx = rest.indexOf(sep);
  if (sepIdx > 0) {
    const key = rest.slice(0, sepIdx);
    if (/^[A-Za-z0-9_.\-"']+\s*$/.test(key)) {
      const val = rest.slice(sepIdx + 1);
      return escapeHtml(indent) + wrap('attr', key) + wrap('op', sep) + highlightKvInline(val);
    }
  }
  return escapeHtml(indent) + highlightKvInline(rest);
}

function highlightKvInline(text: string): string {
  let out = '';
  const n = text.length;
  let i = 0;
  while (i < n) {
    const c = text.charCodeAt(i);
    if (c === 35 && (i === 0 || text.charCodeAt(i - 1) === 32 || text.charCodeAt(i - 1) === 9)) {
      out += wrap('com', text.slice(i));
      break;
    }
    if (c === 34 || c === 39) {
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
      let j = i + 1;
      while (j < n && /[0-9._eE+\-:]/.test(text[j])) j += 1;
      out += wrap('num', text.slice(i, j));
      i = j;
      continue;
    }
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(codeChar(text, j))) j += 1;
      const word = text.slice(i, j);
      if (word === 'true' || word === 'false' || word === 'null' || word === 'yes' || word === 'no') {
        out += wrap('kw', word);
      } else {
        out += escapeHtml(word);
      }
      i = j;
      continue;
    }
    out += escapeHtml(text[i]);
    i += 1;
  }
  return out;
}

function codeChar(s: string, idx: number): number {
  return s.charCodeAt(idx);
}

function highlightMarkup(code: string): string {
  let out = '';
  const n = code.length;
  let i = 0;
  while (i < n) {
    if (code.startsWith('<!--', i)) {
      const end = code.indexOf('-->', i + 4);
      const stop = end === -1 ? n : end + 3;
      out += wrap('com', code.slice(i, stop));
      i = stop;
      continue;
    }
    if (code.charCodeAt(i) === 60) {
      const next = i + 1 < n ? code.charCodeAt(i + 1) : 0;
      if (next === 47 || next === 33 || next === 63 || (next >= 65 && next <= 90) || (next >= 97 && next <= 122)) {
        let j = i + 1;
        out += wrap('op', '<');
        if (j < n && (code.charCodeAt(j) === 47 || code.charCodeAt(j) === 33 || code.charCodeAt(j) === 63)) {
          out += wrap('op', code[j]);
          j += 1;
        }
        const nameStart = j;
        while (j < n && /[A-Za-z0-9_:\-.]/.test(code[j])) j += 1;
        if (j > nameStart) out += wrap('tag', code.slice(nameStart, j));
        while (j < n) {
          const ch = code.charCodeAt(j);
          if (ch === 62) {
            out += wrap('op', '>');
            j += 1;
            break;
          }
          if (ch === 47 && j + 1 < n && code.charCodeAt(j + 1) === 62) {
            out += wrap('op', '/>');
            j += 2;
            break;
          }
          if (ch === 34 || ch === 39) {
            let k = j + 1;
            while (k < n && code.charCodeAt(k) !== ch) k += 1;
            if (k < n) k += 1;
            out += wrap('str', code.slice(j, k));
            j = k;
            continue;
          }
          if (ch === 61) {
            out += wrap('op', '=');
            j += 1;
            continue;
          }
          if (/[A-Za-z0-9_:\-.]/.test(code[j])) {
            let k = j + 1;
            while (k < n && /[A-Za-z0-9_:\-.]/.test(code[k])) k += 1;
            out += wrap('attr', code.slice(j, k));
            j = k;
            continue;
          }
          out += escapeHtml(code[j]);
          j += 1;
        }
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
  const n = code.length;
  let i = 0;

  while (i < n) {
    const c = code.charCodeAt(i);

    // Block comment
    if (spec.blockComment) {
      const [open, close] = spec.blockComment;
      if (c === open.charCodeAt(0) && code.startsWith(open, i)) {
        const end = code.indexOf(close, i + open.length);
        const stop = end === -1 ? n : end + close.length;
        out += wrap('com', code.slice(i, stop));
        i = stop;
        continue;
      }
    }

    // Line comments
    let matchedComment = false;
    for (let m = 0; m < spec.lineComments.length; m += 1) {
      const lc = spec.lineComments[m];
      if (c === lc.charCodeAt(0) && code.startsWith(lc, i)) {
        if (lc === '#' && lang === 'shell' && i > 0 && isIdentPart(code.charCodeAt(i - 1))) {
          continue;
        }
        const nl = code.indexOf('\n', i);
        const stop = nl === -1 ? n : nl;
        out += wrap('com', code.slice(i, stop));
        i = stop;
        matchedComment = true;
        break;
      }
    }
    if (matchedComment) continue;

    // Triple-quoted strings
    if (spec.tripleQuotes && (c === 34 || c === 39)) {
      const q = code[i];
      if (code.startsWith(q + q + q, i)) {
        let j = i + 3;
        while (j < n) {
          if (code.charCodeAt(j) === 92 && j + 1 < n) {
            j += 2;
            continue;
          }
          if (code.startsWith(q + q + q, j)) {
            j += 3;
            break;
          }
          j += 1;
        }
        out += wrap('str', code.slice(i, j));
        i = j;
        continue;
      }
    }

    // Quoted strings
    if (
      (c === 34 && spec.doubleQuoteString) ||
      (c === 39 && spec.singleQuoteString) ||
      (c === 96 && spec.backtickString)
    ) {
      const q = c;
      let j = i + 1;
      while (j < n) {
        const ch = code.charCodeAt(j);
        if (ch === 92 && j + 1 < n && !(q === 39 && lang === 'shell')) {
          j += 2;
          continue;
        }
        if (ch === q) {
          j += 1;
          break;
        }
        if (ch === 10 && q !== 96 && !spec.tripleQuotes && lang !== 'shell') {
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
      let j = i + 1;
      while (j < n && (isIdentPart(code.charCodeAt(j)) || code.charCodeAt(j) === 46 || code.charCodeAt(j) === 45)) j += 1;
      out += wrap('attr', code.slice(i, j));
      i = j;
      continue;
    }

    // C/C++ preprocessor directives
    if ((lang === 'c' || lang === 'cpp') && c === 35 && i + 1 < n && /[A-Za-z]/.test(code[i + 1])) {
      let j = i + 1;
      while (j < n && /[A-Za-z0-9_]/.test(code[j])) j += 1;
      out += wrap('kw', code.slice(i, j));
      i = j;
      continue;
    }

    // CSS property name
    if (lang === 'css' && (c === 45 || (c >= 97 && c <= 122) || (c >= 65 && c <= 90))) {
      let j = i + 1;
      while (j < n && /[A-Za-z0-9_\-]/.test(code[j])) j += 1;
      let k = j;
      while (k < n && (code.charCodeAt(k) === 32 || code.charCodeAt(k) === 9)) k += 1;
      const word = code.slice(i, j);
      if (k < n && code.charCodeAt(k) === 58 && !word.startsWith(':')) {
        out += wrap('attr', word);
      } else if (spec.keywords.has(word)) {
        out += wrap('kw', word);
      } else {
        out += escapeHtml(word);
      }
      i = j;
      continue;
    }

    // Numbers
    if (isDigit(c)) {
      let j = i + 1;
      if (c === 48 && j < n && (code[j] === 'x' || code[j] === 'X' || code[j] === 'b' || code[j] === 'B' || code[j] === 'o' || code[j] === 'O')) {
        j += 1;
        while (j < n && /[0-9a-fA-F_]/.test(code[j])) j += 1;
      } else {
        while (j < n && /[0-9_]/.test(code[j])) j += 1;
        if (j + 1 < n && code.charCodeAt(j) === 46 && isDigit(code.charCodeAt(j + 1))) {
          j += 1;
          while (j < n && /[0-9_]/.test(code[j])) j += 1;
        }
        if (j < n && (code[j] === 'e' || code[j] === 'E')) {
          j += 1;
          if (j < n && (code[j] === '+' || code[j] === '-')) j += 1;
          while (j < n && /[0-9_]/.test(code[j])) j += 1;
        }
      }
      if (lang === 'css') {
        while (j < n && /[a-zA-Z%]/.test(code[j])) j += 1;
      }
      out += wrap('num', code.slice(i, j));
      i = j;
      continue;
    }

    // Makefile special dot targets (.PHONY, .DEFAULT, etc.)
    if (lang === 'makefile' && c === 46 && i + 1 < n && isUpper(code.charCodeAt(i + 1))) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      if (spec.keywords.has(word.slice(1).toLowerCase())) {
        out += wrap('kw', word);
      } else {
        out += escapeHtml(word);
      }
      i = j;
      continue;
    }

    // Identifiers, keywords, types, functions
    if (isIdentStart(c)) {
      let j = i + 1;
      while (j < n && isIdentPart(code.charCodeAt(j))) j += 1;
      const word = code.slice(i, j);
      const cmp = spec.caseInsensitiveKeywords ? word.toLowerCase() : word;
      if (lang === 'sql' || lang === 'dockerfile' ? spec.keywords.has(cmp) : spec.keywords.has(word)) {
        out += wrap('kw', word);
      } else if (spec.types.has(cmp) || spec.types.has(word)) {
        out += wrap('type', word);
      } else {
        let k = j;
        while (k < n && (code.charCodeAt(k) === 32 || code.charCodeAt(k) === 9)) k += 1;
        if (k < n && code.charCodeAt(k) === 40 && lang !== 'shell') {
          out += wrap('fn', word);
        } else if (
          word.length > 1 &&
          isUpper(word.charCodeAt(0)) &&
          /[a-z]/.test(word) &&
          lang !== 'shell' &&
          lang !== 'sql' &&
          lang !== 'dockerfile' &&
          lang !== 'makefile'
        ) {
          out += wrap('type', word);
        } else {
          out += escapeHtml(word);
        }
      }
      i = j;
      continue;
    }

    out += escapeHtml(code[i]);
    i += 1;
  }
  return out;
}

export function highlightCodeHtml(code: string, lang?: string): string {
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
  const rawLines = highlighted.split('\n');
  const openTagRe = /<span class="tok-[a-z]+">|<\/span>/g;
  const openStack: string[] = [];
  const out = new Array<string>(rawLines.length);
  for (let i = 0; i < rawLines.length; i += 1) {
    const line = rawLines[i];
    const prefix = openStack.join('');
    openTagRe.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = openTagRe.exec(line)) !== null) {
      if (m[0] === '</span>') {
        openStack.pop();
      } else {
        openStack.push(m[0]);
      }
    }
    const suffix = '</span>'.repeat(openStack.length);
    out[i] = prefix + line + suffix;
  }
  return out;
}

/**
 * RFC-4180 aware CSV/TSV parser returning rows of unescaped cell strings.
 */
export function parseCsvRows(text: string, delimiter = ','): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = '';
  let inQuotes = false;
  const n = text.length;
  for (let i = 0; i < n; i += 1) {
    const ch = text[i];
    if (inQuotes) {
      if (ch === '"') {
        if (i + 1 < n && text[i + 1] === '"') {
          field += '"';
          i += 1;
        } else {
          inQuotes = false;
        }
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === delimiter) {
      row.push(field);
      field = '';
    } else if (ch === '\r') {
      if (i + 1 < n && text[i + 1] === '\n') i += 1;
      row.push(field);
      rows.push(row);
      row = [];
      field = '';
    } else if (ch === '\n') {
      row.push(field);
      rows.push(row);
      row = [];
      field = '';
    } else {
      field += ch;
    }
  }
  if (field.length > 0 || row.length > 0) {
    row.push(field);
    rows.push(row);
  }
  return rows;
}
