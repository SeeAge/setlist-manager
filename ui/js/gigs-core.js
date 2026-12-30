// Rules of the gigs page without the DOM (tested in jstest/gigs-core.test.mjs).
import { t } from './i18n.js';
import { helpersFor } from './editor-core.js';

export const STATES = {
    application: t('Application'), inquiry: t('Inquiry'), confirmed: t('Confirmed'),
    cancelled: t('Cancelled (organizer)'), cancelled_band: t('Cancelled (band)'),
};
/** Whether a gig does not take place. Who cancelled it is only for information. */
export const isCancelled = gig => gig.state === 'cancelled' || gig.state === 'cancelled_band';
export const AUDIENCES = { public: t('public'), private: t('private') };

const INSTRUMENTS = ['guitar', 'bass', 'keys', 'drums'];
const isVocal = role => role.startsWith('vocal');

/** Years with gigs plus the current one, in order. */
export function yearsOf(gigs, thisYear) {
    return [...new Set([thisYear, ...gigs.filter(g => g.date).map(g => Number(g.date.slice(0, 4)))])].sort((a, b) => a - b);
}

/** Gigs of a year. Those without a date are still ahead, so they appear at the end of the current and later years. */
export function gigsOfYear(gigs, year, thisYear, state = '') {
    return gigs.filter(g => (g.date ? Number(g.date.slice(0, 4)) === year : year >= thisYear) && (!state || g.state === state));
}

/** 10800 → "3 h", 6300 → "1:45 h", 0 → "" */
export function hoursText(sec) {
    if (!sec) return '';
    const min = Math.round(sec / 60) % 60;
    return `${Math.floor(Math.round(sec / 60) / 60)}${min ? ':' + String(min).padStart(2, '0') : ''} h`;
}

/**
 * What a substitute has to do for a member: play their instrument, or sing. For somebody who does both only the
 * instrument counts, because the songs they sing can be left out.
 */
export const memberRole = person => INSTRUMENTS.find(r => person?.roles.includes(r)) || (person?.instrumentalist ? 'other' : 'vocal');

/** The substitute who stands in for a member, or undefined. */
export const substituteOf = (gig, personId) => gig.substitutes.find(s => s.replacesPersonId === personId);

/** Substitutes who do not replace a missing member: additional ones, and those whose member comes after all (setlist editor). */
export const extraSubstitutes = gig => gig.substitutes.filter(s =>
    !gig.lineup.some(a => a.personId === s.replacesPersonId && (a.state === 'absent' || a.state === 'sought')));

/** The click on a member: there → missing → not known yet → there. */
export const nextAttendance = state => ({ present: 'absent', absent: 'open', sought: 'open' })[state] || 'present';

const withState = (gig, personId, state) => gig.lineup.map(a => a.personId === personId ? { ...a, state } : a);

/** Changed fields of a gig when a member is there, missing or open. Only somebody who is missing is replaced. */
export function setAttendance(gig, personId, state) {
    return {
        lineup: withState(gig, personId, state),
        substitutes: state === 'absent' ? gig.substitutes : gig.substitutes.filter(s => s.replacesPersonId !== personId),
    };
}

/** Changed fields when a missing member is replaced. choice: id of the substitute, 'sought' or '' for nobody. */
export function setReplacement(gig, member, choice) {
    const others = gig.substitutes.filter(s => s.replacesPersonId !== member.id);
    if (!choice || choice === 'sought') return { lineup: withState(gig, member.id, choice || 'absent'), substitutes: others };
    const personId = Number(choice);
    return {
        lineup: withState(gig, member.id, 'absent'),
        substitutes: [...others.filter(s => s.personId !== personId), { personId, role: memberRole(member), replacesPersonId: member.id }],
    };
}

/** Substitutes to choose from for a missing member: those who fit and are not at the gig already. */
export function replacementsFor(gig, member, persons) {
    const current = substituteOf(gig, member.id)?.personId ?? null;
    const busy = new Set(gig.substitutes.map(s => s.personId));
    const helpers = [...persons.values()].filter(p => !p.isMember && (p.id === current || (p.active && !busy.has(p.id))));
    if (memberRole(member) === 'vocal') return helpersFor({ role: 'vocal', replacesPersonId: member.id }, helpers, current, persons);
    return helpers.filter(p => p.id === current || p.roles.some(r => !isVocal(r) && member.roles.includes(r)));
}

/** Who can come in addition: { personId, role } for every substitute and what they do. */
export function extraChoices(gig, persons) {
    const busy = new Set(gig.substitutes.map(s => s.personId));
    return [...persons.values()].filter(p => !p.isMember && p.active && !busy.has(p.id))
        .flatMap(p => [...new Set(p.roles.map(r => isVocal(r) ? 'vocal' : r))].map(role => ({ personId: p.id, role })));
}

/**
 * Line-up in short, names only: { missing, open, sought, substitutes: [{ name, role }] }. sought: missing members a
 * substitute is still being looked for.
 */
export function lineup(gig, persons) {
    const name = id => persons.get(id)?.name ?? '?';
    const names = (...states) => gig.lineup.filter(a => states.includes(a.state)).map(a => name(a.personId));
    return {
        missing: names('absent', 'sought'), open: names('open'), sought: names('sought'),
        substitutes: gig.substitutes.map(s => ({ name: name(s.personId), role: s.role })),
    };
}

/** The fields of a patch as they are in the gig, to take the patch back. */
export const fieldsOf = (gig, patch) => Object.fromEntries(Object.keys(patch).map(k => [k, gig[k]]));

/** Texts used in earlier gigs for a field, most frequent first. */
export function suggestions(gigs, field) {
    const count = new Map();
    for (const g of gigs) if (g[field]) count.set(g[field], (count.get(g[field]) || 0) + 1);
    return [...count].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([text]) => text);
}

/** Gigs that can get a setlist: with a date from today on, not cancelled and without one. */
export const gigsWithoutSetlist = (gigs, today) => gigs.filter(g => g.date >= today && !g.setlistId && !isCancelled(g));
