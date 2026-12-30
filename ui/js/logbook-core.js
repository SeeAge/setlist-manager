// Rules of the mileage log without the DOM (tested in jstest/logbook-core.test.mjs). The trips come from
// internal/server/logbook.go.

/** Euros for each kilometer driven. */
export const RATE = 0.3;

export const euros = km => Math.round(km * RATE * 100) / 100;

/** A trip that is still ahead. It does not count yet. */
export const isPlanned = (trip, today) => trip.date > today;

/** Sums of the trips driven up to today: { gigs, rehearsals, meetings: { n, km }, n, km, euros, missing: trips without kilometers, planned }. */
export function sums(trips, today) {
    const out = { gigs: { n: 0, km: 0 }, rehearsals: { n: 0, km: 0 }, meetings: { n: 0, km: 0 }, n: 0, km: 0, euros: 0, missing: 0, planned: 0 };
    let tenths = 0; // adding up decimals would drift
    for (const trip of trips.filter(x => x.counts)) {
        if (isPlanned(trip, today)) { out.planned++; continue; }
        const kind = { gig: out.gigs, meeting: out.meetings }[trip.kind] || out.rehearsals;
        kind.n++;
        out.n++;
        if (trip.km == null) { out.missing++; continue; }
        const km = Math.round(trip.km * 10);
        kind.km = (Math.round(kind.km * 10) + km) / 10;
        tenths += km;
    }
    out.km = tenths / 10;
    out.euros = euros(out.km);
    return out;
}

/** "42,5" or "42.5" → 42.5, "" → null (calculated), anything else → undefined */
export function parseKm(text) {
    const value = text.trim().replace(',', '.');
    if (!value) return null;
    return /^\d{1,5}(\.\d+)?$/.test(value) ? Math.round(Number(value) * 10) / 10 : undefined;
}

/** What the server stores for a trip after a change; null means "as the gig or the calendar says". */
export function changed(trip, change) {
    const next = { counts: trip.counts, via: trip.via, km: trip.manual ? trip.km : null, ...change };
    return { band: trip.band, gigId: trip.gigId, date: trip.date, meeting: trip.meeting, ...next, counts: next.counts === !trip.reason ? null : next.counts };
}

/** Is the server still looking up distances that matter? */
export const isLooking = trips => trips.some(x => x.counts && !x.manual && x.problem === 'pending');
