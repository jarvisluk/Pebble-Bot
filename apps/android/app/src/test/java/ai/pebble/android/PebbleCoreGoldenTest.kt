package ai.pebble.android

import ai.pebble.android.ui.theme.PebbleGaze
import ai.pebble.android.ui.theme.normalizePebbleAvatar
import ai.pebble.android.ui.theme.pebbleFrame
import ai.pebble.android.ui.theme.pebbleHash
import ai.pebble.android.ui.theme.pebbleMoodFor
import ai.pebble.android.ui.theme.pebbleParams
import ai.pebble.android.ui.theme.randomPebbleAvatar
import ai.pebble.android.ui.theme.resolvePebbleSeed
import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.double
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PebbleCoreGoldenTest {
    private val eps = 1e-3

    private fun golden(): JsonObject {
        var dir: File? = File("").absoluteFile
        while (dir != null) {
            val f = File(dir, "testdata/pebble/golden.json")
            if (f.isFile) return Json.parseToJsonElement(f.readText()).jsonObject
            dir = dir.parentFile
        }
        error("testdata/pebble/golden.json not found")
    }

    private fun JsonElement.str() = jsonPrimitive.content
    private fun JsonElement.num() = jsonPrimitive.double

    private fun near(label: String, want: Double, got: Double) {
        assertTrue("$label: want $want got $got", kotlin.math.abs(want - got) <= eps)
    }

    private fun nearAll(label: String, want: JsonArray, got: DoubleArray) {
        assertEquals("$label size", want.size, got.size)
        want.forEachIndexed { i, v -> near("$label[$i]", v.num(), got[i]) }
    }

    @Test
    fun avatarCasesMatchGolden() {
        for (c in golden()["avatars"]!!.jsonArray) {
            val o = c.jsonObject
            val avatar = o["avatar"]!!.str()
            assertEquals("normalize '$avatar'", o["normalized"]!!.str(), normalizePebbleAvatar(avatar))
            assertEquals("seed '$avatar'", o["seed"]!!.str(), resolvePebbleSeed(o["id"]!!.str(), avatar))
        }
    }

    @Test
    fun moodCasesMatchGolden() {
        val moods = golden()["moods"]!!.jsonArray
        assertTrue(moods.isNotEmpty())
        for (c in moods) {
            val o = c.jsonObject
            val tool = o["tool"]!!.str()
            val kind = o["interimKind"]!!.str()
            val waiting = o["waiting"]!!.jsonPrimitive.boolean
            assertEquals("mood '$tool' '$kind' $waiting", o["mood"]!!.str(), pebbleMoodFor(tool, kind, waiting))
        }
    }

    @Test
    fun paramsAndFramesMatchGolden() {
        val cases = golden()["cases"]!!.jsonArray
        assertTrue(cases.isNotEmpty())
        for (c in cases) {
            val o = c.jsonObject
            val seed = o["seed"]!!.str()
            assertEquals("hash $seed", o["hash"]!!.jsonPrimitive.long, pebbleHash(seed).toLong())
            val want = o["params"]!!.jsonObject
            val p = pebbleParams(seed)
            assertEquals("n $seed", want["n"]!!.jsonPrimitive.long.toInt(), p.n)
            assertEquals("side $seed", want["side"]!!.num(), p.side, 0.0)
            assertEquals("lookSeed $seed", want["lookSeed"]!!.jsonPrimitive.long, p.lookSeed.toLong())
            near("$seed corner", want["corner"]!!.num(), p.corner)
            near("$seed tilt", want["tilt"]!!.num(), p.tilt)
            near("$seed breath", want["breath"]!!.num(), p.breath)
            near("$seed blinkEvery", want["blinkEvery"]!!.num(), p.blinkEvery)
            near("$seed blinkOff", want["blinkOff"]!!.num(), p.blinkOff)
            near("$seed lookEvery", want["lookEvery"]!!.num(), p.lookEvery)
            near("$seed lookOff", want["lookOff"]!!.num(), p.lookOff)
            near("$seed bob", want["bob"]!!.num(), p.bob)
            val outline = want["outline"]!!.jsonArray
            assertEquals("$seed outline size", outline.size, p.outline.size)
            outline.forEachIndexed { i, v -> nearAll("$seed outline[$i]", v.jsonArray, p.outline[i]) }

            for (fr in o["frames"]!!.jsonArray) {
                val f = fr.jsonObject
                val t = f["t"]!!.num()
                val busy = f["busy"]!!.jsonPrimitive.boolean
                val subBot = f["subBot"]!!.jsonPrimitive.boolean
                val g = f["gaze"]!!.let { el ->
                    if (el is JsonNull) null else el.jsonObject.let {
                        PebbleGaze(it["k"]!!.num(), it["gx"]!!.num(), it["gy"]!!.num(), it["eye"]?.num() ?: 1.0)
                    }
                }
                val mood = f["mood"]?.str().orEmpty()
                val label = "$seed t=$t busy=$busy sub=$subBot gaze=${g != null} mood=$mood"
                val got = pebbleFrame(p, t, busy, g, subBot, mood)
                val corners = f["corners"]!!.jsonArray
                assertEquals("$label corners size", corners.size, got.corners.size)
                corners.forEachIndexed { i, v -> nearAll("$label corner[$i]", v.jsonArray, got.corners[i]) }
                near("$label bodyRotDeg", f["bodyRotDeg"]!!.num(), got.bodyRotDeg)
                val eyes = f["eyes"]!!.jsonArray
                assertEquals("$label eyes size", eyes.size, got.eyes.size)
                eyes.forEachIndexed { i, v ->
                    val e = got.eyes[i]
                    nearAll("$label eye[$i]", v.jsonArray, doubleArrayOf(e.cx, e.cy, e.width, e.height, e.rx, e.lean))
                }
            }
        }
    }

    @Test
    fun randomAvatarIsValidCustomValue() {
        repeat(50) {
            val v = randomPebbleAvatar()
            assertTrue(v, Regex("^pebble:[a-z0-9]{8}$").matches(v))
            assertEquals(v, normalizePebbleAvatar(v))
            assertEquals(v, resolvePebbleSeed("bot", v))
        }
        assertEquals("pebble:aaaaaaaa", randomPebbleAvatar { 0.0 })
        assertEquals("pebble:99999999", randomPebbleAvatar { 0.9999999 })
    }
}
