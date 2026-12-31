package ai.pebble.android.data
import androidx.compose.runtime.Immutable; import kotlinx.serialization.Serializable; import java.util.UUID
@Immutable @Serializable data class BotGroup(val id: String, val name: String, val botIds: List<String> = emptyList(), val collapsed: Boolean = false)
@Immutable @Serializable data class BotManualEntry(val type: String, val id: String) {
    val isGroup: Boolean get() = type == TYPE_GROUP
    companion object {
        const val TYPE_BOT = "bot"; const val TYPE_GROUP = "group"
        fun bot(id: String) = BotManualEntry(TYPE_BOT, id)
        fun group(id: String) = BotManualEntry(TYPE_GROUP, id)
    }
}
@Immutable data class ResolvedBotItem(val rawIndex: Int, val bot: BotStatus) { val id: String get() = bot.id }
@Immutable sealed interface ResolvedManualItem {
    val key: String
    @Immutable data class BotEntry(val item: ResolvedBotItem) : ResolvedManualItem {
        override val key: String get() = "bot:${item.id}"
    }
    @Immutable data class GroupEntry(val group: BotGroup, val members: List<ResolvedBotItem>) : ResolvedManualItem {
        override val key: String get() = "group:${group.id}"
    }
}
@Immutable data class ResolvedBotList(val pinned: List<ResolvedBotItem> = emptyList(), val recentUnpinned: List<ResolvedBotItem> = emptyList(), val manualItems: List<ResolvedManualItem> = emptyList(), val searchResults: List<ResolvedBotItem> = emptyList(), val isSearching: Boolean = false) {
    val showPinnedDivider: Boolean
        get() = !isSearching && pinned.isNotEmpty() && (recentUnpinned.isNotEmpty() || manualItems.isNotEmpty())
    val isEmpty: Boolean
        get() = if (isSearching) searchResults.isEmpty() else pinned.isEmpty() && recentUnpinned.isEmpty() && manualItems.isEmpty()
    fun flattenedItems(): List<ResolvedBotItem> {
        if (isSearching) return searchResults
        val out = ArrayList<ResolvedBotItem>(pinned.size + recentUnpinned.size + manualItems.size)
        out.addAll(pinned)
        if (recentUnpinned.isNotEmpty()) {
            out.addAll(recentUnpinned)
        } else {
            for (entry in manualItems) {
                when (entry) {
                    is ResolvedManualItem.BotEntry -> out.add(entry.item)
                    is ResolvedManualItem.GroupEntry -> out.addAll(entry.members)
                }
            }
        }
        return out
    }
    fun flattenedBots(): List<BotStatus> = flattenedItems().map { it.bot }
}
internal fun containsIgnoreCaseAsciiFast(haystack: String?, needleLower: String): Boolean {
    if (haystack == null) return false
    val nLen = needleLower.length
    if (nLen == 0) return true
    val hLen = haystack.length
    if (hLen < nLen) return false
    val f0 = needleLower[0]
    if (f0.code >= 128) return haystack.contains(needleLower, ignoreCase = true)
    val f0Upper = if (f0 in 'a'..'z') (f0.code - 32).toChar() else f0
    val limit = hLen - nLen
    var i = 0
    while (i <= limit) {
        val c = haystack[i]
        if (c == f0 || c == f0Upper) {
            var j = 1
            while (j < nLen) {
                val hc = haystack[i + j]
                val nc = needleLower[j]
                if (hc != nc) {
                    if (nc.code >= 128) return haystack.contains(needleLower, ignoreCase = true)
                    if (hc !in 'A'..'Z' || (hc.code or 32) != nc.code) break
                }
                j++
            }
            if (j == nLen) return true
        }
        i++
    }
    return false
}
@Immutable data class BotListLayoutState(val pinnedIds: List<String> = emptyList(), val groups: List<BotGroup> = emptyList(), val entries: List<BotManualEntry> = emptyList()) {
    fun groupIdFor(botId: String): String? = groups.firstOrNull { botId in it.botIds }?.id
    fun flattenedManualBotIds(): List<String> { val out = mutableListOf<String>(); val seen = HashSet<String>(); val groupMap = groups.associateBy { it.id }; for (entry in entries) { if (entry.isGroup) { groupMap[entry.id]?.botIds?.forEach { bid -> if (seen.add(bid)) out.add(bid) } } else if (seen.add(entry.id)) { out.add(entry.id) } }; for (g in groups) { for (bid in g.botIds) { if (seen.add(bid)) out.add(bid) } }; return out }; fun togglePin(botId: String): BotListLayoutState { val next = pinnedIds.toMutableList(); if (botId in next) next.remove(botId) else next.add(0, botId); return copy(pinnedIds = next.distinct()) }; fun reorderPinned(draggedId: String, targetId: String, validBotIds: List<String>): BotListLayoutState { if (draggedId == targetId) return this; val validSet = validBotIds.toSet(); val next = pinnedIds.filter { it in validSet }.distinct().toMutableList(); val from = next.indexOf(draggedId); val to = next.indexOf(targetId); if (from < 0 || to < 0 || from == to) return this; val item = next.removeAt(from); next.add(to, item); return copy(pinnedIds = next) }
    fun createGroup(name: String, initialBotId: String? = null, allBotIds: List<String>): Pair<BotListLayoutState, String?> {
        val trimmed = name.trim(); if (trimmed.isEmpty()) return this to null; val base = materializeEntries(allBotIds); val newId = "grp_${UUID.randomUUID().toString().replace("-", "").take(8)}"; val nextPinned = base.pinnedIds.toMutableList(); val nextGroups = base.groups.map { it.copy(botIds = it.botIds.toMutableList()) }.toMutableList(); val nextEntries = base.entries.toMutableList(); var insertAt = 0; val initialMembers = mutableListOf<String>(); if (initialBotId != null) { nextPinned.removeAll { it == initialBotId }; val oldGroupIdx = nextGroups.indexOfFirst { initialBotId in it.botIds }; if (oldGroupIdx >= 0) { val oldGroupId = nextGroups[oldGroupIdx].id; nextGroups[oldGroupIdx] = nextGroups[oldGroupIdx].copy(botIds = nextGroups[oldGroupIdx].botIds.filter { it != initialBotId }); val entryIdx = nextEntries.indexOf(BotManualEntry.group(oldGroupId)); if (entryIdx >= 0) insertAt = entryIdx + 1 } else { val entryIdx = nextEntries.indexOf(BotManualEntry.bot(initialBotId)); if (entryIdx >= 0) { insertAt = entryIdx; nextEntries.removeAt(entryIdx) } }; initialMembers.add(initialBotId) }; nextGroups.add(BotGroup(id = newId, name = trimmed, botIds = initialMembers, collapsed = false)); nextEntries.add(insertAt.coerceIn(0, nextEntries.size), BotManualEntry.group(newId)); return BotListLayoutState(pinnedIds = nextPinned, groups = nextGroups, entries = nextEntries) to newId
    }
    fun renameGroup(groupId: String, name: String): BotListLayoutState { val trimmed = name.trim(); if (trimmed.isEmpty()) return this; if (groups.none { it.id == groupId }) return this; return copy(groups = groups.map { if (it.id == groupId) it.copy(name = trimmed) else it }) }; fun dissolveGroup(groupId: String): BotListLayoutState { val target = groups.firstOrNull { it.id == groupId } ?: return this; val nextGroups = groups.filter { it.id != groupId }; val nextEntries = entries.toMutableList(); val entryIdx = nextEntries.indexOf(BotManualEntry.group(groupId)); val replacements = target.botIds.map { BotManualEntry.bot(it) }; if (entryIdx >= 0) { nextEntries.removeAt(entryIdx); nextEntries.addAll(entryIdx, replacements) } else { nextEntries.addAll(replacements) }; return copy(groups = nextGroups, entries = nextEntries.distinct()) }; fun toggleGroupCollapsed(groupId: String): BotListLayoutState { if (groups.none { it.id == groupId }) return this; return copy(groups = groups.map { if (it.id == groupId) it.copy(collapsed = !it.collapsed) else it }) }
    fun moveBotToGroup(botId: String, groupId: String?, allBotIds: List<String>): BotListLayoutState {
        val base = materializeEntries(allBotIds); val oldGroupId = base.groupIdFor(botId); val nextPinned = base.pinnedIds.toMutableList(); val nextGroups = base.groups.toMutableList(); val nextEntries = base.entries.toMutableList(); if (groupId != null) { val targetIdx = nextGroups.indexOfFirst { it.id == groupId }; if (targetIdx < 0) return this; val wasPinned = botId in nextPinned; if (oldGroupId == groupId && !wasPinned) return this; nextPinned.removeAll { it == botId }; for (i in nextGroups.indices) { nextGroups[i] = nextGroups[i].copy(botIds = nextGroups[i].botIds.filter { it != botId }) }; nextEntries.removeAll { it == BotManualEntry.bot(botId) }; nextGroups[targetIdx] = nextGroups[targetIdx].copy(botIds = nextGroups[targetIdx].botIds + botId); return BotListLayoutState(nextPinned, nextGroups, nextEntries) } else { if (oldGroupId == null) return this; for (i in nextGroups.indices) { nextGroups[i] = nextGroups[i].copy(botIds = nextGroups[i].botIds.filter { it != botId }) }; nextEntries.removeAll { it == BotManualEntry.bot(botId) }; val entryIdx = nextEntries.indexOf(BotManualEntry.group(oldGroupId)); if (entryIdx >= 0) { nextEntries.add(entryIdx + 1, BotManualEntry.bot(botId)) } else { nextEntries.add(BotManualEntry.bot(botId)) }; return BotListLayoutState(nextPinned, nextGroups, nextEntries) }
    }
    fun reorderManualBot(draggedId: String, targetBotId: String, allBotIds: List<String>): BotListLayoutState {
        if (draggedId == targetBotId) return this; if (draggedId in pinnedIds || targetBotId in pinnedIds) return this; val base = materializeEntries(allBotIds); val nextGroups = base.groups.toMutableList(); val nextEntries = base.entries.toMutableList(); val targetGroupIdx = nextGroups.indexOfFirst { targetBotId in it.botIds }; if (targetGroupIdx >= 0) { val sameMembers = nextGroups[targetGroupIdx].botIds.toMutableList(); val fromSame = sameMembers.indexOf(draggedId); val toSame = sameMembers.indexOf(targetBotId); if (fromSame >= 0 && toSame >= 0) { if (fromSame == toSame) return this; val item = sameMembers.removeAt(fromSame); sameMembers.add(toSame, item); nextGroups[targetGroupIdx] = nextGroups[targetGroupIdx].copy(botIds = sameMembers); return base.copy(groups = nextGroups) }; for (i in nextGroups.indices) { nextGroups[i] = nextGroups[i].copy(botIds = nextGroups[i].botIds.filter { it != draggedId }) }; nextEntries.removeAll { it == BotManualEntry.bot(draggedId) }; val updatedMembers = nextGroups[targetGroupIdx].botIds.toMutableList(); val insertAt = updatedMembers.indexOf(targetBotId).let { if (it < 0) updatedMembers.size else it }; updatedMembers.add(insertAt, draggedId); nextGroups[targetGroupIdx] = nextGroups[targetGroupIdx].copy(botIds = updatedMembers); return base.copy(groups = nextGroups, entries = nextEntries) }
        for (i in nextGroups.indices) { nextGroups[i] = nextGroups[i].copy(botIds = nextGroups[i].botIds.filter { it != draggedId }) }; val from = nextEntries.indexOf(BotManualEntry.bot(draggedId)); val to = nextEntries.indexOf(BotManualEntry.bot(targetBotId)); if (from >= 0 && to >= 0) { if (from == to) return this; val item = nextEntries.removeAt(from); nextEntries.add(to, item); return base.copy(groups = nextGroups, entries = nextEntries) }
        nextEntries.removeAll { it == BotManualEntry.bot(draggedId) }
        val targetPos = nextEntries.indexOf(BotManualEntry.bot(targetBotId)); if (targetPos >= 0) { nextEntries.add(targetPos, BotManualEntry.bot(draggedId)) } else { nextEntries.add(BotManualEntry.bot(draggedId)) }; return base.copy(groups = nextGroups, entries = nextEntries)
    }
    fun reorderManualGroup(draggedGroupId: String, targetEntry: BotManualEntry, allBotIds: List<String>): BotListLayoutState { if (targetEntry == BotManualEntry.group(draggedGroupId)) return this; val base = materializeEntries(allBotIds); val nextEntries = base.entries.toMutableList(); val from = nextEntries.indexOf(BotManualEntry.group(draggedGroupId)); val to = nextEntries.indexOf(targetEntry); if (from < 0 || to < 0 || from == to) return this; val item = nextEntries.removeAt(from); nextEntries.add(to, item); return base.copy(entries = nextEntries) }
    fun resolve(bots: List<BotStatus>, lastTimestamps: Map<String, String>, sortMode: BotSortMode, query: String): ResolvedBotList {
        val q = query.trim().lowercase()
        val indexed = List(bots.size) { idx -> ResolvedBotItem(idx, bots[idx]) }
        if (q.isNotEmpty()) {
            val matched = ArrayList<ResolvedBotItem>(bots.size)
            for (item in indexed) {
                val b = item.bot
                if (containsIgnoreCaseAsciiFast(b.displayName, q) ||
                    containsIgnoreCaseAsciiFast(b.trimmedTag, q) ||
                    containsIgnoreCaseAsciiFast(b.id, q) ||
                    containsIgnoreCaseAsciiFast(b.description, q)
                ) {
                    matched.add(item)
                }
            }
            if (matched.size <= 1) return ResolvedBotList(searchResults = matched, isSearching = true)
            val pinnedRank = if (pinnedIds.isEmpty()) emptyMap() else HashMap<String, Int>(pinnedIds.size * 2).apply {
                for (i in pinnedIds.indices) { putIfAbsent(pinnedIds[i], i) }
            }
            val flatOrder = if (sortMode == BotSortMode.MANUAL) {
                val flat = flattenedManualBotIds()
                HashMap<String, Int>(flat.size * 2).apply { for (i in flat.indices) { putIfAbsent(flat[i], i) } }
            } else {
                emptyMap()
            }
            matched.sortWith { a, b ->
                val ap = pinnedRank[a.id]; val bp = pinnedRank[b.id]
                if (ap != null && bp != null) return@sortWith ap.compareTo(bp)
                if (ap != null) return@sortWith -1
                if (bp != null) return@sortWith 1
                when (sortMode) {
                    BotSortMode.RECENT -> {
                        val ta = lastTimestamps[a.id].orEmpty(); val tb = lastTimestamps[b.id].orEmpty()
                        if (ta != tb) return@sortWith tb.compareTo(ta)
                        a.rawIndex.compareTo(b.rawIndex)
                    }
                    BotSortMode.MANUAL -> {
                        val ma = flatOrder[a.id]; val mb = flatOrder[b.id]
                        if (ma != null && mb != null) return@sortWith ma.compareTo(mb)
                        if (ma != null) return@sortWith -1
                        if (mb != null) return@sortWith 1
                        a.rawIndex.compareTo(b.rawIndex)
                    }
                }
            }
            return ResolvedBotList(searchResults = matched, isSearching = true)
        }
        if (pinnedIds.isEmpty() && sortMode == BotSortMode.RECENT) {
            val unpinned = indexed.sortedWith { a, b ->
                val ta = lastTimestamps[a.id].orEmpty(); val tb = lastTimestamps[b.id].orEmpty()
                if (ta != tb) return@sortedWith tb.compareTo(ta)
                a.rawIndex.compareTo(b.rawIndex)
            }
            return ResolvedBotList(pinned = emptyList(), recentUnpinned = unpinned)
        }
        val byId = HashMap<String, ResolvedBotItem>(indexed.size * 2).apply { for (item in indexed) put(item.id, item) }
        val pinned = ArrayList<ResolvedBotItem>(pinnedIds.size)
        val pinnedSet = HashSet<String>(pinnedIds.size * 2)
        for (pid in pinnedIds) {
            val item = byId[pid] ?: continue
            pinned.add(item)
            pinnedSet.add(item.id)
        }
        if (sortMode == BotSortMode.RECENT) {
            val unpinned = ArrayList<ResolvedBotItem>(indexed.size)
            for (item in indexed) { if (item.id !in pinnedSet) unpinned.add(item) }
            unpinned.sortWith { a, b ->
                val ta = lastTimestamps[a.id].orEmpty(); val tb = lastTimestamps[b.id].orEmpty()
                if (ta != tb) return@sortWith tb.compareTo(ta)
                a.rawIndex.compareTo(b.rawIndex)
            }
            return ResolvedBotList(pinned = pinned, recentUnpinned = unpinned)
        }
        val groupMap = HashMap<String, BotGroup>(groups.size * 2).apply { for (g in groups) put(g.id, g) }
        val groupedBotSet = HashSet<String>().apply { for (g in groups) addAll(g.botIds) }
        val emittedGroups = HashSet<String>(groups.size * 2)
        val emittedBots = HashSet<String>(indexed.size * 2)
        val manualItems = ArrayList<ResolvedManualItem>(entries.size + groups.size)
        for (entry in entries) {
            if (entry.isGroup) {
                val g = groupMap[entry.id] ?: continue
                if (!emittedGroups.add(g.id)) continue
                val members = ArrayList<ResolvedBotItem>(g.botIds.size)
                for (bid in g.botIds) {
                    if (bid !in pinnedSet && emittedBots.add(bid)) { byId[bid]?.let { members.add(it) } }
                }
                manualItems.add(ResolvedManualItem.GroupEntry(g, members))
            } else {
                val bid = entry.id
                if (bid in pinnedSet || bid in groupedBotSet) continue
                val item = byId[bid] ?: continue
                if (emittedBots.add(bid)) { manualItems.add(ResolvedManualItem.BotEntry(item)) }
            }
        }
        for (g in groups) {
            if (!emittedGroups.add(g.id)) continue
            val members = ArrayList<ResolvedBotItem>(g.botIds.size)
            for (bid in g.botIds) {
                if (bid !in pinnedSet && emittedBots.add(bid)) { byId[bid]?.let { members.add(it) } }
            }
            manualItems.add(ResolvedManualItem.GroupEntry(g, members))
        }
        for (item in indexed) {
            if (item.id !in pinnedSet && emittedBots.add(item.id)) { manualItems.add(ResolvedManualItem.BotEntry(item)) }
        }
        return ResolvedBotList(pinned = pinned, manualItems = manualItems)
    }
    fun orderedBots(bots: List<BotStatus>, lastTimestamps: Map<String, String>, sortMode: BotSortMode, query: String = ""): List<BotStatus> =
        resolve(bots = bots, lastTimestamps = lastTimestamps, sortMode = sortMode, query = query).flattenedBots()
    internal fun materializeEntries(allBotIds: List<String>): BotListLayoutState {
        val validBotSet = HashSet<String>(allBotIds.size * 2)
        for (i in allBotIds.indices) validBotSet.add(allBotIds[i])
        val validGroupIds = HashSet<String>(groups.size * 2)
        var groupedCount = 0
        for (i in groups.indices) {
            val g = groups[i]
            validGroupIds.add(g.id)
            groupedCount += g.botIds.size
        }
        val groupedBotSet = HashSet<String>(groupedCount * 2)
        for (i in groups.indices) {
            val ids = groups[i].botIds
            for (j in ids.indices) groupedBotSet.add(ids[j])
        }
        val next = ArrayList<BotManualEntry>(allBotIds.size + groups.size)
        val seenGroups = HashSet<String>(groups.size * 2)
        val seenBots = HashSet<String>(allBotIds.size * 2)
        for (i in entries.indices) {
            val e = entries[i]
            if (e.isGroup) {
                if (e.id in validGroupIds && seenGroups.add(e.id)) next.add(e)
            } else {
                if (e.id in validBotSet && e.id !in groupedBotSet && seenBots.add(e.id)) next.add(e)
            }
        }
        for (i in groups.indices) {
            val gid = groups[i].id
            if (seenGroups.add(gid)) next.add(BotManualEntry.group(gid))
        }
        for (i in allBotIds.indices) {
            val bid = allBotIds[i]
            if (bid !in groupedBotSet && seenBots.add(bid)) next.add(BotManualEntry.bot(bid))
        }
        return copy(entries = next)
    }
}
