import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum WorktreeContractTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectNil<T>(
        _ actual: T?,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == nil {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: nil\n  actual:   \(String(describing: actual))\n", stderr)
        }
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ json: String, _ label: String) -> T? {
        do {
            let value = try JSONDecoder().decode(T.self, from: Data(json.utf8))
            passed += 1
            return value
        } catch {
            failed += 1
            fputs("FAIL [\(label)] decode error: \(error)\n", stderr)
            return nil
        }
    }

    static func main() {
        if let task = decode(
            BotTask.self,
            """
            {
              "id": "task-1",
              "botId": "bot-1",
              "kind": "worker",
              "prompt": "Fix bug",
              "status": "waiting",
              "isolation": "worktree",
              "worktreeBranch": "pebble/rip1-author",
              "branch": "legacy-branch",
              "worktreePath": "/tmp/pebble/wt-1",
              "baseRef": "refs/pebble/base/task-1",
              "checkpointRef": "refs/pebble/checkpoints/task-1"
            }
            """,
            "decode BotTask with worktreeBranch"
        ) {
            expectEqual(task.worktreeBranch, "pebble/rip1-author", "BotTask.worktreeBranch decoded")
            expectEqual(task.branch, "legacy-branch", "BotTask.branch decoded")
            expectEqual(task.effectiveWorktreeBranch, "pebble/rip1-author", "effectiveWorktreeBranch prefers worktreeBranch")
            expectEqual(task.worktreePath, "/tmp/pebble/wt-1", "BotTask.worktreePath decoded")
        }

        if let legacyTask = decode(
            BotTask.self,
            """
            {
              "id": "task-2",
              "botId": "bot-1",
              "kind": "worker",
              "prompt": "Legacy server task",
              "status": "completed",
              "isolation": "worktree",
              "worktreeBranch": "   ",
              "branch": "pebble/legacy-1"
            }
            """,
            "decode BotTask with legacy branch fallback"
        ) {
            expectEqual(legacyTask.effectiveWorktreeBranch, "pebble/legacy-1", "effectiveWorktreeBranch falls back to branch when worktreeBranch blank")
        }

        if let plainTask = decode(
            BotTask.self,
            """
            {
              "id": "task-3",
              "botId": "bot-1",
              "kind": "worker",
              "prompt": "Shared task",
              "status": "completed",
              "isolation": "current"
            }
            """,
            "decode BotTask without branches"
        ) {
            expectNil(plainTask.effectiveWorktreeBranch, "effectiveWorktreeBranch is nil when absent")
        }

        if let diff = decode(
            TaskDiffResult.self,
            """
            {
              "taskId": "task-1",
              "branch": "pebble/rip1-author",
              "worktreePath": "/tmp/pebble/wt-1",
              "checkpointRef": "refs/pebble/checkpoints/task-1",
              "files": [
                {"path": "Sources/App.swift", "status": "M", "additions": 12, "deletions": 3},
                {"path": "Assets/icon.png", "status": "A", "binary": true}
              ],
              "patch": "diff --git a/Sources/App.swift b/Sources/App.swift\\n+let ok = true\\n",
              "truncated": true
            }
            """,
            "decode TaskDiffResult with binary file and truncated flag"
        ) {
            expectEqual(diff.taskId, "task-1", "TaskDiffResult.taskId")
            expectEqual(diff.branch, "pebble/rip1-author", "TaskDiffResult.branch")
            expectEqual(diff.truncated, true, "TaskDiffResult.truncated")
            expectEqual(diff.files.count, 2, "TaskDiffResult.files count")
            expectNil(diff.files[0].binary, "text file binary is nil")
            expectEqual(diff.files[1].binary, true, "binary file binary is true")
        }

        if let landed = decode(
            TaskLandResult.self,
            """
            {
              "taskId": "task-1",
              "landed": true,
              "clean": false,
              "branch": "pebble/rip1-author",
              "targetBranch": "feat/worktree-v2",
              "commitSha": "abc1234",
              "appliedFiles": ["a.swift", "b.swift"],
              "removedWorktree": true
            }
            """,
            "decode TaskLandResult landed to targetBranch"
        ) {
            expectEqual(landed.taskId, "task-1", "TaskLandResult.taskId")
            expectEqual(landed.landed, true, "TaskLandResult.landed")
            expectEqual(landed.clean, false, "TaskLandResult.clean")
            expectEqual(landed.branch, "pebble/rip1-author", "TaskLandResult.branch")
            expectEqual(landed.targetBranch, "feat/worktree-v2", "TaskLandResult.targetBranch")
            expectEqual(landed.commitSha, "abc1234", "TaskLandResult.commitSha")
            expectEqual(landed.appliedFiles, ["a.swift", "b.swift"], "TaskLandResult.appliedFiles")
            expectEqual(landed.removedWorktree, true, "TaskLandResult.removedWorktree")
            expectNil(landed.conflicts, "TaskLandResult.conflicts nil on success")
        }

        if let cleanLand = decode(
            TaskLandResult.self,
            """
            {
              "taskId": "task-2",
              "landed": true,
              "clean": true,
              "branch": "pebble/rip1-noop"
            }
            """,
            "decode TaskLandResult clean no-op"
        ) {
            expectEqual(cleanLand.landed, true, "clean TaskLandResult.landed")
            expectEqual(cleanLand.clean, true, "clean TaskLandResult.clean")
            expectNil(cleanLand.appliedFiles, "clean TaskLandResult.appliedFiles nil")
        }

        if let ripple = decode(
            Ripple.self,
            """
            {
              "id": "rip-1",
              "botId": "bot-1",
              "title": "Worktree Hardening",
              "goal": "Align clients",
              "status": "active",
              "workdir": "/Users/dev/project",
              "repoRoot": "/Users/dev/project",
              "targetBranch": "feat/worktree-integration",
              "targetWorktreePath": "/tmp/pebble/rip-1-target",
              "setupCmd": "npm ci"
            }
            """,
            "decode Ripple with project workdir and targetBranch"
        ) {
            expectEqual(ripple.workdir, "/Users/dev/project", "Ripple.workdir")
            expectEqual(ripple.repoRoot, "/Users/dev/project", "Ripple.repoRoot")
            expectEqual(ripple.targetBranch, "feat/worktree-integration", "Ripple.targetBranch")
            expectEqual(ripple.targetWorktreePath, "/tmp/pebble/rip-1-target", "Ripple.targetWorktreePath")
            expectEqual(ripple.setupCmd, "npm ci", "Ripple.setupCmd")
        }

        let conflictJSON = Data("""
        {
          "code": "land_conflict",
          "error": "worktree changes conflict with main workspace",
          "branch": "pebble/rip1-w1",
          "conflicts": ["Sources/A.swift", "Sources/B.swift"]
        }
        """.utf8)
        let conflictErr = HubError.fromHTTPResponse(status: 409, data: conflictJSON)
        expectEqual(conflictErr.status, 409, "409 conflict status")
        expectEqual(conflictErr.code, "land_conflict", "409 conflict code")
        expectEqual(conflictErr.message, "worktree changes conflict with main workspace", "409 conflict message")
        expectEqual(conflictErr.branch, "pebble/rip1-w1", "409 conflict branch")
        expectEqual(conflictErr.conflicts, ["Sources/A.swift", "Sources/B.swift"], "409 conflict files")
        expectEqual(conflictErr.isLandConflict, true, "409 conflict isLandConflict")
        expectEqual(conflictErr.isUnlandedWorktreeChanges, false, "409 conflict is not unlanded")

        let legacyConflictJSON = Data("""
        {
          "error": "patch failed",
          "conflicts": ["README.md"]
        }
        """.utf8)
        let legacyConflictErr = HubError.fromHTTPResponse(status: 409, data: legacyConflictJSON)
        expectEqual(legacyConflictErr.code, "land_conflict", "legacy 409 conflict infers land_conflict code")
        expectEqual(legacyConflictErr.conflicts, ["README.md"], "legacy 409 conflict files")
        expectEqual(legacyConflictErr.isLandConflict, true, "legacy 409 conflict isLandConflict")

        let unlandedJSON = Data("""
        {
          "code": "worktree_unlanded_changes",
          "error": "member @author has 2 unlanded modified file(s)",
          "files": ["Models.swift", "API.swift"],
          "branch": "pebble/rip1-author"
        }
        """.utf8)
        let unlandedErr = HubError.fromHTTPResponse(status: 409, data: unlandedJSON)
        expectEqual(unlandedErr.status, 409, "409 unlanded status")
        expectEqual(unlandedErr.code, "worktree_unlanded_changes", "409 unlanded code")
        expectEqual(unlandedErr.files, ["Models.swift", "API.swift"], "409 unlanded files")
        expectEqual(unlandedErr.branch, "pebble/rip1-author", "409 unlanded branch")
        expectEqual(unlandedErr.isUnlandedWorktreeChanges, true, "409 unlanded helper")

        let plainErr = HubError.fromHTTPResponse(status: 500, data: Data("internal error".utf8))
        expectEqual(plainErr.status, 500, "non-JSON 500 status")
        expectEqual(plainErr.message, "HTTP 500", "non-JSON 500 fallback message")
        expectEqual(plainErr.code, "", "non-JSON 500 empty code")
        expectNil(plainErr.conflicts, "non-JSON 500 nil conflicts")
        expectNil(plainErr.files, "non-JSON 500 nil files")
        expectNil(plainErr.branch, "non-JSON 500 nil branch")

        let messageCases: [(String, String, Bool)] = [
            ("worker", "running", true),
            ("worker", "completed", true),
            ("worker", "failed", true),
            ("worker", "cancelled", false),
            ("desktop", "running", true),
            ("desktop", "queued", true),
            ("desktop", "waiting_takeover", true),
            ("desktop", "completed", false),
            ("desktop", "failed", false),
            ("desktop", "cancelled", false),
            ("routine", "running", false),
            ("routine", "completed", false),
        ]
        for (kind, status, expected) in messageCases {
            if let tk = decode(
                BotTask.self,
                #"{"id":"t","botId":"b","kind":"\#(kind)","prompt":"p","status":"\#(status)"}"#,
                "decode BotTask \(kind)/\(status)"
            ) {
                expectEqual(tk.canAcceptMessages, expected, "canAcceptMessages \(kind)/\(status)")
            }
        }

        if failed > 0 {
            fputs("WorktreeContractTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("WorktreeContractTests: \(passed) passed, 0 failed")
    }
}
