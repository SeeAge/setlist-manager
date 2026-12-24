import { test } from 'node:test';
import assert from 'node:assert/strict';
import { currentAddress, currentViews } from '../ui/js/addresses.js';

test('former addresses lead to the current ones', () => {
    for (const [former, current] of Object.entries({
        '#/buehne': '#/vocals', '#/buehne/e12': '#/vocals/e12', '#/metronom/e1': '#/metronome/e1',
        '#/ueben/0123abcdef01': '#/practice/0123abcdef01',
        '#/texte': '#/lyrics', '#/texte/7': '#/lyrics/7', '#/texte/neu': '#/lyrics/new', '#/texte/farben': '#/lyrics/colors',
        '#/noten/neu': '#/sheets/new', '#/personen': '#/people', '#/songs/personen': '#/people',
        '#/songs/neu': '#/songs/new', '#/songs/auswahl': '#/songs/selection',
        '#/druck/3/normal': '#/print/3/normal', '#/druck/3/mischer': '#/print/3/mixer', '#/druck/3/licht': '#/print/3/lights',
        '#/druck/3/gross': '#/print/3/large', '#/druck/3': '#/print/3',
        '#/benutzer': '#/users', '#/konto': '#/account', '#/editor?vorlage=12': '#/editor?template=12',
    })) {
        assert.equal(currentAddress(former), current);
        assert.equal(currentAddress(current), current);
    }
    for (const same of ['', '#', '#/', '#/editor/3', '#/keyboard/e1', '#/songs/5', '#/audio', '#/bands', '#/constructor'])
        assert.equal(currentAddress(same), same);
});

test('columns saved on the device under the former names of the views', () => {
    assert.deepEqual(currentViews({ buehne: ['title'], metronom: ['title', 'bpm'], keyboard: ['title', 'key'] }),
        { vocals: ['title'], metronome: ['title', 'bpm'], keyboard: ['title', 'key'] });
    assert.deepEqual(currentViews({ vocals: ['title', 'nr'], buehne: ['title'] }), { vocals: ['title', 'nr'] });
    assert.equal(currentViews(undefined), undefined);
});
