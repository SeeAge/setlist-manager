import test from 'node:test';
import assert from 'node:assert/strict';
import {
    extraChoices, extraSubstitutes, fieldsOf, gigsOfYear, gigsWithoutSetlist, hoursText, lineup, nextAttendance,
    replacementsFor, setAttendance, setReplacement, substituteOf, suggestions, yearsOf,
} from '../ui/js/gigs-core.js';

const person = (id, name, roles, extra = {}) => ({ id, name, roles, isMember: true, active: true, instrumentalist: false, ...extra });
const helper = (id, name, roles, extra) => person(id, name, roles, { isMember: false, ...extra });
const persons = new Map([
    person(1, 'Mia', ['vocal_f']), person(4, 'Ben', []), person(8, 'Hugo', ['bass'], { instrumentalist: true }),
    helper(5, 'Paula', ['vocal_f']), helper(7, 'Tim', ['drums', 'bass']), helper(9, 'Karl', ['vocal_m']), helper(10, 'Former', ['bass'], { active: false }),
].map(p => [p.id, p]));
const gig = (extra = {}) => ({
    id: 1, date: '2026-05-01', state: 'confirmed', setlistId: 0, substitutes: [],
    lineup: [1, 4, 8].map(personId => ({ personId, state: 'present' })), ...extra,
});

test('years: gigs without a date belong to what is still ahead', () => {
    const gigs = [gig(), gig({ id: 2, date: '' }), gig({ id: 3, date: '2024-01-01', state: 'cancelled' })];
    assert.deepEqual(yearsOf(gigs, 2025), [2024, 2025, 2026]);
    const ids = (...args) => gigsOfYear(gigs, ...args).map(g => g.id);
    assert.deepEqual(ids(2026, 2026), [1, 2]);
    assert.deepEqual(ids(2024, 2026), [3]);
    assert.deepEqual(ids(2027, 2026), [2]);
    assert.deepEqual(ids(2024, 2026, 'confirmed'), []);
});

test('hours', () => {
    assert.deepEqual([0, 10800, 6300, 16200, 3599].map(hoursText), ['', '3 h', '1:45 h', '4:30 h', '1 h']);
});

test('a click goes from there to missing to open', () => {
    assert.deepEqual(['present', 'absent', 'open', 'sought', undefined].map(nextAttendance), ['absent', 'open', 'present', 'open', 'present']);
});

test('line-up: only who fits replaces a missing member', () => {
    let g = gig();
    const apply = patch => { g = { ...g, ...patch }; };
    const names = id => replacementsFor(g, persons.get(id), persons).map(p => p.name);
    apply(setAttendance(g, 8, 'absent'));
    assert.deepEqual(names(8), ['Tim']);
    assert.deepEqual(names(1), ['Paula']);
    assert.deepEqual(names(4), ['Paula', 'Karl']); // no kind of voice entered: all singers
    // Somebody who sings and plays is replaced at the instrument only.
    const both = person(11, 'Finn', ['vocal_m', 'bass']);
    assert.deepEqual(replacementsFor(g, both, persons).map(p => p.name), ['Tim']);
    assert.deepEqual(setReplacement(g, both, '7').substitutes, [{ personId: 7, role: 'bass', replacesPersonId: 11 }]);
    apply(setReplacement(g, persons.get(8), 'sought'));
    assert.deepEqual(lineup(g, persons), { missing: ['Hugo'], open: [], sought: ['Hugo'], substitutes: [] });
    apply(setReplacement(g, persons.get(8), '7'));
    assert.deepEqual(g.substitutes, [{ personId: 7, role: 'bass', replacesPersonId: 8 }]);
    assert.deepEqual(lineup(g, persons), { missing: ['Hugo'], open: [], sought: [], substitutes: [{ name: 'Tim', role: 'bass' }] });
    assert.equal(substituteOf(g, 8).personId, 7);
    assert.deepEqual(names(8), ['Tim']); // still there to choose, but for nobody else
    assert.deepEqual(extraChoices(g, persons), [{ personId: 5, role: 'vocal' }, { personId: 9, role: 'vocal' }]);
    apply(setReplacement(g, persons.get(1), '5'));
    assert.deepEqual(g.substitutes.at(-1), { personId: 5, role: 'vocal', replacesPersonId: 1 });
    assert.deepEqual(extraSubstitutes(g), []);
    // The setlist editor keeps the substitute of somebody who comes after all.
    assert.deepEqual(extraSubstitutes({ ...g, lineup: gig().lineup }).map(s => s.personId), [7, 5]);
    // Hugo comes after all: his substitute is no longer needed.
    apply(setAttendance(g, 8, 'present'));
    assert.deepEqual(g.substitutes.map(s => s.personId), [5]);
});

test('undo puts back only the changed fields', () => {
    assert.deepEqual(fieldsOf({ id: 1, title: 'Old', venue: 'Berlin' }, { title: 'New' }), { title: 'Old' });
});

test('suggestions: most frequent first', () => {
    assert.deepEqual(suggestions([{ pa: 'house' }, { pa: 'own' }, { pa: '' }, { pa: 'own' }], 'pa'), ['own', 'house']);
});

test('gigs that can get a setlist', () => {
    const gigs = [gig(), gig({ id: 2, setlistId: 5 }), gig({ id: 3, state: 'cancelled' }), gig({ id: 4, date: '' }), gig({ id: 5, date: '2026-01-01' }), gig({ id: 6, state: 'cancelled_band' })];
    assert.deepEqual(gigsWithoutSetlist(gigs, '2026-05-01').map(g => g.id), [1]);
});
