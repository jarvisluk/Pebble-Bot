package ai.pebble.android
import ai.pebble.android.data.BotTask; import ai.pebble.android.data.HubException; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.Ripple; import ai.pebble.android.data.TaskDiffResult; import ai.pebble.android.data.TaskLandResult; import ai.pebble.android.data.parseHubErrorDetails; import ai.pebble.android.i18n.L; import ai.pebble.android.ui.desktop.formatLandSuccessMessage; import ai.pebble.android.ui.desktop.formatWaitingOnDepsSummary; import ai.pebble.android.ui.desktop.isMemberWaitingOnDeps; import ai.pebble.android.ui.desktop.isUnlandedWorktreeError; import ai.pebble.android.ui.desktop.rippleMemberRepoBadge; import ai.pebble.android.ui.desktop.summarizeRippleMembers; import ai.pebble.android.ui.desktop.taskCanLand; import ai.pebble.android.ui.desktop.taskCanRollback; import ai.pebble.android.ui.desktop.taskHasWorktreeInfo; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class WorktreeContractTest {
    @Test fun botTaskDecodesWorktreeBranchAndResolvesEffectiveBranch() {
        val modern = HubJson.decodeFromString<BotTask>(
            """{"id":"t1","botId":"b1","kind":"worker","status":"waiting","isolation":"worktree","worktreeBranch":"pebble/r1-worker","worktreePath":"/tmp/wt/t1"}""",
        )
        assertEquals("pebble/r1-worker", modern.worktreeBranch); assertEquals("pebble/r1-worker", modern.effectiveWorktreeBranch)
        val legacy = HubJson.decodeFromString<BotTask>(
            """{"id":"t2","botId":"b1","kind":"worker","status":"waiting","isolation":"worktree","branch":"pebble/legacy-t2","worktreePath":"/tmp/wt/t2"}""",
        )
        assertNull(legacy.worktreeBranch); assertEquals("pebble/legacy-t2", legacy.effectiveWorktreeBranch); val bothBlank = BotTask(id = "t3", botId = "b1", kind = "worker", branch = "  ", worktreeBranch = ""); assertNull(bothBlank.effectiveWorktreeBranch)
    }
    @Test fun taskDiffAndLandResultDecodeBackendWireContract() {
        val diff = HubJson.decodeFromString<TaskDiffResult>(
            """{
                "taskId":"tsk_1",
                "branch":"pebble/r1-a",
                "worktreePath":"/var/pebble/wt/tsk_1",
                "checkpointRef":"refs/pebble/checkpoints/tsk_1",
                "files":[
                    {"path":"README.md","status":"M","additions":3,"deletions":1},
                    {"path":"logo.png","status":"A","binary":true}
                ],
                "patch":"diff --git a/README.md b/README.md",
                "truncated":true
            }""",
        )
        assertEquals(true, diff.truncated); assertEquals(2, diff.files.size); assertEquals(null, diff.files[0].binary); assertEquals(true, diff.files[1].binary)
        val land = HubJson.decodeFromString<TaskLandResult>(
            """{
                "taskId":"tsk_1",
                "landed":true,
                "clean":false,
                "branch":"pebble/r1-a",
                "targetBranch":"feat/wave-2",
                "commitSha":"abc1234",
                "appliedFiles":["a.kt","b.kt","c.kt"],
                "removedWorktree":true
            }""",
        )
        assertEquals("tsk_1", land.taskId); assertTrue(land.landed); assertEquals(false, land.clean); assertEquals("pebble/r1-a", land.branch); assertEquals("feat/wave-2", land.targetBranch); assertEquals("abc1234", land.commitSha); assertEquals(listOf("a.kt", "b.kt", "c.kt"), land.appliedFiles); assertEquals(true, land.removedWorktree); assertNull(land.error)
    }
    @Test fun rippleDecodesExternalProjectAndTargetBranchFields() {
        val ripple = HubJson.decodeFromString<Ripple>(
            """{
                "id":"rpl_1",
                "botId":"b1",
                "title":"Wave 2",
                "status":"active",
                "workdir":"/Users/dev/project/sub",
                "repoRoot":"/Users/dev/project",
                "targetBranch":"pebble/wave-2",
                "targetWorktreePath":"/var/pebble/wt/target-rpl_1",
                "setupCmd":"npm ci"
            }""",
        )
        assertEquals("/Users/dev/project/sub", ripple.workdir); assertEquals("/Users/dev/project", ripple.repoRoot); assertEquals("pebble/wave-2", ripple.targetBranch); assertEquals("/var/pebble/wt/target-rpl_1", ripple.targetWorktreePath); assertEquals("npm ci", ripple.setupCmd)
    }
    @Test fun parseHubErrorDetailsDecodes409ConflictAndUnlandedPayloads() {
        val landConflict = parseHubErrorDetails(
            """{
                "code":"land_conflict",
                "error":"worktree changes conflict with main workspace",
                "branch":"pebble/r1-worker",
                "conflicts":["src/Main.kt","README.md"]
            }""".toByteArray(),
        )
        assertEquals("land_conflict", landConflict.code); assertEquals("worktree changes conflict with main workspace", landConflict.message); assertEquals("pebble/r1-worker", landConflict.branch); assertEquals(listOf("src/Main.kt", "README.md"), landConflict.conflicts); assertTrue(landConflict.files.isEmpty())
        val unlanded = parseHubErrorDetails(
            """{
                "code":"worktree_unlanded_changes",
                "error":"member @worker has 2 unlanded modified file(s)",
                "branch":"pebble/r1-worker",
                "files":["app/A.kt","app/B.kt"]
            }""".toByteArray(),
        )
        assertEquals("worktree_unlanded_changes", unlanded.code); assertEquals(listOf("app/A.kt", "app/B.kt"), unlanded.files); assertEquals("pebble/r1-worker", unlanded.branch); val ex = HubException(message = unlanded.message ?: "HTTP 409", status = 409, code = unlanded.code, conflicts = unlanded.conflicts, files = unlanded.files, branch = unlanded.branch); assertTrue(isUnlandedWorktreeError(ex)); assertTrue(isUnlandedWorktreeError(HubException("member has unlanded changes", status = 400))); assertFalse(isUnlandedWorktreeError(HubException("network timeout", status = 500))); val nonJson = parseHubErrorDetails("plain text error".toByteArray()); assertNull(nonJson.message); assertEquals("", nonJson.code); assertTrue(nonJson.conflicts.isEmpty())
    }
    @Test fun worktreeGatingAndLandSuccessFormattingMatchBackendRules() {
        val activeWorktree = BotTask(id = "t1", botId = "b1", kind = "worker", status = "waiting", isolation = "worktree", worktreePath = "/tmp/wt/t1"); assertTrue(taskHasWorktreeInfo(activeWorktree)); assertTrue(taskCanLand(activeWorktree)); assertFalse(taskCanRollback(activeWorktree, null)); val retiredWorktree = activeWorktree.copy(status = "completed", worktreePath = ""); assertFalse(taskHasWorktreeInfo(retiredWorktree)); assertFalse(taskCanLand(retiredWorktree)); assertFalse(taskCanRollback(retiredWorktree, null)); val tempDirTask = BotTask(id = "t2", botId = "b1", kind = "worker", status = "completed", isolation = "temp_dir", worktreePath = "/tmp/task-dirs/t2"); assertFalse(taskHasWorktreeInfo(tempDirTask)); assertFalse(taskCanLand(tempDirTask)); assertFalse(taskCanRollback(tempDirTask, null)); val terminalWorktreeNoCheckpoint = activeWorktree.copy(status = "failed", checkpointRef = null); assertTrue(taskHasWorktreeInfo(terminalWorktreeNoCheckpoint)); assertFalse(taskCanLand(terminalWorktreeNoCheckpoint)); assertTrue(taskCanRollback(terminalWorktreeNoCheckpoint, null)); val currentWithCheckpoint = BotTask(id = "t3", botId = "b1", kind = "worker", status = "completed", isolation = "current", checkpointRef = "refs/pebble/checkpoints/t3"); assertTrue(taskHasWorktreeInfo(currentWithCheckpoint))
        assertFalse(taskCanLand(currentWithCheckpoint)); assertTrue(taskCanRollback(currentWithCheckpoint, null)); val prevLang = L.lang
        try { L.lang = "en"; assertEquals("No changes to land", formatLandSuccessMessage(TaskLandResult(taskId = "t1", landed = true, clean = true), L::t)); assertEquals("Landed 2 file(s) to feat/worktree", formatLandSuccessMessage(TaskLandResult(taskId = "t1", landed = true, appliedFiles = listOf("a.kt", "b.kt"), targetBranch = "feat/worktree"), L::t)); assertEquals("Landed 3 file(s) to main workspace", formatLandSuccessMessage(TaskLandResult(taskId = "t1", landed = true, appliedFiles = listOf("a.kt", "b.kt", "c.kt")), L::t)) } finally { L.lang = prevLang }
    }
    @Test fun rippleDecodesWaitingDepsAndCrossRepoFieldsAndFormatsHints() {
        val ripple = HubJson.decodeFromString<Ripple>(
            """{
                "id":"rpl_dag",
                "botId":"b1",
                "title":"Cross-repo DAG",
                "status":"active",
                "projectId":"bot-hub",
                "workdir":"/srv/bot-hub",
                "targetBranch":"pebble/dag-1",
                "landToMain":false,
                "waitingDepsCount":1,
                "members":[
                    {"id":"t_up","botId":"b1","kind":"worker","status":"running","alias":"kit","projectId":"pebble-kit","workdir":"/srv/pebble-kit","targetBranch":"feat/kit"},
                    {"id":"t_dn","botId":"b1","kind":"worker","status":"queued","alias":"verify","role":"verifier","currentAction":"waiting_deps","dependsOnAliases":["kit"],"waitingOnDeps":["kit"]}
                ]
            }""",
        )
        assertEquals("bot-hub", ripple.projectId)
        assertEquals(false, ripple.landToMain)
        assertEquals(1, ripple.waitingDepsCount)
        val members = ripple.members.orEmpty()
        assertEquals(2, members.size)
        val up = members[0]
        val dn = members[1]
        assertFalse(isMemberWaitingOnDeps(up))
        assertTrue(isMemberWaitingOnDeps(dn))
        assertEquals("Waiting on prerequisites: @kit", formatWaitingOnDepsSummary(dn, "Waiting on prerequisites"))
        assertEquals("pebble-kit · feat/kit", rippleMemberRepoBadge(up, ripple))
        assertEquals("", rippleMemberRepoBadge(dn, ripple))
        val summary = summarizeRippleMembers(members)
        assertEquals(1, summary.runningAnyCount)
        assertEquals(0, summary.runningReviewsCount)
    }
}
