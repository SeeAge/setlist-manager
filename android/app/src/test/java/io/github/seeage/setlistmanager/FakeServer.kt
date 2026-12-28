package io.github.seeage.setlistmanager

import android.os.Looper
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.Buffer
import org.json.JSONObject
import org.robolectric.Shadows.shadowOf
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.time.Duration
import java.util.concurrent.CopyOnWriteArrayList

/** Answers like the Go server, for one user. */
class FakeServer {
    val requests = CopyOnWriteArrayList<String>()
    @Volatile var token = "t1"
    @Volatile var marks = """[{"id":7,"songId":3,"name":"Chorus","startMs":1000,"endMs":2000}]"""
    /** The user has exercises. */
    @Volatile var exercises = false
    /** Answer about the app on the server; the default is that of an older server. */
    @Volatile var app = """{"size":0,"changed":0}"""
    private val web = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest) = answer(request)
        }
        start()
    }
    val address = web.url("/").toString()

    fun stop() = web.shutdown()

    private fun json(text: String, status: Int = 200) = MockResponse().setResponseCode(status).setHeader("Content-Type", "application/json").setBody(text)

    private fun answer(r: RecordedRequest): MockResponse {
        val path = r.path!!
        requests += "${r.method} $path"
        if (path == "/api/login") {
            val o = JSONObject(r.body.readUtf8())
            return if (o.getString("password") == "pw") json("{}").setHeader("Set-Cookie", "sv_session=$token; Path=/; HttpOnly") else json("""{"error":"wrong password"}""", 403)
        }
        if (r.getHeader("Cookie") != "sv_session=$token") return json("""{"error":"please sign in"}""", 401)
        val own = if (exercises) """,{"id":"~own","name":"Einsingen","base":"/bands/~own"}""" else ""
        return when {
            path == "/api/bands?own=1" -> json("""[{"id":"first","name":"First Band","base":""}$own]""")
            path == "/bands/~own/api/setlists" -> json("""[{"id":"exercises","name":"Einsingen","uploaded":"0001-01-01T00:00:00Z"}]""")
            path == "/bands/~own/api/setlists/exercises" -> json("""{"id":"exercises","name":"Einsingen","entries":[
                {"songName":"Lip trill","audio":{"url":"/bands/~own/api/media/5","size":10}},{"songName":"Scales","audio":{"url":"/bands/~own/api/media/4","size":10}}]}""")
            path == "/api/android-app" -> json(app)
            path == "/api/android-app/setlist-manager.apk" -> MockResponse().setBody("new app")
            path == "/api/setlists" -> json("""[{"id":"e1","name":"Summer party","uploaded":"2026-01-01"}]""")
            path == "/api/setlists/e1" -> json(ModelTest.SETLIST)
            path == "/api/settings" -> json("""{"voices":[{"key":"2","color":"#00ffff"}]}""")
            path.startsWith("/api/lyrics/") -> json("""{"html":"<p><span>First line</span></p><p><span data-voice=\"2\">Second voice</span></p>"}""")
            path == "/api/practice/marks" && r.method == "GET" -> json(marks)
            path == "/api/practice/marks" -> {
                val m = JSONObject(r.body.readUtf8()).put("id", 8)
                marks = "[$m]"
                json(m.toString(), 201)
            }
            path.startsWith("/api/media/") || path.startsWith("/bands/~own/api/media/") -> MockResponse().setHeader("Content-Type", "audio/wav").setBody(Buffer().write(wav(60)))
            else -> json("""{"error":"not found"}""", 404)
        }
    }

    companion object {
        /** Silence that every player can decode. */
        fun wav(seconds: Int, rate: Int = 8000): ByteArray {
            val size = seconds * rate * 2
            return ByteBuffer.allocate(44 + size).order(ByteOrder.LITTLE_ENDIAN)
                .put("RIFF".toByteArray()).putInt(36 + size).put("WAVEfmt ".toByteArray()).putInt(16).putShort(1).putShort(1)
                .putInt(rate).putInt(rate * 2).putShort(2).putShort(16).put("data".toByteArray()).putInt(size).array()
        }
    }
}

/** Lets the main thread work and the time go on (Robolectric's clock stands still otherwise) until something is true. */
fun until(what: String, seconds: Int = 15, condition: () -> Boolean) {
    val end = System.nanoTime() + seconds * 1_000_000_000L
    while (true) {
        shadowOf(Looper.getMainLooper()).idleFor(Duration.ofMillis(10))
        if (condition()) return
        if (System.nanoTime() > end) throw AssertionError("not reached: $what")
        Thread.sleep(5)
    }
}
