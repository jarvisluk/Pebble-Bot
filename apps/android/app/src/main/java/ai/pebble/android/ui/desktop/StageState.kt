package ai.pebble.android.ui.desktop
import androidx.compose.runtime.Immutable; import ai.pebble.android.R; import ai.pebble.android.data.BotTask; import ai.pebble.android.data.DesktopTarget; import ai.pebble.android.data.NodeInfo; import ai.pebble.android.data.Ripple; import ai.pebble.android.data.StageKind; import ai.pebble.android.data.StageOpenEvent; import ai.pebble.android.data.StageRef; import ai.pebble.android.data.StageTab; import ai.pebble.android.data.TakeoverRequest; import ai.pebble.android.data.parseLoopbackHttpLink; import ai.pebble.android.ui.theme.PebbleIcons; import java.util.UUID
@Immutable data class BotStageState(val tabs: List<StageTab> = emptyList(), val activeTabId: String = "", val unreadLatestStageId: String? = null) {
    val activeTab: StageTab?
        get() = tabs.firstOrNull { it.id == activeTabId } ?: tabs.firstOrNull()
}
object StageStateOps {
    fun basename(rawPath: String?): String { val clean = rawPath.orEmpty().trim().trim('/'); if (clean.isEmpty()) return ""; return clean.substringAfterLast('/') }
    fun iconFor(kind: StageKind): Int = when (kind) { StageKind.FILES -> PebbleIcons.Folder; StageKind.FILE -> PebbleIcons.Description; StageKind.DESKTOP -> PebbleIcons.DesktopWindows; StageKind.DESKTOP_GRID -> R.drawable.ms_grid_view; StageKind.TASK -> PebbleIcons.List; StageKind.RIPPLE -> PebbleIcons.Hub; StageKind.TERMINAL -> R.drawable.ms_terminal; StageKind.BROWSER -> PebbleIcons.Public; StageKind.ARTIFACT -> PebbleIcons.Code; StageKind.MCP_APP -> PebbleIcons.Extension; StageKind.NEW -> PebbleIcons.Add }
    fun newTab(title: String): StageTab = StageTab(id = "new:${UUID.randomUUID().toString().take(8)}", kind = StageKind.NEW, rawKind = StageKind.NEW.raw, title = title, closable = true)
    fun filesTab(title: String, path: String? = null): StageTab { val clean = path?.trim().orEmpty(); val base = basename(clean); return StageTab(id = "files", kind = StageKind.FILES, rawKind = StageKind.FILES.raw, title = if (base.isNotEmpty()) base else title, subtitle = clean.ifEmpty { null }, path = clean.ifEmpty { null }, closable = true) }
    fun fileTab(path: String, title: String? = null): StageTab { val clean = path.trim(); val base = basename(clean); val resolvedTitle = title?.trim().orEmpty(); return StageTab(id = "file:$clean", kind = StageKind.FILE, rawKind = StageKind.FILE.raw, title = resolvedTitle.ifEmpty { base.ifEmpty { clean } }, subtitle = clean.ifEmpty { null }, path = clean, closable = true) }
    fun mediaFileTab(media: ai.pebble.android.data.MessageMedia, botId: String? = null): StageTab { val cleanUrl = media.url.trim(); val rawName = media.name?.trim().orEmpty(); val urlBase = basename(cleanUrl.substringBefore('?')); val displayName = rawName.ifEmpty { urlBase.ifEmpty { media.id } }; val sizeSub = media.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) }?.takeIf { it.isNotEmpty() }; return StageTab(id = "media:${media.id}", kind = StageKind.FILE, rawKind = StageKind.FILE.raw, title = displayName, subtitle = sizeSub, botId = botId, path = displayName, url = cleanUrl, closable = true) }
    fun desktopGridTab(title: String): StageTab = StageTab(id = "desktop_grid", kind = StageKind.DESKTOP_GRID, rawKind = StageKind.DESKTOP_GRID.raw, title = title, closable = true)
    fun desktopTab(target: String = "local", title: String): StageTab { val dest = target.trim().ifEmpty { "local" }; return StageTab(id = if (dest == "local") "desktop" else "desktop:$dest", kind = StageKind.DESKTOP, rawKind = StageKind.DESKTOP.raw, title = title, subtitle = if (dest == "local") null else dest, target = dest, closable = true) }
    fun resolveTakeoverTarget(takeover: TakeoverRequest?, task: BotTask? = null): String {
        val candidates = listOf(
            takeover?.target,
            takeover?.deviceId,
            task?.placement?.targetDeviceId,
            task?.deviceId,
        )
        for (raw in candidates) {
            val clean = raw?.trim().orEmpty()
            if (clean.isNotEmpty() && !clean.equals("local", ignoreCase = true)) {
                return clean
            }
        }
        return "local"
    }
    private fun canonicalTargetIds(
        raw: String?,
        desktopTargets: List<DesktopTarget>,
        selfHostId: String?,
    ): Set<String> {
        val norm = raw?.trim().orEmpty().ifEmpty { "local" }
        val ids = HashSet<String>(6)
        fun addVariants(v: String?) {
            val s = v?.trim().orEmpty()
            if (s.isEmpty()) return
            ids.add(s)
            if (s.startsWith("host:")) ids.add(s.removePrefix("host:"))
            if (s.startsWith("node:")) ids.add(s.removePrefix("node:"))
        }
        addVariants(norm)
        val self = selfHostId?.trim().orEmpty()
        val isLocal = norm.equals("local", ignoreCase = true) ||
            (self.isNotEmpty() && (norm == self || norm == "host:$self"))
        if (isLocal) {
            ids.add("local")
            if (self.isNotEmpty()) {
                ids.add(self)
                ids.add("host:$self")
            }
        }
        val strippedHost = norm.removePrefix("host:")
        val strippedNode = norm.removePrefix("node:")
        for (dt in desktopTargets) {
            val dtLocal = dt.local == true || dt.isSelf == true
            val hit = (isLocal && dtLocal) ||
                dt.id == norm ||
                dt.canonicalId == norm ||
                dt.hostId == norm ||
                (dt.hostId != null && "host:${dt.hostId}" == norm) ||
                (norm.startsWith("host:") && (dt.id == strippedHost || dt.canonicalId == strippedHost || dt.hostId == strippedHost)) ||
                (norm.startsWith("node:") && (dt.id == strippedNode || dt.canonicalId == strippedNode || dt.hostId == strippedNode))
            if (hit) {
                addVariants(dt.id)
                addVariants(dt.canonicalId)
                addVariants(dt.hostId)
                if (dtLocal) {
                    ids.add("local")
                    if (self.isNotEmpty()) {
                        ids.add(self)
                        ids.add("host:$self")
                    }
                }
            }
        }
        return ids
    }
    fun matchesTakeoverTarget(
        takeover: TakeoverRequest?,
        activeTarget: String?,
        task: BotTask? = null,
        desktopTargets: List<DesktopTarget> = emptyList(),
        selfHostId: String? = null,
    ): Boolean {
        if (takeover == null) return false
        val resolvedTakeoverTarget = resolveTakeoverTarget(takeover, task)
        val aIds = canonicalTargetIds(resolvedTakeoverTarget, desktopTargets, selfHostId)
        val bIds = canonicalTargetIds(activeTarget, desktopTargets, selfHostId)
        for (id in aIds) {
            if (id in bIds) return true
        }
        return false
    }
    fun resolveTakeoverDeviceName(
        takeover: TakeoverRequest?,
        task: BotTask? = null,
        desktopTargets: List<DesktopTarget> = emptyList(),
        nodes: List<NodeInfo> = emptyList(),
        selfDeviceName: String? = null,
    ): String {
        takeover?.targetName?.trim()?.takeIf { it.isNotEmpty() && it != "This Device" }?.let { return it }
        task?.placement?.targetDeviceName?.trim()?.takeIf { it.isNotEmpty() && it != "This Device" }?.let { return it }
        val targetId = resolveTakeoverTarget(takeover, task)
        val isLocal = targetId.equals("local", ignoreCase = true)
        val stripped = targetId.removePrefix("host:").removePrefix("node:")
        val matchedDesktop = desktopTargets.firstOrNull { dt ->
            (isLocal && (dt.local == true || dt.isSelf == true || dt.id == "local")) ||
                dt.id == targetId ||
                dt.canonicalId == targetId ||
                dt.hostId == targetId ||
                dt.id == stripped ||
                dt.canonicalId == stripped ||
                dt.hostId == stripped ||
                (dt.hostId != null && "host:${dt.hostId}" == targetId)
        }
        matchedDesktop?.name?.trim()?.takeIf { it.isNotEmpty() && it != "This Device" }?.let { return it }
        val matchedNode = nodes.firstOrNull { n ->
            n.id == targetId || n.id == stripped || "node:${n.id}" == targetId || "host:${n.id}" == targetId
        }
        matchedNode?.name?.trim()?.takeIf { it.isNotEmpty() && it != "This Device" }?.let { return it }
        if (isLocal) {
            return selfDeviceName?.trim().orEmpty()
        }
        return stripped
    }
    fun taskTab(task: BotTask): StageTab { val sub = listOfNotNull(task.kind.takeIf { it.isNotBlank() }, task.deviceId?.takeIf { it.isNotBlank() && it != "local" }).joinToString(" · "); return StageTab(id = "task:${task.id}", kind = StageKind.TASK, rawKind = StageKind.TASK.raw, title = task.displayTitle, subtitle = sub.ifEmpty { null }, botId = task.botId, taskId = task.id, closable = true) }; fun taskTab(taskId: String, title: String?, botId: String?, defaultTitle: String): StageTab { val cleanTitle = title?.trim().orEmpty(); return StageTab(id = "task:$taskId", kind = StageKind.TASK, rawKind = StageKind.TASK.raw, title = cleanTitle.ifEmpty { defaultTitle }, botId = botId, taskId = taskId, closable = true) }
    fun rippleTab(ripple: Ripple): StageTab = StageTab(id = "ripple:${ripple.id}", kind = StageKind.RIPPLE, rawKind = StageKind.RIPPLE.raw, title = ripple.displayTitle, subtitle = ripple.status, botId = ripple.botId, rippleId = ripple.id, closable = true)
    fun rippleTab(rippleId: String, title: String?, botId: String?, defaultTitle: String): StageTab { val cleanTitle = title?.trim().orEmpty(); return StageTab(id = "ripple:$rippleId", kind = StageKind.RIPPLE, rawKind = StageKind.RIPPLE.raw, title = cleanTitle.ifEmpty { defaultTitle }, botId = botId, rippleId = rippleId, closable = true) }
    fun terminalTab(session: ai.pebble.android.data.TerminalSession, defaultTitle: String): StageTab { val cleanTitle = session.title.trim(); val label = session.targetName?.trim()?.takeIf { it.isNotEmpty() } ?: session.target; return StageTab(id = "terminal:${session.id}", kind = StageKind.TERMINAL, rawKind = StageKind.TERMINAL.raw, title = cleanTitle.ifEmpty { defaultTitle }, subtitle = if (session.target == "local") null else label, botId = session.botId, target = session.target, taskId = session.taskId, terminalId = session.id, closable = true) }; fun normalizeBrowserPath(raw: String?): String { val trimmed = raw?.trim().orEmpty(); if (trimmed.isEmpty()) return "/"; return if (trimmed.startsWith("/")) trimmed else "/$trimmed" }; fun parseBrowserPortAndPath(tab: StageTab): Pair<Int, String> { val rawUrl = tab.url?.trim().orEmpty(); val parsed = parseLoopbackHttpLink(rawUrl); if (parsed != null) { return parsed.port to normalizeBrowserPath(parsed.path) }; if (rawUrl.startsWith(":")) { var digitEnd = 1; while (digitEnd < rawUrl.length && rawUrl[digitEnd] in '0'..'9') digitEnd += 1; val p = parsePositivePort(rawUrl, 1, digitEnd); if (p in 1..65535) { val rest = if (digitEnd < rawUrl.length) rawUrl.substring(digitEnd) else ""; return p to normalizeBrowserPath(if (rest.isEmpty()) tab.path else rest) } }; val lastColon = tab.id.lastIndexOf(':'); val idPort = parsePositivePort(tab.id, lastColon + 1, tab.id.length); if (idPort in 1..65535) { return idPort to normalizeBrowserPath(tab.path) }; return 0 to normalizeBrowserPath(tab.path) }
    private fun parsePositivePort(s: String, start: Int, end: Int): Int {
        if (start >= end || end - start > 5) return 0
        var acc = 0
        var i = start
        while (i < end) {
            val ch = s[i]
            if (ch !in '0'..'9') return 0
            acc = acc * 10 + (ch - '0')
            i += 1
        }
        return if (acc in 1..65535) acc else 0
    }
    fun browserTab(target: String = "local", port: Int, deviceName: String? = null, title: String? = null, path: String = "/", botId: String? = null, defaultTitle: String = "Browser"): StageTab {
        val cleanTarget = target.trim().ifEmpty { "local" }; val cleanPath = normalizeBrowserPath(path); val cleanTitle = title?.trim().orEmpty(); val cleanDev = deviceName?.trim().orEmpty()
        val resolvedTitle = when {
            cleanTitle.isNotEmpty() -> cleanTitle
            port > 0 -> ":$port"
            else -> defaultTitle
        }
        val resolvedSub = when {
            cleanDev.isNotEmpty() && port > 0 -> "$cleanDev · :$port"; cleanDev.isNotEmpty() -> cleanDev
            port > 0 -> "$cleanTarget · :$port"
            else -> cleanTarget
        }
        val httpPrefix = "http" + "://"; val canonicalUrl = if (port > 0) "${httpPrefix}localhost:$port$cleanPath" else cleanPath; return StageTab(id = "browser:$cleanTarget:$port", kind = StageKind.BROWSER, rawKind = StageKind.BROWSER.raw, title = resolvedTitle, subtitle = resolvedSub, botId = botId, path = cleanPath, url = canonicalUrl, target = cleanTarget, closable = true)
    }
    fun tabFromRef(ref: StageRef, botId: String? = null, filesTitle: String, desktopTitle: String, newTabTitle: String): StageTab {
        val kind = ref.resolvedKind; val rawTitle = ref.title?.trim().orEmpty(); val rawSub = ref.subtitle?.trim().orEmpty()
        return when (kind) {
            StageKind.FILE -> { val cleanPath = ref.path.orEmpty().trim(); val cleanUrl = ref.url.orEmpty().trim(); val base = basename(cleanPath); StageTab(id = ref.id?.takeIf { it.isNotBlank() } ?: if (cleanUrl.startsWith("/api/media/")) "media:$cleanPath" else "file:$cleanPath", kind = StageKind.FILE, rawKind = ref.kind, title = rawTitle.ifEmpty { base.ifEmpty { "file" } }, subtitle = rawSub.ifEmpty { cleanPath.ifEmpty { null } }, botId = botId, path = cleanPath, url = cleanUrl.ifEmpty { null }, closable = ref.closable ?: true) }; StageKind.FILES -> { val cleanPath = ref.path?.trim().orEmpty(); val base = basename(cleanPath); StageTab(id = ref.id?.takeIf { it.isNotBlank() } ?: "files", kind = StageKind.FILES, rawKind = ref.kind, title = rawTitle.ifEmpty { base.ifEmpty { filesTitle } }, subtitle = rawSub.ifEmpty { cleanPath.ifEmpty { null } }, botId = botId, path = cleanPath.ifEmpty { null }, closable = ref.closable ?: true) }; StageKind.DESKTOP_GRID -> desktopGridTab(title = rawTitle.ifEmpty { desktopTitle }); StageKind.DESKTOP -> { val dest = ref.target?.trim().orEmpty().ifEmpty { "local" }; StageTab(id = ref.id?.takeIf { it.isNotBlank() } ?: if (dest == "local") "desktop" else "desktop:$dest", kind = StageKind.DESKTOP, rawKind = ref.kind, title = rawTitle.ifEmpty { desktopTitle }, subtitle = rawSub.ifEmpty { if (dest == "local") null else dest }, botId = botId, target = dest, closable = ref.closable ?: true) }; StageKind.NEW -> newTab(title = rawTitle.ifEmpty { newTabTitle })
            StageKind.TASK -> { val rawId = ref.id?.trim().orEmpty(); val tid = ref.taskId?.trim().orEmpty().ifEmpty { if (rawId.startsWith("task:")) rawId.removePrefix("task:") else rawId }; StageTab(id = rawId.ifEmpty { "task:$tid" }, kind = StageKind.TASK, rawKind = ref.kind, title = rawTitle.ifEmpty { tid.ifEmpty { "Task" } }, subtitle = rawSub.ifEmpty { null }, botId = botId, taskId = tid.ifEmpty { null }, closable = ref.closable ?: true) }; StageKind.RIPPLE -> { val rawId = ref.id?.trim().orEmpty(); val rid = ref.rippleId?.trim().orEmpty().ifEmpty { if (rawId.startsWith("ripple:")) rawId.removePrefix("ripple:") else rawId }; StageTab(id = rawId.ifEmpty { "ripple:$rid" }, kind = StageKind.RIPPLE, rawKind = ref.kind, title = rawTitle.ifEmpty { rid.ifEmpty { "Ripple" } }, subtitle = rawSub.ifEmpty { null }, botId = botId, rippleId = rid.ifEmpty { null }, closable = ref.closable ?: true) }; StageKind.TERMINAL -> { val rawId = ref.id?.trim().orEmpty(); val tid = ref.terminalId?.trim().orEmpty().ifEmpty { if (rawId.startsWith("terminal:")) rawId.removePrefix("terminal:") else rawId }; StageTab(id = rawId.ifEmpty { "terminal:$tid" }, kind = StageKind.TERMINAL, rawKind = ref.kind, title = rawTitle.ifEmpty { "Terminal" }, subtitle = rawSub.ifEmpty { null }, botId = botId, target = ref.target ?: "local", taskId = ref.taskId, terminalId = tid.ifEmpty { null }, closable = ref.closable ?: true) }
            StageKind.BROWSER -> {
                val dest = ref.target?.trim().orEmpty().ifEmpty { "local" }; val parsed = parseLoopbackHttpLink(ref.url.orEmpty())
                val colonPort = ref.url?.trim()?.takeIf { it.startsWith(":") }
                    ?.drop(1)?.takeWhile { it.isDigit() }?.toIntOrNull() ?: 0
                val port = parsed?.port ?: colonPort; if (port > 0) { val pth = parsed?.path ?: normalizeBrowserPath(ref.path); browserTab(target = dest, port = port, deviceName = rawSub.takeIf { it.isNotEmpty() }, title = rawTitle.takeIf { it.isNotEmpty() }, path = pth, botId = botId, defaultTitle = "Browser").copy(id = ref.id?.takeIf { it.isNotBlank() } ?: "browser:$dest:$port", closable = ref.closable ?: true) } else { StageTab(id = ref.resolvedId, kind = StageKind.BROWSER, rawKind = ref.kind, title = rawTitle.ifEmpty { "Browser" }, subtitle = rawSub.ifEmpty { ref.url }, botId = botId, path = ref.path, url = ref.url, target = dest, closable = ref.closable ?: true) }
            }
            StageKind.ARTIFACT, StageKind.MCP_APP -> { val fallbackSub = ref.url ?: ref.resourceUri; StageTab(id = ref.resolvedId, kind = kind, rawKind = ref.kind, title = rawTitle.ifEmpty { ref.kind }, subtitle = rawSub.ifEmpty { fallbackSub }, botId = botId, path = ref.path, url = ref.url, resourceUri = ref.resourceUri, target = ref.target, closable = ref.closable ?: true) }
        }
    }
    fun tabFromOpenEvent(ev: StageOpenEvent, filesTitle: String, desktopTitle: String, newTabTitle: String): StageTab { val ref = StageRef(id = ev.id, kind = ev.kind, title = ev.title, subtitle = ev.subtitle, path = ev.path, url = ev.url, resourceUri = ev.resourceUri, target = ev.target, taskId = ev.taskId, rippleId = ev.rippleId, closable = ev.closable, createdAt = ev.createdAt); return tabFromRef(ref, botId = ev.botId, filesTitle = filesTitle, desktopTitle = desktopTitle, newTabTitle = newTabTitle) }; fun upsert(state: BotStageState, tab: StageTab, activate: Boolean = true): BotStageState { val tabs = state.tabs.toMutableList(); val idx = tabs.indexOfFirst { it.id == tab.id }; if (idx >= 0) { tabs[idx] = tab } else { tabs.add(tab) }; val activeId = if (activate || state.activeTabId.isEmpty()) tab.id else state.activeTabId; return state.copy(tabs = tabs, activeTabId = activeId) }
    fun replaceNewOrOpen(state: BotStageState, tab: StageTab): BotStageState { val active = state.activeTab; if (active == null || active.kind != StageKind.NEW) { return upsert(state, tab, activate = true) }; val tabs = state.tabs.toMutableList(); val existingIdx = tabs.indexOfFirst { it.id == tab.id }; if (existingIdx >= 0) { tabs[existingIdx] = tab; tabs.removeAll { it.id == active.id }; return state.copy(tabs = tabs, activeTabId = tab.id) }; val newIdx = tabs.indexOfFirst { it.id == active.id }; if (newIdx >= 0) { tabs[newIdx] = tab; return state.copy(tabs = tabs, activeTabId = tab.id) }; return upsert(state, tab, activate = true) }
    fun replaceTab(state: BotStageState, oldTabId: String, tab: StageTab): BotStageState { val idx = state.tabs.indexOfFirst { it.id == oldTabId }; if (idx < 0) return upsert(state, tab, activate = true); val tabs = state.tabs.toMutableList(); val dupIdx = tabs.indexOfFirst { it.id == tab.id && it.id != oldTabId }; if (dupIdx >= 0) { tabs.removeAt(dupIdx); val newIdx = tabs.indexOfFirst { it.id == oldTabId }; if (newIdx >= 0) tabs[newIdx] = tab else tabs.add(tab) } else { tabs[idx] = tab }; val nextActive = if (state.activeTabId == oldTabId) tab.id else state.activeTabId; return state.copy(tabs = tabs, activeTabId = nextActive) }
    fun close(state: BotStageState, tabId: String, newTabTitle: String): BotStageState { val idx = state.tabs.indexOfFirst { it.id == tabId }; if (idx < 0) return state; val tabs = state.tabs.toMutableList(); tabs.removeAt(idx); if (tabs.isEmpty()) { val fresh = newTab(title = newTabTitle); return state.copy(tabs = listOf(fresh), activeTabId = fresh.id) }; val nextActive = if (state.activeTabId == tabId) { tabs[minOf(idx, tabs.size - 1)].id } else { state.activeTabId }; return state.copy(tabs = tabs, activeTabId = nextActive) }; fun ensureNonEmpty(state: BotStageState, newTabTitle: String): BotStageState { if (state.tabs.isEmpty()) { val fresh = newTab(title = newTabTitle); return state.copy(tabs = listOf(fresh), activeTabId = fresh.id) }; if (state.tabs.none { it.id == state.activeTabId }) { return state.copy(activeTabId = state.tabs.first().id) }; return state }
}
