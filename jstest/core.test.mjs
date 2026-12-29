import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { StageNavigator, isSheetStop, formatTranspose, parseDuration, remainingSeconds, singerColor, singerParts, titleParts, guitarColor, formatHours, formatMinutes, isEditorSetlist, songGaps, shortList, returnSetlist, stageDiffers, sortByGig, isoDate, takeSheetBackgrounds }
    from '../ui/js/core.js';
import { colorOnWhite } from '../ui/js/lyrics-view.js';

const song = (name, duration = '', reserve = '') => ({ songName: name, lyricsFileName: name, duration, reserve });
const sample = () => [
    { songName: 'Set 1', isHeader: true }, // 0
    song('A'),                             // 1
    song('B'),                             // 2
    { songName: 'Pause' },                 // 3 no lyrics
    song('!Filler'),                       // 4
    song('C'),                             // 5
    { songName: 'Set 2', isHeader: true }, // 6
];

test('starts at the first song with the list shown', () => {
    const nav = new StageNavigator(sample());
    assert.equal(nav.position, 1);
    assert.equal(nav.end, 5);
    assert.equal(nav.lyricsOpen, false);
});

test('forward toggles lyrics and moves to the next song', () => {
    const nav = new StageNavigator(sample());
    nav.forward();
    assert.deepEqual([nav.lyricsOpen, nav.position], [true, 1]);
    nav.forward();
    assert.deepEqual([nav.lyricsOpen, nav.position], [false, 2]);
    nav.forward(); nav.forward();
    assert.equal(nav.position, 4, 'skips the row without lyrics');
    for (let i = 0; i < 5; i++) nav.forward();
    assert.equal(nav.position, 5, 'stays at the last song');
});

test('back closes lyrics, then opens the previous song', () => {
    const nav = new StageNavigator(sample());
    nav.select(4);
    nav.back();
    assert.deepEqual([nav.lyricsOpen, nav.position], [false, 4]);
    nav.back();
    assert.deepEqual([nav.lyricsOpen, nav.position], [true, 2]);
    nav.back(); nav.back(); nav.back(); nav.back();
    assert.equal(nav.position, 1, 'never before the first song');
});

test('next skips one filler', () => {
    const nav = new StageNavigator(sample());
    nav.select(2);
    assert.equal(nav.next.songName, 'Pause');
    assert.equal(new StageNavigator([song('A'), song('!F'), song('B')]).next.songName, 'B');
});

test('select ignores rows without lyrics', () => {
    const nav = new StageNavigator(sample());
    assert.equal(nav.select(3), false);
    assert.equal(nav.select(0), false);
    assert.equal(nav.lyricsOpen, false);
});

test('durations and remaining time', () => {
    assert.equal(Math.round(parseDuration('0.002083333')), 180);
    assert.equal(Math.round(parseDuration('0,001388889')), 120);
    assert.equal(parseDuration('4:00'), 240);
    assert.equal(parseDuration('1:02:03'), 3723);
    assert.equal(parseDuration(''), 0);
    const list = [song('A', '0.002083333'), song('B', '0,001388889', 'x'), song('C', '4:00'),
        { songName: 'Reserve' }, song('D', '0:05:00')];
    assert.equal(Math.round(remainingSeconds(list, 0)), 420);
    assert.equal(Math.round(remainingSeconds(list, 1)), 240);
});

test('colors and formatting', () => {
    const s = { singers: [{ match: 'Ben', color: '#0F0' }], guitars: [{ match: 'DD', color: '#00F' }] };
    assert.equal(singerColor(s, 'Ben + Mia'), '#0F0');
    assert.equal(singerColor(s, 'Lena'), '#FFFFFF');
    assert.equal(guitarColor(s, 'DD'), '#00F');
    assert.equal(guitarColor(s, 'DDs'), null);
    assert.equal(formatHours(3 * 3600 + 25 * 60 + 59), '03:25');
    assert.equal(formatMinutes(3 * 60 + 7), '03:07');
});

test('breaks are stops with their own card and count in the remaining time', () => {
    const entries = [
        { songName: 'Set 1', isHeader: true },
        song('A', '4:00'),
        { songName: 'Pause (20 min)', duration: '20:00', isBreak: true },
        { songName: 'Set 2', isHeader: true },
        song('B', '3:00'),
    ];
    const nav = new StageNavigator(entries);
    assert.equal(nav.position, 1);
    assert.equal(nav.remaining, 27 * 60);
    nav.forward(); nav.forward(); // close A, move on
    assert.equal(nav.position, 2);
    assert.equal(nav.next.songName, 'B'); // set header skipped
    nav.forward();
    assert.equal(nav.lyricsOpen, true); // break card
    nav.forward(); nav.forward();
    assert.equal(nav.position, 4);
    nav.back();
    assert.equal(nav.position, 4); // lyrics closed
    nav.back();
    assert.deepEqual([nav.position, nav.lyricsOpen], [2, true]);
    assert.equal(new StageNavigator(entries).select(2), true);
});

test('stepZoom: steps of 10 % between 50 % and 300 %', async () => {
    const { stepZoom } = await import('../ui/js/core.js');
    assert.equal(stepZoom(1, 1), 1.1);
    assert.equal(stepZoom(1.1, -1), 1);
    assert.equal(stepZoom(0.5, -1), 0.5);
    assert.equal(stepZoom(3, 1), 3);
    assert.equal(stepZoom(NaN, 1), 1.1);
    assert.equal(stepZoom(1.2000000001, 1), 1.3);
});

test('classifyTouch and isDoubleTap: swipes, taps, scrolling', async () => {
    const { classifyTouch, isDoubleTap } = await import('../ui/js/core.js');
    const p = (x, y, t) => ({ x, y, t });
    assert.equal(classifyTouch(p(500, 300, 0), p(380, 310, 200)), 'left');
    assert.equal(classifyTouch(p(300, 300, 0), p(420, 280, 200)), 'right');
    assert.equal(classifyTouch(p(300, 300, 0), p(303, 302, 100)), 'tap');
    assert.equal(classifyTouch(p(300, 600, 0), p(340, 300, 300)), null); // scrolling
    assert.equal(classifyTouch(p(300, 300, 0), p(420, 300, 1500)), null); // too slow
    assert.equal(isDoubleTap(p(300, 300, 0), p(310, 305, 250)), true);
    assert.equal(isDoubleTap(p(300, 300, 0), p(310, 305, 500)), false);
    assert.equal(isDoubleTap(p(300, 300, 0), p(400, 300, 200)), false);
    assert.equal(isDoubleTap(null, p(400, 300, 200)), false);
});

test('editor setlists and uploaded CSV setlists are told apart by id', () => {
    assert.ok(isEditorSetlist('e1'));
    assert.ok(isEditorSetlist('e240'));
    for (const id of ['1a2b3c4d5e6f', 'e3a4b5c6d7e8', 'e12345678901', '']) assert.ok(!isEditorSetlist(id), id);
});

test('keyboard stops at songs with a sheet and at breaks', () => {
    const nav = new StageNavigator([
        { songName: 'Set 1', isHeader: true }, { songName: 'Ohne', lyricsFileName: 'x' }, { songName: 'A', sheetId: 4 },
        { songName: 'Pause', isBreak: true }, { songName: 'B', sheetId: 7 }], isSheetStop);
    assert.equal(nav.current.songName, 'A');
    const seen = [];
    for (let i = 0; i < 5; i++) { nav.forward(); seen.push(`${nav.current.songName}${nav.lyricsOpen ? '+' : ''}`); }
    assert.deepEqual(seen, ['A+', 'Pause', 'Pause+', 'B', 'B+']);
});

test('songGaps names each song without lyrics, sheet or tempo once', () => {
    const gaps = songGaps([
        { songName: 'Set 1', isHeader: true }, { songName: 'A', lyricsFileName: 'A', sheetId: 1, bpm: 120 },
        { songName: 'B' }, { songName: '!Gitarrenwechsel' }, { songName: 'C', lyricsFileName: 'C', bpm: 90 },
        { songName: 'Pause', isBreak: true }, { songName: 'B', reserve: 'x' }], ['C']);
    assert.deepEqual(gaps, { songs: 3, lyrics: ['B', 'C'], sheets: ['B', 'C'], bpm: ['B'] });
    assert.deepEqual(songGaps([{ songName: 'M', isMedley: true }]), { songs: 1, lyrics: ['M'], sheets: ['M'], bpm: [] }, 'medleys need no tempo');
    assert.deepEqual(songGaps([]), { songs: 0, lyrics: [], sheets: [], bpm: [] });
});

test('shortList names a few titles and counts the rest', () => {
    assert.equal(shortList(['A', 'B', 'C']), 'A, B, C');
    assert.equal(shortList(['A', 'B', 'C', 'D'], 2), 'A, B und 2 weiteren');
    assert.equal(shortList(['A', 'B', 'C'], 2), 'A, B, C', 'never "und 1 weiteren"');
});

test('transpose is shown with sign, unknown as question mark', () => {
    assert.deepEqual([-2, 0, 1, undefined, null].map(formatTranspose), ['−2', '0', '+1', '?', '?']);
});

test('returnSetlist: the Repertoire leads back to the setlist the user came from', () => {
    const walk = (...hashes) => hashes.reduce(returnSetlist, null);
    assert.equal(walk('#/editor/12', '#/songs'), '12');
    assert.equal(walk('#/editor/12', '#/songs/5', '#/lyrics/3', '#/people'), '12');
    assert.equal(walk('#/editor/12', '#/songs', '#/editor/7', '#/songs'), '7');
    assert.equal(walk('#/songs'), null);
    for (const elsewhere of ['', '#/', '#/editor', '#/editor?template=12', '#/vocals/e12', '#/print/12/normal']) {
        assert.equal(walk('#/editor/12', elsewhere, '#/songs'), null, elsewhere);
    }
});

test('singerParts: every singer in their own color, the & neutral', () => {
    const settings = { singers: [{ match: 'Mia', color: '#f00' }, { match: 'Ben', color: '#0f0' }] };
    assert.deepEqual(singerParts(settings, 'Mia&Ben'), [{ text: 'Mia', color: '#f00' }, { text: '&', color: null }, { text: 'Ben', color: '#0f0' }]);
    assert.deepEqual(singerParts(settings, 'Ben & Paula').map(p => p.color), ['#0f0', null, '#FFFFFF']);
    assert.deepEqual(singerParts(settings, 'Alle'), [{ text: 'Alle', color: '#FFFFFF' }]);
    assert.deepEqual(singerParts(settings, undefined), []);
});

test('titleParts: only a duet divides the title among its singers', () => {
    const settings = { singers: [{ match: 'Mia', color: '#f00' }, { match: 'Ben', color: '#0f0' }] };
    const parts = (title, singer, duet) => titleParts(settings, title, { singer, duet }).map(p => [p.text, p.color]);
    assert.deepEqual(parts('Harbor Lights', 'Mia&Ben', true), [['Harbor ', '#f00'], ['Lights', '#0f0']]);
    assert.deepEqual(parts('Shallow', 'Mia&Ben', true), [['Shal', '#f00'], ['low', '#0f0']]);
    assert.deepEqual(parts('One Two Three', 'Mia&Ben&Mia', true).map(p => p[0]), ['One ', 'Two ', 'Three']);
    assert.deepEqual(parts('Harbor Lights, Some Long Artist', 'Mia&Ben', true).map(p => p[0]), ['Harbor ', 'Lights, Some Long Artist']);
    assert.deepEqual(parts('Harbor Lights (Duett)', 'Mia&Ben', true).map(p => p[0]), ['Harbor ', 'Lights']); // the colors say it
    assert.deepEqual(parts('Harbor Lights (Duet), Artist', 'Mia&Ben', true).map(p => p[0]), ['Harbor ', 'Lights, Artist']);
    assert.deepEqual(parts('Harbor Lights (Duett)', 'Mia', false).map(p => p[0]), ['Harbor Lights (Duett)']);
    assert.deepEqual(parts('X', 'Mia&Ben', true), [['X', '#f00']]);
    assert.deepEqual(parts('Harbor Lights', 'Mia&Ben', false), [['Harbor Lights', '#f00']]);
    assert.deepEqual(parts('Harbor Lights', 'Alle', false), [['Harbor Lights', '#FFFFFF']]);
});

test('stageDiffers: tells when a copy on the device shows another setlist than the server', () => {
    const server = () => ({ name: 'Gig', entries: [{ songName: 'A', singer: 'Mia', guitar: 'E', bpm: 100, transpose: 0 }, { songName: 'B', singer: '' }] });
    const changed = change => { const s = server(); change(s); return s; };
    const copy = { ...server(), columnFields: true, sheetsSaved: true };
    assert.equal(stageDiffers(copy, server()), false);
    assert.equal(stageDiffers(copy, changed(s => { s.entries[1].isHeader = false; s.entries[1].bpm = 0; })), false); // empty is empty
    assert.equal(stageDiffers(copy, changed(s => s.entries.push({ songName: 'C', singer: '' }))), true);
    assert.equal(stageDiffers(copy, changed(s => s.entries.reverse())), true);
    assert.equal(stageDiffers(copy, changed(s => { s.entries[0].singer = 'Lena'; })), true);
    assert.equal(stageDiffers(copy, changed(s => { s.entries[0].bpm = 104; })), true);
    assert.equal(stageDiffers(copy, changed(s => { delete s.entries[0].transpose; })), true);
    assert.equal(stageDiffers(copy, changed(s => { s.entries[0].duet = true; })), false); // saved before duets were marked
    assert.equal(stageDiffers({ ...copy, duetField: true }, changed(s => { s.entries[0].duet = true; })), true);
    // A copy from before there were more columns does not count as changed because it lacks them.
    const old = server();
    delete old.entries[0].bpm;
    assert.equal(stageDiffers(old, server()), false);
    // Deleted on the server or not reachable: the copy stays as it is.
    assert.equal(stageDiffers(copy, null), false);
});

test('colorOnWhite: white turns black, light colors get darker, dark ones stay', () => {
    for (const white of ['#ffffff', '#eeeeee']) assert.equal(colorOnWhite(white), '#000000');
    assert.equal(colorOnWhite('#aa0000'), '#aa0000');
    const [r, g, b] = colorOnWhite('#ffff00').match(/[0-9a-f]{2}/g).map(x => parseInt(x, 16));
    assert.ok(r === g && b === 0 && r > 0x60 && r < 0x80, `${r} ${g} ${b}`); // still yellowish
});

test('takeSheetBackgrounds: a copy takes over the background per sheet', () => {
    const rows = [{ songName: 'A', sheetId: 1 }, { songName: 'B', sheetId: 2, sheetWhite: true }, { songName: 'C', sheetId: 3, sheetWhite: true }, { songName: 'D' }];
    const server = [{ songName: 'B', sheetId: 2 }, { songName: 'A', sheetId: 1, sheetWhite: true }, { songName: 'D' }];
    assert.equal(takeSheetBackgrounds(rows, server), true);
    assert.deepEqual(rows.map(e => !!e.sheetWhite), [true, false, true, false]); // 3 is unknown to the server and stays
    assert.equal(takeSheetBackgrounds(rows, server), false);
});

test('setlists are listed by gig: next one first, then the past ones', () => {
    const s = (id, date, uploaded = '2026-01-01T00:00:00Z') => ({ id, date, uploaded });
    const list = [s('csv', undefined, '2026-12-01T00:00:00Z'), s('old', '2025-05-01', '2026-11-01T00:00:00Z'), s('later', '2026-08-01'),
        s('today', '2026-06-15'), s('yesterday', '2026-06-14'), s('soon', '2026-07-01'), s('soon2', '2026-07-01', '2026-02-01T00:00:00Z'), s('csv2', '')];
    assert.deepEqual(sortByGig(list, '2026-06-15').map(x => x.id), ['today', 'soon2', 'soon', 'later', 'yesterday', 'old', 'csv', 'csv2']);
    assert.equal(list[0].id, 'csv'); // the given list stays as it is
    assert.equal(isoDate(new Date(2026, 0, 5, 0, 30)), '2026-01-05');
});
