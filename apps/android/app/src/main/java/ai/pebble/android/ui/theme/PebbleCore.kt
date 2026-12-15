package ai.pebble.android.ui.theme

import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sin
import kotlin.math.sqrt
import kotlin.random.Random

val PebbleLegacySeeds: Map<String, String> = mapOf(
    "pebble-1" to "pebble-v6",
    "pebble-2" to "pebble-v1",
    "pebble-3" to "pebble-v30",
    "pebble-4" to "pebble-v11",
    "pebble-5" to "pebble-v21",
    "pebble-6" to "pebble-v17",
    "pebble-7" to "pebble-v15",
)

private val pebbleLegacyAliases = mapOf(
    "squircle" to "pebble-1",
    "cat" to "pebble-2",
    "bear" to "pebble-3",
    "cloud" to "pebble-4",
    "ghost" to "pebble-5",
    "star" to "pebble-6",
    "sprout" to "pebble-7",
)

private val pebbleCustomAvatar = Regex("^pebble:[a-z0-9]{4,24}$")
private const val PEBBLE_TOKEN_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789"

fun normalizePebbleAvatar(avatar: String?): String {
    val s = avatar.orEmpty().trim().lowercase()
    if (s.isEmpty() || s == "blob") return ""
    pebbleLegacyAliases[s]?.let { return it }
    if (s in PebbleLegacySeeds || pebbleCustomAvatar.matches(s)) return s
    return ""
}

fun resolvePebbleSeed(id: String, avatar: String?): String {
    val kind = normalizePebbleAvatar(avatar)
    if (kind.isEmpty()) return id.ifEmpty { "?" }
    return PebbleLegacySeeds[kind] ?: kind
}

fun randomPebbleAvatar(random: () -> Double = { Random.nextDouble() }): String {
    val n = PEBBLE_TOKEN_CHARS.length
    val token = StringBuilder(8)
    repeat(8) { token.append(PEBBLE_TOKEN_CHARS[floor(random() * n).toInt() % n]) }
    return "pebble:$token"
}

fun pebbleHash(s: String): UInt {
    var h = 2166136261u
    var i = 0
    while (i < s.length) {
        val cp = s.codePointAt(i)
        h = (h xor cp.toUInt()) * 16777619u
        i += Character.charCount(cp)
    }
    return h
}

class PebbleRandom(seed: UInt) {
    private var a = seed

    fun next(): Double {
        a += 0x6d2b79f5u
        var t = a
        t = (t xor (t shr 15)) * (t or 1u)
        t = t xor (t + (t xor (t shr 7)) * (t or 61u))
        return (t xor (t shr 14)).toDouble() / 4294967296.0
    }
}

object PebbleShape {
    const val RADIAL_JITTER = 0.7
    const val ANGLE_JITTER = 0.45
    const val MAX_ASPECT = 1.25
    const val AREA = 4223.0
    const val CURVE_STEPS = 16

    fun radius(n: Int): Double = when (n) {
        4 -> 49.0
        5 -> 46.0
        else -> 45.0
    }
}

class PebbleParams(
    val n: Int,
    val outline: List<DoubleArray>,
    val corner: Double,
    val tilt: Double,
    val side: Double,
    val breath: Double,
    val blinkEvery: Double,
    val blinkOff: Double,
    val lookEvery: Double,
    val lookOff: Double,
    val lookSeed: UInt,
    val bob: Double,
)

data class PebbleGaze(val k: Double = 0.0, val gx: Double = 0.0, val gy: Double = 0.0, val eye: Double = 1.0)

class PebbleEye(
    val x: Double,
    val y: Double,
    val width: Double,
    val height: Double,
    val rx: Double,
    val cx: Double,
    val cy: Double,
    val lean: Double,
)

class PebbleFrame(
    val corners: List<DoubleArray>,
    val bodyRotDeg: Double,
    val eyes: List<PebbleEye>,
)

private fun pebbleLerp(a: Double, b: Double, t: Double) = a + (b - a) * t

private fun pickSides(q: Double): Int = when {
    q < 0.6 -> 4
    q < 0.85 -> 5
    else -> 6
}

private fun smoothCorner(n: Int, corner: Double): Double = when (n) {
    5 -> corner + (0.5 - corner) * 0.6
    6 -> 0.5
    else -> corner
}

private fun cornersOf(xs: DoubleArray, ys: DoubleArray, c: Double): List<DoubleArray> {
    val n = xs.size
    return List(n) { i ->
        val p = (i - 1 + n) % n
        val q = (i + 1) % n
        doubleArrayOf(
            xs[i] + (xs[p] - xs[i]) * c,
            ys[i] + (ys[p] - ys[i]) * c,
            xs[i],
            ys[i],
            xs[i] + (xs[q] - xs[i]) * c,
            ys[i] + (ys[q] - ys[i]) * c,
        )
    }
}

private fun curvePoints(xs: DoubleArray, ys: DoubleArray, c: Double): Pair<DoubleArray, DoubleArray> {
    val steps = PebbleShape.CURVE_STEPS
    val corners = cornersOf(xs, ys, c)
    val px = DoubleArray(corners.size * steps)
    val py = DoubleArray(corners.size * steps)
    var j = 0
    for (cr in corners) {
        for (k in 0 until steps) {
            val t = k.toDouble() / steps
            val u = 1 - t
            px[j] = u * u * cr[0] + 2 * u * t * cr[2] + t * t * cr[4]
            py[j] = u * u * cr[1] + 2 * u * t * cr[3] + t * t * cr[5]
            j++
        }
    }
    return px to py
}

private fun baseOutline(n: Int, s: DoubleArray, d: DoubleArray, rot0: Double, sx: Double, corner: Double): List<DoubleArray> {
    val xs = DoubleArray(n)
    val ys = DoubleArray(n)
    for (i in 0 until n) {
        val a = rot0 + (i.toDouble() / n) * PI * 2 + d[i] * PebbleShape.ANGLE_JITTER
        val r = PebbleShape.radius(n) * (1 + (s[i] - 1) * PebbleShape.RADIAL_JITTER)
        xs[i] = cos(a) * r * sx
        ys[i] = (sin(a) * r) / sx
    }
    val (px, py) = curvePoints(xs, ys, corner)
    val w = px.max() - px.min()
    val h = py.max() - py.min()
    val limit = PebbleShape.MAX_ASPECT
    if (w > h * limit) {
        val k = (h * limit) / w
        for (i in 0 until n) xs[i] *= k
    } else if (h > w * limit) {
        val k = (w * limit) / h
        for (i in 0 until n) ys[i] *= k
    }
    val (mx, my) = curvePoints(xs, ys, corner)
    var area = 0.0
    var cx = 0.0
    var cy = 0.0
    for (i in mx.indices) {
        val j = (i + 1) % mx.size
        val cr = mx[i] * my[j] - mx[j] * my[i]
        area += cr
        cx += (mx[i] + mx[j]) * cr
        cy += (my[i] + my[j]) * cr
    }
    val mcx = cx / (3 * area)
    val mcy = cy / (3 * area)
    val k = sqrt(PebbleShape.AREA / abs(area / 2))
    return List(n) { doubleArrayOf((xs[it] - mcx) * k, (ys[it] - mcy) * k) }
}

private val pebbleParamsCache = HashMap<String, PebbleParams>()

fun pebbleParams(id: String): PebbleParams {
    val key = id.ifEmpty { "?" }
    synchronized(pebbleParamsCache) { pebbleParamsCache[key]?.let { return it } }
    val r = PebbleRandom(pebbleHash(key))
    val n = pickSides(r.next())
    val s = DoubleArray(n)
    val d = DoubleArray(n)
    for (i in 0 until n) {
        s[i] = 0.86 + r.next() * 0.24
        d[i] = (r.next() - 0.5) * 0.35
        r.next()
    }
    r.next()
    val sign = if (r.next() < 0.5) -1.0 else 1.0
    val tilt = (sign * pebbleLerp(6.0, 12.0, r.next())) / 57.3
    r.next()
    val rot0 = PI / 2 - PI / n
    val sx = pebbleLerp(0.92, 1.1, r.next())
    val corner = smoothCorner(n, pebbleLerp(0.34, 0.45, r.next()))
    val outline = baseOutline(n, s, d, rot0, sx, corner)
    val params = PebbleParams(
        n = n,
        outline = outline,
        corner = corner,
        tilt = tilt,
        side = -sign,
        breath = 0.5 + r.next() * 0.4,
        blinkEvery = 2.8 + r.next() * 3.5,
        blinkOff = r.next() * 10,
        lookEvery = 2.2 + r.next() * 3,
        lookOff = r.next() * 10,
        lookSeed = pebbleHash("$key#l"),
        bob = r.next() * 6.28,
    )
    synchronized(pebbleParamsCache) {
        if (pebbleParamsCache.size > 256) pebbleParamsCache.clear()
        pebbleParamsCache[key] = params
    }
    return params
}

val PebbleMoods: List<String> = listOf("think", "read", "write", "run", "reply", "wait")

private val pebbleMoodToolWords = listOf(
    "write" to listOf("edit", "write", "patch", "replace", "insert", "create", "apply", "notebook", "rename", "move", "delete", "remove"),
    "run" to listOf("bash", "shell", "exec", "command", "terminal", "run", "process", "script", "test", "build", "install"),
    "read" to listOf("read", "view", "cat", "open", "grep", "search", "find", "glob", "list", "ls", "fetch", "web", "browse", "get", "query", "lookup", "inspect", "scan"),
)

fun pebbleMoodFor(tool: String?, interimKind: String?, waiting: Boolean): String {
    if (waiting) return "wait"
    if (interimKind == "prose") return "reply"
    val name = tool.orEmpty().lowercase()
    if (name.isEmpty()) return "think"
    for ((mood, words) in pebbleMoodToolWords) {
        if (words.any { name.contains(it) }) return mood
    }
    return "run"
}

private class PebblePose(val lx: Double, val ly: Double, val bob: Double, val rot: Double, val eye: Double)

private fun moodPose(p: PebbleParams, t: Double, mood: String): PebblePose? = when (mood) {
    "think" -> PebblePose(p.side * 5 + sin(t * 0.8) * 1.5, -4.5 + sin(t * 1.1) * 0.6, sin(t * 1.2 + p.bob) * 0.6, sin(t * 0.7) * 4, 0.92)
    "read" -> {
        val ph = (t / 1.6) % 1
        val line = floor(t / 1.6) % 3
        val lx = if (ph < 0.82) pebbleLerp(-6.0, 6.0, ph / 0.82) else pebbleLerp(6.0, -6.0, (ph - 0.82) / 0.18)
        PebblePose(lx, 1 + line * 1.4, sin(t * 1.2 + p.bob) * 0.4, sin(t * 0.6 + p.bob) * 1.5, 0.95)
    }
    "write" -> PebblePose(sin(t * 2.4) * 2.5, 4.2, -abs(sin(t * 6.5)) * 0.9, sin(t * 6.5) * 1.2, 0.82)
    "run" -> PebblePose(sin(t * 2.2) * 3, -1.5, -abs(sin(t * 5.2)) * 2.6, sin(t * 5.2) * 2.5, 0.78)
    "reply" -> PebblePose(sin(t * 1.3) * 1.5, sin(t * 3.2) * 1.2 - 0.5, sin(t * 3.2) * 0.8, sin(t * 1.6) * 2, 1.0)
    "wait" -> {
        val ph = (t / 2.2) % 1
        val hop = if (ph < 0.22) sin((ph / 0.22) * PI) else 0.0
        PebblePose(0.0, -1 - hop * 1.5, -hop * 3.2, sin(t * 0.6 + p.bob) * 1.5, 1.08)
    }
    else -> null
}

private fun lookTarget(p: PebbleParams, i: Int): Pair<Double, Double> {
    val q = PebbleRandom(p.lookSeed xor ((i + 1).toUInt() * 2654435761u))
    val r1 = q.next()
    val r2 = q.next()
    val r3 = q.next()
    return (p.side * (3 + r1 * 6) - (if (r2 < 0.2) p.side * 8 else 0.0)) to (-2 + r3 * 4)
}

private val pebbleNoGaze = PebbleGaze()

fun pebbleFrame(
    p: PebbleParams,
    t: Double,
    busy: Boolean,
    gaze: PebbleGaze? = null,
    subBot: Boolean = false,
    mood: String = "",
): PebbleFrame {
    val g = gaze ?: pebbleNoGaze
    val pose = if (mood.isNotEmpty()) moodPose(p, t, mood) else null
    val breathe = 1 + 0.018 * sin(t * p.breath * PI * (if (busy || pose != null) 2.6 else 1.0))
    val bobY = pose?.bob ?: (sin(t * 1.2 + p.bob) * (if (busy) 1.2 else 0.6))
    val scale = (if (subBot) 0.84 else 1.0) * breathe
    val xs = DoubleArray(p.n) { 50 + p.outline[it][0] * scale }
    val ys = DoubleArray(p.n) { 50 + bobY + p.outline[it][1] * scale }
    val c = if (subBot) min(0.5, max(0.4, p.corner)) else p.corner

    val bp = ((t + p.blinkOff) % p.blinkEvery) / p.blinkEvery
    val blink = if (t > 0 && bp > 0.965) max(0.12, abs(cos(((bp - 0.965) / 0.035) * PI))) else 1.0

    var lx: Double
    var ly: Double
    if (pose != null) {
        lx = pose.lx
        ly = pose.ly
    } else if (busy) {
        lx = sin(t * 4.5) * 7
        ly = -1.0
    } else {
        val seg = (t + p.lookOff) / p.lookEvery
        val k = floor(seg)
        val f = seg - k
        val a = lookTarget(p, k.toInt())
        val b = lookTarget(p, k.toInt() + 1)
        val e = if (f < 0.85) 0.0 else (1 - cos(((f - 0.85) / 0.15) * PI)) / 2
        lx = pebbleLerp(a.first, b.first, e)
        ly = pebbleLerp(a.second, b.second, e)
    }
    lx = pebbleLerp(lx, g.gx, g.k) * (if (subBot) 0.85 else 1.0)
    ly = pebbleLerp(ly, g.gy, g.k) * (if (subBot) 0.85 else 1.0)

    val w = if (subBot) 4.4 else 5.0
    val h = (if (subBot) 7.6 else 9.5) * max(0.12, blink * g.eye * (pose?.eye ?: 1.0)) * (1 + 0.08 * g.k)
    val gap = if (subBot) 17.6 else 19.0
    val lean = -p.side * (if (subBot) 10.0 else 14.0) * (1 - g.k)
    val ex = 50 + lx
    val ey = (if (subBot) 48.5 else 47.0) + bobY + ly
    fun eye(cx: Double) = PebbleEye(cx - w, ey - h, w * 2, h * 2, min(w, h), cx, ey, lean)
    return PebbleFrame(
        corners = cornersOf(xs, ys, c),
        bodyRotDeg = p.tilt * 57.3 + (pose?.rot ?: (sin(t * 0.6 + p.bob) * (if (busy) 3.0 else 1.5))),
        eyes = listOf(eye(ex - gap / 2), eye(ex + gap / 2)),
    )
}
