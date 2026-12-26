import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chosenAudio, filesFor, recordingName, searchSongs, shortName, songsFor, buildTracks, nextAfterEnd, previousIndex, formatTime, formatBytes, startVolume, passage, passageStep, nextPassageName, formatTenths } from '../ui/js/player-core.js';

const a = (url, size = 1) => ({ url, size });
const entries = [
    { songName: 'Set 1', isHeader: true },
    { songName: 'Angels', singer: 'Mia', artist: 'Robbie Williams', audio: a('/api/media/1?v=1') },
    { songName: 'Ohne MP3', singer: 'Nora' },
    { songName: 'Pause (20 min)', isBreak: true, duration: '20:00' },
    { songName: 'Zugabe', isHeader: true },
    { songName: 'Black Velvet', singer: 'Lena', reserve: 'x', audio: a('/api/media/2?v=1') },
];

test('tracks keep the setlist order and skip rows without MP3', () => {
    const t = buildTracks(entries);
    assert.deepEqual(t.map(x => [x.row, x.section, x.title, x.reserve]), [[1, 'Set 1', 'Angels', false], [5, 'Zugabe', 'Black Velvet', true]]);
    assert.equal(t[0].artist, 'Robbie Williams');
});

test('after the end: next, repeat, stop', () => {
    assert.equal(nextAfterEnd(0, 2, false), 1);
    assert.equal(nextAfterEnd(1, 2, false), -1);
    assert.equal(nextAfterEnd(1, 2, true), 1);
});

test('back restarts after 3 seconds', () => {
    assert.deepEqual(previousIndex(2, 10), { index: 2, restart: true });
    assert.deepEqual(previousIndex(2, 1), { index: 1, restart: false });
    assert.deepEqual(previousIndex(0, 1), { index: 0, restart: true });
});

test('formats', () => {
    assert.equal(formatTime(62), '1:02');
    assert.equal(formatTime(3723), '1:02:03');
    assert.equal(formatTime(NaN), '0:00');
    assert.equal(formatBytes(5 * 1024 * 1024), '5 MB');
    assert.equal(formatBytes(0), '0 MB');
});

test('the volume starts at 50 % until the slider was moved on this device', () => {
    assert.equal(startVolume(null), 0.5);
    assert.equal(startVolume('kaputt'), 0.5);
    assert.equal(startVolume('0.8'), 0.8);
    assert.equal(startVolume('0'), 0);
    assert.equal(startVolume('7'), 1);
});

test('the chosen recording plays, otherwise the default one', () => {
    const recordings = [{ ...a('/api/media/1?v=2'), kind: 'original', name: 'Angels' }, { ...a('/api/media/7?v=1'), kind: 'transposed', label: '-1HT' }];
    const entry = { songName: 'Angels', audio: a('/api/media/1?v=1'), recordings };
    assert.equal(chosenAudio(entry).url, '/api/media/1?v=1');
    assert.equal(chosenAudio(entry, { 'Angels|/api/media/1': '/api/media/7' }).url, '/api/media/7?v=1');
    assert.equal(chosenAudio(entry, { 'Angels|/api/media/1': '/api/media/1' }).url, '/api/media/1?v=1', 'the copy on the device, not the newer file');
    assert.equal(chosenAudio(entry, { 'Angels|/api/media/1': '/api/media/99' }).url, '/api/media/1?v=1', 'chosen recording no longer there');
    const [track] = buildTracks([entry], { 'Angels|/api/media/1': '/api/media/7' });
    assert.deepEqual([track.audio.url, track.recordings.length], ['/api/media/7?v=1', 2]);
    const lower = { ...entry, audio: a('/api/media/7?v=1') };
    assert.equal(chosenAudio(lower, { 'Angels|/api/media/1': '/api/media/1' }).url, '/api/media/7?v=1', 'a choice for one pitch does not hold for another');
});

test('a track tells when no recording has the pitch of the setlist, unless another one was chosen', () => {
    const entry = { songName: 'Angels', tune: '-2HT', pitchMissing: true, audio: a('/api/media/1?v=1'), recordings: [a('/api/media/1?v=1'), a('/api/media/7?v=1')] };
    const missing = choices => buildTracks([entry], choices)[0].missingPitch;
    assert.deepEqual([missing(), missing({ 'Angels|/api/media/1': '/api/media/7' })], ['-2HT', '']);
});

test('names of recordings: kind, and label or file name where needed', () => {
    const list = [{ kind: 'original', name: 'A' }, { kind: 'transposed', label: '-1HT' }, { kind: 'voice', name: 'B' }, { kind: 'voice', name: 'C' }];
    assert.deepEqual(list.map(r => recordingName(r, list)), ['Original', 'Transponiert · -1HT', 'Zweitstimme · B', 'Zweitstimme · C']);
});

test('search on the audio page finds title, artist and files', () => {
    const songs = [{ title: 'Angels', artist: 'Robbie Williams', recordings: [{ path: 'Karaoke/x.mp3' }] }, { title: 'Africa', artist: 'Toto', recordings: [] }];
    const found = text => searchSongs(songs, text).map(s => s.title);
    assert.deepEqual([found(''), found('robbie ang'), found('karaoke'), found('toto x')], [['Angels', 'Africa'], ['Angels'], ['Angels'], []]);
});

test('a passage: start and end in any order of tapping', () => {
    assert.deepEqual(passage(10, null, 'start', 100), { start: 10, end: null });
    assert.deepEqual(passage(10, 20, 'end', 100), { start: 10, end: 20 });
    assert.deepEqual(passage(null, 20, 'end', 100), { start: 0, end: 20 }); // from the beginning
    assert.deepEqual(passage(30, 20, 'start', 100), { start: 30, end: null }); // a new one further on
    assert.equal(passage(10, 5, 'end', 100), null);
    assert.equal(passage(19.8, 20, null, 100), null);
    assert.deepEqual(passage(-0.5, 101, null, 100), { start: 0, end: 100 });
});

test('a passage jumps back at its end, timed for the last half second', () => {
    assert.deepEqual(passageStep(5, 10), { jump: false, wait: null });
    assert.equal(Math.round(passageStep(9.8, 10).wait), 200);
    assert.equal(Math.round(passageStep(9.8, 10, 2).wait), 100);
    assert.equal(passageStep(10, 10).jump, true);
    assert.equal(passageStep(50, 10).jump, true);
});

test('names and times of passages', () => {
    assert.equal(nextPassageName([{ name: 'Stelle 1' }, { name: 'Refrain' }, { name: 'Stelle 3' }], 'Stelle'), 'Stelle 2');
    assert.equal(formatTenths(62.46), '1:02,5');
    assert.equal(formatTenths(59.97), '1:00,0');
});

test('a file can be assigned to several songs', () => {
    const rec = (path, linked = true) => ({ path, linked, kind: 'original' });
    const songs = [
        { id: 1, songId: 1, active: true, title: 'Angels', recordings: [rec('Angels.mp3'), rec('gone.mp3', false)] },
        { id: 2, songId: 2, active: true, title: 'I Will Survive', recordings: [rec('Survive.mp3')] },
        { id: 3, songId: 2, active: true, title: 'I Will Survive (short)', recordings: [] },
        { id: 4, songId: 4, active: false, title: 'Old', recordings: [rec('Survive.mp3')] },
    ];
    const free = [{ path: 'Zombie.mp3', kind: 'original', songs: [] }, { path: 'Survive live.mp3', kind: 'live', songs: [3] }];
    assert.deepEqual(filesFor(songs[2], free, songs).map(f => [f.path, f.usedBy]),
        [['Survive live.mp3', []], ['Survive.mp3', ['I Will Survive', 'Old']], ['Zombie.mp3', []], ['Angels.mp3', ['Angels']]]);
    assert.deepEqual(filesFor(songs[1], free, songs).map(f => f.path), ['Zombie.mp3', 'Survive live.mp3', 'Angels.mp3']);
    assert.deepEqual(songsFor({ path: 'Survive.mp3', songs: [] }, songs).map(s => s.id), [3, 1]);
    assert.deepEqual(songsFor({ path: 'Zombie.mp3', songs: [2] }, songs).map(s => s.id), [2, 1, 3, 4]); // no longer in the repertoire: last
    assert.deepEqual(songsFor({ path: 'Old.mp3', songs: [4] }, songs).map(s => s.id), [4, 1, 2, 3]);
});

test('short names on the audio page leave out title, artist and kind', () => {
    const song = { title: 'Angels', artist: 'Robbie Williams' };
    for (const [kind, path, want, label, other] of [
        ['original', 'Angels - Robbie Williams.mp3', 'Original'],
        ['original', 'app:/Angels (Radio Cut) - Robbie Williams.mp3', 'Radio Cut'],
        ['original', 'Angels (Live) (Short) - Robbie Williams.mp3', 'Live · Short'],
        ['original', 'Angels (Robbie Williams).mp3', 'Original'],
        ['original', 'Angels (Duett).mp3', 'Original', '', { title: 'Angels (Duett)' }],
        ['original', 'Live Is Life (Live).mp3', 'Live', '', { title: 'Live Is Life' }],
        ['original', "(I Can't Get No) Satisfaction.mp3", 'Original', '', { title: 'I Can’t Get No Satisfaction' }],
        ['transposed', 'Angels - Robbie Williams -1HT.mp3', '-1HT', '-1HT'],
        ['transposed', 'Angels (Short) - Robbie Williams −1 HT.mp3', '-1HT · Short', '-1HT'],
        ['transposed', 'Angels tiefer.mp3', 'Transponiert'],
        ['live', 'Angels (Probe) - Robbie Williams.mp3', 'Probe'],
        ['live', 'Angels (Probe 12.05.2026).mp3', 'Probe · 12.05.2026', '12.05.2026'],
        ['live', 'Angels (Gig 2026-05-12 -1HT).mp3', 'Auftritt · -1HT · 2026-05-12', '2026-05-12 -1HT'],
        ['live', 'Angels (Short) - Probe Mai.mp3', 'Probe · Mai · Short', 'Mai'],
        ['live', 'Auftritte/2026/Angels.mp3', 'Auftritt'],
        ['live', 'Auftritte/Angels (Probe).mp3', 'Probe'],
        ['live', 'Probe und Auftritt/Angels.mp3', 'Probe/Auftritt'],
        ['live', 'Angels (Mitschnitt).mp3', 'Mitschnitt'],
        ['live', 'Proberaum/Angels.mp3', 'Probe · mit Anna', 'mit Anna'],
        ['live', 'Proberaum/Angels.mp3', 'Probe im Mai', 'Probe im Mai'],
        ['karaoke', 'Angels (Karaoke) - Robbie Williams.mp3', 'Original'],
        ['karaoke', 'Karaoke/Angels (Karaoke Version) -1HT.mp3', '-1HT', '-1HT'],
        ['karaoke', 'Angels (Karaoke -1HT).mp3', '-1HT', '-1HT'],
        ['voice', 'Angels (Zweitstimme Anna -1HT).mp3', '-1HT · Anna', 'Anna -1HT'],
        ['voice', 'Zweitstimmen/Angels.mp3', 'Zweitstimme'],
    ]) assert.equal(shortName({ kind, path, label }, other || song), want, `${kind}: ${path}`);
});
