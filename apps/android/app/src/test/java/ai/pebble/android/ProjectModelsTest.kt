package ai.pebble.android

import ai.pebble.android.data.AttachProjectRequest
import ai.pebble.android.data.CheckoutProjectRequest
import ai.pebble.android.data.CreateProjectRequest
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.NodeWorkspace
import ai.pebble.android.data.ProjectDiffResult
import ai.pebble.android.data.ProjectFetchResult
import ai.pebble.android.data.ProjectInitialMountRequest
import ai.pebble.android.data.ProjectLogResp
import ai.pebble.android.data.ProjectNodeSyncResult
import ai.pebble.android.data.ProjectPushResult
import ai.pebble.android.data.ProjectRelay
import ai.pebble.android.data.ProjectStatus
import ai.pebble.android.data.ProjectSyncPolicy
import ai.pebble.android.data.ProjectSyncResult
import ai.pebble.android.data.ProjectUpstream
import ai.pebble.android.data.ProjectUpstreamFetchResult
import ai.pebble.android.data.ProjectsResp
import ai.pebble.android.data.SyncProjectRequest
import ai.pebble.android.data.UpdateProjectRequest
import ai.pebble.android.ui.settings.ProjectCreateMode
import ai.pebble.android.ui.settings.collectProjectRefs
import ai.pebble.android.ui.settings.formatDeltaLabel
import ai.pebble.android.ui.settings.formatSyncFeedback
import ai.pebble.android.ui.settings.resolveProjectSummaryStatus
import ai.pebble.android.ui.settings.slugifyProjectId
import ai.pebble.android.ui.settings.validateProjectForm
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ProjectModelsTest {
    @Test
    fun decodesProjectsListMirrorStatusLogAndDiff() {
        val listJson = """
            {
              "projects": [
                {
                  "config": {
                    "id": "pebble-app",
                    "name": "Pebble App",
                    "description": "Cross-platform assistant runtime",
                    "defaultBranch": "main",
                    "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
                    "canonicalOrigin": "github.com/org/pebble-app",
                    "relay": {
                      "mode": "hub_mirror",
                      "url": "",
                      "refNamespace": "refs/nodes",
                      "credEnvVar": ""
                    },
                    "upstream": {
                      "url": "https://github.com/org/pebble-app.git",
                      "mirrorFetch": true,
                      "intervalSec": 300,
                      "credEnvVar": "GITHUB_TOKEN"
                    },
                    "sync": {
                      "autoPush": true,
                      "autoFetch": true,
                      "intervalSec": 60,
                      "shadowWip": true,
                      "autoFastForward": "non_current"
                    },
                    "createdAt": "2026-12-03T00:00:00Z",
                    "updatedAt": "2026-12-03T00:05:00Z"
                  },
                  "mounts": [
                    {
                      "nodeId": "macbook-pro",
                      "nodeName": "MacBook Pro",
                      "online": true,
                      "workspaceId": "ws-pebble",
                      "path": "/Users/alice/code/pebble-app",
                      "currentBranch": "feat/sync",
                      "dirty": true,
                      "syncEnabled": true,
                      "lastSyncAt": "2026-12-03T00:05:00Z",
                      "lastError": ""
                    }
                  ],
                  "mirror": {
                    "projectId": "pebble-app",
                    "exists": true,
                    "defaultBranch": "main",
                    "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
                    "updatedAt": "2026-12-03T00:05:00Z",
                    "upstream": {
                      "url": "https://github.com/org/pebble-app.git",
                      "defaultBranch": "main",
                      "branches": [
                        {
                          "name": "main",
                          "fullRef": "refs/upstream/heads/main",
                          "sha": "1111111222222233333334444444555555566666",
                          "shortSha": "1111111",
                          "author": "Alice",
                          "subject": "Initial release",
                          "committedAt": "2026-12-03T00:00:00Z"
                        }
                      ],
                      "tags": [],
                      "updatedAt": "2026-12-03T00:04:00Z"
                    },
                    "nodes": [
                      {
                        "nodeId": "macbook-pro",
                        "branches": [
                          {
                            "name": "main",
                            "fullRef": "refs/nodes/macbook-pro/heads/main",
                            "sha": "aaaaaaa222222233333334444444555555566666",
                            "shortSha": "aaaaaaa",
                            "author": "Alice",
                            "subject": "Local WIP commit",
                            "committedAt": "2026-12-03T00:05:00Z"
                          }
                        ],
                        "wipRefs": [
                          {
                            "name": "feat/sync",
                            "fullRef": "refs/nodes/macbook-pro/wip/feat/sync",
                            "sha": "bbbbbbb222222233333334444444555555566666",
                            "shortSha": "bbbbbbb"
                          }
                        ],
                        "updatedAt": "2026-12-03T00:05:00Z"
                      }
                    ],
                    "comparisons": [
                      {
                        "branch": "main",
                        "baselineRef": "refs/upstream/heads/main",
                        "baselineName": "upstream",
                        "baselineSha": "1111111222222233333334444444555555566666",
                        "diverged": true,
                        "nodes": [
                          {
                            "nodeId": "macbook-pro",
                            "fullRef": "refs/nodes/macbook-pro/heads/main",
                            "sha": "aaaaaaa222222233333334444444555555566666",
                            "shortSha": "aaaaaaa",
                            "ahead": 2,
                            "behind": 1,
                            "status": "diverged",
                            "committedAt": "2026-12-03T00:05:00Z"
                          }
                        ]
                      }
                    ]
                  }
                }
              ]
            }
        """.trimIndent()

        val resp = HubJson.decodeFromString<ProjectsResp>(listJson)
        assertEquals(1, resp.projects.size)
        val view = resp.projects.single()
        assertEquals("pebble-app", view.config.id)
        assertEquals("Pebble App", view.config.displayName)
        assertEquals("hub_mirror", view.config.relay.effectiveMode)
        assertEquals("refs/nodes", view.config.relay.effectiveRefNamespace)
        assertTrue(view.config.hasUpstream)
        assertTrue(view.config.sync.shadowWip)
        assertEquals("non_current", view.config.sync.effectiveAutoFastForward)
        assertEquals(1, view.mounts.size)
        assertTrue(view.mounts.single().dirty)

        val mirror = view.mirror!!
        assertTrue(mirror.exists)
        assertEquals("diverged", resolveProjectSummaryStatus(view, mirror, busy = false))
        assertEquals("busy", resolveProjectSummaryStatus(view, mirror, busy = true))

        val refs = collectProjectRefs(mirror)
        assertEquals(3, refs.size)
        assertEquals("refs/upstream/heads/main", refs[0].fullRef)
        assertEquals("refs/nodes/macbook-pro/heads/main", refs[1].fullRef)
        assertEquals("refs/nodes/macbook-pro/wip/feat/sync", refs[2].fullRef)

        val logResp = HubJson.decodeFromString<ProjectLogResp>(
            """{"projectId":"pebble-app","ref":"refs/upstream/heads/main","commits":[{"sha":"1111111222","shortSha":"1111111","author":"Alice","email":"a@example.com","date":"2026-12-03T00:00:00Z","subject":"Init"}]}""",
        )
        assertEquals(1, logResp.commits.size)
        assertEquals("1111111", logResp.commits.single().displayShortSha)

        val diffResp = HubJson.decodeFromString<ProjectDiffResult>(
            """{"projectId":"pebble-app","fromRef":"refs/upstream/heads/main","toRef":"refs/nodes/macbook-pro/heads/main","files":[{"path":"README.md","status":"M","additions":3,"deletions":1}],"patch":"+hello\n-world","truncated":false}""",
        )
        assertEquals(1, diffResp.files.size)
        assertEquals(3, diffResp.files.single().additions)
        assertFalse(diffResp.truncated)

        val ws = HubJson.decodeFromString<NodeWorkspace>(
            """{"id":"ws-1","name":"pebble-app","path":"/tmp/p","isGit":true,"defaultBranch":"main","projectId":"pebble-app","syncEnabled":true,"autoFastForward":"clean_current","shadowWip":false,"rootCommit":"abc","canonicalOrigin":"github.com/org/repo"}""",
        )
        assertEquals("pebble-app", ws.projectId)
        assertEquals(true, ws.syncEnabled)
        assertEquals("clean_current", ws.autoFastForward)
        assertEquals(false, ws.shadowWip)
    }

    @Test
    fun requestPayloadsAndUiHelpersMatchContract() {
        val createMap = CreateProjectRequest(
            id = "pebble-app",
            name = "Pebble App",
            relay = ProjectRelay(mode = "external", url = "https://git.example.com/a/b.git", refNamespace = "refs/heads/pebble", credEnvVar = "GITEA_TOKEN"),
            upstream = ProjectUpstream(url = "https://github.com/org/repo.git", mirrorFetch = true, intervalSec = 600, credEnvVar = "GITHUB_TOKEN"),
            sync = ProjectSyncPolicy(autoPush = true, autoFetch = false, intervalSec = 90, shadowWip = true, autoFastForward = "clean_current"),
            initialMount = ProjectInitialMountRequest(nodeId = "local", path = "/tmp/repo"),
        ).toBodyMap()
        assertEquals("pebble-app", createMap["id"])
        assertNotNull(createMap["relay"])
        assertNotNull(createMap["upstream"])
        assertNotNull(createMap["initialMount"])

        val updateMap = UpdateProjectRequest(
            name = "Renamed",
            sync = ProjectSyncPolicy(autoFastForward = "off"),
        ).toBodyMap()
        assertEquals("Renamed", updateMap["name"])
        assertFalse(updateMap.containsKey("relay"))

        val attachMap = AttachProjectRequest(nodeId = "node-1", workspaceId = "ws-1", path = "/repo", syncEnabled = false).toBodyMap()
        assertEquals(false, attachMap["syncEnabled"])

        val checkoutMap = CheckoutProjectRequest(nodeId = "node-2", targetDir = "/work/repo", allowUpstream = false, registerWorkspace = true).toBodyMap()
        assertEquals(false, checkoutMap["allowUpstream"])
        assertEquals(true, checkoutMap["registerWorkspace"])

        val syncMap = SyncProjectRequest(nodeIds = listOf("local"), direction = "fetch", fetchUpstream = true).toBodyMap()
        assertEquals("fetch", syncMap["direction"])
        assertEquals(true, syncMap["fetchUpstream"])

        assertEquals("pebble-app", slugifyProjectId("Pebble App.git"))
        assertEquals("my-repo-1", slugifyProjectId("  My_Repo 1! "))

        assertEquals("projectIdRequired", validateProjectForm(false, ProjectCreateMode.EMPTY, "", "", "", "hub_mirror", "", "5", "60"))
        assertEquals("projectPathRequired", validateProjectForm(false, ProjectCreateMode.LOCAL, "p1", "", "", "hub_mirror", "", "5", "60"))
        assertEquals("projectUpstreamRequired", validateProjectForm(false, ProjectCreateMode.REMOTE, "p1", "", "", "hub_mirror", "", "5", "60"))
        assertEquals("projectRelayUrlRequired", validateProjectForm(true, ProjectCreateMode.EMPTY, "p1", "", "", "external", "", "5", "60"))
        assertEquals("projectIntervalInvalid", validateProjectForm(true, ProjectCreateMode.EMPTY, "p1", "", "", "hub_mirror", "", "5", "0"))
        assertNull(validateProjectForm(false, ProjectCreateMode.LOCAL, "p1", "/tmp/repo", "", "hub_mirror", "", "5", "60"))

        val deltaBoth = formatDeltaLabel(2, 3) { k, vars -> "$k:${vars["ahead"]}/${vars["behind"]}" }
        assertEquals("projectAheadBehind:2/3", deltaBoth)
        assertEquals("projectAheadOnly:4/null", formatDeltaLabel(4, 0) { k, vars -> "$k:${vars["ahead"]}/${vars["behind"]}" })
        assertEquals("projectBehindOnly:null/1", formatDeltaLabel(0, 1) { k, vars -> "$k:${vars["ahead"]}/${vars["behind"]}" })
        assertEquals("", formatDeltaLabel(0, 0) { k, _ -> k })

        val deferredRes = ProjectSyncResult(
            projectId = "p1",
            nodes = listOf(ProjectNodeSyncResult(nodeId = "n1", ok = true, push = ProjectPushResult(deferred = true, busyOp = "rebase"))),
        )
        assertEquals("projectSyncDeferredToast:rebase" to false, formatSyncFeedback(deferredRes, false) { k, vars -> "$k:${vars["op"]}" })

        val partialRes = ProjectSyncResult(
            projectId = "p1",
            nodes = listOf(ProjectNodeSyncResult(nodeId = "n1", ok = false, error = "offline")),
        )
        assertEquals("projectSyncPartialToast:1" to true, formatSyncFeedback(partialRes, false) { k, vars -> "$k:${vars["failed"]}" })

        val upRes = ProjectSyncResult(
            projectId = "p1",
            upstream = ProjectUpstreamFetchResult(projectId = "p1", changed = true),
            nodes = listOf(ProjectNodeSyncResult(nodeId = "n1", ok = true, fetch = ProjectFetchResult(fetched = true))),
        )
        assertEquals("projectUpstreamFetchedToast" to false, formatSyncFeedback(upRes, true) { k, _ -> k })
        assertEquals("projectSyncedToast" to false, formatSyncFeedback(upRes, false) { k, _ -> k })

        // Verify empty mirror status decodes cleanly.
        val emptyStatus = HubJson.decodeFromString<ProjectStatus>("""{"projectId":"p1","exists":false}""")
        assertFalse(emptyStatus.exists)
        assertTrue(emptyStatus.nodes.isEmpty())
    }
}
