import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
    parseLength, formatLength, stageTitle, castText, countHint, filterSongs, sortSongs, toggleSinger, toPayload, emptySong, asNewVariant, castsWithoutLyrics,
} from '../ui/js/songbase-core.js';

const persons = new Map([[1, { id: 1, name: 'Mia' }], [3, { id: 3, name: 'Nora' }], [4, { id: 4, name: 'Ben' }]]);
const cast = (singers, mode = 'persons') => ({ id: 0, mode, singers, pitch: '', guitar: 'E', key: '', bass: '', startNote: '' });
const song = (id, title, artist, extra = {}) => ({
    id, title, artist, genre: 'Rock', kind: 'song', active: true, durationSec: 200, year: 2000, bpm: 100,
    solos: '', comment: '', casts: [cast([4])], ...extra,
});
const list = [
    song(1, 'Angels', 'Robbie Williams', { genre: 'Ballade', durationSec: 265 }),
    song(2, 'Angels (L)', 'Robbie Williams', { genre: 'Ballade', casts: [cast([3])], active: false }),
    song(3, 'Black Velvet', 'Alannah Myles', { casts: [cast([1]), cast([3, 4])], solos: 'Solo: Tim (L)' }),
    song(4, '!Moderation', '', { kind: 'filler', genre: '' }),
];

test('length parse and format', () => {
    assert.equal(parseLength('4:25'), 265);
    assert.equal(parseLength(' 90 '), 90);
    assert.equal(parseLength(''), 0);
    assert.equal(parseLength('4:75'), null);
    assert.equal(parseLength('abc'), null);
    assert.equal(formatLength(265), '4:25');
    assert.equal(formatLength(0), '');
});

test('stage title and cast text', () => {
    assert.equal(stageTitle('Angels', 'L'), 'Angels (L)');
    assert.equal(stageTitle('Angels', ' '), 'Angels');
    assert.equal(castText(cast([3, 4]), persons), 'Nora&Ben');
    assert.equal(castText(cast([], 'all'), persons), 'Alle');
    assert.equal(castText(cast([], 'none'), persons), '–');
});

test('filter', () => {
    const ids = opts => filterSongs(list, persons, opts).map(a => a.id);
    assert.deepEqual(ids({}), [1, 3, 4]);
    assert.deepEqual(ids({ status: 'all', query: 'angels' }), [1, 2]);
    assert.deepEqual(ids({ status: 'inactive' }), [2]);
    assert.deepEqual(ids({ singer: 3 }), [3]);
    assert.deepEqual(ids({ query: 'tim' }), [3]);
    assert.deepEqual(ids({ query: 'nora ben' }), [3]);
    assert.deepEqual(ids({ kind: 'fillers' }), [4]);
    assert.deepEqual(ids({ kind: 'songs', genre: 'Ballade' }), [1]);
});

test('sort', () => {
    assert.deepEqual(sortSongs(list, 'title').map(a => a.id), [4, 1, 2, 3]);
    assert.deepEqual(sortSongs(list, 'duration', -1).map(a => a.id)[0], 1);
    assert.deepEqual(sortSongs(list, 'artist').map(a => a.id), [4, 3, 1, 2]);
});

test('singer order and payload', () => {
    const c = cast([]);
    toggleSinger(c, 3); toggleSinger(c, 4);
    assert.deepEqual(c.singers, [3, 4]);
    toggleSinger(c, 3);
    assert.deepEqual(c.singers, [4]);

    const s = emptySong();
    Object.assign(s, { songTitle: 'Angels', variant: 'Akustik', year: '1997', bpm: '' });
    s.casts = [cast([4]), cast([1], 'all')];
    s.readiness = { 5: 'yes', 6: '' };
    const p = toPayload(s);
    assert.equal(p.title, 'Angels (Akustik)');
    assert.equal(p.year, 1997);
    assert.equal(p.bpm, 0);
    assert.deepEqual(p.casts.map(c => c.priority), [1, 2]);
    assert.deepEqual(p.casts[1].singers, []);
    assert.deepEqual(p.readiness, { 5: 'yes' });

    s.casts = [{ ...cast([4]), duet: true }, { ...cast([1, 4]), duet: true }];
    assert.deepEqual(toPayload(s).casts.map(c => c.duet), [false, true]); // a duet needs two singers

    const v = asNewVariant({ ...s, id: 9, title: 'Angels', casts: [{ ...cast([4]), id: 7 }], siblings: [1], transitionsTo: [2] });
    assert.equal(v.id, 0);
    assert.equal(v.casts[0].id, 0);
    assert.deepEqual(v.transitionsTo, []);
});

import { clickSelection, readinessCounts, valueCounts, bulkChange } from '../ui/js/songbase-core.js';

test('multi-selection', () => {
    const order = [4, 1, 2, 3];
    let r = clickSelection(new Set(), null, 1, order);
    assert.deepEqual([...r.selection], [1]);
    r = clickSelection(r.selection, r.anchor, 3, order, { toggle: true });
    assert.deepEqual([...r.selection].sort(), [1, 3]);
    assert.equal(r.anchor, 3);
    r = clickSelection(r.selection, r.anchor, 1, order, { toggle: true });
    assert.deepEqual([...r.selection], [3]);
    r = clickSelection(new Set([4]), 4, 2, order, { range: true });
    assert.deepEqual([...r.selection], [4, 1, 2]);
    assert.equal(r.anchor, 4);
    r = clickSelection(r.selection, 3, 3, order, { range: true, toggle: true });
    assert.deepEqual([...r.selection].sort(), [1, 2, 3, 4]);
    // A plain click on a selected row deselects it and keeps the others; on another row it selects only that one.
    r = clickSelection(new Set([1, 2]), 2, 1, order);
    assert.deepEqual([...r.selection], [2]);
    r = clickSelection(r.selection, r.anchor, 2, order);
    assert.deepEqual([...r.selection], []);
    r = clickSelection(new Set([1, 2]), 2, 3, order);
    assert.deepEqual([...r.selection], [3]);
    // Anchor no longer visible: behaves like a plain click.
    r = clickSelection(new Set([9]), 9, 2, order, { range: true });
    assert.deepEqual([...r.selection], [2]);
});

test('substitute filter and counts', () => {
    const songs = [
        song(1, 'A', 'x', { readiness: { 5: 'yes' } }),
        song(2, 'B', 'x', { readiness: {} }),
        song(3, 'C', 'x', { readiness: { 5: 'no' } }),
    ];
    assert.deepEqual(filterSongs(songs, persons, { sub: 5, subState: 'open' }).map(a => a.id), [2]);
    assert.deepEqual(filterSongs(songs, persons, { sub: 5, subState: 'yes' }).map(a => a.id), [1]);
    assert.deepEqual(readinessCounts(songs, 5), { yes: 1, open: 1, no: 1 });
    assert.deepEqual(valueCounts(songs, a => a.genre), [['Rock', 3]]);
});

test('bulk change body', () => {
    assert.equal(bulkChange({ readiness: { 5: '' }, genre: ' ' }), null);
    assert.deepEqual(bulkChange({ active: 'false', kind: 'filler', readiness: { 5: 'yes', 6: 'clear', 7: '' } }),
        { active: false, kind: 'filler', readiness: { 5: 'yes', 6: '' } });
});

test('count hint for casts with several singers', () => {
    assert.equal(countHint({ mode: 'persons', singers: [1], duet: false }), '');
    assert.equal(countHint({ mode: 'persons', singers: [1, 2], duet: true }), 'zählt je Sänger ½');
    assert.equal(countHint({ mode: 'persons', singers: [1, 2, 3], duet: true }), 'zählt je Sänger 1/3');
    assert.match(countHint({ mode: 'persons', singers: [1, 2], duet: false }), /nur für Stimme 1/);
});

test('column filters like a spreadsheet', async () => {
    const { filterColumns, columnValues, menuToHidden, activeColumnFilters } = await import('../ui/js/songbase-core.js');
    // Values with counts, empty cells last.
    assert.deepEqual(columnValues(list, persons, 'genre'), [{ value: 'Ballade', count: 2 }, { value: 'Rock', count: 1 }, { value: '', count: 1 }]);
    assert.deepEqual(columnValues(list, persons, 'c2').map(v => v.value), ['Nora&Ben', '']);
    // Lengths in time order, not as text.
    const lens = columnValues([song(1, 'a', '', { durationSec: 605 }), song(2, 'b', '', { durationSec: 65 })], persons, 'duration');
    assert.deepEqual(lens.map(v => v.value), ['1:05', '10:05']);
    // Hidden values remove the rows; except leaves a column out.
    const cols = { genre: new Set(['Ballade']), c1: new Set(['Nora']) };
    assert.deepEqual(filterColumns(list, persons, cols).map(a => a.id), [3, 4]);
    assert.deepEqual(filterColumns(list, persons, cols, 'genre').map(a => a.id), [1, 3, 4]);
    assert.equal(activeColumnFilters({ genre: new Set(), c1: new Set(['x']) }), 1);
    // Menu → hidden set: unticked values hidden; with a search only matching ticked ones stay.
    assert.deepEqual([...menuToHidden(['Rock', 'Pop', ''], new Set(['Rock', 'Pop']))], ['']);
    assert.deepEqual([...menuToHidden(['Rock', 'Pop', 'Punk'], new Set(['Rock', 'Pop', 'Punk']), 'p')].sort(), ['Rock']);
    // Values the menu did not show keep their state.
    assert.deepEqual([...menuToHidden(['Rock'], new Set(['Rock']), '', new Set(['Pop']))], ['Pop']);
    // Files column.
    assert.deepEqual(columnValues([song(1, 'a', '', { lyrics: 'x', audio: 'y' }), song(2, 'b', '')], persons, 'files').map(v => v.value), ['keine', 'Lyrics + MP3']);
});

test('editing a table cell', async () => {
    const { applyCell, cellValue, castKey, singerChoices, startNotes } = await import('../ui/js/songbase-core.js');
    const s = song(5, 'Zombie', 'The Cranberries', { casts: [cast([1]), cast([3, 4])] });
    assert.equal(cellValue(s, 'c2'), 'p:3,4');
    assert.equal(cellValue(s, 'duration'), '03:20');
    assert.equal(applyCell(s, 'duration', '03:20'), '');
    assert.equal(s.durationSec, 200);
    assert.equal(applyCell(s, 'duration', '4:05'), '');
    assert.equal(s.durationSec, 245);
    assert.match(applyCell(s, 'duration', '4:75'), /m:ss/);
    assert.equal(s.durationSec, 245);
    assert.equal(applyCell(s, 'title', ' Zombies '), '');
    assert.equal(applyCell(s, 'variant', 'L'), '');
    assert.equal(s.title, 'Zombies (L)');
    assert.equal(cellValue(s, 'title'), 'Zombies');
    assert.equal(cellValue(s, 'variant'), 'L');
    assert.match(applyCell(s, 'title', ' '), /leer/);
    assert.equal(applyCell(s, 'year', '1994'), '');
    assert.equal(s.year, 1994);
    assert.match(applyCell(s, 'year', '94'), /vierstellig/);
    assert.equal(applyCell(s, 'bpm', '84,5'), '');
    assert.equal(s.bpm, 84.5);
    assert.equal(applyCell(s, 'k2', ' Em '), '');
    assert.equal(s.casts[1].key, 'Em');
    assert.equal(startNotes(s), '');
    assert.equal(applyCell(s, 'n1', ' C '), '');
    assert.equal(applyCell(s, 'n2', 'C'), '');
    assert.equal(startNotes(s), 'C'); // same for both singers: shown once
    assert.equal(applyCell(s, 'n2', 'Gsus2'), '');
    assert.equal(cellValue(s, 'n2'), 'Gsus2');
    assert.equal(startNotes(s), 'C / Gsus2');
    assert.equal(applyCell(s, 'c1', 'p:4,1'), '');
    assert.deepEqual(s.casts[0].singers, [4, 1]);
    assert.equal(applyCell(s, 'c1', 'm:all'), '');
    assert.equal(s.casts[0].mode, 'all');
    assert.deepEqual(s.casts[0].singers, []);
    assert.equal(applyCell(s, 'c1', ''), ''); // removes the cast, the 2. becomes the 1.
    assert.equal(castKey(s.casts[0]), 'p:3,4');
    assert.equal(s.casts.length, 1);
    assert.match(applyCell(s, 'p2', 'hoch'), /2\. Sänger/);
    assert.equal(applyCell(s, 'c2', 'p:1'), '');
    assert.equal(s.casts.length, 2);
    assert.equal(s.casts[1].guitar, 'E');
    const empty = song(6, 'Neu', '', { casts: [] });
    assert.match(applyCell(empty, 'c2', 'p:1'), /1\. Sänger/);

    const people = new Map([
        [8, { id: 8, name: 'Emma', active: true, isMember: false, roles: ['vocal_f'] }],
        [1, { id: 1, name: 'Mia', active: true, isMember: true, roles: [] }],
        [3, { id: 3, name: 'Nora', active: true, isMember: true, roles: [] }],
        [4, { id: 4, name: 'Ben', active: true, isMember: true, roles: [] }],
        [7, { id: 7, name: 'Tom', active: true, isMember: false, roles: ['guitar'] }],
        [10, { id: 10, name: 'Hugo', active: true, isMember: true, roles: ['bass'] }], // only plays: no choice
    ]);
    const withSub = [...list, song(9, 'Aushilfe', '', { casts: [cast([8, 1])] })];
    const choices = singerChoices(withSub, people, ['p:7']).map(c => c.label);
    assert.deepEqual(choices, ['–', 'Ben', 'Mia', 'Nora', 'Tom', 'Nora&Ben', 'Alle', '?', 'ohne Gesang']);
});

test('several lyrics: every cast with vocals has to choose', () => {
    const solo = { ...cast([4]), lyricsId: 0 }, duet = { ...cast([3, 4]), lyricsId: 8 }, none = cast([], 'none');
    const s = song(1, 'Angels', '', { casts: [solo, duet, none], lyricsId: 7, lyricsTexts: [{ id: 7, title: 'Solo' }] });
    assert.deepEqual(castsWithoutLyrics(s), []); // a single text applies to all
    s.lyricsTexts.push({ id: 8, title: 'Duet' });
    assert.deepEqual(castsWithoutLyrics(s), [solo]);
    solo.lyricsId = 9; // removed since
    assert.deepEqual(castsWithoutLyrics(s), [solo]);
    solo.lyricsId = 7;
    assert.deepEqual(castsWithoutLyrics(s), []);
});
