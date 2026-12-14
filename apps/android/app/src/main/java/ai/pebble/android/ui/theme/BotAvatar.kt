package ai.pebble.android.ui.theme

import android.graphics.Bitmap
import android.graphics.Canvas as AndroidCanvas
import android.graphics.Color as AndroidColor
import android.graphics.Paint as AndroidPaint
import android.graphics.Path as AndroidPath
import android.graphics.RectF
import android.util.LruCache
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableDoubleStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.exp
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sin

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

private data class PebbleVert(val s: Double, val d: Double, val p: Double)

private data class PebbleParams(
    val n: Int,
    val verts: List<PebbleVert>,
    val rot0: Double,
    val tilt: Double,
    val sx: Double,
    val corner: Double,
    val side: Double,
    val breath: Double,
    val blinkEvery: Double,
    val blinkOff: Double,
    val lookEvery: Double,
    val lookOff: Double,
    val lookSeed: UInt,
    val bob: Double,
)

private data class PebblePressFX(val sx: Double, val sy: Double, val dy: Double, val eye: Double)

private val pebbleParamsCache = LruCache<String, PebbleParams>(256)

private class PebbleDrawScratch(n: Int) {
    val rawX = DoubleArray(n)
    val rawY = DoubleArray(n)
    val ptX = FloatArray(n)
    val ptY = FloatArray(n)
    val bodyPath = Path()
}

private fun pebbleLerp(a: Double, b: Double, t: Double) = a + (b - a) * t

private fun buildPebbleParams(id: String): PebbleParams {
    val key = id.ifEmpty { "?" }
    pebbleParamsCache.get(key)?.let { return it }
    val r = Mulberry32(fnv1a(key))
    val q = r.next()
    val n = when {
        q < 0.6 -> 4
        q < 0.85 -> 5
        else -> 6
    }
    val verts = List(n) {
        PebbleVert(
            s = 0.86 + r.next() * 0.24,
            d = (r.next() - 0.5) * 0.35,
            p = r.next() * 6.28,
        )
    }
    r.next()
    val sign = if (r.next() < 0.5) -1.0 else 1.0
    val tilt = sign * pebbleLerp(6.0, 12.0, r.next()) / 57.3
    r.next()
    val built = PebbleParams(
        n = n,
        verts = verts,
        rot0 = PI / 2.0 - PI / n.toDouble(),
        tilt = tilt,
        sx = pebbleLerp(0.95, 1.08, r.next()),
        corner = pebbleLerp(0.36, 0.44, r.next()),
        side = -sign,
        breath = 0.5 + r.next() * 0.4,
        blinkEvery = 2.8 + r.next() * 3.5,
        blinkOff = r.next() * 10.0,
        lookEvery = 2.2 + r.next() * 3.0,
        lookOff = r.next() * 10.0,
        lookSeed = fnv1a("$key#l"),
        bob = r.next() * 6.28,
    )
    pebbleParamsCache.put(key, built)
    return built
}

private fun DrawScope.drawPebble(
    params: PebbleParams,
    scratch: PebbleDrawScratch,
    color: Color,
    eye: Color,
    t: Double,
    busy: Boolean,
    fx: PebblePressFX?,
    subBot: Boolean = false,
) {
    val k = min(size.width, size.height) / 100f
    val drawBodyAndEyes: DrawScope.() -> Unit = {
        val circ = when (params.n) {
            3 -> 54.0
            4 -> 49.0
            5 -> 46.0
            else -> 45.0
        }
        val breathe = 1.0 + 0.018 * sin(t * params.breath * PI * (if (busy) 2.6 else 1.0))
        val bobY = sin(t * 1.2 + params.bob) * (if (busy) 1.2 else 0.6)
        val asym = 0.35
        val scale = if (subBot) 0.84 else 1.0

        var minX = Double.POSITIVE_INFINITY
        var maxX = Double.NEGATIVE_INFINITY
        var minY = Double.POSITIVE_INFINITY
        var maxY = Double.NEGATIVE_INFINITY
        for (i in 0 until params.n) {
            val v = params.verts[i]
            val a = params.rot0 + (i.toDouble() / params.n.toDouble()) * PI * 2.0 + v.d * asym * 0.5
            val rr = circ * scale * (1.0 + (v.s - 1.0) * asym) * breathe
            val px = cos(a) * rr * params.sx
            val py = sin(a) * rr / params.sx
            minX = min(minX, px); maxX = max(maxX, px)
            minY = min(minY, py); maxY = max(maxY, py)
            scratch.rawX[i] = px
            scratch.rawY[i] = py
        }
        val ox = 50.0 - (minX + maxX) / 2.0
        val oy = 50.0 + bobY - (minY + maxY) / 2.0
        for (i in 0 until params.n) {
            scratch.ptX[i] = ((scratch.rawX[i] + ox) * k).toFloat()
            scratch.ptY[i] = ((scratch.rawY[i] + oy) * k).toFloat()
        }

        val c = min(0.5, if (subBot) max(0.4, params.corner) else params.corner).toFloat()
        val bodyPath = scratch.bodyPath
        bodyPath.reset()
        for (i in 0 until params.n) {
            val prevIdx = (i - 1 + params.n) % params.n
            val nextIdx = (i + 1) % params.n
            val cx = scratch.ptX[i]
            val cy = scratch.ptY[i]
            val p1x = cx + (scratch.ptX[prevIdx] - cx) * c
            val p1y = cy + (scratch.ptY[prevIdx] - cy) * c
            val p2x = cx + (scratch.ptX[nextIdx] - cx) * c
            val p2y = cy + (scratch.ptY[nextIdx] - cy) * c
            if (i == 0) bodyPath.moveTo(p1x, p1y) else bodyPath.lineTo(p1x, p1y)
            bodyPath.quadraticTo(cx, cy, p2x, p2y)
        }
        bodyPath.close()

        val bodyRotDeg = (params.tilt * 57.3 + sin(t * 0.6 + params.bob) * (if (busy) 3.0 else 1.5)).toFloat()
        rotate(degrees = bodyRotDeg, pivot = Offset(50f * k, 50f * k)) {
            if (subBot) {
                drawPath(bodyPath, color = color.copy(alpha = if (busy) 0.22f else 0.15f))
                val stroke = Stroke(
                    width = 8f * k,
                    cap = StrokeCap.Round,
                    join = StrokeJoin.Round,
                    pathEffect = if (busy) null else PathEffect.dashPathEffect(floatArrayOf(17f * k, 11f * k), 0f),
                )
                drawPath(bodyPath, color = color.copy(alpha = if (busy) 1f else 0.88f), style = stroke)
            } else {
                drawPath(bodyPath, color = color)
            }
        }

        val bp = ((t + params.blinkOff) % params.blinkEvery) / params.blinkEvery
        val blink = if (bp > 0.965) max(0.12, abs(cos((bp - 0.965) / 0.035 * PI))) else 1.0

        val lx: Double
        val ly: Double
        if (busy) {
            lx = sin(t * 4.5) * 7.0
            ly = -1.0
        } else {
            val seg = (t + params.lookOff) / params.lookEvery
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
                q.next(); q.next()
                val r3 = q.next()
                return -2.0 + r3 * 4.0
            }
            val e = if (f < 0.85) 0.0 else (1.0 - cos((f - 0.85) / 0.15 * PI)) / 2.0
            lx = pebbleLerp(targetX(idx), targetX(idx + 1), e)
            ly = pebbleLerp(targetY(idx), targetY(idx + 1), e)
        }

        val lxEff = if (subBot) lx * 0.85 else lx
        val lyEff = if (subBot) ly * 0.85 else ly
        val ew = if (subBot) 4.4 else 5.0
        val eh = (if (subBot) 7.6 else 9.5) * max(0.12, blink * (fx?.eye ?: 1.0))
        val gap = if (subBot) 17.6 else 19.0
        val lean = (-params.side * (if (subBot) 10.0 else 14.0)).toFloat()
        val ex = 50.0 + lxEff
        val ey = (if (subBot) 48.5 else 47.0) + bobY + lyEff
        val rx = min(ew, eh)
        val resolvedEye = if (subBot) color.copy(alpha = if (busy) 1f else 0.90f) else eye

        for (eyeIdx in 0..1) {
            val cx = if (eyeIdx == 0) ex - gap / 2.0 else ex + gap / 2.0
            val pivot = Offset((cx * k).toFloat(), (ey * k).toFloat())
            rotate(degrees = lean, pivot = pivot) {
                drawRoundRect(
                    color = resolvedEye,
                    topLeft = Offset(((cx - ew) * k).toFloat(), ((ey - eh) * k).toFloat()),
                    size = Size((ew * 2.0 * k).toFloat(), (eh * 2.0 * k).toFloat()),
                    cornerRadius = CornerRadius((rx * k).toFloat(), (rx * k).toFloat()),
                )
            }
        }
    }

    if (fx != null) {
        translate(left = 0f, top = (fx.dy * k).toFloat()) {
            scale(
                scaleX = fx.sx.toFloat(),
                scaleY = fx.sy.toFloat(),
                pivot = Offset(50f * k, 90f * k),
            ) {
                drawBodyAndEyes()
            }
        }
    } else {
        drawBodyAndEyes()
    }
}

@Composable
fun BotAvatar(
    id: String,
    size: Dp,
    modifier: Modifier = Modifier,
    index: Int = -1,
    avatar: String? = null,
    color: String? = null,
    busy: Boolean = false,
    showBusyDot: Boolean = true,
    subBot: Boolean = false,
    interactive: Boolean = false,
) {
    if (!busy && !interactive && !subBot) {
        val sizePx = with(LocalDensity.current) { size.roundToPx().coerceIn(24, 256) }
        val bitmap = remember(id, index, avatar, color, sizePx) {
            renderBotAvatarImageBitmap(
                id = id,
                index = index,
                avatar = avatar,
                colorHex = color,
                sizePx = sizePx,
            )
        }
        Image(
            bitmap = bitmap,
            contentDescription = null,
            modifier = modifier.size(size),
        )
        return
    }

    AnimatedBotAvatar(
        id = id,
        size = size,
        modifier = modifier,
        index = index,
        avatar = avatar,
        color = color,
        busy = busy,
        showBusyDot = showBusyDot,
        subBot = subBot,
        interactive = interactive,
    )
}

@Composable
private fun AnimatedBotAvatar(
    id: String,
    size: Dp,
    modifier: Modifier,
    index: Int,
    avatar: String?,
    color: String?,
    busy: Boolean,
    showBusyDot: Boolean,
    subBot: Boolean,
    interactive: Boolean,
) {
    val p = LocalPalette.current
    val isStarted = LocalIsLifecycleStarted.current
    val reduceMotion = LocalReduceMotion.current

    val blobColor = remember(id, index, color) { colorFromHex(botColorHex(id, index, color)) }
    val seed = remember(id, avatar) { resolvePebbleSeed(id, avatar) }
    val params = remember(seed) { buildPebbleParams(seed) }
    val scratch = remember(params.n) { PebbleDrawScratch(params.n) }

    var startNanos by remember { mutableLongStateOf(0L) }
    val elapsedSecState = remember { mutableDoubleStateOf(0.0) }
    var pressDown by remember { mutableStateOf(false) }
    var pressActive by remember { mutableStateOf(false) }
    var pressT0 by remember { mutableDoubleStateOf(0.0) }
    var pressT1 by remember { mutableDoubleStateOf(0.0) }

    val shouldAnimate = isStarted && (pressActive || (busy && !reduceMotion))

    LaunchedEffect(shouldAnimate, pressActive) {
        if (!shouldAnimate) {
            elapsedSecState.doubleValue = 0.0
            startNanos = 0L
            return@LaunchedEffect
        }
        var lastTickNanos = 0L
        val minIntervalNs = if (pressActive) 16_000_000L else 50_000_000L
        while (true) {
            withFrameNanos { frameNanos ->
                if (startNanos == 0L) startNanos = frameNanos
                if (frameNanos - lastTickNanos >= minIntervalNs) {
                    lastTickNanos = frameNanos
                    elapsedSecState.doubleValue = (frameNanos - startNanos) / 1_000_000_000.0
                }
            }
        }
    }

    LaunchedEffect(pressDown, pressActive) {
        if (!pressDown && pressActive) {
            delay(1500)
            if (!pressDown) pressActive = false
        }
    }

    val tapModifier = if (interactive) {
        Modifier.pointerInput(Unit) {
            detectTapGestures(
                onPress = {
                    pressDown = true
                    pressT0 = elapsedSecState.doubleValue
                    pressActive = true
                    tryAwaitRelease()
                    pressDown = false
                    pressT1 = elapsedSecState.doubleValue
                },
            )
        }
    } else {
        Modifier
    }

    Box(
        modifier = modifier
            .size(size)
            .then(tapModifier),
    ) {
        Canvas(modifier = Modifier.matchParentSize()) {
            val t = elapsedSecState.doubleValue
            val fx: PebblePressFX? = if (pressActive) {
                val d = if (pressDown) min(1.0, max(0.0, (t - pressT0) / 0.08)) else 0.0
                val r = if (pressDown) 0.0 else max(0.0, t - pressT1)
                if (!pressDown && r > 1.4) {
                    null
                } else {
                    val b = if (pressDown) 0.0 else exp(-5.0 * r) * sin(r * 22.0)
                    val hop = if (!pressDown && r < 0.32) sin((r / 0.32) * PI) else 0.0
                    val eye = if (pressDown) 0.0 else if (r < 0.14) r / 0.14 else 1.0
                    PebblePressFX(
                        sx = 1.0 + 0.08 * d - 0.07 * b,
                        sy = 1.0 - 0.10 * d + 0.09 * b,
                        dy = -5.0 * hop,
                        eye = eye,
                    )
                }
            } else null
            drawPebble(
                params = params,
                scratch = scratch,
                color = blobColor,
                eye = p.eye,
                t = t,
                busy = busy,
                fx = fx,
                subBot = subBot,
            )
        }
        if (busy && showBusyDot && !subBot) {
            val dotSize = max(9f, (size.value * 0.24f)).dp
            val dotAlphaState = if (isStarted && !reduceMotion) {
                val inf = rememberInfiniteTransition(label = "busyDot")
                inf.animateFloat(
                    initialValue = 1f,
                    targetValue = 0.55f,
                    animationSpec = infiniteRepeatable(
                        animation = tween(600),
                        repeatMode = RepeatMode.Reverse,
                    ),
                    label = "busyPulse",
                )
            } else {
                null
            }
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .size(dotSize)
                    .graphicsLayer { alpha = dotAlphaState?.value ?: 1f }
                    .background(p.busy, CircleShape)
                    .border(2.dp, p.page, CircleShape),
            )
        }
    }
}

private val botAvatarBitmapCache = LruCache<String, Bitmap>(64)
private val botAvatarImageBitmapCache = LruCache<String, ImageBitmap>(64)

private fun renderBotAvatarImageBitmap(
    id: String,
    index: Int = -1,
    avatar: String? = null,
    colorHex: String? = null,
    sizePx: Int = 128,
): ImageBitmap {
    val resolvedHex = botColorHex(id, index, colorHex)
    val seed = resolvePebbleSeed(id, avatar)
    val key = "$seed|$resolvedHex|$sizePx"
    botAvatarImageBitmapCache.get(key)?.let { return it }
    val img = renderBotAvatarBitmap(
        id = id,
        index = index,
        avatar = avatar,
        colorHex = colorHex,
        sizePx = sizePx,
    ).asImageBitmap()
    botAvatarImageBitmapCache.put(key, img)
    return img
}

internal fun renderBotAvatarBitmap(
    id: String,
    index: Int = -1,
    avatar: String? = null,
    colorHex: String? = null,
    sizePx: Int = 128,
): Bitmap {
    val resolvedHex = botColorHex(id, index, colorHex)
    val seed = resolvePebbleSeed(id, avatar)
    val key = "$seed|$resolvedHex|$sizePx"
    botAvatarBitmapCache.get(key)?.let { return it }

    val params = buildPebbleParams(seed)
    val bmp = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888)
    val canvas = AndroidCanvas(bmp)
    val k = sizePx / 100f

    val circ = when (params.n) {
        3 -> 54.0
        4 -> 49.0
        5 -> 46.0
        else -> 45.0
    }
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
        minX = min(minX, px); maxX = max(maxX, px)
        minY = min(minY, py); maxY = max(maxY, py)
        rawX[i] = px
        rawY[i] = py
    }
    val ox = 50.0 - (minX + maxX) / 2.0
    val oy = 50.0 - (minY + maxY) / 2.0
    val ptX = FloatArray(params.n) { ((rawX[it] + ox) * k).toFloat() }
    val ptY = FloatArray(params.n) { ((rawY[it] + oy) * k).toFloat() }

    val c = min(0.5, params.corner).toFloat()
    val bodyPath = AndroidPath()
    for (i in 0 until params.n) {
        val prev = (i - 1 + params.n) % params.n
        val next = (i + 1) % params.n
        val cx = ptX[i]
        val cy = ptY[i]
        val p1x = cx + (ptX[prev] - cx) * c
        val p1y = cy + (ptY[prev] - cy) * c
        val p2x = cx + (ptX[next] - cx) * c
        val p2y = cy + (ptY[next] - cy) * c
        if (i == 0) bodyPath.moveTo(p1x, p1y) else bodyPath.lineTo(p1x, p1y)
        bodyPath.quadTo(cx, cy, p2x, p2y)
    }
    bodyPath.close()

    val bodyPaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply {
        color = AndroidColor.parseColor(resolvedHex)
        style = AndroidPaint.Style.FILL
    }
    canvas.save()
    canvas.rotate((params.tilt * 57.3).toFloat(), 50f * k, 50f * k)
    canvas.drawPath(bodyPath, bodyPaint)
    canvas.restore()

    val lookQ = Mulberry32(params.lookSeed xor 2654435761u)
    val r1 = lookQ.next()
    val r2 = lookQ.next()
    val r3 = lookQ.next()
    val lx = params.side * (3.0 + r1 * 5.0) - (if (r2 < 0.2) params.side * 6.5 else 0.0)
    val ly = -1.5 + r3 * 3.0

    val ew = 5.0
    val eh = 9.5
    val gap = 19.0
    val lean = (-params.side * 14.0).toFloat()
    val ex = 50.0 + lx
    val ey = 47.0 + ly
    val rx = (ew * k).toFloat()
    val eyePaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply {
        color = AndroidColor.parseColor("#1c1917")
        style = AndroidPaint.Style.FILL
    }
    for (eyeIdx in 0..1) {
        val cx = if (eyeIdx == 0) ex - gap / 2.0 else ex + gap / 2.0
        canvas.save()
        canvas.rotate(lean, (cx * k).toFloat(), (ey * k).toFloat())
        val rect = RectF(
            ((cx - ew) * k).toFloat(),
            ((ey - eh) * k).toFloat(),
            ((cx + ew) * k).toFloat(),
            ((ey + eh) * k).toFloat(),
        )
        canvas.drawRoundRect(rect, rx, rx, eyePaint)
        canvas.restore()
    }

    botAvatarBitmapCache.put(key, bmp)
    return bmp
}

internal fun renderPebbleBrandBitmap(sizePx: Int = 128): Bitmap {
    val key = "__pebble_brand__|$sizePx"
    botAvatarBitmapCache.get(key)?.let { return it }

    val bmp = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888)
    val canvas = AndroidCanvas(bmp)
    val k = sizePx / 100f

    val bodyPath = AndroidPath().apply {
        moveTo(85.73f * k, 56.25f * k)
        quadTo(85.43f * k, 83.23f * k, 56.79f * k, 83.63f * k)
        lineTo(42.47f * k, 83.83f * k)
        quadTo(13.82f * k, 84.23f * k, 14.47f * k, 57.25f * k)
        lineTo(14.79f * k, 43.76f * k)
        quadTo(15.44f * k, 16.77f * k, 43.73f * k, 16.37f * k)
        lineTo(57.88f * k, 16.17f * k)
        quadTo(86.18f * k, 15.77f * k, 85.88f * k, 42.75f * k)
        close()
    }
    val bodyPaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply {
        color = AndroidColor.parseColor(PEBBLE_COLOR_HEX)
        style = AndroidPaint.Style.FILL
    }
    canvas.save()
    canvas.scale(1.12f, 1.12f, 50f * k, 50f * k)
    canvas.save()
    canvas.rotate(-8f, 50f * k, 50f * k)
    canvas.drawPath(bodyPath, bodyPaint)
    canvas.restore()

    val eyePaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply {
        color = AndroidColor.parseColor("#1c1917")
        style = AndroidPaint.Style.FILL
    }
    for (cx in floatArrayOf(45f, 64f)) {
        canvas.save()
        canvas.rotate(-14f, cx * k, 46f * k)
        val rect = RectF(
            (cx - 5.0f) * k,
            (46f - 9.5f) * k,
            (cx + 5.0f) * k,
            (46f + 9.5f) * k,
        )
        canvas.drawRoundRect(rect, 5.0f * k, 5.0f * k, eyePaint)
        canvas.restore()
    }
    canvas.restore()

    botAvatarBitmapCache.put(key, bmp)
    return bmp
}
