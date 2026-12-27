package io.github.seeage.setlistmanager

import android.app.PendingIntent
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.datasource.ResolvingDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.session.CommandButton
import androidx.media3.session.LibraryResult
import androidx.media3.session.MediaLibraryService
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSession.MediaItemsWithStartPosition
import androidx.media3.session.SessionCommand
import androidx.media3.session.SessionError
import androidx.media3.session.SessionResult
import com.google.common.collect.ImmutableList
import com.google.common.util.concurrent.Futures
import com.google.common.util.concurrent.ListenableFuture
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.guava.future
import kotlinx.coroutines.launch
import java.io.IOException

/** Commands for the buttons in Android Auto and on the screen of the app. */
object Commands {
    /** Next recording of the song, or the one with the ID in the arguments. */
    val RECORDING = SessionCommand("recording", Bundle.EMPTY)
    /** One button for a passage: start here, end here, stop repeating. */
    val PASSAGE = SessionCommand("passage", Bundle.EMPTY)
    /** Next saved passage of the song; after the last one no more repeating. */
    val SAVED_PASSAGE = SessionCommand("saved-passage", Bundle.EMPTY)
    /** Sets the passage in the arguments (toBundle), from the screen of the app. */
    val SET_LOOP = SessionCommand("set-loop", Bundle.EMPTY)
    val all = listOf(RECORDING, PASSAGE, SAVED_PASSAGE, SET_LOOP)

    const val RECORDING_ID = "recording"
    private const val START = "start"
    private const val END = "end"
    private const val MARK = "mark"
    private const val JUMP = "jump"

    fun toBundle(loop: Loop?, jump: Boolean = false) = Bundle().apply {
        putBoolean(JUMP, jump)
        if (loop == null) return@apply
        putLong(START, loop.startMs)
        loop.endMs?.let { putLong(END, it) }
        loop.mark?.let { putLong(MARK, it.id) }
    }

    fun loop(b: Bundle, marks: List<Mark>): Loop? = if (!b.containsKey(START)) null
        else Loop(b.getLong(START), if (b.containsKey(END)) b.getLong(END) else null, marks.find { it.id == b.getLong(MARK) })

    fun jump(b: Bundle) = b.getBoolean(JUMP)
}

/** Plays setlists, for the app itself, the lock screen and Android Auto. */
@androidx.annotation.OptIn(UnstableApi::class)
class PlaybackService : MediaLibraryService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private lateinit var player: ExoPlayer
    private lateinit var loop: PassageLoop
    internal lateinit var session: MediaLibrarySession
        private set
    private val tracks = HashMap<String, Track>() // of the queue
    private val handler = Handler(Looper.getMainLooper())

    private val current: Track? get() = player.currentMediaItem?.let { tracks[it.mediaId] }

    override fun onCreate() {
        super.onCreate()
        val http = DefaultHttpDataSource.Factory()
        // The address is looked up when playing: the file may have been saved in the meantime, and the session is only for the server.
        val source = ResolvingDataSource.Factory(DefaultDataSource.Factory(this, http)) { spec ->
            if (spec.uri.scheme != SCHEME) return@Factory spec
            val uri = library.locate(spec.uri.schemeSpecificPart)
            if (uri.scheme == "file") spec.withUri(uri) else spec.withUri(uri).withAdditionalHeaders(mapOf("Cookie" to library.cookie()))
        }
        player = ExoPlayer.Builder(this)
            .setMediaSourceFactory(DefaultMediaSourceFactory(source))
            .setAudioAttributes(AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(C.AUDIO_CONTENT_TYPE_MUSIC).build(), true)
            .setHandleAudioBecomingNoisy(true)
            .setWakeMode(C.WAKE_MODE_NETWORK)
            // Whole songs ahead for gaps in the mobile network, and enough behind to repeat a passage without loading it again.
            .setLoadControl(
                DefaultLoadControl.Builder().setBufferDurationsMs(60_000, 600_000, 1_000, 2_000).setBackBuffer(120_000, true).build(),
            ).build()
        loop = PassageLoop(player, ::refresh)
        player.addListener(object : Player.Listener {
            private var song: String? = null
            override fun onMediaItemTransition(item: MediaItem?, reason: Int) {
                // Another recording of the same song keeps the passage.
                val key = item?.mediaId
                if (key != song && loop.loop != null) loop.set(null)
                song = key
                refresh()
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                remember()
                handler.removeCallbacks(rememberOften)
                if (isPlaying) handler.postDelayed(rememberOften, REMEMBER_MS)
            }
        })
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        session = MediaLibrarySession.Builder(this, player, Callback()).setSessionActivity(open).build()
        scope.launch { library.marks.drop(1).collect { refresh() } }
        scope.launch {
            library.signedIn.collect { yes ->
                if (!yes && !library.expired.value) {
                    player.stop()
                    player.clearMediaItems()
                }
                session.notifyChildrenChanged(ROOT, 0, null)
            }
        }
    }

    private val rememberOften = object : Runnable {
        override fun run() {
            remember()
            handler.postDelayed(this, REMEMBER_MS)
        }
    }

    private fun remember() {
        player.currentMediaItem?.let { library.lastTrack = it.mediaId to player.currentPosition }
    }

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo) = session

    override fun onTaskRemoved(rootIntent: Intent?) {
        if (!player.playWhenReady || player.mediaItemCount == 0) stopSelf()
    }

    override fun onDestroy() {
        remember()
        handler.removeCallbacks(rememberOften)
        scope.cancel()
        session.release()
        player.release()
        super.onDestroy()
    }

    // --- buttons and what is shown ---

    private fun button(icon: Int, name: String, command: SessionCommand, slot: Int = CommandButton.SLOT_OVERFLOW) =
        CommandButton.Builder(CommandButton.ICON_UNDEFINED).setCustomIconResId(icon).setDisplayName(name).setSessionCommand(command).setSlots(slot).build()

    /** Buttons and second line follow the song, the recording and the passage. */
    private fun refresh() {
        val track = current
        val buttons = mutableListOf<CommandButton>()
        if (track != null) {
            if (track.recordings.size > 1) {
                buttons += button(R.drawable.ic_recording, getString(R.string.recording_next, recordingName(next(track), track.recordings)), Commands.RECORDING)
            }
            val l = loop.loop
            buttons += when {
                l == null -> button(R.drawable.ic_mark_start, getString(R.string.start_here), Commands.PASSAGE)
                l.endMs == null -> button(R.drawable.ic_mark_end, getString(R.string.end_here), Commands.PASSAGE)
                else -> button(R.drawable.ic_mark_off, getString(R.string.stop_repeating), Commands.PASSAGE)
            }
            if (library.marksOf(track).isNotEmpty()) {
                val mark = nextMark(track)
                buttons += button(
                    if (l?.mark == null) R.drawable.ic_loop_off else R.drawable.ic_loop_on,
                    if (mark == null) getString(R.string.stop_repeating) else getString(R.string.passage_next, mark.name), Commands.SAVED_PASSAGE,
                )
            }
        }
        session.setMediaButtonPreferences(buttons)
        session.setSessionExtras(Commands.toBundle(loop.loop))
        val item = player.currentMediaItem ?: return
        val updated = item(track ?: return, playing = true)
        if (updated.mediaMetadata != item.mediaMetadata) player.replaceMediaItem(player.currentMediaItemIndex, item.buildUpon().setMediaMetadata(updated.mediaMetadata).build())
    }

    private fun next(track: Track): Recording = track.recordings.run { get((indexOf(library.chosen(track)) + 1) % size) }

    private fun nextMark(track: Track): Mark? {
        val marks = library.marksOf(track)
        val now = marks.indexOfFirst { it.id == loop.loop?.mark?.id }
        return marks.getOrNull(now + 1)
    }

    /** playing: the second line then also says which recording and passage it is, the only text that Android Auto shows beside the title. */
    private fun item(track: Track, playing: Boolean = false): MediaItem {
        val recording = library.chosen(track)
        val l = loop.loop
        val state = if (!playing) emptyList() else listOfNotNull(
            if (l?.endMs != null) "↻ " + (l.mark?.name ?: getString(R.string.passage)) else if (l != null) getString(R.string.start_here) + " ✓" else null,
            if (track.recordings.size > 1) recordingName(recording, track.recordings) else null,
        )
        return MediaItem.Builder().setMediaId(track.mediaId).setUri(Uri.fromParts(SCHEME, recording.path, null))
            .setMediaMetadata(
                MediaMetadata.Builder().setTitle(track.title)
                    .setArtist((state + listOf(track.singer, track.artist)).filter { it != "" }.joinToString(" · "))
                    .setAlbumTitle(track.setlistName).setIsBrowsable(false).setIsPlayable(true)
                    .setMediaType(MediaMetadata.MEDIA_TYPE_MUSIC).build(),
            ).build()
    }

    private fun switchTo(track: Track, recording: Recording) {
        if (recording.id == library.chosen(track).id) return
        library.choose(track, recording)
        val index = player.currentMediaItemIndex
        val position = player.currentPosition
        player.replaceMediaItem(index, item(track, playing = true))
        player.seekTo(index, position)
        player.prepare()
        refresh()
    }

    // --- what Android Auto and the app ask for ---

    private inner class Callback : MediaLibrarySession.Callback {
        override fun onConnect(session: MediaSession, controller: MediaSession.ControllerInfo): MediaSession.ConnectionResult {
            val commands = MediaSession.ConnectionResult.DEFAULT_SESSION_AND_LIBRARY_COMMANDS.buildUpon()
            Commands.all.forEach(commands::add)
            return MediaSession.ConnectionResult.AcceptedResultBuilder(session).setAvailableSessionCommands(commands.build()).build()
        }

        override fun onCustomCommand(
            session: MediaSession, controller: MediaSession.ControllerInfo, command: SessionCommand, args: Bundle,
        ): ListenableFuture<SessionResult> {
            val track = current ?: return Futures.immediateFuture(SessionResult(SessionError.ERROR_INVALID_STATE))
            when (command.customAction) {
                Commands.RECORDING.customAction ->
                    switchTo(track, args.getString(Commands.RECORDING_ID)?.let { id -> track.recordings.find { it.id == id } } ?: next(track))
                Commands.PASSAGE.customAction -> {
                    val now = player.currentPosition
                    val l = loop.loop
                    when {
                        l == null -> loop.set(setStart(null, now))
                        // Tapped twice right away: a passage that short is none, wait for the end.
                        l.endMs == null -> setEnd(l, now, player.duration)?.let { loop.set(it, jump = true) } ?: loop.set(setStart(null, now))
                        else -> loop.set(null)
                    }
                }
                Commands.SAVED_PASSAGE.customAction ->
                    nextMark(track).let { m -> loop.set(m?.let { Loop(it.startMs, it.endMs, it) }, jump = true) }
                Commands.SET_LOOP.customAction -> loop.set(Commands.loop(args, library.marksOf(track)), Commands.jump(args))
                else -> return Futures.immediateFuture(SessionResult(SessionError.ERROR_NOT_SUPPORTED))
            }
            return Futures.immediateFuture(SessionResult(SessionResult.RESULT_SUCCESS))
        }

        override fun onGetLibraryRoot(session: MediaLibrarySession, browser: MediaSession.ControllerInfo, params: LibraryParams?) =
            Futures.immediateFuture(LibraryResult.ofItem(folder(ROOT, getString(R.string.app_name)), params))

        override fun onGetItem(session: MediaLibrarySession, browser: MediaSession.ControllerInfo, mediaId: String) = scope.future {
            answer { library.find(mediaId)?.let { (s, i) -> s.tracks.getOrNull(i) }?.let { LibraryResult.ofItem(item(it), null) } }
        }

        override fun onGetChildren(
            session: MediaLibrarySession, browser: MediaSession.ControllerInfo, parentId: String, page: Int, pageSize: Int, params: LibraryParams?,
        ) = scope.future {
            answer {
                val all = children(parentId) ?: return@answer null
                val from = (page.toLong() * pageSize).coerceAtMost(all.size.toLong()).toInt()
                LibraryResult.ofItemList(all.subList(from, (from.toLong() + pageSize).coerceAtMost(all.size.toLong()).toInt()), params)
            }
        }

        override fun onAddMediaItems(session: MediaSession, controller: MediaSession.ControllerInfo, items: List<MediaItem>) = scope.future {
            items.mapNotNull { m -> library.find(m.mediaId)?.let { (s, i) -> s.tracks.getOrNull(i) }?.also { tracks[it.mediaId] = it }?.let(::item) }
        }

        /** One song was chosen: the whole setlist plays, beginning there. */
        override fun onSetMediaItems(
            session: MediaSession, controller: MediaSession.ControllerInfo, items: List<MediaItem>, startIndex: Int, startPositionMs: Long,
        ): ListenableFuture<MediaItemsWithStartPosition> =
            if (items.size == 1) scope.future { queue(items[0].mediaId, startPositionMs) }
            else super.onSetMediaItems(session, controller, items, startIndex, startPositionMs)

        override fun onPlaybackResumption(session: MediaSession, controller: MediaSession.ControllerInfo, isForPlayback: Boolean) = scope.future {
            val (id, position) = library.lastTrack ?: throw UnsupportedOperationException()
            queue(id, position)
        }
    }

    private suspend fun queue(mediaId: String, position: Long): MediaItemsWithStartPosition {
        val (setlist, index) = library.find(mediaId) ?: throw IllegalArgumentException(mediaId)
        loop.set(null)
        tracks.clear()
        setlist.tracks.associateByTo(tracks) { it.mediaId }
        scope.launch { library.refreshMarks(setlist.info.band) }
        return MediaItemsWithStartPosition(setlist.tracks.map { item(it) }, index, position)
    }

    /** Bands (if there are several) and the exercises of the user, setlists, songs; null = unknown. */
    private suspend fun children(parent: String): List<MediaItem>? {
        val bands = library.bands()
        val part = parent.split('|')
        val band = if (parent == ROOT) bands.singleOrNull() else bands.find { it.id == part.getOrNull(1) }
        return when {
            parent == ROOT && band == null -> bands.map {
                // The exercises are a single list: it opens without a step in between.
                folder(if (it.own) "$SETLIST|${it.id}|${Band.EXERCISES}" else "$BAND|${it.id}", it.name)
            }
            band == null -> null
            parent == ROOT || part[0] == BAND -> library.setlists(band).map { folder("$SETLIST|${band.id}|${it.id}", it.name, it.dateText()) }
            part[0] == SETLIST && part.size == 3 -> library.setlist(band, part[2]).tracks.map { item(it) }
            else -> null
        }
    }

    private fun folder(id: String, name: String, line2: String? = null) = MediaItem.Builder().setMediaId(id).setMediaMetadata(
        MediaMetadata.Builder().setTitle(name).setSubtitle(line2).setIsBrowsable(true).setIsPlayable(false).setMediaType(MediaMetadata.MEDIA_TYPE_FOLDER_PLAYLISTS).build(),
    ).build()

    private suspend fun <T : Any> answer(f: suspend () -> LibraryResult<T>?): LibraryResult<T> = try {
        f() ?: LibraryResult.ofError(SessionError.ERROR_BAD_VALUE)
    } catch (_: SignedOut) {
        LibraryResult.ofError(SessionError(SessionError.ERROR_SESSION_AUTHENTICATION_EXPIRED, getString(R.string.session_expired)))
    } catch (_: IOException) {
        LibraryResult.ofError(SessionError(SessionError.ERROR_IO, getString(R.string.no_connection)))
    }

    private companion object {
        const val SCHEME = "setlist"
        const val ROOT = "root"
        const val BAND = "band"
        const val SETLIST = "setlist"
        const val REMEMBER_MS = 5_000L
    }
}
