// Gigs of the year (#/gigs, #/gigs/<id>): table, and next to it the chosen gig with times, line-up, technology and
// terms. The table can be edited in place, too. A gig and its setlist share their data, see internal/editor/gigs.go.
// Every change is saved at once.
import { locale, serverError, t, tx } from './i18n.js';
import { durationInput, h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { columnWidths, deviceWidths } from './column-widths.js';
import { bandUrl } from './bands.js';
import { serverFetch, substituteView } from './session.js';
import { getSettings, saveStageColumns } from './data.js';
import { tableColumns } from './column-panel.js';
import { TOOLS, homeLink, setTitle, viewButtons } from './nav.js';
import { ROLES } from './songbase-core.js';
import { isoDate } from './core.js';
import { calendarDay, dayText } from './calendar.js';
import {
    AUDIENCES, STATES, extraChoices, extraSubstitutes, fieldsOf, gigsOfYear, hoursText, lineup, memberRole, nextAttendance,
    replacementsFor, setAttendance, setReplacement, substituteOf, suggestions, yearsOf,
} from './gigs-core.js';

const MAX_STEPS = 100;
const SUGGESTED = ['venue', 'address', 'kind', 'organizer', 'pa', 'equipment', 'backline', 'mixer', 'fx'];
const OVERNIGHT = { yes: t('Yes'), no: t('No') };
const ATTENDANCE = { present: t('there'), absent: t('missing'), sought: t('missing, substitute wanted'), open: t('not known yet') };
const SIGNS = { present: '✓', absent: '✕', sought: '✕', open: '?' };
const IN_LINEUP = ['arrive', 'soundcheck', 'duration']; // on the phone these columns are a line in the cell of the line-up
const roleName = role => role === 'vocal' ? t('Vocals') : ROLES[role] ?? role;

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable. The gigs need a connection.'));
    }
    if (!res.ok) throw Object.assign(new Error(serverError(await res.json().catch(() => null), res.status)), { status: res.status });
    return res.status === 204 ? null : res.json();
}

const formatDate = (date, options) => new Date(date + 'T12:00:00').toLocaleDateString(locale, options);
const approx = (gig, field, text) => text && gig.approx.includes(field) ? t('approx. {value}', { value: text }) : text;

/** "3:30" or "03:30" → seconds, "" or invalid → 0 */
function parseHours(text) {
    const m = String(text).trim().match(/^(\d{1,2}):(\d{1,2})$/);
    return m ? Number(m[1]) * 3600 + Number(m[2]) * 60 : 0;
}
const hoursValue = sec => sec ? `${String(Math.floor(sec / 3600)).padStart(2, '0')}:${String(Math.floor(sec % 3600 / 60)).padStart(2, '0')}` : '';

export function renderGigs(app, startId) {
    const today = isoDate(new Date()), thisYear = Number(today.slice(0, 4));
    let alive = true;
    let gigs = [], persons = new Map();
    let editable = false, terms = false;
    let selected = startId || null;
    let editing = false; // the cells of the table are inputs
    let rowIds = null;   // rows while editing: they stay where they are, even with another date
    let year = thisYear;
    const undo = [], redo = []; // own changes on this page: { id, patch, label }, patch = the former values
    let queue = Promise.resolve(); // one request after the other, each based on the result of the last
    let waiting = 0;
    let dayNote = ''; // what the calendar has on the new date of a gig
    const onDay = calendarDay();

    const message = h('div', { class: 'message', hidden: true });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };
    const status = h('span', { class: 'hint sb-stepinfo', role: 'status' });
    const undoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(true) }, t('↶ Undo'));
    const redoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(false) }, t('↷ Redo'));
    const prevYear = h('button', { type: 'button', class: 'button small', title: t('Previous year'), onclick: () => changeYear(-1) }, '‹');
    const nextYear = h('button', { type: 'button', class: 'button small', title: t('Next year'), onclick: () => changeYear(1) }, '›');
    const yearText = h('b', { class: 'gig-year', 'aria-live': 'polite' });
    const stateSel = h('select', { 'aria-label': t('Status'), onchange: () => { rowIds = null; draw(); } }, h('option', { value: '' }, t('Every status')),
        Object.entries(STATES).map(([k, text]) => h('option', { value: k }, text)));
    const editBtn = h('button', {
        type: 'button', class: 'button gig-edit', hidden: true, onclick: () => setEditing(!editing),
        title: t('Change date, status, times, length and line-up right in the table'),
    }, t('✎ Edit in the table'));
    const newBtn = h('button', { type: 'button', class: 'button primary', hidden: true, onclick: () => create() }, t('+ Gig'));
    const tbody = h('tbody');
    const empty = h('p', { class: 'hint' });
    const thead = h('thead');
    const table = h('table', { class: 'sb-table gig-table' }, thead, tbody);
    const panel = h('aside', { class: 'sb-panel', hidden: true });
    const body = h('div', { class: 'sb-body' }, h('div', { class: 'sb-main' }, h('div', { class: 'sb-list' }, table, empty)), panel);
    // Next to the open panel there are fewer columns, and the inputs need more room, so these widths are kept apart.
    const widths = columnWidths(table, deviceWidths(() => body.classList.contains('with-panel') ? 'gigs-panel' : editing ? 'gigs-edit' : 'gigs'));
    const head = h('div', { class: 'sb-head' }, h('header', { class: 'sb-top' },
        homeLink(), h('h1', {}, TOOLS.gigs.name), h('span', { class: 'gig-years' }, prevYear, yearText, nextYear), stateSel,
        h('span', { class: 'sb-spacer' }), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), widths.reset, editBtn, newBtn, viewButtons()));
    const root = h('div', { class: 'songbase gigs' }, head, message, body);
    app.replaceChildren(root);
    const resize = new ResizeObserver(() => root.style.setProperty('--head-h', head.offsetHeight + 'px'));
    resize.observe(head);
    setTitle(TOOLS.gigs.name);

    // Columns: show = content of the cell, edit = its input and what follows it, opt = hidden next to the open form,
    // extra = not shown until the band chooses it, name = in the list of columns.
    const textCol = (key, label, more) => ({ label, show: g => g[key], edit: g => [textInput(g, key)], ...more });
    const timeCol = (label, name, text, input, more) => ({
        label, cls: 'gig-time', show: g => approx(g, name, text(g)), edit: g => [input(g), approxBox(g, name)], ...more,
    });
    const clockCol = (label, name, key, more) => timeCol(label, name, g => g[key], g => clockInput(g, key), more);
    const choiceCol = (key, label, options) => ({ label, opt: true, extra: true, show: g => options[g[key]], edit: g => [choiceInput(g, key, options, t('open'))] });
    const extra = { opt: true, extra: true };
    const termsCol = (key, label) => textCol(key, label, { ...extra, terms: true, name: `${label} (${t('not everybody sees this')})` });
    const COLS = {
        date: { label: t('Date'), cls: 'gig-date', show: g => g.date ? formatDate(g.date, { weekday: 'short', day: '2-digit', month: '2-digit' }) : t('open##date'), edit: g => [dateInput(g)] },
        state: { label: t('Status'), show: g => h('span', { class: `gig-state ${g.state}` }, STATES[g.state]), edit: g => [choiceInput(g, 'state', STATES)] },
        title: textCol('title', t('Occasion'), { cls: 'gig-title', show: g => titleOf(g) }),
        venue: textCol('venue', t('Venue'), { cls: 'gig-venue', opt: true }),
        arrive: clockCol(t('On site'), 'arrive', 'arriveTime', { opt: true }),
        soundcheck: clockCol(t('Soundcheck'), 'soundcheck', 'soundcheckTime', { opt: true }),
        start: clockCol(t('Start'), 'start', 'startTime'),
        duration: timeCol(t('Length with breaks'), 'duration', g => hoursText(g.targetDurationSec), g => lengthInput(g), { opt: true }),
        lineup: { label: t('Line-up'), cls: 'gig-lineup', show: g => lineupText(g), edit: g => [memberChips(g), replacements(g), extraList(g)].flat() },
        setlist: { label: t('Setlist'), cls: 'gig-setlist', show: g => setlistButton(g) },
        address: textCol('address', t('Address'), extra),
        kind: textCol('kind', t('Kind of event'), extra),
        audience: choiceCol('audience', t('Public or private'), AUDIENCES),
        overnight: choiceCol('overnight', t('Overnight stay'), OVERNIGHT),
        organizer: textCol('organizer', t('Organizer'), extra),
        pa: textCol('pa', t('PA'), extra),
        equipment: textCol('equipment', t('We bring along'), extra),
        fx: textCol('fx', t('Effects'), extra),
        backline: textCol('backline', t('Backline'), extra),
        mixer: textCol('mixer', t('Sound engineer'), extra),
        fee: termsCol('fee', t('Fee')),
        admission: termsCol('admission', t('Admission')),
        notes: { label: t('Notes'), cls: 'gig-notes', ...extra, show: g => g.notes, edit: g => [notesInput(g, 2)] },
    };
    const STANDARD = Object.keys(COLS).filter(k => !COLS[k].extra);
    let columns = STANDARD; // the columns the band has chosen, in their order
    // The server does not send fee and admission to everybody, and to substitutes only where and when.
    const shownColumns = () => columns.filter(k => (!COLS[k].terms || terms) && (!COLS[k].extra || k === 'address' || !substituteView()));
    const picker = tableColumns({
        name: TOOLS.gigs.name, body, standard: STANDARD,
        labels: Object.fromEntries(Object.entries(COLS).map(([k, c]) => [k, c.name || c.label])),
        beforeOpen() { if (selected) open(null); }, // the form needs the place next to the table
        apply(next) { columns = next; tbody.replaceChildren(); draw(); },
        save: next => saveStageColumns('gigs', next),
    });
    editBtn.before(picker.button);
    const drawHead = () => thead.replaceChildren(h('tr', {}, shownColumns().map(k => h('th', { class: COLS[k].opt ? 'gig-opt' : null, 'data-col': k }, COLS[k].label))));
    /** A cell of the table. On the phone, columns without a fixed place in the card get a line with their name. */
    const cell = (key, ...content) => {
        const { cls, opt, extra: own, label } = COLS[key];
        const line = own || (IN_LINEUP.includes(key) && !columns.includes('lineup'));
        return h('td', { class: [cls, opt && 'gig-opt'].filter(Boolean).join(' ') || null, 'data-col': key, 'data-label': line ? label : null }, ...content);
    };

    const current = () => gigs.find(g => g.id === selected);
    const titleOf = g => g.title || g.venue || t('Gig without a name');

    async function load() {
        const data = await api('/api/gigs');
        gigs = data.gigs;
        persons = new Map(data.persons.map(p => [p.id, p]));
    }

    // ------------------------------------------------------------ changes

    function updateSteps() {
        undoBtn.hidden = redoBtn.hidden = !editable;
        undoBtn.disabled = !undo.length && !waiting;
        redoBtn.disabled = !redo.length;
        undoBtn.title = t('Undo (Ctrl+Z)') + (undo.length ? ` – ${undo.at(-1).label}` : '');
        redoBtn.title = t('Redo (Ctrl+Y)') + (redo.length ? ` – ${redo.at(-1).label}` : '');
    }

    // Leaving a field with a click saves it. Drawing before the button is up again would take the click away.
    let pressed = false;
    root.addEventListener('pointerdown', e => { pressed = e.pointerType === 'mouse'; });
    const onRelease = () => { pressed = false; };
    document.addEventListener('pointerup', onRelease);
    const released = () => pressed && new Promise(done => document.addEventListener('pointerup', () => setTimeout(done), { once: true }));

    /** Runs a change after the ones before it and shows the new state. job returns the text for the status. */
    function enqueue(job) {
        waiting++;
        status.textContent = t('Saving …##now');
        updateSteps();
        queue = queue.then(async () => {
            dayNote = '';
            try {
                const text = await job();
                if (alive) { show(dayNote); status.textContent = text; }
            } catch (e) {
                if (alive) { show(e.message, true); status.textContent = t('Not saved'); }
            }
            waiting--;
            await released();
            if (alive) { draw(); updateSteps(); }
        });
        return queue;
    }

    /** Saves changed fields and returns the former values. patch: the fields, or a function that gives them from the gig as saved last. */
    async function put(id, patch) {
        for (let again = false; ; again = true) {
            const gig = gigs.find(g => g.id === id);
            if (!gig) throw new Error(t('This gig no longer exists.'));
            const fields = typeof patch === 'function' ? patch(gig) : patch;
            try {
                const saved = await api(`/api/gigs/${id}`, { method: 'PUT', body: { ...gig, ...fields } });
                gigs[gigs.indexOf(gig)] = saved;
                sort();
                return fieldsOf(gig, fields);
            } catch (e) {
                // Changed elsewhere, for example in the setlist: only these fields go on top of the new state.
                if (e.status !== 409 || again) throw e;
                await load();
            }
        }
    }
    const sort = () => gigs.sort((a, b) => !a.date - !b.date || a.date.localeCompare(b.date) || a.startTime.localeCompare(b.startTime) || a.id - b.id);

    const save = (id, patch) => enqueue(async () => {
        const before = await put(id, patch);
        const saved = gigs.find(g => g.id === id);
        const label = titleOf(saved);
        if (editing && 'date' in before && before.date !== saved.date) dayNote = await dayText(saved.date, id); // the form shows it by itself
        undo.push({ id, patch: before, label });
        if (undo.length > MAX_STEPS) undo.shift();
        redo.length = 0;
        return t('“{name}” saved', { name: label });
    });

    function stepBack(back) {
        if (!editable) return;
        enqueue(async () => {
            const [from, to] = back ? [undo, redo] : [redo, undo];
            const step = from.at(-1);
            if (!step) return '';
            to.push({ ...step, patch: await put(step.id, step.patch) });
            from.pop();
            if (editing) reveal(step.id); else select(step.id);
            return back ? t('Undone: {step}', { step: step.label }) : t('Redone: {step}', { step: step.label });
        });
    }

    function create() {
        enqueue(async () => {
            const gig = await api('/api/gigs', { method: 'POST', body: { date: year > thisYear ? `${year}-01-01` : year === thisYear ? today : '' } });
            gigs.push(gig);
            sort();
            stateSel.value = '';
            if (editing) reveal(gig.id); else select(gig.id);
            focusNext = 'date';
            newId = gig.id;
            return t('Gig added');
        });
    }

    async function remove(gig) {
        if (!await confirmDelete(t('Delete gig?'), t('“{name}” is deleted with all its details. This cannot be undone.', { name: titleOf(gig) }))) return;
        enqueue(async () => {
            await api(`/api/gigs/${gig.id}`, { method: 'DELETE' });
            gigs = gigs.filter(g => g.id !== gig.id);
            for (const steps of [undo, redo]) steps.splice(0, steps.length, ...steps.filter(s => s.id !== gig.id));
            select(null);
            return t('“{name}” deleted.', { name: titleOf(gig) });
        });
    }

    // ------------------------------------------------------------ table

    let focusNext = null, newId = 0; // the input to go to after the next drawing, in the row newId when editing the table

    /** Opens a gig next to the table. Only the address changes, the page stays. */
    function select(id) {
        selected = id;
        const gig = current();
        if (gig?.date) year = Number(gig.date.slice(0, 4));
        else if (gig && year < thisYear) year = thisYear;
        history.replaceState(null, '', id ? `#/gigs/${id}` : '#/gigs');
    }
    const open = id => { if (id) picker.close(); select(id); draw(); if (panel.offsetWidth === root.offsetWidth) scrollTo(0, 0); };

    function changeYear(by) {
        const years = yearsOf(gigs, thisYear);
        // One year ahead can always be planned.
        year = Math.min(years.at(-1) + 1, Math.max(years[0], year + by));
        rowIds = null;
        select(null);
        draw();
    }

    function setEditing(on) {
        editing = on;
        rowIds = null;
        root.classList.toggle('sb-editing', on);
        widths.apply();
        editBtn.textContent = on ? t('✓ Done') : t('✎ Edit in the table');
        editBtn.classList.toggle('primary', on);
        if (on) select(null); // the panel and the table do not edit at the same time
        draw();
    }

    /** Makes sure that the row of a gig is there while the table is edited. */
    function reveal(id) {
        const { date } = gigs.find(g => g.id === id);
        if (rowIds?.includes(id)) return;
        year = date ? Number(date.slice(0, 4)) : Math.max(year, thisYear);
        stateSel.value = '';
        rowIds = null;
    }

    function lineupText(gig) {
        const { missing, open: unknown, sought, substitutes } = lineup(gig, persons);
        const parts = [missing.length && t('without {names}', { names: missing.join(', ') }),
            ...substitutes.map(s => `${roleName(s.role)}: ${s.name}`)].filter(Boolean);
        // On the phone the other times have no column of their own.
        const more = [
            columns.includes('arrive') && [t('On site'), approx(gig, 'arrive', gig.arriveTime)], columns.includes('soundcheck') && [t('Soundcheck'), approx(gig, 'soundcheck', gig.soundcheckTime)],
            columns.includes('duration') && [t('Length with breaks'), approx(gig, 'duration', hoursText(gig.targetDurationSec))],
        ].filter(x => x && x[1]).map(([label, value]) => `${label} ${value}`).join(' · ');
        return [more && h('div', { class: 'gig-more' }, more), parts.join(' · ') || (unknown.length ? '' : t('Everybody')),
            sought.length > 0 && h('span', { class: 'tag bad' }, t('substitute wanted for {names}', { names: sought.join(', ') })),
            unknown.length > 0 && (!gig.date || gig.date >= today) && h('span', { class: 'tag warn' }, t('open: {names}', { names: unknown.join(', ') }))];
    }

    function setlistButton(gig) {
        if (gig.setlistId) return h('a', { class: 'button small tool-link t-setlists', href: `#/editor/${gig.setlistId}` }, t('Open##setlist'));
        return editable && gig.date >= today && gig.state !== 'cancelled'
            && h('a', { class: 'button small primary', href: `${TOOLS.setlists.href}?gig=${gig.id}`, title: t('Create a setlist with the date, length and line-up of this gig') }, t('Create##setlist'));
    }

    function row(gig) {
        const next = gig.date >= today;
        return h('tr', {
            class: [gig.id === selected && 'selected', gig.state === 'cancelled' && 'inactive', gig.date && !next && 'gig-past'].filter(Boolean).join(' ') || null,
            tabindex: 0, 'data-id': gig.id,
            onclick: e => { if (!e.target.closest('a')) open(gig.id); },
            onkeydown: e => { if (e.key === 'Enter' && e.target === e.currentTarget) open(gig.id); },
        },
        shownColumns().map(key => cell(key, COLS[key].show(gig))));
    }

    // ------------------------------------------------------------ inputs of the table and the panel

    /** An input that saves when it is left or with Enter: date and time fields report a change with every key. */
    function bind(input, key, value, apply) {
        input.dataset.key = key;
        input.value = input.dataset.saved = value;
        let sent = null; // Enter saves, and so does the focus that then moves on
        const commit = () => {
            if (drawing) return; // removed from the page, not left
            if (input.validity.badInput || (input.required && !input.value)) input.value = input.dataset.saved; // half-typed or needed
            if (input.value === input.dataset.saved || input.value === sent) return;
            sent = input.value;
            apply(input.value);
        };
        input.addEventListener('input', () => { sent = null; });
        input.addEventListener(input.tagName === 'SELECT' ? 'change' : 'blur', commit);
        if (input.tagName === 'INPUT') input.addEventListener('keydown', e => { if (e.key === 'Enter') commit(); });
        return input;
    }

    const dateInput = gig => bind(h('input', { type: 'date', required: !!gig.setlistId, max: '9999-12-31' }), 'date', gig.date, value => save(gig.id, { date: value }));
    const textInput = (gig, key) => bind(h('input', {
        type: 'text', maxlength: 300, autocomplete: 'off', list: SUGGESTED.includes(key) ? `gig-${key}` : null,
    }), key, gig[key], value => save(gig.id, { [key]: value.trim() }));
    function choiceInput(gig, key, options, empty) {
        const el = h('select', {}, empty && h('option', { value: '' }, empty), Object.entries(options).map(([k, v]) => h('option', { value: k }, v)));
        return bind(el, key, gig[key], value => save(gig.id, { [key]: value }));
    }
    const notesInput = (gig, rows) => bind(h('textarea', { rows, maxlength: 5000 }), 'notes', gig.notes, value => save(gig.id, { notes: value }));
    const clockInput = (gig, key) => bind(h('input', { type: 'time' }), key, gig[key], value => save(gig.id, { [key]: value }));
    function lengthInput(gig) {
        const input = durationInput({});
        return bind(input, 'targetDurationSec', hoursValue(gig.targetDurationSec), value => {
            if (value && !parseHours(value)) input.value = input.dataset.saved;
            else save(gig.id, { targetDurationSec: parseHours(value) });
        });
    }
    const approxBox = (gig, name) => h('label', { class: 'check' }, h('input', {
        type: 'checkbox', checked: gig.approx.includes(name), 'data-key': `approx-${name}`,
        onchange: e => { const on = e.target.checked; save(gig.id, g => ({ approx: [...g.approx.filter(x => x !== name), ...(on ? [name] : [])] })); },
    }), t('approx.'));

    // ------------------------------------------------------------ editing right in the table

    function editRow(gig) {
        const openBtn = () => h('button', {
            type: 'button', class: 'icon sb-open', title: t('Open in the form (all fields)'), tabindex: -1,
            onclick: () => { setEditing(false); open(gig.id); },
        }, '›');
        const opener = columns.includes('date') ? 'date' : 'title';
        const tr = h('tr', { class: gig.state === 'cancelled' ? 'inactive' : null, 'data-id': gig.id }, shownColumns().map(key => {
            const col = COLS[key];
            if (!col.edit) return cell(key, col.show(gig));
            const content = col.edit(gig);
            const input = content[0];
            if (key !== 'lineup') {
                input.classList.add('sb-in');
                input.title = col.label;
                input.setAttribute('aria-label', `${col.label} – ${titleOf(gig)}`);
            }
            const td = cell(key, key === opener ? [openBtn(), ...content] : content);
            td.classList.add('sb-cell');
            return td;
        }));
        tr.gig = gig;
        return tr;
    }

    const unsaved = cell => [...cell.querySelectorAll('[data-saved]')].some(el => el.value !== el.dataset.saved);

    /** Brings the rows up to date. A cell with the focus, or with a value that is still being saved, stays as it is. */
    function refreshRows(shown) {
        const rows = [...tbody.children];
        if (rows.length !== shown.length || rows.some((tr, i) => tr.gig?.id !== shown[i].id)) {
            tbody.replaceChildren(...shown.map(editRow));
            return;
        }
        rows.forEach((tr, i) => {
            if (tr.gig === shown[i] && !unsaved(tr)) return;
            const fresh = editRow(shown[i]);
            const focus = document.activeElement;
            [...tr.children].forEach((cell, c) => {
                const next = fresh.children[0]; // moves out of the fresh row, or is dropped
                const key = cell.contains(focus) && focus.dataset.key;
                if (unsaved(cell) && (key || waiting)) {
                    cell.querySelectorAll('[data-saved]').forEach(el => { el.dataset.saved = next.querySelector(`[data-key="${el.dataset.key}"]`).dataset.saved; });
                    next.remove();
                } else if (tr.gig === shown[i] && !unsaved(cell)) {
                    next.remove();
                } else if (key && 'saved' in focus.dataset) {
                    // Not replaced: a time field would forget which part of it is being typed.
                    const value = next.querySelector(`[data-key="${key}"]`).value;
                    focus.dataset.saved = value;
                    if (focus.value !== value && !focus.validity.badInput) focus.value = value;
                    cell.querySelectorAll('[type=checkbox]').forEach(el => { el.checked = next.querySelector(`[data-key="${el.dataset.key}"]`).checked; });
                    next.remove();
                } else {
                    cell.replaceWith(next);
                    if (key) next.querySelector(`[data-key="${key}"]`)?.focus({ preventScroll: true });
                }
            });
            tr.className = fresh.className;
            tr.gig = shown[i];
        });
    }

    // Keys as in the table of the repertoire: Enter / ↓ next row, Shift+Enter / ↑ row above, Esc takes back the typing.
    tbody.addEventListener('keydown', e => {
        const input = editing && e.target.closest('.sb-in');
        if (!input) return;
        if (e.key === 'Escape') {
            e.preventDefault(); e.stopPropagation();
            input.value = input.dataset.saved;
            input.blur();
            return;
        }
        if (input.tagName === 'TEXTAREA') return;
        const plain = input.type === 'text' && !input.list && !e.altKey;
        const by = e.key === 'Enter' ? (e.shiftKey ? -1 : 1) : plain && e.key === 'ArrowDown' ? 1 : plain && e.key === 'ArrowUp' ? -1 : 0;
        if (!by) return;
        e.preventDefault();
        const tr = input.closest('tr');
        const next = (by > 0 ? tr.nextElementSibling : tr.previousElementSibling)?.querySelector(`[data-key="${input.dataset.key}"]`);
        if (next) { next.focus(); next.select?.(); } else if (e.key === 'Enter') input.blur();
    });

    // ------------------------------------------------------------ one gig

    function form(gig) {
        const field = (label, input, cls = '') => h('label', { class: 'sb-f ' + cls }, h('span', {}, label), input);
        const text = (key, label, cls) => field(label, textInput(gig, key), cls);
        const choice = (key, label, options, empty) => field(label, choiceInput(gig, key, options, empty));
        const time = (name, label, input) => h('div', { class: 'sb-f gig-clock' }, h('label', {}, h('span', {}, label), input), approxBox(gig, name));
        const clock = (name, key, label) => time(name, label, clockInput(gig, key));

        return h('fieldset', { disabled: !editable },
            h('section', {}, h('div', { class: 'sb-fields' },
                field(t('Date'), dateInput(gig)),
                choice('state', t('Status'), STATES),
                onDay.element,
                text('title', t('Occasion'), 'wide'),
                text('venue', t('Venue')), !substituteView() && text('kind', t('Kind of event')),
                text('address', t('Address'), 'wide'),
                clock('arrive', 'arriveTime', t('On site')), clock('soundcheck', 'soundcheckTime', t('Soundcheck')), clock('start', 'startTime', t('Start')),
                time('duration', t('Length with breaks'), lengthInput(gig)))),
            h('section', {}, h('h3', {}, t('Line-up')), lineupForm(gig).flat()),
            !substituteView() && [
                h('section', {}, h('div', { class: 'sb-fields' },
                    choice('audience', t('Public or private'), AUDIENCES, t('open')),
                    choice('overnight', t('Overnight stay'), OVERNIGHT, t('open')),
                    text('organizer', t('Organizer'), 'wide'))),
                h('section', {}, h('h3', {}, t('Technology')), h('div', { class: 'sb-fields' },
                    text('pa', t('PA')), text('equipment', t('We bring along')), text('fx', t('Effects')), text('backline', t('Backline')), text('mixer', t('Sound engineer')))),
                terms && h('section', {}, h('h3', {}, t('Terms'), ' ', h('span', { class: 'hint' }, t('not everybody sees this'))),
                    h('div', { class: 'sb-fields' }, text('fee', t('Fee')), text('admission', t('Admission')))),
                h('section', {}, field(t('Notes'), notesInput(gig, 3), 'wide')),
            ]);
    }

    const member = a => persons.get(a.personId);

    /** The members to click, singers and musicians in rows of their own. */
    function memberChips(gig) {
        const chip = a => {
            const p = member(a);
            return h('button', {
                type: 'button', class: `chip gig-member ${a.state}`, 'data-key': `member-${p.id}`,
                title: t('{name}: {state} (click to change)', { name: p.name, state: ATTENDANCE[a.state] }),
                onclick: () => save(gig.id, g => setAttendance(g, p.id, nextAttendance(g.lineup.find(x => x.personId === p.id)?.state))),
            }, `${SIGNS[a.state]} ${p.name}`);
        };
        const known = gig.lineup.filter(member);
        return [known.filter(a => !member(a).instrumentalist), known.filter(a => member(a).instrumentalist)]
            .filter(g => g.length).map(g => h('div', { class: 'gig-members' }, g.map(chip)));
    }

    /** Who stands in for the missing members. */
    function replacements(gig) {
        return gig.lineup.filter(a => member(a) && (a.state === 'absent' || a.state === 'sought')).map(a => {
            const p = member(a);
            const choices = replacementsFor(gig, p, persons);
            const el = h('select', { 'data-key': `replace-${p.id}`, onchange: () => save(gig.id, g => setReplacement(g, p, el.value)) },
                h('option', { value: '' }, choices.length ? t('nobody') : t('no matching substitute')), h('option', { value: 'sought' }, t('wanted')),
                choices.map(c => h('option', { value: c.id }, c.name)));
            el.value = substituteOf(gig, p.id)?.personId ?? (a.state === 'sought' ? 'sought' : '');
            return h('label', { class: 'gig-sub' }, h('span', {}, tx('Substitute for {name}', { name: h('span', {}, h('b', {}, p.name), !p.instrumentalist && memberRole(p) !== 'vocal' && ` (${roleName(memberRole(p))})`) })), el);
        });
    }

    /** Substitutes who stand in for nobody. */
    const extraList = gig => extraSubstitutes(gig).map(s => h('div', { class: 'gig-sub' },
        h('span', {}, t('Substitute')), h('b', {}, `${persons.get(s.personId)?.name ?? '?'} (${roleName(s.role)})`),
        editable && h('button', {
            type: 'button', class: 'icon', title: t('Remove substitute'),
            onclick: () => save(gig.id, g => ({ substitutes: g.substitutes.filter(x => x.personId !== s.personId) })),
        }, '×')));

    function lineupForm(gig) {
        const extra = extraChoices(gig, persons);
        const add = h('select', { 'data-key': 'add-substitute', 'aria-label': t('Another substitute') },
            h('option', { value: '' }, t('+ Another substitute …')),
            extra.map((c, i) => h('option', { value: i }, `${persons.get(c.personId).name} (${roleName(c.role)})`)));
        add.addEventListener('change', () => {
            const c = extra[Number(add.value)];
            if (add.value !== '' && c) save(gig.id, g => ({ substitutes: [...g.substitutes.filter(s => s.personId !== c.personId), { ...c, replacesPersonId: null }] }));
        });
        return [
            editable && h('p', { class: 'hint' }, t('Click a name: there, missing, not known yet.')),
            memberChips(gig), replacements(gig), extraList(gig),
            editable && extra.length > 0 && add,
            editable && !gig.lineup.some(a => member(a)?.instrumentalist) && h('p', { class: 'hint' }, tx('Musicians who only play appear here once they are entered under {link} as “Band” with their instrument.', {
                link: h('a', { class: 't-people', href: TOOLS.people.href }, TOOLS.people.name),
            })),
        ];
    }

    function drawPanel() {
        const gig = current();
        // The form is rebuilt after each change: keep the focus, the scroll position and what is just being typed.
        const active = panel.contains(document.activeElement) ? document.activeElement : null;
        const at = focusNext || active?.dataset.key;
        const typed = !focusNext && active?.dataset.saved !== undefined && active.value !== active.dataset.saved ? active.value : null;
        const sameGig = panel.dataset.id === String(gig?.id);
        const scroll = panel.scrollTop;
        focusNext = null;
        panel.hidden = !gig;
        body.classList.toggle('with-panel', !!gig);
        widths.apply();
        panel.dataset.id = gig?.id ?? '';
        if (!gig) { panel.replaceChildren(); return; }
        if (!substituteView()) onDay.show(gig.date, gig.id);
        panel.replaceChildren(
            h('div', { class: 'sb-panel-head' }, h('h2', {}, titleOf(gig)),
                h('button', { type: 'button', class: 'icon', title: t('Close (Esc)'), onclick: () => open(null) }, '×')),
            h('form', { class: 'sb-form', onsubmit: e => e.preventDefault() }, form(gig)),
            h('div', { class: 'gig-actions' },
                gig.setlistId ? h('a', { class: 'button tool-link t-setlists', href: `#/editor/${gig.setlistId}` }, t('Open setlist'))
                    : editable && (gig.date ? gig.state !== 'cancelled' && h('a', { class: 'button primary', href: `${TOOLS.setlists.href}?gig=${gig.id}` }, t('Create setlist'))
                        : h('span', { class: 'hint' }, t('A setlist needs a date.'))),
                editable && !gig.setlistId && h('button', { type: 'button', class: 'button danger', onclick: () => remove(gig) }, t('Delete gig …'))));
        panel.scrollTop = sameGig ? scroll : 0;
        const el = at && (sameGig || !active) && panel.querySelector(`[data-key="${at}"]`);
        if (!el) return;
        if (typed !== null) el.value = typed;
        el.focus({ preventScroll: true });
    }

    const lists = h('div', { hidden: true });
    root.append(lists);

    let drawing = false;
    function draw() {
        drawing = true;
        try { drawAll(); } finally { drawing = false; }
    }

    function drawAll() {
        const years = yearsOf(gigs, thisYear);
        yearText.textContent = year;
        prevYear.disabled = year <= years[0];
        nextYear.disabled = year > years.at(-1);
        drawHead();
        let shown = gigsOfYear(gigs, year, thisYear, stateSel.value);
        if (editing) {
            rowIds ??= shown.map(g => g.id);
            shown = rowIds.map(id => gigs.find(g => g.id === id)).filter(Boolean);
            refreshRows(shown);
            if (focusNext) {
                // A new gig: straight to its date.
                const input = tbody.querySelector(`tr[data-id="${newId}"] [data-key="${focusNext}"]`);
                input?.focus();
                focusNext = null;
            }
        } else {
            const focused = tbody.contains(document.activeElement) && document.activeElement.closest('tr')?.dataset.id;
            tbody.replaceChildren(...shown.map(row));
            if (focused) tbody.querySelector(`tr[data-id="${focused}"]`)?.focus({ preventScroll: true });
        }
        table.hidden = !shown.length;
        empty.textContent = shown.length ? '' : t('No gigs in {year}.', { year });
        lists.replaceChildren(...SUGGESTED.map(key => h('datalist', { id: `gig-${key}` }, suggestions(gigs, key).map(value => h('option', { value })))));
        drawPanel();
    }

    function onKey(e) {
        const key = e.key?.toLowerCase(); // autofill sends keydown without a key
        if (key === 'escape' && selected) {
            document.activeElement?.blur(); // saves what is being typed
            open(null);
            return;
        }
        if (!(e.ctrlKey || e.metaKey) || e.altKey || (key !== 'z' && key !== 'y')) return;
        // While typing, the browser takes back the typing.
        const el = e.target;
        if (el.matches?.('input, textarea') && el.dataset.saved !== undefined && el.value !== el.dataset.saved) return;
        e.preventDefault();
        stepBack(!(key === 'y' || e.shiftKey));
    }
    document.addEventListener('keydown', onKey);

    (async () => {
        try {
            const [me, settings] = await Promise.all([api('/api/me'), getSettings(), load()]);
            if (!alive) return;
            const can = role => me.identity.roles.some(r => r === 'admin' || r === role);
            terms = can('terms');
            editable = can('setlist');
            columns = picker.load(settings.columns?.gigs);
            newBtn.hidden = editBtn.hidden = picker.button.hidden = !editable;
            if (selected && !current()) { show(t('This gig no longer exists.'), true); selected = null; }
            select(selected);
            draw();
            updateSteps();
            // The next gig is what most people come for.
            if (!selected && gigs.some(g => g.date.startsWith(thisYear) && g.date < today)) {
                tbody.querySelector('tr:not(.gig-past)')?.scrollIntoView({ block: 'center' });
            }
        } catch (e) { if (alive) show(e.message, true); }
    })();
    return () => { alive = false; picker.close(); resize.disconnect(); document.removeEventListener('keydown', onKey); document.removeEventListener('pointerup', onRelease); };
}
