package io.github.seeage.setlistmanager

import android.Manifest
import android.content.ComponentName
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color
import androidx.media3.session.MediaController
import androidx.media3.session.SessionToken
import com.google.common.util.concurrent.ListenableFuture
import com.google.common.util.concurrent.MoreExecutors

class MainActivity : ComponentActivity() {
    private var connecting: ListenableFuture<MediaController>? = null
    private val player = mutableStateOf<PlayerState?>(null)
    private val askNotifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        // For the player in the notifications and on the lock screen.
        if (Build.VERSION.SDK_INT >= 33 && savedInstanceState == null) askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
        setContent { AppTheme { Screens(library, player.value) } }
    }

    override fun onStart() {
        super.onStart()
        val state = PlayerState(library)
        val future = MediaController.Builder(this, SessionToken(this, ComponentName(this, PlaybackService::class.java))).setListener(state).buildAsync()
        connecting = future
        future.addListener({
            if (future.isCancelled || connecting !== future) return@addListener
            state.connect(future.get())
            player.value = state
        }, MoreExecutors.directExecutor())
    }

    override fun onStop() {
        player.value = null
        connecting?.let(MediaController::releaseFuture)
        connecting = null
        super.onStop()
    }
}

/** Colors of the web app (ui/css/app.css, Practice). */
@Composable
fun AppTheme(content: @Composable () -> Unit) = MaterialTheme(
    if (isSystemInDarkTheme()) darkColorScheme(primary = Color(0xff4fd1b5), onPrimary = Color(0xff00382c), secondaryContainer = Color(0xff1f4a40), onSecondaryContainer = Color(0xffd5f2ea))
    else lightColorScheme(background = Color(0xfffafbfc), surface = Color(0xfffafbfc), primary = Color(0xff138a78), secondaryContainer = Color(0xffdcf2ee), onSecondaryContainer = Color(0xff0c5a4e)),
    content = content,
)

/** Sign-in, list of setlists, one setlist, player. */
@Composable
fun Screens(library: Library, player: PlayerState?) {
    val signedIn by library.signedIn.collectAsState()
    var bandId by rememberSaveable { mutableStateOf<String?>(null) }
    var setlistId by rememberSaveable { mutableStateOf<String?>(null) }
    var showPlayer by rememberSaveable { mutableStateOf(false) }
    if (!signedIn) {
        SignInScreen(library)
        return
    }
    val playing = player?.track
    BackHandler(showPlayer || setlistId != null) { if (showPlayer) showPlayer = false else setlistId = null }
    when {
        showPlayer && playing != null -> PlayerScreen(library, player, playing) { showPlayer = false }
        setlistId != null -> SetlistScreen(library, player, bandId!!, setlistId!!, { setlistId = null }) { showPlayer = true }
        else -> SetlistsScreen(library, player, { bandId = it.band.id; setlistId = it.id }) { showPlayer = true }
    }
}
