import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif
@main
enum RoutineContractTests {
    private static var passed = 0; private static var failed = 0; private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func expectNil<T>(_ actual: T?, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == nil { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: nil\n  actual:   \(String(describing: actual))\n", stderr) } }; private static func decode<T: Decodable>(_ type: T.Type, _ json: String, _ label: String) -> T? { do { let value = try JSONDecoder().decode(T.self, from: Data(json.utf8)); passed += 1; return value } catch { failed += 1; fputs("FAIL [\(label)] decode error: \(error)\n", stderr); return nil } }
    static func main() {
        if let full = decode(
            RoutineItem.self,
            """
            {
              "id": "ops-health",
              "name": "Fleet health watch",
              "runAt": "2026-12-20 09:30",
              "timezone": "Asia/Shanghai",
              "watchCommand": "pebble health --only-issues",
              "watchTimeoutSec": 45,
              "webhookTrigger": true,
              "webhookPath": "/hooks/ops/routines/ops-health",
              "webhookSecretSet": true,
              "webhookUrl": "https://example.com/hook",
              "prompt": "Investigate fleet anomalies",
              "harness": "codex",
              "model": "claude-sonnet-4",
              "permissionMode": "plan",
              "targetDevice": "predator-a0c1",
              "failoverPolicy": "primary_only",
              "envRefs": ["vlt_sf_key", "OPENAI_API_KEY"],
              "requiresBins": ["python3", "ffmpeg"],
              "setupCommand": "auto",
              "workloadKey": "live-audio-rec",
              "activeWorkload": { "key": "live-audio-rec", "ownerHostId": "predator-a0c1", "ownerHostName": "Acer", "state": "active" },
              "mainDelivery": "notify",
              "enabled": true,
              "running": false,
              "nextRunAt": "2026-12-20T01:30:00Z"
            }
            """,
            "decode RoutineItem with runAt, timezone, watchCommand, watchTimeoutSec"
        ) { expectEqual(full.runAt, "2026-12-20 09:30", "RoutineItem.runAt"); expectEqual(full.timezone, "Asia/Shanghai", "RoutineItem.timezone"); expectEqual(full.watchCommand, "pebble health --only-issues", "RoutineItem.watchCommand"); expectEqual(full.watchTimeoutSec, 45, "RoutineItem.watchTimeoutSec"); expectEqual(full.harness, "codex", "RoutineItem.harness"); expectEqual(full.model, "claude-sonnet-4", "RoutineItem.model"); expectEqual(full.targetDevice, "predator-a0c1", "RoutineItem.targetDevice"); expectEqual(full.failoverPolicy, "primary_only", "RoutineItem.failoverPolicy"); expectEqual(full.envRefs ?? [], ["vlt_sf_key", "OPENAI_API_KEY"], "RoutineItem.envRefs"); expectEqual(full.requiresBins ?? [], ["python3", "ffmpeg"], "RoutineItem.requiresBins"); expectEqual(full.setupCommand, "auto", "RoutineItem.setupCommand"); expectEqual(full.workloadKey, "live-audio-rec", "RoutineItem.workloadKey"); expectEqual(full.activeWorkload?.displayHost, "Acer", "RoutineItem.activeWorkload.displayHost"); expectEqual(RoutineTriggerMode.detect(from: full), .once, "detect .once even when webhookTrigger also true"); let draft = RoutineFormDraft.from(full); expectEqual(draft.mode, .once, "hydrate draft mode .once"); expectEqual(draft.runAt, "2026-12-20 09:30", "hydrate draft runAt"); expectEqual(draft.timezone, "Asia/Shanghai", "hydrate draft timezone"); expectEqual(draft.watchCommand, "pebble health --only-issues", "hydrate draft watchCommand"); expectEqual(draft.watchTimeoutSec, "45", "hydrate draft watchTimeoutSec"); expectEqual(draft.harness, "codex", "hydrate draft harness"); expectEqual(draft.model, "claude-sonnet-4", "hydrate draft model"); expectEqual(draft.targetDevice, "predator-a0c1", "hydrate draft targetDevice"); expectEqual(draft.failoverPolicy, "primary_only", "hydrate draft failoverPolicy"); expectEqual(draft.envRefs, ["vlt_sf_key", "OPENAI_API_KEY"], "hydrate draft envRefs"); expectEqual(draft.requiresBinsText, "python3, ffmpeg", "hydrate draft requiresBinsText"); expectEqual(draft.setupCommand, "auto", "hydrate draft setupCommand"); expectEqual(draft.workloadKey, "live-audio-rec", "hydrate draft workloadKey"); expectEqual(draft.webhookTrigger, true, "hydrate draft webhookTrigger") }
        if let run = decode(
            RoutineRun.self,
            """
            {
              "id": "tsk_1",
              "routineId": "ops-health",
              "status": "ok",
              "harness": "codex",
              "model": "o3",
              "startedAt": "2026-12-20T01:30:00Z",
              "finishedAt": "2026-12-20T01:30:05Z"
            }
            """,
            "decode RoutineRun with harness and model"
        ) { expectEqual(run.harness, "codex", "RoutineRun.harness"); expectEqual(run.model, "o3", "RoutineRun.model") }
        if let legacy = decode(
            RoutineItem.self,
            """
            {
              "id": "legacy-daily",
              "name": "Morning brief",
              "dailyAt": "09:00",
              "prompt": "Summarize overnight updates",
              "mainDelivery": "receipt",
              "enabled": true
            }
            """,
            "decode legacy RoutineItem without new fields"
        ) { expectNil(legacy.runAt, "legacy runAt nil"); expectNil(legacy.timezone, "legacy timezone nil"); expectNil(legacy.watchCommand, "legacy watchCommand nil"); expectNil(legacy.watchTimeoutSec, "legacy watchTimeoutSec nil"); expectNil(legacy.harness, "legacy harness nil"); expectNil(legacy.model, "legacy model nil"); expectEqual(RoutineTriggerMode.detect(from: legacy), .daily, "detect .daily"); let draft = RoutineFormDraft.from(legacy); expectEqual(draft.watchTimeoutSec, "30", "default watchTimeoutSec is 30"); expectEqual(draft.harness, "", "default harness is empty"); expectEqual(draft.model, "", "default model is empty") }
        expectEqual(RoutineTriggerMode.detect(from: nil), .interval, "nil routine defaults to .interval"); expectEqual(RoutineTriggerMode.detect(from: RoutineItem(id: "a", everyMinutes: 15)), .interval, "everyMinutes -> .interval"); expectEqual(RoutineTriggerMode.detect(from: RoutineItem(id: "b", cron: "0 9 * * 1-5")), .cron, "cron -> .cron"); expectEqual(RoutineTriggerMode.detect(from: RoutineItem(id: "c", runAt: "2026-12-20T09:00:00Z")), .once, "runAt -> .once"); expectEqual(RoutineTriggerMode.detect(from: RoutineItem(id: "d", webhookTrigger: true)), .webhook, "webhookTrigger only -> .webhook"); do { var draft = RoutineFormDraft.from(nil); draft.name = "One-shot"; draft.prompt = "Run once"; draft.mode = .once; draft.runAt = "   "; let res = draft.buildPayload(); expectNil(res.body, "once without runAt rejected"); expectEqual(res.errorKey, "rtRunAtRequired", "once without runAt uses rtRunAtRequired") }; for badTimeout in ["0", "-5", "301", "abc", "12.5", "99999999999999999999999"] { var draft = RoutineFormDraft.from(nil); draft.name = "Health watch"; draft.prompt = "Check"; draft.mode = .interval; draft.every = "10"; draft.watchCommand = "pebble health --only-issues"; draft.watchTimeoutSec = badTimeout; let res = draft.buildPayload(); expectNil(res.body, "invalid watchTimeoutSec \(badTimeout) rejected"); expectEqual(res.errorKey, "rtWatchTimeoutRange", "invalid watchTimeoutSec \(badTimeout) uses rtWatchTimeoutRange") }
        do {
            var draft = RoutineFormDraft.from(nil); draft.name = "One-shot check"; draft.prompt = "Inspect logs"; draft.mode = .once; draft.runAt = " 2026-12-20 09:00 "; draft.timezone = " Asia/Shanghai "; draft.watchCommand = " pebble health --only-issues "; draft.watchTimeoutSec = "120"; draft.harness = " claude "; draft.model = " claude-opus-4-6 "; draft.targetDevice = " predator-a0c1 "; draft.failoverPolicy = "primary_only"; draft.envRefs = [" vlt_sf_key ", "vlt_sf_key", "", "OPENAI_API_KEY"]; draft.requiresBinsText = " python3, ffmpeg , python3 "; draft.setupCommand = " auto "; draft.workloadKey = " live-audio-rec "; let res = draft.buildPayload(); expectNil(res.errorKey, "valid once + timezone + watch succeeds"); if let body = res.body { expectEqual(body["everyMinutes"] as? Int, 0, "once clears everyMinutes"); expectEqual(body["dailyAt"] as? String, "", "once clears dailyAt"); expectEqual(body["cron"] as? String, "", "once clears cron"); expectEqual(body["runAt"] as? String, "2026-12-20 09:00", "once trims runAt"); expectEqual(body["timezone"] as? String, "Asia/Shanghai", "once trims timezone"); expectEqual(body["watchCommand"] as? String, "pebble health --only-issues", "once trims watchCommand"); expectEqual(body["watchTimeoutSec"] as? Int, 120, "once keeps valid watchTimeoutSec"); expectEqual(body["harness"] as? String, "claude", "payload trims harness"); expectEqual(body["model"] as? String, "claude-opus-4-6", "payload trims model"); expectEqual(body["targetDevice"] as? String, "predator-a0c1", "payload trims targetDevice"); expectEqual(body["failoverPolicy"] as? String, "primary_only", "payload sends failoverPolicy"); expectEqual(body["envRefs"] as? [String], ["vlt_sf_key", "OPENAI_API_KEY"], "payload normalizes envRefs"); expectEqual(body["requiresBins"] as? [String], ["python3", "ffmpeg"], "payload normalizes requiresBins"); expectEqual(body["setupCommand"] as? String, "auto", "payload trims setupCommand"); expectEqual(body["workloadKey"] as? String, "live-audio-rec", "payload trims workloadKey") }; draft.mode = .interval; draft.every = "30"; draft.harness = ""; draft.model = ""; let res2 = draft.buildPayload(); expectNil(res2.errorKey, "once -> interval valid")
            if let body = res2.body { expectEqual(body["everyMinutes"] as? Int, 30, "interval sets everyMinutes"); expectEqual(body["runAt"] as? String, "", "interval clears runAt"); expectEqual(body["timezone"] as? String, "", "interval clears timezone"); expectEqual(body["watchCommand"] as? String, "pebble health --only-issues", "interval keeps watchCommand"); expectEqual(body["watchTimeoutSec"] as? Int, 120, "interval keeps watchTimeoutSec"); expectEqual(body["harness"] as? String, "", "cleared harness sends empty string"); expectEqual(body["model"] as? String, "", "cleared model sends empty string") }; draft.watchCommand = "   "; draft.watchTimeoutSec = "999"; let res3 = draft.buildPayload(); expectNil(res3.errorKey, "empty watchCommand ignores watchTimeoutSec validation"); if let body = res3.body { expectEqual(body["watchCommand"] as? String, "", "empty watchCommand trimmed to empty"); expectEqual(body["watchTimeoutSec"] as? Int, 0, "empty watchCommand clears watchTimeoutSec to 0") }; draft.watchCommand = "echo hi"; draft.watchTimeoutSec = ""; let res4 = draft.buildPayload(); expectNil(res4.errorKey, "blank watchTimeoutSec allowed for default"); expectEqual(res4.body?["watchTimeoutSec"] as? Int, 0, "blank watchTimeoutSec sends 0"); draft.mode = .webhook; draft.timezone = "UTC"; draft.runAt = "2026-12-20 09:00"; draft.watchCommand = "pebble health --only-issues"; draft.watchTimeoutSec = "45"; let res5 = draft.buildPayload(); expectNil(res5.errorKey, "webhook mode valid")
            if let body = res5.body { expectEqual(body["everyMinutes"] as? Int, 0, "webhook clears everyMinutes"); expectEqual(body["dailyAt"] as? String, "", "webhook clears dailyAt"); expectEqual(body["cron"] as? String, "", "webhook clears cron"); expectEqual(body["runAt"] as? String, "", "webhook clears runAt"); expectEqual(body["timezone"] as? String, "", "webhook clears timezone"); expectEqual(body["watchCommand"] as? String, "", "webhook clears watchCommand"); expectEqual(body["watchTimeoutSec"] as? Int, 0, "webhook clears watchTimeoutSec"); expectEqual(body["webhookTrigger"] as? Bool, true, "webhook forces webhookTrigger true") }
        }
        for edge in ["1", "300"] { var draft = RoutineFormDraft.from(nil); draft.name = "Edge"; draft.prompt = "Check"; draft.mode = .cron; draft.cron = "0 * * * *"; draft.timezone = "UTC"; draft.watchCommand = "echo ok"; draft.watchTimeoutSec = edge; let res = draft.buildPayload(); expectNil(res.errorKey, "watchTimeoutSec boundary \(edge) allowed"); expectEqual(res.body?["watchTimeoutSec"] as? Int, Int(edge), "watchTimeoutSec boundary \(edge) parsed"); expectEqual(res.body?["timezone"] as? String, "UTC", "cron keeps timezone") }
        if let tzSettings = decode(
            SettingsData.self,
            """
            {
              "defaultTimezone": "Asia/Shanghai",
              "defaultTimezoneUpdatedAt": "2026-12-20T01:00:00Z",
              "routineTimezones": {
                "totalClockRoutines": 4,
                "inheritCount": 1,
                "defaultTimezoneOffsetSec": 28800,
                "pinned": [
                  { "timezone": "Asia/Shanghai", "count": 1, "utcOffsetSec": 28800 },
                  { "timezone": "Asia/Taipei", "count": 1, "utcOffsetSec": 28800 },
                  { "timezone": "America/New_York", "count": 1, "utcOffsetSec": -18000 }
                ]
              }
            }
            """,
            "decode SettingsData with defaultTimezone and routineTimezones"
        ) {
            expectEqual(tzSettings.defaultTimezone, "Asia/Shanghai", "SettingsData.defaultTimezone")
            expectEqual(tzSettings.routineTimezones?.inheritCount, 1, "SettingsData.routineTimezones.inheritCount")
            expectEqual(tzSettings.routineTimezones?.pinned?.count, 3, "SettingsData.routineTimezones.pinned.count")
        }
        do {
            let builtIn = RoutineTemplate.builtIn
            expectEqual(builtIn.map(\.id), ["daily_branch_cleanup", "cross_bot_reconcile", "fleet_health_sentinel", "morning_briefing"], "builtIn routine template IDs match cross-platform contract")
            expectEqual(builtIn.map(\.cron), ["0 21 * * *", "30 12,20 * * *", "0 */2 * * *", "30 8 * * 1-5"], "builtIn routine template cron schedules match contract")
            expectEqual(Set(builtIn.map(\.nameKey)).count, builtIn.count, "template nameKeys unique")
            expectEqual(Set(builtIn.map(\.descKey)).count, builtIn.count, "template descKeys unique")
            expectEqual(Set(builtIn.map(\.promptKey)).count, builtIn.count, "template promptKeys unique")
            for tpl in builtIn {
                var draft = RoutineFormDraft.from(nil)
                draft.targetDevice = "predator-a0c1"
                let sampleName = "Template \(tpl.id)"
                let samplePrompt = "Run \(tpl.id) check"
                draft.applyTemplate(tpl, name: sampleName, prompt: samplePrompt)
                expectEqual(draft.mode, .cron, "applyTemplate(\(tpl.id)) sets .cron mode")
                expectEqual(draft.cron, tpl.cron, "applyTemplate(\(tpl.id)) sets cron")
                expectEqual(draft.name, sampleName, "applyTemplate(\(tpl.id)) sets name")
                expectEqual(draft.prompt, samplePrompt, "applyTemplate(\(tpl.id)) sets prompt")
                expectEqual(draft.matchesTemplate(tpl, name: sampleName, prompt: samplePrompt), true, "matchesTemplate true right after apply")
                let payload = draft.buildPayload()
                expectNil(payload.errorKey, "applyTemplate(\(tpl.id)) produces valid payload")
                expectEqual(payload.body?["cron"] as? String, tpl.cron, "payload carries template cron")
                expectEqual(payload.body?["everyMinutes"] as? Int, 0, "payload clears everyMinutes for cron template")
                expectEqual(payload.body?["dailyAt"] as? String, "", "payload clears dailyAt for cron template")
                expectEqual(payload.body?["runAt"] as? String, "", "payload clears runAt for cron template")
                draft.prompt += " (customized)"
                expectEqual(draft.matchesTemplate(tpl, name: sampleName, prompt: samplePrompt), false, "matchesTemplate false after user edits prompt")
                draft.resetTemplateFields()
                expectEqual(draft.name, "", "resetTemplateFields clears name")
                expectEqual(draft.prompt, "", "resetTemplateFields clears prompt")
                expectEqual(draft.mode, .interval, "resetTemplateFields restores default interval mode")
                expectEqual(draft.targetDevice, "predator-a0c1", "resetTemplateFields preserves unrelated settings")
            }
        }
        do {
            var draft = RoutineFormDraft.from(nil)
            draft.watchCommand = "python3 \"$HOME/.ezra-mail-watch.py\" --ci-fp-other"
            expectEqual(draft.hasPortabilityRisk, true, "unpinned $HOME watchCommand flags portability risk")
            draft.setTargetDevice("predator-a0c1")
            expectEqual(draft.failoverPolicy, "primary_only", "pinning targetDevice defaults failoverPolicy to primary_only")
            expectEqual(draft.hasPortabilityRisk, false, "hard-pinned routine clears portability risk")
            draft.failoverPolicy = "auto"
            expectEqual(draft.hasPortabilityRisk, true, "targetDevice with failoverPolicy=auto still flags portability risk")
            draft.setTargetDevice("")
            expectEqual(draft.failoverPolicy, "auto", "clearing targetDevice resets failoverPolicy to auto")
            draft.watchCommand = "python3 _shared/scripts/ci_watch.py --fp"
            expectEqual(draft.hasPortabilityRisk, false, "synced relative script clears portability risk")
        }
        if let offlineRt = decode(
            RoutineItem.self,
            """
            {
              "id": "xcode-build",
              "name": "Xcode Build",
              "everyMinutes": 60,
              "prompt": "Build app",
              "targetDevice": "mac-mini",
              "targetDeviceName": "Mac mini",
              "targetDeviceOffline": true,
              "failoverPolicy": "primary_only",
              "mainDelivery": "receipt",
              "enabled": true
            }
            """,
            "decode pinned offline RoutineItem"
        ) {
            expectEqual(offlineRt.targetDeviceName, "Mac mini", "RoutineItem.targetDeviceName")
            expectEqual(offlineRt.targetDeviceOffline, true, "RoutineItem.targetDeviceOffline")
            expectEqual(offlineRt.isTargetOffline, true, "RoutineItem.isTargetOffline true when pinned and offline")
        }
        if failed > 0 { fputs("RoutineContractTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }; print("RoutineContractTests: \(passed) passed, 0 failed")
    }
}
