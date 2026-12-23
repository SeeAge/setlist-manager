// Click sounds of the metronome, computed instead of loaded: no files, works offline.
// To cut through drums a click needs energy between 2 and 5 kHz, where the ear is most sensitive, and a few
// more milliseconds than a dry click; claves and rimshot are made for that. Tested with `node --test`.
import { t } from './i18n.js';

/** Per set: frequency in Hz and decay in s for accent, normal beat and subdivision; gain relative to the accent;
 *  attack in s (default 1 ms). */
export const SOUNDS = {
    click: { name: t('Click'), accent: [1800, .018], normal: [1200, .018], sub: [900, .012], gain: { normal: .75, sub: .4 },
        wave: p => Math.tanh(4 * Math.sin(p)) },
    // Relatives of the click (hard attack, hardly any ring): at full level almost at once, gone after a few ms.
    high: { name: t('High click'), accent: [3200, .016], normal: [2300, .016], sub: [1800, .01], gain: { normal: .9, sub: .4 },
        attack: .0002, wave: p => Math.tanh(5 * Math.sin(p)) },
    hard: { name: t('Hard click'), accent: [2400, .02], normal: [1700, .02], sub: [1300, .012], gain: { normal: .9, sub: .4 },
        attack: .0002, wave: (p, noise, t) => Math.tanh(9 * (Math.sin(p) + .5 * Math.sin(2 * p) + 1.5 * noise * Math.exp(-t / .002))) },
    snap: { name: t('Snap'), accent: [2800, .017], normal: [2000, .017], sub: [1500, .01], gain: { normal: .9, sub: .4 },
        attack: .0002, wave: (p, noise) => Math.tanh(12 * (Math.sin(p) + 1.2 * noise)) },
    wood: { name: t('Wood'), accent: [1150, .035], normal: [820, .035], sub: [620, .02], gain: { normal: .75, sub: .4 },
        wave: p => .7 * Math.sin(p) + .3 * Math.sin(2.7 * p) },
    beep: { name: t('Beep'), accent: [1760, .07], normal: [880, .07], sub: [660, .035], gain: { normal: .75, sub: .4 },
        wave: p => Math.sin(p) },
    claves: { name: t('Claves'), accent: [3100, .045], normal: [2400, .045], sub: [2400, .02], gain: { normal: .9, sub: .45 },
        wave: p => Math.tanh(3 * Math.sin(p)) },
    rim: { name: t('Rimshot'), accent: [2100, .055], normal: [1600, .055], sub: [1600, .018], gain: { normal: .9, sub: .45 },
        wave: (p, noise, t) => Math.tanh(4 * (Math.sin(p) + .6 * Math.sin(1.83 * p) + 1.5 * noise * Math.exp(-t / .012))) },
};

/** Samples of one click. sound: 'accent' | 'normal' | 'sub'. Peak is at most 1. */
export function soundSamples(sampleRate, setId, sound) {
    const set = SOUNDS[setId];
    const [freq, decay] = set[sound];
    const gain = set.gain[sound] ?? 1;
    const n = Math.ceil(sampleRate * decay * 6);
    const out = new Float32Array(n);
    let seed = 1; // fixed noise: every hit sounds the same
    for (let i = 0; i < n; i++) {
        const t = i / sampleRate;
        seed = (seed * 16807) % 2147483647;
        const noise = seed / 1073741823.5 - 1;
        const attack = Math.min(1, t / (set.attack ?? .001)), release = Math.min(1, (n - i) / 64);
        out[i] = set.wave(2 * Math.PI * freq * t, noise, t) * gain * attack * release * Math.exp(-t / decay);
    }
    return out;
}
