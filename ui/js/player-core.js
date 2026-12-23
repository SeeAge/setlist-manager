// Player logic without DOM (tested in jstest/player-core.test.mjs).
import { locale } from './i18n.js';

/**
 * Tracks of a setlist in setlist order: every song row with an MP3, with its section.
 * Breaks, headers and songs without MP3 are not played (songs without MP3 are listed as such).
 */
export function buildTracks(entries) {
    const tracks = [];
    let section = '';
    entries.forEach((e, row) => {
        if (e.isHeader) { section = e.songName; return; }
        if (e.isBreak || !e.audio?.url) return;
        tracks.push({ row, section, title: e.songName, artist: e.artist || '', singer: e.singer || '',
            reserve: !!e.reserve, lyrics: e.lyricsFileName || '', audio: e.audio });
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
