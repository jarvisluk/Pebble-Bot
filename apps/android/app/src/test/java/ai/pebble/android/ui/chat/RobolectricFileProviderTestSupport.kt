package ai.pebble.android.ui.chat

import androidx.core.content.FileProvider

/**
 * Robolectric assigns a fresh temporary cacheDir per test within the same JVM,
 * while AndroidX FileProvider caches its parsed PathStrategy in a static map
 * (`FileProvider.sCache`) keyed only by authority. Clearing the cache prevents
 * earlier tests from poisoning FileProvider.getUriForFile in later tests.
 */
internal fun resetRobolectricFileProviderCache() {
    runCatching {
        val field = FileProvider::class.java.getDeclaredField("sCache")
        field.isAccessible = true
        (field.get(null) as? MutableMap<*, *>)?.clear()
    }
}
