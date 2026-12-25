package io.github.seeage.setlistmanager

import android.app.Application
import android.content.Context

class App : Application() {
    val library by lazy { Library(this) }
}

val Context.library get() = (applicationContext as App).library

/** Name of a recording among the others of the song: "Transposed", with label or file name if there are several of the kind. */
fun Context.recordingName(r: Recording, all: List<Recording>): String {
    val kind = when (r.kind) {
        "", "original" -> getString(R.string.original)
        "transposed" -> getString(R.string.transposed)
        "live" -> getString(R.string.live)
        "karaoke" -> getString(R.string.karaoke)
        "voice" -> getString(R.string.voice)
        else -> r.kind
    }
    return when {
        r.label != "" -> "$kind · ${r.label}"
        r.name != "" && all.count { it.kind == r.kind } > 1 -> "$kind · ${r.name}"
        else -> kind
    }
}
