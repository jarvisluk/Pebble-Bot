package ai.pebble.android
import android.app.Application; import android.content.BroadcastReceiver; import android.content.ComponentCallbacks2; import android.content.Context; import android.content.Intent; import android.content.IntentFilter; import android.graphics.Color; import android.os.Bundle; import android.os.Debug; import android.view.KeyEvent; import androidx.activity.ComponentActivity; import androidx.activity.SystemBarStyle; import androidx.activity.compose.setContent; import androidx.activity.enableEdgeToEdge; import androidx.compose.foundation.isSystemInDarkTheme; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.key; import androidx.core.content.ContextCompat; import androidx.core.view.WindowCompat; import ai.pebble.android.data.ClientDiagnosticsLogger; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.SharedHttp; import ai.pebble.android.data.VaultBiometricSessionCache; import ai.pebble.android.data.openExternalHttpUrl; import ai.pebble.android.i18n.L; import ai.pebble.android.ui.nav.DeepLinkAppearance; import ai.pebble.android.ui.nav.DeepLinkRoute; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.nav.RootScaffold; import ai.pebble.android.ui.nav.applyDeepLinkAppearance; import ai.pebble.android.ui.nav.dispatchConnectedDeepLink; import ai.pebble.android.ui.nav.isCompactViewport; import ai.pebble.android.ui.nav.routeIncomingDeepLink; import ai.pebble.android.ui.nav.shouldPersistDeepLinkAppearance; import ai.pebble.android.ui.theme.PebbleTheme; import coil3.ImageLoader; import coil3.PlatformContext; import coil3.SingletonImageLoader; import coil3.network.okhttp.OkHttpNetworkFetcherFactory; import java.lang.ref.WeakReference; import java.util.Locale; import kotlinx.coroutines.launch; import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
class PebbleApplication : Application(), SingletonImageLoader.Factory {
    private val storeLazy = lazy { PebbleStore(this) }
    val store: PebbleStore
        get() = storeLazy.value
    override fun onCreate() {
        super.onCreate()
        // Defer diagnostics logger initialization off Application.onCreate critical path.
        Thread {
            runCatching { ClientDiagnosticsLogger.init(applicationContext) }
        }.apply {
            name = "pebble-diag-init"
            isDaemon = true
            start()
        }
    }
    private fun reportMemoryPressure(reason: String, trimLevel: Int) {
        runCatching {
            val rt = Runtime.getRuntime()
            val jvmUsedBytes = (rt.totalMemory() - rt.freeMemory()).coerceAtLeast(0L)
            val jvmMaxBytes = rt.maxMemory().coerceAtLeast(0L)
            val nativeAllocatedBytes = Debug.getNativeHeapAllocatedSize().coerceAtLeast(0L)
            val jvmUsedMB = String.format(Locale.US, "%.1f", jvmUsedBytes / (1024.0 * 1024.0))
            val jvmMaxMB = String.format(Locale.US, "%.1f", jvmMaxBytes / (1024.0 * 1024.0))
            val nativeMB = String.format(Locale.US, "%.1f", nativeAllocatedBytes / (1024.0 * 1024.0))
            val level = if (trimLevel == ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN) "info" else "warn"
            ClientDiagnosticsLogger.log(
                level = level,
                category = "memory",
                message = "Android memory pressure ($reason, trimLevel=$trimLevel): jvm=${jvmUsedMB}/${jvmMaxMB}MB native=${nativeMB}MB",
                fields = mapOf(
                    "reason" to reason,
                    "trimLevel" to trimLevel.toString(),
                    "jvmUsedBytes" to jvmUsedBytes.toString(),
                    "jvmMaxBytes" to jvmMaxBytes.toString(),
                    "jvmUsedMB" to jvmUsedMB,
                    "jvmMaxMB" to jvmMaxMB,
                    "nativeHeapAllocatedBytes" to nativeAllocatedBytes.toString(),
                    "nativeHeapAllocatedMB" to nativeMB,
                ),
            )
        }
    }
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE) {
            reportMemoryPressure(reason = "onTrimMemory", trimLevel = level)
        }
        if (level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN || level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE) {
            runCatching { SingletonImageLoader.get(this).memoryCache?.clear() }
            if (storeLazy.isInitialized()) {
                store.trimMemory(aggressive = level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN)
            }
        }
    }
    override fun onLowMemory() {
        super.onLowMemory()
        reportMemoryPressure(reason = "onLowMemory", trimLevel = ComponentCallbacks2.TRIM_MEMORY_COMPLETE)
        runCatching { SingletonImageLoader.get(this).memoryCache?.clear() }
        if (storeLazy.isInitialized()) {
            store.trimMemory(aggressive = true)
        }
    }
    override fun newImageLoader(context: PlatformContext): ImageLoader = ImageLoader.Builder(context).components { add(OkHttpNetworkFetcherFactory(callFactory = { SharedHttp.apiClient })) }
            .build()
}
class MainActivity : ComponentActivity() {
    private val appStore: PebbleStore
        get() = (application as PebbleApplication).store
    private val router = PebbleRouter(); private var externalUrlHandler: ((String) -> Unit)? = null
    private var timezoneReceiverRegistered = false
    private val timezoneReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent?.action == Intent.ACTION_TIMEZONE_CHANGED) {
                appStore.refreshDetectedTimezone()
            }
        }
    }
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState); WindowCompat.setDecorFitsSystemWindows(window, false); router.translate = appStore::t; router.isCompact = isCompactViewport(resources.configuration.screenWidthDp.toFloat(), resources.configuration.screenHeightDp.toFloat()); val activityRef = WeakReference(this); val appCtx = applicationContext; val urlHandler: (String) -> Unit = { rawUrl -> val ctx = activityRef.get()?.takeIf { !it.isFinishing && !it.isDestroyed } ?: appCtx; openExternalHttpUrl(ctx, rawUrl) }; externalUrlHandler = urlHandler; appStore.onOpenExternalUrl = urlHandler; if (savedInstanceState == null) { if (!handleStreamLabIntent(intent)) { intent?.dataString?.let { handleDeepLink(it) } } }
        setContent {
            val sysDark = isSystemInDarkTheme()
            val dark = when (appStore.themePref) {
                "dark" -> true
                "light" -> false
                else -> sysDark
            }
            DisposableEffect(dark) { enableEdgeToEdge(statusBarStyle = if (dark) { SystemBarStyle.dark(Color.TRANSPARENT) } else { SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT) }, navigationBarStyle = if (dark) { SystemBarStyle.dark(Color.TRANSPARENT) } else { SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT) }); onDispose {} }
            PebbleTheme(dark = dark) { key(appStore.langRevision) { RootScaffold(store = appStore, router = router) } }
        }
    }
    override fun onStart() {
        super.onStart()
        appStore.onForegroundChanged(true)
        appStore.refreshDetectedTimezone()
        if (!timezoneReceiverRegistered) {
            runCatching {
                ContextCompat.registerReceiver(
                    this,
                    timezoneReceiver,
                    IntentFilter(Intent.ACTION_TIMEZONE_CHANGED),
                    ContextCompat.RECEIVER_NOT_EXPORTED,
                )
                timezoneReceiverRegistered = true
            }
        }
    }
    override fun onResume() { super.onResume(); appStore.onActivityResumed() }
    override fun onPause() { if (!isChangingConfigurations) { appStore.prepareBackgroundServiceForPause() }; super.onPause() }
    override fun onStop() {
        if (timezoneReceiverRegistered) {
            runCatching { unregisterReceiver(timezoneReceiver) }
            timezoneReceiverRegistered = false
        }
        super.onStop()
        VaultBiometricSessionCache.invalidate()
        appStore.onForegroundChanged(false)
    } override fun onDestroy() { if (appStore.onOpenExternalUrl === externalUrlHandler) { appStore.onOpenExternalUrl = null }; externalUrlHandler = null; super.onDestroy() }; override fun onNewIntent(intent: Intent) { super.onNewIntent(intent); setIntent(intent); if (!handleStreamLabIntent(intent)) { intent.dataString?.let { handleDeepLink(it) } } }; override fun onKeyShortcut(keyCode: Int, event: KeyEvent): Boolean { if (keyCode == KeyEvent.KEYCODE_D && (event.isCtrlPressed || event.isMetaPressed) && event.isShiftPressed && !event.isAltPressed && appStore.isConnected && appStore.activeServer != null && router.desktop == null) { router.openQuickDesktop(appStore); return true }; return super.onKeyShortcut(keyCode, event) }
    private fun handleDeepLink(rawUrl: String) { val route = DeepLinkRoute.parse(rawUrl) ?: return; val persistAppearance = shouldPersistDeepLinkAppearance(action = route.action, isEphemeralSession = appStore.isEphemeralSession); routeIncomingDeepLink(route = route, isConnected = appStore.isConnected && appStore.activeServer != null, router = router, applyAppearance = { theme, lang -> applyDeepLinkAppearance(DeepLinkAppearance(theme, lang), appStore, persist = persistAppearance) }, dispatchConnected = { action -> dispatchConnectedDeepLink(action, appStore, router) }) }
    private fun handleStreamLabIntent(intent: Intent?): Boolean {
        if (!BuildConfig.DEBUG || intent == null) return false
        val hubUrl = intent.getStringExtra("streamlab_hub_url")?.trim().orEmpty()
        if (hubUrl.isEmpty() || !isAllowedStreamLabLoopbackUrl(hubUrl)) return false
        val hubToken = intent.getStringExtra("streamlab_hub_token")?.trim().orEmpty()
        val botId = intent.getStringExtra("streamlab_bot_id")?.trim().orEmpty()
        val resetState = intent.getBooleanExtra("streamlab_reset_state", false)
        if (resetState) {
            router.clearPendingDeepLink()
            router.sheet = null
            router.desktop = null
            router.detailOpen = false
            router.inSettings = false
            router.closeBotInfo()
            router.closeBot()
        }
        if (botId.isNotEmpty()) {
            router.queueOpenBot(botId)
        }
        appStore.scope.launch {
            runCatching {
                appStore.connectEphemeralServer(
                    address = hubUrl,
                    token = hubToken,
                    label = "StreamLab",
                )
            }
        }
        return true
    }
    private fun isAllowedStreamLabLoopbackUrl(rawUrl: String): Boolean {
        val parsed = rawUrl.trim().substringBefore('#').toHttpUrlOrNull() ?: return false
        if (parsed.username.isNotEmpty() || parsed.password.isNotEmpty()) return false
        val host = parsed.host.lowercase(Locale.ROOT).removePrefix("[").removeSuffix("]")
        return host == "127.0.0.1" || host == "localhost" || host == "::1"
    }
}
