// Player logic without DOM (tested in jstest/player-core.test.mjs).
import { locale, t } from './i18n.js';

/** Kinds of recordings in the order of the columns on the audio page (internal/recording). */
export const KINDS = {
    original: t('Original'), transposed: t('Transposed'), live: t('Rehearsal/gig'), karaoke: t('Karaoke'), voice: t('Second voice'),
};

/** Files uploaded in the app have this in front of their name, see internal/media/own.go. */
const OWN = 'app:/';
export const isOwnFile = path => path.startsWith(OWN);
export const displayPath = path => isOwnFile(path) ? path.slice(OWN.length) : path;

/** Address of a recording without the file version: stays the same when the file changes. */
export const recordingId = audio => audio.url.replace(/\?.*/, '');

/** Name of a recording among the others of the song: "Transposed", with label or file name if there are several of the kind. */
export function recordingName(rec, all) {
    const kind = KINDS[rec.kind] || rec.kind;
    if (rec.label) return `${kind} · ${rec.label}`;
    return all.filter(r => r.kind === rec.kind).length > 1 && rec.name ? `${kind} · ${rec.name}` : kind;
}

// Words that tell the kind, as in internal/recording: the column says that already.
const KIND_WORDS = {
    live: /proberaum|proben?(?!\p{L})|rehearsals?( room)?(?!\p{L})|auftritte?(?!\p{L})|gigs?(?!\p{L})/giu,
    karaoke: /karaoke\s?(version(en)?)?|playback|backing tracks?|instrumental/giu,
    voice: /zweitstimmen?|einzelstimmen?|(second|2nd|single) (voices?|vocals?)|harmon(y|ies)|stimmen/giu,
};
const REHEARSAL = /(^|[^\p{L}])(proben?(?!\p{L})|proberaum|rehearsals?(?!\p{L}))/iu;
const GIG = /(^|[^\p{L}])(auftritte?|gigs?)(?!\p{L})/iu;
const PITCH = /[+-]\s?\d{1,2}\s?HT(?!\p{L})/iu;
const wordsOf = s => s.toLowerCase().replace(/['’´`]/g, '').match(/[\p{L}\p{N}]+/gu) || [];
const covers = (all, part) => { const has = new Set(wordsOf(all)); return wordsOf(part).every(w => has.has(w)); };

/** "Rehearsal" or "Gig", '' if neither or both are in it. The file name counts more than its folder. */
function liveWord(texts) {
    for (const text of texts) {
        const rehearsal = REHEARSAL.test(text), gig = GIG.test(text);
        if (rehearsal !== gig) return rehearsal ? t('Rehearsal') : t('Gig##recording');
        if (gig) return '';
    }
    return '';
}

/**
 * Short name of a recording in its column on the audio page, next to the title of the song: what the file name says besides
 * title, artist and kind, that is the pitch and what stands in round brackets ("Short", "-1HT · Live"), else "Original".
 * Rehearsals and gigs always say which of them they are. A name someone typed in goes before that.
 */
export function shortName(rec, song) {
    const tidy = s => s.replace(/−/g, '-').replace(new RegExp(PITCH, 'giu'), m => m.replace(/\s/g, '')); // "− 1 HT"
    const parts = tidy(displayPath(rec.path)).split(/[\\/]/);
    const name = parts.pop().replace(/\.(mp3|m4a|aac|ogg|opus|wav|flac)$/i, '');
    const label = (rec.label || '').trim(), plainLabel = tidy(label);
    const typed = label && !covers(name, plainLabel); // otherwise it was made from the file name
    const strip = s => s.replace(new RegExp(PITCH, 'giu'), ' ').replace(KIND_WORDS[rec.kind] || /$^/, ' ')
        .replace(/\s+/g, ' ').replace(/^[\s\-–,:.]+|[\s\-–,:]+$/g, '');
    let extras = [label];
    if (!typed) {
        const inTitle = [...song.title.matchAll(/\(([^)]*)\)/g)].map(m => wordsOf(m[1]).join(' '));
        const known = text => {
            const words = wordsOf(text);
            return !words.length || inTitle.includes(words.join(' ')) || covers(song.artist || '', text)
                || words.length > 1 && ` ${wordsOf(song.title).join(' ')} `.includes(` ${words.join(' ')} `);
        };
        const brackets = [...name.matchAll(/\(([^)]*)\)/g)].map(m => strip(m[1])).filter(text => !known(text));
        const rest = strip(plainLabel);
        const pitch = (PITCH.exec(plainLabel) || PITCH.exec(name))?.[0];
        extras = [pitch, !covers(brackets.join(' '), rest) && rest, ...new Set(brackets)].filter(Boolean);
    }
    if (rec.kind === 'live' && !(typed && (REHEARSAL.test(label) || GIG.test(label)))) {
        const word = liveWord([name, ...parts.reverse()]);
        if (word) extras.unshift(word);
    }
    return extras.join(' · ') || (rec.kind === 'karaoke' ? KINDS.original : KINDS[rec.kind] || rec.kind);
}

/**
 * Key of the recording chosen for a song: it only holds as long as the server suggests the same one (entry.audio), so that
 * the same song at another pitch plays at that pitch.
 */
export const choiceKey = entry => `${entry.songName}|${entry.audio ? recordingId(entry.audio) : ''}`;

/** The recording to play for a setlist row: the one chosen for this song on this device, else the one the server suggests. */
export function chosenAudio(entry, choices = {}) {
    const id = choices[choiceKey(entry)];
    // The suggested one as in the setlist: a copy on the device may be of an older file version.
    if (!id || (entry.audio && recordingId(entry.audio) === id)) return entry.audio;
    return entry.recordings?.find(r => recordingId(r) === id) || entry.audio;
}

/**
 * Tracks of a setlist in setlist order: every song row with an MP3, with its section.
 * Breaks, headers and songs without MP3 are not played (songs without MP3 are listed as such).
 * choices: recording chosen per song (chosenAudio). missingPitch: pitch of the setlist if the recording is at another one.
 */
export function buildTracks(entries, choices) {
    const tracks = [];
    let section = '';
    entries.forEach((e, row) => {
        if (e.isHeader) { section = e.songName; return; }
        const audio = !e.isBreak && chosenAudio(e, choices);
        if (!audio?.url) return;
        tracks.push({ row, section, songId: e.songId || 0, title: e.songName, artist: e.artist || '', singer: e.singer || '',
            reserve: !!e.reserve, lyrics: e.lyricsFileName || '', audio, recordings: e.recordings || [],
            choiceKey: choiceKey(e), missingPitch: e.pitchMissing && audio === e.audio ? e.tune : '' });
    });
    return tracks;
}

/** Index after a track ended: same track when repeating, -1 at the end of the list. */
export function nextAfterEnd(index, count, repeatOne) {
    if (repeatOne) return index;
    return index + 1 < count ? index + 1 : -1;
}

/** "Zurück": restart the song after the first 3 seconds, otherwise the previous song. */
export function previousIndex(index, currentTime) {
    if (currentTime > 3 || index <= 0) return { index: Math.max(0, index), restart: true };
    return { index: index - 1, restart: false };
}

/** Songs of the audio page whose title, artist or files contain all words of the search. */
export function searchSongs(songs, text) {
    const words = text.toLowerCase().split(/\s+/).filter(Boolean);
    return songs.filter(s => {
        const all = [s.title, s.artist, ...s.recordings.flatMap(r => [displayPath(r.path), r.label || ''])].join(' ').toLowerCase();
        return words.every(w => all.includes(w));
    });
}

/** Shortest passage to repeat, in seconds; the server checks the same (internal/editor/marks.go). */
export const MIN_PASSAGE = 0.5;

/**
 * Start and end of a passage in seconds within the song, null = not set yet. set: the one just tapped, which wins:
 * a start after the end begins a new passage. null if the result is no passage.
 */
export function passage(start, end, set, duration) {
    const limit = x => x === null ? null : Math.min(Math.max(0, x), Number.isFinite(duration) && duration > 0 ? duration : Infinity);
    start = limit(start);
    end = limit(end);
    if (set === 'end' && start === null) start = 0;
    if (start === null || end === null || end - start >= MIN_PASSAGE) return { start, end };
    return set === 'start' ? { start, end: null } : null;
}

/** What to do at a position in a passage: jump back, or look again after wait ms (null: timeupdate is early enough). */
export function passageStep(time, end, rate = 1) {
    const left = (end - time) / (rate || 1);
    if (left <= 0.01) return { jump: true, wait: null };
    return { jump: false, wait: left < 0.5 ? Math.max(5, left * 1000) : null };
}

/** "Passage 2": the first number that no passage of the song has yet. */
export function nextPassageName(marks, word) {
    let n = 1;
    while (marks.some(m => m.name === `${word} ${n}`)) n++;
    return `${word} ${n}`;
}

/** 1:02.5, for the ends of a passage */
export function formatTenths(sec) {
    const tenths = Math.round(sec * 10);
    return formatTime(tenths / 10) + (1.1).toLocaleString(locale)[1] + tenths % 10;
}

/**
 * Files that can be assigned to a song: those without a song (unassigned) and those other songs use, with their titles in usedBy.
 * First what probably belongs to it (suggested, or used by another version of the song), then the files without a song.
 */
export function filesFor(song, unassigned, songs) {
    const own = new Set(song.recordings.map(r => r.path));
    const used = new Map();
    for (const s of songs) {
        for (const r of s.recordings) {
            if (!r.linked || own.has(r.path)) continue;
            const f = used.get(r.path) || { path: r.path, kind: r.kind, label: r.label, usedBy: [], related: false };
            f.usedBy.push(s.title);
            f.related ||= s.songId === song.songId;
            used.set(r.path, f);
        }
    }
    const free = unassigned.filter(f => !own.has(f.path)).map(f => ({ ...f, usedBy: [], related: f.songs.includes(song.id) }));
    return [...free, ...used.values()].sort((a, b) => b.related - a.related); // stable
}

/** Songs a file can be assigned to: suggested ones first, then other versions of songs that use it, those no longer in the repertoire last. */
export function songsFor(file, songs) {
    const uses = s => s.recordings.some(r => r.path === file.path && r.linked);
    const versions = new Set(songs.filter(uses).map(s => s.songId));
    const rank = s => file.songs.includes(s.id) ? 0 : versions.has(s.songId) ? 1 : s.active ? 2 : 3;
    return songs.filter(s => !uses(s)).sort((a, b) => rank(a) - rank(b));
}

/** 0:00 / 1:02:03 */
export function formatTime(sec) {
    if (!Number.isFinite(sec) || sec < 0) sec = 0;
    sec = Math.floor(sec);
    const h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
    return (h ? `${h}:${String(m).padStart(2, '0')}` : `${m}`) + `:${String(s).padStart(2, '0')}`;
}

/** 12,3 MB */
export function formatBytes(n) {
    if (!n) return '0 MB';
    const mb = n / (1024 * 1024);
    return (mb >= 1000 ? (mb / 1024).toLocaleString(locale, { maximumFractionDigits: 1 }) + ' GB'
        : mb.toLocaleString(locale, { maximumFractionDigits: mb < 10 ? 1 : 0 }) + ' MB');
}

/** Volume (0..1) on a device where nobody has moved the slider yet: not too loud, e.g. in the car. */
export const DEFAULT_VOLUME = 0.5;

/** Start volume from the value remembered on the device (localStorage string or null). */
export function startVolume(stored) {
    const v = stored === null || stored === '' ? NaN : Number(stored);
    return Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : DEFAULT_VOLUME;
}
