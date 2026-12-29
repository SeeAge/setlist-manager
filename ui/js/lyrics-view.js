// Shows lyrics in the stored format (see internal/richtext): used by the stage view and the editor.
// Sizes are in pt relative to an A4 page width (CSS variable --pt), so the text is scaled to the
// screen width like the PDF viewer of the MAUI app did. Voice colors come from the settings
// (applyVoiceColors), the CSS only has voice 1/2 as fallback.

/** Puts stored lyrics HTML (cleaned by the server) into el and applies sizes and colors. */
export function renderLyrics(el, html) {
    el.innerHTML = html;
    applyFormat(el);
}

/** White or nearly white, so not readable on a white page. */
const isWhite = color => /^#([d-f][0-9a-f]){3}$/i.test(color);

/** Applies data-size, data-color and the image width data-w as inline styles (CSS cannot read them as values). */
export function applyFormat(root) {
    for (const el of root.querySelectorAll('[data-size]')) {
        const size = Number(el.dataset.size);
        el.style.fontSize = size > 0 ? `calc(var(--pt) * ${size})` : '';
    }
    for (const el of root.querySelectorAll('[data-color]')) {
        const color = /^#[0-9a-f]{6}$/i.test(el.dataset.color) ? el.dataset.color : '';
        // White text turns black on a white page (.lyrics-doc.white sets --ink).
        el.style.color = isWhite(color) ? `var(--ink, ${color})` : color;
    }
    for (const el of root.querySelectorAll('img[data-w]')) {
        const width = Number(el.dataset.w);
        el.style.width = width > 0 ? `calc(var(--pt) * ${width})` : '';
    }
}

/** The color of every voice key (data-voice) from the settings: voices and persons ("p<id>"). */
export function voiceColors(colors) {
    const map = { '1': '#ffffff', '2': '#00ffff' };
    for (const v of colors?.voices || []) map[v.key] = v.color;
    for (const p of colors?.persons || []) if (p.color) map['p' + p.id] = p.color;
    map.bg = map['2'];
    return map;
}

/** Puts the configured voice colors into a style element (the CSS has only voice 1/2 as fallback). */
export function applyVoiceColors(colors) {
    const map = voiceColors(colors);
    let style = document.getElementById('sv-voice-colors');
    if (!style) {
        style = document.createElement('style');
        style.id = 'sv-voice-colors';
        document.head.append(style);
    }
    style.textContent = Object.entries(map)
        .filter(([k, c]) => /^[a-z0-9]+$/.test(k) && /^#[0-9a-f]{6}$/i.test(c))
        .map(([k, c]) => `.lyrics-doc [data-voice="${k}"] { color: ${c}; }`).join('\n');
}
