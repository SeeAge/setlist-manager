package io.github.seeage.setlistmanager

import android.content.Context
import android.content.Intent
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import androidx.core.content.pm.PackageInfoCompat
import androidx.lifecycle.compose.LifecycleStartEffect
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.io.File
import java.io.IOException

/** The app on the server (internal/server/androidapp.go). */
data class AppVersion(val code: Long, val name: String, val changed: Long)

/** code is 0 if there is no app on the server, or if the server is too old to know the version. */
fun parseAppVersion(json: String) = JSONObject(json).let { AppVersion(it.optLong("versionCode"), it.optString("version"), it.optLong("changed")) }

fun Context.installedVersion(): AppVersion = packageManager.getPackageInfo(packageName, 0).let { AppVersion(PackageInfoCompat.getLongVersionCode(it), it.versionName.orEmpty(), 0) }

/** Opens the installer of Android. It asks for everything needed, and refuses a file that is not signed with the key of this app. */
fun Context.install(apk: File) = startActivity(
    Intent(Intent.ACTION_VIEW)
        .setDataAndType(FileProvider.getUriForFile(this, "$packageName.files", apk), "application/vnd.android.package-archive")
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK),
)

/** Offers a newer version from the server, whenever the app comes to the front. Shows nothing if there is none. */
@Composable
fun UpdateCard(library: Library, install: (File) -> Unit = LocalContext.current::install) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val installed = remember { context.installedVersion() }
    var offered by remember { mutableStateOf<AppVersion?>(null) }
    var percent by remember { mutableStateOf<Int?>(null) }
    var error by remember { mutableStateOf("") }
    LifecycleStartEffect(Unit) {
        val check = scope.launch {
            try { offered = library.offeredVersion().takeIf { it.code > installed.code } } catch (_: IOException) { } // next time
        }
        onStopOrDispose { check.cancel() }
    }
    val version = offered ?: return
    fun update() {
        percent = 0
        error = ""
        scope.launch {
            try { install(library.loadUpdate(version) { percent = it }) } catch (e: IOException) { error = context.explain(e) }
            percent = null
        }
    }
    Card(
        Modifier.fillMaxWidth().padding(16.dp, 8.dp),
        colors = CardDefaults.cardColors(MaterialTheme.colorScheme.secondaryContainer, MaterialTheme.colorScheme.onSecondaryContainer),
    ) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(stringResource(R.string.update_available, version.name), style = MaterialTheme.typography.titleMedium)
            Text(stringResource(R.string.update_installed, installed.name), style = MaterialTheme.typography.bodySmall)
            if (error != "") Text(error, color = MaterialTheme.colorScheme.error)
            Button(::update, enabled = percent == null) { Text(percent?.let { stringResource(R.string.update_loading, it) } ?: stringResource(R.string.update)) }
        }
    }
}
