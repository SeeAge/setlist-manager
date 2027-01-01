// Which band this page shows. Every band has its own data on the server; the band is part of the
// address (/?band=second-band#/songs), so links and several tabs keep their band. Switching loads
// the page anew, so nothing of the other band stays in memory.
import { FIRST_BAND, bandList, chooseBand, localPrefix } from './bands-core.js';
import { serverFetch } from './session.js';

const LIST_KEY = 'sv-bands', LAST_KEY = 'sv-band';
const TIMEOUT_MS = 5000;

const load = key => { try { return localStorage.getItem(key); } catch { return null; } };
const store = (key, value) => { try { localStorage.setItem(key, value); } catch { /* private mode */ } };
const wanted = () => new URLSearchParams(location.search).get('band') || load(LAST_KEY);

let bands = [FIRST_BAND];
let current = FIRST_BAND;

/** Bands this user may open, the one of this page, and whether there is a choice at all. */
export const allBands = () => bands;
export const currentBand = () => current;
export const severalBands = () => bands.length > 1;
/** Nobody has assigned a band to this user yet: only the account and, for admins, users and bands can be used. */
export const noBands = () => !bands.length;
export const canOpen = id => bands.some(b => b.id === id);

/** Address of an API path ('/api/…') for the band of this page. */
export const bandUrl = path => current.base + path;
/** Key for data kept on this device: the first band keeps the keys from before there were several. */
export const bandKey = key => localPrefix(current) + key;

async function fetchBands() {
    try {
        const res = await serverFetch('/api/bands', { cache: 'no-store' }, { timeout: TIMEOUT_MS });
        return res.ok ? bandList(await res.json()) : null;
    } catch {
        return null;
    }
}

/** fromServer: list is up to date, so a wanted band that is not in it is gone. */
function use(list, fromServer = false) {
    bands = list;
    current = chooseBand(list, wanted());
    const url = new URL(location.href);
    if (!severalBands()) {
        // Otherwise every start would look for the deleted band on the server first.
        if (fromServer && wanted() && wanted() !== current.id) {
            try { localStorage.removeItem(LAST_KEY); } catch { }
            url.searchParams.delete('band');
            history.replaceState(history.state, '', url);
        }
        return;
    }
    store(LAST_KEY, current.id);
    if (url.searchParams.get('band') !== current.id) {
        url.searchParams.set('band', current.id);
        history.replaceState(history.state, '', url);
    }
}

/**
 * Finds the band before the first page is drawn. With a list from an earlier visit this does not wait
 * for the server (stage without internet); the list is then refreshed for the next start.
 */
export async function initBands() {
    let known = null;
    try { known = bandList(JSON.parse(load(LIST_KEY))); } catch { }
    const id = wanted();
    const fresh = fetchBands().then(list => {
        if (list) store(LIST_KEY, JSON.stringify(list));
        return list;
    });
    if (known && (!id || known.some(b => b.id === id))) {
        use(known);
        fresh.then(list => {
            if (!list || JSON.stringify(list) === JSON.stringify(known)) return;
            window.dispatchEvent(new CustomEvent('sv-bands-changed'));
        });
        return;
    }
    const list = await fresh;
    use(list || known || [FIRST_BAND], !!list);
}

/** Takes over the bands of the server after a change in the administration. If the band of this page is gone, the first one follows. */
export async function refreshBands() {
    const list = await fetchBands();
    if (!list) return;
    store(LIST_KEY, JSON.stringify(list));
    use(list, true);
}

/** Opens the overview of another band. */
export function switchBand(id) {
    if (id === current.id) return;
    store(LAST_KEY, id);
    const url = new URL('/', location.origin);
    url.searchParams.set('band', id);
    url.hash = '#/';
    location.assign(url);
}
