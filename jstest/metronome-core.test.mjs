import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { clampBpm, stepBpm, formatBpm, signatureOf, patternOf, levelsFor, nextLevel, songConfig, storedConfig, Sequencer, TapTempo }
    from '../ui/js/metronome-core.js';
import { StageNavigator, isMetronomeStop } from '../ui/js/core.js';

test('tempo limits and steps', () => {
    assert.deepEqual([clampBpm(0), clampBpm('x'), clampBpm(5), clampBpm(999), clampBpm(92.54)], [null, null, 10, 400, 92.5]);
    assert.deepEqual([stepBpm(92.5, 1), stepBpm(92.5, -1), stepBpm(92, 1), stepBpm(92, -1), stepBpm(400, 1)], [93, 92, 93, 91, 400]);
    assert.deepEqual([formatBpm(92.5), formatBpm(null)], ['92,5', '–']);
});

test('sequencer: beats, accents, bars', () => {
    const seq = new Sequencer(10);
    const cfg = songConfig(120, { signature: '4/4' });
    const beats = Array.from({ length: 5 }, () => seq.next(cfg));
    assert.deepEqual(beats.map(b => b.time), [10, 10.5, 11, 11.5, 12]);
    assert.deepEqual(beats.map(b => [b.bar, b.beat]), [[0, 0], [0, 1], [0, 2], [0, 3], [1, 0]]);
    assert.deepEqual(beats.map(b => b.clicks[0].sound), ['accent', 'normal', 'normal', 'normal', 'accent']);
});

test('sequencer: subdivisions, muted beats, tempo change, bar limit', () => {
    const cfg = songConfig(60, { signature: '2/4', pattern: 'half', levels: ['accent', 'mute'] });
    const seq = new Sequencer(0, 1);
    assert.deepEqual(seq.next(cfg).clicks, [{ time: 0, sound: 'accent' }, { time: .5, sound: 'sub' }]);
    cfg.bpm = 120;
    const second = seq.next(cfg);
    assert.deepEqual([second.time, second.length, second.clicks], [1, .5, []]);
    assert.equal(seq.next(cfg), null);
    assert.equal(seq.time, 1.5, 'end of the last bar');
});

test('compound meters count dotted quarters', () => {
    const cfg = songConfig(60, { signature: '6/8', pattern: 'triplet' });
    const seq = new Sequencer(0);
    assert.equal(cfg.levels.length, 2);
    assert.equal(seq.next(cfg).clicks.length, 3);
    assert.equal(seq.next(cfg).time, 1);
    assert.equal(patternOf(signatureOf('6/8'), 'quarter').id, 'beat', 'no sixteenths in compound meters');
});

test('settings per song: only differences are stored, a new repertoire tempo wins', () => {
    assert.equal(storedConfig(songConfig(120)), null);
    const cfg = songConfig(120);
    cfg.bpm = 124;
    const stored = storedConfig(cfg);
    assert.equal(songConfig(120, stored).bpm, 124);
    assert.equal(songConfig(118, stored).bpm, 118);
    const own = storedConfig({ ...songConfig(0), bpm: 90 });
    assert.equal(songConfig(undefined, JSON.parse(JSON.stringify(own))).bpm, 90, 'tempo for a song without one');
    assert.deepEqual(levelsFor(signatureOf('3/4'), ['accent']), ['accent', 'normal', 'normal']);
    assert.equal(nextLevel('mute'), 'accent');
});

test('songs start in 1/4; accents stored under the former default 4/4 stay', () => {
    assert.equal(songConfig(120).signature.id, '1/4');
    assert.deepEqual(songConfig(120).levels, ['accent']);
    const old = songConfig(120, { levels: ['accent', 'mute', 'normal', 'mute'] });
    assert.deepEqual([old.signature.id, old.levels[1]], ['4/4', 'mute']);
    assert.equal(songConfig(120, storedConfig({ ...songConfig(120), signature: signatureOf('4/4'), levels: levelsFor(signatureOf('4/4')) })).signature.id, '4/4');
});

test('tap tempo', () => {
    const t = new TapTempo();
    assert.equal(t.tap(0), null);
    assert.equal(t.tap(500), 120);
    assert.equal(t.tap(1000), 120);
    assert.equal(t.tap(5000), null, 'starts over after a pause');
    assert.equal(t.tap(5600), 100);
    t.tap(6200);
    assert.equal(t.tap(6500), 200, 'faster tempo starts over');
});

test('metronome stops at songs without lyrics, not at fillers', () => {
    const nav = new StageNavigator([
        { songName: 'Set 1', isHeader: true }, { songName: '!Moderation' }, { songName: 'Instrumental' },
        { songName: 'Pause', isBreak: true }, { songName: 'A', lyricsFileName: 'A' }], isMetronomeStop);
    assert.equal(nav.position, 2);
    nav.forward(); nav.forward();
    assert.equal(nav.position, 3);
    assert.equal(nav.select(1), false);
});
