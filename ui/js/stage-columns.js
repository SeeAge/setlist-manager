// Columns of the setlist in the live views Gesang (buehne), Metronom and Keyboard. The band chooses which ones a view
// shows (columns-core.js); standard is what a view shows without a choice. Tested in jstest/stage-columns.test.mjs.
import { t } from './i18n.js';
import { songText, singerText } from './data-texts.js';
import { formatTranspose, hasSheet, isMetronomeStop, parseDuration } from './core.js';
import { formatDuration } from './editor-core.js';
import { formatBpm } from './metronome-core.js';

// title = heading, label = name in the column list, value = text for a row of the setlist.
const col = (title, value, label = title) => ({ title, value, label });
export const STAGE_COLUMNS = {
    nr: col('#', e => e.nr || '', t('# (number)')),
    title: col(t('Title'), e => songText(e.songName)),
    artist: col(t('Artist'), e => e.artist),
    singer: col(t('Singer'), e => singerText(e.singer)),
    pitch: col(t('Pitch'), e => e.tune),
    guitar: col(t('Gtr'), e => e.guitar, t('Gtr (guitar tuning)')),
    bass: col(t('Bass'), e => e.bass),
    key: col(t('Key##heading'), e => e.key, t('Key##column')),
    transpose: col(t('Transp.'), e => hasSheet(e) ? formatTranspose(e.transpose) : '', t('Transpose')),
    startNote: col(t('Start. note'), e => e.startNote, t('Starting note')),
    startBy: col(t('Starts'), e => e.startBy, t('Starts (who counts in)')),
    solos: col(t('Solos / info'), e => e.solos),
    // Uploaded CSV setlists only have the duration that also counts for the remaining time.
    dur: col(t('Length##column'), e => { const sec = e.durationSec || Math.round(parseDuration(e.duration)); return sec ? formatDuration(sec) : ''; }),
    // The metronome replaces it with the tempo set on the device.
    bpm: col(t('BPM'), e => isMetronomeStop(e) && e.bpm ? formatBpm(e.bpm) : ''),
    year: col(t('Year'), e => e.year || ''),
    genre: col(t('Genre'), e => e.genre),
    reserve: col(t('Res.'), e => (e.reserve || '').toLowerCase() === 'x' ? 'R' : '', t('Reserve')),
    comment: col(t('Comment'), e => e.comment),
};

const all = Object.keys(STAGE_COLUMNS);
const withoutSheets = all.filter(k => k !== 'transpose');
export const STAGE_VIEWS = {
    buehne: { available: withoutSheets, standard: ['title', 'singer', 'pitch', 'guitar'] },
    metronom: { available: withoutSheets, standard: ['title', 'singer', 'bpm'] },
    keyboard: { available: all, standard: ['title', 'singer', 'key', 'transpose'] },
};
