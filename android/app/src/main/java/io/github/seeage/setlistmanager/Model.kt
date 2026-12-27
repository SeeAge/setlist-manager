package io.github.seeage.setlistmanager

import org.json.JSONArray
import org.json.JSONObject
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.format.DateTimeParseException
import java.time.format.FormatStyle

/** A band the user may open. base is the prefix of its API, "" for the first one. */
data class Band(val id: String, val name: String, val base: String) {
    /** Not a band but the exercises of the user, with one setlist (internal/server/exercises.go). */
    val own get() = id == "~own"

    companion object {
        /** ID of the one setlist of own. */
        const val EXERCISES = "exercises"
    }
}

/** date: of the gig, null = none or unknown. */
data class SetlistInfo(val band: Band, val id: String, val name: String, val date: LocalDate? = null)

/** A playable file. path starts with "/" and contains the file version, so a changed file has a new one. */
data class Recording(val path: String, val size: Long, val kind: String, val label: String, val name: String) {
    /** Stays the same when the file changes. */
    val id get() = path.substringBefore('?')
}

/** A row of a setlist that can be played. songId is the version in the repertoire, 0 = unknown. */
data class Track(
    val band: Band, val setlistId: String, val setlistName: String, val row: Int, val section: String,
    val songId: Long, val title: String, val singer: String, val artist: String, val lyrics: String, val recordings: List<Recording>,
) {
    /** ID in the player and in Android Auto. */
    val mediaId get() = listOf(TRACK, band.id, setlistId, row).joinToString("|")
    val songKey get() = "${band.id}/${if (songId != 0L) songId else title}"

    companion object {
        const val TRACK = "track"
    }
}

data class Setlist(val info: SetlistInfo, val tracks: List<Track>)

/** A saved passage of a song to repeat, see /api/practice/marks. */
data class Mark(val id: Long, val songId: Long, val name: String, val startMs: Long, val endMs: Long)

/** What the player repeats. end = null: only the start is set. mark = the saved passage it comes from. */
data class Loop(val startMs: Long, val endMs: Long?, val mark: Mark? = null)

const val MIN_PASSAGE_MS = 500L // as on the server

fun <T> JSONArray.map(f: (JSONObject) -> T): List<T> = (0 until length()).map { f(getJSONObject(it)) }

fun parseBands(json: String) = JSONArray(json).map { Band(it.getString("id"), it.getString("name"), it.optString("base")) }

/**
 * As in the web app: the next gig first (today is one, too), then the later ones, then the past ones from the latest on, and those without
 * a date at the end. An older server sends no dates, then the newest setlist comes first.
 */
fun parseSetlists(json: String, band: Band, today: LocalDate = LocalDate.now()): List<SetlistInfo> {
    val all = JSONArray(json).map {
        val date = try { LocalDate.parse(it.optString("date")) } catch (_: DateTimeParseException) { null }
        it.optString("uploaded") to SetlistInfo(band, it.getString("id"), it.getString("name"), date)
    }.sortedByDescending { it.first }.map { it.second }
    val (dated, undated) = all.partition { it.date != null }
    val (coming, past) = dated.partition { it.date!! >= today }
    return coming.sortedBy { it.date } + past.sortedByDescending { it.date } + undated
}

fun SetlistInfo.dateText(): String? = date?.format(DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM))

private fun recording(o: JSONObject) = Recording(o.getString("url"), o.optLong("size"), o.optString("kind"), o.optString("label"), o.optString("name"))

fun parseSetlist(json: String, band: Band): Setlist {
    val o = JSONObject(json)
    val info = SetlistInfo(band, o.getString("id"), o.getString("name"))
    val rows = o.optJSONArray("entries") ?: JSONArray()
    var section = ""
    val tracks = mutableListOf<Track>()
    for (row in 0 until rows.length()) {
        val e = rows.getJSONObject(row)
        if (e.optBoolean("isHeader")) section = e.optString("songName")
        val default = e.optJSONObject("audio")?.let(::recording) ?: continue
        val all = e.optJSONArray("recordings")?.map(::recording).orEmpty()
        // The default one first; the list knows its kind.
        val first = all.find { it.id == default.id } ?: default
        tracks += Track(
            band, info.id, info.name, row, section, e.optLong("songId"), e.optString("songName"), e.optString("singer"), e.optString("artist"),
            e.optString("lyricsFileName"), listOf(first) + all.filter { it.id != first.id },
        )
    }
    return Setlist(info, tracks)
}

fun parseMark(o: JSONObject) = Mark(o.getLong("id"), o.getLong("songId"), o.getString("name"), o.getLong("startMs"), o.getLong("endMs"))
fun parseMarks(json: String) = JSONArray(json).map(::parseMark)

/** 1:02 */
fun formatTime(ms: Long): String {
    val s = (ms / 1000).coerceAtLeast(0)
    return if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60)
}

/** 1:02.5 with the decimal sign of the language, for the ends of a passage */
fun formatTenths(ms: Long): String {
    val tenths = (ms + 50) / 100
    return formatTime(tenths * 100) + "%.1f".format(tenths % 10 / 10.0).drop(1)
}

/**
 * The passage after setting a new start or end. A start after the end begins a new passage; an end before the start is refused (null).
 * The same rules as in the web app (ui/js/player-core.js, passage).
 */
fun setStart(loop: Loop?, ms: Long): Loop {
    val start = ms.coerceAtLeast(0)
    val end = loop?.endMs
    return if (end != null && end - start >= MIN_PASSAGE_MS) Loop(start, end, loop.mark) else Loop(start, null)
}

fun setEnd(loop: Loop?, ms: Long, durationMs: Long): Loop? {
    val end = if (durationMs > 0) ms.coerceAtMost(durationMs) else ms
    val start = loop?.startMs ?: 0
    return if (end - start >= MIN_PASSAGE_MS) Loop(start, end, loop?.mark) else null
}

/** "Passage 2": the first number that no passage of the song has yet. */
fun nextPassageName(marks: List<Mark>, word: String) = generateSequence(1) { it + 1 }.map { "$word $it" }.first { n -> marks.none { it.name == n } }
