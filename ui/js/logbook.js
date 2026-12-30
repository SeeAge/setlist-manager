// Mileage log for the tax return (#/logbook): the trips of the signed-in user to the rehearsals, meetings and gigs of a year,
// of the band of this page. The server works them out, see internal/server/logbook.go.
import { locale, serverText, t, tn, tx } from './i18n.js';
import { h } from './dom.js';
import { isoDate } from './core.js';
import { TOOLS, gigDate, homeLink, setTitle, viewButtons } from './nav.js';
import { api, messageBox } from './users.js';
import { currentBand } from './bands.js';
import { fetchSession, knownSession } from './session.js';
import { isAdmin } from './session-core.js';
import { RATE, changed, euros, isLooking, isPlanned, parseKm, sums } from './logbook-core.js';

const REASONS = {
    cancelled: t('cancelled'),
    unconfirmed: t('not confirmed'),
    absent: t('you were not there'),
    open: t('not known yet whether you were there'),
    substitute: t('you only help out in this band'),
    'no-place': t('no place in the calendar, probably online'),
    online: t('online'),
    'same-day': t('in the rehearsal room on the day of a rehearsal'),
};
const PROBLEMS = {
    pending: t('looking up the distance …'),
    failed: t('OpenStreetMap does not answer at the moment. The app tries again when you open this page later.'),
    off: t('please enter the kilometers'),
    'no-home': t('your home address is missing'),
    'no-room': t('the address of the rehearsal room is missing'),
    'no-address': t('the gig has no address'),
    'unknown-home': t('OpenStreetMap does not know your home address'),
    'unknown-room': t('OpenStreetMap does not know the address of the rehearsal room'),
    'unknown-address': t('OpenStreetMap does not know this address, please enter the kilometers or correct the address of the gig'),
    'unknown-place': t('OpenStreetMap does not know this place, please enter the kilometers'),
    'by-hand': t('the calendar has no address, please enter the kilometers'),
    'no-road': t('there is no road there, please enter the kilometers'),
};
/** Problems that concern many trips are named once above the table, the others in the row. */
const IN_ROW = ['pending', 'no-address', 'unknown-address', 'unknown-place', 'by-hand', 'no-road'];
const VIA = { '': t('direct'), there: t('via the rehearsal room on the way there'), both: t('via the rehearsal room both ways') };

const kmText = km => km.toLocaleString(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const euroText = value => value.toLocaleString(locale, { style: 'currency', currency: 'EUR' });

export function renderLogbook(app) {
    setTitle(TOOLS.logbook.name);
    let alive = true, timer = 0, log = null;
    const today = isoDate(new Date());
    let year = Number(today.slice(0, 4));
    const [box, say] = messageBox();
    const years = h('div', { class: 'cal-nav' });
    const print = h('button', { type: 'button', class: 'button', disabled: true, onclick: () => window.print() }, t('Print'));
    const reread = h('button', { type: 'button', class: 'button', hidden: true, title: t('Reads the entries of the Google calendar again'), onclick: rereadCalendar }, t('Read calendar again'));
    const paperTitle = h('span', { class: 'log-print' });
    const content = h('div', {}, h('p', { class: 'hint' }, t('Loading …')));
    app.replaceChildren(h('div', { class: 'home logbook' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, h('span', { class: 'log-screen' }, TOOLS.logbook.name), paperTitle), print, reread, viewButtons()), box, years, content));

    /** again: asks Google even if it has just been asked. True if the page shows the answer. */
    async function load(again = false) {
        clearTimeout(timer);
        const wanted = year;
        let next;
        try {
            next = await api(`/api/logbook?year=${wanted}&band=${encodeURIComponent(currentBand().id)}${again ? '&reread=1' : ''}`);
            if (!knownSession()) await fetchSession(); // first page on this device
        } catch (e) {
            if (!alive || wanted !== year) return;
            if (!log) content.replaceChildren();
            say(e.message, true);
            return;
        }
        if (!alive || wanted !== year) return;
        log = next;
        // Typing goes on while the distances come in.
        const typing = content.contains(document.activeElement) && document.activeElement.matches('.log-km, select');
        if (!typing) draw();
        if (typing || isLooking(log.trips)) timer = setTimeout(() => load(), 2500);
        return true;
    }

    async function rereadCalendar() {
        say('');
        reread.disabled = true;
        const done = await load(true);
        reread.disabled = false;
        if (!alive || !done || log.band.error) return; // the page says what went wrong
        const n = kind => log.trips.filter(x => x.kind === kind).length;
        say(t('Calendar read again: {rehearsals}, {meetings}.', { rehearsals: tn(n('rehearsal'), '{n} rehearsal', '{n} rehearsals'), meetings: tn(n('meeting'), '{n} meeting', '{n} meetings') }));
    }

    /** Sends a change; the page is drawn again with what the server has. */
    async function send(path, body) {
        say('');
        try { await api(path, { method: 'PUT', body }); } catch (e) { say(e.message, true); }
        if (document.activeElement?.matches('.log-km, select')) document.activeElement.blur(); // so that it is drawn again
        await load();
    }
    const change = (trip, what) => send('/api/logbook/trips', changed(trip, what));

    function draw() {
        print.disabled = false;
        const identity = knownSession()?.identity;
        const who = log.band.persons.find(p => p.id === log.band.personId)?.name || identity?.name || identity?.user;
        // The browser prints the title of the page, too, and offers it as the name of the PDF.
        document.title = paperTitle.textContent = [TOOLS.logbook.name, who, year].filter(Boolean).join(' - ');
        reread.hidden = !log.band.calendar;
        const button = (y, text, label) => h('button', { type: 'button', class: 'button small', title: label, 'aria-label': label, onclick: () => { year = y; load(); } }, text);
        years.replaceChildren(button(year - 1, '‹', t('Previous year')), h('h2', { 'aria-live': 'polite' }, year), button(year + 1, '›', t('Next year')),
            ...log.years.filter(y => y !== year).map(y => button(y, y)));
        const s = sums(log.trips, today);
        const sum = (value, text, cls = '') => h('div', { class: `log-sum ${cls}` }, h('b', {}, value), h('span', {}, text));
        content.replaceChildren(...[
            setup(),
            printHead(),
            h('div', { class: 'log-sums' },
                sum(`${kmText(s.rehearsals.km)} km`, tn(s.rehearsals.n, '{n} rehearsal', '{n} rehearsals')),
                s.meetings.n && sum(`${kmText(s.meetings.km)} km`, tn(s.meetings.n, '{n} meeting', '{n} meetings')),
                sum(`${kmText(s.gigs.km)} km`, tn(s.gigs.n, '{n} gig', '{n} gigs')),
                sum(`${kmText(s.km)} km`, tn(s.n, '{n} trip in total', '{n} trips in total'), 'total'),
                sum(euroText(s.euros), t('at {rate} per kilometer', { rate: euroText(RATE) }), 'total')),
            s.missing && h('div', { class: 'message error' }, isLooking(log.trips) ? tn(s.missing, 'The distance of {n} trip is still missing, the app is looking it up.', 'The distances of {n} trips are still missing, the app is looking them up.')
                : tn(s.missing, '{n} trip has no kilometers yet and is missing in the sum.', '{n} trips have no kilometers yet and are missing in the sum.')),
            ...[...new Set(log.trips.filter(x => x.counts && !x.manual && x.problem && !IN_ROW.includes(x.problem)).map(x => x.problem))]
                .map(problem => h('div', { class: 'message error' }, t('Kilometers are missing: {reason}', { reason: PROBLEMS[problem] }))),
            log.trips.length ? table() : h('p', { class: 'hint' }, t('No trips in this year.')),
            h('p', { class: 'hint' }, t('Kilometers are there and back. Trips that are still ahead do not count yet.'), ' ',
                h('span', { class: 'log-osm' }, tx('Distances: © {osm}, {fix}.', {
                    osm: h('a', { href: 'https://www.openstreetmap.org/copyright', target: '_blank', rel: 'noopener' }, t('OpenStreetMap contributors')),
                    fix: h('a', { href: 'https://www.openstreetmap.org/fixthemap', target: '_blank', rel: 'noopener' }, t('fix the map')),
                }))),
        ].filter(Boolean));
    }

    /** What the log needs to know: the addresses, and who the user is in the band. */
    function setup() {
        const account = text => h('a', { href: '#/account' }, text);
        const admin = isAdmin(knownSession()?.identity);
        const rows = [h('li', {}, t('Home address:'), ' ', log.home ? [log.home, ' (', account(t('change')), ')'] : h('b', {}, account(t('please enter it under “My account”'))))];
        const b = log.band;
        const who = h('select', { 'aria-label': t('Who are you in {band}?', { band: b.name }), onchange: () => send(`/api/logbook/bands/${b.id}`, { personId: Number(who.value) }) },
            h('option', { value: 0 }, t('please choose')), b.persons.map(p => h('option', { value: p.id }, p.name)));
        who.value = b.personId;
        rows.push(h('li', {}, tx('In {band} you are {who}.', { band: h('b', {}, b.name), who }), ...(b.personId > 0 ? [' ',
            ...b.room ? [t('Rehearsal room: {address}', { address: b.room })] : admin ? tx('The address of the rehearsal room is missing, please enter it under {link}.', { link: h('a', { href: '#/bands' }, t('Bands')) }) : [t('The address of the rehearsal room is missing. An administrator can enter it.')],
            !b.calendar && h('span', { class: 'hint' }, ' ', t('Without a Google calendar this band has no rehearsals and meetings here.')),
            b.error && h('div', { class: 'message error' }, t('Rehearsals and meetings are missing, because the calendar could not be read: {error}', { error: serverText(b.error) }))] : [])));
        return h('section', { class: 'ed-new log-setup' }, h('ul', {}, rows));
    }

    /** Only on paper: from where the trips go. */
    function printHead() {
        return h('div', { class: 'log-print log-from' }, h('p', {}, log.band.name),
            log.home && h('p', {}, t('Home address:'), ' ', log.home),
            log.band.room && h('p', {}, t('Rehearsal room: {address}', { address: log.band.room })));
    }

    function table() {
        return h('table', { class: 'log-table' },
            h('thead', {}, h('tr', {}, h('th', { class: 'log-check' }, t('Driven')), h('th', {}, t('Date')), h('th', {}, t('Occasion')), h('th', { class: 'log-print' }, t('Destination')), h('th', {}, t('Way')), h('th', { class: 'num' }, 'km'), h('th', { class: 'num' }, t('Euro')))),
            h('tbody', {}, log.trips.map(row)));
    }

    function row(x) {
        const gig = x.kind === 'gig', planned = isPlanned(x, today);
        const name = [x.title, gig && x.venue].filter(Boolean).join(' – ') || (gig ? t('Gig without a name') : t('Rehearsal'));
        const driven = h('input', { type: 'checkbox', checked: x.counts, title: t('Counts for the mileage log'), 'aria-label': t('{name} on {date} counts', { name, date: gigDate(x.date) }), onchange: () => change(x, { counts: driven.checked }) });
        const via = gig && x.counts && h('select', { 'aria-label': t('Way'), onchange: () => change(x, { via: via.value }) }, Object.entries(VIA).map(([value, text]) => h('option', { value }, text)));
        if (via) via.value = x.via;
        const km = x.counts && h('input', {
            type: 'text', inputmode: 'decimal', autocomplete: 'off', class: 'log-km' + (x.manual ? ' manual' : ''), value: x.km == null ? '' : x.km.toLocaleString(locale, { minimumFractionDigits: 1, useGrouping: false }),
            'aria-label': t('Kilometers there and back'),
            title: x.manual ? x.calculated == null ? t('Entered by you. Empty = calculate') : t('Entered by you, calculated are {km} km. Empty = calculate', { km: kmText(x.calculated) }) : t('Calculated. You can overwrite it.'),
            onchange: () => {
                const value = parseKm(km.value);
                if (value === undefined) { say(t('Please enter the kilometers as a number, e.g. 42.5'), true); km.focus(); return; }
                change(x, { km: value });
            },
        });
        const notes = [
            !x.counts && (x.reason ? REASONS[x.reason] : t('taken out by you')),
            x.counts && x.reason && t('{reason}, counted by you', { reason: REASONS[x.reason] }),
            planned && x.counts && t('still ahead'),
        ].filter(Boolean).join(' · ');
        return h('tr', { class: [!x.counts && 'off', planned && 'planned'].filter(Boolean).join(' ') || null },
            h('td', { class: 'log-check' }, driven), h('td', { class: 'log-date' }, gigDate(x.date)),
            h('td', { class: 'log-what' }, gig ? [h('a', { class: 't-gigs log-screen', href: `#/gigs/${x.gigId}` }, name), h('span', { class: 'log-print' }, name)] : name,
                !gig && x.venue && h('span', { class: 'hint log-screen' }, x.venue),
                notes && h('span', { class: 'hint' }, notes),
                x.found && x.kind !== 'rehearsal' && !x.manual && h('span', { class: 'hint log-osm' + (x.rough ? ' warn' : '') }, x.rough ? t('Only roughly found, please check: {place}', { place: x.found }) : x.found),
                x.counts && !x.manual && IN_ROW.includes(x.problem) && h('span', { class: 'hint warn' }, PROBLEMS[x.problem])),
            h('td', { class: 'log-print log-to' }, x.address),
            h('td', { class: 'log-via' }, via ? [via, h('span', { class: 'log-print' }, VIA[x.via])] : null), h('td', { class: 'num' }, km || null),
            h('td', { class: 'num' }, x.counts && x.km != null ? euroText(euros(x.km)) : null));
    }

    load();
    return () => {
        alive = false;
        clearTimeout(timer);
    };
}
