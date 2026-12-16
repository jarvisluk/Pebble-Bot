package ai.pebble.android.ui.desktop

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.R
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.MultipartBody
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.File
import java.io.FileOutputStream
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.Locale

data class RemoteDesktopFile(
    val name: String,
    val size: Long = 0L,
    val modifiedAt: String = "",
)

internal fun parseRemoteDesktopFilesJson(rawJson: String): List<RemoteDesktopFile> = runCatching {
    val root = HubJson.parseToJsonElement(rawJson)
    val arr: JsonArray? = when (root) {
        is JsonArray -> root
        is JsonObject -> (root["files"] ?: root["items"]) as? JsonArray
        else -> null
    }
    if (arr == null) return@runCatching emptyList()
    arr.mapNotNull { elem ->
        val obj = elem as? JsonObject ?: return@mapNotNull null
        val name = obj["name"]?.asDisplayString().orEmpty().trim()
        if (name.isEmpty()) return@mapNotNull null
        RemoteDesktopFile(
            name = name,
            size = obj["size"]?.jsonPrimitive?.longOrNull ?: 0L,
            modifiedAt = obj["modifiedAt"]?.asDisplayString()
                ?: obj["modTime"]?.asDisplayString().orEmpty(),
        )
    }
}.getOrDefault(emptyList())

private fun encodeQueryValue(value: String): String =
    URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

internal suspend fun listRemoteDesktopFiles(
    baseURL: String,
    token: String,
    target: String,
): List<RemoteDesktopFile> = withContext(Dispatchers.IO) {
    val base = baseURL.trim().trimEnd('/')
    if (base.isEmpty()) return@withContext emptyList()
    val url = "$base/api/desktop/v2/files/list?target=${encodeQueryValue(target)}"
    val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url)).get()
    if (token.isNotBlank()) reqBuilder.header("Authorization", "Bearer $token")
    SharedHttp.apiClient.newCall(reqBuilder.build()).execute().use { resp ->
        if (!resp.isSuccessful) error("HTTP ${resp.code}")
        parseRemoteDesktopFilesJson(resp.body?.string().orEmpty())
    }
}

internal suspend fun uploadRemoteDesktopFile(
    context: Context,
    baseURL: String,
    token: String,
    target: String,
    uri: Uri,
): String = withContext(Dispatchers.IO) {
    val base = baseURL.trim().trimEnd('/')
    if (base.isEmpty()) error("Missing base URL")
    var displayName = "upload.bin"
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
        if (cursor.moveToFirst()) {
            val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
            if (idx >= 0) {
                val n = cursor.getString(idx)?.trim().orEmpty()
                if (n.isNotEmpty()) displayName = n
            }
        }
    }
    val mime = context.contentResolver.getType(uri) ?: "application/octet-stream"
    val bytes = context.contentResolver.openInputStream(uri)?.use { it.readBytes() }
        ?: error("Unable to read file")
    val body = MultipartBody.Builder()
        .setType(MultipartBody.FORM)
        .addFormDataPart("file", displayName, bytes.toRequestBody(mime.toMediaTypeOrNull()))
        .build()
    val url = "$base/api/desktop/v2/files/upload?target=${encodeQueryValue(target)}"
    val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url)).post(body)
    if (token.isNotBlank()) reqBuilder.header("Authorization", "Bearer $token")
    SharedHttp.apiClient.newCall(reqBuilder.build()).execute().use { resp ->
        if (!resp.isSuccessful) error("HTTP ${resp.code}")
    }
    displayName
}

internal suspend fun downloadRemoteDesktopFile(
    context: Context,
    baseURL: String,
    token: String,
    target: String,
    name: String,
): Boolean = withContext(Dispatchers.IO) {
    val base = baseURL.trim().trimEnd('/')
    if (base.isEmpty()) return@withContext false
    val url = "$base/api/desktop/v2/files/download?target=${encodeQueryValue(target)}&name=${encodeQueryValue(name)}"
    val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url)).get()
    if (token.isNotBlank()) reqBuilder.header("Authorization", "Bearer $token")
    SharedHttp.apiClient.newCall(reqBuilder.build()).execute().use { resp ->
        if (!resp.isSuccessful) return@withContext false
        val input = resp.body?.byteStream() ?: return@withContext false
        val safeName = name.substringAfterLast('/').substringAfterLast('\\').ifBlank { "download.bin" }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, safeName)
                put(MediaStore.Downloads.MIME_TYPE, resp.header("Content-Type") ?: "application/octet-stream")
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val resolver = context.contentResolver
            val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: return@withContext false
            resolver.openOutputStream(uri)?.use { out -> input.copyTo(out) } ?: return@withContext false
            values.clear()
            values.put(MediaStore.Downloads.IS_PENDING, 0)
            resolver.update(uri, values, null, null)
            true
        } else {
            @Suppress("DEPRECATION")
            val dir = Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS)
            dir.mkdirs()
            FileOutputStream(File(dir, safeName)).use { out -> input.copyTo(out) }
            true
        }
    }
}

private fun formatFileBytes(bytes: Long): String {
    if (bytes < 1024L) return "$bytes B"
    val kb = bytes / 1024.0
    if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
    val mb = kb / 1024.0
    if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
    return String.format(Locale.US, "%.1f GB", mb / 1024.0)
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun DesktopFileTransferSheet(
    store: PebbleStore,
    target: String,
    onHint: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var files by remember(target) { mutableStateOf<List<RemoteDesktopFile>>(emptyList()) }
    var loading by remember(target) { mutableStateOf(true) }
    var uploading by remember(target) { mutableStateOf(false) }
    var downloadingName by remember(target) { mutableStateOf<String?>(null) }
    var errorText by remember(target) { mutableStateOf("") }

    val uploadedMsg = stringResource(R.string.desk_files_uploaded)
    val downloadedMsg = stringResource(R.string.desk_files_downloaded)
    val failedMsg = stringResource(R.string.desk_files_failed)

    fun refreshList() {
        scope.launch {
            loading = true
            errorText = ""
            runCatching { listRemoteDesktopFiles(store.baseURL, store.authToken, target) }
                .onSuccess { files = it }
                .onFailure { errorText = it.message ?: failedMsg }
            loading = false
        }
    }

    val openDocLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.OpenDocument(),
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            uploading = true
            runCatching { uploadRemoteDesktopFile(context, store.baseURL, store.authToken, target, uri) }
                .onSuccess {
                    onHint(uploadedMsg)
                    refreshList()
                }
                .onFailure {
                    onHint(failedMsg)
                }
            uploading = false
        }
    }

    LaunchedEffect(target) {
        refreshList()
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = p.page,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp)
                .padding(bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    text = stringResource(R.string.desk_files_title),
                    color = p.text,
                    fontSize = PebbleFont.cardTitle,
                    fontWeight = FontWeight.SemiBold,
                    modifier = Modifier.weight(1f),
                )
                IconButton(onClick = { refreshList() }) {
                    Icon(
                        painter = painterResource(PebbleIcons.Refresh),
                        contentDescription = store.t("refreshFiles"),
                        tint = p.text,
                        modifier = Modifier.size(20.dp),
                    )
                }
                FilledTonalButton(
                    enabled = !uploading,
                    onClick = { openDocLauncher.launch(arrayOf("*/*")) },
                ) {
                    Text(
                        text = stringResource(if (uploading) R.string.desk_files_uploading else R.string.desk_files_upload),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }
            HorizontalDivider(color = p.s2)
            when {
                loading -> {
                    Box(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 140.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        CircularProgressIndicator(color = p.text, strokeWidth = 2.dp)
                    }
                }
                errorText.isNotEmpty() -> {
                    Text(
                        text = errorText,
                        color = p.danger,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(vertical = 16.dp),
                    )
                }
                files.isEmpty() -> {
                    Text(
                        text = stringResource(R.string.desk_files_empty),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        modifier = Modifier.padding(vertical = 20.dp),
                    )
                }
                else -> {
                    LazyColumn(
                        modifier = Modifier.fillMaxWidth().heightIn(max = 360.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        items(files, key = { it.name }) { item ->
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Description),
                                    contentDescription = null,
                                    tint = p.text2,
                                    modifier = Modifier.size(20.dp),
                                )
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = item.name,
                                        color = p.text,
                                        fontSize = PebbleFont.body,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        text = formatFileBytes(item.size),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                                IconButton(
                                    enabled = downloadingName == null,
                                    onClick = {
                                        scope.launch {
                                            downloadingName = item.name
                                            val ok = runCatching {
                                                downloadRemoteDesktopFile(context, store.baseURL, store.authToken, target, item.name)
                                            }.getOrDefault(false)
                                            onHint(if (ok) downloadedMsg else failedMsg)
                                            downloadingName = null
                                        }
                                    },
                                ) {
                                    if (downloadingName == item.name) {
                                        CircularProgressIndicator(color = p.text, strokeWidth = 2.dp, modifier = Modifier.size(18.dp))
                                    } else {
                                        Icon(
                                            painter = painterResource(PebbleIcons.ArrowCircleDown),
                                            contentDescription = stringResource(R.string.desk_files_download),
                                            tint = p.text,
                                            modifier = Modifier.size(20.dp),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
