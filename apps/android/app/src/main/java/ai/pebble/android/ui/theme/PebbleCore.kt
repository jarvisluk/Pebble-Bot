// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/ui/PebbleCore.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-avatar.sh to update.

package ai.pebble.android.ui.theme
import kotlin.math.PI; import kotlin.math.abs; import kotlin.math.cos; import kotlin.math.exp; import kotlin.math.floor; import kotlin.math.max; import kotlin.math.min; import kotlin.math.pow; import kotlin.math.sin; import kotlin.math.sqrt; import kotlin.random.Random; val PebbleLegacySeeds: Map<String, String> = mapOf("pebble-1" to "pebble-v6", "pebble-2" to "pebble-v37", "pebble-3" to "pebble-v30", "pebble-4" to "pebble-v11", "pebble-5" to "pebble-v21", "pebble-6" to "pebble-v17", "pebble-7" to "pebble-v15"); private val pebbleLegacyAliases = mapOf("squircle" to "pebble-1", "cat" to "pebble-2", "bear" to "pebble-3", "cloud" to "pebble-4", "ghost" to "pebble-5", "star" to "pebble-6", "sprout" to "pebble-7"); private val pebbleCustomAvatar = Regex("^pebble:[a-z0-9]{4,24}$"); private const val PEBBLE_TOKEN_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789"
fun normalizePebbleAvatar(avatar: String?): String { val s = avatar.orEmpty().trim().lowercase(); if (s.isEmpty() || s == "blob") return ""; pebbleLegacyAliases[s]?.let { return it }; if (s in PebbleLegacySeeds || pebbleCustomAvatar.matches(s)) return s; return "" }
fun resolvePebbleSeed(id: String, avatar: String?): String { val kind = normalizePebbleAvatar(avatar); if (kind.isEmpty()) return id.ifEmpty { "?" }; return PebbleLegacySeeds[kind] ?: kind }
fun randomPebbleAvatar(random: () -> Double = { Random.nextDouble() }): String { val n = PEBBLE_TOKEN_CHARS.length; val token = StringBuilder(8); repeat(8) { token.append(PEBBLE_TOKEN_CHARS[floor(random() * n).toInt() % n]) }; return "pebble:$token" }
fun pebbleHash(s: String): UInt { var h = 2166136261u; var i = 0; while (i < s.length) { val cp = s.codePointAt(i); h = (h xor cp.toUInt()) * 16777619u; i += Character.charCount(cp) }; return h }
class PebbleRandom(seed: UInt) {
    private var a = seed
    fun next(): Double { a += 0x6d2b79f5u; var t = a; t = (t xor (t shr 15)) * (t or 1u); t = t xor (t + (t xor (t shr 7)) * (t or 61u)); return (t xor (t shr 14)).toDouble() / 4294967296.0 }
}
object PebbleShape {
    const val RADIAL_JITTER = 0.7; const val ANGLE_JITTER = 0.45; const val MAX_ASPECT = 1.25; const val AREA = 4223.0; const val CURVE_STEPS = 16
    fun radius(n: Int): Double = when (n) {
        4 -> 49.0
        5 -> 46.0
        else -> 45.0
    }
}
class PebbleParams(val n: Int, val outline: List<DoubleArray>, val corner: Double, val tilt: Double, val side: Double, val breath: Double, val blinkEvery: Double, val blinkOff: Double, val lookEvery: Double, val lookOff: Double, val lookSeed: UInt, val bob: Double)
data class PebbleGaze(val k: Double = 0.0, val gx: Double = 0.0, val gy: Double = 0.0, val eye: Double = 1.0)
class PebbleEye(val x: Double, val y: Double, val width: Double, val height: Double, val rx: Double, val cx: Double, val cy: Double, val lean: Double)
class PebbleFrame(val corners: List<DoubleArray>, val bodyRotDeg: Double, val eyes: List<PebbleEye>)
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
private fun cornersOf(xs: DoubleArray, ys: DoubleArray, c: Double): List<DoubleArray> { val n = xs.size; return List(n) { i -> val p = (i - 1 + n) % n; val q = (i + 1) % n; doubleArrayOf(xs[i] + (xs[p] - xs[i]) * c, ys[i] + (ys[p] - ys[i]) * c, xs[i], ys[i], xs[i] + (xs[q] - xs[i]) * c, ys[i] + (ys[q] - ys[i]) * c) } }
private fun curvePoints(xs: DoubleArray, ys: DoubleArray, c: Double): Pair<DoubleArray, DoubleArray> {
    val steps = PebbleShape.CURVE_STEPS; val corners = cornersOf(xs, ys, c); val px = DoubleArray(corners.size * steps); val py = DoubleArray(corners.size * steps); var j = 0
    for (cr in corners) {
        for (k in 0 until steps) {
            val t = k.toDouble() / steps; val u = 1 - t
            px[j] = u * u * cr[0] + 2 * u * t * cr[2] + t * t * cr[4]
            py[j] = u * u * cr[1] + 2 * u * t * cr[3] + t * t * cr[5]
            j++
        }
    }
    return px to py
}
private fun baseOutline(n: Int, s: DoubleArray, d: DoubleArray, rot0: Double, sx: Double, corner: Double): List<DoubleArray> {
    val xs = DoubleArray(n); val ys = DoubleArray(n)
    for (i in 0 until n) { val a = rot0 + (i.toDouble() / n) * PI * 2 + d[i] * PebbleShape.ANGLE_JITTER; val r = PebbleShape.radius(n) * (1 + (s[i] - 1) * PebbleShape.RADIAL_JITTER); xs[i] = cos(a) * r * sx; ys[i] = (sin(a) * r) / sx }
    val (px, py) = curvePoints(xs, ys, corner); val w = px.max() - px.min(); val h = py.max() - py.min(); val limit = PebbleShape.MAX_ASPECT
    if (w > h * limit) { val k = (h * limit) / w; for (i in 0 until n) xs[i] *= k } else if (h > w * limit) { val k = (w * limit) / h; for (i in 0 until n) ys[i] *= k }
    val (mx, my) = curvePoints(xs, ys, corner); var area = 0.0; var cx = 0.0; var cy = 0.0
    for (i in mx.indices) { val j = (i + 1) % mx.size; val cr = mx[i] * my[j] - mx[j] * my[i]; area += cr; cx += (mx[i] + mx[j]) * cr; cy += (my[i] + my[j]) * cr }
    val mcx = cx / (3 * area); val mcy = cy / (3 * area); val k = sqrt(PebbleShape.AREA / abs(area / 2)); return List(n) { doubleArrayOf((xs[it] - mcx) * k, (ys[it] - mcy) * k) }
}
private val pebbleParamsCache = HashMap<String, PebbleParams>()
fun pebbleParams(id: String): PebbleParams {
    val key = id.ifEmpty { "?" }
    synchronized(pebbleParamsCache) { pebbleParamsCache[key]?.let { return it } }
    val r = PebbleRandom(pebbleHash(key)); val n = pickSides(r.next()); val s = DoubleArray(n); val d = DoubleArray(n)
    for (i in 0 until n) { s[i] = 0.86 + r.next() * 0.24; d[i] = (r.next() - 0.5) * 0.35; r.next() }
    r.next(); val sign = if (r.next() < 0.5) -1.0 else 1.0; val tilt = (sign * pebbleLerp(6.0, 12.0, r.next())) / 57.3; r.next(); val rot0 = PI / 2 - PI / n; val sx = pebbleLerp(0.92, 1.1, r.next()); val corner = smoothCorner(n, pebbleLerp(0.34, 0.45, r.next())); val outline = baseOutline(n, s, d, rot0, sx, corner); val params = PebbleParams(n = n, outline = outline, corner = corner, tilt = tilt, side = -sign, breath = 0.5 + r.next() * 0.4, blinkEvery = 2.8 + r.next() * 3.5, blinkOff = r.next() * 10, lookEvery = 2.2 + r.next() * 3, lookOff = r.next() * 10, lookSeed = pebbleHash("$key#l"), bob = r.next() * 6.28)
    synchronized(pebbleParamsCache) { if (pebbleParamsCache.size > 256) pebbleParamsCache.clear(); pebbleParamsCache[key] = params }
    return params
}
val PebbleMoods: List<String> = listOf("think", "read", "write", "run", "reply", "wait"); private val pebbleMoodToolWords = listOf("write" to listOf("edit", "write", "patch", "replace", "insert", "create", "apply", "notebook", "rename", "move", "delete", "remove"), "run" to listOf("bash", "shell", "exec", "command", "terminal", "run", "process", "script", "test", "build", "install"), "read" to listOf("read", "view", "cat", "open", "grep", "search", "find", "glob", "list", "ls", "fetch", "web", "browse", "get", "query", "lookup", "inspect", "scan"))
fun pebbleMoodFor(tool: String?, interimKind: String?, waiting: Boolean): String { if (waiting) return "wait"; if (interimKind == "prose") return "reply"; val name = tool.orEmpty().lowercase(); if (name.isEmpty()) return "think"; for ((mood, words) in pebbleMoodToolWords) { if (words.any { name.contains(it) }) return mood }; return "run" }
private fun pebbleClamp(v: Double, lo: Double, hi: Double) = max(lo, min(hi, v))
private fun pebbleSmoothstep(t: Double): Double { val x = pebbleClamp(t, 0.0, 1.0); return x * x * (3.0 - 2.0 * x) }
private class PebblePose(val tx: Double, val ty: Double, val rot: Double, val sx: Double, val sy: Double, val lx: Double, val ly: Double, val eyeL: Double, val eyeR: Double, val eyeLDy: Double, val eyeRDy: Double, val eyeLeanExtra: Double, val deformKind: Int, val deformA: Double, val deformB: Double)
private fun moodPose(p: PebbleParams, t: Double, mood: String): PebblePose? = when (mood) {
    "think" -> {
        val ph = t * 1.15; val sway = sin(ph); val lift = sin(ph * 0.7 + 0.8)
        PebblePose(sway * 1.1, -0.9 + lift * 1.4, p.side * (5.2 + sway * 3.2), 1 - 0.035 * lift, 1 + 0.035 * lift, p.side * (6.2 + sway * 1.6), -6.0 + sin(ph * 1.3) * 0.8, 0.82, 0.94, -1.1, 0.7, p.side * -4, 1, ph, lift)
    }
    "read" -> {
        val lineDur = 1.35; val u = (t % lineDur) / lineDur; val lineIdx = floor(t / lineDur).toInt() % 3
        val scanX: Double; val returnPulse: Double
        if (u < 0.76) {
            val pr = u / 0.76; scanX = pebbleLerp(-8.2, 8.2, pr + 0.06 * sin(pr * PI * 2)); returnPulse = 0.0
        } else {
            val pr = pebbleSmoothstep((u - 0.76) / 0.24); scanX = pebbleLerp(8.2, -8.2, pr); returnPulse = sin(pr * PI)
        }
        val eyeS = (1 - 0.55 * returnPulse) * 0.92
        PebblePose(scanX * 0.14, 1.0 - returnPulse * 0.8, scanX * 0.36, 1.025, 0.975, scanX, -0.2 + lineIdx * 2.0, eyeS, eyeS, 0.0, 0.0, scanX * 0.45, 2, 0.0, 0.0)
    }
    "write" -> {
        val cyc = 1.55; val u = (t % cyc) / cyc
        fun tap(start: Double, dur: Double) = if (u < start || u > start + dur) 0.0 else sin(((u - start) / dur) * PI).pow(1.4)
        val t1 = tap(0.06, 0.17); val t2 = tap(0.27, 0.17); val t3 = tap(0.48, 0.19)
        val hit = max(t1, max(t2, t3)); val tiltDir = if (t1 > 0) -1.0 else if (t2 > 0) 1.0 else if (t3 > 0) -0.7 else 0.0
        val eyeS = 0.82 - hit * 0.14
        PebblePose(tiltDir * hit * 1.2, 1.2 + hit * 1.8, tiltDir * hit * 6.0 + p.side * 2.0, 1 + 0.06 * hit, 1 - 0.06 * hit, pebbleLerp(-4.5, 4.5, pebbleClamp(u / 0.72, 0.0, 1.0)) * (if (u < 0.76) 1.0 else 0.4), 5.2 + hit * 0.9, eyeS, eyeS, 0.0, 0.0, tiltDir * hit * 5, 3, tiltDir * hit, hit)
    }
    "run" -> {
        val cyc = 0.92; val u = (t % cyc) / cyc; val amp = 0.62
        val dy: Double; val sx: Double; val sy: Double; val rot: Double; val eyeS: Double
        if (u < 0.18) {
            val pr = sin((u / 0.18) * PI * 0.5); dy = 2.6 * pr * amp; sx = 1 + 0.08 * pr * amp; sy = 1 - 0.08 * pr * amp; rot = 0.0; eyeS = 0.76
        } else if (u < 0.62) {
            val pr = (u - 0.18) / 0.44; val arc = sin(pr * PI); dy = -6.0 * arc * amp + 2.6 * (1 - arc) * (1 - pr); val stretch = sin(pr * PI * 2) * 0.05 * amp; sx = 1 - abs(stretch) - 0.03 * arc; sy = 1 + abs(stretch) + 0.035 * arc; rot = cos(pr * PI) * 5.0 * (if (floor(t / cyc).toInt() % 2 != 0) 1.0 else -1.0); eyeS = 0.82
        } else {
            val pr = (u - 0.62) / 0.38; val damp = exp(-5.5 * pr) * sin(pr * PI * 1.4); dy = 2.6 * damp * amp; sx = 1 + 0.085 * damp * amp; sy = 1 - 0.085 * damp * amp; rot = 0.0; eyeS = 0.84
        }
        PebblePose(0.0, dy, rot, sx, sy, sin(t * 2.2) * 3.4, -1.6 + dy * 0.25, eyeS, eyeS, 0.0, 0.0, rot * 0.6, 4, dy, 0.0)
    }
    "reply" -> {
        val ph = t * 2.7; val nod = sin(ph); val lift = max(0.0, nod); val eyeS = 1.06 + 0.04 * lift
        PebblePose(0.0, -nod * 1.6, sin(ph * 0.5) * 3.4, 1 - 0.038 * nod, 1 + 0.038 * nod, sin(ph * 0.45) * 1.8, -1.2 - nod * 1.4, eyeS, eyeS, 0.0, 0.0, 0.0, 5, ph, 0.0)
    }
    "wait" -> {
        val cyc = 2.3; val u = (t % cyc) / cyc
        var hop = 0.0; var crouch = 0.0; var tilt = 0.0; var eyeOpen = 1.12
        if (u < 0.08) crouch = sin((u / 0.08) * PI * 0.5)
        else if (u < 0.24) hop = sin(((u - 0.08) / 0.16) * PI)
        else if (u < 0.38) hop = sin(((u - 0.24) / 0.14) * PI) * 0.72
        else if (u < 0.86) { val pr = (u - 0.38) / 0.48; val env = pebbleSmoothstep(pr / 0.18) * (1 - pebbleSmoothstep((pr - 0.82) / 0.18)); tilt = p.side * 9.0 * env; eyeOpen = 1.16 + 0.04 * env }
        PebblePose(tilt * 0.1, crouch * 1.8 - hop * 3.8, tilt + hop * p.side * 3.2, 1 + crouch * 0.065 - hop * 0.045, 1 - crouch * 0.065 + hop * 0.045, 0.0, -1.6 - hop * 1.5, eyeOpen, eyeOpen, -tilt * 0.08, tilt * 0.08, -tilt * 0.3, 6, tilt, 0.0)
    }
    else -> null
}
private fun applySoftDeformX(px: Double, py: Double, pose: PebblePose?): Double {
    if (pose == null) return px
    return when (pose.deformKind) {
        1 -> px + sin(pose.deformA + py * 0.05) * 1.3
        2 -> px * (1 + 0.025 * pebbleClamp(py / 45.0, 0.0, 1.0))
        3 -> px + pose.deformA * pebbleClamp(-py / 45.0, 0.0, 1.0) * 3.2
        4 -> px * (1 + 0.07 * pebbleClamp(pose.deformA / 3.5, 0.0, 1.0) * pebbleClamp(py / 45.0, 0.0, 1.0))
        6 -> px + pose.deformA * 0.14 * pebbleClamp(-py / 45.0, 0.0, 1.0)
        else -> px
    }
}
private fun applySoftDeformY(px: Double, py: Double, pose: PebblePose?): Double {
    if (pose == null) return py
    return when (pose.deformKind) {
        1 -> py - pebbleClamp(-py / 45.0, 0.0, 1.0) * (1.4 + 0.9 * pose.deformB)
        2 -> py + pebbleClamp(py / 45.0, 0.0, 1.0) * 1.0
        3 -> py + pose.deformB * pebbleClamp(-py / 45.0, 0.0, 1.0) * 2.2
        4 -> py - 1.6 * pebbleClamp(pose.deformA / 3.5, 0.0, 1.0) * pebbleClamp(py / 45.0, 0.0, 1.0)
        5 -> py + sin(pose.deformA + px * 0.04) * 1.0
        else -> py
    }
}
private fun lookTarget(p: PebbleParams, i: Int): Pair<Double, Double> { val q = PebbleRandom(p.lookSeed xor ((i + 1).toUInt() * 2654435761u)); val r1 = q.next(); val r2 = q.next(); val r3 = q.next(); return (p.side * (3 + r1 * 6) - (if (r2 < 0.2) p.side * 8 else 0.0)) to (-2 + r3 * 4) }
private val pebbleNoGaze = PebbleGaze()
fun pebbleFrame(p: PebbleParams, t: Double, busy: Boolean, gaze: PebbleGaze? = null, subBot: Boolean = false, mood: String = ""): PebbleFrame {
    val g = gaze ?: pebbleNoGaze
    val activeMood = mood.ifEmpty { if (busy) "think" else "" }
    val pose = if (activeMood.isNotEmpty()) moodPose(p, t, activeMood) else null
    val subScale = if (subBot) 0.84 else 1.0
    val breathe = if (pose != null) 1.0 else (1 + 0.018 * sin(t * p.breath * PI))
    val tx = (pose?.tx ?: 0.0) * subScale
    val ty = (pose?.ty ?: (sin(t * 1.2 + p.bob) * 0.6)) * subScale
    val scaleX = subScale * breathe * (pose?.sx ?: 1.0)
    val scaleY = subScale * breathe * (pose?.sy ?: 1.0)
    val xs = DoubleArray(p.n) { val px = p.outline[it][0] * scaleX; val py = p.outline[it][1] * scaleY; 50 + tx + applySoftDeformX(px, py, pose) }
    val ys = DoubleArray(p.n) { val px = p.outline[it][0] * scaleX; val py = p.outline[it][1] * scaleY; 50 + ty + applySoftDeformY(px, py, pose) }
    val c = if (subBot) min(0.5, max(0.4, p.corner)) else p.corner
    val bp = ((t + p.blinkOff) % p.blinkEvery) / p.blinkEvery
    val blink = if (t > 0 && bp > 0.965) max(0.12, abs(cos(((bp - 0.965) / 0.035) * PI))) else 1.0
    var lx: Double; var ly: Double
    if (pose != null) { lx = pose.lx; ly = pose.ly }
    else { val seg = (t + p.lookOff) / p.lookEvery; val k = floor(seg); val f = seg - k; val a = lookTarget(p, k.toInt()); val b = lookTarget(p, k.toInt() + 1); val e = if (f < 0.85) 0.0 else (1 - cos(((f - 0.85) / 0.15) * PI)) / 2; lx = pebbleLerp(a.first, b.first, e); ly = pebbleLerp(a.second, b.second, e) }
    lx = pebbleLerp(lx, g.gx, g.k) * (if (subBot) 0.85 else 1.0); ly = pebbleLerp(ly, g.gy, g.k) * (if (subBot) 0.85 else 1.0)
    val w = if (subBot) 4.4 else 5.0
    val baseH = if (subBot) 7.6 else 9.5
    val hL = baseH * pebbleClamp(blink * g.eye * (pose?.eyeL ?: 1.0), 0.12, 1.25) * (1 + 0.08 * g.k)
    val hR = baseH * pebbleClamp(blink * g.eye * (pose?.eyeR ?: 1.0), 0.12, 1.25) * (1 + 0.08 * g.k)
    val gap = if (subBot) 17.6 else 19.0
    val lean = (-p.side * (if (subBot) 10.0 else 14.0) + (pose?.eyeLeanExtra ?: 0.0)) * (1 - g.k)
    val ex = 50 + tx + lx; val ey = (if (subBot) 48.5 else 47.0) + ty + ly
    fun mkEye(cx: Double, cy: Double, h: Double) = PebbleEye(cx - w, cy - h, w * 2, h * 2, min(w, h), cx, cy, lean)
    return PebbleFrame(corners = cornersOf(xs, ys, c), bodyRotDeg = p.tilt * 57.3 + (pose?.rot ?: (sin(t * 0.6 + p.bob) * 1.5)), eyes = listOf(mkEye(ex - gap / 2, ey + (pose?.eyeLDy ?: 0.0) * subScale, hL), mkEye(ex + gap / 2, ey + (pose?.eyeRDy ?: 0.0) * subScale, hR)))
}
