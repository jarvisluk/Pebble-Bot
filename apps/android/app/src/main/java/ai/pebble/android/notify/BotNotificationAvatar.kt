package ai.pebble.android.notify
import android.graphics.Bitmap; import android.graphics.Canvas; import android.graphics.Color; import android.graphics.Paint; import android.util.LruCache; import ai.pebble.android.ui.theme.BotColors; import ai.pebble.android.ui.theme.botColorHex; import ai.pebble.android.ui.theme.drawStaticPebble; import ai.pebble.android.ui.theme.mixHex; import ai.pebble.android.ui.theme.normalizeBotHex; import ai.pebble.android.ui.theme.pebbleHash; import ai.pebble.android.ui.theme.resolvePebbleSeed
internal object BotNotificationAvatar {
    private val bitmapCache = LruCache<String, Bitmap>(32)
    fun clearCache() { bitmapCache.evictAll() }
    fun subBotColorHex(seed: String, parentColor: String?): String {
        val cleanSeed = seed.trim().ifEmpty { "?" }
        var idx = (pebbleHash(cleanSeed) % BotColors.size.toUInt()).toInt()
        val cleanParent = normalizeBotHex(parentColor)
        if (cleanParent != null && BotColors[idx] == cleanParent) {
            idx = (idx + 1) % BotColors.size
        }
        return BotColors[idx]
    }
    fun render(botId: String, avatar: String? = null, color: String? = null, index: Int = -1, sizePx: Int = 192, subBotSeed: String? = null, subBotColor: String? = null): Bitmap? {
        val cleanId = botId.trim(); if (cleanId.isEmpty()) return null; val dim = sizePx.coerceIn(64, 512); val hex = botColorHex(cleanId, index, color); val seed = resolvePebbleSeed(cleanId, avatar); val cleanSubSeed = subBotSeed?.trim().orEmpty(); val resolvedSubHex = if (cleanSubSeed.isNotEmpty()) (normalizeBotHex(subBotColor) ?: subBotColorHex(cleanSubSeed, hex)) else ""; val cacheKey = "$seed|$hex|$dim|$cleanSubSeed|$resolvedSubHex"
        bitmapCache.get(cacheKey)?.let { if (!it.isRecycled) return it }
        return runCatching {
            val bmp = Bitmap.createBitmap(dim, dim, Bitmap.Config.ARGB_8888); val canvas = Canvas(bmp); val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }; paint.color = Color.parseColor(mixHex(hex, "#ffffff", 0.16)); val half = dim / 2f; canvas.drawCircle(half, half, half, paint); val innerScale = if (cleanSubSeed.isNotEmpty()) 0.72f else 0.78f; val inset = dim * (1f - innerScale) / 2f; val shift = if (cleanSubSeed.isNotEmpty()) -dim * 0.04f else 0f; canvas.save(); canvas.translate(inset + shift, inset + shift); drawStaticPebble(canvas = canvas, dim = dim * innerScale, seed = seed, bodyColor = Color.parseColor(hex), eyeColor = Color.parseColor("#1c1917")); canvas.restore()
            if (cleanSubSeed.isNotEmpty()) {
                val badgeDiam = dim * 0.42f; val badgeRadius = badgeDiam / 2f; val cx = dim - badgeRadius - dim * 0.03f; val cy = dim - badgeRadius - dim * 0.03f
                val ringPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL; this.color = Color.WHITE }; canvas.drawCircle(cx, cy, badgeRadius, ringPaint)
                val fillPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL; this.color = Color.parseColor(mixHex(resolvedSubHex, "#ffffff", 0.22)) }; canvas.drawCircle(cx, cy, badgeRadius * 0.88f, fillPaint)
                val subDim = badgeDiam * 0.74f; canvas.save(); canvas.translate(cx - subDim / 2f, cy - subDim / 2f); drawStaticPebble(canvas = canvas, dim = subDim, seed = resolvePebbleSeed(cleanSubSeed, null), bodyColor = Color.parseColor(resolvedSubHex), eyeColor = Color.parseColor("#1c1917")); canvas.restore()
            }
            bitmapCache.put(cacheKey, bmp); bmp
        }.getOrNull()
    }
}
