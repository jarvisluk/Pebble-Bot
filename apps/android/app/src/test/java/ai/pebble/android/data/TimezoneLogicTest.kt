package ai.pebble.android.data

import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class TimezoneLogicTest {
    private val json = Json { ignoreUnknownKeys = true }

    @Test
    fun travelTimezoneChangeRespectsEmptySameAndDismissedPairs() {
        assertNull(travelTimezoneChange("", "Asia/Tokyo"))
        assertNull(travelTimezoneChange("Asia/Shanghai", ""))
        assertNull(travelTimezoneChange("Asia/Shanghai", "Asia/Shanghai"))
        assertEquals("Asia/Shanghai" to "Asia/Tokyo", travelTimezoneChange("Asia/Shanghai", "Asia/Tokyo"))

        val dismissed = setOf(travelTimezonePairKey("Asia/Shanghai", "Asia/Tokyo"))
        assertNull(travelTimezoneChange("Asia/Shanghai", "Asia/Tokyo", dismissed))
        assertEquals(
            "Asia/Shanghai" to "America/Los_Angeles",
            travelTimezoneChange("Asia/Shanghai", "America/Los_Angeles", dismissed),
        )
    }

    @Test
    fun computeRoutineTimezoneImpactCountsInheritAndMatchingPinned() {
        val summary = RoutineTimezoneSummary(
            totalClockRoutines = 5,
            inheritCount = 2,
            defaultTimezoneOffsetSec = 8 * 3600,
            pinned = listOf(
                RoutineTimezoneCount(timezone = "Asia/Shanghai", count = 1, utcOffsetSec = 8 * 3600),
                RoutineTimezoneCount(timezone = "Asia/Taipei", count = 1, utcOffsetSec = 8 * 3600),
                RoutineTimezoneCount(timezone = "America/New_York", count = 1, utcOffsetSec = -5 * 3600),
            ),
        )

        val toTokyo = computeRoutineTimezoneImpact(summary, "Asia/Shanghai", "Asia/Tokyo", 9 * 3600)
        assertEquals(2, toTokyo.inheritCount)
        assertEquals(2, toTokyo.pinnedFromCount)

        val toTaipei = computeRoutineTimezoneImpact(summary, "Asia/Shanghai", "Asia/Taipei", 8 * 3600)
        assertEquals(2, toTaipei.inheritCount)
        assertEquals(1, toTaipei.pinnedFromCount)
    }

    @Test
    fun settingsDataDecodesDefaultTimezoneAndRoutineSummary() {
        val raw = """
            {
              "defaultTimezone": "Asia/Shanghai",
              "defaultTimezoneUpdatedAt": "2026-12-20T01:00:00Z",
              "routineTimezones": {
                "totalClockRoutines": 4,
                "inheritCount": 1,
                "defaultTimezoneOffsetSec": 28800,
                "pinned": [
                  { "timezone": "Asia/Shanghai", "count": 2, "utcOffsetSec": 28800 },
                  { "timezone": "America/New_York", "count": 1, "utcOffsetSec": -18000 }
                ]
              }
            }
        """.trimIndent()
        val parsed = json.decodeFromString<SettingsData>(raw)
        assertEquals("Asia/Shanghai", parsed.defaultTimezone)
        assertEquals("2026-12-20T01:00:00Z", parsed.defaultTimezoneUpdatedAt)
        assertEquals(1, parsed.routineTimezones?.inheritCount)
        assertEquals(2, parsed.routineTimezones?.pinned?.size)
    }
}
