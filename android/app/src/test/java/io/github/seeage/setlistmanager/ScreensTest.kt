package io.github.seeage.setlistmanager

import android.graphics.Bitmap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import org.junit.After
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

/** Sign-in and the way to a setlist. With SV_SCREENSHOTS=folder the screens are saved as pictures. */
@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [36], qualifiers = "de-w390dp-h844dp-xhdpi")
class ScreensTest {
    @get:Rule val ui = createAndroidComposeRule<androidx.activity.ComponentActivity>()
    private val server = FakeServer()

    @After
    fun stop() = server.stop()

    private fun shoot(name: String) {
        val folder = System.getenv("SV_SCREENSHOTS") ?: return
        File(folder, "$name.png").outputStream().use { ui.onRoot().captureToImage().asAndroidBitmap().compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun waitFor(text: String) = ui.waitUntil(10_000) { ui.onAllNodes(androidx.compose.ui.test.hasText(text)).fetchSemanticsNodes().isNotEmpty() }

    @Test
    fun `sign in, open a setlist, save it offline`() {
        val library = ui.activity.library
        ui.setContent { AppTheme { Screens(library, null) } }
        ui.onNodeWithText("Adresse des Servers").performTextInput(server.address)
        ui.onNodeWithText("Benutzername").performTextInput("tim")
        ui.onNodeWithText("Passwort").performTextInput("pw")
        shoot("sign-in")
        ui.onNodeWithText("Anmelden").performClick()
        waitFor("Summer party")
        shoot("setlists")
        ui.onNodeWithText("Summer party").performClick()
        waitFor("Black Velvet")
        ui.onNodeWithText("Offline speichern").performClick()
        waitFor("✓ Offline gespeichert")
        shoot("setlist")
    }

    @Test
    fun `the exercises are above the setlists`() {
        server.exercises = true
        val library = ui.activity.library
        kotlinx.coroutines.runBlocking { library.signIn(server.address, "tim", "pw") }
        ui.setContent { AppTheme { Screens(library, null) } }
        waitFor("Meine Übungen")
        ui.onNodeWithText("First Band").assertExists()
        shoot("exercises")
        ui.onNodeWithText("Einsingen").performClick()
        waitFor("Lip trill")
        ui.onNodeWithText("Offline speichern").performClick()
        waitFor("✓ Offline gespeichert")
    }

    @Test
    fun `the player shows recordings, passages and lyrics`() {
        val library = ui.activity.library
        kotlinx.coroutines.runBlocking {
            library.signIn(server.address, "tim", "pw")
            library.refreshMarks(ModelTest.BAND)
        }
        val track = parseSetlist(ModelTest.SETLIST, ModelTest.BAND).tracks[1]
        val state = PlayerState(library)
        ui.setContent { AppTheme { PlayerScreen(library, state, track) { } } }
        waitFor("Zweitstimme")
        ui.onNodeWithText("↻ Chorus").assertExists()
        ui.onNodeWithText("Transponiert").assertExists()
        waitFor("First line\nSecond voice\n")
        shoot("player")
        ui.onNodeWithText("First line\nSecond voice\n").performScrollTo()
    }
}
