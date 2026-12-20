package ai.pebble.android.ui.settings

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.view.WindowManager
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PaymentGrant
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.VaultItemSummary
import ai.pebble.android.ui.chat.formatVaultMinorAmount
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import kotlinx.coroutines.launch
import java.util.Locale

fun vaultPaymentMaskedSubtitle(item: VaultItemSummary): String = when (item.kind) {
    "payment_card" -> {
        val brand = (item.cardBrand ?: "CARD").uppercase(Locale.ROOT)
        val last4 = item.cardLast4 ?: "----"
        if (item.cardExpMonth != null && item.cardExpYear != null && item.cardExpMonth > 0 && item.cardExpYear > 0) {
            String.format(Locale.US, "%s ••••%s %02d/%02d", brand, last4, item.cardExpMonth, item.cardExpYear % 100)
        } else {
            "$brand ••••$last4"
        }
    }
    "bank_account" -> "${item.bankName ?: "Bank"} ••••${item.accountLast4 ?: "----"}"
    "billing_address" -> item.addrCitySummary ?: item.addrLabel ?: item.title
    else -> item.subtitle.orEmpty()
}

@Composable
fun SecureFlagEffect(enabled: Boolean) {
    val context = LocalContext.current
    DisposableEffect(context, enabled) {
        val window = (context as? Activity)?.window
        if (enabled && window != null) {
            window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        }
        onDispose {
            if (enabled && window != null) {
                window.clearFlags(WindowManager.LayoutParams.FLAG_SECURE)
            }
        }
    }
}

fun copyVaultSecretWithAutoClear(context: Context, value: String, clearAfterSeconds: Int = 30) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText("pebble-vault", value))
    Handler(Looper.getMainLooper()).postDelayed({
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            cm.clearPrimaryClip()
        } else {
            cm.setPrimaryClip(ClipData.newPlainText("", ""))
        }
    }, clearAfterSeconds * 1000L)
}

@Composable
fun VaultPaymentGrantsList(store: PebbleStore) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var grants by remember { mutableStateOf<List<PaymentGrant>>(emptyList()) }
    var revokingId by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(Unit) {
        runCatching { store.listPaymentGrants(includeInactive = true) }.onSuccess { grants = it }
    }

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(store.t("vaultSubGrants"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
        if (grants.isEmpty()) {
            Text(store.t("vaultGrantsEmpty"), color = p.mute, fontSize = PebbleFont.caption)
        } else {
            grants.forEach { g ->
                val anyMerchant = g.merchantAllowlist.isEmpty() || g.merchantAllowlist.contains("*")
                Surface(color = p.card, shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                            Text(formatVaultMinorAmount(g.maxAmountMinor, g.currency), fontFamily = MonoFont, fontWeight = FontWeight.SemiBold, color = p.text)
                            Text("${g.usedCount}/${g.maxUses} · ${g.status}", fontSize = PebbleFont.caption, color = p.mute)
                        }
                        if (anyMerchant) {
                            Text("⚠ ${store.t("vaultGrantAnyMerchantWarning")}", color = Color(0xFFD97706), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                        } else {
                            Text(g.merchantAllowlist.joinToString(", "), color = p.text2, fontSize = PebbleFont.caption)
                        }
                        if (g.status == "active") {
                            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                                Text(g.expiresAt, fontFamily = MonoFont, fontSize = PebbleFont.caption, color = p.mute)
                                TextButton(
                                    enabled = revokingId != g.id,
                                    onClick = {
                                        revokingId = g.id
                                        scope.launch {
                                            try {
                                                val updated = store.revokePaymentGrant(g.id)
                                                grants = grants.map { if (it.id == updated.id) updated else it }
                                            } finally {
                                                revokingId = null
                                            }
                                        }
                                    },
                                ) {
                                    Text(store.t("vaultGrantRevoke"), color = p.danger)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
