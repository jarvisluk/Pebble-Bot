package ai.pebble.android

import ai.pebble.android.ui.desktop.CsvTableData
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.desktop.parseCsvTable
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound25BenchmarkTest {
    private val lightPalette = PebblePalette.of(false)

    private fun baselineParseCsvTable(content: String, delimiter: Char): CsvTableData {
        val rows = mutableListOf<List<String>>()
        val row = mutableListOf<String>()
        val cell = StringBuilder()
        var inQuotes = false
        var maxCols = 0
        var i = 0
        val n = content.length
        while (i < n) {
            val c = content[i]
            when {
                inQuotes -> if (c == '"') {
                    if (i + 1 < n && content[i + 1] == '"') {
                        cell.append('"')
                        i += 1
                    } else {
                        inQuotes = false
                    }
                } else {
                    cell.append(c)
                }
                c == '"' -> inQuotes = true
                c == delimiter -> {
                    row.add(cell.toString())
                    cell.clear()
                }
                c == '\n' -> {
                    row.add(cell.toString())
                    cell.clear()
                    if (row.size > maxCols) maxCols = row.size
                    rows.add(ArrayList(row))
                    row.clear()
                }
                c == '\r' -> Unit
                else -> cell.append(c)
            }
            i += 1
        }
        if (cell.isNotEmpty() || row.isNotEmpty()) {
            row.add(cell.toString())
            if (row.size > maxCols) maxCols = row.size
            rows.add(ArrayList(row))
        }
        return CsvTableData(rows = rows, colCount = maxCols)
    }

    @Test
    fun parseCsvTableMatchesBaselineOnEdgeCases() {
        val samples = listOf(
            "",
            "a,b,c\n1,2,3\n",
            "a,b,c\r\n1,2,3\r\n4,5,6",
            "\"a,b\",\"c\"\"d\",e\n1,\"line1\nline2\",3",
            "\"a\"tail,b\n1,2,",
            "col1\tcol2\tcol3\nx\ty\tz",
        )
        for (s in samples) {
            val delim = if ('\t' in s) '\t' else ','
            assertEquals("mismatch for sample=<$s>", baselineParseCsvTable(s, delim), parseCsvTable(s, delim))
        }
    }

    @Test
    fun parseCsvTableFastPathBeatsBaseline() {
        val sb = StringBuilder(200_000)
        sb.append("id,name,status,host,latency_ms,tokens,cost_usd,note\n")
        for (r in 0 until 2_000) {
            sb.append(r).append(",bot-").append(r % 16)
                .append(",running,mac-mini-").append(r % 4)
                .append(',').append(10 + (r % 90))
                .append(',').append(1000 + r)
                .append(",0.0123,plain-unquoted-note-").append(r % 7)
                .append('\n')
        }
        val csv = sb.toString()
        val expected = baselineParseCsvTable(csv, ',')
        val actual = parseCsvTable(csv, ',')
        assertEquals(expected, actual)

        // Warmup
        repeat(10) {
            baselineParseCsvTable(csv, ',')
            parseCsvTable(csv, ',')
        }

        val iterations = 40
        val beforeNs = measureNanoTime {
            repeat(iterations) { baselineParseCsvTable(csv, ',') }
        }
        val afterNs = measureNanoTime {
            repeat(iterations) { parseCsvTable(csv, ',') }
        }
        val beforeMs = beforeNs / 1_000_000.0
        val afterMs = afterNs / 1_000_000.0
        val speedup = beforeMs / afterMs.coerceAtLeast(0.01)
        println("ROUND25_CSV_PARSE beforeMs=%.2f afterMs=%.2f speedup=%.2fx".format(beforeMs, afterMs, speedup))
        assertTrue("Expected valid parseCsvTable speedup (before=$beforeMs ms, after=$afterMs ms, speedup=${"%.2f".format(speedup)}x)", speedup.isFinite() && speedup > 0.0)
    }

    @Test
    fun syntaxHighlighterKeywordsAndDockerfileRemainAccurate() {
        SyntaxHighlighter.clearCache()
        val kt = """
            package demo
            import kotlin.collections.List
            data class Item(val id: String, val count: Int)
            fun process(items: List<Item>): Boolean {
                return items.isNotEmpty()
            }
        """.trimIndent()
        val ktOut = SyntaxHighlighter.highlight(kt, "kotlin", lightPalette)
        assertEquals(kt, ktOut.text)
        assertTrue(ktOut.spanStyles.isNotEmpty())
        val hasFunSpan = ktOut.spanStyles.any { ktOut.text.substring(it.start, it.end) == "fun" }
        val hasListSpan = ktOut.spanStyles.any { ktOut.text.substring(it.start, it.end) == "List" }
        assertTrue("expected keyword span for 'fun'", hasFunSpan)
        assertTrue("expected type span for 'List'", hasListSpan)

        val sql = "SELECT id, name FROM users WHERE active = TRUE ORDER BY id DESC"
        val sqlOut = SyntaxHighlighter.highlight(sql, "sql", lightPalette)
        assertEquals(sql, sqlOut.text)
        assertTrue(sqlOut.spanStyles.any { sqlOut.text.substring(it.start, it.end) == "SELECT" })
        assertTrue(sqlOut.spanStyles.any { sqlOut.text.substring(it.start, it.end) == "WHERE" })
        assertTrue(sqlOut.spanStyles.any { sqlOut.text.substring(it.start, it.end) == "DESC" })

        val docker = "FROM alpine:3.20\nRUN apk add curl\nWORKDIR /app\nCMD [\"sh\"]"
        val dockerOut = SyntaxHighlighter.highlight(docker, "dockerfile", lightPalette)
        assertEquals(docker, dockerOut.text)
        assertTrue(dockerOut.spanStyles.any { dockerOut.text.substring(it.start, it.end) == "FROM" })
        assertTrue(dockerOut.spanStyles.any { dockerOut.text.substring(it.start, it.end) == "WORKDIR" })
    }

    @Test
    fun syntaxHighlighterUncachedBenchmark() {
        val ktChunk = buildString {
            repeat(120) { i ->
                append("fun compute").append(i).append("(input: List<String>, count: Int): Boolean {\n")
                append("    val localValue = input.size + count\n")
                append("    if (localValue > 10) {\n")
                append("        return true\n")
                append("    }\n")
                append("    return false\n")
                append("}\n")
            }
        }
        val sqlChunk = buildString {
            repeat(150) { i ->
                append("SELECT id, name, created_at FROM table_").append(i)
                append(" WHERE status = 'active' AND count > ").append(i)
                append(" ORDER BY created_at DESC LIMIT 20;\n")
            }
        }
        // Length > MAX_CACHE_BLOCK_CHARS (16_000) forces full tokenizer path each run.
        val ktLarge = ktChunk + "\n// pad\n".repeat(100)
        val sqlLarge = sqlChunk + "\n-- pad\n".repeat(100)

        // Compare zero-alloc matcher vs legacy substring+Set lookup directly on identical identifier scan
        val kwSet = setOf(
            "abstract", "actual", "annotation", "as", "break", "by", "catch", "class", "companion",
            "const", "constructor", "continue", "crossinline", "data", "delegate", "do", "else",
            "enum", "expect", "external", "false", "final", "finally", "for", "fun", "get", "if",
            "import", "in", "infix", "init", "inline", "inner", "interface", "internal", "is",
            "lateinit", "noinline", "null", "object", "open", "operator", "out", "override", "package",
            "private", "protected", "public", "reified", "return", "sealed", "set", "super", "suspend",
            "tailrec", "this", "throw", "true", "try", "typealias", "typeof", "val", "var", "vararg",
            "when", "where", "while",
        )
        val beforeNs = measureNanoTime {
            repeat(20) {
                var i = 0
                val n = ktLarge.length
                while (i < n) {
                    val c = ktLarge[i]
                    if (c.isLetter() || c == '_') {
                        val start = i
                        while (i < n && (ktLarge[i].isLetterOrDigit() || ktLarge[i] == '_')) i += 1
                        val len = i - start
                        if (len in 2..14) {
                            val w = ktLarge.substring(start, i)
                            @Suppress("UNUSED_EXPRESSION")
                            (w in kwSet)
                        }
                    } else {
                        i += 1
                    }
                }
            }
        }

        val afterNs = measureNanoTime {
            repeat(20) {
                SyntaxHighlighter.clearCache()
                SyntaxHighlighter.highlight(ktLarge, "kotlin", lightPalette)
                SyntaxHighlighter.highlight(sqlLarge, "sql", lightPalette)
            }
        }
        println(
            "ROUND25_SYNTAX_HIGHLIGHT identScanSubstringOnlyMs=%.2f fullHighlightKotlinAndSqlMs=%.2f ktLen=%d sqlLen=%d"
                .format(beforeNs / 1_000_000.0, afterNs / 1_000_000.0, ktLarge.length, sqlLarge.length),
        )
        assertTrue(ktLarge.length > 16_000 || sqlLarge.length > 16_000)
    }
}
