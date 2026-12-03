package ai.pebble.android.data

import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope

internal fun PebbleStore.upsertProjectView(view: ProjectView) {
    val id = view.config.id
    if (id.isBlank()) return
    val list = projects.toMutableList()
    val idx = list.indexOfFirst { it.config.id == id }
    if (idx >= 0) {
        list[idx] = view
    } else {
        list.add(view)
    }
    projects = list
    view.mirror?.let { projectStatuses[id] = it }
}

private inline fun <T> PebbleStore.withProjectBusy(key: String, block: () -> T): T {
    projectsBusy = projectsBusy + key
    return try {
        block()
    } finally {
        projectsBusy = projectsBusy - key
    }
}

internal suspend fun PebbleStore.refreshProjectsImpl(): List<ProjectView> {
    if (baseURL.isBlank()) return emptyList()
    val startSeq = connSeq
    projectsLoading = true
    return try {
        val list = api.listProjects().projects
        if (startSeq != connSeq) return emptyList()
        projects = list
        val validIds = HashSet<String>(list.size)
        for (item in list) {
            val id = item.config.id
            if (id.isNotBlank()) {
                validIds.add(id)
                item.mirror?.let { projectStatuses[id] = it }
            }
        }
        val staleKeys = projectStatuses.keys.filter { it !in validIds }
        for (k in staleKeys) {
            projectStatuses.remove(k)
        }
        list
    } catch (e: HubException) {
        if (startSeq == connSeq && e.isUnsupportedCapability) {
            markUnsupported("projects")
            projects = emptyList()
            projectStatuses.clear()
            return emptyList()
        }
        throw e
    } finally {
        if (startSeq == connSeq) {
            projectsLoading = false
        }
    }
}

internal suspend fun PebbleStore.refreshProjectImpl(id: String): ProjectView {
    val startSeq = connSeq
    val view = api.getProject(id)
    if (startSeq == connSeq) {
        upsertProjectView(view)
    }
    return view
}

internal suspend fun PebbleStore.createProjectImpl(req: CreateProjectRequest): ProjectView =
    withProjectBusy("__create__") {
        val created = api.createProject(req)
        upsertProjectView(created)
        runCatching { refreshNodes() }
        created
    }

internal suspend fun PebbleStore.updateProjectImpl(id: String, req: UpdateProjectRequest): ProjectView =
    withProjectBusy(id) {
        val updated = api.updateProject(id, req)
        val merged = if (updated.mounts.isEmpty() && updated.mirror == null) {
            val prev = projects.firstOrNull { it.config.id == id }
            if (prev != null) prev.copy(config = updated.config) else updated
        } else {
            updated
        }
        upsertProjectView(merged)
        merged
    }

internal suspend fun PebbleStore.deleteProjectImpl(id: String, deleteMirror: Boolean = false) =
    withProjectBusy(id) {
        api.deleteProject(id, deleteMirror = deleteMirror)
        projects = projects.filterNot { it.config.id == id }
        projectStatuses.remove(id)
        runCatching { refreshNodes() }
    }

internal suspend fun PebbleStore.attachProjectImpl(id: String, req: AttachProjectRequest): ProjectAttachResult =
    withProjectBusy(id) {
        val res = api.attachProject(id, req)
        if (res.config != null) {
            upsertProjectView(
                ProjectView(
                    config = res.config,
                    mounts = res.mounts.orEmpty(),
                    mirror = res.mirror,
                ),
            )
        }
        runCatching { refreshProject(id) }
        runCatching { refreshNodes() }
        res
    }

internal suspend fun PebbleStore.checkoutProjectImpl(id: String, req: CheckoutProjectRequest): ProjectCheckoutResult =
    withProjectBusy(id) {
        val res = api.checkoutProject(id, req)
        runCatching { refreshProject(id) }
        runCatching { refreshNodes() }
        res
    }

internal suspend fun PebbleStore.syncProjectImpl(
    id: String,
    req: SyncProjectRequest = SyncProjectRequest(),
): ProjectSyncResult =
    withProjectBusy(id) {
        val res = api.syncProject(id, req)
        runCatching { refreshProject(id) }
        runCatching { fetchProjectStatus(id) }
        res
    }

internal suspend fun PebbleStore.syncAllProjectsImpl(): Pair<Int, Int> =
    withProjectBusy("__sync_all__") {
        val snapshot = projects.map { it.config.id }.filter { it.isNotBlank() }
        if (snapshot.isEmpty()) return@withProjectBusy 0 to 0
        var succeeded = 0
        var failed = 0
        val results = coroutineScope {
            snapshot.map { id ->
                async {
                    id to runCatching {
                        api.syncProject(id, SyncProjectRequest(direction = "both", fetchUpstream = true))
                    }
                }
            }.awaitAll()
        }
        for ((_, result) in results) {
            val res = result.getOrNull()
            if (res == null || res.nodes.any { !it.ok && it.error.isNotBlank() }) {
                failed += 1
            } else {
                succeeded += 1
            }
        }
        runCatching { refreshProjects() }
        succeeded to failed
    }

internal suspend fun PebbleStore.fetchProjectStatusImpl(id: String): ProjectStatus {
    val startSeq = connSeq
    val st = api.getProjectStatus(id)
    if (startSeq == connSeq) {
        projectStatuses[id] = st
        val idx = projects.indexOfFirst { it.config.id == id }
        if (idx >= 0) {
            val list = projects.toMutableList()
            list[idx] = list[idx].copy(mirror = st)
            projects = list
        }
    }
    return st
}

internal suspend fun PebbleStore.fetchProjectLogImpl(
    id: String,
    ref: String,
    limit: Int = 20,
): ProjectLogResp = api.getProjectLog(id, ref, limit)

internal suspend fun PebbleStore.fetchProjectDiffImpl(
    id: String,
    fromRef: String,
    toRef: String,
    maxBytes: Int? = null,
): ProjectDiffResult = api.getProjectDiff(id, fromRef, toRef, maxBytes)

internal fun PebbleStore.projectErrorTextImpl(error: Throwable, fallbackKey: String = "projectErrGeneric"): String {
    if (error is HubException) {
        val code = error.code.trim()
        if (code.isNotEmpty()) {
            val mappedKey = "projectErr_$code"
            val localized = t(mappedKey)
            if (localized != mappedKey) return localized
        }
    }
    return errText(error, t(fallbackKey))
}
