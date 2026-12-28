package io.github.seeage.setlistmanager

import android.content.Context
import android.content.SharedPreferences
import android.net.Uri
import androidx.core.content.edit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** The server cannot be reached. */
class Offline(cause: Throwable? = null) : IOException(cause)
/** The session has ended (or there is none). */
class SignedOut : IOException()
/** The server refused; text is its message, "" if it sent none. */
class Refused(val status: Int, val text: String) : IOException("HTTP $status $text")
/** Something else than a Setlist-Manager answered. */
class NotAServer : IOException()

data class Download(val done: Int, val total: Int, val failed: Boolean = false)

/**
 * Everything from the server, with a copy on the device: setlists, lyrics and passages once seen, MP3s after “Save offline”.
 * One instance for the screens and the player service.
 */
class Library(private val context: Context) {
    private val prefs: SharedPreferences = context.getSharedPreferences("app", Context.MODE_PRIVATE)
    private val copies = File(context.filesDir, "copies")
    private val audio = File(context.filesDir, "audio")
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val downloading = Mutex()

    val server: String get() = prefs.getString("server", "")!!
    private val token: String get() = prefs.getString("token", "")!!
    val user: String get() = prefs.getString("user", "")!!

    val signedIn = MutableStateFlow(server != "" && token != "")
    /** The session ended without signing out: the copies stay. */
    val expired = MutableStateFlow(false)
    /** By band ID. */
    val marks = MutableStateFlow<Map<String, List<Mark>>>(emptyMap())
    /** By setlist (band ID/setlist ID), while loading or failed. */
    val downloads = MutableStateFlow<Map<String, Download>>(emptyMap())

    // --- requests ---

    private fun request(server: String, method: String, path: String, body: JSONObject? = null, readMs: Int = 15_000): HttpURLConnection {
        val c = URL(server + path).openConnection() as HttpURLConnection
        c.requestMethod = method
        c.connectTimeout = 5_000
        c.readTimeout = readMs
        c.instanceFollowRedirects = false // the session is only for this server
        if (token != "") c.setRequestProperty("Cookie", cookie())
        if (body != null) {
            c.doOutput = true
            c.setRequestProperty("Content-Type", "application/json")
            c.outputStream.use { it.write(body.toString().toByteArray()) }
        }
        return c
    }

    fun cookie() = "$COOKIE=$token"

    private fun HttpURLConnection.check() {
        val status = responseCode
        if (status in 200..299) return
        if (status == 401 && signedIn.value) {
            signOut(keepCopies = true)
            throw SignedOut()
        }
        val text = errorStream?.use { it.readBytes().decodeToString() }.orEmpty()
        throw Refused(status, try { JSONObject(text).optString("error") } catch (_: JSONException) { "" })
    }

    private fun send(method: String, path: String, body: JSONObject? = null): String = online {
        val c = request(server, method, path, body)
        try {
            c.check()
            c.inputStream.use { it.readBytes().decodeToString() }
        } finally {
            c.disconnect()
        }
    }

    private inline fun <T> online(f: () -> T): T = try {
        f()
    } catch (e: IOException) {
        throw if (e is SignedOut || e is Refused || e is NotAServer) e else Offline(e)
    }

    private fun copyOf(path: String) = File(copies, Uri.encode(path))

    /** From the server; without a connection the copy on this device. copyFirst = only ask the server if there is no copy. */
    private fun <T> load(path: String, copyFirst: Boolean = false, parse: (String) -> T): T {
        val copy = copyOf(path)
        if (copyFirst && copy.exists()) return parse(copy.readText())
        try {
            val text = send("GET", path)
            val value = try { parse(text) } catch (_: JSONException) { throw NotAServer() }
            store(copy) { it.writeText(text) }
            return value
        } catch (e: Offline) {
            if (!copy.exists()) throw e
            return parse(copy.readText())
        }
    }

    /** Never leaves half a file behind. */
    private fun store(file: File, write: (File) -> Unit) {
        file.parentFile!!.mkdirs()
        val part = File.createTempFile("part", null, file.parentFile)
        try {
            write(part)
            if (!part.renameTo(file)) throw IOException("rename ${file.name}")
        } finally {
            part.delete()
        }
    }

    // --- sign-in ---

    suspend fun signIn(address: String, user: String, password: String) = withContext(Dispatchers.IO) {
        val server = serverAddress(address) ?: throw IllegalArgumentException(address)
        prefs.edit { remove("token") }
        val token = online {
            val c = request(server, "POST", "/api/login", JSONObject().put("login", user).put("password", password))
            try {
                val status = c.responseCode
                if (status in 300..399 || status == 404 || status == 405) throw NotAServer()
                c.check()
                c.headerFields.filterKeys { it.equals("Set-Cookie", ignoreCase = true) }.values.flatten()
                    .firstNotNullOfOrNull { Regex("^$COOKIE=([^;]+)").find(it)?.groupValues?.get(1) } ?: throw NotAServer()
            } finally {
                c.disconnect()
            }
        }
        if (server != this@Library.server || user != this@Library.user) forget() // the copies belong to someone else
        prefs.edit { putString("server", server).putString("user", user).putString("token", token) }
        expired.value = false
        signedIn.value = true
    }

    suspend fun signOut() = withContext(Dispatchers.IO) {
        try { send("POST", "/api/logout") } catch (_: IOException) { }
        signOut(keepCopies = false)
    }

    private fun signOut(keepCopies: Boolean) {
        prefs.edit { remove("token") }
        if (!keepCopies) forget()
        expired.value = keepCopies
        signedIn.value = false
    }

    private fun forget() {
        copies.deleteRecursively()
        audio.deleteRecursively()
        prefs.edit { prefs.all.keys.filter { it != "server" && it != "user" }.forEach(::remove) }
        marks.value = emptyMap()
        downloads.value = emptyMap()
    }

    // --- setlists ---

    suspend fun bands(): List<Band> = withContext(Dispatchers.IO) { load(BANDS, parse = ::parseBands) }

    suspend fun setlists(band: Band): List<SetlistInfo> = withContext(Dispatchers.IO) {
        load("${band.base}/api/setlists") { parseSetlists(it, band) }
    }

    suspend fun setlist(band: Band, id: String): Setlist = withContext(Dispatchers.IO) {
        load(setlistPath(band, id)) { parseSetlist(it, band) }
    }

    private fun setlistPath(band: Band, id: String) = "${band.base}/api/setlists/${Uri.encode(id)}"

    /** The setlist of a player item and the index of the song in it. From the device, so that playing starts at once also with bad reception. */
    suspend fun find(mediaId: String): Pair<Setlist, Int>? = withContext(Dispatchers.IO) {
        val (kind, bandId, id, row) = mediaId.split('|').takeIf { it.size == 4 } ?: return@withContext null
        if (kind != Track.TRACK) return@withContext null
        val band = load(BANDS, copyFirst = true, parse = ::parseBands).find { it.id == bandId } ?: return@withContext null
        val setlist = load(setlistPath(band, id), copyFirst = true) { parseSetlist(it, band) }
        setlist to setlist.tracks.indexOfFirst { it.row == row.toIntOrNull() }.coerceAtLeast(0)
    }

    // --- lyrics ---

    /** HTML of the lyrics as in the web app, null = none. */
    suspend fun lyrics(track: Track): String? = withContext(Dispatchers.IO) {
        if (track.lyrics == "") null
        else try { load(lyricsPath(track)) { JSONObject(it).getString("html") } } catch (e: Refused) { if (e.status == 404) null else throw e }
    }

    private fun lyricsPath(track: Track) = "${track.band.base}/api/lyrics/${Uri.encode(track.lyrics)}"

    /** Color of every voice (data-voice) as #rrggbb. */
    suspend fun voiceColors(band: Band): Map<String, String> = withContext(Dispatchers.IO) {
        try { load("${band.base}/api/settings", parse = ::parseVoiceColors) } catch (_: IOException) { parseVoiceColors("{}") }
    }

    // --- passages ---

    suspend fun refreshMarks(band: Band) = withContext(Dispatchers.IO) {
        try {
            val list = load(marksPath(band), parse = ::parseMarks)
            marks.update { it + (band.id to list) }
        } catch (_: IOException) { } // e.g. an older server
    }

    fun marksOf(track: Track): List<Mark> = marks.value[track.band.id].orEmpty().filter { it.songId == track.songId }

    /** Adds a passage or changes loop.mark. */
    suspend fun saveMark(track: Track, loop: Loop, name: String): Mark = withContext(Dispatchers.IO) {
        val body = JSONObject().put("songId", track.songId).put("name", name).put("startMs", loop.startMs).put("endMs", loop.endMs)
        val path = marksPath(track.band)
        val saved = parseMark(JSONObject(if (loop.mark == null) send("POST", path, body) else send("PUT", "$path/${loop.mark.id}", body)))
        refreshMarks(track.band)
        saved
    }

    suspend fun deleteMark(band: Band, mark: Mark) = withContext(Dispatchers.IO) {
        send("DELETE", "${marksPath(band)}/${mark.id}")
        refreshMarks(band)
    }

    private fun marksPath(band: Band) = "${band.base}/api/practice/marks"

    // --- recordings ---

    /** The recording to play: the one chosen for this song on this device, else the one the server suggests. */
    fun chosen(track: Track): Recording {
        val id = prefs.getString(choiceKey(track), null)
        return track.recordings.find { it.id == id } ?: track.recordings.first()
    }

    fun choose(track: Track, recording: Recording) = prefs.edit { putString(choiceKey(track), recording.id) }

    /** A choice holds as long as the server suggests the same recording, so that the song at another pitch plays at that pitch. */
    private fun choiceKey(track: Track) = "recording:${track.songKey}|${track.recordings.first().id}"

    private fun fileOf(path: String) = File(audio, Uri.encode(path))

    /** Where to play a recording from: the file on this device or the server. */
    fun locate(path: String): Uri = fileOf(path).let { if (it.exists()) Uri.fromFile(it) else Uri.parse(server + path) }

    fun isSaved(setlist: Setlist) = prefs.getStringSet(OFFLINE, emptySet())!!.contains(key(setlist.info)) &&
        setlist.tracks.all { t -> t.recordings.all { fileOf(it.path).exists() } }

    /** Loads lyrics and all recordings of the setlist. Goes on when the screen is left. */
    fun saveOffline(setlist: Setlist) {
        val key = key(setlist.info)
        if (downloads.value[key]?.failed == false) return
        val files = setlist.tracks.flatMap { it.recordings }.distinctBy { it.path }
        downloads.update { it + (key to Download(0, files.size)) }
        scope.launch {
            var failed = false
            downloading.withLock {
                refreshMarks(setlist.info.band)
                voiceColors(setlist.info.band)
                for (t in setlist.tracks) try { lyrics(t) } catch (_: IOException) { failed = true }
                for ((i, r) in files.withIndex()) {
                    try { fetch(r) } catch (_: IOException) { failed = true }
                    downloads.update { it + (key to Download(i + 1, files.size)) }
                }
                if (!failed) {
                    prefs.edit { putStringSet(OFFLINE, prefs.getStringSet(OFFLINE, emptySet())!! + key) }
                    removeUnused()
                }
            }
            downloads.update { if (failed) it + (key to Download(0, files.size, failed = true)) else it - key }
        }
    }

    private fun fetch(r: Recording) {
        val file = fileOf(r.path)
        if (file.exists()) return
        online {
            val c = request(server, "GET", r.path, readMs = 30_000)
            try {
                c.check()
                store(file) { part ->
                    val size = c.inputStream.use { from -> part.outputStream().use { from.copyTo(it) } }
                    if (c.contentLengthLong >= 0 && size != c.contentLengthLong) throw IOException("${r.path}: $size bytes")
                }
            } finally {
                c.disconnect()
            }
        }
    }

    /** Removes files that no saved setlist uses any more, e.g. older versions of a recording. */
    private fun removeUnused() {
        val bands = try { parseBands(copyOf(BANDS).readText()) } catch (_: IOException) { return }
        val used = HashSet<String>()
        for (key in prefs.getStringSet(OFFLINE, emptySet())!!) {
            val (bandId, id) = key.split('/', limit = 2)
            val band = bands.find { it.id == bandId } ?: continue
            val copy = copyOf(setlistPath(band, id))
            if (copy.exists()) parseSetlist(copy.readText(), band).tracks.forEach { t -> t.recordings.forEach { used += fileOf(it.path).name } }
        }
        audio.listFiles()?.filter { it.name !in used }?.forEach { it.delete() }
    }

    // --- update of the app ---

    suspend fun offeredVersion(): AppVersion = withContext(Dispatchers.IO) {
        val text = send("GET", "/api/android-app")
        try { parseAppVersion(text) } catch (_: JSONException) { throw NotAServer() }
    }

    /** Loads the app from the server; a file that is already complete is used again, e.g. after cancelling the installation. */
    suspend fun loadUpdate(version: AppVersion, progress: (percent: Int) -> Unit): File = withContext(Dispatchers.IO) {
        val folder = File(context.cacheDir, "update") // res/xml/file_paths.xml
        val file = File(folder, "${version.code}-${version.changed}.apk")
        if (file.exists()) return@withContext file
        folder.deleteRecursively()
        online {
            val c = request(server, "GET", "/api/android-app/setlist-manager.apk", readMs = 30_000)
            try {
                c.check()
                val total = c.contentLengthLong
                store(file) { part ->
                    var size = 0L
                    c.inputStream.use { from ->
                        part.outputStream().use { to ->
                            val buffer = ByteArray(64 * 1024)
                            while (true) {
                                ensureActive()
                                val n = from.read(buffer)
                                if (n < 0) break
                                to.write(buffer, 0, n)
                                size += n
                                if (total > 0) progress((size * 100 / total).toInt())
                            }
                        }
                    }
                    if (total >= 0 && size != total) throw IOException("update: $size of $total bytes")
                }
            } finally {
                c.disconnect()
            }
        }
        file
    }

    // --- where the player stopped ---

    var lastTrack: Pair<String, Long>?
        get() = prefs.getString("last", null)?.let { it to prefs.getLong("lastPosition", 0) }
        set(value) = prefs.edit { putString("last", value?.first).putLong("lastPosition", value?.second ?: 0) }

    companion object {
        private const val COOKIE = "sv_session" // internal/server/auth.go
        private const val BANDS = "/api/bands?own=1" // with the exercises of the user; an older server has none
        private const val OFFLINE = "offline"

        fun key(info: SetlistInfo) = "${info.band.id}/${info.id}"

        /** "setlists.example.com/#/setlists" -> "https://setlists.example.com", null = no address */
        fun serverAddress(text: String): String? {
            val s = text.trim().let { if (it.contains("://")) it else "https://$it" }
            val uri = Uri.parse(s)
            val scheme = uri.scheme?.lowercase()
            if (scheme != "http" && scheme != "https" || uri.host.isNullOrBlank() || uri.host!!.any { it.isWhitespace() } || uri.userInfo != null) return null
            return "$scheme://${uri.encodedAuthority}"
        }

        fun parseVoiceColors(json: String): Map<String, String> {
            val o = JSONObject(json)
            val map = mutableMapOf("1" to "#ffffff", "2" to "#00ffff")
            (o.optJSONArray("voices") ?: JSONArray()).map { map[it.getString("key")] = it.getString("color") }
            (o.optJSONArray("persons") ?: JSONArray()).map { if (it.optString("color") != "") map["p${it.getLong("id")}"] = it.getString("color") }
            map["bg"] = map.getValue("2")
            return map
        }
    }
}
