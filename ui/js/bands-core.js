// Band list logic without browser dependencies (tested in jstest/bands-core.test.mjs).

/** Stands for the first band until the server has sent the list. */
export const FIRST_BAND = { id: 'first-band', name: 'First Band', base: '' };

/** Valid bands of a server answer or stored list, empty if the user has none; null if it is no such list. */
export function bandList(value) {
    if (!Array.isArray(value)) return null;
    const list = value.filter(b => b && /^[a-z0-9-]+$/.test(b.id) && typeof b.name === 'string'
        && (b.base === '' || b.base === `/bands/${b.id}`));
    return list.length || !value.length ? list : null;
}

/** Band with this ID, otherwise the first one. */
export const chooseBand = (bands, id) => bands.find(b => b.id === id) || bands[0] || FIRST_BAND;

/** Prefix for keys on the device; empty for the first band, so its saved setlists stay valid. */
export const localPrefix = band => band.base ? `band/${band.id}/` : '';

/** Key of a saved setlist of any band ('setlist:e1', 'band/second-band/setlist:e1'). */
export const isSetlistKey = key => /^(band\/[a-z0-9-]+\/)?setlist:/.test(key);
