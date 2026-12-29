package ai.pebble.android.data

import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

fun parsePermissionClampPayload(raw: JsonElement?): PermissionClampInfo? {
    val obj = raw as? JsonObject ?: return null
    val requestedMode = obj["requestedMode"]?.asDisplayString()?.trim().orEmpty()
    val effectiveMode = obj["effectiveMode"]?.asDisplayString()?.trim().orEmpty()
    if (requestedMode.isEmpty() || effectiveMode.isEmpty()) return null
    return PermissionClampInfo(
        requestedMode = requestedMode,
        effectiveMode = effectiveMode,
        ceilingMode = obj["ceilingMode"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() },
        deviceId = obj["deviceId"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() },
        deviceName = obj["deviceName"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() },
        reason = obj["reason"]?.asDisplayString()?.trim()?.takeIf { it.isNotEmpty() },
    )
}

fun resolveTaskPermissionClamp(
    task: BotTask?,
    events: List<BotTaskEvent>? = null,
): PermissionClampInfo? {
    val direct = task?.permissionClamp
    if (direct != null && direct.requestedMode.trim().isNotEmpty() && direct.effectiveMode.trim().isNotEmpty()) {
        return direct.copy(
            requestedMode = direct.requestedMode.trim(),
            effectiveMode = direct.effectiveMode.trim(),
            ceilingMode = direct.ceilingMode?.trim()?.takeIf { it.isNotEmpty() },
            deviceId = direct.deviceId?.trim()?.takeIf { it.isNotEmpty() },
            deviceName = direct.deviceName?.trim()?.takeIf { it.isNotEmpty() },
            reason = direct.reason?.trim()?.takeIf { it.isNotEmpty() },
        )
    }
    if (!events.isNullOrEmpty()) {
        for (i in events.lastIndex downTo 0) {
            val ev = events[i]
            if (ev.eventType == "permission_clamped") {
                val parsed = parsePermissionClampPayload(ev.payload)
                if (parsed != null) return parsed
            }
        }
    }
    return null
}

private fun localizedClampPermMode(
    mode: String,
    t: (String, Map<String, Any>) -> String,
): String {
    val clean = normalizePermissionMode(mode)
    if (clean.isEmpty()) return mode.trim()
    val key = "permMode_$clean"
    val label = t(key, emptyMap())
    return if (label != key) label else clean
}

fun formatPermissionClampBannerText(
    clamp: PermissionClampInfo,
    t: (String, Map<String, Any>) -> String,
): String {
    val requested = localizedClampPermMode(clamp.requestedMode, t)
    val effective = localizedClampPermMode(clamp.effectiveMode, t)
    if (clamp.reason == "parent_task_ceiling") {
        return t("taskPermClampedParentBanner", mapOf("requested" to requested, "effective" to effective))
    }
    val device = clamp.deviceName?.trim()?.takeIf { it.isNotEmpty() }
        ?: clamp.deviceId?.trim()?.takeIf { it.isNotEmpty() }
        ?: "device"
    return t("taskPermClampedBanner", mapOf("device" to device, "requested" to requested, "effective" to effective))
}

fun formatPermissionClampDetailText(
    clamp: PermissionClampInfo,
    t: (String, Map<String, Any>) -> String,
): String {
    val requested = localizedClampPermMode(clamp.requestedMode, t)
    val effective = localizedClampPermMode(clamp.effectiveMode, t)
    if (clamp.reason == "parent_task_ceiling") {
        return t("taskPermClampedParentBanner", mapOf("requested" to requested, "effective" to effective))
    }
    val device = clamp.deviceName?.trim()?.takeIf { it.isNotEmpty() }
        ?: clamp.deviceId?.trim()?.takeIf { it.isNotEmpty() }
        ?: "device"
    return t("taskPermClampedDetail", mapOf("effective" to effective, "requested" to requested, "device" to device))
}

fun formatPermissionClampBadgeText(
    clamp: PermissionClampInfo,
    t: (String, Map<String, Any>) -> String,
): String {
    val effective = localizedClampPermMode(clamp.effectiveMode, t)
    return t("taskPermClampedBadge", mapOf("effective" to effective))
}
