package ai.pebble.android.ui.chat

import ai.pebble.android.i18n.L
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebblePalette
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong

/**
 * Compact collision-resistant fingerprint for a parsed Markdown block.
 * Uses 64-bit FNV-1a + length + block kind discriminator so closed blocks
 * can be cached and reused across streaming updates without duplicating keys.
 */
data class BlockFingerprint(
    val kind: Byte,
    val hash64: Long,
    val len: Int,
    val discriminator: Int = 0,
)

internal fun fnv1a64(s: String, seed: Long = -3750763034362895579L): Long {
    var h = seed
    val prime = 1099511628211L
    for (i in 0 until s.length) {
        h = (h xor s[i].code.toLong()) * prime
    }
    return h
}

internal fun fingerprintText(kind: Byte, text: String, discriminator: Int = 0): BlockFingerprint =
    BlockFingerprint(
        kind = kind,
        hash64 = fnv1a64(text),
        len = text.length,
        discriminator = discriminator,
    )

internal fun fingerprintCode(lang: String, body: String): BlockFingerprint {
    var h = fnv1a64(lang)
    h = (h xor 0x1F) * 1099511628211L
    h = fnv1a64(body, h)
    return BlockFingerprint(kind = 1, hash64 = h, len = lang.length + body.length)
}

internal fun markdownBlockKindByte(block: MarkdownBlock): Byte = when (block) {
    is MarkdownBlock.Code -> 1
    is MarkdownBlock.Math -> 2
    is MarkdownBlock.Heading -> 3
    is MarkdownBlock.Rule -> 4
    is MarkdownBlock.Quote -> 5
    is MarkdownBlock.Para -> 6
    is MarkdownBlock.Footnote -> 7
    is MarkdownBlock.ImageBlock -> 8
    is MarkdownBlock.ListBlock -> 9
    is MarkdownBlock.Table -> 10
    is MarkdownBlock.Details -> 11
}

/**
 * Returns the Compose `key(...)` for a rendered [MarkdownBlock].
 *
 * Closed blocks use a content-based [BlockFingerprint] so insertions/removals above keep their
 * slots stable. The active trailing block while streaming uses a structural key (index + kind)
 * so incremental token appends never re-hash the growing block in O(N^2) or tear down and
 * recreate the Compose subtree (which would reset CodeCard copy state and scroll offset).
 */
internal fun markdownBlockCompositionKey(
    block: MarkdownBlock,
    idx: Int,
    isStreamingBlock: Boolean,
): Any {
    if (isStreamingBlock) {
        return (idx shl 5) or (markdownBlockKindByte(block).toInt() and 0x0F) or (if (idx == 0) 0x10 else 0)
    }
    return fingerprintBlock(block)
}

internal fun fingerprintBlock(block: MarkdownBlock): BlockFingerprint = when (block) {
    is MarkdownBlock.Code -> fingerprintCode(block.lang, block.body)
    is MarkdownBlock.Math -> fingerprintText(kind = 2, text = block.expr)
    is MarkdownBlock.Heading -> fingerprintText(kind = 3, text = block.text, discriminator = block.level)
    is MarkdownBlock.Rule -> BlockFingerprint(kind = 4, hash64 = 0L, len = 0)
    is MarkdownBlock.Quote -> fingerprintText(kind = 5, text = block.text, discriminator = block.level)
    is MarkdownBlock.Para -> fingerprintText(kind = 6, text = block.text)
    is MarkdownBlock.Footnote -> {
        var h = fnv1a64(block.id)
        h = (h xor 0x1F) * 1099511628211L
        h = fnv1a64(block.text, h)
        BlockFingerprint(kind = 7, hash64 = h, len = block.id.length + block.text.length)
    }
    is MarkdownBlock.ImageBlock -> {
        var h = fnv1a64(block.alt)
        h = (h xor 0x1F) * 1099511628211L
        h = fnv1a64(block.url, h)
        BlockFingerprint(kind = 8, hash64 = h, len = block.alt.length + block.url.length)
    }
    is MarkdownBlock.ListBlock -> {
        var h = -3750763034362895579L
        var totalLen = 0
        for (i in block.items.indices) {
            val item = block.items[i]
            h = fnv1a64(item.marker, h)
            h = (h xor ((if (item.task) 1 else 0) + (if (item.checked) 2 else 0) + (item.indent shl 2)).toLong()) * 1099511628211L
            h = fnv1a64(item.text, h)
            totalLen += item.text.length
        }
        BlockFingerprint(kind = 9, hash64 = h, len = totalLen, discriminator = block.items.size)
    }
    is MarkdownBlock.Table -> {
        var h = -3750763034362895579L
        var totalLen = 0
        for (i in block.headers.indices) {
            val cell = block.headers[i]
            h = fnv1a64(cell, h)
            totalLen += cell.length
        }
        for (r in block.rows.indices) {
            val row = block.rows[r]
            h = (h xor 0x1E) * 1099511628211L
            for (c in row.indices) {
                val cell = row[c]
                h = fnv1a64(cell, h)
                totalLen += cell.length
            }
        }
        BlockFingerprint(kind = 10, hash64 = h, len = totalLen, discriminator = (block.headers.size shl 16) or block.rows.size)
    }
    is MarkdownBlock.Details -> {
        var h = fnv1a64(block.summary)
        h = (h xor (if (block.isOpen) 1L else 0L)) * 1099511628211L
        var totalLen = block.summary.length
        for (i in block.body.indices) {
            val subFp = fingerprintBlock(block.body[i])
            h = (h xor subFp.hash64) * 1099511628211L
            totalLen += subFp.len
        }
        BlockFingerprint(kind = 11, hash64 = h, len = totalLen, discriminator = block.body.size)
    }
}

internal data class StreamingPrewarmTrigger(
    val closedCount: Int,
    val firstBlock: MarkdownBlock,
    val lastClosedBlock: MarkdownBlock,
)

/**
 * Returns a stable Compose `LaunchedEffect` key for closed-block prewarming.
 * During streaming, incremental updates to the trailing unclosed block keep the same trigger
 * so `prewarmBlocksAsync` is not cancelled and relaunched on every drip frame.
 */
internal fun markdownPrewarmTrigger(
    blocks: List<MarkdownBlock>,
    isStreaming: Boolean,
    closedCount: Int,
): Any? {
    val limit = closedCount.coerceIn(0, blocks.size)
    if (limit == 0) return null
    if (!isStreaming) return blocks
    return StreamingPrewarmTrigger(
        closedCount = limit,
        firstBlock = blocks[0],
        lastClosedBlock = blocks[limit - 1],
    )
}

internal data class PrecomputedMathDisplay(
    val lines: List<List<MathSeg>>,
)

data class MarkdownBlockCacheStats(
    val codeHits: Long,
    val codeMisses: Long,
    val inlineHits: Long,
    val inlineMisses: Long,
    val mathHits: Long,
    val mathMisses: Long,
    val prewarmedBlocks: Long,
)

/**
 * Block-level incremental cache and background precomputation pipeline for
 * streaming Markdown, syntax-highlighted code blocks, and LaTeX display math.
 *
 * Closed blocks are keyed by [BlockFingerprint] so streaming updates only
 * recompute the trailing unclosed block while already-closed blocks hit O(1)
 * memory cache during Compose composition frames.
 */
object MarkdownBlockCache {
    private const val MAX_CODE_ENTRIES = 128
    private const val MAX_MATH_ENTRIES = 128
    private const val MAX_CACHE_CODE_CHARS = 32_000

    private data class CodeKey(val fp: BlockFingerprint, val dark: Boolean, val paletteHash: Int, val lang: String)

    private val codeLock = Any()
    private val codeCache = object : LinkedHashMap<CodeKey, AnnotatedString>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<CodeKey, AnnotatedString>?): Boolean =
            size > MAX_CODE_ENTRIES
    }

    private val mathLock = Any()
    private val mathCache = object : LinkedHashMap<BlockFingerprint, PrecomputedMathDisplay>(32, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<BlockFingerprint, PrecomputedMathDisplay>?): Boolean =
            size > MAX_MATH_ENTRIES
    }

    private val inFlightPrewarm = ConcurrentHashMap.newKeySet<Int>()
    private val prewarmScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    private val codeHits = AtomicLong(0L)
    private val codeMisses = AtomicLong(0L)
    private val mathHits = AtomicLong(0L)
    private val mathMisses = AtomicLong(0L)
    private val prewarmedBlocks = AtomicLong(0L)

    fun clearCache() {
        synchronized(codeLock) { codeCache.clear() }
        synchronized(mathLock) { mathCache.clear() }
        inFlightPrewarm.clear()
        codeHits.set(0L)
        codeMisses.set(0L)
        mathHits.set(0L)
        mathMisses.set(0L)
        prewarmedBlocks.set(0L)
    }

    fun stats(): MarkdownBlockCacheStats = MarkdownBlockCacheStats(
        codeHits = codeHits.get(),
        codeMisses = codeMisses.get(),
        inlineHits = 0L,
        inlineMisses = 0L,
        mathHits = mathHits.get(),
        mathMisses = mathMisses.get(),
        prewarmedBlocks = prewarmedBlocks.get(),
    )

    fun getOrComputeCode(lang: String, code: String, palette: PebblePalette): AnnotatedString {
        if (code.isEmpty() || code.length > MAX_CACHE_CODE_CHARS) {
            return SyntaxHighlighter.highlight(code, lang, palette)
        }
        val fp = fingerprintCode(lang, code)
        val key = CodeKey(fp = fp, dark = palette.dark, paletteHash = palette.hashCode(), lang = lang)
        synchronized(codeLock) {
            codeCache[key]?.let {
                codeHits.incrementAndGet()
                return it
            }
        }
        codeMisses.incrementAndGet()
        val highlighted = SyntaxHighlighter.highlight(code, lang, palette)
        synchronized(codeLock) {
            codeCache[key] = highlighted
        }
        return highlighted
    }

    internal fun getOrComputeInline(
        src: String,
        palette: PebblePalette,
        baseColor: Color,
        useCache: Boolean,
        alreadySanitized: Boolean = true,
        langTag: String = L.lang,
    ): AnnotatedString {
        // Delegate directly to buildInlineMarkdown's single LRU cache (inlineMarkdownCache)
        // instead of maintaining a duplicate shadow cache keyed by FNV-1a fingerprints.
        return buildInlineMarkdown(src, palette, baseColor, useCache = useCache, alreadySanitized = alreadySanitized)
    }

    internal fun getOrSplitMathDisplay(expr: String): PrecomputedMathDisplay {
        if (expr.isEmpty()) return PrecomputedMathDisplay(emptyList())
        val fp = fingerprintText(kind = 2, text = expr)
        synchronized(mathLock) {
            mathCache[fp]?.let {
                mathHits.incrementAndGet()
                return it
            }
        }
        mathMisses.incrementAndGet()
        val rawLines = splitMathDisplayLines(expr)
        val segLines = ArrayList<List<MathSeg>>(rawLines.size)
        for (i in rawLines.indices) {
            segLines.add(splitTopLevelFracs(rawLines[i]))
        }
        val res = PrecomputedMathDisplay(segLines)
        synchronized(mathLock) {
            mathCache[fp] = res
        }
        return res
    }

    /**
     * Synchronously precomputes artifacts for closed blocks in [blocks] (0 until [closedCount]).
     * Safe to call on a background dispatcher or inside unit tests/benchmarks.
     */
    fun prewarmBlocksSync(
        blocks: List<MarkdownBlock>,
        palette: PebblePalette,
        fg: Color = palette.text,
        langTag: String = L.lang,
        closedCount: Int = blocks.size,
    ): Int {
        val limit = closedCount.coerceIn(0, blocks.size)
        if (limit == 0) return 0
        var warmed = 0
        for (i in 0 until limit) {
            warmed += prewarmBlock(blocks[i], palette, fg, langTag)
        }
        if (warmed > 0) prewarmedBlocks.addAndGet(warmed.toLong())
        return warmed
    }

    private fun prewarmBlock(
        block: MarkdownBlock,
        palette: PebblePalette,
        fg: Color,
        langTag: String,
    ): Int = when (block) {
        is MarkdownBlock.Code -> {
            if (block.body.isNotEmpty() && block.body.length <= MAX_CACHE_CODE_CHARS) {
                val fp = fingerprintBlock(block)
                val key = CodeKey(fp = fp, dark = palette.dark, paletteHash = palette.hashCode(), lang = block.lang)
                val exists = synchronized(codeLock) { codeCache.containsKey(key) }
                if (!exists) {
                    val highlighted = SyntaxHighlighter.highlight(block.body, block.lang, palette)
                    synchronized(codeLock) { codeCache[key] = highlighted }
                    1
                } else 0
            } else 0
        }
        is MarkdownBlock.Math -> {
            val pre = getOrSplitMathDisplay(block.expr)
            for (line in pre.lines) {
                for (seg in line) {
                    when (seg) {
                        is MathSeg.TextSeg -> renderMathAnnotated(seg.s, fg, PebbleFont.body.value, displayMode = true)
                        is MathSeg.FracSeg -> {
                            renderMathAnnotated(seg.num, fg, PebbleFont.secondary.value)
                            renderMathAnnotated(seg.den, fg, PebbleFont.secondary.value)
                        }
                    }
                }
            }
            1
        }
        is MarkdownBlock.Para -> {
            getOrComputeInline(block.text, palette, fg, useCache = true, alreadySanitized = true, langTag = langTag)
            1
        }
        is MarkdownBlock.Heading -> {
            val headColor = if (block.level >= 5) palette.text2 else fg
            getOrComputeInline(block.text, palette, headColor, useCache = true, alreadySanitized = true, langTag = langTag)
            1
        }
        is MarkdownBlock.Quote -> {
            getOrComputeInline(block.text, palette, palette.text2, useCache = true, alreadySanitized = true, langTag = langTag)
            1
        }
        is MarkdownBlock.Footnote -> {
            getOrComputeInline(block.text, palette, palette.text2, useCache = true, alreadySanitized = true, langTag = langTag)
            1
        }
        is MarkdownBlock.ListBlock -> {
            for (item in block.items) {
                val itemColor = if (item.task && item.checked) palette.text2 else fg
                getOrComputeInline(item.text, palette, itemColor, useCache = true, alreadySanitized = true, langTag = langTag)
            }
            block.items.size
        }
        is MarkdownBlock.Table -> {
            var c = 0
            for (h in block.headers) {
                getOrComputeInline(h, palette, fg, useCache = true, alreadySanitized = true, langTag = langTag)
                c += 1
            }
            for (row in block.rows) {
                for (cell in row) {
                    getOrComputeInline(cell, palette, fg, useCache = true, alreadySanitized = true, langTag = langTag)
                    c += 1
                }
            }
            c
        }
        is MarkdownBlock.Details -> {
            var c = 0
            for (sub in block.body) {
                c += prewarmBlock(sub, palette, fg, langTag)
            }
            c
        }
        is MarkdownBlock.Rule, is MarkdownBlock.ImageBlock -> 0
    }

    /**
     * Asynchronously prewarms closed blocks on [Dispatchers.Default] without blocking
     * the main thread composition frame. Coalesces identical requests via [inFlightPrewarm].
     */
    fun prewarmBlocksAsync(
        blocks: List<MarkdownBlock>,
        palette: PebblePalette,
        fg: Color = palette.text,
        langTag: String = L.lang,
        closedCount: Int = blocks.size,
    ) {
        val limit = closedCount.coerceIn(0, blocks.size)
        if (limit == 0) return
        val batchKey = (System.identityHashCode(blocks) * 31) xor (limit * 17) xor (if (palette.dark) 1 else 0)
        if (!inFlightPrewarm.add(batchKey)) return
        prewarmScope.launch {
            try {
                prewarmBlocksSync(blocks, palette, fg, langTag, limit)
            } finally {
                inFlightPrewarm.remove(batchKey)
            }
        }
    }
}
