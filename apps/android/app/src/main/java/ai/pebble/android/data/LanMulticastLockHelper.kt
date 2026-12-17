// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/net/LanMulticastLockHelper.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-net.sh to update.

package ai.pebble.android.data

import android.content.Context
import android.net.wifi.WifiManager

/**
 * Shared WifiManager.MulticastLock helper so Android devices do not drop
 * mDNS / Bonjour discovery packets while scanning for Pebble peers on LAN.
 */
class LanMulticastLockHelper(
    context: Context,
    private val tag: String = "pebble-lan-discovery",
) {
    private val appContext = context.applicationContext
    private var lock: WifiManager.MulticastLock? = null

    @Synchronized
    fun acquire() {
        if (lock?.isHeld == true) return
        val wifi = appContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager ?: return
        runCatching {
            val l = wifi.createMulticastLock(tag)
            l.setReferenceCounted(false)
            l.acquire()
            lock = l
        }
    }

    @Synchronized
    fun release() {
        runCatching {
            if (lock?.isHeld == true) {
                lock?.release()
            }
        }
        lock = null
    }
}
