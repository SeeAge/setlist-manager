// Login logic without browser dependencies (tested in jstest/session-core.test.mjs).
import { t } from './i18n.js';

/**
 * Pages that work with the copies on this device. They must never be covered by the login during a gig;
 * a small bar offers it instead (none at all on an open setlist).
 */
export const worksOffline = hash => /^#\/(buehne|metronom|keyboard|ueben)\b/.test(hash);
export const isOpenSetlist = hash => /^#\/(buehne|metronom|keyboard|ueben)\/[A-Za-z0-9]+/.test(hash);

export const isAdmin = identity => !!identity?.roles?.includes('admin');

/** What a user may do, in words. user as in GET /api/users, bandName(id) => name. */
export function describeRights(user, bandName) {
    if (user.admin) return t('Administrator · all bands');
    const edits = [user.editSetlists && t('Setlists'), user.editRepertoire && t('Repertoire, lyrics and sheet music')].filter(Boolean);
    return `${bandName(user.band)} · ${edits.length ? t('edits {areas}', { areas: edits.join(', ') }) : t('view only')}`;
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
