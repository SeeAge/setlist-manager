import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { indexRepertoire, searchSongs, chooseCast, analyze, moveEntries, stepTarget, normalize, formatDuration, setlistFromTemplate, schedule, targetLevel, parseClock, formatClockTime, listStats } from '../ui/js/editor-core.js';

// Persons: 1 Mia, 2 Lena, 3 Nora, 4 Ben (members), 5 Paula (substitute)
const cast = (id, priority, singers, mode = 'persons', extra = {}) => ({ id, priority, mode, singers, pitch: '', guitar: 'E', key: '', bass: '', startNote: '', ...extra });
const arr = (id, title, artist, casts, extra = {}) => ({
    id, songId: id, title, artist, songTitle: title, kind: 'song', variant: '', genre: 'Rock', bpm: 100, year: 2000,
    durationSec: 240, solos: '', comment: '', lyrics: '', active: true, casts, readiness: {}, ...extra,
});
const rep = indexRepertoire({
    persons: [
        { id: 1, name: 'Mia', isMember: true, isSinger: true, roles: [] },
        { id: 2, name: 'Lena', isMember: true, isSinger: true, roles: [] },
        { id: 3, name: 'Nora', isMember: true, isSinger: true, roles: [] },
        { id: 4, name: 'Ben', isMember: true, isSinger: true, roles: [] },
        { id: 5, name: 'Paula', isMember: false, isSinger: false, roles: ['vocal_f'] },
    ],
    arrangements: [
        arr(1, 'Black Velvet', 'Alannah Myles', [cast(11, 1, [2]), cast(12, 2, [1])], { readiness: { 5: 'no' } }),
        arr(2, "Livin' on a Prayer", 'Bon Jovi', [cast(21, 1, [4, 1])]),
        arr(3, 'Shallow', 'Lady Gaga', [cast(31, 1, [1, 4], 'persons', { duet: true })]),
        arr(4, 'September', 'Earth, Wind & Fire', [cast(41, 1, [], 'all')]),
        arr(5, '!Moderation', '', [cast(51, 1, [], 'none')], { kind: 'filler', durationSec: 60, genre: '' }),
        arr(6, 'Rock-Medley (Teil 1)', 'Medley', [cast(61, 1, [4])], { kind: 'medley' }),
        arr(7, 'Rock-Medley (Teil 2)', 'Medley', [cast(71, 1, [1])], { kind: 'medley' }),
        arr(8, 'Black Velvet (Akustik)', 'Alannah Myles', [cast(81, 1, [3])], { songId: 1 }),
        arr(9, 'Eye of the Tiger', 'Survivor', [cast(91, 1, [2])]),
        arr(10, 'Major Tom (Duett)', 'Peter Schilling', [cast(101, 1, [3, 2])], { variant: 'Duett' }),
    ],
    transitions: [[6, 7]],
});

const setlist = (sections, extra = {}) => ({
    present: [1, 2, 3, 4], substitutes: [], paddingPct: 0, gig: { targetDurationSec: 0 },
    sections: sections.map(([kind, ids]) => ({ kind, name: kind, entries: ids.map(x => typeof x === 'object' ? x : { arrangementId: x, castId: null, isReserve: false }) })),
    ...extra,
});

test('normalize ignores case, accents and apostrophes', () => {
    assert.equal(normalize("Livin' on a Prayer"), 'livin on a prayer');
    assert.equal(normalize('Meißen Ärzte'), 'meissen arzte');
});

test('search finds by title prefix, part of a word and artist', () => {
    assert.equal(searchSongs(rep, 'black')[0].title, 'Black Velvet');
    assert.equal(searchSongs(rep, 'prayer')[0].id, 2);
    assert.equal(searchSongs(rep, 'jovi')[0].id, 2);
    assert.equal(searchSongs(rep, 'vel ak')[0].id, 8);
    assert.deepEqual(searchSongs(rep, 'xyz'), []);
    // Fillers only on explicit search
    assert.ok(!searchSongs(rep, 'o').some(a => a.kind === 'filler'));
    assert.equal(searchSongs(rep, '!mod')[0].id, 5);
    assert.equal(searchSongs(rep, 'moder')[0].id, 5); // a word of the comment is explicit too
    assert.ok(!searchSongs(rep, 'der').some(a => a.kind === 'filler')); // part of a word is not
    assert.ok(!searchSongs(rep, '', { limit: 0 }).some(a => a.kind === 'filler')); // unfiltered list (song list on the right)
    assert.deepEqual(searchSongs(rep, '!', { limit: 0 }).map(a => a.id), [5]);
});

test('variant choice follows attendance like the sheet', () => {
    const bv = rep.arrangements.get(1);
    assert.equal(chooseCast(bv, null, new Set([1, 2])).id, 11);
    assert.equal(chooseCast(bv, null, new Set([1])).id, 12);
    assert.equal(chooseCast(bv, null, new Set([3])), null);
    assert.equal(chooseCast(bv, 12, new Set([1, 2])).id, 12);
});

test('songs per singer: solo 1, duet 0.5, Alle 1 each, reserve not counted', () => {
    const r = analyze(setlist([
        ['set', [1, 2, 3, 4, 5, { arrangementId: 9, castId: null, isReserve: true }]],
        ['excluded', [6]],
    ]), rep);
    const count = Object.fromEntries(r.perSinger.map(p => [p.name, p.count]));
    // Black Velvet: Lena; Livin': Ben (lead); Shallow: Mia 0.5 + Ben 0.5; September: everyone
    assert.deepEqual(count, { Mia: 1.5, Lena: 2, Nora: 1, Ben: 2.5 });
    assert.equal(r.totals.songs, 4);
    assert.equal(r.totals.durationSec, 4 * 240 + 60); // filler counts for the duration
    assert.equal(r.totals.reserveSongs, 1);
    assert.equal(r.totals.reserveSec, 240);
});

test('songs per singer: the duet mark of the cast counts, not "Duett" in the title', () => {
    const r = analyze(setlist([['set', [10]]]), rep);
    const count = Object.fromEntries(r.perSinger.map(p => [p.name, p.count]));
    assert.deepEqual(count, { Mia: 0, Lena: 0, Nora: 1, Ben: 0 });
});

test('duration with padding and per section', () => {
    const r = analyze(setlist([['set', [1, 2]], ['encore', [4]]], { paddingPct: 10 }), rep);
    assert.equal(r.sections[0].durationSec, 480);
    assert.equal(r.totals.paddedSec, 792);
});

test('duplicates by work, also across variants, but not in "Heute nicht"', () => {
    let r = analyze(setlist([['set', [1]], ['set', [8]]]), rep);
    assert.deepEqual(r.duplicates, ['Black Velvet']);
    assert.ok(r.sections[0].entries[0].duplicate && r.sections[1].entries[0].duplicate);
    r = analyze(setlist([['set', [1]], ['excluded', [8]]]), rep);
    assert.deepEqual(r.duplicates, []);
});

test('missing singer is flagged', () => {
    const r = analyze(setlist([['set', [9]]], { present: [1, 3, 4] }), rep);
    assert.ok(r.sections[0].entries[0].noSinger);
    assert.equal(r.warnings, 1);
});

test('transitions: ok when adjacent, broken when separated, missing when absent', () => {
    const state = ids => analyze(setlist([['set', ids]]), rep).sections[0].entries[0].transitions[0].state;
    assert.equal(state([6, 7]), 'ok');
    assert.equal(state([6, 1, 7]), 'broken');
    assert.equal(state([6]), 'missing');
});

test('substitutes: vocal stand-in only checked where the replaced singer sings', () => {
    const r = analyze(setlist([['set', [1, 2]]], { substitutes: [{ personId: 5, role: 'vocal', replacesPersonId: 2 }] }), rep);
    assert.deepEqual(r.sections[0].entries[0].substitutes.map(s => s.text), ['Nein']);
    assert.deepEqual(r.sections[0].entries[1].substitutes, []);
    // Same person as guitar stand-in: checked for every song
    const g = analyze(setlist([['set', [1]]], { substitutes: [{ personId: 5, role: 'guitar', replacesPersonId: null }] }), rep);
    assert.equal(g.sections[0].entries[0].substitutes[0].readiness, 'no');
});

test('moveEntries: one song within and between sections', () => {
    const s = setlist([['set', [1, 2, 3]], ['set', [4]]]).sections;
    const ids = secs => secs.map(x => x.entries.map(e => e.arrangementId));
    assert.deepEqual(ids(moveEntries(s, [{ section: 0, index: 0 }], { section: 0, index: 3 }).sections), [[2, 3, 1], [4]]);
    assert.deepEqual(ids(moveEntries(s, [{ section: 0, index: 2 }], { section: 0, index: 0 }).sections), [[3, 1, 2], [4]]);
    assert.deepEqual(ids(moveEntries(s, [{ section: 0, index: 1 }], { section: 1, index: 0 }).sections), [[1, 3], [2, 4]]);
    assert.deepEqual(ids(s), [[1, 2, 3], [4]]); // unchanged
});

test('moveEntries: several songs as a block, in setlist order', () => {
    const s = setlist([['set', [1, 2, 3, 4]], ['set', [5, 6]]]).sections;
    const at = (...p) => p.map(([section, index]) => ({ section, index }));
    const run = (from, section, index) => {
        const r = moveEntries(s, at(...from), { section, index });
        return [r.sections.map(x => x.entries.map(e => e.arrangementId)), r.section, r.index, r.changed];
    };
    assert.deepEqual(run([[0, 0], [0, 1]], 0, 4), [[[3, 4, 1, 2], [5, 6]], 0, 2, true]);
    assert.deepEqual(run([[0, 2], [0, 1]], 1, 1), [[[1, 4], [5, 2, 3, 6]], 1, 1, true]); // order of the clicks does not matter
    assert.deepEqual(run([[0, 0], [0, 3], [1, 1]], 0, 2), [[[2, 1, 4, 6, 3], [5]], 0, 1, true]); // apart, across sections
    assert.deepEqual(run([[0, 1], [0, 2]], 0, 2), [[[1, 2, 3, 4], [5, 6]], 0, 1, false]); // dropped onto itself
    assert.equal(run([[0, 1], [0, 2]], 0, 3)[3], false);
});

test('moveEntries: a switched-off guitar change stays inside a moved block', () => {
    const skip = id => ({ arrangementId: id, castId: null, isReserve: false, skipChange: true });
    const s = setlist([['set', [1, skip(2), skip(3), 4]]]).sections;
    const { moved } = moveEntries(s, [{ section: 0, index: 1 }, { section: 0, index: 2 }], { section: 0, index: 0 });
    assert.deepEqual(moved.map(e => !!e.skipChange), [false, true]);
});

test('stepTarget moves a block one step, also into the next section', () => {
    const s = setlist([['set', [1, 2, 3]], ['set', []], ['set', [4]]]).sections;
    const p = (...idx) => idx.map(index => ({ section: 0, index }));
    assert.deepEqual(stepTarget(s, p(1, 2), -1), { section: 0, index: 0 });
    assert.deepEqual(stepTarget(s, p(0, 1), 1), { section: 0, index: 3 });
    assert.deepEqual(stepTarget(s, p(1, 2), 1), { section: 1, index: 0 });
    assert.deepEqual(stepTarget(s, [{ section: 2, index: 0 }], -1), { section: 1, index: 0 });
    assert.equal(stepTarget(s, p(0, 1), -1), null);
    assert.equal(stepTarget(s, [{ section: 2, index: 0 }], 1), null);
});

test('formatDuration', () => {
    assert.equal(formatDuration(245), '4:05');
    assert.equal(formatDuration(3725), '1:02:05');
});

test('new setlist from an old one keeps songs and settings, not attendance or padding', () => {
    const src = {
        id: 7, version: 4, name: 'Setliste - 26-12-21 - Springfield', paddingPct: 10, genreFilter: 'Rock',
        gig: { id: 3, date: '2026-12-21', venue: 'Springfield', title: 'Markt', startTime: '20:00', targetDurationSec: 5400, notes: 'x' },
        present: [1, 3], substitutes: [{ personId: 5, role: 'vocal', replacesPersonId: 2 }],
        sections: [{ kind: 'set', name: 'Set 1', entries: [{ arrangementId: 1, castId: 12, isReserve: true, note: 'leise' }] },
            { kind: 'excluded', name: 'Heute nicht', entries: [] }],
    };
    const body = setlistFromTemplate(src, { date: '2027-01-15', venue: 'Meißen', title: '' });
    assert.deepEqual(body, {
        name: '', genreFilter: 'Rock',
        gig: { date: '2027-01-15', venue: 'Meißen', title: '', targetDurationSec: 5400, startTime: '20:00' },
        sections: [{ kind: 'set', name: 'Set 1', entries: [{ arrangementId: 1, castId: 12, isReserve: true, note: 'leise' }] },
            { kind: 'excluded', name: 'Heute nicht', entries: [] }],
    });
    body.sections[0].entries[0].isReserve = false;
    assert.equal(src.sections[0].entries[0].isReserve, true); // a copy, not the same objects
});

test('schedule: set times with padding and breaks', () => {
    const sl = {
        paddingPct: 0, gig: { startTime: '20:00' },
        sections: [
            { kind: 'set', breakAfterSec: 1200 },
            { kind: 'reserve', breakAfterSec: 0 },
            { kind: 'set', breakAfterSec: 900 },
            { kind: 'encore', breakAfterSec: 600 },
        ],
    };
    const analysis = { sections: [{ durationSec: 3600 }, { durationSec: 500 }, { durationSec: 1800 }, { durationSec: 600 }] };
    const t = schedule(sl, analysis);
    assert.equal(t.startSec, 20 * 3600);
    assert.equal(t.sections[1], null);
    assert.deepEqual(t.sections[2], { startSec: 4800, endSec: 6600, breakSec: 900, breakEndSec: 7500 });
    assert.equal(t.totalSec, 8100); // trailing break not counted
    assert.equal(t.breakSec, 2100);
    assert.equal(formatClockTime(t.startSec + t.totalSec), '22:15');
    assert.equal(formatClockTime(23 * 3600 + 90 * 60), '00:30');
    assert.equal(parseClock('9:05'), 9 * 3600 + 300);
    assert.equal(parseClock(''), null);
});

test('schedule: deviation from the target duration includes the breaks', () => {
    const setlist = targetDurationSec => ({
        paddingPct: 10, gig: { targetDurationSec },
        sections: [{ kind: 'set', breakAfterSec: 1200 }, { kind: 'set', breakAfterSec: 600 }, { kind: 'reserve' }],
    });
    const analysis = { sections: [{ durationSec: 3000 }, { durationSec: 3000 }, { durationSec: 500 }] };
    // 3300 + 1200 break + 3300 = 7800; the break after the last set doesn't count
    assert.equal(schedule(setlist(7200), analysis).targetDiffSec, 600);
    assert.equal(schedule(setlist(7800), analysis).targetDiffSec, 0);
    assert.equal(schedule(setlist(9000), analysis).targetDiffSec, -1200);
    assert.equal(schedule(setlist(0), analysis).targetDiffSec, null);
});

test('targetLevel: under 3 min green, up to 10 min yellow, above red, plus or minus', () => {
    for (const sign of [1, -1]) {
        assert.deepEqual([0, 179, 180, 600, 601].map(s => targetLevel(sign * s)), ['good', 'good', 'near', 'near', 'off']);
    }
});

test('listStats: songs, duration and breaks for the setlist lists', () => {
    assert.equal(listStats({ songCount: 26, durationSec: 6720, breakCount: 1, breakSec: 1200 }), '26 Songs · 1:52 h · 1 Pause (20 min) · gesamt 2:12 h');
    assert.equal(listStats({ songCount: 30, durationSec: 7200, breakCount: 2, breakSec: 2100 }), '30 Songs · 2:00 h · 2 Pausen (35 min) · gesamt 2:35 h');
    assert.equal(listStats({ songCount: 0, durationSec: 0, breakCount: 0 }), '0 Songs · keine Pause');
});

// ------------------------------------------------ section names ("+ Set" at the end of each set)
import { insertSectionAfter, renumberSections, isDefaultSectionName, nextSectionKind } from '../ui/js/editor-core.js';

const secs = (...specs) => specs.map(([kind, name]) => ({ kind, name, entries: [] }));
const names = sections => sections.map(s => `${s.kind}:${s.name}`);

test('insertSectionAfter: after the last set, before the encore', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Set 2'], ['encore', 'Zugabe'], ['excluded', 'Heute nicht']);
    assert.equal(insertSectionAfter(s, 1), 2);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'set:Set 3', 'encore:Zugabe', 'excluded:Heute nicht']);
});

test('insertSectionAfter: between two sets renumbers the following ones', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Set 2'], ['encore', 'Zugabe']);
    assert.equal(insertSectionAfter(s, 0), 1);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'set:Set 3', 'encore:Zugabe']);
    assert.equal(s[1].entries.length, 0);
});

test('insertSectionAfter: after an encore adds a second encore', () => {
    const s = secs(['set', 'Set 1'], ['encore', 'Zugabe'], ['reserve', 'Reserve']);
    assert.equal(nextSectionKind(s, 1), 'encore');
    assert.equal(insertSectionAfter(s, 1), 2);
    assert.deepEqual(names(s), ['set:Set 1', 'encore:Zugabe 1', 'encore:Zugabe 2', 'reserve:Reserve']);
});

test('insertSectionAfter(-1): a set before the first section, typed names stay', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Akustik'], ['encore', 'Zugabe']);
    assert.equal(insertSectionAfter(s, -1), 0);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'set:Akustik', 'encore:Zugabe']);
    assert.equal(s[0].entries.length, 0);
    const e = secs(['encore', 'Zugabe'], ['reserve', 'Reserve']);
    assert.equal(insertSectionAfter(e, -1), 0);
    assert.deepEqual(names(e), ['set:Set 1', 'encore:Zugabe', 'reserve:Reserve']);
});

test('renumberSections keeps names a user typed', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Akustik'], ['set', 'Set 7'], ['encore', 'Zugabe 2']);
    renumberSections(s);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Akustik', 'set:Set 3', 'encore:Zugabe']);
});

test('renumberSections after a kind change from set to encore', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Set 2'], ['set', 'Set 3'], ['encore', 'Zugabe']);
    s[2].kind = 'encore';
    renumberSections(s);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'encore:Zugabe 1', 'encore:Zugabe 2']);
});

test('isDefaultSectionName', () => {
    for (const n of ['Set 1', 'Set 12', 'Zugabe', 'Zugabe 2', 'Reserve', 'Heute nicht', '', ' ']) assert.ok(isDefaultSectionName(n), n);
    for (const n of ['Akustik', 'Set A', 'Zugaben', 'Party-Set 2']) assert.ok(!isDefaultSectionName(n), n);
});

import { orderSections, tidySections } from '../ui/js/editor-core.js';

test('orderSections: "Heute nicht" goes below "Reserve"', () => {
    const s = secs(['set', 'Set 1'], ['encore', 'Zugabe'], ['excluded', 'Heute nicht'], ['reserve', 'Reserve']);
    orderSections(s);
    assert.deepEqual(names(s), ['set:Set 1', 'encore:Zugabe', 'reserve:Reserve', 'excluded:Heute nicht']);
});

test('tidySections: a set changed to "Heute nicht" moves to the end, the others renumber', () => {
    const s = secs(['set', 'Set 1'], ['set', 'Set 2'], ['set', 'Set 3'], ['reserve', 'Reserve']);
    s[1].kind = 'excluded';
    tidySections(s);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'reserve:Reserve', 'excluded:Heute nicht']);
});

test('insertSectionAfter returns the index of the new section', () => {
    const s = secs(['set', 'Set 1'], ['excluded', 'Heute nicht'], ['reserve', 'Reserve']);
    assert.equal(insertSectionAfter(s, 0), 1);
    assert.deepEqual(names(s), ['set:Set 1', 'set:Set 2', 'reserve:Reserve', 'excluded:Heute nicht']);
});

import { solosWarning, solosAcoustic } from '../ui/js/editor-core.js';

test('Solos/Infos: RAUS is red, "!!!" no longer, Akustik is a cyan note', () => {
    assert.ok(solosWarning({ solos: 'Solo RAUS' }));
    assert.ok(!solosWarning({ solos: '!!! Einsatz Drums' }));
    assert.ok(solosAcoustic({ solos: 'Akustik-Version' }));
    assert.ok(solosAcoustic({ solos: 'akustik' }));
    assert.ok(!solosAcoustic({ solos: 'Gitarrensolo' }));
});

// ------------------------------------------------ automatic guitar changes
import { guitarChangeKind, GUITAR_CHANGE_SEC } from '../ui/js/editor-core.js';

test('guitarChangeKind', () => {
    assert.equal(guitarChangeKind({ guitar: 'E' }, { guitar: 'E' }), null);
    assert.equal(guitarChangeKind({ guitar: 'E' }, { guitar: 'DD' }), 'change');
    assert.equal(guitarChangeKind({ guitar: 'E' }, { guitar: '' }), null);
    assert.equal(guitarChangeKind({ guitar: 'E' }, { guitar: 'DD', acoustic: true }), 'acoustic');
    assert.equal(guitarChangeKind({ guitar: 'E', acoustic: true }, { guitar: 'E' }), null);
    assert.equal(guitarChangeKind({ guitar: 'DD', acoustic: true }, { guitar: 'E' }), 'change');
    assert.equal(guitarChangeKind({ guitar: 'E', acoustic: true }, { guitar: 'E', acoustic: true }), null);
});

test('analyze adds guitar changes inside a set, 60 s each, not at the start of a set', () => {
    const g = (id, guitar, extra = {}) => arr(id, 'S' + id, 'X', [cast(id * 10, 1, [], 'all', { guitar })], extra);
    const r = indexRepertoire({
        persons: [{ id: 1, name: 'Mia', isMember: true, isSinger: true, roles: [] }],
        arrangements: [g(1, 'E'), g(2, 'DD'), g(3, 'DD', { solos: 'Akustik' }), g(4, 'DD'), g(5, 'E'),
            arr(6, '!Gitarrenwechsel', '', [cast(61, 1, [], 'none')], { kind: 'filler', durationSec: 60 }), g(7, 'Es')],
        transitions: [],
    });
    const res = analyze(setlist([['set', [1, 2, 3, 4, { arrangementId: 5, castId: null, isReserve: true }, 6, 7]], ['set', [1]]]), r);
    const kinds = res.sections[0].entries.map(e => e.changeBefore || '-');
    // 1→2 change, 2→3 acoustic, 3→4 nothing (same Git after the acoustic song), 5 is reserve, manual filler before 7.
    assert.deepEqual(kinds, ['-', 'change', 'acoustic', '-', '-', '-', '-']);
    assert.equal(res.sections[0].durationSec, 5 * 240 + 60 + 2 * GUITAR_CHANGE_SEC);
    assert.equal(res.sections[1].entries[0].changeBefore, undefined);
});

test('a switched-off guitar change is kept but not counted, and does not move with the song', () => {
    const g = (id, guitar) => arr(id, 'S' + id, 'X', [cast(id * 10, 1, [], 'all', { guitar })]);
    const r = indexRepertoire({ persons: [], arrangements: [g(1, 'E'), g(2, 'DD'), g(3, 'E')], transitions: [] });
    const sl = setlist([['set', [1, { arrangementId: 2, castId: null, isReserve: false, skipChange: true }, 3]]]);
    const res = analyze(sl, r);
    assert.equal(res.sections[0].entries[1].changeBefore, 'change');
    assert.equal(res.sections[0].entries[1].changeSkipped, true);
    assert.equal(res.sections[0].entries[2].changeSkipped, false);
    assert.equal(res.sections[0].durationSec, 3 * 240 + GUITAR_CHANGE_SEC);
    const moved = moveEntries(sl.sections, [{ section: 0, index: 1 }], { section: 0, index: 3 }).sections;
    assert.equal(moved[0].entries[2].skipChange, undefined);
});

import { substituteRoleOptions, parseSubstituteRole, substituteRoleKey, helpersFor } from '../ui/js/editor-core.js';

test('substitutes: choose what for first, then only people who fit', () => {
    const opts = substituteRoleOptions([{ id: 1, name: 'Mia' }, { id: 4, name: 'Ben' }]);
    assert.deepEqual(opts.slice(0, 3).map(o => o[1]), ['Gesang für Mia', 'Gesang für Ben', 'Gesang (zusätzlich)']);
    assert.deepEqual(parseSubstituteRole('vocal:4'), { role: 'vocal', replacesPersonId: 4 });
    assert.deepEqual(parseSubstituteRole('drums'), { role: 'drums', replacesPersonId: null });
    assert.equal(substituteRoleKey({ role: 'vocal', replacesPersonId: 1 }), 'vocal:1');
    assert.equal(substituteRoleKey({ role: 'bass', replacesPersonId: null }), 'bass');
    const helpers = [{ id: 5, name: 'Paula', roles: ['vocal_f'] }, { id: 6, name: 'Tom', roles: ['drums'] }, { id: 7, name: 'Kai', roles: ['bass', 'guitar'] }];
    const r = role => ({ role, replacesPersonId: null });
    assert.deepEqual(helpersFor(r('vocal'), helpers).map(p => p.name), ['Paula']);
    assert.deepEqual(helpersFor(r('guitar'), helpers).map(p => p.name), ['Kai']);
    assert.deepEqual(helpersFor(r('keys'), helpers).map(p => p.name), []); // nobody fits: nobody to choose
    assert.deepEqual(helpersFor(r('other'), helpers).map(p => p.name), []);
    assert.deepEqual(helpersFor(r('drums'), helpers, 5).map(p => p.name), ['Paula', 'Tom']); // current person stays
    // Replacing a singer marked (w) or (m): only helpers of the same kind, none of that kind: nobody.
    const singers = [...helpers, { id: 8, name: 'Max', roles: ['vocal_m'] }];
    const persons = new Map([[1, { id: 1, roles: ['vocal_f'] }], [4, { id: 4, roles: ['vocal_m', 'guitar'] }], [3, { id: 3, roles: [] }]]);
    assert.deepEqual(helpersFor({ role: 'vocal', replacesPersonId: 1 }, singers, null, persons).map(p => p.name), ['Paula']);
    assert.deepEqual(helpersFor({ role: 'vocal', replacesPersonId: 4 }, singers, null, persons).map(p => p.name), ['Max']);
    assert.deepEqual(helpersFor({ role: 'vocal', replacesPersonId: 3 }, singers, null, persons).map(p => p.name), ['Paula', 'Max']);
    assert.deepEqual(helpersFor({ role: 'vocal', replacesPersonId: 4 }, helpers, null, persons).map(p => p.name), []);
});

import { substituteIssues } from '../ui/js/editor-core.js';

test('substituteIssues: songs a substitute can not play (for the song list filter)', () => {
    const a = id => rep.arrangements.get(id);
    // Paula (5) can't Black Velvet (readiness no) and stands in for Lena (2).
    const subs = [{ personId: 5, role: 'vocal', replacesPersonId: 2 }];
    assert.equal(substituteIssues(a(1), subs, rep.persons)[0].readiness, 'no');
    assert.deepEqual(substituteIssues(a(2), subs, rep.persons), []); // Lena doesn't sing it
    assert.deepEqual(substituteIssues(a(5), subs, rep.persons), []); // filler
    assert.deepEqual(substituteIssues(a(1), [], rep.persons), []);
});

test('songs a substitute can play after the gig', async () => {
    const { songsToLearn } = await import('../ui/js/editor-core.js');
    const sl = setlist([
        ['set', [1, 5, 2, { arrangementId: 3, isReserve: true }]], ['encore', [4, 2]], ['reserve', [9, 4]], ['excluded', [10]],
    ]);
    const arrangements = new Map(rep.arrangements);
    arrangements.set(2, { ...arrangements.get(2), readiness: { 5: 'yes' } });
    const { open, known } = songsToLearn(sl.sections, arrangements, 5);
    // Without the filler (5) and "Heute nicht" (10), every song once; 4 was played, so it is not reserve.
    assert.deepEqual(open.map(s => [s.a.id, s.reserve, s.readiness]), [[1, false, 'no'], [3, true, ''], [4, false, ''], [9, true, '']]);
    assert.equal(known, 1);
});
