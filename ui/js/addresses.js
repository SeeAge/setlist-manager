// Former addresses. The tools used to have German ones (#/buehne, #/texte); bookmarks, home screen links and
// links in messages still lead to them. This has to be the first import of app.js, so that every other module
// only ever sees the current addresses. Pure logic at the top, tested in jstest/addresses.test.mjs.

const TOOLS = {
    buehne: 'vocals', metronom: 'metronome', ueben: 'practice', texte: 'lyrics', noten: 'sheets',
    personen: 'people', druck: 'print', benutzer: 'users', konto: 'account',
};
const PARTS = {
    songs: { neu: 'new', auswahl: 'selection' },
    lyrics: { neu: 'new', farben: 'colors' },
    sheets: { neu: 'new' },
};
const PRINTS = { mischer: 'mixer', licht: 'lights', gross: 'large' };

const renamed = (names, name) => Object.hasOwn(names, name) ? names[name] : name;

/** The address as it is called today: "#/texte/farben" → "#/lyrics/colors"; current ones stay as they are. */
export function currentAddress(hash) {
    const m = /^#\/([^/?]+)([^?]*)(.*)$/.exec(hash);
    if (!m) return hash;
    if (/^#\/songs\/personen\b/.test(hash)) return '#/people';
    const tool = renamed(TOOLS, m[1]);
    const parts = m[2].split('/');
    if (parts[1] && Object.hasOwn(PARTS, tool)) parts[1] = renamed(PARTS[tool], parts[1]);
    if (parts[2] && tool === 'print') parts[2] = renamed(PRINTS, parts[2]);
    return `#/${tool}${parts.join('/')}${m[3].replace(/^\?vorlage=/, '?template=')}`;
}

/** Columns per live view from a copy of the settings on this device, saved when the views had their former names. */
export const currentViews = columns => columns && Object.fromEntries(
    // Sorted, so that a choice under the current name wins.
    Object.entries(columns).sort(([a], [b]) => Object.hasOwn(TOOLS, b) - Object.hasOwn(TOOLS, a)).map(([view, keys]) => [renamed(TOOLS, view), keys]));

if (typeof window !== 'undefined') {
    const update = () => {
        const hash = currentAddress(location.hash);
        // Replaced without a new entry in the history, so "back" does not lead to the former address again.
        if (hash !== location.hash) history.replaceState(history.state, '', hash);
    };
    update();
    window.addEventListener('hashchange', update);
}
