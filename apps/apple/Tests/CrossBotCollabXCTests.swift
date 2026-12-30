import XCTest
@testable import Pebble

final class CrossBotCollabXCTests: XCTestCase {
    @MainActor
    func testCrossBotCollabExcludedFromSubBotSummariesDockAndSummaryChannel() throws {
        let collabRunningJSON = """
        {
          "id": "cb_run",
          "botId": "worker",
          "kind": "worker",
          "prompt": "Cross-bot running",
          "status": "running",
          "replyToBotId": "flint",
          "replyDelivery": "wake"
        }
        """
        let collabBlockedJSON = """
        {
          "id": "cb_blk",
          "botId": "worker",
          "kind": "worker",
          "prompt": "Cross-bot blocked",
          "status": "waiting_approval",
          "replyToBotId": "flint",
          "replyDelivery": "record"
        }
        """
        let collabRunning = try JSONDecoder().decode(BotTask.self, from: Data(collabRunningJSON.utf8))
        let collabBlocked = try JSONDecoder().decode(BotTask.self, from: Data(collabBlockedJSON.utf8))
        XCTAssertTrue(collabRunning.isCrossBotCollab)
        XCTAssertEqual(collabRunning.replyToBotId, "flint")
        XCTAssertEqual(collabRunning.replyDelivery, "wake")
        XCTAssertTrue(collabBlocked.isCrossBotCollab)

        let regularWorker = BotTask(id: "reg_run", botId: "worker", kind: "worker", prompt: "Regular worker", status: "running")
        let regularDesktop = BotTask(id: "reg_blk", botId: "worker", kind: "desktop", prompt: "Regular desktop", status: "waiting_takeover")
        var regularRipple = BotTask(id: "reg_rpl", botId: "worker", kind: "worker", prompt: "Ripple worker", status: "running")
        regularRipple.rippleId = "rpl_1"
        let regularRoutine = BotTask(id: "reg_rt", botId: "worker", kind: "routine", prompt: "Nightly", status: "queued")
        let regularDone = BotTask(id: "reg_done", botId: "worker", kind: "worker", prompt: "Done", status: "completed")

        let mixed = [collabRunning, collabBlocked, regularWorker, regularDesktop, regularRipple, regularRoutine, regularDone]

        let summary = subBotHeaderSummary(mixed)
        XCTAssertEqual(summary.runningCount, 3)
        XCTAssertEqual(summary.blockedCount, 1)
        XCTAssertEqual(summary.totalLiveCount, 4)
        XCTAssertEqual(summary.firstRunning?.id, "reg_run")
        XCTAssertEqual(summary.firstBlocked?.id, "reg_blk")

        let dock = blockedTasksForDock(mixed)
        XCTAssertEqual(dock.map(\.id), ["reg_blk"])

        let channel = BotTaskSummaryChannel()
        channel.sync(from: mixed)
        XCTAssertEqual(channel.headerSummary, summary)
        XCTAssertEqual(channel.blockedDockTasks.map(\.id), ["reg_blk"])
        XCTAssertEqual(channel.liveStandaloneTasks.map(\.id), ["reg_run", "reg_blk", "reg_rt"])

        let crossBotOnly = [collabRunning, collabBlocked]
        let emptySummary = subBotHeaderSummary(crossBotOnly)
        XCTAssertEqual(emptySummary.runningCount, 0)
        XCTAssertEqual(emptySummary.blockedCount, 0)
        XCTAssertEqual(emptySummary.totalLiveCount, 0)
        XCTAssertNil(emptySummary.firstRunning)
        XCTAssertNil(emptySummary.firstBlocked)
        XCTAssertTrue(blockedTasksForDock(crossBotOnly).isEmpty)

        channel.sync(from: crossBotOnly)
        XCTAssertEqual(channel.headerSummary.totalLiveCount, 0)
        XCTAssertTrue(channel.blockedDockTasks.isEmpty)
        XCTAssertTrue(channel.liveStandaloneTasks.isEmpty)
    }
}
