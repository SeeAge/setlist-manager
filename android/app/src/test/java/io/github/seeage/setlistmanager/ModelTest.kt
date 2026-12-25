package io.github.seeage.setlistmanager

import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.time.LocalDate

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], application = android.app.Application::class)
class ModelTest {
    @Test
    fun `an entry becomes a track with the default recording first`() {
        val s = parseSetlist(SETLIST, BAND)
        assertEquals(listOf("Angels", "Black Velvet"), s.tracks.map { it.title })
        val t = s.tracks[1]
        assertEquals(listOf("transposed", "original", "voice"), t.recordings.map { it.kind })
        assertEquals("Set 1", t.section)
        assertEquals("track|first|e1|2", t.mediaId)
        assertEquals("/api/media/3", t.recordings[0].id)
    }

    @Test
    fun `setlists come by gig date, the next one first`() {
        val list = listOf("none" to null, "past" to "2026-01-01", "later" to "2026-03-01", "today" to "2026-02-10", "last" to "2026-02-09")
            .joinToString(",", "[", "]") { (id, date) -> """{"id":"$id","name":"$id","uploaded":"2026-01-01"${if (date == null) "" else ""","date":"$date""""}}""" }
        assertEquals(listOf("today", "later", "last", "past", "none"), parseSetlists(list, BAND, LocalDate.of(2026, 2, 10)).map { it.id })
    }

    @Test
    fun `without dates from the server the newest setlist comes first`() =
        assertEquals(listOf("New", "Old"), parseSetlists("""[{"id":"a","name":"Old","uploaded":"2026-01-01"},{"id":"b","name":"New","uploaded":"2026-02-01"}]""", BAND).map { it.name })

    @Test
    fun `start and end of a passage as in the web app`() {
        assertEquals(Loop(10_000, null), setStart(null, 10_000))
        assertEquals(Loop(10_000, 20_000), setEnd(Loop(10_000, null), 20_000, 100_000))
        assertEquals(Loop(0, 20_000), setEnd(null, 20_000, 100_000))
        assertEquals(Loop(30_000, null), setStart(Loop(10_000, 20_000), 30_000))
        assertNull(setEnd(Loop(10_000, null), 10_200, 100_000))
        assertEquals(Loop(10_000, 100_000), setEnd(Loop(10_000, null), 100_500, 100_000))
        assertEquals("Stelle 2", nextPassageName(listOf(Mark(1, 1, "Stelle 1", 0, 1), Mark(2, 1, "Stelle 3", 0, 1)), "Stelle"))
    }

    @Test
    fun `addresses are completed and cut`() {
        assertEquals("https://setlists.example.com", Library.serverAddress(" setlists.example.com/#/setlists "))
        assertEquals("http://192.168.1.5:8080", Library.serverAddress("http://192.168.1.5:8080/"))
        for (bad in listOf("", "ftp://x", "https://", "https://user:pw@x.com")) assertNull(bad, Library.serverAddress(bad))
    }

    @Test
    fun `lyrics keep spaces and get the colors of the voices`() {
        val t = lyricsText("""<p><span data-font="mono">C   G</span><br>You &amp; me</p><p><span data-voice="2" data-b="1">Oh</span></p>""", mapOf("2" to "#00ffff"))
        assertEquals("C   G\nYou & me\nOh\n", t.text)
        assertEquals(Color(0xff00ffff), t.spanStyles.last().item.color)
    }

    @Test
    fun `times`() {
        assertEquals("1:02", formatTime(62_999))
        assertEquals("1:02:03", formatTime(3_723_000))
        assertEquals("1:00", formatTenths(59_970).take(4))
    }

    companion object {
        val BAND = Band("first", "First Band", "")
        const val SETLIST = """{"id":"e1","name":"Summer party","entries":[
            {"songName":"Set 1","isHeader":true},
            {"songName":"Angels","songId":1,"singer":"Ben","artist":"Robbie Williams","audio":{"url":"/api/media/1?v=1","size":10},"recordings":[{"url":"/api/media/1?v=1","size":10,"kind":"original","name":"Angels"}]},
            {"songName":"Black Velvet","songId":3,"singer":"Lena","artist":"Alannah Myles","lyricsFileName":"Black Velvet","audio":{"url":"/api/media/3?v=1","size":10},
             "recordings":[{"url":"/api/media/2?v=1","size":10,"kind":"original","name":"a"},{"url":"/api/media/3?v=1","size":10,"kind":"transposed","name":"b"},{"url":"/api/media/4?v=1","size":10,"kind":"voice","name":"c"}]},
            {"songName":"No MP3"}]}"""
    }
}
