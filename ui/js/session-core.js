// Login logic without browser dependencies (tested in jstest/session-core.test.mjs).
import { t } from './i18n.js';

/**
 * Pages that work with the copies on this device. They must never be covered by the login during a gig;
 * a small bar offers it instead (none at all on an open setlist).
 */
export const worksOffline = hash => /^#\/(vocals|metronome|keyboard|practice)\b/.test(hash);
export const isOpenSetlist = hash => /^#\/(vocals|metronome|keyboard|practice)\/[A-Za-z0-9]+/.test(hash);

export const isAdmin = identity => !!identity?.roles?.includes('admin');

/** May this account see fee and admission of the gigs, and the page with the fees? */
export const seesTerms = identity => isAdmin(identity) || !!identity?.roles?.includes('terms');

/** Account of a substitute: only their own setlists, view only, and the recordings (internal/server/substitute.go). */
export const isSubstitute = identity => !!identity?.roles?.includes('substitute');

/** Pages that exist for substitutes; the others need data the server does not give them. */
export const openToSubstitutes = hash => /^(#\/?)?$/.test(hash) || /^#\/(gigs|vocals|metronome|keyboard|practice|editor|print|audio|account)\b/.test(hash);

/** Pages that work without a band, for an account that has none assigned. */
export const needsNoBand = hash => /^(#\/?)?$/.test(hash) || /^#\/(users|bands|account)\b/.test(hash);

/** What a user may do, in words. user as in GET /api/users, bandName(id) => name, substituteName(user) => name. */
export function describeRights(user, bandName, substituteName) {
    const bands = user.bands.map(bandName).join(', ') || t('no band');
    if (user.admin) return `${t('Administrator')} · ${bands}`;
    if (user.personId) return `${bands} · ${t('substitute {name}: own setlists and audio', { name: substituteName(user) })}`;
    const edits = [user.editSetlists && t('Setlists'), user.editRepertoire && t('Repertoire, lyrics and sheet music')].filter(Boolean);
    return `${bands} · ${edits.length ? t('edits {areas}', { areas: edits.join(', ') }) : t('view only')}${user.seeTerms ? ' · ' + t('sees the fees') : ''}`;
}

const LETTERS = 'abcdefghjkmnpqrstuvwxyz23456789'; // without characters that look alike (l/1, o/0, i)

/** Password that is easy to pass on, e.g. "k7fm-x2qa-9hte-w4rb"; random(n) returns n random bytes. */
export function suggestPassword(random) {
    const chars = [];
    while (chars.length < 16) {
        // Bytes beyond the last full multiple would make some letters more likely.
        for (const b of random(32)) if (b < 248 && chars.length < 16) chars.push(LETTERS[b % LETTERS.length]);
    }
    return chars.join('').replace(/(.{4})(?=.)/g, '$1-');
}
