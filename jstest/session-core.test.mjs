import './setup-de.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { webcrypto } from 'node:crypto';
import { describeRights, isAdmin, isOpenSetlist, isSubstitute, needsNoBand, openToSubstitutes, seesTerms, suggestPassword, worksOffline } from '../ui/js/session-core.js';

test('login never covers stage, metronome and practice', () => {
    for (const hash of ['#/vocals', '#/vocals/e12', '#/metronome/e12', '#/keyboard/e12', '#/practice']) assert.ok(worksOffline(hash), hash);
    for (const hash of ['', '#/', '#/editor/3', '#/songs', '#/lyrics/1', '#/sheets/1', '#/users', '#/account']) assert.ok(!worksOffline(hash), hash);
    assert.ok(isOpenSetlist('#/vocals/e12'));
    assert.ok(!isOpenSetlist('#/vocals'));
});

test('who sees the fees', () => {
    assert.deepEqual([null, { roles: ['viewer', 'setlist'] }, { roles: ['substitute'] }, { roles: ['viewer', 'terms'] }, { roles: ['admin'] }].map(seesTerms), [false, false, false, true, true]);
});

test('rights in words', () => {
    const name = () => 'Second Band';
    assert.equal(describeRights({ admin: true, bands: [] }, name), 'Administrator · keine Band');
    assert.equal(describeRights({ admin: true, bands: ['a', 'b'] }, id => id.toUpperCase()), 'Administrator · A, B');
    assert.equal(describeRights({ bands: ['x'] }, name), 'Second Band · nur ansehen');
    assert.equal(describeRights({ bands: ['x'], seeTerms: true }, name), 'Second Band · nur ansehen · sieht die Gagen');
    assert.equal(describeRights({ bands: ['x'], editSetlists: true, editRepertoire: true }, name), 'Second Band · bearbeitet Setlisten, Repertoire, Lyrics und Noten');
    assert.ok(isAdmin({ roles: ['admin'] }));
    assert.ok(!isAdmin(null) && !isAdmin({ roles: ['viewer'] }));
});

test('substitutes only get their pages', () => {
    assert.equal(describeRights({ bands: ['x'], personId: 7 }, () => 'Second Band', () => 'Tim'), 'Second Band · Aushilfe Tim: eigene Setlisten und Audio');
    assert.ok(isSubstitute({ roles: ['substitute'] }) && !isSubstitute({ roles: ['viewer'] }) && !isSubstitute(null));
    for (const hash of ['', '#/', '#/vocals/e1', '#/metronome', '#/keyboard/e1', '#/practice/e1', '#/gigs', '#/gigs/1', '#/editor', '#/editor/1', '#/print/1/normal', '#/audio', '#/account']) assert.ok(openToSubstitutes(hash), hash);
    for (const hash of ['#/songs', '#/lyrics/1', '#/sheets', '#/people', '#/users', '#/bands']) assert.ok(!openToSubstitutes(hash), hash);
});

test('without a band only the administration and the account are open', () => {
    for (const hash of ['', '#/', '#/users', '#/bands', '#/bands?calendar=x', '#/account']) assert.ok(needsNoBand(hash), hash);
    for (const hash of ['#/songs', '#/vocals', '#/practice/e1', '#/gigs', '#/logbook']) assert.ok(!needsNoBand(hash), hash);
});

test('suggested passwords', () => {
    const make = () => suggestPassword(n => webcrypto.getRandomValues(new Uint8Array(n)));
    assert.match(make(), /^([a-hjkmnp-z2-9]{4}-){3}[a-hjkmnp-z2-9]{4}$/);
    assert.notEqual(make(), make());
});
