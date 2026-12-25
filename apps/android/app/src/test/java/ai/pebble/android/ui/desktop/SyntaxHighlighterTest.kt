package ai.pebble.android.ui.desktop

import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class SyntaxHighlighterTest {

    private val lightPalette = PebblePalette.of(false)
    private val darkPalette = PebblePalette.of(true)

    @Before
    fun setUp() {
        SyntaxHighlighter.clearLineCache()
    }

    @Test
    fun normalizeLangInfersFromRawPathAndMime() {
        assertEquals("python", SyntaxHighlighter.normalizeLang("py3".replace("3", "")))
        assertEquals("python", SyntaxHighlighter.normalizeLang("python3"))
        assertEquals("kotlin", SyntaxHighlighter.normalizeLang("kt"))
        assertEquals("typescript", SyntaxHighlighter.normalizeLang("ts"))
        assertEquals("bash", SyntaxHighlighter.normalizeLang("shell"))
        assertEquals("dockerfile", SyntaxHighlighter.normalizeLang("", path = "/repo/Dockerfile"))
        assertEquals("dockerfile", SyntaxHighlighter.normalizeLang("", path = "/repo/Dockerfile.prod"))
        assertEquals("makefile", SyntaxHighlighter.normalizeLang("", path = "/repo/Makefile"))
        assertEquals("bash", SyntaxHighlighter.normalizeLang("", path = "/home/user/.zshrc"))
        assertEquals("yaml", SyntaxHighlighter.normalizeLang("", path = "config/app.yml"))
        assertEquals("svg", SyntaxHighlighter.normalizeLang("", path = "icon.svg"))
        assertEquals("json", SyntaxHighlighter.normalizeLang("", mimeType = "application/json"))
        assertEquals("diff", SyntaxHighlighter.normalizeLang("", mimeType = "text/x-patch"))
        assertEquals("", SyntaxHighlighter.normalizeLang("unknownlang", path = "notes.bin", mimeType = "application/octet-stream"))
    }

    @Test
    fun highlightKotlinCoversKeywordsCommentsStringsTypesAndCalls() {
        val code = """
            @Composable
            fun greet(name: String): Int { // hi
                val msg = "hello"
                return helperCall(42)
            }
        """.trimIndent()
        val annotated = SyntaxHighlighter.highlight(code, "kotlin", darkPalette)
        val spans = annotated.spanStyles

        assertTrue(spans.any { it.item.color == darkPalette.synAttr && code.substring(it.start, it.end) == "@Composable" })
        assertTrue(spans.any { it.item.color == darkPalette.synKeyword && code.substring(it.start, it.end) == "fun" })
        assertTrue(spans.any { it.item.color == darkPalette.synType && code.substring(it.start, it.end) == "String" })
        assertTrue(spans.any { it.item.color == darkPalette.synComment && it.item.fontStyle == FontStyle.Italic && code.substring(it.start, it.end) == "// hi" })
        assertTrue(spans.any { it.item.color == darkPalette.synString && code.substring(it.start, it.end) == "\"hello\"" })
        assertTrue(spans.any { it.item.color == darkPalette.synFunc && code.substring(it.start, it.end) == "helperCall" })
        assertTrue(spans.any { it.item.color == darkPalette.synNumber && code.substring(it.start, it.end) == "42" })
    }

    @Test
    fun highlightPythonJsonYamlTomlSqlAndBash() {
        val py = "def foo(): # comment\n    return \"bar\""
        val pySpans = SyntaxHighlighter.highlight(py, "python", lightPalette).spanStyles
        assertTrue(pySpans.any { it.item.color == lightPalette.synKeyword && py.substring(it.start, it.end) == "def" })
        assertTrue(pySpans.any { it.item.color == lightPalette.synComment })

        val json = """{"enabled": true, "count": 12.5, "name": "pebble"}"""
        val jsonSpans = SyntaxHighlighter.highlight(json, "json", darkPalette).spanStyles
        assertTrue(jsonSpans.any { it.item.color == darkPalette.synAttr && json.substring(it.start, it.end) == "\"enabled\"" })
        assertTrue(jsonSpans.any { it.item.color == darkPalette.synKeyword && json.substring(it.start, it.end) == "true" })
        assertTrue(jsonSpans.any { it.item.color == darkPalette.synNumber && json.substring(it.start, it.end) == "12.5" })
        assertTrue(jsonSpans.any { it.item.color == darkPalette.synString && json.substring(it.start, it.end) == "\"pebble\"" })

        val yaml = "server:\n  enabled: true # flag\n  port: 8080\n  name: \"app\""
        val yamlSpans = SyntaxHighlighter.highlight(yaml, "yaml", lightPalette).spanStyles
        assertTrue(yamlSpans.any { it.item.color == lightPalette.synAttr && yaml.substring(it.start, it.end).trim() == "port" })
        assertTrue(yamlSpans.any { it.item.color == lightPalette.synKeyword && yaml.substring(it.start, it.end) == "true" })
        assertTrue(yamlSpans.any { it.item.color == lightPalette.synNumber && yaml.substring(it.start, it.end) == "8080" })
        assertTrue(yamlSpans.any { it.item.color == lightPalette.synComment })

        val toml = "[section]\nretries = 3\nenabled = false"
        val tomlSpans = SyntaxHighlighter.highlight(toml, "toml", lightPalette).spanStyles
        assertTrue(tomlSpans.any { it.item.color == lightPalette.synType && toml.substring(it.start, it.end) == "[section]" })
        assertTrue(tomlSpans.any { it.item.color == lightPalette.synNumber && toml.substring(it.start, it.end) == "3" })

        val sql = "SELECT id FROM users -- note"
        val sqlSpans = SyntaxHighlighter.highlight(sql, "sql", darkPalette).spanStyles
        assertTrue(sqlSpans.any { it.item.color == darkPalette.synKeyword && sql.substring(it.start, it.end) == "SELECT" })
        assertTrue(sqlSpans.any { it.item.color == darkPalette.synComment })

        val sh = "export PATH=\"\$HOME/bin\""
        val shSpans = SyntaxHighlighter.highlight(sh, "bash", darkPalette).spanStyles
        assertTrue(shSpans.any { it.item.color == darkPalette.synKeyword && sh.substring(it.start, it.end) == "export" })
    }

    @Test
    fun highlightHtmlAndDiff() {
        val html = "<!-- note --><div class=\"card\">hi</div>"
        val htmlSpans = SyntaxHighlighter.highlight(html, "html", darkPalette).spanStyles
        assertTrue(htmlSpans.any { it.item.color == darkPalette.synComment && html.substring(it.start, it.end) == "<!-- note -->" })
        assertTrue(htmlSpans.any { it.item.color == darkPalette.synKeyword && html.substring(it.start, it.end) == "div" })
        assertTrue(htmlSpans.any { it.item.color == darkPalette.synAttr && html.substring(it.start, it.end) == "class" })
        assertTrue(htmlSpans.any { it.item.color == darkPalette.synString && html.substring(it.start, it.end) == "\"card\"" })

        val diff = "@@ -1,2 +1,2 @@\n--- a/f.kt\n+++ b/f.kt\n-old\n+new"
        val diffSpans = SyntaxHighlighter.highlight(diff, "diff", lightPalette).spanStyles
        assertTrue(diffSpans.any { it.item.background == lightPalette.diffHunkBg })
        assertTrue(diffSpans.any { it.item.fontWeight == FontWeight.SemiBold && diff.substring(it.start, it.end) == "--- a/f.kt" })
        assertTrue(diffSpans.any { it.item.background == lightPalette.diffDelBg && diff.substring(it.start, it.end) == "-old" })
        assertTrue(diffSpans.any { it.item.background == lightPalette.diffAddBg && diff.substring(it.start, it.end) == "+new" })
    }

    @Test
    fun highlightLineUsesBoundedLruCache() {
        val line = "val x: Int = 42 // cached"
        val first = SyntaxHighlighter.highlightLine(line, "kotlin", darkPalette)
        val second = SyntaxHighlighter.highlightLine(line, "kotlin", darkPalette)
        assertSame(first, second)

        val light = SyntaxHighlighter.highlightLine(line, "kotlin", lightPalette)
        assertTrue(first !== light)

        for (i in 0 until 1_200) {
            SyntaxHighlighter.highlightLine("val item$i = $i", "kotlin", darkPalette)
        }
        assertTrue("Cache should stay bounded", SyntaxHighlighter.lineCacheSize() <= 1_024)
    }

    @Test
    fun searchHighlightsLocateAllMatches() {
        val base = SyntaxHighlighter.highlight("val alpha = 1; val ALPHA = 2", "kotlin", darkPalette)
        val (highlighted, ranges) = SyntaxHighlighter.applySearchHighlights(
            base = base,
            query = "alpha",
            currentMatchIndex = 1,
            matchBg = darkPalette.quotaWarn.copy(alpha = 0.28f),
            activeMatchBg = darkPalette.quotaWarn,
            activeMatchText = darkPalette.page,
        )
        assertEquals(2, ranges.size)
        assertTrue(highlighted.spanStyles.any { it.item.background == darkPalette.quotaWarn && it.start == ranges[1].first })
    }

    @Test
    fun throughputSanityCheckOnMultiThousandLines() {
        val sampleLines = List(5_000) { idx ->
            "fun computeItem$idx(input: String, count: Int = ${idx % 99}): Boolean { return input.isNotEmpty() && count > 0 } // row $idx"
        }
        val coldStart = System.nanoTime()
        for (line in sampleLines) {
            SyntaxHighlighter.highlightLine(line, "kotlin", darkPalette)
        }
        val coldMs = (System.nanoTime() - coldStart) / 1_000_000.0

        // Re-render last 200 visible lines (should all be warm LRU cache hits).
        val visible = sampleLines.takeLast(200)
        val warmStart = System.nanoTime()
        for (line in visible) {
            SyntaxHighlighter.highlightLine(line, "kotlin", darkPalette)
        }
        val warmMs = (System.nanoTime() - warmStart) / 1_000_000.0

        assertTrue("Cold 5k-line highlight took too long: ${coldMs}ms", coldMs < 5_000.0)
        assertTrue("Warm 200-line cache pass took too long: ${warmMs}ms", warmMs < 200.0)
    }

    @Test
    fun concurrentPaletteSwitchingProducesConsistentStyles() {
        val sample = "val flag = true // comment"
        val threads = 4
        val iterations = 1_000
        val errors = java.util.concurrent.atomic.AtomicInteger(0)
        val latch = java.util.concurrent.CountDownLatch(threads)
        val pool = List(threads) { tid ->
            Thread {
                try {
                    val pal = if (tid % 2 == 0) darkPalette else lightPalette
                    for (i in 0 until iterations) {
                        val line = if (i % 2 == 0) sample else "$sample $i"
                        val out = SyntaxHighlighter.highlightLine(line, "kotlin", pal)
                        val kwSpan = out.spanStyles.firstOrNull { line.substring(it.start, it.end) == "val" }
                        if (kwSpan == null || kwSpan.item.color != pal.synKeyword) {
                            errors.incrementAndGet()
                            break
                        }
                    }
                } finally {
                    latch.countDown()
                }
            }
        }
        pool.forEach { it.start() }
        assertTrue("Concurrent style test timed out", latch.await(30, java.util.concurrent.TimeUnit.SECONDS))
        assertEquals("Observed mismatched syntax style colors across threads", 0, errors.get())
    }
}
