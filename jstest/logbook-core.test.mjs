import test from 'node:test';
import assert from 'node:assert/strict';
import { changed, euros, isLooking, parseKm, sums } from '../ui/js/logbook-core.js';

const trip = more => ({ band: 'b', kind: 'gig', gigId: 1, date: '2026-05-01', meeting: '', reason: '', counts: true, via: '', km: 10, manual: false, problem: '', ...more });

test('sums: only trips that count and are driven, in euros at 30 cents', () => {
    const s = sums([trip({ km: 40.1 }), trip({ km: 40.2 }), trip({ kind: 'rehearsal', km: 0.1 }), trip({ counts: false, km: 99 }), trip({ date: '2026-12-31', km: 99 }), trip({ km: null })], '2026-12-30');
    assert.deepEqual(s, { gigs: { n: 3, km: 80.3 }, rehearsals: { n: 1, km: 0.1 }, meetings: { n: 0, km: 0 }, n: 4, km: 80.4, euros: 24.12, missing: 1, planned: 1 });
    assert.equal(sums([trip({ date: '2026-12-30' })], '2026-12-30').n, 1); // today
    assert.equal(euros(1234.5), 370.35);
    assert.deepEqual(sums([trip({ kind: 'meeting' })], '2026-12-30').meetings, { n: 1, km: 10 });
});

test('the euros of the trips add up to the sum', () => {
    const trips = [12.3, 45.7, 0.1, 99.9, 33.3].map(km => trip({ km }));
    assert.equal(trips.reduce((n, x) => n + Math.round(euros(x.km) * 100), 0), Math.round(sums(trips, '2027-01-01').euros * 100));
});

test('kilometers as typed', () => {
    for (const [text, km] of [['42,5', 42.5], [' 42.25 ', 42.3], ['7', 7], ['', null], ['abc', undefined], ['-3', undefined], ['1.234,5', undefined]]) assert.equal(parseKm(text), km, text);
});

test('a change stores only what differs from the gig or the calendar', () => {
    const base = { band: 'b', gigId: 1, date: '2026-05-01', meeting: '', via: '', km: null };
    assert.deepEqual(changed(trip(), { counts: false }), { ...base, counts: false });
    assert.deepEqual(changed(trip({ counts: false }), { counts: true }), { ...base, counts: null });
    assert.deepEqual(changed(trip({ reason: 'absent', counts: false }), { counts: true }), { ...base, counts: true });
    assert.deepEqual(changed(trip({ manual: true, km: 12 }), { via: 'there' }), { ...base, counts: null, via: 'there', km: 12 });
    assert.deepEqual(changed(trip({ manual: true, km: 12 }), { km: null }), { ...base, counts: null });
});

test('the page asks again only while a distance that matters is being looked up', () => {
    assert.ok(isLooking([trip({ problem: 'pending' })]));
    assert.ok(!isLooking([trip({ problem: 'pending', manual: true }), trip({ problem: 'pending', counts: false }), trip({ problem: 'failed' })]));
});
