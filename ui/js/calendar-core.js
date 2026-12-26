// Rules of the calendar without the DOM (tested in jstest/calendar-core.test.mjs).
import { isoDate } from './core.js';

const noon = date => new Date(date + 'T12:00:00');

export function addDays(date, n) {
    const d = noon(date);
    d.setDate(d.getDate() + n);
    return isoDate(d);
}

/** The first day of the month n months after the one date lies in. */
export function addMonths(date, n) {
    const d = noon(date.slice(0, 7) + '-01');
    d.setMonth(d.getMonth() + n);
    return isoDate(d);
}

/** The days of the weeks (Monday to Sunday) a month touches. */
export function monthDays(date) {
    const first = date.slice(0, 7) + '-01', next = addMonths(date, 1);
    const days = [];
    for (let d = addDays(first, -((noon(first).getDay() + 6) % 7)); d < next || days.length % 7; d = addDays(d, 1)) days.push(d);
    return days;
}

/** The last day of an entry. One that ends at midnight does not touch the day that begins then. */
export const lastDay = e => e.end.endsWith('T00:00') && e.end.slice(0, 10) > e.start.slice(0, 10) ? addDays(e.end.slice(0, 10), -1) : e.end.slice(0, 10);

export const isAllDay = e => e.start.length === 10;

/** The entries of a day: whole days first, then by time. */
export const entriesOn = (entries, date) => entries.filter(e => e.start.slice(0, 10) <= date && lastDay(e) >= date)
    .sort((a, b) => isAllDay(b) - isAllDay(a) || a.start.localeCompare(b.start));

/** What matters on the day of a gig: everything but the gig itself, and of other gigs only the main entry. */
export const besidesGig = (entries, date, gigId) => entriesOn(entries, date)
    .filter(e => !e.gigId || (e.gigId !== gigId && e.part === 'gig'));

/** Time of an entry on one of its days: "16:00–17:30", "20:00" on the first of several days, "" for whole days. */
export function timeOn(e, date) {
    if (isAllDay(e)) return '';
    const from = e.start.slice(0, 10) === date ? e.start.slice(11) : '';
    const to = e.end.slice(0, 10) === date || lastDay(e) === date ? e.end.slice(11) : '';
    return from && to ? `${from}–${to}` : from || (to && `–${to}`);
}
