// Songbase logic without DOM: filter, sort and the helpers of the song form.
// Tested with `node --test jstest`.
import { locale, t } from './i18n.js';
import { lyricsFor, normalize } from './editor-core.js';

export const KINDS = { song: t('Song'), medley: t('Medley'), filler: t('Filler'), pause: t('Break') };
export const CAST_MODES = { persons: t('Singer'), all: t('All'), unknown: '?', none: t('no vocals') };
export const READINESS = { '': '–', yes: t('Yes'), no: t('No'), prep: t('With preparation'), partial: t('Partly') };
export const ROLES = { vocal_f: t('Vocals (f)'), vocal_m: t('Vocals (m)'), guitar: t('Guitar'), bass: t('Bass'), keys: t('Keys'), drums: t('Drums'), other: t('Other') };

/** Somebody with roles but none for vocals: part of the band, but no choice as a singer. */
export const onlyPlays = p => !!p.roles?.length && !p.roles.some(r => r.startsWith('vocal'));

/** "4:25" → 265, "265" → 265 (seconds), "" → 0, invalid → null. */
export function parseLength(text) {
    const t = String(text ?? '').trim();
    if (!t) return 0;
    let m = t.match(/^(\d{1,3}):(\d{1,2})$/);
    if (m && Number(m[2]) < 60) return Number(m[1]) * 60 + Number(m[2]);
    m = t.match(/^\d+$/);
    return m ? Number(t) : null;
}

/** 265 → "04:25" for a time input (hours stand for minutes, minutes for seconds), 0 → "". */
export const lengthToTime = sec => sec ? formatLength(Math.min(sec, 23 * 60 + 59)).padStart(5, '0') : '';

/** 265 → "4:25", 0 → "". */
export const formatLength = sec => sec ? `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, '0')}` : '';

/** Stage title from work title and variant, as the sheet wrote it: "Angels (L)". The server builds it the same way. */
export const stageTitle = (title, variant) => {
    const t = (title || '').trim();
    return t && variant?.trim() ? `${t} (${variant.trim()})` : t;
};

/** Singers of a cast as in the sheet ("Ben&Nora", "Alle", "?"). */
export function castText(cast, persons) {
    if (!cast) return '';
    if (cast.mode !== 'persons') return cast.mode === 'none' ? '–' : CAST_MODES[cast.mode];
    return cast.singers.map(id => persons.get(id)?.name ?? '?').join('&');
}

/** Hint for a cast with several singers: who counts in the songs-per-singer figure. */
export function countHint(cast) {
    if (cast.mode !== 'persons' || cast.singers.length < 2) return '';
    const n = cast.singers.length;
    return cast.duet ? t('counts {share} per singer', { share: n === 2 ? '½' : `1/${n}` }) : t('counts for voice 1 only, the others sing backing vocals');
}

/**
 * Filter for the song table. query: every word in title, artist, genre, singers or info.
 * status: active (default), inactive, all. kind: songs (song+medley), fillers, all (default).
 * sub/subState: substitute person id and their readiness (open, yes, no, prep, partial, all).
 */
export function filterSongs(list, persons, { query = '', genre = '', singer = 0, status = 'active', kind = 'all', sub = 0, subState = 'all' } = {}) {
    const words = normalize(query).split(' ').filter(Boolean);
    return list.filter(a => {
        // Substitute: 'open' = nothing entered yet, otherwise yes/no/prep/partial.
        if (sub && subState !== 'all' && (a.readiness[sub] || 'open') !== subState) return false;
        if (status === 'active' && !a.active) return false;
        if (status === 'inactive' && a.active) return false;
        const isSong = a.kind === 'song' || a.kind === 'medley';
        if (kind === 'songs' && !isSong) return false;
        if (kind === 'fillers' && isSong) return false;
        if (genre && a.genre !== genre) return false;
        if (singer && !a.casts.some(c => c.singers.includes(singer))) return false;
        if (!words.length) return true;
        const hay = normalize([a.title, a.artist, a.genre, a.solos, a.comment, ...a.casts.map(c => castText(c, persons))].join(' '));
        return words.every(w => hay.includes(w));
    });
}

const SORT_KEYS = {
    title: a => normalize(a.title),
    artist: a => normalize(a.artist),
    genre: a => normalize(a.genre),
    duration: a => a.durationSec || 0,
    year: a => a.year || 0,
    bpm: a => a.bpm || 0,
};
export const SORTABLE = Object.keys(SORT_KEYS);

/** Sorted copy; title as tie breaker. dir 1 = ascending, -1 = descending. */
export function sortSongs(list, key = 'title', dir = 1) {
    const f = SORT_KEYS[key] || SORT_KEYS.title;
    const cmp = (x, y) => (x < y ? -1 : x > y ? 1 : 0);
    return [...list].sort((a, b) => dir * cmp(f(a), f(b)) || cmp(SORT_KEYS.title(a), SORT_KEYS.title(b)));
}

/** A new, empty song for the form. */
export function emptySong() {
    return {
        id: 0, songId: 0, artist: '', songTitle: '', kind: 'song', genre: '', year: 0, bpm: 0, originalTitle: '',
        gemaRelevant: true, isOwnWork: false, songNotes: '',
        title: '', variant: '', durationSec: 0, solos: '', stageLight: '', startBy: '', comment: '', acousticOk: false,
        active: true, lyrics: '', audio: '', casts: [newCast()], readiness: {}, transitionsTo: [],
        audioLinked: false, lyricsTexts: [], sheets: [], siblings: [], usedIn: 0, setlists: [], updatedAt: '',
    };
}

export const newCast = () => ({ id: 0, priority: 0, mode: 'persons', singers: [], pitch: '', guitar: 'E', key: '', bass: '', startNote: '', duet: false, lyricsId: 0 });

/** Casts that still have to choose one of the lyrics (only if the song has several). */
export const castsWithoutLyrics = song => song.casts.filter(c => lyricsFor(song, c).open);

/** Copy of a song as a new variant of the same work (same casts, no id, empty variant). */
export function asNewVariant(song) {
    const copy = structuredClone(song);
    Object.assign(copy, { id: 0, variant: '', title: '', updatedAt: '', usedIn: 0, setlists: [], siblings: [], transitionsTo: [] });
    copy.casts = copy.casts.map(c => ({ ...c, id: 0 }));
    return copy;
}

/** Toggle a singer in a cast: add at the end (next voice) or remove. */
export function toggleSinger(cast, personId) {
    const i = cast.singers.indexOf(personId);
    if (i >= 0) cast.singers.splice(i, 1); else cast.singers.push(personId);
    return cast;
}

/** Song as the server expects it (read-only fields stay, the server ignores them). */
export function toPayload(song) {
    const s = structuredClone(song);
    s.title = stageTitle(s.songTitle, s.variant);
    s.year = Number(s.year) || 0;
    s.bpm = Number(s.bpm) || 0;
    s.casts.forEach((c, i) => {
        c.priority = i + 1;
        if (c.mode !== 'persons') c.singers = [];
        c.duet = !!c.duet && c.singers.length > 1;
    });
    for (const [k, v] of Object.entries(s.readiness)) if (!v) delete s.readiness[k];
    return s;
}

/**
 * Multi-selection like a file manager. Plain click selects only id, or deselects it (keeping the others) if it is
 * already selected; toggle (Ctrl/Cmd, checkbox, long press) adds or removes id; range (Shift) selects from the anchor to id in the visible order (with toggle: adds the range).
 * Returns the new { selection, anchor }; the inputs stay unchanged.
 */
export function clickSelection(selection, anchor, id, order, { toggle = false, range = false } = {}) {
    if (range && anchor != null && order.includes(anchor) && order.includes(id)) {
        const [from, to] = [order.indexOf(anchor), order.indexOf(id)].sort((x, y) => x - y);
        const ids = order.slice(from, to + 1);
        return { selection: new Set(toggle ? [...selection, ...ids] : ids), anchor };
    }
    if (toggle || (!range && selection.has(id))) {
        const next = new Set(selection);
        if (next.has(id)) next.delete(id); else next.add(id);
        return { selection: next, anchor: id };
    }
    return { selection: new Set([id]), anchor: id };
}

/** How many of songs have each readiness for a substitute: { yes: 2, open: 5, … }. */
export function readinessCounts(songs, personId) {
    const counts = {};
    for (const a of songs) {
        const r = a.readiness[personId] || 'open';
        counts[r] = (counts[r] || 0) + 1;
    }
    return counts;
}

/** Values of a field over songs with their counts, most frequent first: [['Rock', 3], ['', 1]]. */
export function valueCounts(songs, get) {
    const m = new Map();
    for (const a of songs) {
        const v = get(a) ?? '';
        m.set(v, (m.get(v) || 0) + 1);
    }
    return [...m].sort((x, y) => y[1] - x[1]);
}

/**
 * Bulk form → body for POST /api/songs/bulk. form fields: '' = leave unchanged.
 * Booleans as 'true'/'false', readiness values yes/no/prep/partial or 'clear' (remove the entry).
 * Returns null when nothing is to be changed.
 */
export function bulkChange(form) {
    const set = {};
    for (const k of ['active', 'acousticOk', 'gemaRelevant']) if (form[k]) set[k] = form[k] === 'true';
    if (form.kind) set.kind = form.kind;
    if (form.genre?.trim()) set.genre = form.genre.trim();
    if (form.startBy?.trim()) set.startBy = form.startBy.trim();
    const readiness = {};
    for (const [pid, v] of Object.entries(form.readiness || {})) if (v) readiness[pid] = v === 'clear' ? '' : v;
    if (Object.keys(readiness).length) set.readiness = readiness;
    return Object.keys(set).length ? set : null;
}

/** Text of a song in a table column, as the column filter lists it ('' = empty cell). */
const castOf = (a, i) => a.casts[i];
/** Tonvorgabe of a song: the start notes of its casts, each one once ("C", "C / F" when the casts differ). */
export const startNotes = a => [...new Set(a.casts.map(c => c.startNote?.trim()).filter(Boolean))].join(' / ');
export const COLUMN_VALUES = {
    title: a => a.title || '',
    genre: a => a.genre || '',
    duration: a => formatLength(a.durationSec),
    year: a => a.year ? String(a.year) : '',
    bpm: a => a.bpm ? String(a.bpm) : '',
    acoustic: a => a.acousticOk ? t('yes') : t('no'),
    c1: (a, persons) => castText(castOf(a, 0), persons),
    p1: a => castOf(a, 0)?.pitch || '',
    g1: a => castOf(a, 0)?.guitar || '',
    k1: a => castOf(a, 0)?.key || '',
    c2: (a, persons) => castText(castOf(a, 1), persons),
    p2: a => castOf(a, 1)?.pitch || '',
    g2: a => castOf(a, 1)?.guitar || '',
    k2: a => castOf(a, 1)?.key || '',
    note: a => startNotes(a),
    start: a => a.startBy || '',
    solos: a => a.solos || '',
    files: a => {
        const has = [a.lyrics || a.lyricsId ? t('Lyrics') : '', a.sheets?.length ? t('Sheet music') : '', a.audio ? t('MP3') : ''].filter(Boolean);
        return has.length ? has.join(' + ') : t('none');
    },
};

/**
 * Column filters like in a spreadsheet: filters maps a column key to the Set of values that are hidden.
 * except: leave that column's filter out (for the values its own filter menu offers).
 */
export function filterColumns(list, persons, filters = {}, except = null) {
    const active = Object.entries(filters).filter(([k, hidden]) => k !== except && hidden?.size && COLUMN_VALUES[k]);
    if (!active.length) return list;
    return list.filter(a => active.every(([k, hidden]) => !hidden.has(COLUMN_VALUES[k](a, persons))));
}

/** Number of columns with an active filter. */
export const activeColumnFilters = filters => Object.values(filters || {}).filter(s => s?.size).length;

/**
 * Values of a column for its filter menu, with counts: [{ value, count }], sorted like the column
 * (lengths by time, text alphabetically with numbers in order), empty cells last.
 */
export function columnValues(list, persons, key) {
    const get = COLUMN_VALUES[key];
    if (!get) return [];
    const m = new Map();
    for (const a of list) {
        const v = get(a, persons);
        m.set(v, (m.get(v) || 0) + 1);
    }
    const order = key === 'duration' ? v => parseLength(v) : null;
    return [...m].map(([value, count]) => ({ value, count })).sort((x, y) => {
        if (!x.value || !y.value) return !x.value - !y.value;
        return order ? order(x.value) - order(y.value) : x.value.localeCompare(y.value, locale, { numeric: true, sensitivity: 'base' });
    });
}

/**
 * Result of the filter menu: the Set of hidden values. values: all values the menu listed, checked: Set of
 * ticked values, query: search text in the menu. As in Excel, with a search only ticked values that match stay
 * visible. Values the menu did not list (hidden by other filters) keep their old state from previous.
 */
export function menuToHidden(values, checked, query = '', previous = new Set()) {
    const q = normalize(query);
    const hidden = new Set([...previous].filter(v => !values.includes(v)));
    for (const v of values) {
        const matches = !q || normalize(v).includes(q);
        if (!(matches && checked.has(v))) hidden.add(v);
    }
    return hidden;
}

// ------------------------------------------------------------ editing right in the table

/** Columns that can be edited right in the table (plus "variant" and "artist" in the title cell). */
export const CELL_EDIT = ['title', 'variant', 'artist', 'duration', 'c1', 'p1', 'g1', 'k1', 'c2', 'p2', 'g2', 'k2', 'n1', 'n2', 'start', 'solos', 'bpm', 'year', 'genre'];
const CAST_FIELD = { p: 'pitch', g: 'guitar', k: 'key', n: 'startNote' };

/** Value of a cast for the singer select: "p:4,3" (persons in voice order), "m:all", "" = no cast. */
export const castKey = cast => !cast ? '' : cast.mode === 'persons' ? 'p:' + cast.singers.join(',') : 'm:' + cast.mode;

/**
 * Choices of the singer select in the table: no cast, each active band member alone, the combinations of band
 * members already used in the repertoire (voice order as entered), then Alle / ? / ohne Gesang.
 * Substitutes are left out; current: keys that must be in the list anyway.
 */
export function singerChoices(arrangements, persons, current = []) {
    const name = id => persons.get(id)?.name ?? '?';
    const singles = new Map();
    const combos = new Map();
    for (const p of persons.values()) {
        if (p.active && p.isMember && !onlyPlays(p)) singles.set(`p:${p.id}`, p.name);
    }
    const band = id => persons.get(id)?.active && persons.get(id)?.isMember;
    const add = (key, always) => {
        if (!key || singles.has(key) || combos.has(key) || !key.startsWith('p:')) return;
        const ids = key.slice(2).split(',').filter(Boolean).map(Number);
        if (!always && !ids.every(band)) return;
        if (ids.length === 1) singles.set(key, name(ids[0]));
        else combos.set(key, ids.length ? ids.map(name).join('&') : t('(nobody entered)'));
    };
    for (const a of arrangements) for (const c of a.casts) if (c.mode === 'persons') add(castKey(c));
    current.forEach(key => add(key, true));
    const sorted = m => [...m].map(([value, label]) => ({ value, label })).sort((x, y) => x.label.localeCompare(y.label, locale));
    return [
        { value: '', label: '–' },
        ...sorted(singles), ...sorted(combos),
        ...['all', 'unknown', 'none'].map(m => ({ value: 'm:' + m, label: CAST_MODES[m] })),
    ];
}

/** Current value of a song in an editable table cell, as the input shows it. */
export function cellValue(a, col) {
    const m = col.match(/^([cpgkn])([12])$/);
    if (m) {
        const cast = a.casts[Number(m[2]) - 1];
        return m[1] === 'c' ? castKey(cast) : cast?.[CAST_FIELD[m[1]]] || '';
    }
    switch (col) {
        case 'title': return a.songTitle || ''; // without the variant
        case 'variant': return a.variant || '';
        case 'artist': return a.artist || '';
        case 'duration': return lengthToTime(a.durationSec);
        case 'start': return a.startBy || '';
        case 'solos': return a.solos || '';
        case 'bpm': return a.bpm ? String(a.bpm) : '';
        case 'year': return a.year ? String(a.year) : '';
        case 'genre': return a.genre || '';
    }
    return '';
}

/**
 * Applies a table cell edit to a song (detail from GET /api/songs/<id>); changes song in place.
 * Returns an error message for the user, or '' when the value was taken.
 */
export function applyCell(song, col, value) {
    const v = String(value ?? '').trim();
    const m = col.match(/^([cpgkn])([12])$/);
    if (m) {
        const i = Number(m[2]) - 1;
        if (m[1] === 'c') {
            if (!v) { if (song.casts[i]) song.casts.splice(i, 1); return ''; }
            if (i > song.casts.length) return t('Please enter the 1st singer first.');
            const cast = song.casts[i] || (song.casts[i] = newCast());
            if (v.startsWith('m:')) { cast.mode = v.slice(2); cast.singers = []; }
            else { cast.mode = 'persons'; cast.singers = v.slice(2).split(',').filter(Boolean).map(Number); }
            if (cast.singers.length < 2) cast.duet = false;
            return '';
        }
        if (!song.casts[i]) return v ? t('Please enter singer {n} first.', { n: i + 1 }) : '';
        song.casts[i][CAST_FIELD[m[1]]] = v;
        return '';
    }
    switch (col) {
        case 'title':
            if (!v) return t('The title must not be empty.');
            song.songTitle = v;
            song.title = stageTitle(v, song.variant);
            return '';
        case 'variant':
            song.variant = v;
            song.title = stageTitle(song.songTitle, v);
            return '';
        case 'artist': song.artist = v; return '';
        case 'start': song.startBy = v; return '';
        case 'solos': song.solos = v; return '';
        case 'genre': song.genre = v; return '';
        case 'duration': {
            const sec = parseLength(v);
            if (sec === null) return t('Please enter the length as m:ss, e.g. 4:25.');
            song.durationSec = sec;
            return '';
        }
        case 'bpm': {
            const n = Number(v.replace(',', '.'));
            if (!Number.isFinite(n) || n < 0 || n > 400) return t('Please enter the BPM as a number, e.g. 120.');
            song.bpm = n;
            return '';
        }
        case 'year': {
            if (v && !/^\d{4}$/.test(v)) return t('Please enter the year with four digits, e.g. 1987.');
            song.year = Number(v) || 0;
            return '';
        }
    }
    return t('This column cannot be edited directly.');
}

/** Fields of the repertoire list that a saved song (detail) changes: for the row itself and for the other arrangements of the work. */
export const ROW_FIELDS = ['title', 'artist', 'songTitle', 'variant', 'kind', 'genre', 'bpm', 'year', 'durationSec', 'solos', 'startBy', 'casts', 'active', 'acousticOk'];
export const WORK_FIELDS = ['artist', 'songTitle', 'kind', 'genre', 'bpm', 'year'];
