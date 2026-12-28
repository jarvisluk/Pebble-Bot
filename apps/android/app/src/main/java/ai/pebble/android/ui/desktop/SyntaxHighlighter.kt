package ai.pebble.android.ui.desktop

import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight

object SyntaxHighlighter {
    private const val MAX_HIGHLIGHT_CHARS = 180_000
    private const val MAX_LINE_CACHE_ENTRIES = 1_024
    private const val MAX_CACHE_LINE_CHARS = 1_000
    private const val MAX_BLOCK_CACHE_ENTRIES = 64
    private const val MAX_CACHE_BLOCK_CHARS = 16_000
    private const val MAX_KW_OR_TYPE_LEN = 14

    private data class SyntaxStyles(
        val comment: SpanStyle,
        val string: SpanStyle,
        val number: SpanStyle,
        val keyword: SpanStyle,
        val func: SpanStyle,
        val type: SpanStyle,
        val attr: SpanStyle,
        val diffHunk: SpanStyle,
        val diffMeta: SpanStyle,
        val diffAdd: SpanStyle,
        val diffDel: SpanStyle,
    )

    private data class CLikeConfig(
        val keywords: Set<String>,
        val caseInsensitiveKw: Boolean = false,
        val lineCommentSlash: Boolean = true,
        val lineCommentDash: Boolean = false,
        val hashComment: Boolean = false,
        val blockComments: Boolean = true,
        val singleQuoteString: Boolean = false,
        val backtickString: Boolean = false,
        val tripleQuotes: Boolean = false,
        val decorators: Boolean = false,
        val shellVars: Boolean = false,
        val preprocessor: Boolean = false,
    ) {
        val keywordMatcher: WordBucketMatcher = WordBucketMatcher(keywords, ignoreAsciiCase = caseInsensitiveKw)
    }

    private class WordBucketMatcher(words: Set<String>, private val ignoreAsciiCase: Boolean = false) {
        private val minLen: Int
        private val maxLen: Int
        private val buckets: Array<Array<String>?>

        init {
            var lo = Int.MAX_VALUE
            var hi = 0
            for (w in words) {
                if (w.length < lo) lo = w.length
                if (w.length > hi) hi = w.length
            }
            if (lo > hi) {
                minLen = 0
                maxLen = -1
                buckets = emptyArray()
            } else {
                minLen = lo
                maxLen = hi
                val grouped = Array(hi - lo + 1) { mutableListOf<String>() }
                for (w in words) {
                    grouped[w.length - lo].add(if (ignoreAsciiCase) w.lowercase() else w)
                }
                buckets = Array(grouped.size) { idx ->
                    val list = grouped[idx]
                    if (list.isEmpty()) null else list.toTypedArray()
                }
            }
        }

        fun matches(cs: CharSequence, start: Int, end: Int): Boolean {
            val len = end - start
            if (len < minLen || len > maxLen) return false
            val bucket = buckets[len - minLen] ?: return false
            val c0 = if (ignoreAsciiCase) asciiLowerChar(cs[start]) else cs[start]
            for (bi in bucket.indices) {
                val w = bucket[bi]
                if (w[0] != c0) continue
                var ok = true
                for (k in 1 until len) {
                    val ch = if (ignoreAsciiCase) asciiLowerChar(cs[start + k]) else cs[start + k]
                    if (ch != w[k]) {
                        ok = false
                        break
                    }
                }
                if (ok) return true
            }
            return false
        }
    }

    private data class HighlightCacheKey(val lang: String, val paletteTag: Int, val code: String)
    private data class StreamingPrefixEntry(
        val lang: String,
        val paletteTag: Int,
        val prefix: String,
        val annotated: AnnotatedString,
    )

    private const val MAX_STREAMING_PREFIX_ENTRIES = 8
    private val streamingCacheLock = Any()
    private val streamingCache = ArrayList<StreamingPrefixEntry>(MAX_STREAMING_PREFIX_ENTRIES)

    private val lineCacheLock = Any()
    private val lineCache = object : LinkedHashMap<HighlightCacheKey, AnnotatedString>(256, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<HighlightCacheKey, AnnotatedString>?): Boolean {
            return size > MAX_LINE_CACHE_ENTRIES
        }
    }
    private val blockCacheLock = Any()
    private val blockCache = object : LinkedHashMap<HighlightCacheKey, AnnotatedString>(32, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<HighlightCacheKey, AnnotatedString>?): Boolean {
            return size > MAX_BLOCK_CACHE_ENTRIES
        }
    }

    fun clearCache() {
        synchronized(lineCacheLock) { lineCache.clear() }
        synchronized(blockCacheLock) { blockCache.clear() }
        synchronized(streamingCacheLock) { streamingCache.clear() }
    }

    private class CachedStyleState(
        val paletteRef: PebblePalette,
        val paletteKey: Int,
        val styles: SyntaxStyles,
    )

    @Volatile
    private var cachedStyleState: CachedStyleState? = null

    private fun resolvePaletteKey(p: PebblePalette): Int {
        val state = cachedStyleState
        if (state != null && state.paletteRef === p) return state.paletteKey
        return p.hashCode()
    }

    private fun stylesFor(p: PebblePalette, key: Int = resolvePaletteKey(p)): SyntaxStyles {
        val state = cachedStyleState
        if (state != null && (state.paletteRef === p || (state.paletteKey == key && state.paletteRef == p))) {
            if (state.paletteRef !== p) {
                cachedStyleState = CachedStyleState(p, key, state.styles)
            }
            return state.styles
        }
        val created = SyntaxStyles(
            comment = SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic),
            string = SpanStyle(color = p.synString),
            number = SpanStyle(color = p.synNumber),
            keyword = SpanStyle(color = p.synKeyword, fontWeight = FontWeight.Medium),
            func = SpanStyle(color = p.synFunc),
            type = SpanStyle(color = p.synType),
            attr = SpanStyle(color = p.synAttr),
            diffHunk = SpanStyle(color = p.synFunc, background = p.diffHunkBg),
            diffMeta = SpanStyle(color = p.text2, fontWeight = FontWeight.SemiBold),
            diffAdd = SpanStyle(color = p.sageInk, background = p.diffAddBg),
            diffDel = SpanStyle(color = p.danger, background = p.diffDelBg),
        )
        cachedStyleState = CachedStyleState(p, key, created)
        return created
    }

    internal fun clearLineCache() {
        synchronized(lineCacheLock) { lineCache.clear() }
        synchronized(blockCacheLock) { blockCache.clear() }
    }

    internal fun lineCacheSize(): Int = synchronized(lineCacheLock) { lineCache.size }

    private val PYTHON_KW = setOf(
        "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del",
        "elif", "else", "except", "False", "finally", "for", "from", "global", "if", "import",
        "in", "is", "lambda", "None", "nonlocal", "not", "or", "pass", "raise", "return", "True",
        "try", "while", "with", "yield", "match", "case", "type",
    )
    private val GO_KW = setOf(
        "break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough",
        "for", "func", "go", "goto", "if", "import", "interface", "map", "package", "range",
        "return", "select", "struct", "switch", "type", "var", "true", "false", "nil", "iota",
    )
    private val JS_TS_KW = setOf(
        "abstract", "any", "as", "async", "await", "boolean", "break", "case", "catch", "class",
        "const", "constructor", "continue", "debugger", "declare", "default", "delete", "do",
        "else", "enum", "export", "extends", "false", "finally", "for", "from", "function", "get",
        "if", "implements", "import", "in", "infer", "instanceof", "interface", "is", "keyof",
        "let", "module", "namespace", "never", "new", "null", "number", "object", "of", "override",
        "package", "private", "protected", "public", "readonly", "require", "return", "satisfies",
        "set", "static", "string", "super", "switch", "symbol", "this", "throw", "true", "try",
        "type", "typeof", "undefined", "unknown", "var", "void", "while", "with", "yield",
    )
    private val SWIFT_KW = setOf(
        "actor", "as", "associatedtype", "async", "await", "break", "case", "catch", "class",
        "continue", "default", "defer", "deinit", "do", "else", "enum", "extension", "fallthrough",
        "false", "fileprivate", "for", "func", "get", "guard", "if", "import", "in", "init",
        "inout", "internal", "is", "lazy", "let", "mutating", "nil", "nonmutating", "open",
        "operator", "override", "private", "protocol", "public", "repeat", "rethrows", "return",
        "self", "Self", "set", "some", "static", "struct", "subscript", "super", "switch", "throw",
        "throws", "true", "try", "typealias", "var", "weak", "where", "while", "any",
    )
    private val KOTLIN_KW = setOf(
        "abstract", "actual", "annotation", "as", "break", "by", "catch", "class", "companion",
        "const", "constructor", "continue", "crossinline", "data", "delegate", "do", "else",
        "enum", "expect", "external", "false", "final", "finally", "for", "fun", "get", "if",
        "import", "in", "infix", "init", "inline", "inner", "interface", "internal", "is",
        "lateinit", "noinline", "null", "object", "open", "operator", "out", "override", "package",
        "private", "protected", "public", "reified", "return", "sealed", "set", "super", "suspend",
        "tailrec", "this", "throw", "true", "try", "typealias", "typeof", "val", "var", "vararg",
        "when", "where", "while",
    )
    private val RUST_KW = setOf(
        "as", "async", "await", "break", "const", "continue", "crate", "dyn", "else", "enum",
        "extern", "false", "fn", "for", "if", "impl", "in", "let", "loop", "match", "mod", "move",
        "mut", "pub", "ref", "return", "self", "Self", "static", "struct", "super", "trait",
        "true", "type", "unsafe", "use", "where", "while",
    )
    private val JAVA_KW = setOf(
        "abstract", "assert", "boolean", "break", "byte", "case", "catch", "char", "class",
        "const", "continue", "default", "do", "double", "else", "enum", "extends", "false",
        "final", "finally", "float", "for", "goto", "if", "implements", "import", "instanceof",
        "int", "interface", "long", "native", "new", "null", "package", "private", "protected",
        "public", "record", "return", "sealed", "short", "static", "strictfp", "super", "switch",
        "synchronized", "this", "throw", "throws", "transient", "true", "try", "var", "void",
        "volatile", "while", "yield",
    )
    private val C_CPP_KW = setOf(
        "alignas", "alignof", "auto", "bool", "break", "case", "catch", "char", "class", "const",
        "constexpr", "continue", "decltype", "default", "delete", "do", "double", "else", "enum",
        "explicit", "export", "extern", "false", "float", "for", "friend", "goto", "if", "inline",
        "int", "long", "mutable", "namespace", "new", "noexcept", "nullptr", "NULL", "operator",
        "override", "private", "protected", "public", "register", "return", "short", "signed",
        "sizeof", "static", "struct", "switch", "template", "this", "throw", "true", "try",
        "typedef", "typename", "union", "unsigned", "using", "virtual", "void", "volatile", "while",
    )
    private val SHELL_KW = setOf(
        "case", "do", "done", "elif", "else", "esac", "export", "fi", "for", "function", "if",
        "in", "local", "readonly", "return", "select", "set", "shift", "source", "then", "trap",
        "unset", "until", "while", "true", "false", "echo", "exit", "cd", "sudo", "eval",
    )
    private val SQL_KW = setOf(
        "select", "from", "where", "insert", "into", "values", "update", "set", "delete",
        "create", "table", "drop", "alter", "index", "view", "join", "inner", "left", "right",
        "full", "outer", "on", "as", "and", "or", "not", "null", "is", "in", "like", "ilike",
        "between", "exists", "group", "by", "order", "having", "limit", "offset", "distinct",
        "union", "all", "case", "when", "then", "else", "end", "asc", "desc", "primary", "key",
        "foreign", "references", "constraint", "default", "unique", "begin", "commit", "rollback",
        "with", "true", "false", "returning", "conflict", "do", "nothing",
    )
    private val DOCKER_KW = setOf(
        "from", "run", "cmd", "label", "maintainer", "expose", "env", "add", "copy", "entrypoint",
        "volume", "user", "workdir", "arg", "onbuild", "stopsignal", "healthcheck", "shell", "as",
    )
    private val YAML_KEYWORDS = setOf("true", "false", "null", "~", "yes", "no")
    private val COMMON_TYPES = setOf(
        "String", "Int", "Long", "Double", "Float", "Boolean", "Char", "Byte", "Short", "Any",
        "Unit", "Nothing", "List", "Map", "Set", "Array", "Pair", "Result", "Error", "Exception",
        "Throwable", "Object", "Number", "Promise", "Record", "Partial", "Required", "Readonly",
        "Dict", "Tuple", "Optional", "Union", "Callable", "Iterable", "Sequence", "Coroutine",
        "Flow", "StateFlow", "Modifier", "Color", "Composable", "Vec", "Option", "Box", "Arc",
        "Rc", "HashMap", "HashSet", "BTreeMap", "str", "i8", "i16", "i32", "i64", "i128", "isize",
        "u8", "u16", "u32", "u64", "u128", "usize", "f32", "f64", "bool", "int", "int8", "int16",
        "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64",
        "string", "byte", "rune", "error", "size_t", "uint8_t", "int32_t", "int64_t",
    )
    private val COMMON_TYPES_MATCHER = WordBucketMatcher(COMMON_TYPES)
    private val DOCKER_KW_MATCHER = WordBucketMatcher(DOCKER_KW, ignoreAsciiCase = true)
    private val YAML_KEYWORDS_MATCHER = WordBucketMatcher(YAML_KEYWORDS)

    private val LANG_ALIASES: Map<String, String> = mapOf(
        "py" to "python", "python" to "python", "python3" to "python", "pyi" to "python",
        "go" to "go", "golang" to "go",
        "js" to "javascript", "javascript" to "javascript", "mjs" to "javascript", "cjs" to "javascript",
        "jsx" to "jsx",
        "ts" to "typescript", "typescript" to "typescript", "mts" to "typescript", "cts" to "typescript",
        "tsx" to "tsx",
        "swift" to "swift",
        "kt" to "kotlin", "kts" to "kotlin", "kotlin" to "kotlin",
        "rs" to "rust", "rust" to "rust",
        "java" to "java",
        "c" to "c", "h" to "c",
        "cpp" to "cpp", "cc" to "cpp", "cxx" to "cpp", "hpp" to "cpp", "hxx" to "cpp", "hh" to "cpp", "c++" to "cpp",
        "sh" to "bash", "bash" to "bash", "zsh" to "bash", "shell" to "bash", "fish" to "bash", "console" to "bash",
        "json" to "json", "jsonc" to "json", "json5" to "json", "jsonl" to "json",
        "yaml" to "yaml", "yml" to "yaml",
        "toml" to "toml",
        "sql" to "sql", "sqlite" to "sql", "postgres" to "sql", "postgresql" to "sql", "mysql" to "sql",
        "css" to "css", "scss" to "css", "sass" to "css", "less" to "css",
        "html" to "html", "htm" to "html",
        "xml" to "xml", "plist" to "xml", "xsd" to "xml", "xsl" to "xml",
        "svg" to "svg",
        "dockerfile" to "dockerfile", "docker" to "dockerfile",
        "makefile" to "makefile", "make" to "makefile", "mk" to "makefile",
        "diff" to "diff", "patch" to "diff",
        "md" to "markdown", "markdown" to "markdown",
    )

    private val SPECIAL_FILENAMES: Map<String, String> = mapOf(
        "dockerfile" to "dockerfile",
        "containerfile" to "dockerfile",
        "makefile" to "makefile",
        "gnumakefile" to "makefile",
        ".bashrc" to "bash",
        ".zshrc" to "bash",
        ".profile" to "bash",
        ".bash_profile" to "bash",
    )

    private val MIME_LANG_RULES: List<Pair<String, String>> = listOf(
        "json" to "json",
        "yaml" to "yaml",
        "yml" to "yaml",
        "svg" to "svg",
        "html" to "html",
        "xml" to "xml",
        "css" to "css",
        "javascript" to "javascript",
        "typescript" to "typescript",
        "python" to "python",
        "shellscript" to "bash",
        "x-sh" to "bash",
        "diff" to "diff",
        "patch" to "diff",
    )

    private val CLIKE_CONFIGS: Map<String, CLikeConfig> = mapOf(
        "sql" to CLikeConfig(SQL_KW, caseInsensitiveKw = true, lineCommentSlash = false, lineCommentDash = true, singleQuoteString = true),
        "python" to CLikeConfig(PYTHON_KW, lineCommentSlash = false, hashComment = true, blockComments = false, singleQuoteString = true, tripleQuotes = true, decorators = true),
        "bash" to CLikeConfig(SHELL_KW, lineCommentSlash = false, hashComment = true, blockComments = false, singleQuoteString = true, backtickString = true, shellVars = true),
        "go" to CLikeConfig(GO_KW, singleQuoteString = true, backtickString = true),
        "javascript" to CLikeConfig(JS_TS_KW, singleQuoteString = true, backtickString = true, decorators = true),
        "jsx" to CLikeConfig(JS_TS_KW, singleQuoteString = true, backtickString = true, decorators = true),
        "typescript" to CLikeConfig(JS_TS_KW, singleQuoteString = true, backtickString = true, decorators = true),
        "tsx" to CLikeConfig(JS_TS_KW, singleQuoteString = true, backtickString = true, decorators = true),
        "swift" to CLikeConfig(SWIFT_KW, decorators = true),
        "kotlin" to CLikeConfig(KOTLIN_KW, singleQuoteString = true, tripleQuotes = true, decorators = true),
        "rust" to CLikeConfig(RUST_KW),
        "java" to CLikeConfig(JAVA_KW, singleQuoteString = true, decorators = true),
        "c" to CLikeConfig(C_CPP_KW, singleQuoteString = true, preprocessor = true),
        "cpp" to CLikeConfig(C_CPP_KW, singleQuoteString = true, preprocessor = true),
    )

    fun normalizeLang(rawLang: String, path: String = "", mimeType: String = ""): String {
        val trimmed = rawLang.trim()
        if (trimmed.isNotEmpty()) {
            val end = trimmed.indexOfFirst { it == ' ' || it == '\t' }.let { if (it < 0) trimmed.length else it }
            val key = trimmed.substring(0, end).lowercase()
            LANG_ALIASES[key]?.let { return it }
        }
        if (path.isNotEmpty()) {
            val name = path.substringAfterLast('/').lowercase()
            SPECIAL_FILENAMES[name]?.let { return it }
            if (name.startsWith("dockerfile.")) return "dockerfile"
            val ext = name.substringAfterLast('.', "")
            if (ext.isNotEmpty()) LANG_ALIASES[ext]?.let { return it }
        }
        if (mimeType.isNotEmpty()) {
            val mt = mimeType.lowercase()
            for ((needle, lang) in MIME_LANG_RULES) {
                if (needle in mt) return lang
            }
        }
        return ""
    }

    /**
     * Incrementally highlights a streaming code block by reusing the already-highlighted
     * prefix up to the last safe line boundary outside multiline strings/comments.
     * Falls back to full [highlight] when the text is not a prefix append or when the
     * language cannot be safely split.
     */
    fun highlightStreamingIncremental(code: String, rawLang: String, palette: PebblePalette): AnnotatedString {
        if (code.isEmpty() || code.length > MAX_HIGHLIGHT_CHARS) return AnnotatedString(code)
        val lang = LANG_ALIASES[rawLang] ?: normalizeLang(rawLang)
        if (lang.isEmpty()) return AnnotatedString(code)
        val palTag = resolvePaletteKey(palette)
        val styles = stylesFor(palette, palTag)
        val matched = synchronized(streamingCacheLock) {
            var best: StreamingPrefixEntry? = null
            for (i in streamingCache.indices) {
                val e = streamingCache[i]
                if (e.lang == lang && e.paletteTag == palTag &&
                    code.length >= e.prefix.length &&
                    code.startsWith(e.prefix) &&
                    (best == null || e.prefix.length > best.prefix.length)
                ) {
                    best = e
                }
            }
            best
        }
        val baseOffset = matched?.prefix?.length ?: 0
        if (matched != null && baseOffset == code.length) {
            return matched.annotated
        }
        val safeSplit = findSafeCodeSplitOffset(code, lang, baseOffset)
        val prefixAnnotated: AnnotatedString
        val prefixLen: Int
        if (safeSplit > baseOffset) {
            val delta = code.substring(baseOffset, safeSplit)
            val deltaAnnotated = highlightNormalized(delta, lang, styles)
            prefixAnnotated = if (matched != null && baseOffset > 0) {
                buildAnnotatedString {
                    append(matched.annotated)
                    append(deltaAnnotated)
                }
            } else {
                deltaAnnotated
            }
            prefixLen = safeSplit
            val newPrefix = code.substring(0, safeSplit)
            synchronized(streamingCacheLock) {
                streamingCache.removeAll { it.lang == lang && it.paletteTag == palTag && newPrefix.startsWith(it.prefix) }
                if (streamingCache.size >= MAX_STREAMING_PREFIX_ENTRIES) {
                    streamingCache.removeAt(streamingCache.lastIndex)
                }
                streamingCache.add(0, StreamingPrefixEntry(lang, palTag, newPrefix, prefixAnnotated))
            }
        } else {
            prefixAnnotated = matched?.annotated ?: AnnotatedString("")
            prefixLen = baseOffset
        }
        if (prefixLen >= code.length) return prefixAnnotated
        val tail = code.substring(prefixLen)
        val tailAnnotated = highlightNormalized(tail, lang, styles)
        return if (prefixLen == 0) {
            tailAnnotated
        } else {
            buildAnnotatedString {
                append(prefixAnnotated)
                append(tailAnnotated)
            }
        }
    }

    internal fun findSafeCodeSplitOffset(code: String, lang: String, startOffset: Int): Int {
        val n = code.length
        if (startOffset >= n) return startOffset
        val isLineIndependent = lang == "yaml" || lang == "toml" || lang == "diff" ||
            lang == "dockerfile" || lang == "makefile"
        if (isLineIndependent) {
            val lastNl = code.lastIndexOf('\n')
            return if (lastNl >= startOffset) lastNl + 1 else startOffset
        }
        val cfg = CLIKE_CONFIGS[lang]
        val isBash = lang == "bash"
        val allowBlockComment = cfg?.blockComments ?: true
        val allowSlashComment = cfg?.lineCommentSlash ?: true
        val allowDashComment = cfg?.lineCommentDash ?: false
        val allowHashComment = cfg?.hashComment ?: false
        val allowTripleQuotes = cfg?.tripleQuotes ?: false
        val allowBacktick = cfg?.backtickString ?: (cfg == null)
        val allowSingleQuote = cfg?.singleQuoteString ?: false

        var safeSplit = startOffset
        var i = startOffset
        var inBlockComment = false
        var inTripleDouble = false
        var inTripleSingle = false
        var inBacktick = false
        var inSingleQuote = false
        var inDoubleQuote = false
        while (i < n) {
            val c = code[i]
            if (inBlockComment) {
                if (c == '*' && i + 1 < n && code[i + 1] == '/') {
                    inBlockComment = false
                    i += 2
                    continue
                }
                i += 1
                continue
            }
            if (inTripleDouble) {
                if (c == '\\' && i + 1 < n) { i += 2; continue }
                if (c == '"' && i + 2 < n && code[i + 1] == '"' && code[i + 2] == '"') {
                    inTripleDouble = false
                    i += 3
                    continue
                }
                i += 1
                continue
            }
            if (inTripleSingle) {
                if (c == '\\' && i + 1 < n) { i += 2; continue }
                if (c == '\'' && i + 2 < n && code[i + 1] == '\'' && code[i + 2] == '\'') {
                    inTripleSingle = false
                    i += 3
                    continue
                }
                i += 1
                continue
            }
            if (inBacktick) {
                if (c == '\\' && i + 1 < n) { i += 2; continue }
                if (c == '`') inBacktick = false
                i += 1
                continue
            }
            if (inSingleQuote) {
                // In Bash, backslash does not escape inside single quotes.
                if (!isBash && c == '\\' && i + 1 < n) { i += 2; continue }
                if (c == '\'') {
                    inSingleQuote = false
                } else if (!isBash && c == '\n') {
                    inSingleQuote = false
                    safeSplit = i + 1
                }
                i += 1
                continue
            }
            if (inDoubleQuote) {
                if (c == '\\' && i + 1 < n) { i += 2; continue }
                if (c == '"') {
                    inDoubleQuote = false
                } else if (!isBash && c == '\n') {
                    inDoubleQuote = false
                    safeSplit = i + 1
                }
                i += 1
                continue
            }
            if (allowBlockComment && c == '/' && i + 1 < n && code[i + 1] == '*') {
                inBlockComment = true
                i += 2
                continue
            }
            if (allowSlashComment && c == '/' && i + 1 < n && code[i + 1] == '/') {
                val nl = code.indexOf('\n', i + 2)
                if (nl < 0) break
                safeSplit = nl + 1
                i = nl + 1
                continue
            }
            if (allowDashComment && c == '-' && i + 1 < n && code[i + 1] == '-') {
                val nl = code.indexOf('\n', i + 2)
                if (nl < 0) break
                safeSplit = nl + 1
                i = nl + 1
                continue
            }
            if (allowHashComment && c == '#') {
                val nl = code.indexOf('\n', i + 1)
                if (nl < 0) break
                safeSplit = nl + 1
                i = nl + 1
                continue
            }
            if (allowTripleQuotes && c == '"' && i + 2 < n && code[i + 1] == '"' && code[i + 2] == '"') {
                inTripleDouble = true
                i += 3
                continue
            }
            if (allowTripleQuotes && c == '\'' && i + 2 < n && code[i + 1] == '\'' && code[i + 2] == '\'') {
                inTripleSingle = true
                i += 3
                continue
            }
            if (allowBacktick && c == '`') {
                inBacktick = true
                i += 1
                continue
            }
            if (allowSingleQuote && c == '\'') {
                inSingleQuote = true
                i += 1
                continue
            }
            if (c == '"') {
                inDoubleQuote = true
                i += 1
                continue
            }
            if (c == '\n') {
                safeSplit = i + 1
            }
            i += 1
        }
        return safeSplit
    }

    fun highlight(code: String, rawLang: String, palette: PebblePalette): AnnotatedString {
        if (code.isEmpty() || code.length > MAX_HIGHLIGHT_CHARS) return AnnotatedString(code)
        val lang = LANG_ALIASES[rawLang] ?: normalizeLang(rawLang)
        if (lang.isEmpty()) return AnnotatedString(code)
        val palTag = resolvePaletteKey(palette)
        val cacheKey = if (code.length <= MAX_CACHE_BLOCK_CHARS) {
            HighlightCacheKey(lang, palTag, code)
        } else null
        if (cacheKey != null) {
            synchronized(blockCacheLock) {
                blockCache[cacheKey]?.let { return it }
            }
        }
        val result = highlightNormalized(code, lang, stylesFor(palette, palTag))
        if (cacheKey != null) {
            synchronized(blockCacheLock) {
                blockCache[cacheKey] = result
            }
        }
        return result
    }

    fun highlightLine(line: String, rawLang: String, palette: PebblePalette): AnnotatedString {
        if (line.isEmpty()) return AnnotatedString(line)
        val lang = LANG_ALIASES[rawLang] ?: normalizeLang(rawLang)
        if (lang.isEmpty()) return AnnotatedString(line)
        val cacheable = line.length <= MAX_CACHE_LINE_CHARS
        val palTag = resolvePaletteKey(palette)
        val cacheKey = if (cacheable) {
            HighlightCacheKey(lang, palTag, line)
        } else null
        if (cacheKey != null) {
            synchronized(lineCacheLock) {
                lineCache[cacheKey]?.let { return it }
            }
        }
        val result = highlightNormalized(line, lang, stylesFor(palette, palTag))
        if (cacheKey != null) {
            synchronized(lineCacheLock) {
                lineCache[cacheKey] = result
            }
        }
        return result
    }

    private fun highlightNormalized(code: String, lang: String, s: SyntaxStyles): AnnotatedString =
        when (lang) {
            "json" -> highlightJson(code, s)
            "yaml" -> highlightYaml(code, s)
            "toml" -> highlightToml(code, s)
            "html", "xml", "svg" -> highlightMarkup(code, s)
            "css" -> highlightCss(code, s)
            "diff" -> highlightDiff(code, s)
            "dockerfile" -> highlightDockerfile(code, s)
            "makefile" -> highlightMakefile(code, s)
            else -> CLIKE_CONFIGS[lang]?.let { highlightCLike(code, s, it) } ?: AnnotatedString(code)
        }

    fun findMatchRanges(text: String, query: String, maxMatches: Int = 10_000): List<IntRange> {
        val qLen = query.length
        val tLen = text.length
        if (qLen == 0 || tLen < qLen || maxMatches <= 0) return emptyList()
        var isAscii = true
        for (i in 0 until qLen) {
            if (query[i].code >= 128) {
                isAscii = false
                break
            }
        }
        if (!isAscii) {
            val out = ArrayList<IntRange>(4)
            var idx = 0
            val limit = tLen - qLen
            while (idx <= limit && out.size < maxMatches) {
                val found = text.indexOf(query, startIndex = idx, ignoreCase = true)
                if (found < 0) break
                out.add(found until (found + qLen))
                idx = found + qLen
            }
            return out
        }
        val lower = CharArray(qLen) { idx -> asciiLowerChar(query[idx]) }
        val firstLower = lower[0]
        val firstUpper = if (firstLower in 'a'..'z') (firstLower.code - 32).toChar() else firstLower
        val limit = tLen - qLen
        var out: ArrayList<IntRange>? = null
        var pos = 0
        while (pos <= limit) {
            val tc = text[pos]
            if (tc == firstLower || tc == firstUpper) {
                var k = 1
                while (k < qLen) {
                    if (asciiLowerChar(text[pos + k]) != lower[k]) break
                    k += 1
                }
                if (k == qLen) {
                    val list = out ?: ArrayList<IntRange>(4).also { out = it }
                    list.add(pos until (pos + qLen))
                    if (list.size >= maxMatches) break
                    pos += qLen
                    continue
                }
            }
            pos += 1
        }
        return out ?: emptyList()
    }

    fun applySearchHighlights(
        base: AnnotatedString,
        query: String,
        currentMatchIndex: Int,
        matchBg: Color,
        activeMatchBg: Color,
        activeMatchText: Color,
    ): Pair<AnnotatedString, List<IntRange>> {
        if (query.isEmpty() || base.text.isEmpty()) return base to emptyList()
        val ranges = findMatchRanges(base.text, query)
        if (ranges.isEmpty()) return base to emptyList()
        val activeIdx = currentMatchIndex.coerceIn(0, ranges.lastIndex)
        val matchStyle = SpanStyle(background = matchBg)
        val activeStyle = SpanStyle(background = activeMatchBg, color = activeMatchText, fontWeight = FontWeight.SemiBold)
        val out = buildAnnotatedString {
            append(base)
            for (i in ranges.indices) {
                val r = ranges[i]
                addStyle(if (i == activeIdx) activeStyle else matchStyle, r.first, r.last + 1)
            }
        }
        return out to ranges
    }

    // --- Index-based CharSequence helpers (zero intermediate substring allocation) ---

    private fun skipSpaces(cs: CharSequence, start: Int, end: Int): Int {
        var i = start
        while (i < end && cs[i].isWhitespace()) i += 1
        return i
    }

    private fun indexOfChar(cs: CharSequence, start: Int, end: Int, target: Char): Int {
        if (cs is String) {
            val idx = cs.indexOf(target, start)
            return if (idx in start until end) idx else -1
        }
        for (i in start until end) if (cs[i] == target) return i
        return -1
    }

    private fun startsWithAt(cs: CharSequence, start: Int, end: Int, prefix: String): Boolean {
        if (start + prefix.length > end) return false
        for (i in prefix.indices) if (cs[start + i] != prefix[i]) return false
        return true
    }

    private fun equalsSlice(cs: CharSequence, start: Int, end: Int, literal: String): Boolean {
        if (end - start != literal.length) return false
        for (i in literal.indices) if (cs[start + i] != literal[i]) return false
        return true
    }

    private fun hasLowerCase(cs: CharSequence, start: Int, end: Int): Boolean {
        for (i in start until end) if (cs[i].isLowerCase()) return true
        return false
    }

    private fun hasUpperCase(cs: CharSequence, start: Int, end: Int): Boolean {
        for (i in start until end) if (cs[i].isUpperCase()) return true
        return false
    }

    private fun asciiLowerChar(c: Char): Char = if (c in 'A'..'Z') (c.code + 32).toChar() else c

    private fun isIdentChar(c: Char): Boolean = c.isLetterOrDigit() || c == '_'

    private fun isNumberSlice(cs: CharSequence, start: Int, end: Int): Boolean {
        if (start >= end) return false
        var i = start
        if (cs[i] == '-' || cs[i] == '+') i += 1
        if (i >= end) return false
        var sawDigit = false
        var sawDot = false
        while (i < end) {
            val c = cs[i]
            when {
                c.isDigit() -> sawDigit = true
                c == '.' && !sawDot -> sawDot = true
                else -> return false
            }
            i += 1
        }
        return sawDigit
    }

    // --- Tokenizers ---

    private fun highlightCLike(code: String, s: SyntaxStyles, cfg: CLikeConfig): AnnotatedString =
        buildAnnotatedString {
            append(code)
            val n = code.length
            var i = 0
            while (i < n) {
                val c = code[i]
                if (cfg.lineCommentSlash && c == '/' && i + 1 < n && code[i + 1] == '/') {
                    val end = code.indexOf('\n', i + 2).let { if (it < 0) n else it }
                    addStyle(s.comment, i, end)
                    i = end
                    continue
                }
                if (cfg.lineCommentDash && c == '-' && i + 1 < n && code[i + 1] == '-') {
                    val end = code.indexOf('\n', i + 2).let { if (it < 0) n else it }
                    addStyle(s.comment, i, end)
                    i = end
                    continue
                }
                if (cfg.hashComment && c == '#') {
                    val end = code.indexOf('\n', i + 1).let { if (it < 0) n else it }
                    addStyle(s.comment, i, end)
                    i = end
                    continue
                }
                if (cfg.preprocessor && c == '#' && (i == 0 || code[i - 1] == '\n')) {
                    val end = code.indexOf('\n', i + 1).let { if (it < 0) n else it }
                    addStyle(s.attr, i, end)
                    i = end
                    continue
                }
                if (cfg.blockComments && c == '/' && i + 1 < n && code[i + 1] == '*') {
                    val end = code.indexOf("*/", i + 2).let { if (it < 0) n else it + 2 }
                    addStyle(s.comment, i, end)
                    i = end
                    continue
                }
                if (cfg.tripleQuotes && (c == '"' || c == '\'') && i + 2 < n && code[i + 1] == c && code[i + 2] == c) {
                    val delim = if (c == '"') "\"\"\"" else "'''"
                    val end = code.indexOf(delim, i + 3).let { if (it < 0) n else it + 3 }
                    addStyle(s.string, i, end)
                    i = end
                    continue
                }
                if (c == '"' || (cfg.singleQuoteString && c == '\'') || (cfg.backtickString && c == '`')) {
                    val start = i
                    i += 1
                    while (i < n) {
                        val ch = code[i]
                        if (ch == '\\' && c != '`' && i + 1 < n) {
                            i += 2
                            continue
                        }
                        if (ch == c) {
                            i += 1
                            break
                        }
                        if (c != '`' && ch == '\n') break
                        i += 1
                    }
                    addStyle(s.string, start, i)
                    continue
                }
                if (cfg.shellVars && c == '$' && i + 1 < n) {
                    val start = i
                    i += 1
                    if (code[i] == '{') {
                        val end = code.indexOf('}', i + 1).let { if (it < 0) n else it + 1 }
                        addStyle(s.attr, start, end)
                        i = end
                    } else {
                        while (i < n && isIdentChar(code[i])) i += 1
                        addStyle(s.attr, start, i)
                    }
                    continue
                }
                if (cfg.decorators && c == '@' && i + 1 < n && (code[i + 1].isLetter() || code[i + 1] == '_')) {
                    val start = i
                    i += 1
                    while (i < n && (isIdentChar(code[i]) || code[i] == '.')) i += 1
                    addStyle(s.attr, start, i)
                    continue
                }
                if (c.isDigit() && (i == 0 || !isIdentChar(code[i - 1]))) {
                    val start = i
                    while (i < n && (isIdentChar(code[i]) || code[i] == '.')) i += 1
                    addStyle(s.number, start, i)
                    continue
                }
                if (c.isLetter() || c == '_') {
                    val start = i
                    while (i < n && isIdentChar(code[i])) i += 1
                    val len = i - start
                    if (len in 2..MAX_KW_OR_TYPE_LEN) {
                        if (cfg.keywordMatcher.matches(code, start, i)) {
                            addStyle(s.keyword, start, i)
                            continue
                        } else if (COMMON_TYPES_MATCHER.matches(code, start, i)) {
                            addStyle(s.type, start, i)
                            continue
                        }
                    }
                    var j = i
                    while (j < n && (code[j] == ' ' || code[j] == '\t')) j += 1
                    if (j < n && code[j] == '(') {
                        addStyle(s.func, start, i)
                    } else if (c.isUpperCase() && len > 1 && hasLowerCase(code, start, i)) {
                        addStyle(s.type, start, i)
                    }
                    continue
                }
                i += 1
            }
        }

    private fun highlightJson(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var i = 0
        while (i < n) {
            val c = code[i]
            when {
                c == '"' -> {
                    val start = i
                    i += 1
                    while (i < n) {
                        if (code[i] == '\\' && i + 1 < n) {
                            i += 2
                            continue
                        }
                        if (code[i] == '"') {
                            i += 1
                            break
                        }
                        i += 1
                    }
                    val j = skipSpaces(code, i, n)
                    val isKey = j < n && code[j] == ':'
                    addStyle(if (isKey) s.attr else s.string, start, i)
                }
                c == '-' || c.isDigit() -> {
                    val start = i
                    i += 1
                    while (i < n && (code[i].isDigit() || code[i] == '.' || code[i] == 'e' || code[i] == 'E' || code[i] == '+' || code[i] == '-')) i += 1
                    addStyle(s.number, start, i)
                }
                c.isLetter() -> {
                    val start = i
                    while (i < n && code[i].isLetter()) i += 1
                    if (equalsSlice(code, start, i, "true") || equalsSlice(code, start, i, "false") || equalsSlice(code, start, i, "null")) {
                        addStyle(s.keyword, start, i)
                    }
                }
                else -> i += 1
            }
        }
    }

    private fun highlightYaml(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var lineStart = 0
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val trimStart = skipSpaces(code, lineStart, lineEnd)
            if (trimStart < lineEnd) {
                val first = code[trimStart]
                if (first == '#') {
                    addStyle(s.comment, lineStart, lineEnd)
                } else {
                    val colonIdx = indexOfChar(code, trimStart, lineEnd, ':')
                    if (colonIdx > trimStart && first != '"') {
                        val keyStart = if (startsWithAt(code, trimStart, lineEnd, "- ")) trimStart + 2 else trimStart
                        if (keyStart < colonIdx) addStyle(s.attr, keyStart, colonIdx)
                        highlightConfigValue(code, colonIdx + 1, lineEnd, s, this)
                    } else if (equalsSlice(code, trimStart, lineEnd, "---") || equalsSlice(code, trimStart, lineEnd, "...")) {
                        addStyle(s.keyword, lineStart, lineEnd)
                    }
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun indexOfSpaceHash(cs: CharSequence, start: Int, end: Int): Int {
        val limit = end - 1
        var i = start
        while (i < limit) {
            if (cs[i] == ' ' && cs[i + 1] == '#') return i
            i += 1
        }
        return -1
    }

    private fun highlightConfigValue(
        code: String,
        start: Int,
        end: Int,
        s: SyntaxStyles,
        builder: AnnotatedString.Builder,
    ) {
        val valStart = skipSpaces(code, start, end)
        if (valStart >= end) return
        if (code[valStart] == '#') {
            builder.addStyle(s.comment, valStart, end)
            return
        }
        val hashIdx = indexOfSpaceHash(code, valStart, end)
        val rawEnd = if (hashIdx >= 0) {
            builder.addStyle(s.comment, hashIdx + 1, end)
            hashIdx
        } else end
        var valEnd = rawEnd
        while (valEnd > valStart && code[valEnd - 1].isWhitespace()) valEnd -= 1
        if (valStart >= valEnd) return
        val first = code[valStart]
        when {
            first == '"' || first == '\'' -> builder.addStyle(s.string, valStart, valEnd)
            YAML_KEYWORDS_MATCHER.matches(code, valStart, valEnd) -> builder.addStyle(s.keyword, valStart, valEnd)
            isNumberSlice(code, valStart, valEnd) -> builder.addStyle(s.number, valStart, valEnd)
        }
    }

    private fun highlightToml(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var lineStart = 0
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val trimStart = skipSpaces(code, lineStart, lineEnd)
            var trimEnd = lineEnd
            while (trimEnd > trimStart && code[trimEnd - 1].isWhitespace()) trimEnd -= 1
            if (trimStart < trimEnd) {
                when {
                    code[trimStart] == '#' -> addStyle(s.comment, lineStart, lineEnd)
                    code[trimStart] == '[' && code[trimEnd - 1] == ']' -> addStyle(s.type, lineStart, lineEnd)
                    else -> {
                        val eqIdx = indexOfChar(code, lineStart, lineEnd, '=')
                        if (eqIdx > lineStart) {
                            addStyle(s.attr, lineStart, eqIdx)
                            highlightConfigValue(code, eqIdx + 1, lineEnd, s, this)
                        }
                    }
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightMarkup(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var i = 0
        while (i < n) {
            if (code[i] == '<') {
                if (startsWithAt(code, i, n, "<!--")) {
                    val end = code.indexOf("-->", i + 4).let { if (it < 0) n else it + 3 }
                    addStyle(s.comment, i, end)
                    i = end
                    continue
                }
                val tagEnd = code.indexOf('>', i + 1).let { if (it < 0) n else it + 1 }
                var j = i + 1
                if (j < tagEnd && (code[j] == '/' || code[j] == '?' || code[j] == '!')) j += 1
                val nameStart = j
                while (j < tagEnd && isMarkupNameChar(code[j])) j += 1
                if (nameStart < j) addStyle(s.keyword, nameStart, j)
                while (j < tagEnd) {
                    val ch = code[j]
                    if (ch == '"' || ch == '\'') {
                        val qs = j
                        j += 1
                        while (j < tagEnd && code[j] != ch) j += 1
                        if (j < tagEnd) j += 1
                        addStyle(s.string, qs, j)
                    } else if (ch.isLetter() || ch == '_' || ch == ':') {
                        val attrStart = j
                        while (j < tagEnd && isMarkupNameChar(code[j])) j += 1
                        addStyle(s.attr, attrStart, j)
                    } else {
                        j += 1
                    }
                }
                i = tagEnd
                continue
            }
            i += 1
        }
    }

    private fun isMarkupNameChar(c: Char): Boolean = c.isLetterOrDigit() || c == '-' || c == '_' || c == ':'

    private fun highlightCss(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var i = 0
        var inBlock = false
        while (i < n) {
            val c = code[i]
            if (c == '/' && i + 1 < n && code[i + 1] == '*') {
                val end = code.indexOf("*/", i + 2).let { if (it < 0) n else it + 2 }
                addStyle(s.comment, i, end)
                i = end
                continue
            }
            if (c == '"' || c == '\'') {
                val qs = i
                i += 1
                while (i < n && code[i] != c) {
                    i += if (code[i] == '\\' && i + 1 < n) 2 else 1
                }
                if (i < n) i += 1
                addStyle(s.string, qs, i)
                continue
            }
            if (c == '{') { inBlock = true; i += 1; continue }
            if (c == '}') { inBlock = false; i += 1; continue }
            if (inBlock && c.isLetter()) {
                val propStart = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '-')) i += 1
                val j = skipSpaces(code, i, n)
                if (j < n && code[j] == ':') addStyle(s.attr, propStart, i)
                continue
            }
            if (!inBlock && (c.isLetter() || c == '.' || c == '#' || c == '@')) {
                val selStart = i
                while (i < n && !isCssSelectorStop(code[i])) i += 1
                addStyle(if (c == '@') s.keyword else s.func, selStart, i)
                continue
            }
            if (c.isDigit()) {
                val numStart = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '.' || code[i] == '%')) i += 1
                addStyle(s.number, numStart, i)
                continue
            }
            i += 1
        }
    }

    private fun isCssSelectorStop(c: Char): Boolean = c == '{' || c == ',' || c == ';' || c == ' ' || c == '\t' || c == '\n'

    private fun highlightDiff(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var lineStart = 0
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            if (lineStart < lineEnd) {
                val first = code[lineStart]
                val style = when {
                    startsWithAt(code, lineStart, lineEnd, "@@") -> s.diffHunk
                    startsWithAt(code, lineStart, lineEnd, "+++") ||
                        startsWithAt(code, lineStart, lineEnd, "---") ||
                        startsWithAt(code, lineStart, lineEnd, "diff ") ||
                        startsWithAt(code, lineStart, lineEnd, "index ") -> s.diffMeta
                    first == '+' -> s.diffAdd
                    first == '-' -> s.diffDel
                    else -> null
                }
                if (style != null) addStyle(style, lineStart, lineEnd)
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightDockerfile(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var lineStart = 0
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val trimStart = skipSpaces(code, lineStart, lineEnd)
            if (trimStart < lineEnd) {
                if (code[trimStart] == '#') {
                    addStyle(s.comment, lineStart, lineEnd)
                } else {
                    var wordEnd = trimStart
                    while (wordEnd < lineEnd && !code[wordEnd].isWhitespace()) wordEnd += 1
                    if (DOCKER_KW_MATCHER.matches(code, trimStart, wordEnd)) {
                        addStyle(s.keyword, trimStart, wordEnd)
                    }
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightMakefile(code: String, s: SyntaxStyles): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var lineStart = 0
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val trimStart = skipSpaces(code, lineStart, lineEnd)
            if (trimStart < lineEnd) {
                if (code[trimStart] == '#') {
                    addStyle(s.comment, lineStart, lineEnd)
                } else if (code[lineStart] != '\t') {
                    val colon = indexOfChar(code, lineStart, lineEnd, ':')
                    if (colon > lineStart && (colon + 1 >= lineEnd || code[colon + 1] != '=')) {
                        addStyle(s.func, lineStart, colon)
                    }
                }
            }
            lineStart = lineEnd + 1
        }
    }
}
