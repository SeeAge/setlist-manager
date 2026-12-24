// One name per tool, used on the overview (#/) and in every tool's header.
// Every tool starts its header with homeLink(), so the overview is always one tap away.
import { language, LANGUAGES, setLanguage, t } from './i18n.js';
import { h } from './dom.js';
import { returnSetlist } from './core.js';
import { allBands, bandKey, currentBand, severalBands, switchBand } from './bands.js';
import { fullscreenToggle } from './fullscreen.js';
import './theme.js';

export const APP_NAME = 'Setlist-Manager';

export const TOOLS = {
    setlisten: { name: t('Setlists'), href: '#/editor', icon: '☰',
        text: t('Plan gigs: put songs together by keyboard or drag and drop, attendance, length, print versions.') },
    // The key and address stay "buehne" (the tool's first name), so bookmarks and home screen links keep working.
    buehne: { name: t('Vocals'), href: '#/buehne', icon: '▶\uFE0E',
        text: t('For the singers: setlist with lyrics at the gig, with foot switch. Works offline.') },
    metronom: { name: t('Metronome'), href: '#/metronom', icon: '◉',
        text: t('For the drummer: setlist with tempo, a metronome with click and lights for each song. Works offline.') },
    keyboard: { name: t('Keyboard'), href: '#/keyboard', icon: '♬',
        text: t('For the keyboard player: setlist with sheet music and notes, for a tablet in landscape format. Works offline.') },
    ueben: { name: t('Practice'), href: '#/ueben', icon: '♪',
        text: t('Listen to the MP3s of a setlist in order, on the phone also with the screen locked and offline.') },
    repertoire: { name: t('Repertoire'), href: '#/songs', icon: '♫',
        text: t('All songs with versions, singers, keys and files.') },
    audio: { name: t('Audio'), href: '#/audio', icon: '≋',
        text: t('Recordings of every song: original, transposed, rehearsal, karaoke and second voice, with a player.') },
    lyrics: { name: t('Lyrics'), href: '#/texte', icon: '¶',
        text: t('Edit lyrics and format them in color, DOCX import.') },
    noten: { name: t('Sheet music'), href: '#/noten', icon: '♩',
        text: t('Edit sheet music and notes for the keyboard player, DOCX import.') },
    personen: { name: t('People'), href: '#/personen', icon: '☺',
        text: t('Band and substitutes with roles and their colors for screen, stage and print.') },
    farben: { name: t('Lyrics colors'), href: '#/texte/farben', icon: '◐\uFE0E',
        text: t('Colors for voices such as lead voice, second voice and duet in the lyrics.') },
};

/** "Übersicht" button that leads back to the overview. onclick may cancel the navigation (e.g. unsaved changes). */
export function homeLink({ small = false, onclick } = {}) {
    return h('a', { class: 'button nav-home' + (small ? ' small' : ''), href: '#/', title: t('{app} – overview', { app: APP_NAME }), onclick }, t('⌂ Overview'),
        // With several bands every tool says whose data it shows.
        severalBands() && h('span', { class: 'nav-band' }, currentBand().name));
}

/** Choice of the band for the overview; null with a single band. */
export function bandSwitch() {
    if (!severalBands()) return null;
    return h('nav', { class: 'band-switch', 'aria-label': t('Band') }, allBands().map(b => h('button', {
        type: 'button', class: 'button', 'aria-pressed': String(b === currentBand()), onclick: () => switchBand(b.id),
    }, b.name)));
}

/** Tool whose color a route carries (stripe at the top, html[data-tool]); 'home' for the overview. */
export function toolForHash(hash) {
    if (/^#\/(editor|druck)\b/.test(hash)) return 'setlisten';
    if (/^#\/buehne\b/.test(hash)) return 'buehne';
    if (/^#\/metronom\b/.test(hash)) return 'metronom';
    if (/^#\/keyboard\b/.test(hash)) return 'keyboard';
    if (/^#\/ueben\b/.test(hash)) return 'ueben';
    if (/^#\/songs\b/.test(hash)) return 'repertoire';
    if (/^#\/audio\b/.test(hash)) return 'audio';
    if (/^#\/personen\b/.test(hash)) return 'personen';
    if (/^#\/texte\b/.test(hash)) return 'lyrics';
    if (/^#\/noten\b/.test(hash)) return 'noten';
    return 'home';
}

/** Link button into a tool, framed in the tool's color. */
export function toolButton(key, href, label) {
    return h('a', { class: `button tool-link t-${key}`, href }, label);
}

// Per tab, so it survives "Neu laden" but another tab keeps its own way back.
const RETURN_KEY = 'sv-return-setlist';
const returnId = () => { try { return sessionStorage.getItem(bandKey(RETURN_KEY)); } catch { return null; } };

/** Called for every page: remembers the setlist the Repertoire leads back to. */
export function trackReturn(hash) {
    const id = returnSetlist(returnId(), hash);
    try {
        if (id) sessionStorage.setItem(bandKey(RETURN_KEY), id); else sessionStorage.removeItem(bandKey(RETURN_KEY));
    } catch { /* private mode */ }
}

/** Button from the Repertoire to the setlist the user came from, else to all setlists. */
export function setlistLink({ onclick } = {}) {
    const id = returnId();
    return h('a', {
        class: 'button tool-link t-setlisten', href: id ? `#/editor/${id}` : TOOLS.setlisten.href, onclick,
        title: id ? t('Back to the setlist in the setlist editor') : t('Edit setlists'),
    }, id ? t('← Setlist') : `${TOOLS.setlisten.icon} ${TOOLS.setlisten.name}`);
}

/** Button from the setlists to the Repertoire. */
export function repertoireLink({ small = false, onclick } = {}) {
    return h('a', {
        class: 'button tool-link t-repertoire' + (small ? ' small' : ''), href: TOOLS.repertoire.href, onclick,
        title: t('View and edit the songs in the repertoire'),
    }, `${TOOLS.repertoire.icon} ${TOOLS.repertoire.name}`);
}

/** Browser tab title: "<page> – <band> – Setlist-Manager" (band only if there are several). */
export function setTitle(...parts) {
    document.title = [...parts.filter(Boolean), severalBands() && currentBand().name, APP_NAME].filter(Boolean).join(' – ');
}

const THEMES = {
    system: { icon: '◐\uFE0E', label: t('System'), title: t('Appearance follows the device (light/dark). Tap: light') },
    light: { icon: '☀\uFE0E', label: t('Light'), title: t('Light appearance. Tap: dark') },
    dark: { icon: '☾\uFE0E', label: t('Dark'), title: t('Dark appearance. Tap: same as the device') },
};
const NEXT_THEME = { system: 'light', light: 'dark', dark: 'system' };

/** Button that switches the tools between light, dark and the system setting (the stage stays black). */
function themeToggle() {
    const icon = h('span', { 'aria-hidden': 'true' }), label = h('span', { class: 'label' });
    const btn = h('button', { type: 'button', class: 'button small theme-toggle' }, icon, label);
    const show = () => {
        const theme = THEMES[window.svTheme.stored()];
        icon.textContent = theme.icon;
        label.textContent = theme.label;
        btn.title = theme.title;
        btn.setAttribute('aria-label', t('Appearance: {name}', { name: theme.label }));
    };
    btn.addEventListener('click', () => { window.svTheme.set(NEXT_THEME[window.svTheme.stored()]); show(); });
    show();
    return btn;
}

/** Language of the app on this device. A change reloads the page: only for pages without unsaved changes. */
export function languageSelect() {
    return h('select', { class: 'language', title: t('Language'), 'aria-label': t('Language'), onchange: e => setLanguage(e.target.value) },
        LANGUAGES.map(([code, name]) => h('option', { value: code, lang: code, selected: code === language }, name)));
}

/** Right end of every tool's header: fullscreen and light/dark. */
export function viewButtons() {
    return h('span', { class: 'view-buttons' }, fullscreenToggle(), themeToggle());
}
