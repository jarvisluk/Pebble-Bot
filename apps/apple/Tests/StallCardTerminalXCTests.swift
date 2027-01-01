import Foundation
import XCTest
@testable import Pebble

final class StallCardTerminalXCTests: XCTestCase {
    private func makeCard(
        id: String = "card_stall_1",
        code: String? = "task_stalled",
        title: String = "Sub-bot has no new progress",
        fields: [ChatCardField]? = nil,
        status: String = "dismissed",
        resolvedActionId: String? = nil,
        resolvedLabel: String? = nil,
        resolvedReason: String? = nil,
        resultSummary: String? = nil,
        taskId: String? = "tsk_1",
        taskAlias: String? = nil,
        taskTitle: String? = nil
    ) -> ChatCard {
        ChatCard(
            id: id,
            kind: "confirm",
            code: code,
            badge: "May be stalled",
            title: title,
            description: "No new progress.",
            fields: fields,
            settings: nil,
            options: nil,
            selectedOption: nil,
            actions: nil,
            status: status,
            resolvedActionId: resolvedActionId,
            resolvedLabel: resolvedLabel,
            resolvedReason: resolvedReason,
            resultSummary: resultSummary,
            errorText: nil,
            resolvedAt: "2026-12-31T07:10:00Z",
            wakeOnResolve: false,
            continuePrompt: nil,
            taskId: taskId,
            taskAlias: taskAlias,
            taskTitle: taskTitle,
            rippleId: nil
        )
    }

    func testChatCardDecodesResolvedReasonAndLegacyCardsWithoutIt() throws {
        let structuredJSON = """
        {
          "id": "card_new",
          "kind": "confirm",
          "code": "task_stalled",
          "badge": "May be stalled",
          "title": "Sub-bot has no new progress",
          "status": "dismissed",
          "resolvedActionId": "resumed",
          "resolvedLabel": "Resumed",
          "resolvedReason": "resumed",
          "resultSummary": "Task resumed progress (git status)",
          "taskId": "tsk_sync",
          "taskTitle": "Refactor Sync Engine"
        }
        """
        let decoded = try JSONDecoder().decode(ChatCard.self, from: Data(structuredJSON.utf8))
        XCTAssertEqual(decoded.resolvedReason, "resumed")
        XCTAssertEqual(decoded.resolvedActionId, "resumed")
        XCTAssertEqual(decoded.taskTitle, "Refactor Sync Engine")
        XCTAssertEqual(decoded.resultSummary, "Task resumed progress (git status)")

        let legacyJSON = """
        {
          "id": "card_old",
          "kind": "confirm",
          "code": "task_stalled",
          "title": "Sub-bot has no new progress",
          "fields": [{"label": "Task", "value": "Audit DB Indexes"}],
          "status": "dismissed",
          "resolvedActionId": "resumed",
          "resultSummary": "Task resumed producing progress"
        }
        """
        let legacy = try JSONDecoder().decode(ChatCard.self, from: Data(legacyJSON.utf8))
        XCTAssertNil(legacy.resolvedReason)
        XCTAssertNil(legacy.taskTitle)
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: legacy), "Audit DB Indexes")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalState(legacy),
            ActionCardTerminalState(key: "cardTaskStallStatusResumed", tone: .positive)
        )
    }

    func testBotTaskDecodesStallAlertViewAndLegacyTaskWithoutIt() throws {
        let taskWithAlertJSON = """
        {
          "id": "tsk_42",
          "botId": "forge",
          "kind": "worker",
          "title": "Refactor Sync Engine",
          "prompt": "refactor sync",
          "status": "running",
          "stallAlertCardId": "card_42",
          "stallAlert": {
            "cardId": "card_42",
            "status": "dismissed",
            "reason": "resumed",
            "label": "Resumed",
            "summary": "Task resumed progress (go test)",
            "taskTitle": "Refactor Sync Engine",
            "createdAt": "2026-12-31T07:00:00Z",
            "resolvedAt": "2026-12-31T07:05:00Z"
          }
        }
        """
        let task = try JSONDecoder().decode(BotTask.self, from: Data(taskWithAlertJSON.utf8))
        XCTAssertEqual(task.stallAlert?.cardId, "card_42")
        XCTAssertEqual(task.stallAlert?.status, "dismissed")
        XCTAssertEqual(task.stallAlert?.reason, "resumed")
        XCTAssertEqual(task.stallAlert?.label, "Resumed")
        XCTAssertEqual(task.stallAlert?.summary, "Task resumed progress (go test)")
        XCTAssertEqual(task.stallAlert?.taskTitle, "Refactor Sync Engine")
        XCTAssertEqual(task.stallAlert?.resolvedAt, "2026-12-31T07:05:00Z")

        let legacyTaskJSON = """
        {
          "id": "tsk_old",
          "botId": "forge",
          "kind": "worker",
          "prompt": "old task",
          "status": "running"
        }
        """
        let legacyTask = try JSONDecoder().decode(BotTask.self, from: Data(legacyTaskJSON.utf8))
        XCTAssertNil(legacyTask.stallAlert)
    }

    func testTaskAttributionPriorityAndFallbacks() {
        let withTitle = makeCard(taskTitle: "Generate Release Notes")
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: withTitle), "Generate Release Notes")

        let withAliasAndTitle = makeCard(taskAlias: "apple", taskTitle: "Fix stall card UI")
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: withAliasAndTitle), "@apple · Fix stall card UI")

        let withMatchingAliasAndTitle = makeCard(taskAlias: "apple", taskTitle: "@apple")
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: withMatchingAliasAndTitle), "@apple")

        let withFieldOnly = makeCard(
            fields: [ChatCardField(label: "Task", value: "Compile Android APK", mono: nil)],
            taskId: "tsk_apk",
            taskTitle: nil
        )
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: withFieldOnly), "Compile Android APK")

        let withFallbackTitle = makeCard(fields: nil, taskId: "tsk_live", taskTitle: nil)
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskAttribution(for: withFallbackTitle, fallbackTaskTitle: "Live Task Name"),
            "Live Task Name"
        )

        let withTaskIdOnly = makeCard(fields: nil, taskId: "tsk_only_id", taskTitle: nil)
        XCTAssertEqual(ActionCardTerminalLogic.resolveTaskAttribution(for: withTaskIdOnly), "tsk_only_id")

        let emptyAttribution = makeCard(fields: nil, taskId: nil, taskAlias: nil, taskTitle: nil)
        XCTAssertNil(ActionCardTerminalLogic.resolveTaskAttribution(for: emptyAttribution))
    }

    func testTerminalStatusMappingAcrossAllBackendReasons() {
        let cases: [(status: String, reason: String, expectedKey: String, expectedTone: ActionCardTerminalTone)] = [
            ("dismissed", "resumed", "cardTaskStallStatusResumed", .positive),
            ("dismissed", "completed", "cardTaskStallStatusCompleted", .positive),
            ("dismissed", "failed", "cardTaskStallStatusFailed", .danger),
            ("dismissed", "auto_aborted", "cardTaskStallStatusAutoAborted", .danger),
            ("confirmed", "keep_waiting", "cardTaskStallStatusKeepWaiting", .positive),
            ("confirmed", "stop", "cardTaskStallStatusStopped", .neutral),
            ("confirmed", "redispatch", "cardTaskStallStatusRedispatched", .positive),
            ("confirmed", "resume", "cardTaskStallStatusResumed", .positive),
            ("dismissed", "cancelled", "cardStatusDismissed", .neutral),
        ]
        for tc in cases {
            let card = makeCard(status: tc.status, resolvedActionId: tc.reason, resolvedReason: tc.reason)
            let state = ActionCardTerminalLogic.resolveTaskCardTerminalState(card)
            XCTAssertEqual(
                state,
                ActionCardTerminalState(key: tc.expectedKey, tone: tc.expectedTone),
                "Expected (\(tc.expectedKey), \(tc.expectedTone)) for reason=\(tc.reason)"
            )
        }

        let recoveryCard = makeCard(code: "task_recovery_confirm", status: "confirmed", resolvedReason: "resume")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalState(recoveryCard),
            ActionCardTerminalState(key: "cardTaskStallStatusResumed", tone: .positive)
        )

        let pendingCard = makeCard(status: "pending", resolvedReason: nil)
        XCTAssertNil(ActionCardTerminalLogic.resolveTaskCardTerminalState(pendingCard))

        let unrelatedCard = makeCard(code: "dream_global_rule", status: "dismissed", resolvedReason: "resumed")
        XCTAssertNil(ActionCardTerminalLogic.resolveTaskCardTerminalState(unrelatedCard))
    }

    func testLegacySummaryAndStatusFallbacks() {
        let legacyAutoAborted = makeCard(
            status: "dismissed",
            resolvedActionId: nil,
            resolvedLabel: nil,
            resolvedReason: nil,
            resultSummary: "Auto-stopped after 30m with no progress"
        )
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalState(legacyAutoAborted),
            ActionCardTerminalState(key: "cardTaskStallStatusAutoAborted", tone: .danger)
        )

        let legacyPlainDismissed = makeCard(
            status: "dismissed",
            resolvedActionId: nil,
            resolvedLabel: nil,
            resolvedReason: nil,
            resultSummary: nil
        )
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalState(legacyPlainDismissed),
            ActionCardTerminalState(key: "cardStatusDismissed", tone: .neutral)
        )
    }

    func testTerminalDetailFormattingAndRedundancySuppression() {
        let stubTranslate: (String, [String: String]) -> String = { key, vars in
            if key == "cardTaskStallDetailResumedAction", let act = vars["action"] {
                return "Resumed progress (\(act))"
            }
            if key == "cardTaskStallDetailResumed" {
                return "Task resumed producing progress"
            }
            return key
        }

        let resumedAction = makeCard(resolvedReason: "resumed", resultSummary: "Task resumed progress (git status)")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(resumedAction, statusKey: "cardTaskStallStatusResumed", translate: stubTranslate),
            "Resumed progress (git status)"
        )

        let resumedGeneric = makeCard(resolvedReason: "resumed", resultSummary: "Task resumed producing progress")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(resumedGeneric, statusKey: "cardTaskStallStatusResumed", translate: stubTranslate),
            "Task resumed producing progress"
        )

        let completedBoilerplate = makeCard(resolvedReason: "completed", resultSummary: "Task completed")
        XCTAssertNil(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(completedBoilerplate, statusKey: "cardTaskStallStatusCompleted", translate: stubTranslate)
        )

        let keepWaitingBoilerplate = makeCard(status: "confirmed", resolvedReason: "keep_waiting", resultSummary: "Kept waiting")
        XCTAssertNil(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(keepWaitingBoilerplate, statusKey: "cardTaskStallStatusKeepWaiting", translate: stubTranslate)
        )

        let keepWaitingExtended = makeCard(status: "confirmed", resolvedReason: "keep_waiting", resultSummary: "Continuing to wait (+25m)")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(keepWaitingExtended, statusKey: "cardTaskStallStatusKeepWaiting", translate: stubTranslate),
            "Continuing to wait (+25m)"
        )

        let failedWithCause = makeCard(resolvedReason: "failed", resultSummary: "Task failed: upstream compile failed")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(failedWithCause, statusKey: "cardTaskStallStatusFailed", translate: stubTranslate),
            "Task failed: upstream compile failed"
        )

        let stoppedBoilerplate = makeCard(status: "confirmed", resolvedReason: "stop", resultSummary: "Stopped")
        XCTAssertNil(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(stoppedBoilerplate, statusKey: "cardTaskStallStatusStopped", translate: stubTranslate)
        )

        let redispatchedWithId = makeCard(status: "confirmed", resolvedReason: "redispatch", resultSummary: "Re-dispatched (tsk_new_2)")
        XCTAssertEqual(
            ActionCardTerminalLogic.resolveTaskCardTerminalDetail(redispatchedWithId, statusKey: "cardTaskStallStatusRedispatched", translate: stubTranslate),
            "Re-dispatched (tsk_new_2)"
        )
    }

    func testLocalizedNoticeDecodingAndFormatting() throws {
        let msgJSON = """
        {
          "id": "msg_reset_1",
          "botId": "alpha",
          "role": "system",
          "from": "system",
          "text": "Session reset (previous: ses_42). Workspace and memory/ preserved.",
          "notice": { "code": "session_reset", "params": { "sessionId": "ses_42" } }
        }
        """
        let decodedMsg = try JSONDecoder().decode(ChatMessage.self, from: Data(msgJSON.utf8))
        XCTAssertEqual(decodedMsg.notice?.code, "session_reset")
        XCTAssertEqual(decodedMsg.notice?.params?["sessionId"], "ses_42")

        let taskJSON = """
        {
          "id": "tsk_wait_1",
          "botId": "alpha",
          "kind": "worker",
          "prompt": "build",
          "status": "queued",
          "currentAction": "waiting_deps",
          "statusReason": { "code": "waiting_deps" }
        }
        """
        let decodedTask = try JSONDecoder().decode(BotTask.self, from: Data(taskJSON.utf8))
        XCTAssertTrue(decodedTask.isWaitingOnDeps)
        XCTAssertEqual(decodedTask.statusReason?.code, "waiting_deps")

        let respJSON = """
        { "text": "No active session to reset.", "notice": { "code": "session_reset_none" } }
        """
        let decodedResp = try JSONDecoder().decode(TextResp.self, from: Data(respJSON.utf8))
        XCTAssertEqual(decodedResp.notice?.code, "session_reset_none")

        let prevLang = L.lang
        defer { L.lang = prevLang }
        L.lang = "zh-CN"
        let tVars: (String, [String: String]) -> String = { k, vars in vars.isEmpty ? L.t(k) : L.t(k, vars) }

        XCTAssertEqual(apiErrorCodeToI18nKey("bot_queue_full"), "apiErrBotQueueFull")
        XCTAssertEqual(apiErrorCodeToI18nKey("hub_draining"), "apiErrHubDraining")

        let resetZh = formatLocalizedNotice(decodedMsg.notice, fallbackText: decodedMsg.body, t: tVars)
        XCTAssertEqual(resetZh, L.t("noticeSessionReset", ["sessionId": "ses_42"]))
        XCTAssertEqual(formatLocalizedNotice(nil, fallbackText: "Stopped", t: tVars), L.t("noticeTurnStopped"))
        XCTAssertEqual(formatLocalizedNotice(nil, fallbackText: "No response returned.", t: tVars), L.t("noticeNoResponse"))

        let offlineReason = formatTaskStatusReason(
            LocalizedNotice(code: "host_offline", params: ["host": "mac-mini", "branch": "feat/a"]),
            fallbackText: nil,
            t: tVars
        )
        XCTAssertEqual(offlineReason, L.t("taskReasonHostOfflineBranch", ["host": "mac-mini", "branch": "feat/a"]))
        XCTAssertEqual(localizeTaskReasonText("Cancelled by user", t: tVars), L.t("taskReasonCancelledByUser"))

        let errParsed = parseChatError("Task failed: task runner fenced out without an active replacement runner")
        XCTAssertEqual(errParsed.taskKind, "failed")
        XCTAssertEqual(formatChatErrorTitle(errParsed, t: tVars), L.t("chatErrorTaskFailedTitle"))
        XCTAssertEqual(
            formatChatErrorPill(errParsed, t: tVars),
            L.t("chatErrorTaskFailed", ["summary": L.t("taskReasonFencedOrphan")])
        )
    }
}
