package ai.pebble.android
import ai.pebble.android.data.HubJson; import ai.pebble.android.data.RoutineItem; import ai.pebble.android.data.RoutineRun; import ai.pebble.android.data.RoutinesResp; import ai.pebble.android.data.mapToJsonObject; import ai.pebble.android.i18n.L; import ai.pebble.android.ui.bots.RoutineEditorInput; import ai.pebble.android.ui.bots.RoutineMode; import ai.pebble.android.ui.bots.RoutineSaveValidation; import ai.pebble.android.ui.bots.detectRoutineMode; import ai.pebble.android.ui.bots.formatRoutineMeta; import ai.pebble.android.ui.bots.formatRoutineTrigger; import ai.pebble.android.ui.bots.hasRoutinePortabilityRisk; import ai.pebble.android.ui.bots.nextFailoverPolicyForTargetDevice; import ai.pebble.android.ui.bots.validateAndBuildRoutineBody; import kotlinx.serialization.json.intOrNull; import kotlinx.serialization.json.jsonPrimitive; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class RoutineModelsAndEditorTest {
    private fun withEnglish(block: () -> Unit) { val prev = L.lang; try { L.lang = "en"; block() } finally { L.lang = prev } }; private fun baseInput(mode: RoutineMode = RoutineMode.ONCE, name: String = "Release check", every: String = "60", daily: String = "09:00", cron: String = "0 9 * * 1-5", runAt: String = "2026-12-31 23:59", timezone: String = "Asia/Shanghai", watchCommand: String = "pebble health --only-issues", watchTimeoutSec: String = "45", webhookTrigger: Boolean = false, secret: String = "", clearSecret: Boolean = false, webhookUrl: String = "", delivery: String = "receipt", permMode: String = "", targetDevice: String = "", failoverPolicy: String = "auto", envRefs: List<String> = emptyList(), requiresBinsText: String = "", setupCommand: String = "", workloadKey: String = "", harness: String = "", model: String = "", prompt: String = "Report any issues.", enabled: Boolean = true) = RoutineEditorInput(name = name, mode = mode, every = every, daily = daily, cron = cron, runAt = runAt, timezone = timezone, watchCommand = watchCommand, watchTimeoutSec = watchTimeoutSec, webhookTrigger = webhookTrigger, secret = secret, clearSecret = clearSecret, webhookUrl = webhookUrl, delivery = delivery, permMode = permMode, targetDevice = targetDevice, failoverPolicy = failoverPolicy, envRefs = envRefs, requiresBinsText = requiresBinsText, setupCommand = setupCommand, workloadKey = workloadKey, harness = harness, model = model, prompt = prompt, enabled = enabled)
    @Test fun decodesRoutineDtoWithRunAtTimezoneAndWatchFields() {
        val json = """
            {
              "routines": [
                {
                  "id": "ops-health",
                  "name": "Ops Health",
                  "runAt": "2026-12-20 08:30",
                  "timezone": "Asia/Shanghai",
                  "watchCommand": "pebble health --only-issues",
                  "watchTimeoutSec": 45,
                  "prompt": "Summarize fleet issues",
                  "harness": "codex",
                  "model": "o3",
                  "mainDelivery": "notify",
                  "permissionMode": "plan",
                  "targetDevice": "predator",
                  "failoverPolicy": "primary_only",
                  "envRefs": ["vlt_sf_key", "OPENAI_API_KEY"],
                  "requiresBins": ["python3", "ffmpeg"],
                  "setupCommand": "auto",
                  "workloadKey": "live-audio-rec",
                  "activeWorkload": { "key": "live-audio-rec", "ownerHostId": "predator", "ownerHostName": "Acer", "state": "active" },
                  "enabled": true,
                  "running": false
                },
                {
                  "id": "legacy-interval",
                  "name": "Legacy",
                  "everyMinutes": 30,
                  "prompt": "Ping",
                  "mainDelivery": "receipt",
                  "enabled": true
                }
              ]
            }
        """.trimIndent()
        val resp = HubJson.decodeFromString<RoutinesResp>(json); val list = resp.routines.orEmpty(); assertEquals(2, list.size); val ops = list[0]; assertEquals("2026-12-20 08:30", ops.runAt); assertEquals("Asia/Shanghai", ops.timezone); assertEquals("pebble health --only-issues", ops.watchCommand); assertEquals(45, ops.watchTimeoutSec); assertEquals("codex", ops.harness); assertEquals("o3", ops.model); assertEquals("plan", ops.permissionMode); assertEquals("predator", ops.targetDevice); assertEquals("primary_only", ops.failoverPolicy); assertEquals(listOf("vlt_sf_key", "OPENAI_API_KEY"), ops.envRefs); assertEquals(listOf("python3", "ffmpeg"), ops.requiresBins); assertEquals("auto", ops.setupCommand); assertEquals("live-audio-rec", ops.workloadKey); assertEquals("Acer", ops.activeWorkload?.displayHost); val legacy = list[1]; assertNull(legacy.runAt); assertNull(legacy.timezone); assertNull(legacy.watchCommand); assertNull(legacy.watchTimeoutSec); assertNull(legacy.harness); assertNull(legacy.model); assertNull(legacy.targetDevice); assertNull(legacy.failoverPolicy); assertNull(legacy.envRefs)
        val run = HubJson.decodeFromString<RoutineRun>(
            """{"id":"tsk_1","routineId":"ops-health","status":"ok","harness":"codex","model":"o3"}""",
        )
        assertEquals("codex", run.harness); assertEquals("o3", run.model)
    }
    @Test fun detectsRoutineModeIncludingOnceAndPrecedence() { assertEquals(RoutineMode.INTERVAL, detectRoutineMode(null)); assertEquals(RoutineMode.INTERVAL, detectRoutineMode(RoutineItem(id = "r1", everyMinutes = 15))); assertEquals(RoutineMode.DAILY, detectRoutineMode(RoutineItem(id = "r2", dailyAt = "09:00"))); assertEquals(RoutineMode.CRON, detectRoutineMode(RoutineItem(id = "r3", cron = "0 9 * * 1-5"))); assertEquals(RoutineMode.ONCE, detectRoutineMode(RoutineItem(id = "r4", runAt = "2026-12-20 08:30"))); assertEquals(RoutineMode.WEBHOOK, detectRoutineMode(RoutineItem(id = "r5", webhookTrigger = true))); assertEquals(RoutineMode.ONCE, detectRoutineMode(RoutineItem(id = "r6", runAt = "2026-12-20T08:30:00Z", webhookTrigger = true))); assertEquals(RoutineMode.INTERVAL, detectRoutineMode(RoutineItem(id = "r7", everyMinutes = 10, runAt = "2026-12-20 08:30"))) }
    @Test fun formatsTriggerAndMetaWithRunAtTimezoneAndWatchTag() = withEnglish { val rt = RoutineItem(id = "ops-once", name = "Deploy check", runAt = "2026-12-20 08:30", timezone = "Asia/Shanghai", watchCommand = "pebble health --only-issues", watchTimeoutSec = 30, mainDelivery = "notify", permissionMode = "plan", harness = "codex", model = "claude-sonnet"); assertEquals("Once 2026-12-20 08:30", formatRoutineTrigger(rt, L::t)); assertEquals("Once 2026-12-20 08:30 · Asia/Shanghai · Watch · Notify main · Plan · Codex · claude-sonnet", formatRoutineMeta(rt, L::t, "Codex")); assertEquals("Once 2026-12-20 08:30 · Asia/Shanghai · Watch · Notify main · Plan · codex · claude-sonnet", formatRoutineMeta(rt, L::t)); val plain = RoutineItem(id = "plain", everyMinutes = 60, timezone = "   ", watchCommand = "   ", mainDelivery = "receipt"); assertEquals("Every 60m · Receipt", formatRoutineMeta(plain, L::t)) }
    @Test fun validatesOnceModeAndClearsUnrelatedFields() {
        val missingRunAt = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.ONCE, runAt = "   ")); assertEquals(RoutineSaveValidation.Invalid("rtRunAtRequired"), missingRunAt); val validOnce = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.ONCE, targetDevice = " predator ", failoverPolicy = "primary_only", envRefs = listOf(" vlt_sf_key ", "vlt_sf_key", "", "OPENAI_API_KEY"), requiresBinsText = " python3, ffmpeg, python3 ", setupCommand = " auto ", workloadKey = " live-audio-rec ", harness = " codex ", model = " o3 ")); assertTrue(validOnce is RoutineSaveValidation.Valid); val body = (validOnce as RoutineSaveValidation.Valid).body; assertEquals(0, body["everyMinutes"]); assertEquals("", body["dailyAt"]); assertEquals("", body["cron"]); assertEquals("2026-12-31 23:59", body["runAt"]); assertEquals("Asia/Shanghai", body["timezone"]); assertEquals("pebble health --only-issues", body["watchCommand"]); assertEquals(45, body["watchTimeoutSec"]); assertEquals(false, body["webhookTrigger"]); assertEquals("predator", body["targetDevice"]); assertEquals("primary_only", body["failoverPolicy"]); assertEquals(listOf("vlt_sf_key", "OPENAI_API_KEY"), body["envRefs"]); assertEquals(listOf("python3", "ffmpeg"), body["requiresBins"]); assertEquals("auto", body["setupCommand"]); assertEquals("live-audio-rec", body["workloadKey"]); assertEquals("codex", body["harness"]); assertEquals("o3", body["model"]); val obj = mapToJsonObject(body); assertEquals("2026-12-31 23:59", obj["runAt"]?.jsonPrimitive?.content); assertEquals("Asia/Shanghai", obj["timezone"]?.jsonPrimitive?.content); assertEquals("pebble health --only-issues", obj["watchCommand"]?.jsonPrimitive?.content); assertEquals(45, obj["watchTimeoutSec"]?.jsonPrimitive?.intOrNull); assertEquals("predator", obj["targetDevice"]?.jsonPrimitive?.content); assertEquals("primary_only", obj["failoverPolicy"]?.jsonPrimitive?.content); assertEquals("codex", obj["harness"]?.jsonPrimitive?.content); assertEquals("o3", obj["model"]?.jsonPrimitive?.content)
    }
    @Test fun clearsStaleFieldsAcrossIntervalDailyCronAndWebhookModes() {
        val interval = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL)); val intervalBody = (interval as RoutineSaveValidation.Valid).body; assertEquals(60, intervalBody["everyMinutes"]); assertEquals("", intervalBody["runAt"]); assertEquals("", intervalBody["timezone"]); assertEquals("pebble health --only-issues", intervalBody["watchCommand"]); assertEquals(45, intervalBody["watchTimeoutSec"]); val daily = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.DAILY)); val dailyBody = (daily as RoutineSaveValidation.Valid).body; assertEquals("09:00", dailyBody["dailyAt"]); assertEquals("", dailyBody["runAt"]); assertEquals("Asia/Shanghai", dailyBody["timezone"]); assertEquals("pebble health --only-issues", dailyBody["watchCommand"]); assertEquals(45, dailyBody["watchTimeoutSec"])
        val cron = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.CRON)); val cronBody = (cron as RoutineSaveValidation.Valid).body; assertEquals("0 9 * * 1-5", cronBody["cron"]); assertEquals("", cronBody["runAt"]); assertEquals("Asia/Shanghai", cronBody["timezone"]); assertEquals("pebble health --only-issues", cronBody["watchCommand"]); assertEquals(45, cronBody["watchTimeoutSec"]); val webhook = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.WEBHOOK, webhookTrigger = false)); val webhookBody = (webhook as RoutineSaveValidation.Valid).body; assertEquals(0, webhookBody["everyMinutes"]); assertEquals("", webhookBody["dailyAt"]); assertEquals("", webhookBody["cron"]); assertEquals("", webhookBody["runAt"]); assertEquals("", webhookBody["timezone"]); assertEquals("", webhookBody["watchCommand"]); assertEquals(0, webhookBody["watchTimeoutSec"]); assertEquals(true, webhookBody["webhookTrigger"])
    }
    @Test fun validatesWatchTimeoutRangeAndClearsWhenWatchEmpty() {
        for (bad in listOf("0", "-1", "301", "15.5", "abc", "999999999999")) { val res = validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL, watchCommand = "git status", watchTimeoutSec = bad)); assertEquals("expected invalid for $bad", RoutineSaveValidation.Invalid("rtWatchTimeoutRange"), res) }; val lower = (validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL, watchCommand = "git status", watchTimeoutSec = "1")) as RoutineSaveValidation.Valid).body; assertEquals(1, lower["watchTimeoutSec"]); val upper = (validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL, watchCommand = "git status", watchTimeoutSec = "300")) as RoutineSaveValidation.Valid).body; assertEquals(300, upper["watchTimeoutSec"]); val blankTimeout = (validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL, watchCommand = "git status", watchTimeoutSec = "   ")) as RoutineSaveValidation.Valid).body; assertEquals(0, blankTimeout["watchTimeoutSec"]); val noWatch = (validateAndBuildRoutineBody(baseInput(mode = RoutineMode.INTERVAL, watchCommand = "  ", watchTimeoutSec = "999")) as RoutineSaveValidation.Valid).body; assertEquals("", noWatch["watchCommand"]); assertEquals(0, noWatch["watchTimeoutSec"]); assertFalse(noWatch.containsKey("webhookSecret"))
    }
    @Test fun detectsPortabilityRiskAndHardPinDefaults() {
        assertTrue(hasRoutinePortabilityRisk("python3 \"\$HOME/.ezra-mail-watch.py\" --ci-fp-other", "", "check", "", "auto"))
        assertTrue(hasRoutinePortabilityRisk("ssh -o BatchMode=yes acer python3 check.py", "", "check", "", "auto"))
        assertFalse(hasRoutinePortabilityRisk("python3 _shared/scripts/ci_watch.py --fp", "bash scripts/setup.sh", "check", "", "auto"))
        assertFalse(hasRoutinePortabilityRisk("python3 \"\$HOME/.ezra-mail-watch.py\" --ci-fp-other", "", "check", "predator-a0c1", "primary_only"))
        assertTrue(hasRoutinePortabilityRisk("python3 \"\$HOME/.ezra-mail-watch.py\" --ci-fp-other", "", "check", "predator-a0c1", "auto"))
        assertEquals("primary_only", nextFailoverPolicyForTargetDevice("", "predator-a0c1", "auto"))
        assertEquals("auto", nextFailoverPolicyForTargetDevice("predator-a0c1", "", "primary_only"))
        val offlineRt = RoutineItem(id = "xcode", targetDevice = "mac-mini", targetDeviceName = "Mac mini", targetDeviceOffline = true, failoverPolicy = "primary_only", enabled = true)
        assertTrue(offlineRt.isTargetOffline)
        assertFalse(offlineRt.copy(failoverPolicy = "auto").isTargetOffline)
    }
}
