import test from 'node:test';
import assert from 'node:assert/strict';
import { FIRST_BAND, bandList, chooseBand, localPrefix, isSetlistKey } from '../ui/js/bands-core.js';

const sl = { id: 'second-band', name: 'Second Band', base: '/bands/second-band' };

test('band list from the server or the device', () => {
    assert.deepEqual(bandList([FIRST_BAND, sl]), [FIRST_BAND, sl]);
    assert.deepEqual(bandList([]), []); // no band assigned
    for (const bad of [null, {}, [{ id: 'x' }], [{ ...sl, base: 'https://example.com' }]]) assert.equal(bandList(bad), null);
});

test('band of the page: the wanted one, otherwise the first allowed', () => {
    assert.equal(chooseBand([], 'x'), FIRST_BAND);
    assert.equal(chooseBand([FIRST_BAND, sl], 'second-band'), sl);
    assert.equal(chooseBand([FIRST_BAND, sl], 'weg'), FIRST_BAND);
    assert.equal(chooseBand([sl], 'first-band'), sl);
});

test('keys on the device differ per band, the first band keeps the old ones', () => {
    assert.equal(localPrefix(FIRST_BAND) + 'setlist:e1', 'setlist:e1');
    assert.equal(localPrefix(sl) + 'setlist:e1', 'band/second-band/setlist:e1');
    assert.ok(isSetlistKey('setlist:e1') && isSetlistKey('band/second-band/setlist:e1'));
    assert.ok(!isSetlistKey('lyrics:setlist:e1') && !isSetlistKey('band/second-band/lyrics:x'));
});
