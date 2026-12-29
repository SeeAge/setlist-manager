// Shows lyrics in the stored format (see internal/richtext): used by the stage view and the editor.
// Sizes are in pt relative to an A4 page width (CSS variable --pt), so the text is scaled to the
// screen width like the PDF viewer of the MAUI app did. Voice colors come from the settings
// (applyVoiceColors), the CSS only has voice 1/2 as fallback.

/** Puts stored lyrics HTML (cleaned by the server) into el and applies sizes and colors. */
export function renderLyrics(el, html) {
    el.innerHTML = html;
    applyFormat(el);
}

/**
 * A text color (#rrggbb, chosen for the black page) on a white page: white and nearly white turn black, other colors
 * get darker until they are readable (contrast 4.5:1), dark ones stay.
 */
export function colorOnWhite(color) {
    if (/^#([d-f][0-9a-f]){3}$/i.test(color)) return '#000000';
    const rgb = [1, 3, 5].map(i => parseInt(color.slice(i, i + 2), 16));
    const linear = v => v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4;
    let shade = rgb;
    for (let f = 1; f > 0; f -= 0.02) {
        shade = rgb.map(v => Math.round(v * f));
        const [r, g, b] = shade.map(linear);
        if (1.05 / (0.2126 * r + 0.7152 * g + 0.0722 * b + 0.05) >= 4.5) break;
    }
    return '#' + shade.map(v => v.toString(16).padStart(2, '0')).join('');
}

/** Applies data-size, data-color and the image width data-w as inline styles (CSS cannot read them as values). */
export function applyFormat(root) {
    for (const el of root.querySelectorAll('[data-size]')) {
        const size = Number(el.dataset.size);
        el.style.fontSize = size > 0 ? `calc(var(--pt) * ${size})` : '';
    }
    for (const el of root.querySelectorAll('[data-color]')) {
        const color = /^#[0-9a-f]{6}$/i.test(el.dataset.color) ? el.dataset.color : '';
        el.style.color = color;
        el.style.setProperty('--on-white', color && colorOnWhite(color)); // used by .lyrics-doc.white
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
