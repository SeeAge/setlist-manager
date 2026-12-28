package io.github.seeage.setlistmanager

import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36])
class LibraryTest {
    private val server = FakeServer()
    private val library = RuntimeEnvironment.getApplication().library
    private val band = ModelTest.BAND

    @After
    fun stop() = server.stop()

    private fun signIn() = runBlocking { library.signIn(server.address, "tim", "pw") }

    @Test
    fun `a wrong password shows the message of the server`() {
        val e = assertThrows(Refused::class.java) { runBlocking { library.signIn(server.address, "tim", "x") } }
        assertEquals("wrong password", e.text)
        assertFalse(library.signedIn.value)
    }

    @Test
    fun `what was seen stays readable without a connection`(): Unit = runBlocking {
        signIn()
        library.bands(); library.setlist(band, "e1"); library.refreshMarks(band)
        server.stop()
        assertEquals(2, library.setlist(band, "e1").tracks.size)
        library.refreshMarks(band)
        assertEquals(listOf("Chorus"), library.marksOf(library.setlist(band, "e1").tracks[1]).map { it.name })
        assertThrows(Offline::class.java) { runBlocking { library.setlists(band) } }
        val t = library.setlist(band, "e1").tracks[1]
        assertThrows(Offline::class.java) { runBlocking { library.saveMark(t, Loop(0, 1000), "x") } }
    }

    @Test
    fun `save offline loads every recording once and plays from the device`() {
        signIn()
        val s = runBlocking { library.bands(); library.setlist(band, "e1") }
        assertFalse(library.isSaved(s))
        assertEquals("http", library.locate(s.tracks[0].recordings[0].path).scheme)
        library.saveOffline(s)
        until("saved") { library.downloads.value.isEmpty() }
        assertTrue(library.isSaved(s))
        assertEquals(4, server.requests.count { it.startsWith("GET /api/media/") })
        assertEquals("file", library.locate(s.tracks[0].recordings[0].path).scheme)
        runBlocking { library.signOut() }
        assertEquals("http", library.locate(s.tracks[0].recordings[0].path).scheme) // removed
    }

    @Test
    fun `an ended session asks to sign in and keeps the copies`() {
        signIn()
        runBlocking { library.setlist(band, "e1") }
        server.token = "t2"
        assertThrows(SignedOut::class.java) { runBlocking { library.setlist(band, "e1") } }
        assertTrue(library.expired.value)
        signIn()
        server.stop()
        assertEquals(2, runBlocking { library.setlist(band, "e1") }.tracks.size)
    }

    @Test
    fun `the chosen recording is remembered`() {
        val t = parseSetlist(ModelTest.SETLIST, band).tracks[1]
        assertEquals("transposed", library.chosen(t).kind)
        library.choose(t, t.recordings[2])
        assertEquals("voice", library.chosen(t).kind)
        // The same song at another pitch: the server suggests another recording.
        val original = t.copy(recordings = listOf(t.recordings[1], t.recordings[0], t.recordings[2]))
        assertEquals("original", library.chosen(original).kind)
    }

    @Test
    fun `an update is loaded once`() {
        signIn()
        assertEquals(0, runBlocking { library.offeredVersion() }.code) // older server
        server.app = """{"size":7,"changed":5,"versionCode":10400,"version":"1.4.0"}"""
        val version = runBlocking { library.offeredVersion() }
        assertEquals(AppVersion(10400, "1.4.0", 5), version)
        val percents = mutableListOf<Int>()
        val file = runBlocking { library.loadUpdate(version) { percents += it } }
        assertEquals("new app", file.readText())
        assertEquals(100, percents.last())
        assertEquals(file, runBlocking { library.loadUpdate(version) { } })
        assertEquals(1, server.requests.count { it.endsWith(".apk") })
        // The administrator has replaced the file: the old one goes.
        val newer = runBlocking { library.loadUpdate(version.copy(changed = 6)) { } }
        assertTrue(newer.exists())
        assertFalse(file.exists())
    }
}
