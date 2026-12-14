package ai.pebble.android.notify

import android.Manifest
import android.app.ForegroundServiceStartNotAllowedException
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.Color as AndroidColor
import android.net.Uri
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.Person
import androidx.core.content.ContextCompat
import androidx.core.graphics.drawable.IconCompat
import ai.pebble.android.PebbleApplication
import ai.pebble.android.R
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.theme.PEBBLE_COLOR_HEX
import ai.pebble.android.ui.theme.botColorHex
import ai.pebble.android.ui.theme.renderBotAvatarBitmap
import ai.pebble.android.ui.theme.renderPebbleBrandBitmap
import kotlinx.coroutines.launch
import kotlin.math.abs

object NotificationHelper {
    const val CHANNEL_ACTIVITY = "pebble_activity"
    const val CHANNEL_ALERTS = "pebble_alerts"
    private const val FOREGROUND_ID = 9001
    private val BRAND_COLOR_INT: Int = AndroidColor.parseColor(PEBBLE_COLOR_HEX)
    private val BUSY_COLOR_INT: Int = AndroidColor.parseColor("#f59e0b")

    private fun botAccentColorInt(botId: String, botIndex: Int, botColor: String?): Int =
        runCatching { AndroidColor.parseColor(botColorHex(botId, botIndex, botColor)) }
            .getOrDefault(BRAND_COLOR_INT)

    fun hasNotificationPermission(context: Context): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                return false
            }
        }
        return NotificationManagerCompat.from(context).areNotificationsEnabled()
    }

    fun ensureChannels(context: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val mgr = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        mgr.createNotificationChannel(
            NotificationChannel(
                CHANNEL_ACTIVITY,
                L.t("notifChannelActivity"),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                setShowBadge(false)
            },
        )
        mgr.createNotificationChannel(
            NotificationChannel(
                CHANNEL_ALERTS,
                L.t("notifChannelAlerts"),
                NotificationManager.IMPORTANCE_HIGH,
            ).apply {
                setShowBadge(true)
            },
        )
    }

    fun buildForegroundNotification(context: Context, botNames: List<String>): Notification {
        ensureChannels(context)
        val openIntent = deepLinkPendingIntent(context, "pebble://", FOREGROUND_ID)
        val title = if (botNames.size == 1) {
            L.t("notifFgSingle", mapOf("name" to botNames.first()))
        } else {
            L.t("notifFgMulti", mapOf("n" to botNames.size))
        }
        val text = if (botNames.isEmpty()) L.t("notifFgIdle") else botNames.joinToString(" · ")
        return NotificationCompat.Builder(context, CHANNEL_ACTIVITY)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(renderPebbleBrandBitmap())
            .setColor(BRAND_COLOR_INT)
            .setContentTitle(title)
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .build()
    }

    private fun formatRecentToolsTrail(recentTools: List<String>, statusText: String): String {
        val cleaned = recentTools.map { it.trim() }.filter { it.isNotEmpty() }.toMutableList()
        if (cleaned.isEmpty()) return ""
        val last = cleaned.last()
        if (statusText.contains(last)) {
            cleaned.removeAt(cleaned.lastIndex)
        }
        if (cleaned.isEmpty()) return ""
        return cleaned.takeLast(4).joinToString(" › ")
    }

    fun updateBotActivity(
        context: Context,
        botId: String,
        botName: String,
        statusText: String,
        stepCount: Int,
        showInterruptAction: Boolean = true,
        botAvatar: String? = null,
        botColor: String? = null,
        botIndex: Int = -1,
        recentTools: List<String> = emptyList(),
    ) {
        if (!hasNotificationPermission(context)) return
        ensureChannels(context)
        val title = botName.ifBlank { botId }
        val openIntent = deepLinkPendingIntent(context, "pebble://bot/${Uri.encode(botId)}", botId.hashCode())
        val recentTrail = formatRecentToolsTrail(recentTools, statusText)
        val avatarBitmap = BotNotificationAvatar.render(botId, avatar = botAvatar, color = botColor, index = botIndex)
            ?: renderBotAvatarBitmap(botId, botIndex, botAvatar, botColor)
        val builder = NotificationCompat.Builder(context, CHANNEL_ACTIVITY)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(avatarBitmap)
            .setColor(botAccentColorInt(botId, botIndex, botColor))
            .setContentTitle(title)
            .setContentText(statusText)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setUsesChronometer(false)
            .setProgress(0, 0, true)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_LOW)
        if (showInterruptAction) {
            val interruptIntent = interruptBotPendingIntent(context, botId, "int:$botId".hashCode())
            builder.addAction(0, L.t("notifInterrupt"), interruptIntent)
        }
        if (recentTrail.isNotEmpty()) {
            val recentLine = L.t("notifRecentTools", mapOf("tools" to recentTrail))
            builder.setStyle(NotificationCompat.BigTextStyle().bigText("$statusText\n$recentLine"))
        }
        NotificationManagerCompat.from(context).notify(botNotificationId(botId), builder.build())
    }

    fun cancelBotActivity(context: Context, botId: String) {
        NotificationManagerCompat.from(context).cancel(botNotificationId(botId))
    }

    fun endBotActivity(
        context: Context,
        botId: String,
        botName: String,
        summary: String,
        notify: Boolean,
        botAvatar: String? = null,
        botColor: String? = null,
        botIndex: Int = -1,
    ) {
        val mgr = NotificationManagerCompat.from(context)
        mgr.cancel(botNotificationId(botId))
        if (!notify || !hasNotificationPermission(context)) return
        ensureChannels(context)
        val title = botName.ifBlank { botId }
        val text = summary.ifBlank { L.t("notifTaskDone") }
        val openIntent = deepLinkPendingIntent(context, "pebble://bot/${Uri.encode(botId)}", "done:$botId".hashCode())
        val avatarBitmap = BotNotificationAvatar.render(botId, avatar = botAvatar, color = botColor, index = botIndex)
            ?: renderBotAvatarBitmap(botId, botIndex, botAvatar, botColor)
        val builder = NotificationCompat.Builder(context, CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(avatarBitmap)
            .setColor(botAccentColorInt(botId, botIndex, botColor))
            .setContentTitle(title)
            .setContentText(text)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setNumber(1)
            .setAutoCancel(true)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_DEFAULT)
            .apply {
                applyBotMessagingStyle(this, botId = botId, senderName = title, body = text, avatarBitmap = avatarBitmap)
            }
        mgr.notify(botDoneNotificationId(botId), builder.build())
    }

    fun showBotMessageAlert(
        context: Context,
        id: String,
        botId: String,
        title: String,
        body: String,
        botName: String? = null,
        botAvatar: String? = null,
        botColor: String? = null,
        botIndex: Int = -1,
        subtitle: String? = null,
    ) {
        if (!hasNotificationPermission(context)) return
        ensureChannels(context)
        val openIntent = deepLinkPendingIntent(
            context,
            "pebble://bot/${Uri.encode(botId)}",
            "msg:$id".hashCode(),
        )
        val senderName = botName?.trim().orEmpty().ifEmpty { title.ifBlank { botId } }
        val messageText = body.ifBlank { L.t("newMessage") }
        val avatarBitmap = BotNotificationAvatar.render(botId, avatar = botAvatar, color = botColor, index = botIndex)
            ?: renderBotAvatarBitmap(botId, botIndex, botAvatar, botColor)
        val builder = NotificationCompat.Builder(context, CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(avatarBitmap)
            .setColor(botAccentColorInt(botId, botIndex, botColor))
            .setContentTitle(title.ifBlank { senderName })
            .setContentText(messageText)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
            .setNumber(1)
            .setAutoCancel(true)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .apply {
                applyBotMessagingStyle(
                    builder = this,
                    botId = botId,
                    senderName = senderName,
                    body = messageText,
                    avatarBitmap = avatarBitmap,
                    conversationTitle = subtitle?.trim().takeIf { !it.isNullOrEmpty() },
                )
            }
        NotificationManagerCompat.from(context).notify(botMessageNotificationId(id), builder.build())
    }

    fun showTakeoverAlert(
        context: Context,
        id: String,
        reason: String,
        target: String,
        botId: String? = null,
        botAvatar: String? = null,
        botColor: String? = null,
        botIndex: Int = -1,
    ) {
        if (!hasNotificationPermission(context)) return
        ensureChannels(context)
        val resolvedTarget = target.ifBlank { "local" }
        val deepLink = ai.pebble.android.ui.nav.buildTakeoverDeepLink(resolvedTarget, botId)
        val openIntent = deepLinkPendingIntent(
            context,
            deepLink,
            "tk:$id".hashCode(),
        )
        val avatarBitmap = botId?.takeIf { it.isNotBlank() }?.let {
            BotNotificationAvatar.render(it, avatar = botAvatar, color = botColor, index = botIndex)
        }
        val builder = NotificationCompat.Builder(context, CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(renderPebbleBrandBitmap())
            .setColor(BUSY_COLOR_INT)
            .setContentTitle(L.t("notifTakeoverTitle", mapOf("target" to resolvedTarget)))
            .setContentText(reason.ifBlank { L.t("notifTakeoverBody") })
            .setNumber(1)
            .setAutoCancel(true)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .apply { if (avatarBitmap != null) setLargeIcon(avatarBitmap) }
        NotificationManagerCompat.from(context).notify(takeoverNotificationId(id), builder.build())
    }

    fun cancelTakeoverAlert(context: Context, id: String) {
        NotificationManagerCompat.from(context).cancel(takeoverNotificationId(id))
    }

    fun showApprovalAlert(
        context: Context,
        id: String,
        botId: String,
        botName: String,
        summary: String,
        botAvatar: String? = null,
        botColor: String? = null,
        botIndex: Int = -1,
    ) {
        if (!hasNotificationPermission(context)) return
        ensureChannels(context)
        val name = botName.ifBlank { botId }.ifBlank { "Bot" }
        val openIntent = deepLinkPendingIntent(
            context,
            "pebble://bot/${Uri.encode(botId)}",
            "apr:$id".hashCode(),
        )
        val avatarBitmap = BotNotificationAvatar.render(botId, avatar = botAvatar, color = botColor, index = botIndex)
            ?: if (botId.isNotBlank()) renderBotAvatarBitmap(botId, botIndex, botAvatar, botColor) else renderPebbleBrandBitmap()
        val builder = NotificationCompat.Builder(context, CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_stat_pebble)
            .setLargeIcon(avatarBitmap)
            .setColor(BUSY_COLOR_INT)
            .setContentTitle(L.t("notifApprovalTitle", mapOf("name" to name)))
            .setContentText(summary.ifBlank { L.t("notifApprovalBody") })
            .setNumber(1)
            .setAutoCancel(true)
            .setContentIntent(openIntent)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
        NotificationManagerCompat.from(context).notify(approvalNotificationId(id), builder.build())
    }

    private fun applyBotMessagingStyle(
        builder: NotificationCompat.Builder,
        botId: String,
        senderName: String,
        body: String,
        avatarBitmap: android.graphics.Bitmap?,
        conversationTitle: String? = null,
    ) {
        val mePerson = Person.Builder()
            .setKey("user:self")
            .setName(L.t("rippleAuthorUser"))
            .build()
        val botPersonBuilder = Person.Builder()
            .setKey("bot:$botId")
            .setName(senderName)
            .setBot(true)
        if (avatarBitmap != null) {
            botPersonBuilder.setIcon(IconCompat.createWithBitmap(avatarBitmap))
        }
        val style = NotificationCompat.MessagingStyle(mePerson)
            .addMessage(body, System.currentTimeMillis(), botPersonBuilder.build())
        if (!conversationTitle.isNullOrBlank()) {
            style.setConversationTitle("$senderName · $conversationTitle")
            style.setGroupConversation(true)
        }
        builder.setStyle(style)
    }

    fun cancelApprovalAlert(context: Context, id: String) {
        NotificationManagerCompat.from(context).cancel(approvalNotificationId(id))
    }

    fun cancelAllActiveNotifications(
        context: Context,
        botIds: Collection<String>,
        takeoverIds: Collection<String>,
        approvalIds: Collection<String>,
    ) {
        val mgr = NotificationManagerCompat.from(context)
        for (botId in botIds) {
            runCatching { mgr.cancel(botNotificationId(botId)) }
        }
        for (id in takeoverIds) {
            runCatching { mgr.cancel(takeoverNotificationId(id)) }
        }
        for (id in approvalIds) {
            runCatching { mgr.cancel(approvalNotificationId(id)) }
        }
    }

    private fun interruptBotPendingIntent(context: Context, botId: String, reqCode: Int): PendingIntent {
        val intent = Intent(context, BotNotificationActionReceiver::class.java).apply {
            action = BotNotificationActionReceiver.ACTION_INTERRUPT_BOT
            putExtra(BotNotificationActionReceiver.EXTRA_BOT_ID, botId)
        }
        return PendingIntent.getBroadcast(
            context,
            reqCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun deepLinkPendingIntent(context: Context, uriStr: String, reqCode: Int): PendingIntent {
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(uriStr)).apply {
            setPackage(context.packageName)
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP
        }
        return PendingIntent.getActivity(
            context,
            reqCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun botNotificationId(botId: String): Int = 10000 + abs(botId.hashCode() % 10000)
    private fun botDoneNotificationId(botId: String): Int = 20000 + abs(botId.hashCode() % 10000)
    private fun takeoverNotificationId(id: String): Int = 30000 + abs(id.hashCode() % 10000)
    private fun approvalNotificationId(id: String): Int = 40000 + abs(id.hashCode() % 10000)
    private fun botMessageNotificationId(id: String): Int = 50000 + abs(id.hashCode() % 10000)
}

class BotNotificationActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action != ACTION_INTERRUPT_BOT) return
        val botId = intent.getStringExtra(EXTRA_BOT_ID)?.trim().orEmpty()
        if (botId.isEmpty()) return
        val app = context.applicationContext as? PebbleApplication ?: return
        val pendingResult = goAsync()
        app.store.scope.launch {
            try {
                app.store.interruptBotWhenReady(botId, timeoutMs = 8_000L)
            } finally {
                pendingResult.finish()
            }
        }
    }

    companion object {
        const val ACTION_INTERRUPT_BOT = "ai.pebble.android.action.INTERRUPT_BOT"
        const val EXTRA_BOT_ID = "bot_id"
    }
}

class BotActivityService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val names = intent?.getStringArrayListExtra(EXTRA_NAMES).orEmpty()
        val notification = NotificationHelper.buildForegroundNotification(this, names)
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                startForeground(9001, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
            } else {
                startForeground(9001, notification)
            }
        } catch (e: Throwable) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S && e is ForegroundServiceStartNotAllowedException) {
                runCatching { Log.w(TAG, "Foreground service start not allowed in background", e) }
            } else {
                runCatching { Log.w(TAG, "Failed to enter foreground state", e) }
            }
            stopSelf(startId)
            return START_NOT_STICKY
        }
        return START_NOT_STICKY
    }

    override fun onTimeout(startId: Int) {
        stopForegroundCompat()
        stopSelf(startId)
    }

    override fun onTimeout(startId: Int, fgsType: Int) {
        stopForegroundCompat()
        stopSelf(startId)
    }

    private fun stopForegroundCompat() {
        runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                stopForeground(STOP_FOREGROUND_REMOVE)
            } else {
                @Suppress("DEPRECATION")
                stopForeground(true)
            }
        }
    }

    companion object {
        private const val TAG = "BotActivityService"
        private const val EXTRA_NAMES = "bot_names"

        fun start(context: Context, botNames: List<String>) {
            val intent = Intent(context, BotActivityService::class.java).apply {
                putStringArrayListExtra(EXTRA_NAMES, ArrayList(botNames))
            }
            try {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    context.startForegroundService(intent)
                } else {
                    context.startService(intent)
                }
            } catch (e: Throwable) {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S && e is ForegroundServiceStartNotAllowedException) {
                    runCatching { Log.w(TAG, "Foreground service start blocked from background", e) }
                } else {
                    runCatching { Log.w(TAG, "Failed to start BotActivityService", e) }
                }
            }
        }

        fun stop(context: Context) {
            runCatching {
                context.stopService(Intent(context, BotActivityService::class.java))
            }
        }
    }
}
