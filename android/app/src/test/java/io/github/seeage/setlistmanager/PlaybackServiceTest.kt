package io.github.seeage.setlistmanager

import android.content.ComponentName
import android.os.Bundle
import androidx.media3.common.MediaItem
import androidx.media3.common.Player
import androidx.media3.session.MediaBrowser
import androidx.media3.session.SessionToken
import androidx.media3.test.utils.robolectric.ShadowMediaCodecConfig
import com.google.common.util.concurrent.ListenableFuture
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ServiceController
import org.robolectric.annotation.Config

/** The service as Android Auto uses it: browse, play, tap the buttons. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [36], qualifiers = "en")
class PlaybackServiceTest {
    @get:Rule val codecs: ShadowMediaCodecConfig = ShadowMediaCodecConfig.withAllDefaultSupportedCodecs()
    private val app = RuntimeEnvironment.getApplication()
    private val server = FakeServer()
    private lateinit var service: ServiceController<PlaybackService>
    private lateinit var browser: MediaBrowser
    @Volatile private var extras = Bundle.EMPTY

    @Before
    fun connect() {
        runBlocking { app.library.signIn(server.address, "tim", "pw") }
        service = Robolectric.buildService(PlaybackService::class.java).create()
        val name = ComponentName(app, PlaybackService::class.java)
        val intent = android.content.Intent("androidx.media3.session.MediaLibraryService").setComponent(name)
        shadowOf(app).setComponentNameAndServiceForBindService(name, service.get().onBind(intent))
        browser = get(MediaBrowser.Builder(app, SessionToken(app, name)).buildAsync())
    }

    @After
    fun stop() {
        browser.release()
        service.destroy()
        server.stop()
    }

    private fun <T> get(f: ListenableFuture<T>): T {
        until("answer") { f.isDone }
        return f.get()
    }

    private fun children(id: String) = get(browser.getChildren(id, 0, 100, null)).value!!
    private fun buttons() = browser.mediaButtonPreferences.map { it.displayName.toString() }
    private fun tap(name: String) {
        val b = browser.mediaButtonPreferences.first { it.displayName == name }
        browser.sendCustomCommand(b.sessionCommand!!, Bundle.EMPTY)
    }
    private fun loop() = Commands.loop(browser.sessionExtras, app.library.marks.value["first"].orEmpty())
    private val line get() = browser.mediaMetadata.artist.toString()

    private fun play(row: Int) {
        browser.setMediaItem(MediaItem.Builder().setMediaId("track|first|e1|$row").build())
        browser.prepare()
        browser.play()
        until("plays") { browser.playbackState == Player.STATE_READY && browser.isPlaying }
    }

    @Test
    fun `browsing leads to the songs of a setlist`() {
        val root = get(browser.getLibraryRoot(null)).value!!
        val lists = children(root.mediaId)
        assertEquals(listOf("Summer party"), lists.map { it.mediaMetadata.title.toString() }) // one band: no step in between
        assertEquals(listOf("Angels", "Black Velvet"), children(lists[0].mediaId).map { it.mediaMetadata.title.toString() })
    }

    @Test
    fun `the exercises are a playlist beside the band and play in their order`() {
        server.exercises = true
        val root = children(get(browser.getLibraryRoot(null)).value!!.mediaId)
        assertEquals(listOf("First Band", "Einsingen"), root.map { it.mediaMetadata.title.toString() })
        val exercises = children(root[1].mediaId)
        assertEquals(listOf("Lip trill", "Scales"), exercises.map { it.mediaMetadata.title.toString() })
        browser.setMediaItem(exercises[0])
        browser.prepare()
        browser.play()
        until("plays") { "GET /bands/~own/api/media/5" in server.requests && browser.mediaItemCount == 2 }
        assertNull(browser.playerError)
    }

    @Test
    fun `a chosen song plays within its setlist, and the button switches the recording at the same position`() {
        play(2)
        assertEquals(2, browser.mediaItemCount)
        assertEquals(1, browser.currentMediaItemIndex)
        assertEquals("Transposed · Lena · Alannah Myles", line)
        browser.seekTo(3_000)
        until("button") { "Next recording: Original" in buttons() }
        tap("Next recording: Original")
        until("other recording") { line.startsWith("Original") && "GET /api/media/2?v=1" in server.requests }
        assertTrue("${browser.currentPosition}", browser.currentPosition >= 3_000)
        assertTrue("Next recording: Second voice" in buttons())
        browser.seekToPreviousMediaItem()
        until("one recording only") { buttons().none { it.startsWith("Next recording") } }
    }

    /**
     * Counts jumps to a position. At the player itself, because the browser is not told about a jump that is exactly like the one before.
     * The simulated sound card sometimes plays a whole song at once, so no test may depend on how long something takes.
     */
    private fun jumpsTo(ms: Long): () -> Int {
        var jumps = 0
        service.get().session.player.addListener(object : Player.Listener {
            override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
                if (reason == Player.DISCONTINUITY_REASON_SEEK && new.positionMs == ms) jumps++
            }
        })
        return { jumps }
    }

    private fun pauseAt(ms: Long) {
        browser.pause()
        browser.seekTo(ms)
        until("at $ms") { !browser.isPlaying && service.get().session.player.currentPosition == ms }
    }

    @Test
    fun `start and end tapped in the car repeat the passage until it is switched off`() {
        play(2)
        pauseAt(10_000)
        tap("Start here")
        until("start") { loop() == Loop(10_000, null) && "End here" in buttons() }
        pauseAt(12_000)
        val jumps = jumpsTo(10_000)
        tap("End here")
        until("end") { loop() == Loop(10_000, 12_000) && "Stop repeating" in buttons() }
        browser.play()
        until("three rounds") { jumps() >= 4 } // the first one is the tap
        assertTrue(line, line.startsWith("↻ Passage"))
        tap("Stop repeating")
        until("goes on") { browser.currentPosition > 12_500 }
        assertNull(loop())
    }

    @Test
    fun `saved passages follow each other on one button and end with the song`() {
        play(2)
        until("button") { "Repeat: Chorus" in buttons() }
        tap("Repeat: Chorus")
        until("repeats") { loop()?.mark?.name == "Chorus" && browser.currentPosition in 1_000..2_100 && "Stop repeating" in buttons() }
        assertTrue(line, line.startsWith("↻ Chorus · Transposed"))
        tap("Next recording: Original") // the passage belongs to the song
        until("other recording") { "Original" in line }
        assertEquals("Chorus", loop()?.mark?.name)
        browser.seekToPreviousMediaItem()
        until("next song") { browser.currentMediaItemIndex == 0 && loop() == null }
    }

    @Test
    fun `a passage up to the end does not go on to the next song`() = passageUpToTheEnd(1)

    @Test
    fun `a passage up to the end of the last song goes on, too`() = passageUpToTheEnd(2)

    private fun passageUpToTheEnd(row: Int) {
        play(row)
        browser.sendCustomCommand(Commands.SET_LOOP, Commands.toBundle(Loop(59_000, 60_000)))
        browser.seekTo(59_000)
        val jumps = jumpsTo(59_000)
        until("three rounds") {
            assertEquals(row - 1, browser.currentMediaItemIndex)
            jumps() >= 4
        }
    }

    @Test
    fun `a saved setlist plays without a connection`() {
        val library = app.library
        library.saveOffline(runBlocking { library.bands(); library.setlist(ModelTest.BAND, "e1") })
        until("saved") { library.downloads.value.isEmpty() }
        server.stop()
        play(2)
        tap("Next recording: Original")
        // Not isPlaying: the simulated sound card may already be done with a file that is there at once.
        until("other recording") { line.startsWith("Original") && browser.currentPosition > 500 }
        assertNull(browser.playerError)
    }

    @Test
    fun `the app opens`() {
        Robolectric.buildActivity(MainActivity::class.java).setup().use {
            until("connected") { !it.get().isFinishing }
        }
    }
}
