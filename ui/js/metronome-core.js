// Metronome logic without page and audio. Tested with `node --test`.
import { t } from './i18n.js';

export const BPM_MIN = 10, BPM_MAX = 400, BPM_DEFAULT = 120;

/** Tempo within the limits, at most one decimal (the repertoire may hold "92.5"). null = not a tempo. */
export function clampBpm(value) {
    const v = Number(value);
    if (!Number.isFinite(v) || v <= 0) return null;
    return Math.min(BPM_MAX, Math.max(BPM_MIN, Math.round(v * 10) / 10));
}
/** One step up or down lands on whole numbers: 92.5 → 93 or 92. */
export const stepBpm = (bpm, direction) =>
    clampBpm(direction > 0 ? Math.floor(bpm) + 1 : Math.ceil(bpm) - 1);
export const formatBpm = bpm => bpm ? String(bpm).replace('.', ',') : '–';

/**
 * Time signatures. The tempo always counts the beats: quarters in simple meters,
 * dotted quarters (three eighths) in compound meters (3/8, 6/8, 9/8, 12/8).
 */
export const SIGNATURES = [
    { id: '1/4', beats: 1 }, { id: '2/4', beats: 2 }, { id: '3/4', beats: 3 }, { id: '4/4', beats: 4 },
    { id: '5/4', beats: 5 }, { id: '7/4', beats: 7 },
    { id: '3/8', beats: 1, compound: true }, { id: '6/8', beats: 2, compound: true },
    { id: '9/8', beats: 3, compound: true }, { id: '12/8', beats: 4, compound: true },
];
/** Clicks within a beat, as fractions of the beat. */
export const PATTERNS = {
    simple: [
        { id: 'beat', name: t('Quarter notes'), at: [0] },
        { id: 'half', name: t('Eighth notes'), at: [0, 1 / 2] },
        { id: 'triplet', name: t('Triplets'), at: [0, 1 / 3, 2 / 3] },
        { id: 'shuffle', name: t('Shuffle'), at: [0, 2 / 3] },
        { id: 'quarter', name: t('Sixteenth notes'), at: [0, 1 / 4, 2 / 4, 3 / 4] },
    ],
    compound: [
        { id: 'beat', name: t('Dotted quarters'), at: [0] },
        { id: 'triplet', name: t('Eighth notes'), at: [0, 1 / 3, 2 / 3] },
        { id: 'shuffle', name: t('Quarter + eighth'), at: [0, 2 / 3] },
    ],
};
/** Songs start in 1/4, every beat sounds the same. */
export const DEFAULT_SIGNATURE = '1/4';
export const signatureOf = id => SIGNATURES.find(s => s.id === id) || signatureOf(DEFAULT_SIGNATURE);
export const patternsOf = signature => signature.compound ? PATTERNS.compound : PATTERNS.simple;
export const patternOf = (signature, id) => patternsOf(signature).find(p => p.id === id) || patternsOf(signature)[0];

export const LEVELS = ['accent', 'normal', 'mute'];
export const nextLevel = level => LEVELS[(LEVELS.indexOf(level) + 1) % LEVELS.length];
/** Accent on the one, unless the song has its own accents for this number of beats. */
export function levelsFor(signature, stored) {
    if (Array.isArray(stored) && stored.length === signature.beats && stored.every(l => LEVELS.includes(l))) return [...stored];
    return Array.from({ length: signature.beats }, (_, i) => i ? 'normal' : 'accent');
}

/**
 * Metronome settings of a song: the tempo from the repertoire plus what the drummer changed on this device.
 * A changed tempo only holds as long as the repertoire still has the tempo it was changed from.
 */
export function songConfig(repertoireBpm, stored = {}) {
    const base = clampBpm(repertoireBpm);
    const own = (stored.base ?? null) === base ? clampBpm(stored.bpm) : null;
    // The default used to be 4/4 and was not stored: four accents without a signature belong to it.
    const signature = signatureOf(stored.signature ?? (stored.levels?.length === 4 ? '4/4' : undefined));
    return {
        base, bpm: own ?? base, signature,
        pattern: patternOf(signature, stored.pattern),
        levels: levelsFor(signature, stored.levels),
    };
}
/** What to store for a song; null when nothing differs from the defaults. */
export function storedConfig(cfg) {
    const out = {};
    if (cfg.bpm !== cfg.base) { out.bpm = cfg.bpm; out.base = cfg.base; }
    if (cfg.signature.id !== DEFAULT_SIGNATURE) out.signature = cfg.signature.id;
    if (cfg.pattern.id !== 'beat') out.pattern = cfg.pattern.id;
    if (cfg.levels.join() !== levelsFor(cfg.signature).join()) out.levels = cfg.levels;
    return Object.keys(out).length ? out : null;
}

/** Produces beat after beat. Reads the config for every beat, so changes apply from the next beat on. */
export class Sequencer {
    /** start: time of the first beat in seconds; limitBars: stop after so many bars (0 = never). */
    constructor(start, limitBars = 0) {
        this.time = start;
        this.limitBars = limitBars;
        this.bar = 0;
        this.beat = 0;
    }
    /** { time, bar, beat, level, length, clicks: [{ time, sound }] }, or null after the last bar. */
    next(cfg) {
        if (this.beat >= cfg.signature.beats) { this.beat = 0; this.bar++; }
        if (this.limitBars && this.bar >= this.limitBars) return null;
        const length = 60 / cfg.bpm;
        const level = cfg.levels[this.beat] || 'normal';
        const time = this.time;
        const clicks = level === 'mute' ? []
            : cfg.pattern.at.map(f => ({ time: time + f * length, sound: f ? 'sub' : level }));
        const out = { time, bar: this.bar, beat: this.beat, level, length, clicks };
        this.time += length;
        this.beat++;
        return out;
    }
}

/** Tap tempo: average of the last taps. A pause or a clearly different tempo starts over. */
export class TapTempo {
    constructor() { this.taps = []; }
    /** t in ms. Returns the tempo from the second tap on, else null. */
    tap(t) {
        const n = this.taps.length;
        if (n) {
            const gap = t - this.taps[n - 1];
            const average = n > 1 ? (this.taps[n - 1] - this.taps[0]) / (n - 1) : gap;
            if (gap > 2500 || gap > average * 1.6) this.taps = [];
            else if (gap < average * 0.6) this.taps = [this.taps[n - 1]];
        }
        this.taps.push(t);
        if (this.taps.length > 9) this.taps.shift();
        const count = this.taps.length - 1;
        return count ? clampBpm(Math.round(60000 * count / (this.taps[count] - this.taps[0]))) : null;
    }
}
