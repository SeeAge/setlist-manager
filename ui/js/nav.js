// One name per tool, used on the overview (#/) and in every tool's header.
// Every tool starts its header with homeLink(), so the overview is always one tap away.
import { language, LANGUAGES, locale, setLanguage, t } from './i18n.js';
import { h } from './dom.js';
import { returnSetlist } from './core.js';
import { allBands, bandKey, currentBand, severalBands, switchBand } from './bands.js';
import { fullscreenToggle } from './fullscreen.js';
import './theme.js';

export const APP_NAME = 'Setlist-Manager';

/** Date of a gig in the lists: "2026-01-31" → "Sa., 31.01.2026" */
export const gigDate = date => new Date(date + 'T12:00:00').toLocaleDateString(locale, { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric' });

/** The logo in front of the app name; decorative, the name next to it says the same. */
export function appLogo() {
    return h('img', { class: 'app-logo', src: '/icons/icon-128.png', alt: '', width: 128, height: 128 });
}

export const TOOLS = {
    gigs: { name: t('Gigs##tool'), href: '#/gigs', icon: '▦',
        text: t('The gigs of the year with times, venue, line-up and technology. Leads to the setlist of each gig.') },
    calendar: { name: t('Calendar'), href: '#/calendar', icon: '▤',
        text: t('The Google calendar of the band with gigs and absences.') },
    fees: { name: t('Fees'), href: '#/fees', icon: '€',
        text: t('What the band was paid in a year and who got how much, for the tax return.') },

    logbook: { name: t('Mileage log'), href: '#/logbook', icon: '⇄',
        text: t('Your trips to rehearsals and gigs of a year, with kilometers and euros for the tax return.') },
    setlists: { name: t('Setlists'), href: '#/editor', icon: '☰',
        text: t('Put songs together by keyboard or drag and drop, with attendance, length and print versions.') },
    vocals: { name: t('Vocals'), href: '#/vocals', icon: '▶\uFE0E',
        text: t('For the singers: setlist with lyrics at the gig, with foot switch. Works offline.') },
    metronome: { name: t('Metronome'), href: '#/metronome', icon: '◉',
        text: t('For the drummer: setlist with tempo, a metronome with click and lights for each song. Works offline.') },
    keyboard: { name: t('Keyboard'), href: '#/keyboard', icon: '♬',
        text: t('For the keyboard player: setlist with sheet music and notes, for a tablet in landscape format. Works offline.') },
    practice: { name: t('Practice'), href: '#/practice', icon: '♪',
        text: t('Listen to the MP3s of a setlist in order, on the phone also with the screen locked and offline.') },
    repertoire: { name: t('Repertoire'), href: '#/songs', icon: '♫',
        text: t('All songs with versions, singers, keys and files.') },
    audio: { name: t('Audio'), href: '#/audio', icon: '≋',
        text: t('Recordings of every song: original, transposed, rehearsal, karaoke and second voice, with a player.') },
    lyrics: { name: t('Lyrics'), href: '#/lyrics', icon: '¶',
        text: t('Edit lyrics and format them in color, DOCX import.') },
    sheets: { name: t('Sheet music'), href: '#/sheets', icon: '♩',
        text: t('Edit sheet music and notes for the keyboard player, DOCX import.') },
    people: { name: t('People'), href: '#/people', icon: '☺',
        text: t('Band and substitutes with roles and their colors for screen, stage and print.') },
    colors: { name: t('Lyrics colors'), href: '#/lyrics/colors', icon: '◐\uFE0E',
        text: t('Colors for voices such as lead voice, second voice and duet in the lyrics.') },
};

/** "Overview" button that leads back to the overview. onclick may cancel the navigation (e.g. unsaved changes). */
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
    if (/^#\/gigs\b/.test(hash)) return 'gigs';
    if (/^#\/calendar\b/.test(hash)) return 'calendar';
    if (/^#\/logbook\b/.test(hash)) return 'logbook';
    if (/^#\/fees\b/.test(hash)) return 'fees';
    if (/^#\/(editor|print)\b/.test(hash)) return 'setlists';
    if (/^#\/vocals\b/.test(hash)) return 'vocals';
    if (/^#\/metronome\b/.test(hash)) return 'metronome';
    if (/^#\/keyboard\b/.test(hash)) return 'keyboard';
    if (/^#\/practice\b/.test(hash)) return 'practice';
    if (/^#\/songs\b/.test(hash)) return 'repertoire';
    if (/^#\/audio\b/.test(hash)) return 'audio';
    if (/^#\/people\b/.test(hash)) return 'people';
    if (/^#\/lyrics\b/.test(hash)) return 'lyrics';
    if (/^#\/sheets\b/.test(hash)) return 'sheets';
    return 'home';
}

/** Link button into a tool, framed in the tool's color. */
export function toolButton(key, href, label) {
    return h('a', { class: `button tool-link t-${key}`, href }, label);
}

// Per tab, so it survives "Reload" but another tab keeps its own way back.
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
        class: 'button tool-link t-setlists', href: id ? `#/editor/${id}` : TOOLS.setlists.href, onclick,
        title: id ? t('Back to the setlist in the setlist editor') : t('Edit setlists'),
    }, id ? t('← Setlist') : `${TOOLS.setlists.icon} ${TOOLS.setlists.name}`);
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

/** Language of the app on this device, shown as its code (DE, EN). A change reloads the page: only for pages without unsaved changes. */
export function languageSelect() {
    return h('select', { class: 'language', title: t('Language'), 'aria-label': t('Language'), onchange: e => setLanguage(e.target.value) },
        LANGUAGES.map(([code, name]) => h('option', { value: code, lang: code, title: name, 'aria-label': name, selected: code === language }, code.toUpperCase())));
}

/** Right end of every tool's header: fullscreen and light/dark. */
export function viewButtons() {
    return h('span', { class: 'view-buttons' }, fullscreenToggle(), themeToggle());
}

/** Link to the privacy policy of this server. Stays hidden if there is none, see internal/server/public.go. */
export function privacyLink() {
    const link = h('a', { class: 'privacy-link', href: `/privacy?lang=${language}`, target: '_blank', rel: 'noopener', hidden: true }, t('Privacy policy'));
    fetch('/privacy', { method: 'HEAD' }).then(res => { link.hidden = !res.ok; }, () => { /* offline */ });
    return link;
}
