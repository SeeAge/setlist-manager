import test from 'node:test';
import assert from 'node:assert/strict';
import { addMonths, besidesGig, entriesOn, lastDay, monthDays, timeOn } from '../ui/js/calendar-core.js';

const e = (title, start, end, more = {}) => ({ title, start, end, gigId: 0, part: '', ...more });

test('a month is shown in full weeks from Monday to Sunday', () => {
    const days = monthDays('2027-05-17');
    assert.equal(days[0], '2027-04-26');
    assert.equal(days.at(-1), '2027-06-06');
    assert.equal(days.length % 7, 0);
    assert.equal(monthDays('2027-02-01').length, 28); // Monday 1st to Sunday 28th
    assert.equal(monthDays('2027-10-01').length, 35); // the clocks change
    assert.equal(addMonths('2027-01-31', 1), '2027-02-01');
    assert.equal(addMonths('2027-01-31', -1), '2026-12-01');
});

test('entries of a day', () => {
    const list = [e('gig', '2027-05-08T20:00', '2027-05-09T01:00'), e('holiday', '2027-05-07', '2027-05-09'), e('midnight', '2027-05-08T19:00', '2027-05-09T00:00')];
    assert.deepEqual(entriesOn(list, '2027-05-08').map(x => x.title), ['holiday', 'midnight', 'gig']);
    assert.deepEqual(entriesOn(list, '2027-05-09').map(x => x.title), ['holiday', 'gig']);
    assert.equal(lastDay(list[2]), '2027-05-08');
    assert.equal(timeOn(list[0], '2027-05-08'), '20:00');
    assert.equal(timeOn(list[0], '2027-05-09'), '–01:00');
    assert.equal(timeOn(list[1], '2027-05-08'), '');
    assert.equal(timeOn(list[2], '2027-05-08'), '19:00–00:00');
});

test('next to a gig: absences and other gigs, not the gig itself', () => {
    const day = '2027-05-08';
    const list = [e('own', day, day, { gigId: 1, part: 'gig' }), e('own on site', day, day, { gigId: 1, part: 'arrive' }),
        e('other', day, day, { gigId: 2, part: 'gig' }), e('other on site', day, day, { gigId: 2, part: 'arrive' }), e('holiday', day, day)];
    assert.deepEqual(besidesGig(list, day, 1).map(x => x.title), ['other', 'holiday']);
});
