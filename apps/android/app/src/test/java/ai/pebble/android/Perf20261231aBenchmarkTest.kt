package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.ui.chat.ExtractedMarkdownImage
import ai.pebble.android.ui.chat.GALLERY_BITMAP_KEEP_RADIUS
import ai.pebble.android.ui.chat.GALLERY_BYTES_KEEP_RADIUS
import ai.pebble.android.ui.chat.ImageGalleryItem
import ai.pebble.android.ui.chat.ImageGallerySourceKind
import ai.pebble.android.ui.chat.buildChatImageGallery
import ai.pebble.android.ui.chat.collectEvictableGalleryIds
import ai.pebble.android.ui.chat.extractMarkdownImages
import ai.pebble.android.ui.chat.isSafeMarkdownImageUrl
import org.junit.Assert.assertEquals
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261231aBenchmarkTest {

    private fun referenceExtractMarkdownImages(text: String): List<ExtractedMarkdownImage> {
        if (text.isEmpty() || !text.contains("![")) return emptyList()
        val out = ArrayList<ExtractedMarkdownImage>()
        val lines = text.split('\n')
        var inFence = false
        var fenceChar = '`'
        var fenceLen = 0
        for (rawLine in lines) {
            val line = rawLine.trimEnd('\r')
            val trimmed = line.trimStart(' ', '\t')
            if (!inFence) {
                if (trimmed.isNotEmpty() && (trimmed[0] == '`' || trimmed[0] == '~')) {
                    val fc = trimmed[0]
                    var count = 0
                    while (count < trimmed.length && trimmed[count] == fc) count++
                    if (count >= 3) {
                        inFence = true
                        fenceChar = fc
                        fenceLen = count
                        continue
                    }
                }
            } else {
                var count = 0
                while (count < trimmed.length && trimmed[count] == fenceChar) count++
                if (count >= fenceLen && trimmed.substring(count).isBlank()) {
                    inFence = false
                }
                continue
            }
            var i = 0
            val n = line.length
            while (i < n) {
                if (line[i] == '`') {
                    var ticks = 0
                    while (i + ticks < n && line[i + ticks] == '`') ticks++
                    val marker = "`".repeat(ticks)
                    val end = line.indexOf(marker, i + ticks)
                    i = if (end != -1) end + ticks else i + ticks
                    continue
                }
                if (line[i] == '!' && i + 1 < n && line[i + 1] == '[') {
                    val closeB = line.indexOf(']', i + 2)
                    if (closeB != -1 && closeB + 1 < n && line[closeB + 1] == '(') {
                        var depth = 0
                        var closeP = -1
                        var k = closeB + 1
                        while (k < n) {
                            if (line[k] == '\\' && k + 1 < n) {
                                k += 2
                                continue
                            }
                            if (line[k] == '(') depth++
                            else if (line[k] == ')') {
                                depth--
                                if (depth == 0) {
                                    closeP = k
                                    break
                                }
                            }
                            k++
                        }
                        if (closeP != -1) {
                            val alt = line.substring(i + 2, closeB).trim()
                            var rawTarget = line.substring(closeB + 2, closeP).trim()
                            val titleSpace = rawTarget.indexOf(" \"").takeIf { it >= 0 } ?: rawTarget.indexOf(" '")
                            if (titleSpace >= 0) {
                                rawTarget = rawTarget.substring(0, titleSpace).trim()
                            }
                            if (rawTarget.startsWith("<") && rawTarget.endsWith(">") && rawTarget.length >= 2) {
                                rawTarget = rawTarget.substring(1, rawTarget.length - 1).trim()
                            }
                            if (isSafeMarkdownImageUrl(rawTarget)) {
                                out.add(ExtractedMarkdownImage(url = rawTarget, alt = alt))
                            }
                            i = closeP + 1
                            continue
                        }
                    }
                }
                i++
            }
        }
        return out
    }

    private fun buildLargeMarkdownCorpus(): String = buildString {
        repeat(60) { idx ->
            append("Section $idx: overview text with `inline code` and ``double `tick` span`` and details.\r\n")
            if (idx % 3 == 0) {
                append("```kotlin\n")
                append("val ignored = \"![fake](https://example.com/ignored_$idx.png)\"\n")
                append("```\n")
            }
            if (idx % 2 == 0) {
                append("Look at ![shot $idx](https://example.com/images/shot_$idx.png \"title $idx\") and `![skip](https://example.com/skip.png)`\n")
            }
            append("Some narrative paragraph line without images to simulate real LLM markdown output ($idx).\n")
            append("Another line with [normal link](https://example.com/doc/$idx) and ~tilde note.\n")
        }
    }

    @Test
    fun extractMarkdownImages_matchesReferenceAcrossEdgeCases() {
        val cases = listOf(
            "",
            "no images here",
            "![a](https://example.com/a.png)",
            "![a](https://example.com/a.png \"cap\")",
            "![a](https://example.com/a.png 'cap')",
            "![a](<https://example.com/a b.png>)",
            "![nested](https://example.com/foo(1)/bar.png)",
            "![esc](https://example.com/foo\\).png)",
            "`![code](https://example.com/code.png)` ![real](/api/media/ok)",
            "``![code](https://example.com/code.png)`` ![real](/api/media/ok2)",
            "```md\n![fenced](https://example.com/f.png)\n```\n![after](https://example.com/after.png)",
            "~~~\n![fenced](https://example.com/f.png)\n~~~\n![after](https://example.com/after.png)",
            "  ```python\r\n![fenced](https://example.com/f.png)\r\n  ```   \r\n![after](/api/media/3)",
            "```md\n![fenced](https://example.com/f.png)\n```\nstill normal ![ok](https://example.com/ok.png)",
            "````md\n```\n![still_fenced](https://example.com/sf.png)\n````\n![out](https://example.com/out.png)",
            "bad ![xss](javascript:alert(1)) rel ![r](a.png) trav ![t](/api/media/../x)",
            "unclosed `tick ![real](https://example.com/after_unclosed.png)",
            buildLargeMarkdownCorpus(),
        )
        for ((i, c) in cases.withIndex()) {
            assertEquals("case#$i", referenceExtractMarkdownImages(c), extractMarkdownImages(c))
        }
    }

    @Test
    fun benchmark_extractMarkdownImages_and_buildChatImageGallery() {
        val corpus = buildLargeMarkdownCorpus()
        val messages = List(120) { i ->
            ChatMessage(
                id = "msg_$i",
                role = if (i % 2 == 0) "assistant" else "user",
                text = if (i % 4 == 0) corpus else "Plain message $i with ![img](/api/media/m_$i)",
                media = if (i % 5 == 0) listOf(MessageMedia(id = "med_$i", kind = "image", url = "/api/media/med_$i", name = "p_$i.png", mimeType = "image/png")) else null,
            )
        }
        // Warmup
        repeat(40) {
            extractMarkdownImages(corpus)
        }
        repeat(10) {
            buildChatImageGallery(messages, allowForward = true)
        }
        val extractIters = 200
        val extractNs = measureNanoTime {
            repeat(extractIters) {
                val res = extractMarkdownImages(corpus)
                assertEquals(30, res.size)
            }
        }
        val galleryIters = 40
        val galleryNs = measureNanoTime {
            repeat(galleryIters) {
                val res = buildChatImageGallery(messages, allowForward = true)
                assertEquals(1014, res.size)
            }
        }
        println(
            "PERF_20261231A extractMarkdownImages: %.3f ms/op (%d iters) | buildChatImageGallery: %.3f ms/op (%d iters)".format(
                extractNs / 1e6 / extractIters,
                extractIters,
                galleryNs / 1e6 / galleryIters,
                galleryIters,
            ),
        )
    }

    @Test
    fun collectEvictableGalleryIds_evictsOnlyOutsideWindowAndStaleIds() {
        val items = List(10) { idx ->
            ImageGalleryItem(
                id = "img_$idx",
                sourceKind = ImageGallerySourceKind.MESSAGE_MEDIA,
                url = "/api/media/$idx",
                fileName = "$idx.png",
            )
        }
        val existing = (items.map { it.id } + "stale_removed").toSet()
        val evictBitmaps = collectEvictableGalleryIds(items, currentIndex = 5, existingIds = existing, keepRadius = GALLERY_BITMAP_KEEP_RADIUS).toSet()
        assertEquals(setOf("img_0", "img_1", "img_2", "img_8", "img_9", "stale_removed"), evictBitmaps)

        val evictBytes = collectEvictableGalleryIds(items, currentIndex = 5, existingIds = existing, keepRadius = GALLERY_BYTES_KEEP_RADIUS).toSet()
        assertEquals(setOf("img_0", "img_1", "img_9", "stale_removed"), evictBytes)

        val evictStart = collectEvictableGalleryIds(items, currentIndex = 0, existingIds = items.map { it.id }.toSet(), keepRadius = 2).toSet()
        assertEquals(setOf("img_3", "img_4", "img_5", "img_6", "img_7", "img_8", "img_9"), evictStart)
    }
}
