package io.github.seeage.setlistmanager

import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.io.IOException

private const val NUDGE_MS = 500L

/** What went wrong, for the screen. */
fun Context.explain(e: Exception): String = when (e) {
    is SignedOut -> getString(R.string.session_expired)
    is Refused -> e.text.ifEmpty { getString(R.string.server_error, e.status) }
    is NotAServer -> getString(R.string.not_a_server)
    is IllegalArgumentException -> getString(R.string.bad_address)
    else -> getString(R.string.no_connection)
}

@Composable
fun SignInScreen(library: Library) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val expired by library.expired.collectAsState()
    var server by rememberSaveable { mutableStateOf(library.server) }
    var user by rememberSaveable { mutableStateOf(library.user) }
    var password by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    Surface(Modifier.fillMaxSize()) {
        Column(
            Modifier.safeDrawingPadding().verticalScroll(rememberScrollState()).padding(24.dp).widthIn(max = 480.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Text(stringResource(R.string.app_name), style = MaterialTheme.typography.headlineMedium)
            if (expired && error == "") Text(stringResource(R.string.session_expired))
            OutlinedTextField(
                server, { server = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.server)) },
                supportingText = { Text(stringResource(R.string.server_hint)) }, singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
            )
            OutlinedTextField(
                user, { user = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.user)) }, singleLine = true,
                keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
            )
            OutlinedTextField(
                password, { password = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.password)) }, singleLine = true,
                visualTransformation = PasswordVisualTransformation(), keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
            )
            if (error != "") Text(error, color = MaterialTheme.colorScheme.error)
            Button(
                {
                    busy = true
                    error = ""
                    scope.launch {
                        try { library.signIn(server, user.trim(), password) } catch (e: IOException) { error = context.explain(e) } catch (e: IllegalArgumentException) { error = context.explain(e) }
                        busy = false
                    }
                },
                enabled = !busy && server.isNotBlank() && user.isNotBlank() && password != "",
            ) { Text(stringResource(R.string.sign_in)) }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Page(title: String, back: (() -> Unit)?, actions: @Composable RowScope.() -> Unit = {}, bottom: @Composable () -> Unit = {}, content: @Composable (PaddingValues) -> Unit) = Scaffold(
    topBar = {
        TopAppBar(
            { Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis) }, actions = actions,
            navigationIcon = { if (back != null) IconButton(back) { Icon(painterResource(R.drawable.ic_back), stringResource(R.string.back)) } },
        )
    },
    bottomBar = bottom, content = content,
)

/** The song that plays, under the lists. */
@Composable
private fun MiniPlayer(player: PlayerState?, open: () -> Unit) {
    val track = player?.track ?: return
    Surface(color = MaterialTheme.colorScheme.secondaryContainer, contentColor = MaterialTheme.colorScheme.onSecondaryContainer) {
        Row(Modifier.fillMaxWidth().clickable(onClick = open).navigationBarsPadding().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(track.title, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(track.setlistName, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            PlayButton(player)
        }
    }
}

@Composable
private fun PlayButton(player: PlayerState) = IconButton(player::toggle) {
    Icon(painterResource(if (player.isPlaying) R.drawable.ic_pause else R.drawable.ic_play), stringResource(if (player.isPlaying) R.string.pause else R.string.play))
}

@Composable
fun SetlistsScreen(library: Library, player: PlayerState?, open: (SetlistInfo) -> Unit, openPlayer: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var lists by remember { mutableStateOf<List<Pair<Band, List<SetlistInfo>>>?>(null) }
    var error by remember { mutableStateOf("") }
    var leaving by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        // The exercises on top, above the long lists.
        try { lists = library.bands().sortedBy { !it.own }.map { it to library.setlists(it) } } catch (e: IOException) { error = context.explain(e) }
    }
    Page(stringResource(R.string.setlists), null, { TextButton({ leaving = true }) { Text(stringResource(R.string.sign_out)) } }, { MiniPlayer(player, openPlayer) }) { padding ->
        Column(Modifier.padding(padding)) {
            UpdateCard(library) // not in the list: scrolling away would stop the download
            LazyColumn(Modifier.fillMaxSize()) {
                if (error != "") item { Text(error, Modifier.padding(16.dp), color = MaterialTheme.colorScheme.error) }
                if (lists?.all { it.second.isEmpty() } == true) item { Text(stringResource(R.string.no_setlists), Modifier.padding(16.dp)) }
                for ((band, setlists) in lists.orEmpty()) {
                    if (lists!!.size > 1 && setlists.isNotEmpty()) item { Heading(if (band.own) stringResource(R.string.my_exercises) else band.name) }
                    items(setlists) { s ->
                        Column(Modifier.fillMaxWidth().clickable { open(s) }.padding(16.dp, 12.dp)) {
                            Text(s.name)
                            s.dateText()?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        }
                        HorizontalDivider()
                    }
                }
            }
        }
    }
    if (leaving) Question(stringResource(R.string.sign_out_question), stringResource(R.string.sign_out), { leaving = false }) { scope.launch { library.signOut() } }
}

@Composable
private fun Heading(text: String) = Text(text, Modifier.padding(16.dp, 16.dp, 16.dp, 4.dp), color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.titleSmall)

@Composable
private fun Question(text: String, yes: String, close: () -> Unit, confirmed: () -> Unit) = AlertDialog(
    close, { TextButton({ close(); confirmed() }) { Text(yes) } }, dismissButton = { TextButton(close) { Text(stringResource(R.string.cancel)) } }, text = { Text(text) },
)

@Composable
fun SetlistScreen(library: Library, player: PlayerState?, bandId: String, id: String, back: () -> Unit, openPlayer: () -> Unit) {
    val context = LocalContext.current
    var setlist by remember(id) { mutableStateOf<Setlist?>(null) }
    var error by remember(id) { mutableStateOf("") }
    LaunchedEffect(bandId, id) {
        try { library.bands().find { it.id == bandId }?.let { setlist = library.setlist(it, id) } } catch (e: IOException) { error = context.explain(e) }
    }
    Page(setlist?.info?.name.orEmpty(), back, bottom = { MiniPlayer(player, openPlayer) }) { padding ->
        LazyColumn(Modifier.fillMaxSize(), contentPadding = padding) {
            if (error != "") item { Text(error, Modifier.padding(16.dp), color = MaterialTheme.colorScheme.error) }
            val s = setlist ?: return@LazyColumn
            if (s.tracks.isEmpty()) item { Text(stringResource(R.string.no_songs), Modifier.padding(16.dp)) }
            else item { OfflineRow(library, s) }
            s.tracks.forEachIndexed { i, t ->
                if (t.section != "" && t.section != s.tracks.getOrNull(i - 1)?.section) item { Heading(t.section) }
                item {
                    val current = player?.track?.mediaId == t.mediaId
                    Row(
                        Modifier.fillMaxWidth().background(if (current) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent)
                            .clickable(enabled = player != null) { if (!current) player!!.play(t); openPlayer() }.padding(16.dp, 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(t.title, Modifier.weight(1f), fontWeight = if (current) FontWeight.Bold else null)
                        Text(t.singer, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    HorizontalDivider()
                }
            }
        }
    }
}

@Composable
private fun OfflineRow(library: Library, setlist: Setlist) {
    val downloads by library.downloads.collectAsState()
    val d = downloads[Library.key(setlist.info)]
    Row(Modifier.padding(16.dp, 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        when {
            d != null && !d.failed -> Text(stringResource(R.string.saving, d.done, d.total))
            d == null && remember(setlist, downloads) { library.isSaved(setlist) } -> Text(stringResource(R.string.saved_offline))
            else -> {
                OutlinedButton({ library.saveOffline(setlist) }) { Text(stringResource(R.string.save_offline)) }
                if (d != null) Text(stringResource(R.string.save_failed), color = MaterialTheme.colorScheme.error)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PlayerScreen(library: Library, player: PlayerState, track: Track, back: () -> Unit) {
    val context = LocalContext.current
    var position by remember { mutableLongStateOf(player.position) }
    var duration by remember { mutableLongStateOf(player.duration) }
    var dragging by remember { mutableStateOf<Float?>(null) }
    LaunchedEffect(player) {
        while (true) {
            position = player.position
            duration = player.duration
            delay(200)
        }
    }
    Page(track.setlistName, back) { padding ->
        Column(Modifier.padding(padding).verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(track.title, style = MaterialTheme.typography.headlineSmall)
            Text(listOf(track.singer, track.artist, track.section).filter { it != "" }.joinToString(" · "), color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (track.recordings.size > 1) FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (r in track.recordings) FilterChip(r.id == player.recording?.id, { player.choose(r) }, { Text(context.recordingName(r, track.recordings)) })
            }
            if (player.failed) Text(stringResource(R.string.playback_failed), color = MaterialTheme.colorScheme.error)
            val positionName = stringResource(R.string.position)
            Slider(
                dragging ?: position.toFloat(), { dragging = it }, Modifier.semantics { contentDescription = positionName },
                valueRange = 0f..duration.coerceAtLeast(1).toFloat(),
                onValueChangeFinished = { dragging?.let { player.seek(it.toLong()); position = it.toLong() }; dragging = null },
            )
            PassageBar(player.loop, duration)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text(formatTime(dragging?.toLong() ?: position))
                Text(formatTime(duration))
            }
            Row(Modifier.align(Alignment.CenterHorizontally), horizontalArrangement = Arrangement.spacedBy(24.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton(player::previous, Modifier.size(56.dp)) { Icon(painterResource(R.drawable.ic_prev), stringResource(R.string.previous), Modifier.size(32.dp)) }
                FilledIconButton(player::toggle, Modifier.size(72.dp)) {
                    Icon(painterResource(if (player.isPlaying) R.drawable.ic_pause else R.drawable.ic_play), stringResource(if (player.isPlaying) R.string.pause else R.string.play), Modifier.size(40.dp))
                }
                IconButton(player::next, Modifier.size(56.dp)) { Icon(painterResource(R.drawable.ic_next), stringResource(R.string.next), Modifier.size(32.dp)) }
            }
            HorizontalDivider()
            Passages(library, player, track, duration)
            HorizontalDivider()
            Lyrics(library, track)
        }
    }
}

/** Where the passage is, under the slider. */
@Composable
private fun PassageBar(loop: Loop?, duration: Long) = BoxWithConstraints(Modifier.fillMaxWidth().height(4.dp)) {
    val end = loop?.endMs
    if (end != null && duration > 0) Box(
        Modifier.offset(x = maxWidth * (loop.startMs.toFloat() / duration).coerceIn(0f, 1f)).width((maxWidth * ((end - loop.startMs).toFloat() / duration).coerceIn(0f, 1f)).coerceAtLeast(3.dp))
            .height(4.dp).clip(RoundedCornerShape(2.dp)).background(MaterialTheme.colorScheme.primary),
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Passages(library: Library, player: PlayerState, track: Track, duration: Long) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val all by library.marks.collectAsState()
    val marks = remember(all, track) { library.marksOf(track) }
    val loop = player.loop
    val word = stringResource(R.string.passage)
    var name by remember(track.mediaId, loop?.mark?.id, loop?.endMs == null) { mutableStateOf(loop?.mark?.name ?: nextPassageName(marks, word)) }
    var error by remember(track.mediaId) { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<Mark?>(null) }
    fun change(f: suspend () -> Unit) {
        busy = true
        error = ""
        scope.launch {
            try { f() } catch (e: IOException) { error = if (e is Offline) context.getString(R.string.save_needs_connection) else context.explain(e) }
            busy = false
        }
    }
    if (marks.isNotEmpty()) FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        for (m in marks) {
            val on = m.id == loop?.mark?.id
            FilterChip(on, { player.repeat(if (on) null else Loop(m.startMs, m.endMs, m), jump = !on) }, { Text("↻ ${m.name}") })
        }
    }
    val start = stringResource(R.string.start_here)
    val end = stringResource(R.string.end_here)
    Edge(start, loop?.startMs, { player.repeat(setStart(loop, player.position)) }) { by ->
        if (loop != null) setStart(loop, loop.startMs + by).let { if (it.endMs != null || loop.endMs == null) player.repeat(it) }
    }
    Edge(end, loop?.endMs, { setEnd(loop, player.position, duration)?.let { player.repeat(it, jump = true) } }) { by ->
        loop?.endMs?.let { e -> setEnd(loop, e + by, duration) }?.let { player.repeat(it) }
    }
    if (loop?.endMs == null) Text(stringResource(if (loop == null) R.string.passage_hint else R.string.passage_hint_end), color = MaterialTheme.colorScheme.onSurfaceVariant)
    else {
        if (track.songId != 0L) Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(name, { name = it.take(40) }, Modifier.weight(1f), label = { Text(stringResource(R.string.passage_name)) }, singleLine = true)
            Button({
                change {
                    val m = library.saveMark(track, loop, name.trim().ifEmpty { nextPassageName(marks, word) })
                    if (player.track?.mediaId == track.mediaId) player.repeat(Loop(m.startMs, m.endMs, m))
                }
            }, enabled = !busy) { Text(stringResource(R.string.save)) }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton({ player.repeat(null) }) { Text(stringResource(R.string.stop_repeating)) }
            loop.mark?.let { m -> TextButton({ deleting = m }, enabled = !busy) { Text(stringResource(R.string.delete), color = MaterialTheme.colorScheme.error) } }
        }
    }
    if (error != "") Text(error, color = MaterialTheme.colorScheme.error)
    deleting?.let { m ->
        Question(stringResource(R.string.delete_passage, m.name), stringResource(R.string.delete), { deleting = null }) {
            change {
                library.deleteMark(track.band, m)
                if (player.loop?.mark?.id == m.id || player.loop?.mark == null) player.repeat(null)
            }
        }
    }
}

/** One end of the passage: set it at the current position, or move it by half a second. */
@Composable
private fun Edge(name: String, ms: Long?, set: () -> Unit, move: (Long) -> Unit) = Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
    val earlier = stringResource(R.string.earlier, name)
    val later = stringResource(R.string.later, name)
    FilledTonalButton(set, Modifier.width(150.dp)) { Text(name) }
    OutlinedButton({ move(-NUDGE_MS) }, Modifier.semantics { contentDescription = earlier }, enabled = ms != null) { Text("−") }
    Text(if (ms == null) "–" else formatTenths(ms), Modifier.widthIn(min = 56.dp), textAlign = TextAlign.Center)
    OutlinedButton({ move(NUDGE_MS) }, Modifier.semantics { contentDescription = later }, enabled = ms != null) { Text("+") }
}

@Composable
private fun Lyrics(library: Library, track: Track) {
    var text by remember(track.mediaId) { mutableStateOf<AnnotatedString?>(null) }
    var loaded by remember(track.mediaId) { mutableStateOf(false) }
    LaunchedEffect(track.mediaId) {
        text = try { library.lyrics(track)?.let { lyricsText(it, library.voiceColors(track.band)) } } catch (_: IOException) { null }
        loaded = true
    }
    if (!loaded) return
    val lines = text
    // Black like on stage, because the colors of the voices are made for it.
    if (lines != null) Text(lines, Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(Color.Black).padding(16.dp), color = Color.White, fontSize = 18.sp, lineHeight = 26.sp)
    else if (!track.band.own) Text(stringResource(R.string.no_lyrics), color = MaterialTheme.colorScheme.onSurfaceVariant)
}
