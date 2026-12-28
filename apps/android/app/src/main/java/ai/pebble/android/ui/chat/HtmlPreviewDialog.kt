package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.errText
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.ui.desktop.SandboxedWebView
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import android.content.Intent
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HtmlPreviewDialog(
    store: PebbleStore,
    title: String,
    mediaUrl: String,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val cleanUrl = mediaUrl.trim()
    val displayTitle = title.trim().ifEmpty { "preview.html" }

    var html by remember(cleanUrl) { mutableStateOf("") }
    var loading by remember(cleanUrl) { mutableStateOf(true) }
    var error by remember(cleanUrl) { mutableStateOf("") }
    var reloadSeq by remember(cleanUrl) { mutableIntStateOf(0) }
    var openingExternal by remember(cleanUrl) { mutableStateOf(false) }
    var toastMsg by remember(cleanUrl) { mutableStateOf("") }

    LaunchedEffect(cleanUrl, reloadSeq) {
        if (cleanUrl.isEmpty()) {
            loading = false
            error = store.t("downloadFailed")
            return@LaunchedEffect
        }
        loading = true
        error = ""
        toastMsg = ""
        try {
            val bytes = store.fetchMediaBytes(cleanUrl)
            html = bytes.toString(Charsets.UTF_8)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            html = ""
            error = errText(e, store.t("downloadFailed"))
        } finally {
            loading = false
        }
    }

    fun openExternallyOrShare() {
        if (openingExternal || cleanUrl.isEmpty()) return
        openingExternal = true
        toastMsg = ""
        scope.launch {
            try {
                val bytes = if (html.isNotEmpty()) html.toByteArray(Charsets.UTF_8) else store.fetchMediaBytes(cleanUrl)
                val uri = withContext(Dispatchers.IO) {
                    val rootDir = File(context.cacheDir, "pebble-files")
                    val rawId = cleanUrl.substringBefore('?').substringAfterLast('/')
                    val dir = File(rootDir, sanitizeTempFileName(rawId, "media")).apply { mkdirs() }
                    val safeName = sanitizeTempFileName(displayTitle, "preview.html")
                    val dst = File(dir, safeName)
                    dst.writeBytes(bytes)
                    FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst)
                }
                val viewIntent = Intent(Intent.ACTION_VIEW).apply {
                    setDataAndType(uri, "text/html")
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                val opened = runCatching {
                    context.startActivity(Intent.createChooser(viewIntent, displayTitle))
                }.isSuccess
                if (!opened) {
                    val shareIntent = Intent(Intent.ACTION_SEND).apply {
                        type = "text/html"
                        putExtra(Intent.EXTRA_STREAM, uri)
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    }
                    runCatching {
                        context.startActivity(Intent.createChooser(shareIntent, displayTitle))
                    }.onFailure {
                        toastMsg = store.t("downloadFailed")
                    }
                }
            } catch (e: Throwable) {
                toastMsg = errText(e, store.t("downloadFailed"))
            } finally {
                openingExternal = false
            }
        }
    }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(
            usePlatformDefaultWidth = false,
            decorFitsSystemWindows = false,
        ),
    ) {
        Scaffold(
            modifier = Modifier
                .fillMaxSize()
                .testTag("htmlPreview.dialog"),
            containerColor = p.page,
            topBar = {
                Column {
                    TopAppBar(
                        colors = TopAppBarDefaults.topAppBarColors(
                            containerColor = p.card,
                            titleContentColor = p.text,
                            navigationIconContentColor = p.text,
                            actionIconContentColor = p.text2,
                        ),
                        navigationIcon = {
                            IconButton(
                                onClick = onDismiss,
                                modifier = Modifier.testTag("htmlPreview.close"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("close"),
                                )
                            }
                        },
                        title = {
                            Text(
                                text = displayTitle,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                        actions = {
                            IconButton(
                                onClick = { reloadSeq += 1 },
                                enabled = !loading,
                                modifier = Modifier.testTag("htmlPreview.refresh"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Refresh),
                                    contentDescription = store.t("refresh"),
                                )
                            }
                            IconButton(
                                onClick = { openExternallyOrShare() },
                                enabled = !openingExternal,
                                modifier = Modifier.testTag("htmlPreview.share"),
                            ) {
                                if (openingExternal) {
                                    CircularProgressIndicator(
                                        modifier = Modifier.size(18.dp),
                                        strokeWidth = 2.dp,
                                        color = p.text2,
                                    )
                                } else {
                                    Icon(
                                        painter = painterResource(PebbleIcons.IosShare),
                                        contentDescription = store.t("stageBrowserOpenExternal"),
                                    )
                                }
                            }
                        },
                    )
                    HorizontalDivider(color = p.s2, thickness = 0.5.dp)
                }
            },
        ) { inner ->
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(inner)
                    .consumeWindowInsets(inner)
                    .background(p.page),
            ) {
                if (toastMsg.isNotEmpty()) {
                    Text(
                        text = toastMsg,
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                    )
                }
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth(),
                    contentAlignment = Alignment.Center,
                ) {
                    when {
                        loading -> CircularProgressIndicator(color = p.accent)
                        error.isNotEmpty() -> Column(
                            modifier = Modifier.padding(24.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Text(
                                text = error,
                                color = p.text2,
                                fontSize = PebbleFont.body,
                                textAlign = TextAlign.Center,
                            )
                            Button(
                                onClick = { reloadSeq += 1 },
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = p.accent,
                                    contentColor = p.onAccent,
                                ),
                            ) {
                                Text(store.t("retry"))
                            }
                        }
                        else -> SandboxedWebView(
                            html = html,
                            isSvg = false,
                            dark = p.dark,
                            reloadToken = reloadSeq,
                        )
                    }
                }
            }
        }
    }
}
