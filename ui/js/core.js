// Stage logic, independent of the page. Tested with `node --test`.
import { t } from './i18n.js';

/** Rows with lyrics are songs; header rows ("Set 1") and rows without lyrics are not. */
export const hasLyrics = e => !e.isHeader && !!e.lyricsFileName;
export const isFiller = e => (e.songName || '').startsWith('!');
/** Break after a set (from the editor): counts for the ETA and is a stop with a break card. */
export const isBreak = e => !!e?.isBreak;
/** Songs with a sheet for the keyboarder. */
export const hasSheet = e => !!e && !e.isHeader && e.sheetId > 0;
/** Semitones to set on the keyboard: "−2", "+1", "0"; "?" when a key is missing. */
export const formatTranspose = n => n == null ? '?' : n > 0 ? `+${n}` : n < 0 ? `−${-n}` : '0';
/** Rows the footswitch stops at for the keyboarder: like on the stage, but with sheets instead of lyrics. */
export const isSheetStop = e => hasSheet(e) || isBreak(e);
/** Rows the footswitch stops at: songs with lyrics and breaks. */
const isStop = e => hasLyrics(e) || isBreak(e);
/** Songs of the metronome: every song, also without lyrics, but no headers, fillers and breaks. */
export const isSong = e => !!e && !e.isHeader && !isBreak(e) && !isFiller(e);
/** Rows the footswitch stops at in the metronome. */
export const isMetronomeStop = e => isSong(e) || isBreak(e);

/**
 * Songs that lack data on stage, each once: { songs, lyrics, sheets, bpm } with the number of songs and the titles
 * without lyrics, sheet or tempo. missingLyrics are texts the setlist names but the server does not have.
 * Medleys need no tempo.
 * The server does the same for its list of setlists (stageGaps in internal/server/editor.go).
 */
export function songGaps(entries, missingLyrics) {
    const songs = [...new Map(entries.filter(isSong).map(e => [e.songName, e])).values()];
    const titles = lacks => songs.filter(lacks).map(e => e.songName);
    const lost = new Set(missingLyrics || []);
    return {
        songs: songs.length,
        lyrics: titles(e => !hasLyrics(e) || lost.has(e.lyricsFileName)),
        sheets: titles(e => !hasSheet(e)),
        bpm: titles(e => !e.bpm && !e.isMedley),
    };
}

// Fields of a row that every copy on a device has, and those that came later (copies from before lack them).
const ROW_FIELDS = ['songName', 'singer', 'tune', 'guitar', 'duration', 'reserve', 'lyricsFileName', 'isHeader', 'isBreak'];
const LATER_FIELDS = {
    columnFields: ['nr', 'durationSec', 'bass', 'startNote', 'startBy', 'solos', 'genre', 'year', 'comment', 'artist', 'key', 'bpm'],
    duetField: ['duet'],
    sheetsSaved: ['sheetId', 'sheetKey', 'transpose'],
};
/** Would the live views show something else with the setlist from the server than with the copy on the device? */
export function stageDiffers(copy, server) {
    if (!copy || !server) return false;
    if (copy.name !== server.name || copy.entries.length !== server.entries.length) return true;
    const fields = [...ROW_FIELDS, ...Object.keys(LATER_FIELDS).flatMap(k => copy[k] ? LATER_FIELDS[k] : [])];
    // The server leaves out empty values. For the transposition 0 is a value of its own.
    const value = (e, f) => f === 'transpose' ? e[f] ?? null : e[f] || '';
    return copy.entries.some((e, i) => fields.some(f => value(e, f) !== value(server.entries[i], f)));
}

/** Rows take over the background of their sheet from the rows of the server. Returns whether one has changed. */
export function takeSheetBackgrounds(rows, server) {
    const white = new Map(server.filter(hasSheet).map(e => [e.sheetId, !!e.sheetWhite]));
    const changed = rows.filter(e => white.has(e.sheetId) && !!e.sheetWhite !== white.get(e.sheetId));
    for (const e of changed) e.sheetWhite = white.get(e.sheetId);
    return changed.length > 0;
}

/** "A, B, C und 4 weiteren": names a few titles only. */
export function shortList(titles, max = 5) {
    if (titles.length <= max + 1) return titles.join(', ');
    return t('{titles} and {n} more', { titles: titles.slice(0, max).join(', '), n: titles.length - max });
}

/**
 * Duration from the CSV: Google Sheets exports a fraction of a day ("0.00243" or "0,00243").
 * "m:ss" and "h:mm:ss" are accepted too. Returns seconds.
 */
export function parseDuration(value) {
    if (!value) return 0;
    const v = String(value).trim();
    if (v.includes(':')) {
        const parts = v.split(':').map(p => parseInt(p, 10));
        if (parts.some(Number.isNaN)) return 0;
        if (parts.length === 2) return parts[0] * 60 + parts[1];
        if (parts.length === 3) return parts[0] * 3600 + parts[1] * 60 + parts[2];
        return 0;
    }
    const days = parseFloat(v.replace(',', '.'));
    return Number.isFinite(days) ? days * 86400 : 0;
}

/**
 * Remaining playing time in seconds from position (inclusive) up to the row "Reserve",
 * without songs marked as reserve ("x"). Same rule as the MAUI app.
 */
export function remainingSeconds(entries, position) {
    let total = 0;
    for (let i = Math.max(position, 0); i < entries.length; i++) {
        const e = entries[i];
        if (e.songName === 'Reserve') break;
        if ((e.reserve || '').toLowerCase() !== 'x') total += parseDuration(e.duration);
    }
    return total;
}

/**
 * Footswitch navigation. Forward (D): list → lyrics of the current song → list with the next
 * song selected → … Back (A): lyrics → list (same song); list → lyrics of the previous song.
 * The metronome uses it with its own stops; "lyricsOpen" then means that the metronome is open.
 */
export class StageNavigator {
    constructor(entries, stops = isStop) {
        this.entries = entries;
        this.isStop = stops;
        const first = entries.findIndex(e => stops(e) && !isBreak(e));
        let last = -1;
        for (let i = entries.length - 1; i >= 0; i--) if (stops(entries[i])) { last = i; break; }
        this.start = first >= 0 ? first : 0;
        this.end = last >= 0 ? last : Math.max(entries.length - 1, 0);
        this.position = this.start;
        this.lyricsOpen = false;
    }

    get current() { return this.entries[this.position] ?? null; }

    /** The song shown as "Nächster": the following row, skipping set headers and one filler ("!"). */
    get next() {
        let i = this.position + 1;
        while (i < this.entries.length && this.entries[i].isHeader) i++;
        if (i >= this.entries.length) return null;
        if (isFiller(this.entries[i]) && i + 1 < this.entries.length) i++;
        return this.entries[i];
    }

    forward() {
        if (this.entries.length === 0) return;
        if (this.lyricsOpen) {
            this.lyricsOpen = false;
            do {
                if (this.position < this.end) this.position++;
            } while (!this.isStop(this.entries[this.position]) && this.position < this.end);
        } else if (this.isStop(this.entries[this.position])) {
            this.lyricsOpen = true;
        }
    }

    back() {
        if (this.entries.length === 0) return;
        if (this.lyricsOpen) {
            this.lyricsOpen = false;
            return;
        }
        do {
            if (this.position > this.start) this.position--;
        } while (!this.isStop(this.entries[this.position]) && this.position > this.start);
        if (this.isStop(this.entries[this.position])) this.lyricsOpen = true;
    }

    /** Tap on a row: songs open their lyrics, breaks the break card; other rows are ignored. */
    select(index) {
        if (index < 0 || index >= this.entries.length || !this.isStop(this.entries[index])) return false;
        this.position = index;
        this.lyricsOpen = true;
        return true;
    }

    close() { this.lyricsOpen = false; }

    get remaining() { return remainingSeconds(this.entries, this.position); }
}

export function singerColor(settings, singer) {
    const rule = (settings?.singers || []).find(r => r.match && singer && singer.startsWith(r.match));
    return rule ? rule.color : '#FFFFFF';
}

/**
 * Singers of a row one by one: "Mia&Ben" → Mia in her color, "&" without a color, Ben in his.
 * Names without a color of their own are white, as in singerColor.
 */
export function singerParts(settings, singer) {
    return (singer || '').split(/(\s*&\s*)/).filter(Boolean)
        .map(text => ({ text, color: text.trim() === '&' ? null : singerColor(settings, text) }));
}

/** Title of a duet as shown next to the mark or in two colors: "Shallow (Duett)" → "Shallow". The stored title stays. */
export const duetTitle = title => (title || '').replace(/\s*\((?:duett|duet)\)/i, '').trim() || title;

/**
 * Title of a row in the color of who sings it. A duet divides it among its singers: at the space nearest to
 * the even split, or within the word if there is none. In "Title, Artist" (names of lyrics)
 * only the title counts.
 */
export function titleParts(settings, title, { singer, duet } = {}) {
    const colors = duet ? singerParts(settings, singer).filter(p => p.color).map(p => p.color) : [];
    if (colors.length < 2) return [{ text: title, color: singerColor(settings, singer) }];
    title = duetTitle(title);
    const [, name, artist] = /^(.+?)((?:, [^,]*)?)$/s.exec(title) || [null, title, ''];
    const chars = [...name];
    const spaces = chars.flatMap((c, i) => c === ' ' && i > 0 ? [i + 1] : []).filter(i => i < chars.length);
    let from = 0;
    return colors.map((color, i) => {
        const even = Math.max(from, Math.round(chars.length * (i + 1) / colors.length));
        const free = spaces.filter(s => s > from);
        const to = i === colors.length - 1 ? chars.length
            : free.length ? free.reduce((a, b) => Math.abs(b - even) < Math.abs(a - even) ? b : a) : even;
        const text = chars.slice(from, to).join('') + (i === colors.length - 1 ? artist : '');
        from = to;
        return { text, color };
    }).filter(p => p.text);
}

export function guitarColor(settings, guitar) {
    const rule = (settings?.guitars || []).find(r => r.match === guitar);
    return rule ? rule.color : null;
}

const pad = n => String(Math.floor(n)).padStart(2, '0');
/** "hh:mm" like the MAUI format {0:hh\:mm}. */
export const formatHours = seconds => `${pad(seconds / 3600)}:${pad((seconds % 3600) / 60)}`;
/** "mm:ss" like {0:mm\:ss}. */
export const formatMinutes = seconds => `${pad((seconds % 3600) / 60)}:${pad(seconds % 60)}`;
export const formatClock = (date, withSeconds) =>
    `${pad(date.getHours())}:${pad(date.getMinutes())}` + (withSeconds ? `:${pad(date.getSeconds())}` : '');

/** Zoom of the stage text (per device): 50 % to 300 % in steps of 10 %. */
export const ZOOM_MIN = 0.5, ZOOM_MAX = 3;
export function stepZoom(value, direction) {
    const v = Number.isFinite(value) && value > 0 ? value : 1;
    const next = Math.round(v * 10 + direction) / 10;
    return Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, next));
}

/**
 * Touch gesture from start to end ({x, y, t} in px and ms): 'left' / 'right' for a quick horizontal swipe,
 * 'tap' for a short touch without movement, otherwise null (e.g. scrolling the lyrics).
 */
export function classifyTouch(start, end) {
    const dx = end.x - start.x, dy = end.y - start.y, ms = end.t - start.t;
    if (Math.abs(dx) < 10 && Math.abs(dy) < 10 && ms < 300) return 'tap';
    if (Math.abs(dx) >= 60 && Math.abs(dx) > 2 * Math.abs(dy) && ms < 800) return dx < 0 ? 'left' : 'right';
    return null;
}

/** Two taps count as a double tap when they are at most 350 ms and 40 px apart. */
export const isDoubleTap = (first, second) => !!first && second.t - first.t <= 350
    && Math.abs(second.x - first.x) <= 40 && Math.abs(second.y - first.y) <= 40;

/**
 * Setlist to return to from the Repertoire, carried along with every page change: the one last open in the
 * editor, as long as only Repertoire, Lyrics and Sheet music follow. null once the user went anywhere else.
 */
export function returnSetlist(current, hash) {
    const editor = /^#\/editor\/(\d+)/.exec(hash);
    if (editor) return editor[1];
    return /^#\/(songs|people|lyrics|sheets)\b/.test(hash) ? current : null;
}

/** Setlist from the editor (id "e<number>"), not an uploaded CSV (12 random hex digits, may also start with "e"). */
export const isEditorSetlist = id => /^e\d{1,10}$/.test(id);

/** Local date as in the data: "2026-01-31". */
export const isoDate = d => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

/**
 * Setlists in the order of their gigs: the next gig (today counts) and those after it, then the past ones, latest first.
 * Setlists without a date come last. Within the same date the last changed setlist is first.
 */
export function sortByGig(setlists, today) {
    const group = s => !s.date ? 2 : s.date >= today ? 0 : 1;
    return [...setlists].sort((a, b) => group(a) - group(b)
        || (group(a) === 0 ? 1 : -1) * (a.date || '').localeCompare(b.date || '')
        || b.uploaded.localeCompare(a.uploaded));
}
