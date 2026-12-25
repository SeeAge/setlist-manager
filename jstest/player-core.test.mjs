import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chosenAudio, filesFor, recordingName, searchSongs, songsFor, buildTracks, nextAfterEnd, previousIndex, formatTime, formatBytes, startVolume } from '../ui/js/player-core.js';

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
    assert.equal(chosenAudio(entry, { Angels: '/api/media/7' }).url, '/api/media/7?v=1');
    assert.equal(chosenAudio(entry, { Angels: '/api/media/1' }).url, '/api/media/1?v=1', 'the copy on the device, not the newer file');
    assert.equal(chosenAudio(entry, { Angels: '/api/media/99' }).url, '/api/media/1?v=1', 'chosen recording no longer there');
    const [track] = buildTracks([entry], { Angels: '/api/media/7' });
    assert.deepEqual([track.audio.url, track.recordings.length], ['/api/media/7?v=1', 2]);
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
    assert.deepEqual(songsFor({ path: 'Zombie.mp3', songs: [2] }, songs).map(s => s.id), [2, 1, 3]);
});
