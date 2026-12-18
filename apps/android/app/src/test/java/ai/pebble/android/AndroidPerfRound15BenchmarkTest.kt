package ai.pebble.android

import ai.pebble.android.data.BotGroup
import ai.pebble.android.data.BotListLayoutState
import ai.pebble.android.data.BotManualEntry
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.IntranetLoopbackProxy
import ai.pebble.android.data.LiveTimelineItem
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageTab
import ai.pebble.android.data.buildLiveTurnTimeline
import ai.pebble.android.data.hasDualPathMeshLink
import ai.pebble.android.data.is172PrivateIpv4Host
import ai.pebble.android.data.isPrivateLANHTTPAddress
import ai.pebble.android.data.isPrivateLanHost
import ai.pebble.android.data.normalizeLiveSegmentsFromStatus
import ai.pebble.android.data.orderInviteAddrs
import ai.pebble.android.ui.bots.BotRowLiveSummary
import ai.pebble.android.ui.chat.ChatSearchHit
import ai.pebble.android.ui.chat.ChatSearchPosition
import ai.pebble.android.ui.chat.MarkdownMessageContext
import ai.pebble.android.ui.chat.ParsedChatError
import ai.pebble.android.ui.chat.ResolvedWorkspaceLink
import ai.pebble.android.ui.chat.RevealedQueueState
import ai.pebble.android.ui.chat.RotationSummary
import ai.pebble.android.ui.chat.SubBotHeaderSummary
import ai.pebble.android.ui.chat.TaskRoutingDisplay
import ai.pebble.android.ui.desktop.BotStageState
import ai.pebble.android.ui.desktop.DesktopControlPermissions
import ai.pebble.android.ui.desktop.DesktopDisplayInfo
import ai.pebble.android.ui.desktop.DesktopDisplayMetrics
import ai.pebble.android.ui.desktop.DesktopSessionSnapshot
import ai.pebble.android.ui.desktop.DesktopSessionState
import ai.pebble.android.ui.desktop.DesktopStreamMeta
import ai.pebble.android.ui.desktop.DesktopTransportTier
import ai.pebble.android.ui.desktop.DesktopV2FrameHeader
import ai.pebble.android.ui.desktop.DesktopV2Protocol
import ai.pebble.android.ui.desktop.DesktopV2WireCore
import ai.pebble.android.ui.desktop.GridBinaryFrame
import ai.pebble.android.ui.desktop.GridFrameCoalescer
import ai.pebble.android.ui.desktop.HotVideoTextMessage
import ai.pebble.android.ui.desktop.RemoteDesktopFile
import ai.pebble.android.ui.desktop.StageStateOps
import ai.pebble.android.ui.desktop.buildDesktopProfileJson
import ai.pebble.android.ui.desktop.extractRelativePath
import ai.pebble.android.ui.desktop.replaceProxyUrlPath
import ai.pebble.android.ui.desktop.tryParseHotVideoTextMessage
import ai.pebble.android.ui.nav.DeepLinkRoute
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import okio.ByteString
import okio.ByteString.Companion.toByteString
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.net.URI
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.nio.charset.StandardCharsets

/**
 * Round-15 Android performance benchmarks and deterministic correctness/parity tests.
 *
 * Uses interleaved warmup + median-of-runs timing and logs quantified [R15-BENCH] numbers.
 * Assertions are strictly deterministic (parity, identity, and work-count invariants) so CI
 * never flakes under CPU contention.
 */
class AndroidPerfRound15BenchmarkTest {

    private fun measureMedianPairNs(
        warmupRounds: Int = 2,
        measureRounds: Int = 5,
        legacy: () -> Long,
        optimized: () -> Long,
    ): Pair<Double, Double> {
        var sink = 0L
        repeat(warmupRounds) {
            sink += legacy()
            sink += optimized()
        }
        val legTimes = LongArray(measureRounds)
        val optTimes = LongArray(measureRounds)
        for (r in 0 until measureRounds) {
            if (r % 2 == 0) {
                val t0 = System.nanoTime()
                sink += legacy()
                val t1 = System.nanoTime()
                sink += optimized()
                val t2 = System.nanoTime()
                legTimes[r] = t1 - t0
                optTimes[r] = t2 - t1
            } else {
                val t0 = System.nanoTime()
                sink += optimized()
                val t1 = System.nanoTime()
                sink += legacy()
                val t2 = System.nanoTime()
                optTimes[r] = t1 - t0
                legTimes[r] = t2 - t1
            }
        }
        legTimes.sort()
        optTimes.sort()
        if (sink == Long.MIN_VALUE) println("unreachable")
        return legTimes[measureRounds / 2].toDouble() to optTimes[measureRounds / 2].toDouble()
    }

    private fun logBench(name: String, legacyNs: Double, optNs: Double) {
        val legMs = legacyNs / 1_000_000.0
        val optMs = optNs / 1_000_000.0
        val speedup = if (optNs > 0.0) legacyNs / optNs else 0.0
        println("[R15-BENCH] $name: legacy=${"%.2f".format(legMs)}ms opt=${"%.2f".format(optMs)}ms speedup=${"%.2f".format(speedup)}x")
    }

    // ---- 1. Zero-copy V2 ByteString.asByteBuffer() video frame pipeline & hot video text parser ----

    private fun buildSyntheticV2VideoPacket(payloadSize: Int): ByteString {
        val payload = ByteArray(payloadSize)
        val naluLen = payloadSize - 4
        payload[0] = ((naluLen ushr 24) and 0xFF).toByte()
        payload[1] = ((naluLen ushr 16) and 0xFF).toByte()
        payload[2] = ((naluLen ushr 8) and 0xFF).toByte()
        payload[3] = (naluLen and 0xFF).toByte()
        payload[4] = 0x65 // IDR slice header
        for (i in 1 until naluLen) {
            payload[4 + i] = (i and 0x7F).toByte()
        }
        val hdr = DesktopV2WireCore.FrameHeader(
            version = DesktopV2WireCore.WIRE_VERSION,
            msgType = DesktopV2WireCore.MSG_TYPE_VIDEO_FRAME,
            codec = DesktopV2WireCore.CODEC_H264,
            flags = DesktopV2WireCore.FLAG_KEY,
            streamEpoch = 1,
            reserved = 0,
            ptsUs = 1_700_000_000_000L,
            seq = 42L,
            payloadLen = payloadSize.toLong(),
            width = 1920,
            height = 1080,
            logicalW = 960,
            logicalH = 540,
            logicalX = 0,
            logicalY = 0,
        )
        return DesktopV2WireCore.encodeFrame(hdr, payload).toByteString()
    }

    @Test
    fun desktopV2ZeroCopyByteBufferAndHotTextParserBenchmark() {
        val packet = buildSyntheticV2VideoPacket(payloadSize = 64 * 1024)
        val dstLegacy = ByteBuffer.allocateDirect(128 * 1024)
        val dstOpt = ByteBuffer.allocateDirect(128 * 1024)

        // Parity check: ByteArray path vs ByteBuffer zero-copy path
        val rawArr = packet.toByteArray()
        val hdrLegacy = DesktopV2Protocol.parseHeader(rawArr)!!
        dstLegacy.clear()
        val nLegacy = DesktopV2Protocol.writeLengthPrefixedAsAnnexB(
            rawArr,
            DesktopV2Protocol.HEADER_SIZE,
            hdrLegacy.payloadLen.toInt(),
            dstLegacy,
        )

        val srcBuf = packet.asByteBuffer()
        val hdrOpt = DesktopV2Protocol.parseHeader(srcBuf)!!
        dstOpt.clear()
        val nOpt = DesktopV2Protocol.writeLengthPrefixedAsAnnexB(
            srcBuf,
            srcBuf.position() + DesktopV2Protocol.HEADER_SIZE,
            hdrOpt.payloadLen.toInt(),
            dstOpt,
        )

        assertEquals(hdrLegacy, hdrOpt)
        assertEquals(nLegacy, nOpt)
        val legOut = ByteArray(nLegacy).also { dstLegacy.flip(); dstLegacy.get(it) }
        val optOut = ByteArray(nOpt).also { dstOpt.flip(); dstOpt.get(it) }
        assertArrayEquals(legOut, optOut)

        val iters = 4_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iters) {
                    val raw = packet.toByteArray()
                    val hdr = DesktopV2Protocol.parseHeader(raw)!!
                    dstLegacy.clear()
                    acc += DesktopV2Protocol.writeLengthPrefixedAsAnnexB(
                        raw,
                        DesktopV2Protocol.HEADER_SIZE,
                        hdr.payloadLen.toInt(),
                        dstLegacy,
                    )
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iters) {
                    val bb = packet.asByteBuffer()
                    val hdr = DesktopV2Protocol.parseHeader(bb)!!
                    dstOpt.clear()
                    acc += DesktopV2Protocol.writeLengthPrefixedAsAnnexB(
                        bb,
                        bb.position() + DesktopV2Protocol.HEADER_SIZE,
                        hdr.payloadLen.toInt(),
                        dstOpt,
                    )
                }
                acc
            },
        )
        logBench("V2 64KB frame ByteBuffer zero-copy (4k frames)", legNs, optNs)

        // Hot video text parser parity + benchmark
        val hotSamples = listOf(
            """{"type":"pong","ts":1734567890123}""",
            """{"type":"video_qos","fps":60,"preset":"balanced","bitrateKbps":4200}""",
            """{"type":"video_qos","bitrateKbps":1850,"preset":"auto","fps":30}""",
            """{"type":"stream_error","code":"ERR_TIMEOUT","error":"timed out"}""",
        )
        assertEquals(HotVideoTextMessage.Pong(1734567890123L), tryParseHotVideoTextMessage(hotSamples[0]))
        assertEquals(HotVideoTextMessage.VideoQos(60, "balanced", 4200), tryParseHotVideoTextMessage(hotSamples[1]))
        assertEquals(HotVideoTextMessage.VideoQos(30, "auto", 1850), tryParseHotVideoTextMessage(hotSamples[2]))
        assertNull(tryParseHotVideoTextMessage(hotSamples[3]))
        assertEquals(
            """{"type":"profile","preset":"auto","maxWidth":1440,"maxHeight":900}""",
            buildDesktopProfileJson("auto", 1440, 900),
        )
        assertEquals(
            """{"type":"profile","preset":"ultra"}""",
            buildDesktopProfileJson("ultra", null, null),
        )

        val textIters = 25_000
        val (legTxtNs, optTxtNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(textIters) { idx ->
                    val s = hotSamples[idx % 3]
                    val obj = HubJson.parseToJsonElement(s).jsonObject
                    val type = obj["type"]?.jsonPrimitive?.content.orEmpty()
                    if (type == "pong") {
                        acc += obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L
                    } else if (type == "video_qos") {
                        acc += (obj["fps"]?.jsonPrimitive?.intOrNull ?: 0) +
                            (obj["bitrateKbps"]?.jsonPrimitive?.intOrNull ?: 0)
                    }
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(textIters) { idx ->
                    val s = hotSamples[idx % 3]
                    when (val m = tryParseHotVideoTextMessage(s)) {
                        is HotVideoTextMessage.Pong -> acc += m.ts
                        is HotVideoTextMessage.VideoQos -> acc += m.fps + m.bitrateKbps
                        null -> {}
                    }
                }
                acc
            },
        )
        logBench("Hot video WS text parser (pong/qos, 25k msgs)", legTxtNs, optTxtNs)
    }

    // ---- 2. Deferred ByteArray extraction in DesktopGridClient GridFrameCoalescer ----

    @Test
    fun gridFrameCoalescerDeferredByteArrayBenchmark() {
        val tileBytes = ByteArray(32 * 1024) { (it * 31).toByte() }.toByteString()
        val frameMeta = GridBinaryFrame(
            targetIdx = 1,
            target = "node:mac-mini",
            seq = 100L,
            flags = 0,
            jpegOffset = 24,
            jpegLength = 32 * 1024 - 24,
        )

        // Parity check: coalescer returns the latest frame and materializes exact bytes
        val coalescer = GridFrameCoalescer()
        assertTrue(coalescer.enqueue(1L, frameMeta, tileBytes))
        assertFalse(coalescer.enqueue(1L, frameMeta, tileBytes))
        val pending = coalescer.pollNext()
        assertNotNull(pending)
        assertNull(pending!!.raw)
        assertSame(tileBytes, pending.rawBytes)
        assertArrayEquals(tileBytes.toByteArray(), pending.materializeRaw())
        assertNull(coalescer.pollNext())

        val bursts = 2_000
        val burstSize = 20
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                val c = GridFrameCoalescer()
                repeat(bursts) { b ->
                    val gen = b.toLong() + 1L
                    repeat(burstSize) {
                        c.enqueue(gen, frameMeta, tileBytes.toByteArray())
                    }
                    val p = c.pollNext()!!
                    acc += p.materializeRaw().size
                }
                acc
            },
            optimized = {
                var acc = 0L
                val c = GridFrameCoalescer()
                repeat(bursts) { b ->
                    val gen = b.toLong() + 1L
                    repeat(burstSize) {
                        c.enqueue(gen, frameMeta, tileBytes)
                    }
                    val p = c.pollNext()!!
                    acc += p.materializeRaw().size
                }
                acc
            },
        )
        logBench("GridFrameCoalescer deferred ByteArray (2k x 20 burst)", legNs, optNs)
    }

    // ---- 3. Zero-split HTTP header rewriter in IntranetLoopbackProxy ----

    private fun legacyRewriteInitialHttpHeader(
        raw: ByteArray,
        headerEnd: Int,
        localPort: Int,
        remotePort: Int,
    ): ByteArray {
        val headerStr = String(raw, 0, headerEnd, Charsets.ISO_8859_1)
        val targetHost = "localhost:$remotePort"
        val lines = headerStr.split("\r\n")
        val rewritten = lines.mapIndexed { idx, line ->
            if (idx == 0) return@mapIndexed line
            val lower = line.lowercase()
            when {
                lower.startsWith("host:") -> "Host: $targetHost"
                lower.startsWith("origin:") || lower.startsWith("referer:") ->
                    line.replace("127.0.0.1:$localPort", targetHost)
                        .replace("localhost:$localPort", targetHost)
                else -> line
            }
        }.joinToString("\r\n")
        val headerBytes = rewritten.toByteArray(Charsets.ISO_8859_1)
        val restLen = raw.size - headerEnd
        if (restLen <= 0) return headerBytes
        return headerBytes + raw.copyOfRange(headerEnd, raw.size)
    }

    @Test
    fun intranetLoopbackProxyHeaderRewriteParityAndBenchmark() {
        val sampleReq = (
            "GET /api/v1/stream?tab=1 HTTP/1.1\r\n" +
                "Host: 127.0.0.1:41234\r\n" +
                "User-Agent: Mozilla/5.0 (Linux; Android 15)\r\n" +
                "Origin: http://127.0.0.1:41234\r\n" +
                "Referer: http://127.0.0.1:41234/dashboard\r\n" +
                "Accept: */*\r\n" +
                "Connection: keep-alive\r\n" +
                "Cache-Control: no-cache\r\n\r\n" +
                "{\"hello\":\"world\"}"
            ).toByteArray(StandardCharsets.ISO_8859_1)
        val headerEnd = IntranetLoopbackProxy.findHeaderTerminator(sampleReq, sampleReq.size)
        assertTrue(headerEnd > 0)

        val expected = legacyRewriteInitialHttpHeader(sampleReq, headerEnd, 41234, 8080)
        val actual = IntranetLoopbackProxy.rewriteInitialHttpHeader(sampleReq, headerEnd, 41234, 8080)
        assertArrayEquals(expected, actual)

        val iters = 30_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iters) {
                    acc += legacyRewriteInitialHttpHeader(sampleReq, headerEnd, 41234, 8080).size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iters) {
                    acc += IntranetLoopbackProxy.rewriteInitialHttpHeader(sampleReq, headerEnd, 41234, 8080).size
                }
                acc
            },
        )
        logBench("IntranetLoopbackProxy header rewrite (30k reqs)", legNs, optNs)
    }

    // ---- 4. Single-pass LiveTurns timeline & segment normalization ----

    private fun legacyNormalizeLiveSegments(raw: List<LiveTurnSegment>?): List<LiveTurnSegment>? {
        if (raw == null) return null
        val cleaned = raw
            .filter { it.text.isNotBlank() }
            .sortedWith(compareBy<LiveTurnSegment>({ if (it.order > 0L) 0 else 1 }, { it.order }, { it.seq }, { it.createdAt }))
        return if (cleaned.size > 40) cleaned.takeLast(40) else cleaned
    }

    private fun legacyBuildLiveTurnTimeline(liveTurn: LiveTurn): List<LiveTimelineItem> {
        val rawSegments = liveTurn.segments.orEmpty().filter { it.text.isNotBlank() }
        val rawSteps = liveTurn.steps.orEmpty().filter { it.tool.isNotBlank() }
        val activeText = liveTurn.interimText?.trim().orEmpty().ifEmpty {
            if (rawSegments.isEmpty()) liveTurn.text?.trim().orEmpty() else ""
        }
        val activeKind = liveTurn.interimKind?.trim().orEmpty().ifEmpty { "prose" }
        val activeSeq = if (liveTurn.segmentSeq > 0L) {
            liveTurn.segmentSeq
        } else {
            (rawSegments.maxOfOrNull { it.seq } ?: 0L) + 1L
        }
        val finalizedSegments = if (activeText.isNotEmpty() && liveTurn.segmentSeq > 0L) {
            rawSegments.filterNot { it.seq == liveTurn.segmentSeq }
        } else if (activeText.isNotEmpty() && rawSegments.isNotEmpty()) {
            val last = rawSegments.last()
            if (last.kind == activeKind && last.text.trim() == activeText) rawSegments.dropLast(1) else rawSegments
        } else {
            rawSegments
        }
        val useOrder = finalizedSegments.any { it.order > 0L } ||
            rawSteps.any { it.order > 0L } ||
            liveTurn.interimOrder > 0L
        data class Entry(val item: LiveTimelineItem, val kindRank: Int, val seq: Long)
        val entries = mutableListOf<Entry>()
        for (seg in finalizedSegments) {
            entries.add(
                Entry(
                    item = LiveTimelineItem.Segment(
                        id = if (seg.seq > 0L) "seg_${seg.seq}" else "seg_${seg.order}_${seg.createdAt}",
                        seq = seg.seq,
                        kind = seg.kind.trim().ifEmpty { "prose" },
                        text = seg.text.trim(),
                        createdAt = seg.createdAt,
                        order = seg.order,
                        isActive = false,
                    ),
                    kindRank = 0,
                    seq = seg.seq,
                ),
            )
        }
        for (step in rawSteps) {
            entries.add(
                Entry(
                    item = LiveTimelineItem.ToolBurst(
                        id = "tools_${step.order}_${step.seq}",
                        steps = listOf(step),
                        chips = listOf(step.tool),
                        createdAt = step.createdAt,
                        order = step.order,
                    ),
                    kindRank = 1,
                    seq = step.seq,
                ),
            )
        }
        if (activeText.isNotEmpty()) {
            entries.add(
                Entry(
                    item = LiveTimelineItem.Segment(
                        id = if (activeSeq > 0L) "seg_$activeSeq" else "seg_active",
                        seq = activeSeq,
                        kind = activeKind,
                        text = activeText,
                        createdAt = liveTurn.startedAt,
                        order = liveTurn.interimOrder,
                        isActive = true,
                    ),
                    kindRank = 2,
                    seq = activeSeq,
                ),
            )
        }
        entries.sortWith { a, b ->
            if (useOrder) {
                val ao = a.item.order
                val bo = b.item.order
                if (ao > 0L && bo > 0L && ao != bo) return@sortWith ao.compareTo(bo)
            }
            if (a.item.createdAt != b.item.createdAt) return@sortWith a.item.createdAt.compareTo(b.item.createdAt)
            if (a.kindRank != b.kindRank) return@sortWith a.kindRank.compareTo(b.kindRank)
            a.seq.compareTo(b.seq)
        }
        // Merge adjacent tool bursts
        val out = mutableListOf<LiveTimelineItem>()
        for (e in entries) {
            val prev = out.lastOrNull()
            if (e.item is LiveTimelineItem.ToolBurst && prev is LiveTimelineItem.ToolBurst) {
                out[out.lastIndex] = prev.copy(
                    steps = prev.steps + e.item.steps,
                    chips = prev.chips + e.item.chips,
                )
            } else {
                out.add(e.item)
            }
        }
        return out
    }

    @Test
    fun liveTurnsTimelineAndSegmentNormalizationBenchmark() {
        val cleanSegments = (1..24).map { i ->
            LiveTurnSegment(
                seq = i.toLong(),
                kind = if (i % 3 == 0) "thought" else "prose",
                text = "Partial reply chunk $i",
                createdAt = 1_700_000_000_000L + i * 100L,
                order = i.toLong() * 2L,
            )
        }
        // Identity fast path when already clean & sorted
        assertSame(cleanSegments, normalizeLiveSegmentsFromStatus(cleanSegments))

        val steps = (1..12).map { i ->
            LiveTurnStep(
                seq = i.toLong(),
                kind = "tool",
                tool = if (i % 2 == 0) "read_file" else "bash",
                createdAt = 1_700_000_000_000L + i * 150L,
                order = i.toLong() * 2L + 1L,
            )
        }
        val liveTurn = LiveTurn(
            turnId = "t-1",
            startedAt = 1_700_000_010_000L,
            segments = cleanSegments,
            steps = steps,
            interimText = "Still thinking...",
            interimKind = "prose",
            interimOrder = 100L,
            segmentSeq = 25L,
        )
        assertEquals(legacyBuildLiveTurnTimeline(liveTurn), buildLiveTurnTimeline(liveTurn))

        val iters = 30_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iters) {
                    val norm = legacyNormalizeLiveSegments(cleanSegments)!!
                    acc += norm.size + legacyBuildLiveTurnTimeline(liveTurn).size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iters) {
                    val norm = normalizeLiveSegmentsFromStatus(cleanSegments)!!
                    acc += norm.size + buildLiveTurnTimeline(liveTurn).size
                }
                acc
            },
        )
        logBench("LiveTurns normalize + buildTimeline (30k ticks)", legNs, optNs)
    }

    // ---- 5. Zero-split URL/query parsers & fast percentDecode ----

    private fun legacyPercentDecode(input: String): String {
        if ('%' !in input) return input
        val out = ByteArrayOutputStream(input.length)
        var i = 0
        while (i < input.length) {
            val ch = input[i]
            if (ch == '%' && i + 2 < input.length) {
                val hi = Character.digit(input[i + 1], 16)
                val lo = Character.digit(input[i + 2], 16)
                if (hi >= 0 && lo >= 0) {
                    out.write((hi shl 4) or lo)
                    i += 3
                    continue
                }
            }
            val bytes = ch.toString().toByteArray(StandardCharsets.UTF_8)
            out.write(bytes)
            i += 1
        }
        return out.toString(StandardCharsets.UTF_8.name())
    }

    private fun legacyExtractRelativePath(loadedUrl: String): String? = runCatching {
        val uri = URI(loadedUrl)
        val rawPath = uri.rawPath.orEmpty().ifEmpty { "/" }
        val cleanQuery = uri.rawQuery
            ?.split('&')
            ?.filter { it.isNotEmpty() }
            ?.filterNot { it.startsWith("__pebble_ticket=") }
            ?.joinToString("&")
            .orEmpty()
        val fragment = uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { "#$it" }.orEmpty()
        buildString {
            append(rawPath)
            if (cleanQuery.isNotEmpty()) {
                append('?')
                append(cleanQuery)
            }
            append(fragment)
        }
    }.getOrNull()

    private fun legacyParseBrowserPortAndPath(tab: StageTab): Pair<Int, String> {
        val idParts = tab.id.split(':')
        val idPort = if (idParts.size >= 3) idParts.last().toIntOrNull() ?: 0 else 0
        return idPort to "/"
    }

    @Test
    fun urlParsersAndPercentDecodeParityAndBenchmark() {
        val encodedSamples = listOf(
            "plain_bot_id_123",
            "hello%20world%2Fdocs%2F%E4%B8%AD%E6%96%87.md",
            "http%3A%2F%2F192.168.1.42%3A8080%2F%3Ftoken%3Dabc%2520def",
            "bad%ZZescape%2",
        )
        for (s in encodedSamples) {
            assertEquals(legacyPercentDecode(s), DeepLinkRoute.percentDecode(s))
        }

        val deepLinks = listOf(
            "pebble://connect?link=https%3A%2F%2Fhub.example.com&token=secret123",
            "pebble://bot/coder-bot?panel=stage&taskId=task-42",
            "pebble://bot/reviewer",
        )
        for (dl in deepLinks) {
            assertNotNull(DeepLinkRoute.parse(dl))
        }
        assertEquals(
            "https://hub.example.com/connect?foo=1&bar=2",
            DeepLinkRoute.sanitizedConnectDisplayTarget("https://hub.example.com/connect?foo=1&token=xyz&bar=2"),
        )
        val cleanTarget = "https://hub.example.com/connect?foo=1&bar=2"
        assertSame(cleanTarget, DeepLinkRoute.sanitizedConnectDisplayTarget(cleanTarget))

        val proxyUrls = listOf(
            "http://127.0.0.1:41234/app/index.html?view=grid&__pebble_ticket=tok123&page=2#top",
            "http://127.0.0.1:41234/app/index.html?view=grid&page=2#top",
            "http://127.0.0.1:41234/?__pebble_ticket=only",
        )
        for (u in proxyUrls) {
            assertEquals(legacyExtractRelativePath(u), extractRelativePath(u))
        }
        assertEquals(
            "http://127.0.0.1:41234/next/page?a=1&__pebble_ticket=tok123#sec",
            replaceProxyUrlPath(proxyUrls[0], "/next/page?a=1#sec"),
        )

        val tab = StageTab(id = "browser:local:5173", kind = StageKind.BROWSER, rawKind = StageKind.BROWSER.raw, title = "Dev")
        assertEquals(legacyParseBrowserPortAndPath(tab), StageStateOps.parseBrowserPortAndPath(tab))

        val iters = 25_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iters) { idx ->
                    acc += legacyPercentDecode(encodedSamples[idx % encodedSamples.size]).length
                    acc += legacyExtractRelativePath(proxyUrls[idx % proxyUrls.size])?.length ?: 0
                    acc += legacyParseBrowserPortAndPath(tab).first
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iters) { idx ->
                    acc += DeepLinkRoute.percentDecode(encodedSamples[idx % encodedSamples.size]).length
                    acc += extractRelativePath(proxyUrls[idx % proxyUrls.size])?.length ?: 0
                    acc += StageStateOps.parseBrowserPortAndPath(tab).first
                }
                acc
            },
        )
        logBench("URL/query/percentDecode/tabPort parsers (25k ops)", legNs, optNs)
    }

    // ---- 6. Zero-split private LAN host & single-pass mesh invite address ordering ----

    private fun legacyIs172PrivateHost(host: String): Boolean {
        if (!host.startsWith("172.")) return false
        val octets = host.split('.')
        val second = octets.getOrNull(1)?.toIntOrNull() ?: return false
        return second in 16..31
    }

    private fun legacyOrderInviteAddrs(
        addrs: List<String>,
        onPureCellular: Boolean,
        hasRemoteFallback: Boolean,
    ): List<String> {
        val clean = addrs.map { it.trim() }.filter { it.isNotEmpty() }.distinct()
        val priv = clean.filter { isPrivateLanHost(it) }
        val pub = clean.filterNot { isPrivateLanHost(it) }
        return if (onPureCellular && hasRemoteFallback) pub + priv else priv + pub
    }

    @Test
    fun lanHostAndInviteOrderingParityAndBenchmark() {
        val hosts = listOf(
            "172.16.0.1",
            "172.31.255.254",
            "172.15.0.1",
            "172.32.0.1",
            "172.20.10.2",
            "192.168.1.5",
            "10.0.0.1",
            "hub.example.com",
        )
        for (h in hosts) {
            assertEquals("172 check mismatch for $h", legacyIs172PrivateHost(h), is172PrivateIpv4Host(h))
        }
        assertTrue(isPrivateLANHTTPAddress("http://172.24.1.10:8080"))
        assertTrue(isPrivateLANHTTPAddress("http://192.168.1.10:8080"))
        assertFalse(isPrivateLANHTTPAddress("https://hub.example.com"))
        assertTrue(hasDualPathMeshLink("mesh://node1@192.168.1.10:3789?relay=https://relay.example.com"))
        assertTrue(hasDualPathMeshLink("mesh://node1@192.168.1.10:3789?tailcat=tc123"))
        assertFalse(hasDualPathMeshLink("http://192.168.1.10:8080"))

        val inviteAddrs = listOf(
            " https://relay.example.com ",
            "http://192.168.1.42:8080",
            "http://172.20.10.2:8080",
            "http://192.168.1.42:8080",
            "",
            "https://edge.example.com",
            "http://10.0.0.8:8080",
            "http://mac-mini.local:8080",
        )
        assertEquals(
            legacyOrderInviteAddrs(inviteAddrs, onPureCellular = false, hasRemoteFallback = true),
            orderInviteAddrs(inviteAddrs, onPureCellular = false, hasRemoteFallback = true),
        )
        assertEquals(
            legacyOrderInviteAddrs(inviteAddrs, onPureCellular = true, hasRemoteFallback = true),
            orderInviteAddrs(inviteAddrs, onPureCellular = true, hasRemoteFallback = true),
        )

        val iters = 30_000
        val (legNs, optNs) = measureMedianPairNs(
            legacy = {
                var acc = 0L
                repeat(iters) { idx ->
                    acc += if (legacyIs172PrivateHost(hosts[idx % hosts.size])) 1L else 0L
                    acc += legacyOrderInviteAddrs(inviteAddrs, idx % 2 == 0, true).size
                }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(iters) { idx ->
                    acc += if (is172PrivateIpv4Host(hosts[idx % hosts.size])) 1L else 0L
                    acc += orderInviteAddrs(inviteAddrs, idx % 2 == 0, true).size
                }
                acc
            },
        )
        logBench("LAN host + mesh invite address ordering (30k ops)", legNs, optNs)
    }

    // ---- 7. Compose @Immutable model sanity check ----

    @Test
    fun newlyAnnotatedImmutableModelsValueEquality() {
        val group = BotGroup("g1", "Work", listOf("b1"))
        val entry = BotManualEntry.group("g1")
        val layout = BotListLayoutState(listOf("b1"), listOf(group), listOf(entry))
        assertEquals(layout, layout.copy())

        assertEquals(
            DesktopStreamMeta(1920.0, 1080.0, 0.0, 0.0, 960.0, 540.0),
            DesktopStreamMeta(1920.0, 1080.0, 0.0, 0.0, 960.0, 540.0),
        )
        assertEquals(
            DesktopV2FrameHeader(2, 1, 0, 1, 1, 0, 0L, 1L, 0L, 1920, 1080, 960, 540, 0, 0),
            DesktopV2FrameHeader(2, 1, 0, 1, 1, 0, 0L, 1L, 0L, 1920, 1080, 960, 540, 0, 0),
        )
        assertEquals(
            DesktopSessionSnapshot(DesktopSessionState.Streaming, DesktopTransportTier.V2_H264, 1L, "", "", 0L, 0, 0, 0, true),
            DesktopSessionSnapshot(DesktopSessionState.Streaming, DesktopTransportTier.V2_H264, 1L, "", "", 0L, 0, 0, 0, true),
        )
        assertEquals(BotStageState(), BotStageState())
        assertEquals(RevealedQueueState(emptyList(), false, false, 0), RevealedQueueState(emptyList(), false, false, 0))
        assertEquals(ChatSearchPosition(1, 3), ChatSearchPosition(1, 3))
        assertEquals(MarkdownMessageContext("assistant", "local"), MarkdownMessageContext("assistant", "local"))
        assertEquals(ResolvedWorkspaceLink.File("a.kt"), ResolvedWorkspaceLink.File("a.kt"))
        assertEquals(ParsedChatError("api", "502", "err", "raw", false), ParsedChatError("api", "502", "err", "raw", false))
        assertEquals(
            TaskRoutingDisplay("local_same_peer", "Local", false, false, "", "", "", "", ""),
            TaskRoutingDisplay("local_same_peer", "Local", false, false, "", "", "", "", ""),
        )
        assertEquals(SubBotHeaderSummary(1, 0), SubBotHeaderSummary(1, 0))
        assertEquals(RotationSummary("h", "d", 10, false), RotationSummary("h", "d", 10, false))
        assertEquals(BotRowLiveSummary("bash", null), BotRowLiveSummary("bash", null))
        assertEquals(DesktopDisplayInfo("d1"), DesktopDisplayInfo("d1"))
        assertEquals(DesktopDisplayMetrics(), DesktopDisplayMetrics())
        assertEquals(DesktopControlPermissions(), DesktopControlPermissions())
        assertEquals(RemoteDesktopFile("a.txt"), RemoteDesktopFile("a.txt"))
        assertNotNull(ChatSearchHit::class.java)
    }
}
