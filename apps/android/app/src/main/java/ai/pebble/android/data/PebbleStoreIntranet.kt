package ai.pebble.android.data

import ai.pebble.android.ui.desktop.StageStateOps

fun PebbleStore.normalizeDeviceTargetForIntranet(rawTarget: String?): String {
    val raw = rawTarget?.trim().orEmpty()
    if (raw.isEmpty() || raw == "local") return "local"
    val base = when {
        raw.startsWith("local:virtual:") -> return "local"
        raw.contains(":virtual:") -> raw.substringBefore(":virtual:")
        else -> raw
    }
    val selfId = effectiveSelfHostId
    if (selfId.isNotEmpty() && (base == selfId || base == "host:$selfId")) {
        return "local"
    }
    if (base.startsWith("host:") || base.startsWith("node:")) {
        return base
    }
    if (nodes.any { it.id == base }) {
        return base
    }
    if (clusterStatus?.hosts.orEmpty().any { it.hostId == base }) {
        return "host:$base"
    }
    return base
}

fun PebbleStore.deviceDisplayNameForIntranet(rawTarget: String?): String {
    val norm = normalizeDeviceTargetForIntranet(rawTarget)
    if (norm == "local") {
        val selfHost = clusterStatus?.hosts.orEmpty().firstOrNull { it.isSelf }
        if (selfHost != null && selfHost.name.isNotBlank()) return selfHost.name
        return t("localDesktopName")
    }
    if (norm.startsWith("host:")) {
        val hid = norm.removePrefix("host:")
        clusterStatus?.hosts.orEmpty().firstOrNull { it.hostId == hid }?.name?.takeIf { it.isNotBlank() }?.let { return it }
        clusterStatus?.peers.orEmpty().firstOrNull { it.id == hid }?.name?.takeIf { it.isNotBlank() }?.let { return it }
    }
    val plainId = norm.removePrefix("node:")
    nodes.firstOrNull { it.id == plainId || it.id == norm }?.name?.takeIf { it.isNotBlank() }?.let { return it }
    clusterStatus?.peers.orEmpty().firstOrNull { it.id == plainId || it.id == norm }?.name?.takeIf { it.isNotBlank() }?.let { return it }
    desktopTargets.firstOrNull { it.id == norm }?.let { return desktopTargetDisplayName(it) }
    return norm.removePrefix("host:")
}

suspend fun PebbleStore.fetchIntranetServices(force: Boolean = false): IntranetServicesResponse =
    api.fetchIntranetServices(force = force)

suspend fun PebbleStore.createIntranetSession(
    target: String,
    port: Int,
    path: String = "/",
    url: String? = null,
): IntranetCreateSessionResponse =
    api.createIntranetSession(target = target, port = port, path = path, url = url)

suspend fun PebbleStore.setIntranetPortHidden(port: Int, hidden: Boolean): IntranetHiddenPortsResponse =
    api.setIntranetPortHidden(port = port, hidden = hidden)

suspend fun PebbleStore.updateIntranetAllowPeerAccess(allowPeerAccess: Boolean): SettingsData {
    val updated = api.updateIntranetAllowPeerAccess(allowPeerAccess)
    settings = updated
    return updated
}

fun PebbleStore.dismissPendingIntranetPick() {
    pendingIntranetPick = null
}

suspend fun PebbleStore.resolveLoopbackBrowserTab(
    rawHref: String,
    botId: String?,
    messageRole: String? = null,
    messageOriginHost: String? = null,
    taskTarget: String? = null,
): StageTab? {
    val parsed = parseLoopbackHttpLink(rawHref) ?: return null
    val resolvedBotId = botId?.trim().orEmpty().ifEmpty { bots.firstOrNull()?.id.orEmpty() }
    val bot = bots.firstOrNull { it.id == resolvedBotId }

    // 1. Sub-bot task execution device takes highest precedence
    val cleanTaskTarget = taskTarget?.trim().orEmpty()
    if (cleanTaskTarget.isNotEmpty()) {
        val norm = normalizeDeviceTargetForIntranet(cleanTaskTarget)
        return StageStateOps.browserTab(
            target = norm,
            port = parsed.port,
            deviceName = deviceDisplayNameForIntranet(norm),
            title = null,
            path = parsed.path,
            botId = resolvedBotId.ifEmpty { null },
            defaultTitle = t("stageBrowserTab"),
        )
    }

    // 2. Explicit bot device binding (projectTarget -> desktopTarget)
    val boundTarget = bot?.projectTarget?.trim()?.takeIf { it.isNotEmpty() }
        ?: bot?.desktopTarget?.trim()?.takeIf { it.isNotEmpty() }
    if (!boundTarget.isNullOrEmpty()) {
        val norm = normalizeDeviceTargetForIntranet(boundTarget)
        return StageStateOps.browserTab(
            target = norm,
            port = parsed.port,
            deviceName = deviceDisplayNameForIntranet(norm),
            title = null,
            path = parsed.path,
            botId = resolvedBotId.ifEmpty { null },
            defaultTitle = t("stageBrowserTab"),
        )
    }

    // 3. Agent/assistant message originHost (NOT user-authored messages, whose originHost is only the storage Hub)
    val cleanRole = messageRole?.trim()?.lowercase().orEmpty()
    val cleanOrigin = messageOriginHost?.trim().orEmpty()
    if (cleanRole.isNotEmpty() && cleanRole != "user" && cleanOrigin.isNotEmpty()) {
        val norm = normalizeDeviceTargetForIntranet(cleanOrigin)
        return StageStateOps.browserTab(
            target = norm,
            port = parsed.port,
            deviceName = deviceDisplayNameForIntranet(norm),
            title = null,
            path = parsed.path,
            botId = resolvedBotId.ifEmpty { null },
            defaultTitle = t("stageBrowserTab"),
        )
    }

    // 4. Unbound user message or generic link: query discovered intranet services for this port
    val matching = runCatching {
        fetchIntranetServices(force = false).services.orEmpty().filter { it.port == parsed.port }
    }.getOrDefault(emptyList())

    if (matching.size == 1) {
        val svc = matching.first()
        return StageStateOps.browserTab(
            target = svc.target,
            port = svc.port,
            deviceName = svc.deviceName,
            title = svc.title,
            path = parsed.path,
            botId = resolvedBotId.ifEmpty { null },
            defaultTitle = t("stageBrowserTab"),
        )
    }
    if (matching.size >= 2) {
        pendingIntranetPick = PendingIntranetDevicePick(
            botId = resolvedBotId,
            port = parsed.port,
            path = parsed.path,
            services = matching,
        )
        return null
    }

    val fallbackTarget = normalizeDeviceTargetForIntranet(activeDesktopTarget.target)
    return StageStateOps.browserTab(
        target = fallbackTarget,
        port = parsed.port,
        deviceName = deviceDisplayNameForIntranet(fallbackTarget),
        title = null,
        path = parsed.path,
        botId = resolvedBotId.ifEmpty { null },
        defaultTitle = t("stageBrowserTab"),
    )
}
