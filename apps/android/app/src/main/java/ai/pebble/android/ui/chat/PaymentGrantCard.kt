package ai.pebble.android.ui.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatCardAction
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.longOrNull
import java.util.Locale
import kotlin.math.ceil
import kotlin.math.pow

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PaymentGrantCardView(
    store: PebbleStore,
    card: ChatCard,
    action: ChatCardAction,
    dismissAction: ChatCardAction?,
    inSidebar: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val payload = action.payload ?: emptyMap()
    val isGrantEnvelope = action.kind == "approve_payment_grant"

    fun str(key: String): String = (payload[key] as? JsonPrimitive)?.contentOrNull.orEmpty()
    fun num(key: String): Long = (payload[key] as? JsonPrimitive)?.longOrNull ?: 0L

    val brand = str("cardBrand").uppercase(Locale.ROOT)
    val last4 = str("cardLast4")
    val cardDisplay = if (brand.isNotEmpty() || last4.isNotEmpty()) "$brand ••••$last4".trim() else str("cardItemId")
    val baseAmountMinor = num("maxAmountMinor")
    val currency = str("currency").uppercase(Locale.ROOT).ifEmpty { "USD" }
    val allowlist = (payload["merchantAllowlist"] as? JsonArray)
        ?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.trim()?.takeIf { s -> s.isNotEmpty() } }
        .orEmpty()
    val isAnyMerchant = allowlist.isEmpty() || allowlist.contains("*")
    val maxUses = num("maxUses").coerceAtLeast(1L)
    val expiresAt = str("expiresAt")
    val billingLabel = str("billingAddressLabel").ifEmpty { str("billingAddressId") }

    var bufferPct by remember(card.id) { mutableIntStateOf(0) }
    var submitting by remember(card.id) { mutableStateOf(false) }
    var localError by remember(card.id) { mutableStateOf("") }

    val effectiveAmountMinor = if (isGrantEnvelope && baseAmountMinor > 0L) {
        ceil(baseAmountMinor.toDouble() * (100 + bufferPct) / 100.0).toLong()
    } else {
        baseAmountMinor
    }

    Surface(
        color = p.card,
        shape = RoundedCornerShape(16.dp),
        modifier = modifier.then(if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 420.dp).fillMaxWidth()),
    ) {
        Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(text = card.title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)

            GrantMetaRow(store.t("vaultGrantCardLabel"), cardDisplay, mono = true)
            GrantMetaRow(store.t("vaultGrantCapLabel"), formatVaultMinorAmount(effectiveAmountMinor, currency), mono = true)

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text(text = store.t("vaultGrantMerchantsLabel"), color = p.mute, fontSize = PebbleFont.caption)
                if (isAnyMerchant) {
                    Text(
                        text = "⚠ ${store.t("vaultGrantAnyMerchantWarning")}",
                        color = Color(0xFFD97706),
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                    )
                } else {
                    Text(
                        text = allowlist.joinToString(", "),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        textAlign = TextAlign.End,
                    )
                }
            }

            GrantMetaRow(store.t("vaultGrantMaxUsesLabel"), maxUses.toString(), mono = true)
            if (expiresAt.isNotEmpty()) {
                GrantMetaRow(store.t("vaultGrantTtlLabel"), expiresAt, mono = true)
            }
            if (billingLabel.isNotEmpty()) {
                GrantMetaRow(store.t("vaultGrantBillingLabel"), billingLabel, mono = false)
            }

            if (isGrantEnvelope && baseAmountMinor > 0L) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf(0, 10, 20).forEach { pct ->
                        val label = when (pct) {
                            0 -> store.t("vaultGrantBufferExact")
                            10 -> store.t("vaultGrantBuffer10")
                            else -> store.t("vaultGrantBuffer20")
                        }
                        FilterChip(
                            selected = bufferPct == pct,
                            onClick = { bufferPct = pct },
                            enabled = !submitting,
                            label = { Text(label, fontSize = PebbleFont.caption) },
                        )
                    }
                }
            }

            if (localError.isNotEmpty()) {
                Text(text = localError, color = p.pinkInk, fontSize = PebbleFont.caption)
            }

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                TextButton(
                    enabled = !submitting,
                    onClick = {
                        submitting = true
                        localError = ""
                        scope.launch {
                            try {
                                store.respondPaymentRequest(card.id, dismissAction?.id ?: "dismiss", null)
                            } catch (t: Throwable) {
                                localError = errText(t, store.t("cardStatusFailed"))
                            } finally {
                                submitting = false
                            }
                        }
                    },
                ) {
                    Text(store.t("vaultGrantDecline"), color = p.text2)
                }
                Button(
                    enabled = !submitting,
                    onClick = {
                        submitting = true
                        localError = ""
                        val values = if (isGrantEnvelope) mapOf("maxAmountMinor" to effectiveAmountMinor) else null
                        scope.launch {
                            try {
                                store.respondPaymentRequest(card.id, action.id, values)
                            } catch (t: Throwable) {
                                localError = errText(t, store.t("cardStatusFailed"))
                            } finally {
                                submitting = false
                            }
                        }
                    },
                ) {
                    Text(if (submitting) store.t("cardSubmitting") else store.t("vaultGrantApprove"))
                }
            }
        }
    }
}

@Composable
private fun GrantMetaRow(label: String, value: String, mono: Boolean) {
    val p = LocalPalette.current
    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(text = label, color = p.mute, fontSize = PebbleFont.caption)
        Text(
            text = value,
            color = if (mono) p.text else p.text2,
            fontSize = PebbleFont.caption,
            fontFamily = if (mono) MonoFont else null,
            textAlign = TextAlign.End,
            modifier = Modifier.weight(1f),
        )
    }
}

fun formatVaultMinorAmount(amountMinor: Long, currency: String): String {
    val code = currency.uppercase(Locale.ROOT)
    val zeroDec = setOf("BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG", "RWF", "UGX", "UYI", "VND", "VUV", "XAF", "XOF", "XPF")
    val threeDec = setOf("BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND")
    val exp = when {
        zeroDec.contains(code) -> 0
        threeDec.contains(code) -> 3
        else -> 2
    }
    val value = amountMinor.toDouble() / 10.0.pow(exp)
    return String.format(Locale.US, "%s %.${exp}f", code, value)
}
