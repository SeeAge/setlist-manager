package io.github.seeage.setlistmanager

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withStyle

private val tag = Regex("<(/?)([a-z]+)([^>]*)>")
private val attribute = Regex("data-([a-z]+)=\"([^\"]*)\"")

/** The lyrics as the server stores them (internal/richtext): paragraphs of spans with a voice, a color and a style. */
fun lyricsText(html: String, colors: Map<String, String>): AnnotatedString = buildAnnotatedString {
    var style = SpanStyle()
    fun text(s: String) {
        if (s != "") withStyle(style) { append(unescape(s)) }
    }
    var at = 0
    for (m in tag.findAll(html)) {
        text(html.substring(at, m.range.first))
        at = m.range.last + 1
        val end = m.groupValues[1] != ""
        when (m.groupValues[2]) {
            "br" -> append('\n')
            "p" -> if (end) append('\n')
            "span" -> style = if (end) SpanStyle() else span(attribute.findAll(m.groupValues[3]).associate { it.groupValues[1] to it.groupValues[2] }, colors)
        }
    }
    text(html.substring(at))
}

private fun span(a: Map<String, String>, colors: Map<String, String>): SpanStyle {
    val color = a["color"] ?: colors[a["voice"]]
    return SpanStyle(
        color = color?.removePrefix("#")?.toLongOrNull(16)?.let { Color(0xff000000 or it) } ?: Color.Unspecified,
        fontWeight = if (a["b"] == "1") FontWeight.Bold else null,
        fontStyle = if (a["i"] == "1") FontStyle.Italic else null,
        textDecoration = if (a["u"] == "1") TextDecoration.Underline else null,
        fontFamily = if (a["font"] == "mono") FontFamily.Monospace else null,
    )
}

/** The entities the server writes (html.EscapeString in Go); Android's Html would fold the spaces of chord lines. */
private fun unescape(s: String) =
    s.replace("&lt;", "<").replace("&gt;", ">").replace("&#34;", "\"").replace("&#39;", "'").replace("&amp;", "&")
