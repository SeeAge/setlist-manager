// The Google calendar of the band (#/calendar), and what it has on the day of a gig. The server reads it, see
// internal/gcal; absences are entered in the Google calendar itself.
import { locale, serverError, t, tx } from './i18n.js';
import { h } from './dom.js';
import { bandUrl } from './bands.js';
import { isoDate } from './core.js';
import { knownSession, serverFetch } from './session.js';
import { isAdmin } from './session-core.js';
import { TOOLS, homeLink, setTitle, viewButtons } from './nav.js';
import { addMonths, besidesGig, entriesOn, lastDay, monthDays, timeOn } from './calendar-core.js';

const formatDate = (date, options) => new Date(date + 'T12:00:00').toLocaleDateString(locale, options);

/** { connected, name, entries } of the days from from to to. */
async function load(from, to) {
    let res;
    try { res = await serverFetch(bandUrl(`/api/calendar?from=${from}&to=${to}`), { cache: 'no-store' }); } catch {
        throw new Error(t('Server not reachable. The calendar needs a connection.'));
    }
    if (!res.ok) throw new Error(serverError(await res.json().catch(() => null), res.status));
    return res.json();
}

/** "Holiday (Mia, 24/12 – 02/01)" */
function entryText(e, date) {
    const day = d => formatDate(d, { day: '2-digit', month: '2-digit' });
    const span = lastDay(e) > e.start.slice(0, 10) ? `${day(e.start.slice(0, 10))} – ${day(lastDay(e))}` : timeOn(e, date);
    const more = [e.who, span].filter(Boolean).join(', ');
    return (e.title || t('(no title)')) + (more ? ` (${more})` : '');
}

/** What else is in the calendar on the date of a gig, as one text; '' if nothing is, or without a calendar. */
export async function dayText(date, gigId) {
    if (!date) return '';
    try {
        const list = besidesGig((await load(date, date)).entries, date, gigId);
        return list.length ? t('In the calendar on {date}: {entries}', { date: formatDate(date, { dateStyle: 'medium' }), entries: list.map(e => entryText(e, date)).join(' · ') }) : '';
    } catch { return ''; }
}

/** Box with what else is in the calendar on a day. show(date, gigId) fills it; without a calendar it stays hidden. */
export function calendarDay() {
    const element = h('div', { class: 'cal-on-day', role: 'status', hidden: true });
    let shown = '';
    async function show(date, gigId) {
        const key = `${date} ${gigId}`;
        if (key === shown) return;
        shown = key;
        element.hidden = true;
        if (!date) return;
        try {
            const { connected, entries } = await load(date, date);
            if (key !== shown || !connected) return;
            const list = besidesGig(entries, date, gigId);
            element.classList.toggle('free', !list.length);
            element.replaceChildren(...(list.length ? [h('b', {}, t('In the calendar on this day:')), h('ul', {}, list.map(e => h('li', {}, entryText(e, date))))]
                : [t('Nothing else is in the calendar on this day.')]));
        } catch (e) {
            if (key !== shown) return;
            shown = ''; // asked again the next time
            element.classList.remove('free');
            element.replaceChildren(t('The calendar could not be read: {error}', { error: e.message }));
        }
        element.hidden = false;
    }
    return { element, show };
}

const MANUAL = 'https://github.com/SeeAge/setlist-manager/blob/main/docs/manual.md#google-calendar-of-the-band';
const REMEMBER = 'sv-calendar-month'; // coming back from a gig leads to the same month

export function renderCalendar(app) {
    let alive = true;
    const today = isoDate(new Date());
    let month = today;
    try { month = sessionStorage.getItem(REMEMBER) || today; } catch { /* private mode */ }
    const message = h('div', { class: 'message', hidden: true });
    const show = (...text) => { message.replaceChildren(...text); message.hidden = !text.length; };
    const title = h('h2', { 'aria-live': 'polite' });
    const name = h('span', { class: 'hint' });
    const grid = h('div', { class: 'cal-grid' });
    const step = (label, text, to) => h('button', { type: 'button', class: 'button small', title: label, 'aria-label': label, onclick: () => go(to()) }, text);
    const nav = h('div', { class: 'cal-nav' }, step(t('Previous month'), '‹', () => addMonths(month, -1)), title, step(t('Next month'), '›', () => addMonths(month, 1)),
        step(t('This month'), t('Today'), () => today), name);
    app.replaceChildren(h('div', { class: 'home calendar-page' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS.calendar.name), viewButtons()), message, nav, grid));
    setTitle(TOOLS.calendar.name);

    function entry(e, date) {
        const time = timeOn(e, date);
        const text = [time && h('time', {}, time + ' '), e.title || t('(no title)')];
        const attrs = { class: 'cal-entry' + (e.gigId ? e.part === 'gig' ? ' gig' : ' part' : ''), title: [entryText(e, date), e.location].filter(Boolean).join('\n') };
        if (e.gigId) return h('a', { ...attrs, href: `#/gigs/${e.gigId}` }, text);
        return /^https:\/\//.test(e.link) ? h('a', { ...attrs, href: e.link, target: '_blank', rel: 'noopener' }, text) : h('span', attrs, text);
    }

    function draw(entries) {
        const weekdays = monthDays(today).slice(0, 7).map(d => h('div', { class: 'cal-weekday' }, formatDate(d, { weekday: 'short' })));
        grid.replaceChildren(...weekdays, ...monthDays(month).map(d => {
            const list = entriesOn(entries, d);
            const cls = ['cal-day', d.slice(0, 7) !== month.slice(0, 7) && 'outside', d === today && 'today', !list.length && 'empty'].filter(Boolean).join(' ');
            return h('div', { class: cls }, h('span', { class: 'cal-date' }, Number(d.slice(8))),
                h('span', { class: 'cal-name' }, formatDate(d, { weekday: 'long', day: '2-digit', month: '2-digit' })), list.map(e => entry(e, d)));
        }));
    }

    async function go(date) {
        month = date;
        try { sessionStorage.setItem(REMEMBER, date); } catch { /* private mode */ }
        title.textContent = formatDate(date, { month: 'long', year: 'numeric' });
        const days = monthDays(date);
        try {
            const data = await load(days[0], days.at(-1));
            if (!alive || month !== date) return; // gone on to another month
            nav.hidden = grid.hidden = !data.connected;
            if (!data.connected) {
                show(...(!isAdmin(knownSession()?.identity) ? [t('No calendar yet. An administrator can connect the Google calendar of the band.')]
                    : !data.available ? tx('No calendar yet. The server needs the access data of a Google app first, see the {link}.', { link: h('a', { href: MANUAL, target: '_blank', rel: 'noopener' }, t('manual')) })
                    : tx('No calendar yet. Connect the Google calendar of the band under {link}.', { link: h('a', { href: '#/bands' }, t('Bands')) })));
                return;
            }
            message.classList.remove('error');
            show();
            name.textContent = t('Google calendar “{name}”. Absences are entered there.', { name: data.name });
            draw(data.entries);
        } catch (e) {
            if (!alive || month !== date) return;
            grid.replaceChildren();
            show(e.message);
            message.classList.add('error');
        }
    }
    go(month);
    return () => { alive = false; };
}
