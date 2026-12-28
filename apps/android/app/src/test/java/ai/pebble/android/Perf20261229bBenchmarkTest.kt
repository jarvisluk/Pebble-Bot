package ai.pebble.android

import ai.pebble.android.data.DeferredWakeup
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.filterPendingWakeups
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.desktop.tryParseHotControlMessage
import ai.pebble.android.ui.theme.PebblePalette
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261229bBenchmarkTest {

    @Test
    fun bashMultilineStringsAreNotSplitMidQuote() {
        val singleOpen = "echo 'line 1\nline 2\n"
        assertEquals(0, SyntaxHighlighter.findSafeCodeSplitOffset(singleOpen, "bash", 0))

        val singleClosed = "echo 'line 1\nline 2'\necho done\n"
        assertEquals(singleClosed.length, SyntaxHighlighter.findSafeCodeSplitOffset(singleClosed, "bash", 0))

        // Backslash is literal inside Bash single quotes, so '\'' ends the string right after the backslash.
        val singleBackslash = "echo 'foo\\'\necho after\n"
        assertEquals(singleBackslash.length, SyntaxHighlighter.findSafeCodeSplitOffset(singleBackslash, "bash", 0))

        val doubleOpen = "msg=\"hello\nworld\n"
        assertEquals(0, SyntaxHighlighter.findSafeCodeSplitOffset(doubleOpen, "bash", 0))

        val doubleEscaped = "msg=\"hello\\\"\nworld\"\necho ok\n"
        assertEquals(doubleEscaped.length, SyntaxHighlighter.findSafeCodeSplitOffset(doubleEscaped, "bash", 0))

        // Hash comment with an apostrophe must not start a single-quoted string.
        val hashWithQuote = "# don't open quote\necho ok\n"
        assertEquals(hashWithQuote.length, SyntaxHighlighter.findSafeCodeSplitOffset(hashWithQuote, "bash", 0))
    }

    @Test
    fun jsAndPythonSingleQuotedStringsHandledExplicitly() {
        val js = "const s = '/* not a block comment';\nconst y = 2;\n"
        assertEquals(js.length, SyntaxHighlighter.findSafeCodeSplitOffset(js, "javascript", 0))

        val jsSlash = "const u = 'https://example.com';\nconst z = 3;\n"
        assertEquals(jsSlash.length, SyntaxHighlighter.findSafeCodeSplitOffset(jsSlash, "javascript", 0))

        val jsEscaped = "const e = 'it\\'s /* fine';\nreturn e;\n"
        assertEquals(jsEscaped.length, SyntaxHighlighter.findSafeCodeSplitOffset(jsEscaped, "javascript", 0))

        val py = "s = '# not a comment'\nx = 1\n"
        assertEquals(py.length, SyntaxHighlighter.findSafeCodeSplitOffset(py, "python", 0))

        val pyEscaped = "s = 'it\\'s \"\"\" safe'\ny = 2\n"
        assertEquals(pyEscaped.length, SyntaxHighlighter.findSafeCodeSplitOffset(pyEscaped, "python", 0))
    }

    @Test
    fun streamingHighlightMatchesFullForBashAndJsAndPython() {
        val pal = PebblePalette.of(dark = false)

        val cases = listOf(
            "bash" to listOf(
                "#!/usr/bin/env bash\n",
                "# don't split\n",
                "msg='line 1\n",
                "line 2\n",
                "line 3'\n",
                "echo \"\$msg\"\n",
            ),
            "javascript" to listOf(
                "const a = '/* not a comment';\n",
                "const b = 'it\\'s ok';\n",
                "function add(x, y) {\n",
                "    return x + y;\n",
                "}\n",
            ),
            "python" to listOf(
                "def greet(name):\n",
                "    msg = 'hello # not comment'\n",
                "    return f'{msg} {name}'\n",
            ),
        )

        for ((lang, lines) in cases) {
            SyntaxHighlighter.clearCache()
            val sb = StringBuilder()
            for (line in lines) {
                sb.append(line)
                val snap = sb.toString()
                val inc = SyntaxHighlighter.highlightStreamingIncremental(snap, lang, pal)
                val full = SyntaxHighlighter.highlight(snap, lang, pal)
                assertEquals("Text mismatch ($lang len=${snap.length})", full.text, inc.text)
                assertEquals("Span count mismatch ($lang len=${snap.length})", full.spanStyles.size, inc.spanStyles.size)
            }
        }
    }

    @Test
    fun tryParseHotControlMessageHandlesFocusEditable() {
        val msg = """{"type":"focus_editable","id":42,"editable":true}"""
        val hot = tryParseHotControlMessage(msg)
        assertNotNull("Expected hot path to handle focus_editable", hot)
        assertEquals(DesktopControlMessage.FocusEditable(id = 42L, editable = true), hot)

        val upper = """{"type":"FOCUS_EDITABLE","id":7,"editable":false}"""
        assertEquals(DesktopControlMessage.FocusEditable(id = 7L, editable = false), parseControlTextMessage(upper))
    }

    @Test
    fun filterPendingWakeupsReusesListWhenAllPending() {
        val allPending = listOf(
            DeferredWakeup(id = "w1", status = "pending"),
            DeferredWakeup(id = "w2", status = ""),
        )
        assertSame(allPending, filterPendingWakeups(allPending))

        val mixed = listOf(
            DeferredWakeup(id = "w1", status = "pending"),
            DeferredWakeup(id = "w2", status = "fired"),
        )
        val filtered = filterPendingWakeups(mixed)
        assertEquals(1, filtered.size)
        assertEquals("w1", filtered[0].id)
    }

    @Test
    fun benchmarkFocusEditableHotPathVsJsonElementFallback() {
        val payload = """{"type":"focus_editable","id":1024,"editable":true}"""
        val iters = 20_000
        // Warmup
        repeat(1_000) {
            tryParseHotControlMessage(payload)
            val obj = HubJson.parseToJsonElement(payload).jsonObject
            obj["editable"]?.jsonPrimitive?.booleanOrNull
        }

        var sinkFallback = 0L
        val fallbackNs = measureNanoTime {
            repeat(iters) {
                val obj = HubJson.parseToJsonElement(payload).jsonObject
                val ed = obj["editable"]?.jsonPrimitive?.booleanOrNull ?: return@repeat
                val id = obj["id"]?.jsonPrimitive?.longOrNull ?: 0L
                sinkFallback += if (ed) id else 0L
            }
        }

        var sinkHot = 0L
        val hotNs = measureNanoTime {
            repeat(iters) {
                val msg = tryParseHotControlMessage(payload) as? DesktopControlMessage.FocusEditable ?: return@repeat
                sinkHot += if (msg.editable) msg.id else 0L
            }
        }

        assertEquals(sinkFallback, sinkHot)
        val fallbackMs = fallbackNs / 1_000_000.0
        val hotMs = hotNs / 1_000_000.0
        val speedup = if (hotMs > 0.0) fallbackMs / hotMs else 0.0
        println(
            "BENCH perf-20261229b focusEditableParse ($iters iters): jsonFallback=%.2fms hotPath=%.2fms speedup=%.2fx"
                .format(fallbackMs, hotMs, speedup),
        )
        assertTrue("Expected hot path faster than HubJson fallback", hotNs < fallbackNs)
    }

    @Test
    fun benchmarkFilterPendingWakeupsFastPathVsFilterAlloc() {
        val items = List(16) { idx -> DeferredWakeup(id = "w$idx", status = "pending") }
        val iters = 50_000
        repeat(2_000) {
            items.filter { it.status.isBlank() || it.status == "pending" }
            filterPendingWakeups(items)
        }

        var sinkAlloc = 0
        val allocNs = measureNanoTime {
            repeat(iters) {
                sinkAlloc += items.filter { it.status.isBlank() || it.status == "pending" }.size
            }
        }

        var sinkFast = 0
        val fastNs = measureNanoTime {
            repeat(iters) {
                sinkFast += filterPendingWakeups(items).size
            }
        }

        assertEquals(sinkAlloc, sinkFast)
        val allocMs = allocNs / 1_000_000.0
        val fastMs = fastNs / 1_000_000.0
        val speedup = if (fastMs > 0.0) allocMs / fastMs else 0.0
        println(
            "BENCH perf-20261229b filterPendingWakeups (16 items x $iters): filterAlloc=%.2fms zeroAlloc=%.2fms speedup=%.2fx"
                .format(allocMs, fastMs, speedup),
        )
        assertTrue("Expected zero-alloc fast path faster than filter()", fastNs < allocNs)
    }

    @Test
    fun benchmarkBashMultilineAndJsStreamingHighlight() {
        val pal = PebblePalette.of(dark = true)
        val bashLines = buildList {
            add("#!/usr/bin/env bash\n")
            add("# don't split on comment apostrophe\n")
            add("msg='header\n")
            repeat(40) { add("body line $it\n") }
            add("footer'\n")
            repeat(40) { add("echo \"item $it: \$msg\"\n") }
        }
        SyntaxHighlighter.clearCache()
        var sinkFull = 0
        val fullNs = measureNanoTime {
            val sb = StringBuilder()
            for (line in bashLines) {
                sb.append(line)
                sinkFull += SyntaxHighlighter.highlight(sb.toString(), "bash", pal).spanStyles.size
            }
        }
        SyntaxHighlighter.clearCache()
        var sinkInc = 0
        val incNs = measureNanoTime {
            val sb = StringBuilder()
            for (line in bashLines) {
                sb.append(line)
                sinkInc += SyntaxHighlighter.highlightStreamingIncremental(sb.toString(), "bash", pal).spanStyles.size
            }
        }
        assertEquals(sinkFull, sinkInc)
        val fullMs = fullNs / 1_000_000.0
        val incMs = incNs / 1_000_000.0
        val speedup = if (incMs > 0.0) fullMs / incMs else 0.0
        println(
            "BENCH perf-20261229b bashMultilineStream (${bashLines.size} lines): full=%.2fms incremental=%.2fms speedup=%.2fx (spans=%d)"
                .format(fullMs, incMs, speedup, sinkInc),
        )
    }
}
