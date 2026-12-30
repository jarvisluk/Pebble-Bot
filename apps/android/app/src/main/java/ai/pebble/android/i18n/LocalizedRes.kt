package ai.pebble.android.i18n

import android.content.Context
import android.content.res.Configuration
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import ai.pebble.android.data.PebbleStore
import java.util.Locale

internal fun localeForAppLang(langTag: String): Locale = when (langTag) {
    "zh-CN" -> Locale.SIMPLIFIED_CHINESE
    "zh-TW" -> Locale.TRADITIONAL_CHINESE
    else -> Locale.forLanguageTag(langTag)
}

internal fun Context.localizedString(langTag: String, @StringRes resId: Int): String {
    val locale = localeForAppLang(langTag)
    val config = Configuration(resources.configuration).apply { setLocale(locale) }
    return runCatching { createConfigurationContext(config).getString(resId) }
        .getOrElse { getString(resId) }
}

@Composable
internal fun localizedResString(store: PebbleStore, @StringRes resId: Int): String {
    val context = LocalContext.current
    val lang = store.resolvedLang
    val rev = store.langRevision
    return remember(context, lang, rev, resId) {
        context.localizedString(lang, resId)
    }
}
