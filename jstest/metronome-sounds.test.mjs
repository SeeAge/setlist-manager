import { test } from 'node:test';
import assert from 'node:assert/strict';
import { SOUNDS, soundSamples } from '../ui/js/metronome-sounds.js';

const RATE = 48000;
/** A-weighted level in dB of a click within 125 ms (time constant "fast"), like a sound level meter. */
export function loudness(samples) {
    const N = RATE / 8;
    let sum = 0;
    for (let k = 4; k < 1500; k++) { // 32 Hz to 12 kHz in 8 Hz steps
        let re = 0, im = 0;
        const w = 2 * Math.PI * k / N, c = 2 * Math.cos(w);
        let s1 = 0, s2 = 0; // Goertzel
        for (let i = 0; i < N; i++) { const s = (samples[i] || 0) + c * s1 - s2; s2 = s1; s1 = s; }
        re = s1 - s2 * Math.cos(w); im = s2 * Math.sin(w);
        const f2 = (k * RATE / N) ** 2;
        const a = 1.2589 * 12194 ** 2 * f2 * f2 / ((f2 + 20.6 ** 2) * Math.sqrt((f2 + 107.7 ** 2) * (f2 + 737.9 ** 2)) * (f2 + 12194 ** 2));
        sum += 2 * (re * re + im * im) / (N * N) * a * a;
    }
    return 10 * Math.log10(sum);
}

test('clicks stay within full scale and end silently', () => {
    for (const id of Object.keys(SOUNDS)) for (const sound of ['accent', 'normal', 'sub']) {
        const s = soundSamples(RATE, id, sound);
        const peak = s.reduce((m, v) => Math.max(m, Math.abs(v)), 0);
        assert.ok(peak <= 1 && peak > .2, `${id} ${sound} peak ${peak}`);
        assert.ok(Math.abs(s.at(-1)) < .01, `${id} ${sound} ends silently`);
    }
});

test('the penetrating sounds are clearly louder than the dry click', () => {
    const level = (id, sound) => loudness(soundSamples(RATE, id, sound));
    const table = Object.fromEntries(Object.keys(SOUNDS).map(id => [id, ['accent', 'normal'].map(s => +(level(id, s) - level('click', s)).toFixed(1))]));
    if (process.env.SHOW) console.log(table);
    for (const id of ['claves', 'rim']) {
        assert.ok(table[id][0] >= 3 && table[id][1] >= 3, `${id}: ${table[id]} dB over the click`);
    }
});

test('the relatives of the click are hard and dry', () => {
    const peakOf = s => s.reduce((m, v) => Math.max(m, Math.abs(v)), 0);
    for (const id of ['high', 'hard', 'snap']) {
        const s = soundSamples(RATE, id, 'accent');
        assert.ok(peakOf(s.slice(0, RATE * .001)) > .8, `${id}: full level within 1 ms`);
        assert.ok(peakOf(s.slice(RATE * .06)) < .06, `${id}: below -24 dB after 60 ms`);
    }
});
