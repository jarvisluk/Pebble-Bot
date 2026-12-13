package ai.pebble.android

import ai.pebble.android.data.BotActivityNotificationPlan
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotUpdate
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.CloneActivityTracker
import ai.pebble.android.data.ClusterJoinPreviewResponse
import ai.pebble.android.data.ClusterJoinRequest
import ai.pebble.android.data.ClusterJoinResponse
import ai.pebble.android.data.CreateBotRequest
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.JoinResolutionChoice
import ai.pebble.android.data.PendingApproval
import ai.pebble.android.data.PendingQuestion
import ai.pebble.android.data.ScreenState
import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.isWorkingCloneStatus
import ai.pebble.android.data.mapToJsonObject
import ai.pebble.android.data.parseHubErrorDetails
import ai.pebble.android.data.pickLastPreviewMessage
import ai.pebble.android.data.shouldSuppressAgentReplyPreview
import ai.pebble.android.i18n.enStrings
import ai.pebble.android.i18n.zhStrings
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.cloneAttributionBadgeText
import ai.pebble.android.ui.chat.findLiveTurnInsertIndex
import ai.pebble.android.ui.chat.orderMessagesForDisplay
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.DesktopV2Protocol
import ai.pebble.android.ui.desktop.SubBotStreamItem
import ai.pebble.android.ui.desktop.buildLiveTaskSteps
import ai.pebble.android.ui.desktop.findSubBotLiveInsertIndex
import ai.pebble.android.ui.desktop.parseControlTextMessage
import ai.pebble.android.ui.settings.clusterJoinStatusLabel
import ai.pebble.android.ui.settings.clusterJoinStrategyLabel
import ai.pebble.android.ui.settings.formatClusterJoinSuccessMessage
import ai.pebble.android.ui.settings.strategyNeedsRenameId
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class P15FeaturesTest {

    private fun fakeTranslate(key: String, vars: Map<String, Any> = emptyMap()): String {
        var s = enStrings[key] ?: key
        for ((k, v) in vars) {
            s = s.replace("{$k}", v.toString())
        }
        return s
    }

    @Test
    fun botAllowedProjectsDtoAndPatchContractRespectNullVsEmptyList() {
        val restricted = HubJson.decodeFromString<BotStatus>(
            """{"id":"coder","name":"Coder","busy":true,"queued":2,"allowedProjects":["proj-a","proj-b"]}""",
        )
        assertEquals(2, restricted.queued)
        assertEquals(listOf("proj-a", "proj-b"), restricted.allowedProjects)

        val unrestricted = HubJson.decodeFromString<BotStatus>(
            """{"id":"helper","busy":false,"queued":0}""",
        )
        assertEquals(0, unrestricted.queued)
        assertNull(unrestricted.allowedProjects)

        // CreateBotRequest omits empty/null allowedProjects and normalizes non-empty list.
        val createUnrestricted = CreateBotRequest(id = "b1", name = "B1", harness = "codex", allowedProjects = emptyList())
        assertFalse(createUnrestricted.toBodyMap().containsKey("allowedProjects"))

        val createRestricted = CreateBotRequest(
            id = "b2",
            name = "B2",
            harness = "codex",
            allowedProjects = listOf(" proj-a ", "proj-b", "proj-a", ""),
        )
        assertEquals(listOf("proj-a", "proj-b"), createRestricted.toBodyMap()["allowedProjects"])

        // BotUpdate: null omits field (leaves server unchanged); emptyList() explicitly emits [].
        val patchUnchanged = BotUpdate(name = "Renamed", allowedProjects = null).toBodyMap()
        assertFalse("null allowedProjects must be omitted", patchUnchanged.containsKey("allowedProjects"))

        val patchClear = BotUpdate(allowedProjects = emptyList()).toBodyMap()
        assertTrue("emptyList allowedProjects must be present", patchClear.containsKey("allowedProjects"))
        val clearJson = mapToJsonObject(patchClear)
        assertEquals(0, clearJson["allowedProjects"]!!.jsonArray.size)

        val patchSet = BotUpdate(allowedProjects = listOf("p1", "p2", "p1")).toBodyMap()
        val setJson = mapToJsonObject(patchSet)
        assertEquals(
            listOf("p1", "p2"),
            setJson["allowedProjects"]!!.jsonArray.map { it.jsonPrimitive.content },
        )
    }

    @Test
    fun cloneAttributionDecodesAndFormatsAliasThenTitleThenTaskId() {
        val approval = HubJson.decodeFromString<PendingApproval>(
            """
            {
              "id": "apr_1",
              "botId": "coder",
              "botName": "Coder",
              "taskId": "tsk_42",
              "taskAlias": "planner",
              "taskTitle": "Audit API layer",
              "rippleId": "rpl_9",
              "toolName": "bash",
              "kind": "shell",
              "summary": "git status"
            }
            """.trimIndent(),
        )
        assertEquals("planner", approval.taskAlias)
        assertEquals("Audit API layer", approval.taskTitle)
        assertEquals("rpl_9", approval.rippleId)

        val question = HubJson.decodeFromString<PendingQuestion>(
            """
            {
              "id": "q_1",
              "botId": "coder",
              "taskId": "tsk_77",
              "taskTitle": "Database migration",
              "rippleId": "rpl_3",
              "title": "Confirm target",
              "fields": []
            }
            """.trimIndent(),
        )
        assertNull(question.taskAlias)
        assertEquals("Database migration", question.taskTitle)
        assertEquals("rpl_3", question.rippleId)

        assertEquals(
            "From @planner",
            cloneAttributionBadgeText("planner", "Audit API layer", "tsk_42", ::fakeTranslate),
        )
        assertEquals(
            "From @planner",
            cloneAttributionBadgeText("@planner", "Audit API layer", "tsk_42", ::fakeTranslate),
        )
        assertEquals(
            "Sub-bot: Database migration",
            cloneAttributionBadgeText(null, "Database migration", "tsk_77", ::fakeTranslate),
        )
        assertEquals(
            "Sub-bot: tsk_77",
            cloneAttributionBadgeText("", "   ", "tsk_77", ::fakeTranslate),
        )
        assertNull(cloneAttributionBadgeText(null, null, null, ::fakeTranslate))
    }

    @Test
    fun clusterJoinPreviewAndConfirmDtosDecodeAndSerializeCleanly() {
        val previewJson = """
            {
              "ok": true,
              "dryRun": true,
              "remoteHostId": "studio-mac",
              "plan": {
                "localHostId": "laptop-mac",
                "remoteHostId": "studio-mac",
                "generatedAt": "2026-12-12T10:00:00Z",
                "bots": [
                  {
                    "botId": "coder",
                    "classification": "collision",
                    "localName": "Coder Local",
                    "remoteName": "Coder Studio",
                    "suggestedRenameId": "coder-laptop-mac",
                    "defaultStrategy": "merge",
                    "strategyOptions": ["keep_remote", "rename_local", "merge"],
                    "diffFields": ["description", "allowedProjects"]
                  },
                  {
                    "botId": "ops",
                    "classification": "add_from_remote",
                    "remoteName": "Ops"
                  }
                ],
                "projects": [
                  {
                    "projectId": "pebble",
                    "localProjectId": "pebble-local",
                    "remoteProjectId": "pebble",
                    "classification": "same_repo_different_id",
                    "localName": "Pebble Local",
                    "remoteName": "Pebble",
                    "defaultStrategy": "unify_remote_id",
                    "strategyOptions": ["unify_remote_id", "unify_local_id", "skip"]
                  },
                  {
                    "projectId": "app",
                    "localProjectId": "app",
                    "remoteProjectId": "app",
                    "classification": "id_collision_different_repo",
                    "suggestedRenameId": "app-laptop-mac",
                    "defaultStrategy": "keep_local",
                    "strategyOptions": ["keep_local", "rename_local", "rename_remote", "skip"]
                  }
                ],
                "summary": {
                  "botsAddFromRemote": 1,
                  "botsKeepLocalOnly": 2,
                  "botsIdentical": 1,
                  "botsCollision": 1,
                  "projectsAddFromRemote": 0,
                  "projectsKeepLocalOnly": 1,
                  "projectsIdentical": 2,
                  "projectsUpdateFromRemote": 1,
                  "projectsIdCollisionDifferentRepo": 1,
                  "projectsSameRepoDifferentId": 1,
                  "requiresResolution": true
                }
              },
              "remoteManifest": {
                "clusterId": "cls_abc123",
                "epoch": 4,
                "hosts": [
                  {"hostId": "studio-mac", "name": "Studio Mac", "os": "darwin", "arch": "arm64", "priority": 10}
                ]
              }
            }
        """.trimIndent()

        val preview = HubJson.decodeFromString<ClusterJoinPreviewResponse>(previewJson)
        assertTrue(preview.ok)
        assertTrue(preview.dryRun)
        assertEquals("studio-mac", preview.remoteHostId)
        assertEquals(2, preview.plan.bots.size)
        assertTrue(preview.plan.bots[0].requiresResolution)
        assertFalse(preview.plan.bots[1].requiresResolution)
        assertEquals(listOf("description", "allowedProjects"), preview.plan.bots[0].diffFields)

        assertEquals("pebble", preview.plan.projects[0].resolutionKey)
        assertEquals("app", preview.plan.projects[1].resolutionKey)
        assertEquals(2, preview.plan.summary.totalNew)
        assertEquals(3, preview.plan.summary.totalLocal)
        assertEquals(3, preview.plan.summary.totalIdentical)
        assertEquals(3, preview.plan.summary.totalConflicts)
        assertEquals("cls_abc123", preview.remoteManifest?.clusterId)
        assertEquals(4L, preview.remoteManifest?.epoch)

        assertTrue(strategyNeedsRenameId("rename_local"))
        assertTrue(strategyNeedsRenameId("rename_remote"))
        assertFalse(strategyNeedsRenameId("merge"))
        assertEquals("Collision", clusterJoinStatusLabel("collision") { fakeTranslate(it) })
        assertEquals("Unify (remote ID)", clusterJoinStrategyLabel("unify_remote_id") { fakeTranslate(it) })

        val joinReq = ClusterJoinRequest(
            peerUrl = "tailcat://connect/abc",
            peerToken = "tok123",
            peerLabel = "Studio Mac",
            botResolutions = mapOf(
                "coder" to JoinResolutionChoice(strategy = "rename_local", newId = "coder-laptop"),
            ),
            projectResolutions = mapOf(
                "pebble" to JoinResolutionChoice(strategy = "unify_remote_id"),
            ),
        )
        val bodyJson = mapToJsonObject(joinReq.toBodyMap())
        assertEquals("tailcat://connect/abc", bodyJson["peerUrl"]!!.jsonPrimitive.content)
        val botResObj = bodyJson["botResolutions"]!!.jsonObject["coder"]!!.jsonObject
        assertEquals("rename_local", botResObj["strategy"]!!.jsonPrimitive.content)
        assertEquals("coder-laptop", botResObj["newId"]!!.jsonPrimitive.content)

        val joinResp = HubJson.decodeFromString<ClusterJoinResponse>(
            """
            {
              "ok": true,
              "peer": {"id": "studio-mac", "label": "Studio Mac", "url": "http://100.64.0.2:3789", "priority": 10},
              "applied": {
                "changed": true,
                "added": ["ops"],
                "projectCollisions": [
                  {
                    "projectId": "app",
                    "localRootCommit": "aaaa1111",
                    "remoteRootCommit": "bbbb2222",
                    "reason": "different root commits for same projectId"
                  }
                ]
              },
              "pull": {"direction": "pull", "messagesSynced": 12, "filesSynced": 3},
              "push": {"direction": "push", "messagesSynced": 5, "filesSynced": 1},
              "manifest": {"clusterId": "cls_abc123", "epoch": 5000000000, "hosts": []}
            }
            """.trimIndent(),
        )
        assertTrue(joinResp.ok)
        val collisions = joinResp.applied?.projectCollisions.orEmpty()
        assertEquals(1, collisions.size)
        assertEquals("app", collisions[0].projectId)
        assertEquals("aaaa1111", collisions[0].localRootCommit)
        assertEquals("bbbb2222", collisions[0].remoteRootCommit)
        assertEquals("different root commits for same projectId", collisions[0].reason)
        assertEquals(5_000_000_000L, joinResp.manifest?.epoch)
        assertEquals(
            "Synced 17 messages and 4 files with Studio Mac.",
            formatClusterJoinSuccessMessage(joinResp, "studio-mac", ::fakeTranslate),
        )
        val zeroResp = joinResp.copy(pull = null, push = null)
        assertEquals(
            "Joined Studio Mac and synced",
            formatClusterJoinSuccessMessage(zeroResp, "studio-mac", ::fakeTranslate),
        )
    }

    @Test
    fun desktopControlHeldMapsToDeskControlHeldAndDeskControlHeldBy() {
        assertEquals("deskControlHeld", DesktopV2Protocol.errorI18nKey("control_held"))
        assertEquals(
            "Another client is controlling this desktop.",
            DesktopV2Protocol.resolveErrorMessage(
                code = "control_held",
                rawError = "held",
                translate = { fakeTranslate(it) },
                ownerClientName = "",
                translateWithVars = ::fakeTranslate,
            ),
        )
        assertEquals(
            "Controlled by Studio Mac.",
            DesktopV2Protocol.resolveErrorMessage(
                code = "control_held",
                rawError = "held",
                translate = { fakeTranslate(it) },
                ownerClientName = "Studio Mac",
                translateWithVars = ::fakeTranslate,
            ),
        )

        val ack = parseControlTextMessage(
            """{"type":"input_ack","id":9,"ok":false,"code":"control_held","error":"busy","ownerClientName":"iPad Pro"}""",
        ) as? DesktopControlMessage.InputAck
        assertNotNull(ack)
        assertEquals("control_held", ack!!.code)
        assertEquals("iPad Pro", ack.ownerClientName)

        val clip = parseControlTextMessage(
            """{"type":"clipboard_data","id":10,"ok":false,"code":"control_held","error":"busy","ownerClientName":"MacBook Air"}""",
        ) as? DesktopControlMessage.ClipboardData
        assertNotNull(clip)
        assertEquals("control_held", clip!!.code)
        assertEquals("MacBook Air", clip.ownerClientName)

        val httpErr = parseHubErrorDetails(
            """{"error":"control held","code":"control_held","ownerClientId":"cli_1","ownerClientName":"Chrome on Mac"}""".toByteArray(),
        )
        assertEquals("control_held", httpErr.code)
        assertEquals("cli_1", httpErr.ownerClientId)
        assertEquals("Chrome on Mac", httpErr.ownerClientName)

        val screen = HubJson.decodeFromString<ScreenState>(
            """{"target":"local","owner":"human","ownerClientId":"cli_1","ownerClientName":"Chrome on Mac","originHostId":"host_1"}""",
        )
        assertEquals("cli_1", screen.ownerClientId)
        assertEquals("Chrome on Mac", screen.ownerClientName)
        assertEquals("host_1", screen.originHostId)
    }

    @Test
    fun liveTurnInsertIndexAnchorsAboveTrailingQueuedUserBubbles() {
        // 1. Active Turn 3 + 1 queued user bubble (same turn number before TurnCount increments)
        val oneQueued = listOf(
            TimelineEntry.Message(ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2)),
            TimelineEntry.Message(ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2)),
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3)),
        )
        assertEquals(3, findLiveTurnInsertIndex(oneQueued, "s1", 3, queuedCount = 1))

        // 2. Active Turn 3 + 2 queued user bubbles
        val twoQueued = oneQueued + TimelineEntry.Message(
            ChatMessage(id = "uq2", role = "user", sessionId = "s1", turn = 3),
        )
        assertEquals(3, findLiveTurnInsertIndex(twoQueued, "s1", 3, queuedCount = 2))

        // 3. Active Turn 3 + send_message assistant + stage + trailing queued user bubble
        val withAssistantAndQueued = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "st3", role = "stage", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3)),
        )
        assertEquals(1, findLiveTurnInsertIndex(withAssistantAndQueued, "s1", 3, queuedCount = 1))

        // 4. Queued user bubble arrived before Turn 3 emitted send_message assistant
        val queuedBeforeAssistant = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", sessionId = "s1", turn = 3)),
        )
        assertEquals(1, findLiveTurnInsertIndex(queuedBeforeAssistant, "s1", 3, queuedCount = 1))

        // 5. Strictly future turn number anchors above even before queuedCount updates
        val futureTurn = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 4)),
        )
        assertEquals(1, findLiveTurnInsertIndex(futureTurn, "s1", 3, queuedCount = 0))

        // 6. SSE race: queued message created after liveStartedAtMs anchors above even with queuedCount = 0
        val sseRace = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:00.000Z")),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:02.000Z")),
        )
        val liveStartMs = java.time.Instant.parse("2026-12-12T10:00:00.500Z").toEpochMilli()
        assertEquals(1, findLiveTurnInsertIndex(sseRace, "s1", 3, queuedCount = 0, liveStartedAtMs = liveStartMs))

        // 7. Auto-compact queued (queuedCount = 1) with NO queued user bubble must stay BELOW Turn 3's own user prompt
        val autoCompactQueued = listOf(
            TimelineEntry.Message(ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2)),
            TimelineEntry.Message(ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2)),
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:00.000Z")),
        )
        assertEquals(3, findLiveTurnInsertIndex(autoCompactQueued, "s1", 3, queuedCount = 1, liveStartedAtMs = liveStartMs))

        // 8. Routine/internal wakeup turn with no user prompt + user queued msg after start anchors ABOVE queued msg
        val routinePlusQueued = listOf(
            TimelineEntry.Message(ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, createdAt = "2026-12-12T09:55:00.000Z")),
            TimelineEntry.Message(ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2, createdAt = "2026-12-12T09:56:00.000Z")),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:03.000Z")),
        )
        assertEquals(2, findLiveTurnInsertIndex(routinePlusQueued, "s1", 3, queuedCount = 1, liveStartedAtMs = liveStartMs))

        val afterInterrupted = listOf(
            TimelineEntry.Message(ChatMessage(id = "u_fail", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T09:01:00.000Z")),
            TimelineEntry.Message(ChatMessage(id = "err1", role = "system", from = "error", sessionId = "s1", turn = 3, createdAt = "2026-12-12T09:02:00.000Z")),
            TimelineEntry.Message(ChatMessage(id = "u_retry", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:00.000Z")),
        )
        assertEquals(3, findLiveTurnInsertIndex(afterInterrupted, "s1", 3, queuedCount = 0, liveStartedAtMs = liveStartMs))
        assertEquals(3, findLiveTurnInsertIndex(afterInterrupted, "s1", 3, queuedCount = 1, liveStartedAtMs = liveStartMs))
        assertEquals(
            3,
            findLiveTurnInsertIndex(
                afterInterrupted + TimelineEntry.Message(ChatMessage(id = "a_retry", role = "assistant", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:02.000Z")),
                "s1",
                3,
                queuedCount = 1,
                liveStartedAtMs = liveStartMs,
            ),
        )
        assertEquals(
            3,
            findLiveTurnInsertIndex(
                afterInterrupted + TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3, createdAt = "2026-12-12T10:00:03.000Z")),
                "s1",
                3,
                queuedCount = 1,
                liveStartedAtMs = liveStartMs,
            ),
        )

        val withCollabAndQueued = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Collab(
                id = "c1",
                peerId = "b2",
                items = listOf(ChatMessage(id = "co1", role = "bot_out", sessionId = "s1", turn = 3)),
                createdAt = null,
            ),
            TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 3)),
        )
        assertEquals(1, findLiveTurnInsertIndex(withCollabAndQueued, "s1", 3, queuedCount = 1))

        val retryHistory = listOf(
            ChatMessage(id = "u_fail", role = "user", sessionId = "s1", turn = 3, text = "first"),
            ChatMessage(id = "a_partial", role = "assistant", sessionId = "s1", turn = 3, text = "partial"),
            ChatMessage(id = "err1", role = "system", from = "error", sessionId = "s1", turn = 3, text = "interrupted"),
            ChatMessage(id = "u_retry", role = "user", sessionId = "s1", turn = 3, text = "continue"),
            ChatMessage(id = "r_retry", role = "agent_reply", sessionId = "s1", turn = 3, text = "done"),
        )
        assertFalse(shouldSuppressAgentReplyPreview(retryHistory.last(), retryHistory[3], retryHistory))
        assertEquals("r_retry", pickLastPreviewMessage(retryHistory)?.id)

        val interleavedOrder = orderMessagesForDisplay(
            listOf(
                ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 3),
                ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 3),
                ChatMessage(id = "uq", role = "user", sessionId = "s1", turn = 3),
                ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 3),
                ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 3),
            ),
        ).map { it.id }
        assertEquals(listOf("u1", "r1", "a1", "uq", "a2"), interleavedOrder)

        val turnZeroOrder = orderMessagesForDisplay(
            listOf(
                ChatMessage(id = "a0", role = "assistant", sessionId = "", turn = 0),
                ChatMessage(id = "r0", role = "agent_reply", sessionId = "", turn = 0),
            ),
        ).map { it.id }
        assertEquals(listOf("a0", "r0"), turnZeroOrder)

        assertEquals(
            2,
            findSubBotLiveInsertIndex(
                listOf(
                    SubBotStreamItem.UserMsg("u1", "start", emptyList(), null, false),
                    SubBotStreamItem.StepsGroup("s1", emptyList(), emptyList(), null),
                    SubBotStreamItem.UserMsg("u2", "follow-up", emptyList(), null, false),
                ),
            ),
        )
        val queuedTaskEvents = listOf(
            BotTaskEvent(seq = 1, taskId = "t1", botId = "b1", eventType = "message", payload = mapToJsonObject(mapOf("role" to "user", "text" to "start"))),
            BotTaskEvent(seq = 2, taskId = "t1", botId = "b1", eventType = "tool_use", payload = mapToJsonObject(mapOf("tool" to "bash"))),
            BotTaskEvent(seq = 3, taskId = "t1", botId = "b1", eventType = "message", payload = mapToJsonObject(mapOf("role" to "user", "text" to "follow-up"))),
        )
        assertEquals(emptyList<ai.pebble.android.data.LiveTurnStep>(), buildLiveTaskSteps(queuedTaskEvents, listOf("bash×2")))
    }

    @Test
    fun cloneActivityTrackerKeepsOngoingNotificationAliveUntilMainAndClonesFinish() {
        assertTrue(isWorkingCloneStatus("running"))
        assertTrue(isWorkingCloneStatus("queued"))
        assertTrue(isWorkingCloneStatus("waiting_approval"))
        assertTrue(isWorkingCloneStatus("waiting_question"))
        assertTrue(isWorkingCloneStatus("waiting_takeover"))
        assertFalse(isWorkingCloneStatus("waiting"))
        assertFalse(isWorkingCloneStatus("paused_quota"))
        assertFalse(isWorkingCloneStatus("completed"))
        assertFalse(isWorkingCloneStatus("failed"))
        assertFalse(isWorkingCloneStatus("cancelled"))

        val tracker = CloneActivityTracker()

        // Main bot starts busy in background.
        tracker.setMainBusy("coder", true)
        val p1 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            translate = ::fakeTranslate,
        )
        assertEquals(
            BotActivityNotificationPlan.Update("Thinking…", 0, showInterruptAction = true),
            p1,
        )

        // Main bot spawns a running clone, then main bot finishes its own turn.
        val clone1 = BotTask(id = "tsk_1", botId = "coder", kind = "worker", status = "running")
        tracker.onTaskUpserted(clone1)
        tracker.setMainBusy("coder", false)
        assertTrue(tracker.isBotActive("coder"))

        // Ongoing notification MUST stay alive and switch to sub-bot working status (no interrupt button).
        val p2 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 3,
            translate = ::fakeTranslate,
        )
        assertEquals(
            BotActivityNotificationPlan.Update("1 sub-bot working", 0, showInterruptAction = false),
            p2,
        )

        // Clone invokes a tool -> notification reflects active clone tool label.
        assertEquals("coder", tracker.onTaskToolUse("tsk_1", null, "bash"))
        val p3 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            preferredCloneTaskId = "tsk_1",
            translate = ::fakeTranslate,
        )
        assertEquals(
            BotActivityNotificationPlan.Update("1 sub-bot working · Running bash…", 0, showInterruptAction = false),
            p3,
        )

        // Second clone enters waiting_approval -> count becomes 2.
        val clone2 = BotTask(id = "tsk_2", botId = "coder", kind = "worker", status = "waiting_approval")
        tracker.onTaskUpserted(clone2)
        val p4 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            translate = ::fakeTranslate,
        )
        assertEquals(
            BotActivityNotificationPlan.Update("2 sub-bots working · Running bash…", 0, showInterruptAction = false),
            p4,
        )

        // First clone goes to standby ("waiting") -> active count drops back to 1, tool cleared.
        tracker.onTaskUpserted(clone1.copy(status = "waiting"))
        val p5 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            translate = ::fakeTranslate,
        )
        assertEquals(
            BotActivityNotificationPlan.Update("1 sub-bot working", 0, showInterruptAction = false),
            p5,
        )

        // Last clone completes -> BOTH main busy == false AND active clones == 0 -> dismiss via End.
        tracker.onTaskCompleted(clone2.copy(status = "completed"))
        assertFalse(tracker.isBotActive("coder"))
        val p6 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            summaryProvider = { "All done" },
            translate = ::fakeTranslate,
        )
        assertEquals(BotActivityNotificationPlan.End("All done"), p6)

        // Subsequent idle update must NOT double-fire End (returns Cancel).
        val p7 = tracker.resolveNotificationPlan(
            botId = "coder",
            inForeground = false,
            compacting = false,
            mainTool = null,
            mainSteps = 0,
            summaryProvider = { "All done" },
            translate = ::fakeTranslate,
        )
        assertEquals(BotActivityNotificationPlan.Cancel, p7)
    }

    @Test
    fun allP15BilingualKeysArePresentInBothDictionaries() {
        val keys = listOf(
            "botAllowedProjects",
            "botAllowedProjectsAll",
            "botAllowedProjectsSelected",
            "botAllowedProjectsHint",
            "botAllowedProjectsCount",
            "botAllowedProjectsEmpty",
            "cloneFromBadge",
            "cloneSourceBadge",
            "clusterJoinBtn",
            "clusterJoinTitle",
            "clusterJoinDesc",
            "clusterJoinUrlLabel",
            "clusterJoinUrlPh",
            "clusterJoinUrlRequired",
            "clusterJoinTokenLabel",
            "clusterJoinTokenPh",
            "clusterJoinLabelField",
            "clusterJoinLabelPh",
            "clusterJoinPreviewBtn",
            "clusterJoinPreviewing",
            "clusterJoinConfirmBtn",
            "clusterJoinJoining",
            "clusterJoinBackBtn",
            "clusterJoinRemoteHost",
            "clusterJoinBotsSection",
            "clusterJoinProjectsSection",
            "clusterJoinEmptyPlan",
            "clusterJoinNoCollisions",
            "clusterJoinCollisionsHint",
            "clusterJoinDiffFields",
            "clusterJoinRenameIdLabel",
            "clusterJoinRenameIdPh",
            "clusterJoinStrategyLabel",
            "clusterJoinStatus_add_from_remote",
            "clusterJoinStatus_keep_local_only",
            "clusterJoinStatus_identical",
            "clusterJoinStatus_collision",
            "clusterJoinStatus_update_from_remote",
            "clusterJoinStatus_id_collision_different_repo",
            "clusterJoinStatus_same_repo_different_id",
            "clusterJoinStrategy_keep_remote",
            "clusterJoinStrategy_rename_local",
            "clusterJoinStrategy_merge",
            "clusterJoinStrategy_keep_local",
            "clusterJoinStrategy_rename_remote",
            "clusterJoinStrategy_unify_remote_id",
            "clusterJoinStrategy_unify_local_id",
            "clusterJoinStrategy_skip",
            "clusterJoinPreviewSummary",
            "clusterJoinSuccessToast",
            "clusterJoinSuccessSummary",
            "clusterJoinFailed",
            "botQueuedCount",
            "subBotsWorkingOne",
            "subBotsWorkingCount",
            "deskControlHeld",
            "deskControlHeldBy",
        )
        assertEquals(57, keys.size)
        for (k in keys) {
            assertTrue("enStrings missing $k", !enStrings[k].isNullOrBlank())
            assertTrue("zhStrings missing $k", !zhStrings[k].isNullOrBlank())
        }
    }
}
