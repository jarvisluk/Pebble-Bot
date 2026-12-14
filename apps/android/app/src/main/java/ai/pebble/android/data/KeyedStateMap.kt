package ai.pebble.android.data

import androidx.compose.runtime.MutableState
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import java.util.concurrent.ConcurrentHashMap

class KeyedStateMap<V : Any> : MutableMap<String, V> {
    private val slots = ConcurrentHashMap<String, MutableState<V?>>()
    private val structureVersion = mutableIntStateOf(0)

    private fun slot(key: String): MutableState<V?> =
        slots.computeIfAbsent(key) { mutableStateOf(null) }

    override operator fun get(key: String): V? = slot(key).value

    override fun containsKey(key: String): Boolean = slot(key).value != null

    override fun put(key: String, value: V): V? {
        val s = slot(key)
        val prev = s.value
        if (prev == value) return prev
        s.value = value
        if (prev == null) {
            structureVersion.intValue += 1
        }
        return prev
    }

    override fun putAll(from: Map<out String, V>) {
        var added = false
        for ((k, v) in from) {
            val s = slot(k)
            val prev = s.value
            if (prev != v) {
                s.value = v
                if (prev == null) added = true
            }
        }
        if (added) {
            structureVersion.intValue += 1
        }
    }

    override fun remove(key: String): V? {
        val s = slots[key] ?: return null
        val prev = s.value ?: return null
        s.value = null
        structureVersion.intValue += 1
        return prev
    }

    override fun clear() {
        var removed = false
        for (s in slots.values) {
            if (s.value != null) {
                s.value = null
                removed = true
            }
        }
        if (removed) {
            structureVersion.intValue += 1
        }
    }

    override val size: Int
        get() {
            @Suppress("UNUSED_VARIABLE")
            val ver = structureVersion.intValue
            var count = 0
            for (s in slots.values) {
                if (s.value != null) count += 1
            }
            return count
        }

    override fun isEmpty(): Boolean {
        @Suppress("UNUSED_VARIABLE")
        val ver = structureVersion.intValue
        for (s in slots.values) {
            if (s.value != null) return false
        }
        return true
    }

    override fun containsValue(value: V): Boolean {
        @Suppress("UNUSED_VARIABLE")
        val ver = structureVersion.intValue
        for (s in slots.values) {
            if (s.value == value) return true
        }
        return false
    }

    override val keys: MutableSet<String>
        get() {
            @Suppress("UNUSED_VARIABLE")
            val ver = structureVersion.intValue
            val out = LinkedHashSet<String>()
            for ((k, s) in slots) {
                if (s.value != null) out.add(k)
            }
            return out
        }

    override val values: MutableCollection<V>
        get() {
            @Suppress("UNUSED_VARIABLE")
            val ver = structureVersion.intValue
            val out = ArrayList<V>()
            for (s in slots.values) {
                val v = s.value
                if (v != null) out.add(v)
            }
            return out
        }

    override val entries: MutableSet<MutableMap.MutableEntry<String, V>>
        get() {
            @Suppress("UNUSED_VARIABLE")
            val ver = structureVersion.intValue
            val out = LinkedHashSet<MutableMap.MutableEntry<String, V>>()
            for ((k, s) in slots) {
                val v = s.value
                if (v != null) {
                    out.add(KeyedEntry(k, v, this))
                }
            }
            return out
        }

    private class KeyedEntry<V : Any>(
        override val key: String,
        private var currentValue: V,
        private val parent: KeyedStateMap<V>,
    ) : MutableMap.MutableEntry<String, V> {
        override val value: V get() = currentValue

        override fun setValue(newValue: V): V {
            val prev = currentValue
            currentValue = newValue
            parent[key] = newValue
            return prev
        }
    }
}
