package ai.pebble.android
import android.app.Application; import android.content.ComponentCallbacks2; import android.content.Intent; import android.graphics.Color; import android.os.Bundle; import android.view.KeyEvent; import androidx.activity.ComponentActivity; import androidx.activity.SystemBarStyle; import androidx.activity.compose.setContent; import androidx.activity.enableEdgeToEdge; import androidx.compose.foundation.isSystemInDarkTheme; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.key; import androidx.core.view.WindowCompat; import ai.pebble.android.data.ClientDiagnosticsLogger; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.SharedHttp; import ai.pebble.android.data.VaultBiometricSessionCache; import ai.pebble.android.data.openExternalHttpUrl; import ai.pebble.android.i18n.L; import ai.pebble.android.ui.nav.DeepLinkAppearance; import ai.pebble.android.ui.nav.DeepLinkRoute; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.nav.RootScaffold; import ai.pebble.android.ui.nav.applyDeepLinkAppearance; import ai.pebble.android.ui.nav.dispatchConnectedDeepLink; import ai.pebble.android.ui.nav.isCompactViewport; import ai.pebble.android.ui.nav.routeIncomingDeepLink; import ai.pebble.android.ui.nav.shouldPersistDeepLinkAppearance; import ai.pebble.android.ui.theme.PebbleTheme; import coil3.ImageLoader; import coil3.PlatformContext; import coil3.SingletonImageLoader; import coil3.network.okhttp.OkHttpNetworkFetcherFactory; import java.lang.ref.WeakReference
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
    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN || level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_MODERATE) {
            runCatching { SingletonImageLoader.get(this).memoryCache?.clear() }
            if (storeLazy.isInitialized()) {
                store.trimMemory(aggressive = level >= ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN)
            }
        }
    }
    override fun onLowMemory() {
        super.onLowMemory()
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
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState); WindowCompat.setDecorFitsSystemWindows(window, false); router.translate = appStore::t; router.isCompact = isCompactViewport(resources.configuration.screenWidthDp.toFloat(), resources.configuration.screenHeightDp.toFloat()); val activityRef = WeakReference(this); val appCtx = applicationContext; val urlHandler: (String) -> Unit = { rawUrl -> val ctx = activityRef.get()?.takeIf { !it.isFinishing && !it.isDestroyed } ?: appCtx; openExternalHttpUrl(ctx, rawUrl) }; externalUrlHandler = urlHandler; appStore.onOpenExternalUrl = urlHandler; if (savedInstanceState == null) { intent?.dataString?.let { handleDeepLink(it) } }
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
    override fun onStart() { super.onStart(); appStore.onForegroundChanged(true) }; override fun onResume() { super.onResume(); appStore.onActivityResumed() }; override fun onPause() { if (!isChangingConfigurations) { appStore.prepareBackgroundServiceForPause() }; super.onPause() }; override fun onStop() { super.onStop(); VaultBiometricSessionCache.invalidate(); appStore.onForegroundChanged(false) }; override fun onDestroy() { if (appStore.onOpenExternalUrl === externalUrlHandler) { appStore.onOpenExternalUrl = null }; externalUrlHandler = null; super.onDestroy() }; override fun onNewIntent(intent: Intent) { super.onNewIntent(intent); setIntent(intent); intent.dataString?.let { handleDeepLink(it) } }; override fun onKeyShortcut(keyCode: Int, event: KeyEvent): Boolean { if (keyCode == KeyEvent.KEYCODE_D && (event.isCtrlPressed || event.isMetaPressed) && event.isShiftPressed && !event.isAltPressed && appStore.isConnected && appStore.activeServer != null && router.desktop == null) { router.openQuickDesktop(appStore); return true }; return super.onKeyShortcut(keyCode, event) }
    private fun handleDeepLink(rawUrl: String) { val route = DeepLinkRoute.parse(rawUrl) ?: return; val persistAppearance = shouldPersistDeepLinkAppearance(action = route.action, isEphemeralSession = appStore.isEphemeralSession); routeIncomingDeepLink(route = route, isConnected = appStore.isConnected && appStore.activeServer != null, router = router, applyAppearance = { theme, lang -> applyDeepLinkAppearance(DeepLinkAppearance(theme, lang), appStore, persist = persistAppearance) }, dispatchConnected = { action -> dispatchConnectedDeepLink(action, appStore, router) }) }
}
