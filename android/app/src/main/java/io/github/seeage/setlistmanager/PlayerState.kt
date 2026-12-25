package io.github.seeage.setlistmanager

import android.os.Bundle
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.session.MediaController
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import java.io.IOException

/** The player service as the screens see it. */
class PlayerState(private val library: Library) : MediaController.Listener, Player.Listener {
    private var controller: MediaController? = null
    private val scope = CoroutineScope(Dispatchers.Main.immediate)

    var track by mutableStateOf<Track?>(null)
        private set
    var recording by mutableStateOf<Recording?>(null)
        private set
    var isPlaying by mutableStateOf(false)
        private set
    var loop by mutableStateOf<Loop?>(null)
        private set
    var failed by mutableStateOf(false)
        private set

    val position get() = controller?.currentPosition ?: 0
    val duration get() = controller?.duration?.takeIf { it != C.TIME_UNSET } ?: 0

    fun connect(c: MediaController) {
        controller = c
        c.addListener(this)
        isPlaying = c.isPlaying
        failed = c.playerError != null
        onExtrasChanged(c, c.sessionExtras)
        find(c.currentMediaItem?.mediaId)
    }

    private fun find(mediaId: String?) {
        if (mediaId == track?.mediaId) return update()
        if (mediaId == null) { track = null; return }
        scope.launch {
            val found = try { library.find(mediaId)?.let { (s, i) -> s.tracks.getOrNull(i) } } catch (_: IOException) { null }
            if (controller?.currentMediaItem?.mediaId != mediaId) return@launch
            track = found
            controller?.let { onExtrasChanged(it, it.sessionExtras) } // the passages are those of the song
            update()
            found?.let { library.refreshMarks(it.band) }
        }
    }

    private fun update() { recording = track?.let(library::chosen) }

    override fun onMediaItemTransition(item: MediaItem?, reason: Int) = find(item?.mediaId)
    override fun onIsPlayingChanged(playing: Boolean) { isPlaying = playing }
    override fun onPlayerErrorChanged(error: PlaybackException?) { failed = error != null }
    override fun onMediaMetadataChanged(metadata: androidx.media3.common.MediaMetadata) = update()

    override fun onExtrasChanged(controller: MediaController, extras: Bundle) {
        loop = Commands.loop(extras, track?.let(library::marksOf).orEmpty())
    }

    fun play(t: Track) {
        controller?.run {
            setMediaItem(MediaItem.Builder().setMediaId(t.mediaId).build())
            prepare()
            play()
        }
    }

    fun toggle() {
        controller?.run { if (isPlaying) pause() else { prepare(); play() } }
    }

    fun previous() { controller?.seekToPrevious() }
    fun next() { controller?.seekToNextMediaItem() }
    fun seek(ms: Long) { controller?.seekTo(ms) }

    fun choose(r: Recording) {
        controller?.sendCustomCommand(Commands.RECORDING, Bundle().apply { putString(Commands.RECORDING_ID, r.id) })
    }

    fun repeat(loop: Loop?, jump: Boolean = false) {
        controller?.sendCustomCommand(Commands.SET_LOOP, Commands.toBundle(loop, jump))
    }
}
