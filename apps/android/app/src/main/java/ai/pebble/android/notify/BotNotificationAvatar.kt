package ai.pebble.android.notify

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.util.LruCache
import ai.pebble.android.ui.theme.botColorHex
import ai.pebble.android.ui.theme.drawStaticPebble
import ai.pebble.android.ui.theme.mixHex
import ai.pebble.android.ui.theme.resolvePebbleSeed

internal object BotNotificationAvatar {
    private val bitmapCache = LruCache<String, Bitmap>(32)

    fun render(
        botId: String,
        avatar: String? = null,
        color: String? = null,
        index: Int = -1,
        sizePx: Int = 192,
    ): Bitmap? {
        val cleanId = botId.trim()
        if (cleanId.isEmpty()) return null
        val dim = sizePx.coerceIn(64, 512)
        val hex = botColorHex(cleanId, index, color)
        val seed = resolvePebbleSeed(cleanId, avatar)
        val cacheKey = "$seed|$hex|$dim"
        bitmapCache.get(cacheKey)?.let { if (!it.isRecycled) return it }

        return runCatching {
            val bmp = Bitmap.createBitmap(dim, dim, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bmp)
            val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
            paint.color = Color.parseColor(mixHex(hex, "#ffffff", 0.16))
            val half = dim / 2f
            canvas.drawCircle(half, half, half, paint)

            val innerScale = 0.78f
            val inset = dim * (1f - innerScale) / 2f
            canvas.save()
            canvas.translate(inset, inset)
            drawStaticPebble(
                canvas = canvas,
                dim = dim * innerScale,
                seed = seed,
                bodyColor = Color.parseColor(hex),
                eyeColor = Color.parseColor("#1c1917"),
            )
            canvas.restore()

            bitmapCache.put(cacheKey, bmp)
            bmp
        }.getOrNull()
    }
}
