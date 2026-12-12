package ai.pebble.android.notify

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.graphics.RectF
import android.util.LruCache
import ai.pebble.android.ui.theme.botColorHex
import ai.pebble.android.ui.theme.fnv1a
import ai.pebble.android.ui.theme.mixHex
import ai.pebble.android.ui.theme.normalizeBotAvatar
import ai.pebble.android.ui.theme.resolvePebbleSeed
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.min
import kotlin.math.sin

internal object BotNotificationAvatar {
    private class Mulberry32(private var a: UInt) {
        fun next(): Double {
            a += 0x6d2b79f5u
            var t = a
            t = (t xor (t shr 15)) * (t or 1u)
            t = t xor (t + ((t xor (t shr 7)) * (t or 61u)))
            val out = t xor (t shr 14)
            return out.toDouble() / 4294967296.0
        }
    }

    private data class Vert(val s: Double, val d: Double, val p: Double)

    private data class Params(
        val n: Int,
        val verts: List<Vert>,
        val rot0: Double,
        val tilt: Double,
        val sx: Double,
        val corner: Double,
        val side: Double,
        val lookEvery: Double,
        val lookOff: Double,
        val lookSeed: UInt,
        val bob: Double,
    )

    private val bitmapCache = LruCache<String, Bitmap>(32)

    private fun lerp(a: Double, b: Double, t: Double): Double = a + (b - a) * t

    private fun buildParams(seed: String): Params {
        val key = seed.ifEmpty { "?" }
        val r = Mulberry32(fnv1a(key))
        val q = r.next()
        val n = when {
            q < 0.6 -> 4
            q < 0.85 -> 5
            else -> 6
        }
        val verts = List(n) {
            Vert(
                s = 0.86 + r.next() * 0.24,
                d = (r.next() - 0.5) * 0.35,
                p = r.next() * 6.28,
            )
        }
        r.next()
        val sign = if (r.next() < 0.5) -1.0 else 1.0
        val tilt = sign * lerp(6.0, 12.0, r.next()) / 57.3
        r.next()
        val sx = lerp(0.95, 1.08, r.next())
        val corner = lerp(0.36, 0.44, r.next())
        r.next() // breath
        r.next() // blinkEvery
        r.next() // blinkOff
        val lookEvery = 2.2 + r.next() * 3.0
        val lookOff = r.next() * 10.0
        val bob = r.next() * 6.28
        return Params(
            n = n,
            verts = verts,
            rot0 = PI / 2.0 - PI / n.toDouble(),
            tilt = tilt,
            sx = sx,
            corner = corner,
            side = -sign,
            lookEvery = lookEvery,
            lookOff = lookOff,
            lookSeed = fnv1a("$key#l"),
            bob = bob,
        )
    }

    fun render(
        botId: String,
        avatar: String? = null,
        color: String? = null,
        index: Int = -1,
        sizePx: Int = 192,
    ): Bitmap? {
        val cleanId = botId.trim()
        if (cleanId.isEmpty()) return null
        val dim = sizePx.coerceIn(64, 512)
        val hex = botColorHex(cleanId, index, color)
        val normAvatar = normalizeBotAvatar(avatar)
        val cacheKey = "$cleanId|$normAvatar|$hex|$dim"
        bitmapCache.get(cacheKey)?.let { if (!it.isRecycled) return it }

        return runCatching {
            val bmp = Bitmap.createBitmap(dim, dim, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bmp)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }

            // Soft circular glaze backing matching Apple's notification avatar style.
            val bgHex = mixHex(hex, "#ffffff", 0.16)
            paint.color = Color.parseColor(bgHex)
            val half = dim / 2f
            canvas.drawCircle(half, half, half, paint)

            val innerScale = 0.78f
            val inset = dim * (1f - innerScale) / 2f
            canvas.save()
            canvas.translate(inset, inset)
            drawPebble(
                canvas = canvas,
                paint = paint,
                canvasDim = dim * innerScale,
                params = buildParams(resolvePebbleSeed(cleanId, normAvatar)),
                blobColor = Color.parseColor(hex),
                eyeColor = Color.parseColor("#1c1917"),
            )
            canvas.restore()

            bitmapCache.put(cacheKey, bmp)
            bmp
        }.getOrNull()
    }

    private fun drawPebble(
        canvas: Canvas,
        paint: Paint,
        canvasDim: Float,
        params: Params,
        blobColor: Int,
        eyeColor: Int,
    ) {
        val k = canvasDim / 100.0
        val circ = when (params.n) {
            3 -> 54.0
            4 -> 49.0
            5 -> 46.0
            else -> 45.0
        }
        val bobY = sin(params.bob) * 0.6
        val asym = 0.35

        val rawX = DoubleArray(params.n)
        val rawY = DoubleArray(params.n)
        var minX = Double.POSITIVE_INFINITY
        var maxX = Double.NEGATIVE_INFINITY
        var minY = Double.POSITIVE_INFINITY
        var maxY = Double.NEGATIVE_INFINITY
        for (i in 0 until params.n) {
            val v = params.verts[i]
            val a = params.rot0 + (i.toDouble() / params.n.toDouble()) * PI * 2.0 + v.d * asym * 0.5
            val rr = circ * (1.0 + (v.s - 1.0) * asym)
            val px = cos(a) * rr * params.sx
            val py = sin(a) * rr / params.sx
            if (px < minX) minX = px
            if (px > maxX) maxX = px
            if (py < minY) minY = py
            if (py > maxY) maxY = py
            rawX[i] = px
            rawY[i] = py
        }
        val ox = 50.0 - (minX + maxX) / 2.0
        val oy = 50.0 + bobY - (minY + maxY) / 2.0
        val ptX = FloatArray(params.n)
        val ptY = FloatArray(params.n)
        for (i in 0 until params.n) {
            ptX[i] = ((rawX[i] + ox) * k).toFloat()
            ptY[i] = ((rawY[i] + oy) * k).toFloat()
        }

        val c = min(0.5, params.corner).toFloat()
        val bodyPath = Path()
        for (i in 0 until params.n) {
            val prevIdx = (i - 1 + params.n) % params.n
            val nextIdx = (i + 1) % params.n
            val cx = ptX[i]
            val cy = ptY[i]
            val p1x = cx + (ptX[prevIdx] - cx) * c
            val p1y = cy + (ptY[prevIdx] - cy) * c
            val p2x = cx + (ptX[nextIdx] - cx) * c
            val p2y = cy + (ptY[nextIdx] - cy) * c
            if (i == 0) bodyPath.moveTo(p1x, p1y) else bodyPath.lineTo(p1x, p1y)
            bodyPath.quadTo(cx, cy, p2x, p2y)
        }
        bodyPath.close()

        val bodyRotDeg = (params.tilt * 57.3 + sin(params.bob) * 1.5).toFloat()
        canvas.save()
        canvas.rotate(bodyRotDeg, (50.0 * k).toFloat(), (50.0 * k).toFloat())
        paint.color = blobColor
        canvas.drawPath(bodyPath, paint)
        canvas.restore()

        val seg = params.lookOff / params.lookEvery
        val idx = floor(seg).toInt()
        val f = seg - idx.toDouble()
        fun targetX(i: Int): Double {
            val seed = params.lookSeed xor ((i + 1).toUInt() * 2654435761u)
            val q = Mulberry32(seed)
            val r1 = q.next()
            val r2 = q.next()
            return params.side * (3.0 + r1 * 6.0) - (if (r2 < 0.2) params.side * 8.0 else 0.0)
        }
        fun targetY(i: Int): Double {
            val seed = params.lookSeed xor ((i + 1).toUInt() * 2654435761u)
            val q = Mulberry32(seed)
            q.next()
            q.next()
            val r3 = q.next()
            return -2.0 + r3 * 4.0
        }
        val e = if (f < 0.85) 0.0 else (1.0 - cos((f - 0.85) / 0.15 * PI)) / 2.0
        val lx = lerp(targetX(idx), targetX(idx + 1), e)
        val ly = lerp(targetY(idx), targetY(idx + 1), e)

        val ew = 5.0
        val eh = 9.5
        val gap = 19.0
        val leanDeg = (-params.side * 14.0).toFloat()
        val ex = 50.0 + lx
        val ey = 47.0 + bobY + ly
        val rx = (min(ew, eh) * k).toFloat()

        paint.color = eyeColor
        val rect = RectF()
        for (eyeIdx in 0..1) {
            val cx = if (eyeIdx == 0) ex - gap / 2.0 else ex + gap / 2.0
            canvas.save()
            canvas.rotate(leanDeg, (cx * k).toFloat(), (ey * k).toFloat())
            rect.set(
                ((cx - ew) * k).toFloat(),
                ((ey - eh) * k).toFloat(),
                ((cx + ew) * k).toFloat(),
                ((ey + eh) * k).toFloat(),
            )
            canvas.drawRoundRect(rect, rx, rx, paint)
            canvas.restore()
        }
    }
}
