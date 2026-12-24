package ai.pebble.android.ui.desktop

import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight

object SyntaxHighlighter {
    private val MAX_HIGHLIGHT_CHARS = 180_000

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

    fun normalizeLang(rawLang: String, path: String = "", mimeType: String = ""): String {
        val cleaned = rawLang.trim().lowercase().substringBefore(' ').substringBefore('\t')
        val fromRaw = when (cleaned) {
            "py", "python", "python3", "pyi" -> "python"
            "go", "golang" -> "go"
            "js", "javascript", "mjs", "cjs" -> "javascript"
            "jsx" -> "jsx"
            "ts", "typescript", "mts", "cts" -> "typescript"
            "tsx" -> "tsx"
            "swift" -> "swift"
            "kt", "kts", "kotlin" -> "kotlin"
            "rs", "rust" -> "rust"
            "java" -> "java"
            "c", "h" -> "c"
            "cpp", "cc", "cxx", "hpp", "hxx", "hh", "c++" -> "cpp"
            "sh", "bash", "zsh", "shell", "fish", "console" -> "bash"
            "json", "jsonc", "json5", "jsonl" -> "json"
            "yaml", "yml" -> "yaml"
            "toml" -> "toml"
            "sql", "sqlite", "postgres", "postgresql", "mysql" -> "sql"
            "css", "scss", "sass", "less" -> "css"
            "html", "htm" -> "html"
            "xml", "plist", "xsd", "xsl" -> "xml"
            "svg" -> "svg"
            "dockerfile", "docker" -> "dockerfile"
            "makefile", "make", "mk" -> "makefile"
            "diff", "patch" -> "diff"
            "md", "markdown" -> "markdown"
            else -> ""
        }
        if (fromRaw.isNotEmpty()) return fromRaw

        val name = path.substringAfterLast('/').lowercase()
        when (name) {
            "dockerfile", "containerfile" -> return "dockerfile"
            "makefile", "gnumakefile" -> return "makefile"
            ".bashrc", ".zshrc", ".profile", ".bash_profile" -> return "bash"
        }
        if (name.startsWith("dockerfile.")) return "dockerfile"

        val ext = name.substringAfterLast('.', "")
        val fromExt = when (ext) {
            "py", "pyi" -> "python"
            "go" -> "go"
            "js", "mjs", "cjs" -> "javascript"
            "jsx" -> "jsx"
            "ts", "mts", "cts" -> "typescript"
            "tsx" -> "tsx"
            "swift" -> "swift"
            "kt", "kts" -> "kotlin"
            "rs" -> "rust"
            "java" -> "java"
            "c", "h" -> "c"
            "cpp", "cc", "cxx", "hpp", "hxx", "hh" -> "cpp"
            "sh", "bash", "zsh", "fish" -> "bash"
            "json", "jsonc", "jsonl" -> "json"
            "yaml", "yml" -> "yaml"
            "toml" -> "toml"
            "sql" -> "sql"
            "css", "scss", "sass", "less" -> "css"
            "html", "htm" -> "html"
            "xml", "plist" -> "xml"
            "svg" -> "svg"
            "mk" -> "makefile"
            "diff", "patch" -> "diff"
            "md", "markdown" -> "markdown"
            else -> ""
        }
        if (fromExt.isNotEmpty()) return fromExt

        val mt = mimeType.lowercase()
        return when {
            "json" in mt -> "json"
            "yaml" in mt || "yml" in mt -> "yaml"
            "svg" in mt -> "svg"
            "html" in mt -> "html"
            "xml" in mt -> "xml"
            "css" in mt -> "css"
            "javascript" in mt -> "javascript"
            "typescript" in mt -> "typescript"
            "python" in mt -> "python"
            "shellscript" in mt || "x-sh" in mt -> "bash"
            "diff" in mt || "patch" in mt -> "diff"
            else -> ""
        }
    }

    fun highlight(code: String, rawLang: String, palette: PebblePalette): AnnotatedString {
        if (code.isEmpty() || code.length > MAX_HIGHLIGHT_CHARS) {
            return AnnotatedString(code)
        }
        val lang = normalizeLang(rawLang)
        if (lang.isEmpty()) return AnnotatedString(code)

        return when (lang) {
            "json" -> highlightJson(code, palette)
            "yaml" -> highlightYaml(code, palette)
            "toml" -> highlightToml(code, palette)
            "html", "xml", "svg" -> highlightMarkup(code, palette)
            "css" -> highlightCss(code, palette)
            "diff" -> highlightDiff(code, palette)
            "dockerfile" -> highlightDockerfile(code, palette)
            "makefile" -> highlightMakefile(code, palette)
            "sql" -> highlightCLike(
                code = code,
                p = palette,
                keywords = SQL_KW,
                caseInsensitiveKw = true,
                lineComments = listOf("--"),
                hashComment = false,
                blockComments = true,
                singleQuoteString = true,
                backtickString = false,
            )
            "python" -> highlightCLike(
                code = code,
                p = palette,
                keywords = PYTHON_KW,
                caseInsensitiveKw = false,
                lineComments = emptyList(),
                hashComment = true,
                blockComments = false,
                singleQuoteString = true,
                backtickString = false,
                tripleQuotes = true,
                decorators = true,
            )
            "bash" -> highlightCLike(
                code = code,
                p = palette,
                keywords = SHELL_KW,
                caseInsensitiveKw = false,
                lineComments = emptyList(),
                hashComment = true,
                blockComments = false,
                singleQuoteString = true,
                backtickString = true,
                shellVars = true,
            )
            "go" -> highlightCLike(code, palette, GO_KW, backtickString = true, singleQuoteString = true)
            "javascript", "jsx", "typescript", "tsx" -> highlightCLike(
                code = code,
                p = palette,
                keywords = JS_TS_KW,
                singleQuoteString = true,
                backtickString = true,
                decorators = true,
            )
            "swift" -> highlightCLike(code, palette, SWIFT_KW, decorators = true)
            "kotlin" -> highlightCLike(code, palette, KOTLIN_KW, singleQuoteString = true, tripleQuotes = true, decorators = true)
            "rust" -> highlightCLike(code, palette, RUST_KW, singleQuoteString = false)
            "java" -> highlightCLike(code, palette, JAVA_KW, singleQuoteString = true, decorators = true)
            "c", "cpp" -> highlightCLike(code, palette, C_CPP_KW, singleQuoteString = true, preprocessor = true)
            else -> AnnotatedString(code)
        }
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
        val text = base.text
        val ranges = mutableListOf<IntRange>()
        var idx = 0
        val qLen = query.length
        while (idx <= text.length - qLen) {
            val found = text.indexOf(query, startIndex = idx, ignoreCase = true)
            if (found < 0) break
            ranges.add(found until (found + qLen))
            idx = found + qLen.coerceAtLeast(1)
        }
        if (ranges.isEmpty()) return base to emptyList()
        val activeIdx = currentMatchIndex.coerceIn(0, ranges.lastIndex)
        val out = buildAnnotatedString {
            append(base)
            ranges.forEachIndexed { i, r ->
                if (i == activeIdx) {
                    addStyle(SpanStyle(background = activeMatchBg, color = activeMatchText, fontWeight = FontWeight.SemiBold), r.first, r.last + 1)
                } else {
                    addStyle(SpanStyle(background = matchBg), r.first, r.last + 1)
                }
            }
        }
        return out to ranges
    }

    private fun highlightCLike(
        code: String,
        p: PebblePalette,
        keywords: Set<String>,
        caseInsensitiveKw: Boolean = false,
        lineComments: List<String> = listOf("//"),
        hashComment: Boolean = false,
        blockComments: Boolean = true,
        singleQuoteString: Boolean = false,
        backtickString: Boolean = false,
        tripleQuotes: Boolean = false,
        decorators: Boolean = false,
        shellVars: Boolean = false,
        preprocessor: Boolean = false,
    ): AnnotatedString = buildAnnotatedString {
        append(code)
        val commentStyle = SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic)
        val stringStyle = SpanStyle(color = p.synString)
        val numberStyle = SpanStyle(color = p.synNumber)
        val keywordStyle = SpanStyle(color = p.synKeyword, fontWeight = FontWeight.Medium)
        val funcStyle = SpanStyle(color = p.synFunc)
        val typeStyle = SpanStyle(color = p.synType)
        val attrStyle = SpanStyle(color = p.synAttr)

        val n = code.length
        var i = 0
        while (i < n) {
            val c = code[i]
            var matchedLineComment = false
            for (prefix in lineComments) {
                if (code.startsWith(prefix, i)) {
                    val end = code.indexOf('\n', i).let { if (it < 0) n else it }
                    addStyle(commentStyle, i, end)
                    i = end
                    matchedLineComment = true
                    break
                }
            }
            if (matchedLineComment) continue

            if (hashComment && c == '#') {
                val end = code.indexOf('\n', i).let { if (it < 0) n else it }
                addStyle(commentStyle, i, end)
                i = end
                continue
            }

            if (preprocessor && c == '#' && (i == 0 || code[i - 1] == '\n')) {
                val end = code.indexOf('\n', i).let { if (it < 0) n else it }
                addStyle(attrStyle, i, end)
                i = end
                continue
            }

            if (blockComments && c == '/' && i + 1 < n && code[i + 1] == '*') {
                val end = code.indexOf("*/", i + 2).let { if (it < 0) n else it + 2 }
                addStyle(commentStyle, i, end)
                i = end
                continue
            }

            if (tripleQuotes && ((c == '"' && code.startsWith("\"\"\"", i)) || (c == '\'' && code.startsWith("'''", i)))) {
                val delim = code.substring(i, i + 3)
                val end = code.indexOf(delim, i + 3).let { if (it < 0) n else it + 3 }
                addStyle(stringStyle, i, end)
                i = end
                continue
            }

            if (c == '"' || (singleQuoteString && c == '\'') || (backtickString && c == '`')) {
                val start = i
                val quote = c
                i += 1
                while (i < n) {
                    val ch = code[i]
                    if (ch == '\\' && quote != '`' && i + 1 < n) {
                        i += 2
                        continue
                    }
                    if (ch == quote) {
                        i += 1
                        break
                    }
                    if (quote != '`' && ch == '\n') break
                    i += 1
                }
                addStyle(stringStyle, start, i)
                continue
            }

            if (shellVars && c == '$' && i + 1 < n) {
                val start = i
                i += 1
                if (code[i] == '{') {
                    val end = code.indexOf('}', i + 1).let { if (it < 0) n else it + 1 }
                    addStyle(attrStyle, start, end)
                    i = end
                } else {
                    while (i < n && (code[i].isLetterOrDigit() || code[i] == '_')) i += 1
                    addStyle(attrStyle, start, i)
                }
                continue
            }

            if (decorators && c == '@' && i + 1 < n && (code[i + 1].isLetter() || code[i + 1] == '_')) {
                val start = i
                i += 1
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '_' || code[i] == '.')) i += 1
                addStyle(attrStyle, start, i)
                continue
            }

            if (c.isDigit() && (i == 0 || !code[i - 1].isLetterOrDigit() && code[i - 1] != '_')) {
                val start = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '.' || code[i] == '_')) i += 1
                addStyle(numberStyle, start, i)
                continue
            }

            if (c.isLetter() || c == '_') {
                val start = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '_')) i += 1
                val word = code.substring(start, i)
                val isKw = if (caseInsensitiveKw) word.lowercase() in keywords else word in keywords
                if (isKw) {
                    addStyle(keywordStyle, start, i)
                } else if (word in COMMON_TYPES) {
                    addStyle(typeStyle, start, i)
                } else {
                    var j = i
                    while (j < n && (code[j] == ' ' || code[j] == '\t')) j += 1
                    if (j < n && code[j] == '(') {
                        addStyle(funcStyle, start, i)
                    } else if (c.isUpperCase() && word.length > 1 && word.any { it.isLowerCase() }) {
                        addStyle(typeStyle, start, i)
                    }
                }
                continue
            }
            i += 1
        }
    }

    private fun highlightJson(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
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
                    var j = i
                    while (j < n && code[j].isWhitespace()) j += 1
                    val isKey = j < n && code[j] == ':'
                    addStyle(SpanStyle(color = if (isKey) p.synAttr else p.synString), start, i)
                }
                c == '-' || c.isDigit() -> {
                    val start = i
                    i += 1
                    while (i < n && (code[i].isDigit() || code[i] in ".eE+-")) i += 1
                    addStyle(SpanStyle(color = p.synNumber), start, i)
                }
                c.isLetter() -> {
                    val start = i
                    while (i < n && code[i].isLetter()) i += 1
                    val word = code.substring(start, i)
                    if (word == "true" || word == "false" || word == "null") {
                        addStyle(SpanStyle(color = p.synKeyword, fontWeight = FontWeight.Medium), start, i)
                    }
                }
                else -> i += 1
            }
        }
    }

    private fun highlightYaml(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        var lineStart = 0
        val n = code.length
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val line = code.substring(lineStart, lineEnd)
            val trimmed = line.trimStart()
            if (trimmed.startsWith("#")) {
                addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), lineStart, lineEnd)
            } else {
                val colonIdx = line.indexOf(':')
                if (colonIdx > 0 && !line.trimStart().startsWith("\"")) {
                    val keyStart = lineStart + (line.length - trimmed.length)
                    val keyStartAdjusted = if (trimmed.startsWith("- ")) keyStart + 2 else keyStart
                    val keyEnd = lineStart + colonIdx
                    if (keyStartAdjusted < keyEnd) {
                        addStyle(SpanStyle(color = p.synAttr), keyStartAdjusted, keyEnd)
                    }
                    highlightYamlValue(code, keyEnd + 1, lineEnd, p, this)
                } else if (trimmed == "---" || trimmed == "...") {
                    addStyle(SpanStyle(color = p.synKeyword), lineStart, lineEnd)
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightYamlValue(code: String, start: Int, end: Int, p: PebblePalette, builder: AnnotatedString.Builder) {
        var i = start
        while (i < end && code[i].isWhitespace()) i += 1
        if (i >= end) return
        val c = code[i]
        if (c == '#') {
            builder.addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), i, end)
            return
        }
        val hashIdx = code.indexOf(" #", i)
        val valEnd = if (hashIdx in i until end) {
            builder.addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), hashIdx + 1, end)
            hashIdx
        } else end
        val raw = code.substring(i, valEnd).trim()
        when {
            raw.startsWith("\"") || raw.startsWith("'") -> builder.addStyle(SpanStyle(color = p.synString), i, valEnd)
            raw in setOf("true", "false", "null", "~", "yes", "no") -> builder.addStyle(SpanStyle(color = p.synKeyword), i, valEnd)
            raw.toDoubleOrNull() != null -> builder.addStyle(SpanStyle(color = p.synNumber), i, valEnd)
        }
    }

    private fun highlightToml(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        var lineStart = 0
        val n = code.length
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val line = code.substring(lineStart, lineEnd)
            val trimmed = line.trimStart()
            when {
                trimmed.startsWith("#") -> addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), lineStart, lineEnd)
                trimmed.startsWith("[") && trimmed.trimEnd().endsWith("]") -> addStyle(SpanStyle(color = p.synType, fontWeight = FontWeight.Medium), lineStart, lineEnd)
                else -> {
                    val eqIdx = line.indexOf('=')
                    if (eqIdx > 0) {
                        addStyle(SpanStyle(color = p.synAttr), lineStart, lineStart + eqIdx)
                        highlightYamlValue(code, lineStart + eqIdx + 1, lineEnd, p, this)
                    }
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightMarkup(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var i = 0
        while (i < n) {
            if (code.startsWith("<!--", i)) {
                val end = code.indexOf("-->", i + 4).let { if (it < 0) n else it + 3 }
                addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), i, end)
                i = end
                continue
            }
            if (code[i] == '<') {
                val tagEnd = code.indexOf('>', i + 1).let { if (it < 0) n else it + 1 }
                var j = i + 1
                if (j < tagEnd && (code[j] == '/' || code[j] == '?' || code[j] == '!')) j += 1
                val nameStart = j
                while (j < tagEnd && (code[j].isLetterOrDigit() || code[j] in "-_:")) j += 1
                if (nameStart < j) {
                    addStyle(SpanStyle(color = p.synKeyword), nameStart, j)
                }
                while (j < tagEnd) {
                    val ch = code[j]
                    if (ch == '"' || ch == '\'') {
                        val s = j
                        j += 1
                        while (j < tagEnd && code[j] != ch) j += 1
                        if (j < tagEnd) j += 1
                        addStyle(SpanStyle(color = p.synString), s, j)
                    } else if (ch.isLetter() || ch == '_' || ch == ':') {
                        val s = j
                        while (j < tagEnd && (code[j].isLetterOrDigit() || code[j] in "-_:")) j += 1
                        addStyle(SpanStyle(color = p.synAttr), s, j)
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

    private fun highlightCss(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        val n = code.length
        var i = 0
        var inBlock = false
        while (i < n) {
            val c = code[i]
            if (c == '/' && i + 1 < n && code[i + 1] == '*') {
                val end = code.indexOf("*/", i + 2).let { if (it < 0) n else it + 2 }
                addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), i, end)
                i = end
                continue
            }
            if (c == '"' || c == '\'') {
                val s = i
                val q = c
                i += 1
                while (i < n && code[i] != q) {
                    if (code[i] == '\\' && i + 1 < n) i += 2 else i += 1
                }
                if (i < n) i += 1
                addStyle(SpanStyle(color = p.synString), s, i)
                continue
            }
            if (c == '{') {
                inBlock = true
                i += 1
                continue
            }
            if (c == '}') {
                inBlock = false
                i += 1
                continue
            }
            if (inBlock && c.isLetter()) {
                val s = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] == '-')) i += 1
                var j = i
                while (j < n && code[j].isWhitespace()) j += 1
                if (j < n && code[j] == ':') {
                    addStyle(SpanStyle(color = p.synAttr), s, i)
                }
                continue
            }
            if (!inBlock && (c.isLetter() || c == '.' || c == '#' || c == '@')) {
                val s = i
                while (i < n && code[i] !in "{,; \t\n") i += 1
                addStyle(SpanStyle(color = if (c == '@') p.synKeyword else p.synFunc), s, i)
                continue
            }
            if (c.isDigit()) {
                val s = i
                while (i < n && (code[i].isLetterOrDigit() || code[i] in ".%")) i += 1
                addStyle(SpanStyle(color = p.synNumber), s, i)
                continue
            }
            i += 1
        }
    }

    private fun highlightDiff(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        var lineStart = 0
        val n = code.length
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val line = code.substring(lineStart, lineEnd)
            when {
                line.startsWith("@@") -> addStyle(SpanStyle(color = p.synFunc, background = p.diffHunkBg), lineStart, lineEnd)
                line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ") ->
                    addStyle(SpanStyle(color = p.text2, fontWeight = FontWeight.SemiBold), lineStart, lineEnd)
                line.startsWith("+") -> addStyle(SpanStyle(color = p.sageInk, background = p.diffAddBg), lineStart, lineEnd)
                line.startsWith("-") -> addStyle(SpanStyle(color = p.danger, background = p.diffDelBg), lineStart, lineEnd)
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightDockerfile(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        var lineStart = 0
        val n = code.length
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val line = code.substring(lineStart, lineEnd)
            val trimmed = line.trimStart()
            if (trimmed.startsWith("#")) {
                addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), lineStart, lineEnd)
            } else {
                val lead = line.length - trimmed.length
                val sp = trimmed.indexOfFirst { it.isWhitespace() }.let { if (it < 0) trimmed.length else it }
                val word = trimmed.substring(0, sp)
                if (word.lowercase() in DOCKER_KW) {
                    addStyle(SpanStyle(color = p.synKeyword, fontWeight = FontWeight.Medium), lineStart + lead, lineStart + lead + sp)
                }
            }
            lineStart = lineEnd + 1
        }
    }

    private fun highlightMakefile(code: String, p: PebblePalette): AnnotatedString = buildAnnotatedString {
        append(code)
        var lineStart = 0
        val n = code.length
        while (lineStart < n) {
            val lineEnd = code.indexOf('\n', lineStart).let { if (it < 0) n else it }
            val line = code.substring(lineStart, lineEnd)
            val trimmed = line.trimStart()
            when {
                trimmed.startsWith("#") -> addStyle(SpanStyle(color = p.synComment, fontStyle = FontStyle.Italic), lineStart, lineEnd)
                !line.startsWith("\t") && ':' in line && !line.contains(":=") -> {
                    val colon = line.indexOf(':')
                    addStyle(SpanStyle(color = p.synFunc, fontWeight = FontWeight.Medium), lineStart, lineStart + colon)
                }
            }
            lineStart = lineEnd + 1
        }
    }
}
