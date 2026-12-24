import './setup-de.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { webcrypto } from 'node:crypto';
import { describeRights, isAdmin, isOpenSetlist, isSubstitute, openToSubstitutes, suggestPassword, worksOffline } from '../ui/js/session-core.js';

test('login never covers stage, metronome and practice', () => {
    for (const hash of ['#/buehne', '#/buehne/e12', '#/metronom/e12', '#/keyboard/e12', '#/ueben']) assert.ok(worksOffline(hash), hash);
    for (const hash of ['', '#/', '#/editor/3', '#/songs', '#/texte/1', '#/noten/1', '#/benutzer', '#/konto']) assert.ok(!worksOffline(hash), hash);
    assert.ok(isOpenSetlist('#/buehne/e12'));
    assert.ok(!isOpenSetlist('#/buehne'));
});

test('rights in words', () => {
    const name = () => 'Second Band';
    assert.equal(describeRights({ admin: true }, name), 'Administrator · alle Bands');
    assert.equal(describeRights({ band: 'x' }, name), 'Second Band · nur ansehen');
    assert.equal(describeRights({ band: 'x', editSetlists: true, editRepertoire: true }, name), 'Second Band · bearbeitet Setlisten, Repertoire, Lyrics und Noten');
    assert.ok(isAdmin({ roles: ['admin'] }));
    assert.ok(!isAdmin(null) && !isAdmin({ roles: ['viewer'] }));
});

test('substitutes only get their pages', () => {
    assert.equal(describeRights({ band: 'x', personId: 7 }, () => 'Second Band', () => 'Tim'), 'Second Band · Aushilfe Tim: eigene Setlisten und Audio');
    assert.ok(isSubstitute({ roles: ['substitute'] }) && !isSubstitute({ roles: ['viewer'] }) && !isSubstitute(null));
    for (const hash of ['', '#/', '#/buehne/e1', '#/metronom', '#/keyboard/e1', '#/ueben/e1', '#/audio', '#/konto']) assert.ok(openToSubstitutes(hash), hash);
    for (const hash of ['#/editor', '#/editor/1', '#/druck/1/normal', '#/songs', '#/texte/1', '#/noten', '#/personen', '#/benutzer', '#/bands']) assert.ok(!openToSubstitutes(hash), hash);
});

test('suggested passwords', () => {
    const make = () => suggestPassword(n => webcrypto.getRandomValues(new Uint8Array(n)));
    assert.match(make(), /^([a-hjkmnp-z2-9]{4}-){3}[a-hjkmnp-z2-9]{4}$/);
    assert.notEqual(make(), make());
});
