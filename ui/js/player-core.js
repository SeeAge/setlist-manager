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

/** The recording to play for a setlist row: the one chosen for this song on this device, else the default one. */
export function chosenAudio(entry, choices = {}) {
    const id = choices[entry.songName];
    // The default one as in the setlist: a copy on the device may be of an older file version.
    if (!id || (entry.audio && recordingId(entry.audio) === id)) return entry.audio;
    return entry.recordings?.find(r => recordingId(r) === id) || entry.audio;
}

/**
 * Tracks of a setlist in setlist order: every song row with an MP3, with its section.
 * Breaks, headers and songs without MP3 are not played (songs without MP3 are listed as such).
 * choices: recording chosen per song (chosenAudio).
 */
export function buildTracks(entries, choices) {
    const tracks = [];
    let section = '';
    entries.forEach((e, row) => {
        if (e.isHeader) { section = e.songName; return; }
        const audio = !e.isBreak && chosenAudio(e, choices);
        if (!audio?.url) return;
        tracks.push({ row, section, title: e.songName, artist: e.artist || '', singer: e.singer || '',
            reserve: !!e.reserve, lyrics: e.lyricsFileName || '', audio, recordings: e.recordings || [] });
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

/** Songs a file can be assigned to: suggested ones first, then other versions of songs that use it. */
export function songsFor(file, songs) {
    const uses = s => s.recordings.some(r => r.path === file.path && r.linked);
    const versions = new Set(songs.filter(uses).map(s => s.songId));
    const rank = s => file.songs.includes(s.id) ? 0 : versions.has(s.songId) ? 1 : 2;
    return songs.filter(s => s.active && !uses(s)).sort((a, b) => rank(a) - rank(b));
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
