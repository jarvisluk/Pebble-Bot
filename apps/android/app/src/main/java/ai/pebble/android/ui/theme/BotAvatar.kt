package ai.pebble.android.ui.theme
import android.graphics.Bitmap; import android.graphics.Canvas as AndroidCanvas; import android.graphics.Color as AndroidColor; import android.graphics.Paint as AndroidPaint; import android.graphics.Path as AndroidPath; import android.graphics.RectF; import android.util.LruCache; import androidx.compose.animation.core.RepeatMode; import androidx.compose.animation.core.animateFloat; import androidx.compose.animation.core.infiniteRepeatable; import androidx.compose.animation.core.rememberInfiniteTransition; import androidx.compose.animation.core.tween; import androidx.compose.foundation.Canvas; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border; import androidx.compose.foundation.gestures.detectTapGestures; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableDoubleStateOf; import androidx.compose.runtime.mutableLongStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.setValue; import androidx.compose.runtime.withFrameNanos; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap; import androidx.compose.ui.graphics.graphicsLayer; import androidx.compose.ui.geometry.CornerRadius; import androidx.compose.ui.geometry.Offset; import androidx.compose.ui.geometry.Size; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.Path; import androidx.compose.ui.graphics.PathEffect; import androidx.compose.ui.graphics.StrokeCap; import androidx.compose.ui.graphics.StrokeJoin; import androidx.compose.ui.graphics.drawscope.DrawScope; import androidx.compose.ui.graphics.drawscope.Stroke; import androidx.compose.ui.graphics.drawscope.rotate; import androidx.compose.ui.graphics.drawscope.scale; import androidx.compose.ui.graphics.drawscope.translate; import androidx.compose.ui.input.pointer.pointerInput; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.unit.Dp; import androidx.compose.ui.unit.dp; import kotlinx.coroutines.delay; import kotlin.math.PI; import kotlin.math.abs; import kotlin.math.cos; import kotlin.math.exp; import kotlin.math.max; import kotlin.math.min; import kotlin.math.sin
private data class PebblePressFX(val sx: Double, val sy: Double, val dy: Double, val eye: Double)
private fun DrawScope.drawPebble(params: PebbleParams, bodyPath: Path, color: Color, eye: Color, t: Double, busy: Boolean, fx: PebblePressFX?, subBot: Boolean = false, mood: String = "") {
    val k = min(size.width, size.height) / 100f
    val drawBodyAndEyes: DrawScope.() -> Unit = {
        val frame = pebbleFrame(params, t, busy, fx?.let { PebbleGaze(eye = it.eye) }, subBot, mood); bodyPath.setPebbleOutline(frame.corners, k)
        rotate(degrees = frame.bodyRotDeg.toFloat(), pivot = Offset(50f * k, 50f * k)) { if (subBot) { drawPath(bodyPath, color = color.copy(alpha = if (busy) 0.22f else 0.15f)); val stroke = Stroke(width = 8f * k, cap = StrokeCap.Round, join = StrokeJoin.Round, pathEffect = if (busy) null else PathEffect.dashPathEffect(floatArrayOf(17f * k, 11f * k), 0f)); drawPath(bodyPath, color = color.copy(alpha = if (busy) 1f else 0.88f), style = stroke) } else { drawPath(bodyPath, color = color) } }
        val resolvedEye = if (subBot) color.copy(alpha = if (busy) 1f else 0.90f) else eye
        for (e in frame.eyes) { rotate(degrees = e.lean.toFloat(), pivot = Offset((e.cx * k).toFloat(), (e.cy * k).toFloat())) { drawRoundRect(color = resolvedEye, topLeft = Offset((e.x * k).toFloat(), (e.y * k).toFloat()), size = Size((e.width * k).toFloat(), (e.height * k).toFloat()), cornerRadius = CornerRadius((e.rx * k).toFloat(), (e.rx * k).toFloat())) } }
    }
    if (fx != null) { translate(left = 0f, top = (fx.dy * k).toFloat()) { scale(scaleX = fx.sx.toFloat(), scaleY = fx.sy.toFloat(), pivot = Offset(50f * k, 90f * k)) { drawBodyAndEyes() } } } else { drawBodyAndEyes() }
}
private fun DrawScope.drawWorkRing(color: Color, busyColor: Color, t: Double, mood: String, busy: Boolean, subBot: Boolean, subBotBusyCount: Int, subBotWaiting: Boolean, reduceMotion: Boolean) {
    val activeMood = mood.ifEmpty { if (busy) "think" else "" }
    val showMainRing = !subBot && (busy || mood == "wait")
    val showSubOnlyRing = !subBot && !showMainRing && subBotBusyCount > 0
    val showSubSelfRing = subBot && (busy || mood.isNotEmpty())
    if (!showMainRing && !showSubOnlyRing && !showSubSelfRing) return
    val k = min(size.width, size.height) / 100f
    val cx = 50f * k; val cy = 50f * k
    val baseR = (if (showSubSelfRing) 48f else 53f) * k
    val lw = 5.5f * k
    val ringColor = if (activeMood == "wait" || (showSubOnlyRing && subBotWaiting)) busyColor else color
    val stroke = Stroke(width = lw, cap = StrokeCap.Round)
    fun strokeArc(r: Float, startDeg: Float, sweepDeg: Float, alpha: Float) {
        drawArc(color = ringColor.copy(alpha = alpha), startAngle = startDeg - 90f, sweepAngle = sweepDeg, useCenter = false, topLeft = Offset(cx - r, cy - r), size = Size(r * 2f, r * 2f), style = stroke)
    }
    if (showSubOnlyRing) {
        if (subBotWaiting) {
            val ph = if (reduceMotion) 0.12 else (t / 1.9) % 1.0
            val hop = if (ph < 0.2) sin((ph / 0.2) * PI) else if (ph >= 0.24 && ph < 0.44) sin(((ph - 0.24) / 0.2) * PI) * 0.72 else 0.0
            drawCircle(color = ringColor.copy(alpha = (0.38 + 0.57 * hop).toFloat()), radius = baseR * (1f + 0.04f * hop.toFloat()), center = Offset(cx, cy), style = stroke)
        } else {
            val rot = if (reduceMotion) 0f else ((t * (360.0 / 4.2)) % 360.0).toFloat()
            val dashStroke = Stroke(width = lw, cap = StrokeCap.Round, pathEffect = PathEffect.dashPathEffect(floatArrayOf(16f * k, 14f * k), 0f))
            rotate(degrees = rot, pivot = Offset(cx, cy)) { drawCircle(color = ringColor.copy(alpha = 0.74f), radius = baseR, center = Offset(cx, cy), style = dashStroke) }
        }
        return
    }
    when (activeMood.ifEmpty { "think" }) {
        "think" -> {
            val deg = if (reduceMotion) 0f else ((t * (360.0 / 2.8)) % 360.0).toFloat()
            strokeArc(baseR, deg, 74f, 0.68f); strokeArc(baseR, deg + 180f, 74f, 0.68f)
        }
        "read" -> {
            drawCircle(color = ringColor.copy(alpha = 0.16f), radius = baseR, center = Offset(cx, cy), style = stroke)
            val deg = if (reduceMotion) 0f else ((t * (360.0 / 1.55)) % 360.0).toFloat()
            strokeArc(baseR, deg, 96f, 0.88f)
        }
        "write" -> {
            val deg = if (reduceMotion) 0f else ((t * (360.0 / 1.9)) % 360.0).toFloat()
            val op = if (reduceMotion) 0.84f else (0.56 + 0.34 * abs(sin(t * 3.3))).toFloat()
            strokeArc(baseR, deg, 58f, op); strokeArc(baseR, deg + 180f, 58f, op)
        }
        "run" -> {
            val deg = if (reduceMotion) 0f else ((t * (360.0 / 1.15)) % 360.0).toFloat()
            strokeArc(baseR, deg, 52f, 0.92f); strokeArc(baseR, deg + 120f, 52f, 0.92f); strokeArc(baseR, deg + 240f, 52f, 0.92f)
        }
        "reply" -> {
            val ph = if (reduceMotion) 0.3 else (t / 1.5) % 1.0
            drawCircle(color = ringColor.copy(alpha = (0.72 * (1.0 - ph)).toFloat()), radius = baseR * (0.94f + 0.19f * ph.toFloat()), center = Offset(cx, cy), style = stroke)
        }
        "wait" -> {
            val ph = if (reduceMotion) 0.12 else (t / 1.9) % 1.0
            val hop = if (ph < 0.2) sin((ph / 0.2) * PI) else if (ph >= 0.24 && ph < 0.44) sin(((ph - 0.24) / 0.2) * PI) * 0.72 else 0.0
            drawCircle(color = ringColor.copy(alpha = (0.38 + 0.57 * hop).toFloat()), radius = baseR * (1f + 0.04f * hop.toFloat()), center = Offset(cx, cy), style = stroke)
        }
        else -> {
            val deg = if (reduceMotion) 0f else ((t * (360.0 / 2.8)) % 360.0).toFloat()
            strokeArc(baseR, deg, 74f, 0.68f); strokeArc(baseR, deg + 180f, 74f, 0.68f)
        }
    }
}
@Composable fun BotAvatar(id: String, size: Dp, modifier: Modifier = Modifier, index: Int = -1, avatar: String? = null, color: String? = null, busy: Boolean = false, showBusyDot: Boolean = true, subBot: Boolean = false, interactive: Boolean = false, mood: String = "", subBotBusyCount: Int = 0, subBotWaiting: Boolean = false) { if (!busy && !interactive && !subBot && mood.isEmpty() && subBotBusyCount == 0) { val sizePx = with(LocalDensity.current) { size.roundToPx().coerceIn(24, 256) }; val bitmap = remember(id, index, avatar, color, sizePx) { renderBotAvatarImageBitmap(id = id, index = index, avatar = avatar, colorHex = color, sizePx = sizePx) }; Image(bitmap = bitmap, contentDescription = null, modifier = modifier.size(size)); return }; AnimatedBotAvatar(id = id, size = size, modifier = modifier, index = index, avatar = avatar, color = color, busy = busy, showBusyDot = showBusyDot, subBot = subBot, interactive = interactive, mood = mood, subBotBusyCount = subBotBusyCount, subBotWaiting = subBotWaiting) }
@Composable private fun AnimatedBotAvatar(id: String, size: Dp, modifier: Modifier, index: Int, avatar: String?, color: String?, busy: Boolean, showBusyDot: Boolean, subBot: Boolean, interactive: Boolean, mood: String, subBotBusyCount: Int, subBotWaiting: Boolean) {
    val p = LocalPalette.current; val isStarted = LocalIsLifecycleStarted.current; val reduceMotion = LocalReduceMotion.current; val blobColor = remember(id, index, color) { colorFromHex(botColorHex(id, index, color)) }; val seed = remember(id, avatar) { resolvePebbleSeed(id, avatar) }; val params = remember(seed) { pebbleParams(seed) }; val bodyPath = remember { Path() }; var startNanos by remember { mutableLongStateOf(0L) }; val elapsedSecState = remember { mutableDoubleStateOf(0.0) }; var pressDown by remember { mutableStateOf(false) }; var pressActive by remember { mutableStateOf(false) }; var pressT0 by remember { mutableDoubleStateOf(0.0) }; var pressT1 by remember { mutableDoubleStateOf(0.0) }; val moving = busy || mood.isNotEmpty() || subBotBusyCount > 0; val shouldAnimate = isStarted && (pressActive || (moving && !reduceMotion))
    LaunchedEffect(shouldAnimate, pressActive) { if (!shouldAnimate) { elapsedSecState.doubleValue = 0.0; startNanos = 0L; return@LaunchedEffect }; var lastTickNanos = 0L; val minIntervalNs = if (pressActive) 16_000_000L else 50_000_000L; while (true) { withFrameNanos { frameNanos -> if (startNanos == 0L) startNanos = frameNanos; if (frameNanos - lastTickNanos >= minIntervalNs) { lastTickNanos = frameNanos; elapsedSecState.doubleValue = (frameNanos - startNanos) / 1_000_000_000.0 } } } }
    LaunchedEffect(pressDown, pressActive) { if (!pressDown && pressActive) { delay(1500); if (!pressDown) pressActive = false } }
    val tapModifier = if (interactive) {
        Modifier.pointerInput(Unit) {
            detectTapGestures(
                onPress = { pressDown = true; pressT0 = elapsedSecState.doubleValue; pressActive = true; tryAwaitRelease(); pressDown = false; pressT1 = elapsedSecState.doubleValue },
            )
        }
    } else { Modifier }
    Box(modifier = modifier .size(size) .then(tapModifier)) {
        Canvas(modifier = Modifier.matchParentSize()) { val t = elapsedSecState.doubleValue; val fx: PebblePressFX? = if (pressActive) { val d = if (pressDown) min(1.0, max(0.0, (t - pressT0) / 0.08)) else 0.0; val r = if (pressDown) 0.0 else max(0.0, t - pressT1); if (!pressDown && r > 1.4) { null } else { val b = if (pressDown) 0.0 else exp(-5.0 * r) * sin(r * 22.0); val hop = if (!pressDown && r < 0.32) sin((r / 0.32) * PI) else 0.0; val eye = if (pressDown) 0.0 else if (r < 0.14) r / 0.14 else 1.0; PebblePressFX(sx = 1.0 + 0.08 * d - 0.07 * b, sy = 1.0 - 0.10 * d + 0.09 * b, dy = -5.0 * hop, eye = eye) } } else null; drawWorkRing(color = blobColor, busyColor = p.busy, t = t, mood = mood, busy = busy, subBot = subBot, subBotBusyCount = subBotBusyCount, subBotWaiting = subBotWaiting, reduceMotion = reduceMotion || !isStarted); drawPebble(params = params, bodyPath = bodyPath, color = blobColor, eye = p.eye, t = t, busy = busy, fx = fx, subBot = subBot, mood = mood) }
        if (!subBot && subBotBusyCount > 0) {
            val satSize = max(16f, size.value * 0.48f).dp
            val satColor = if (subBotWaiting) p.busy else blobColor
            Canvas(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .size(satSize)
                    .graphicsLayer {
                        val t = elapsedSecState.doubleValue
                        val dy = if (!isStarted || reduceMotion) 0f else if (subBotWaiting) {
                            val ph = (t / 1.9) % 1.0
                            val hop = if (ph < 0.2) sin((ph / 0.2) * PI) else if (ph >= 0.24 && ph < 0.44) sin(((ph - 0.24) / 0.2) * PI) * 0.72 else 0.0
                            (-3.2 * hop).toFloat()
                        } else {
                            (-2.2 * (0.5 - 0.5 * cos(t * PI / 0.75))).toFloat()
                        }
                        translationX = 3.dp.toPx()
                        translationY = (3f + dy).dp.toPx()
                    },
            ) {
                val s = min(this.size.width, this.size.height) / 36f
                if (subBotBusyCount > 1) {
                    drawRoundRect(color = p.page, topLeft = Offset(10f * s, 3f * s), size = Size(20f * s, 20f * s), cornerRadius = CornerRadius(8.5f * s, 8.5f * s))
                    drawRoundRect(color = satColor.copy(alpha = 0.65f), topLeft = Offset(10f * s, 3f * s), size = Size(20f * s, 20f * s), cornerRadius = CornerRadius(8.5f * s, 8.5f * s), style = Stroke(width = 2.6f * s))
                }
                drawRoundRect(color = p.page, topLeft = Offset(4f * s, 9f * s), size = Size(24f * s, 24f * s), cornerRadius = CornerRadius(10f * s, 10f * s))
                drawRoundRect(color = satColor.copy(alpha = 0.22f), topLeft = Offset(6f * s, 11f * s), size = Size(20f * s, 20f * s), cornerRadius = CornerRadius(8.5f * s, 8.5f * s))
                drawRoundRect(color = satColor, topLeft = Offset(6f * s, 11f * s), size = Size(20f * s, 20f * s), cornerRadius = CornerRadius(8.5f * s, 8.5f * s), style = Stroke(width = 3.2f * s))
                drawCircle(color = satColor, radius = 1.7f * s, center = Offset(13.2f * s, 20.5f * s))
                drawCircle(color = satColor, radius = 1.7f * s, center = Offset(19.2f * s, 20.5f * s))
            }
        } else if ((busy || mood == "wait") && showBusyDot && !subBot) { val dotSize = max(9f, (size.value * 0.24f)).dp; val dotAlphaState = if (isStarted && !reduceMotion) { val inf = rememberInfiniteTransition(label = "busyDot"); inf.animateFloat(initialValue = 1f, targetValue = 0.55f, animationSpec = infiniteRepeatable(animation = tween(600), repeatMode = RepeatMode.Reverse), label = "busyPulse") } else { null }; Box(modifier = Modifier .align(Alignment.BottomEnd) .size(dotSize) .graphicsLayer { alpha = dotAlphaState?.value ?: 1f } .background(p.busy, CircleShape) .border(2.dp, p.page, CircleShape)) }
    }
}
private val botAvatarBitmapCache = LruCache<String, Bitmap>(64); private val botAvatarImageBitmapCache = LruCache<String, ImageBitmap>(64)
private fun renderBotAvatarImageBitmap(id: String, index: Int = -1, avatar: String? = null, colorHex: String? = null, sizePx: Int = 128): ImageBitmap { val resolvedHex = botColorHex(id, index, colorHex); val seed = resolvePebbleSeed(id, avatar); val key = "$seed|$resolvedHex|$sizePx"; botAvatarImageBitmapCache.get(key)?.let { return it }; val img = renderBotAvatarBitmap(id = id, index = index, avatar = avatar, colorHex = colorHex, sizePx = sizePx).asImageBitmap(); botAvatarImageBitmapCache.put(key, img); return img }
internal fun renderBotAvatarBitmap(id: String, index: Int = -1, avatar: String? = null, colorHex: String? = null, sizePx: Int = 128): Bitmap { val resolvedHex = botColorHex(id, index, colorHex); val seed = resolvePebbleSeed(id, avatar); val key = "$seed|$resolvedHex|$sizePx"; botAvatarBitmapCache.get(key)?.let { return it }; val bmp = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888); drawStaticPebble(canvas = AndroidCanvas(bmp), dim = sizePx.toFloat(), seed = seed, bodyColor = AndroidColor.parseColor(resolvedHex), eyeColor = AndroidColor.parseColor(PEBBLE_EYE_HEX)); botAvatarBitmapCache.put(key, bmp); return bmp }
private const val PEBBLE_EYE_HEX = "#1c1917"
internal fun drawStaticPebble(canvas: AndroidCanvas, dim: Float, seed: String, bodyColor: Int, eyeColor: Int) { val k = dim / 100f; val frame = pebbleFrame(pebbleParams(seed), 0.0, false); val paint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply { style = AndroidPaint.Style.FILL; color = bodyColor }; canvas.save(); canvas.rotate(frame.bodyRotDeg.toFloat(), 50f * k, 50f * k); canvas.drawPath(AndroidPath().apply { setPebbleOutline(frame.corners, k) }, paint); canvas.restore(); paint.color = eyeColor; val rect = RectF(); for (e in frame.eyes) { canvas.save(); canvas.rotate(e.lean.toFloat(), (e.cx * k).toFloat(), (e.cy * k).toFloat()); rect.set((e.x * k).toFloat(), (e.y * k).toFloat(), ((e.x + e.width) * k).toFloat(), ((e.y + e.height) * k).toFloat()); canvas.drawRoundRect(rect, (e.rx * k).toFloat(), (e.rx * k).toFloat(), paint); canvas.restore() } }
internal fun renderPebbleBrandBitmap(sizePx: Int = 128): Bitmap {
    val key = "__pebble_brand__|$sizePx"
    botAvatarBitmapCache.get(key)?.let { return it }
    val bmp = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888); val canvas = AndroidCanvas(bmp); val k = sizePx / 100f
    val bodyPath = AndroidPath().apply { moveTo(85.73f * k, 56.25f * k); quadTo(85.43f * k, 83.23f * k, 56.79f * k, 83.63f * k); lineTo(42.47f * k, 83.83f * k); quadTo(13.82f * k, 84.23f * k, 14.47f * k, 57.25f * k); lineTo(14.79f * k, 43.76f * k); quadTo(15.44f * k, 16.77f * k, 43.73f * k, 16.37f * k); lineTo(57.88f * k, 16.17f * k); quadTo(86.18f * k, 15.77f * k, 85.88f * k, 42.75f * k); close() }
    val bodyPaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply { color = AndroidColor.parseColor(PEBBLE_COLOR_HEX); style = AndroidPaint.Style.FILL }
    canvas.save(); canvas.scale(1.12f, 1.12f, 50f * k, 50f * k); canvas.save(); canvas.rotate(-8f, 50f * k, 50f * k); canvas.drawPath(bodyPath, bodyPaint); canvas.restore()
    val eyePaint = AndroidPaint(AndroidPaint.ANTI_ALIAS_FLAG).apply { color = AndroidColor.parseColor(PEBBLE_EYE_HEX); style = AndroidPaint.Style.FILL }
    for (cx in floatArrayOf(45f, 64f)) { canvas.save(); canvas.rotate(-14f, cx * k, 46f * k); val rect = RectF((cx - 5.0f) * k, (46f - 9.5f) * k, (cx + 5.0f) * k, (46f + 9.5f) * k); canvas.drawRoundRect(rect, 5.0f * k, 5.0f * k, eyePaint); canvas.restore() }
    canvas.restore(); botAvatarBitmapCache.put(key, bmp); return bmp
}
