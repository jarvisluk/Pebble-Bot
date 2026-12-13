package ai.pebble.android.ui.settings

internal val NODE_PRIORITY_TIERS: List<String> = listOf("primary", "standard", "on_demand", "client_only")

internal fun normalizeNodePriorityTier(raw: String?): String = when (raw?.trim()?.lowercase()) {
    "primary" -> "primary"
    "standard" -> "standard"
    "on_demand" -> "on_demand"
    "client_only" -> "client_only"
    else -> "standard"
}

internal fun nodePriorityLabelKey(tier: String?): String = when (normalizeNodePriorityTier(tier)) {
    "primary" -> "nodePriorityPrimary"
    "on_demand" -> "nodePriorityOnDemand"
    "client_only" -> "nodePriorityClientOnly"
    else -> "nodePriorityStandard"
}

internal fun nodePriorityDescKey(tier: String?): String = when (normalizeNodePriorityTier(tier)) {
    "primary" -> "nodePriorityPrimaryDesc"
    "on_demand" -> "nodePriorityOnDemandDesc"
    "client_only" -> "nodePriorityClientOnlyDesc"
    else -> "nodePriorityStandardDesc"
}

internal fun nodePriorityTierText(tier: String?, t: (String) -> String): String =
    t(nodePriorityLabelKey(tier))

internal fun nodePriorityTierDesc(tier: String?, t: (String) -> String): String =
    t(nodePriorityDescKey(tier))

internal fun shortMeshPeerId(peerId: String?): String {
    val clean = peerId.orEmpty().trim()
    return if (clean.length <= 20) clean else "${clean.take(10)}…${clean.takeLast(6)}"
}
