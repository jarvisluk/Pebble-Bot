package ai.pebble.android.data

import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

private const val DRAFT_STORAGE_PREFIX = "pebble.chatDrafts.v1."
private const val MAX_PERSISTED_DRAFTS = 100
private val draftJson = Json { ignoreUnknownKeys = true }

fun botDraftKey(botId: String): String {
    val id = botId.trim()
    return if (id.isEmpty()) "" else "bot:$id"
}

fun taskDraftKey(taskId: String): String {
    val id = taskId.trim()
    return if (id.isEmpty()) "" else "task:$id"
}

fun rippleDraftKey(rippleId: String): String {
    val id = rippleId.trim()
    return if (id.isEmpty()) "" else "ripple:$id"
}

internal fun encodeChatDraftsJson(drafts: Map<String, String>): String? {
    val filtered = drafts.filter { (k, v) -> k.isNotEmpty() && v.isNotEmpty() }
    if (filtered.isEmpty()) return null
    val capped = if (filtered.size > MAX_PERSISTED_DRAFTS) {
        val entries = filtered.entries.toList()
        entries.takeLast(MAX_PERSISTED_DRAFTS).associate { it.key to it.value }
    } else {
        filtered
    }
    return draftJson.encodeToString(capped)
}

internal fun decodeChatDraftsJson(raw: String?): Map<String, String> {
    if (raw.isNullOrBlank()) return emptyMap()
    return runCatching {
        draftJson.decodeFromString<Map<String, String>>(raw)
            .filter { (k, v) -> k.isNotEmpty() && v.isNotEmpty() }
    }.getOrDefault(emptyMap())
}

private fun PebbleStore.activeDraftScope(): String {
    val sid = activeServerId?.trim().orEmpty()
    if (sid.isNotEmpty()) return sid
    val url = baseURL.trim()
    return url.ifEmpty { "default" }
}

private fun PebbleStore.draftStorageKey(scope: String): String = DRAFT_STORAGE_PREFIX + scope

fun PebbleStore.ensureChatDraftsLoaded() {
    val currentScope = activeDraftScope()
    if (chatDraftLoadedScope == currentScope) return
    chatDraftLoadedScope = currentScope
    chatDraftPersistJob?.cancel()
    chatDraftPersistJob = null
    chatDraftAttachments.clear()
    chatDrafts.clear()
    val raw = prefs.getString(draftStorageKey(currentScope), null)
    val loaded = decodeChatDraftsJson(raw)
    if (loaded.isNotEmpty()) {
        chatDrafts.putAll(loaded)
    }
    chatDraftScopeNonce += 1
}

fun PebbleStore.chatDraftSyncToken(key: String): Int {
    if (key.isEmpty()) return chatDraftScopeNonce
    return chatDraftScopeNonce * 1_000_003 + (chatDraftResetNonce[key] ?: 0)
}

fun PebbleStore.getChatDraft(key: String): String {
    if (key.isEmpty()) return ""
    ensureChatDraftsLoaded()
    return chatDrafts[key].orEmpty()
}

fun PebbleStore.setChatDraft(key: String, text: String, notifyExternal: Boolean = false) {
    if (key.isEmpty()) return
    ensureChatDraftsLoaded()
    val prev = chatDrafts[key].orEmpty()
    if (prev == text) return
    if (text.isEmpty()) {
        chatDrafts.remove(key)
    } else {
        chatDrafts[key] = text
    }
    if (notifyExternal) {
        chatDraftResetNonce[key] = (chatDraftResetNonce[key] ?: 0) + 1
    }
    scheduleChatDraftPersist()
}

fun PebbleStore.getChatDraftAttachments(key: String): List<PendingAttachment> {
    if (key.isEmpty()) return emptyList()
    ensureChatDraftsLoaded()
    return chatDraftAttachments[key]?.toList().orEmpty()
}

fun PebbleStore.setChatDraftAttachments(key: String, items: List<PendingAttachment>) {
    if (key.isEmpty()) return
    ensureChatDraftsLoaded()
    if (items.isEmpty()) {
        chatDraftAttachments.remove(key)
    } else {
        chatDraftAttachments[key] = items.toMutableList()
    }
}

fun PebbleStore.clearChatDraft(key: String) {
    if (key.isEmpty()) return
    ensureChatDraftsLoaded()
    val removedText = chatDrafts.remove(key) != null
    chatDraftAttachments.remove(key)
    chatDraftResetNonce[key] = (chatDraftResetNonce[key] ?: 0) + 1
    if (removedText) {
        scheduleChatDraftPersist()
    }
}

private fun PebbleStore.scheduleChatDraftPersist() {
    val storageKey = draftStorageKey(activeDraftScope())
    val snapshot = chatDrafts.toMap()
    chatDraftPersistJob?.cancel()
    chatDraftPersistJob = scope.launch {
        delay(150L)
        val encoded = encodeChatDraftsJson(snapshot)
        if (encoded == null) {
            prefs.edit().remove(storageKey).apply()
        } else {
            prefs.edit().putString(storageKey, encoded).apply()
        }
    }
}
