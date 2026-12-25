package io.github.seeage.setlistmanager

import androidx.media3.common.C
import androidx.media3.common.Player
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.PlayerMessage

/** Repeats a passage of the current song. The player jumps back exactly at the end, also with the screen off. */
class PassageLoop(private val player: ExoPlayer, private val changed: () -> Unit) : Player.Listener {
    var loop: Loop? = null
        private set
    private var message: PlayerMessage? = null

    init { player.addListener(this) }

    /** jump = go to the start now. */
    fun set(value: Loop?, jump: Boolean = false) {
        loop = value
        arm()
        if (value != null && jump) player.seekTo(value.startMs)
        changed()
    }

    private fun arm() {
        message?.cancel()
        message = null
        val end = loop?.endMs ?: return
        val duration = player.duration
        // At the very end the next song would start first.
        val at = if (duration == C.TIME_UNSET) end else end.coerceAtMost(duration - LAST_MS)
        message = player.createMessage { _, _ -> back() }
            .setLooper(player.applicationLooper)
            .setPosition(player.currentMediaItemIndex, at)
            .setDeleteAfterDelivery(false)
            .send()
    }

    private fun back() {
        loop?.takeIf { it.endMs != null }?.let { player.seekTo(it.startMs) }
    }

    override fun onEvents(player: Player, events: Player.Events) {
        // The length is known now, or another recording of the song is another item for the player.
        if (events.containsAny(Player.EVENT_TIMELINE_CHANGED, Player.EVENT_MEDIA_ITEM_TRANSITION) && loop != null) arm()
    }

    override fun onPositionDiscontinuity(old: Player.PositionInfo, new: Player.PositionInfo, reason: Int) {
        val end = loop?.endMs ?: return
        if (reason == Player.DISCONTINUITY_REASON_SEEK && old.mediaItemIndex == new.mediaItemIndex && new.positionMs >= end) back()
    }

    private companion object {
        const val LAST_MS = 100L
    }
}
