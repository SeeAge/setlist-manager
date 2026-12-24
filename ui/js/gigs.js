// Gigs of the year (#/gigs, #/gigs/<id>): table, and next to it the chosen gig with times, line-up, technology and
// terms. A gig and its setlist share their data, see internal/editor/gigs.go. Every change is saved at once.
import { locale, serverError, t, tx } from './i18n.js';
import { durationInput, h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { bandUrl } from './bands.js';
import { serverFetch, substituteView } from './session.js';
import { TOOLS, homeLink, setTitle, viewButtons } from './nav.js';
import { ROLES } from './songbase-core.js';
import {
    AUDIENCES, STATES, extraChoices, extraSubstitutes, fieldsOf, gigsOfYear, hoursText, lineup, nextAttendance,
    replacementsFor, setAttendance, setReplacement, substituteOf, suggestions, yearsOf,
} from './gigs-core.js';

const MAX_STEPS = 100;
const SUGGESTED = ['venue', 'address', 'kind', 'organizer', 'pa', 'equipment', 'backline', 'mixer', 'fx'];
const ATTENDANCE = { present: t('there'), absent: t('missing'), sought: t('missing, substitute wanted'), open: t('not known yet') };
const SIGNS = { present: '✓', absent: '✕', sought: '✕', open: '?' };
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
const isoDate = d => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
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
    let editable = false, admin = false;
    let selected = startId || null;
    let year = thisYear;
    const undo = [], redo = []; // own changes on this page: { id, patch, label }, patch = the former values
    let queue = Promise.resolve(); // one request after the other, each based on the result of the last
    let waiting = 0;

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
    const stateSel = h('select', { 'aria-label': t('Status'), onchange: () => draw() }, h('option', { value: '' }, t('Every status')),
        Object.entries(STATES).map(([k, text]) => h('option', { value: k }, text)));
    const newBtn = h('button', { type: 'button', class: 'button primary', hidden: true, onclick: () => create() }, t('+ Gig'));
    const tbody = h('tbody');
    const empty = h('p', { class: 'hint' });
    const table = h('table', { class: 'sb-table gig-table' }, h('thead', {}, h('tr', {}, [
        t('Date'), t('Status'), t('Occasion'), t('Venue'), t('Start'), t('Length##gig'), t('Line-up'), t('Setlist'),
    ].map((text, i) => h('th', { class: [3, 5].includes(i) ? 'gig-opt' : null }, text)))), tbody);
    const panel = h('aside', { class: 'sb-panel', hidden: true });
    const body = h('div', { class: 'sb-body' }, h('div', { class: 'sb-main' }, h('div', { class: 'sb-list' }, table, empty)), panel);
    const head = h('div', { class: 'sb-head' }, h('header', { class: 'sb-top' },
        homeLink(), h('h1', {}, TOOLS.gigs.name), h('span', { class: 'gig-years' }, prevYear, yearText, nextYear), stateSel,
        h('span', { class: 'sb-spacer' }), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), newBtn, viewButtons()));
    const root = h('div', { class: 'songbase gigs' }, head, message, body);
    app.replaceChildren(root);
    const resize = new ResizeObserver(() => root.style.setProperty('--head-h', head.offsetHeight + 'px'));
    resize.observe(head);
    setTitle(TOOLS.gigs.name);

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

    /** Runs a change after the ones before it and shows the new state. job returns the text for the status. */
    function enqueue(job) {
        waiting++;
        status.textContent = t('Saving …##now');
        updateSteps();
        queue = queue.then(async () => {
            try {
                const text = await job();
                if (alive) { show(''); status.textContent = text; }
            } catch (e) {
                if (alive) { show(e.message, true); status.textContent = t('Not saved'); }
            }
            waiting--;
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
        const label = titleOf(gigs.find(g => g.id === id));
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
            select(step.id);
            return back ? t('Undone: {step}', { step: step.label }) : t('Redone: {step}', { step: step.label });
        });
    }

    function create() {
        enqueue(async () => {
            const gig = await api('/api/gigs', { method: 'POST', body: { date: year > thisYear ? `${year}-01-01` : year === thisYear ? today : '' } });
            gigs.push(gig);
            sort();
            stateSel.value = '';
            select(gig.id);
            focusNext = 'date';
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

    let focusNext = null;

    /** Opens a gig next to the table. Only the address changes, the page stays. */
    function select(id) {
        selected = id;
        const gig = current();
        if (gig?.date) year = Number(gig.date.slice(0, 4));
        else if (gig && year < thisYear) year = thisYear;
        history.replaceState(null, '', id ? `#/gigs/${id}` : '#/gigs');
    }
    const open = id => { select(id); draw(); if (panel.offsetWidth === root.offsetWidth) scrollTo(0, 0); };

    function changeYear(by) {
        const years = yearsOf(gigs, thisYear);
        // One year ahead can always be planned.
        year = Math.min(years.at(-1) + 1, Math.max(years[0], year + by));
        select(null);
        draw();
    }

    function lineupCell(gig) {
        const { missing, open: unknown, sought, substitutes } = lineup(gig, persons);
        const parts = [missing.length && t('without {names}', { names: missing.join(', ') }),
            ...substitutes.map(s => `${roleName(s.role)}: ${s.name}`)].filter(Boolean);
        return h('td', { class: 'gig-lineup' }, parts.join(' · ') || (unknown.length ? '' : t('Everybody')),
            sought.length > 0 && h('span', { class: 'tag bad' }, t('substitute wanted for {names}', { names: sought.join(', ') })),
            unknown.length > 0 && (!gig.date || gig.date >= today) && h('span', { class: 'tag warn' }, t('open: {names}', { names: unknown.join(', ') })));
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
        h('td', { class: 'gig-date' }, gig.date ? formatDate(gig.date, { weekday: 'short', day: '2-digit', month: '2-digit' }) : t('open##date')),
        h('td', {}, h('span', { class: `gig-state ${gig.state}` }, STATES[gig.state])),
        h('td', { class: 'gig-title' }, titleOf(gig)),
        h('td', { class: 'gig-opt' }, gig.venue),
        h('td', { class: 'gig-time' }, approx(gig, 'start', gig.startTime)),
        h('td', { class: 'gig-time gig-opt' }, approx(gig, 'duration', hoursText(gig.targetDurationSec))),
        lineupCell(gig),
        h('td', { class: 'gig-setlist' }, setlistButton(gig)));
    }

    // ------------------------------------------------------------ one gig

    function form(gig) {
        const set = patch => save(gig.id, patch);
        const field = (label, input, cls = '') => h('label', { class: 'sb-f ' + cls }, h('span', {}, label), input);
        const bind = (input, key, get, apply) => {
            input.dataset.key = key;
            input.value = input.dataset.saved = get;
            input.addEventListener('change', () => { if (input.value !== input.dataset.saved) apply(input.value); });
            return input;
        };
        const text = (key, label, cls) => field(label, bind(h('input', {
            type: 'text', maxlength: 300, autocomplete: 'off', list: SUGGESTED.includes(key) ? `gig-${key}` : null,
        }), key, gig[key], value => set({ [key]: value.trim() })), cls);
        const choice = (key, label, options, empty) => {
            const el = h('select', {}, empty && h('option', { value: '' }, empty), Object.entries(options).map(([k, v]) => h('option', { value: k }, v)));
            return field(label, bind(el, key, gig[key], value => set({ [key]: value })));
        };
        const time = (name, label, input) => h('div', { class: 'sb-f gig-clock' }, h('label', {}, h('span', {}, label), input),
            h('label', { class: 'check' }, h('input', {
                type: 'checkbox', checked: gig.approx.includes(name), 'data-key': `approx-${name}`,
                onchange: e => { const on = e.target.checked; set(g => ({ approx: [...g.approx.filter(x => x !== name), ...(on ? [name] : [])] })); },
            }), t('approx.')));
        const clock = (name, key, label) => time(name, label, bind(h('input', { type: 'time' }), key, gig[key], value => set({ [key]: value })));

        return h('fieldset', { disabled: !editable },
            h('section', {}, h('div', { class: 'sb-fields' },
                field(t('Date'), bind(h('input', { type: 'date', required: !!gig.setlistId }), 'date', gig.date, value => set({ date: value }))),
                choice('state', t('Status'), STATES),
                text('title', t('Occasion'), 'wide'),
                text('venue', t('Venue')), !substituteView() && text('kind', t('Kind of event')),
                text('address', t('Address'), 'wide'),
                clock('arrive', 'arriveTime', t('On site')), clock('soundcheck', 'soundcheckTime', t('Soundcheck')), clock('start', 'startTime', t('Start')),
                time('duration', t('Length with breaks'), bind(durationInput({}), 'targetDurationSec', hoursValue(gig.targetDurationSec), value => set({ targetDurationSec: parseHours(value) }))))),
            h('section', {}, h('h3', {}, t('Line-up')), lineupForm(gig).flat()),
            !substituteView() && [
                h('section', {}, h('div', { class: 'sb-fields' },
                    choice('audience', t('Public or private'), AUDIENCES, t('open')),
                    choice('overnight', t('Overnight stay'), { yes: t('Yes'), no: t('No') }, t('open')),
                    text('organizer', t('Organizer'), 'wide'))),
                h('section', {}, h('h3', {}, t('Technology')), h('div', { class: 'sb-fields' },
                    text('pa', t('PA')), text('equipment', t('We bring along')), text('fx', t('Effects')), text('backline', t('Backline')), text('mixer', t('Sound engineer')))),
                admin && h('section', {}, h('h3', {}, t('Terms'), ' ', h('span', { class: 'hint' }, t('only administrators see this'))),
                    h('div', { class: 'sb-fields' }, text('fee', t('Fee')), text('admission', t('Admission')))),
                h('section', {}, field(t('Notes'), bind(h('textarea', { rows: 3, maxlength: 5000 }), 'notes', gig.notes, value => set({ notes: value })), 'wide')),
            ]);
    }

    function lineupForm(gig) {
        const member = a => persons.get(a.personId);
        const known = gig.lineup.filter(member);
        const chip = a => {
            const p = member(a);
            return h('button', {
                type: 'button', class: `chip gig-member ${a.state}`, 'data-key': `member-${p.id}`,
                title: t('{name}: {state} (click to change)', { name: p.name, state: ATTENDANCE[a.state] }),
                onclick: () => save(gig.id, g => setAttendance(g, p.id, nextAttendance(g.lineup.find(x => x.personId === p.id)?.state))),
            }, `${SIGNS[a.state]} ${p.name}`);
        };
        const replacement = a => {
            const p = member(a);
            const choices = replacementsFor(gig, p, persons);
            const el = h('select', { 'data-key': `replace-${p.id}`, onchange: () => save(gig.id, g => setReplacement(g, p, el.value)) },
                h('option', { value: '' }, choices.length ? t('nobody') : t('no matching substitute')), h('option', { value: 'sought' }, t('wanted')),
                choices.map(c => h('option', { value: c.id }, c.name)));
            el.value = substituteOf(gig, p.id)?.personId ?? (a.state === 'sought' ? 'sought' : '');
            return h('label', { class: 'gig-sub' }, h('span', {}, tx('Substitute for {name}', { name: h('b', {}, p.name) })), el);
        };
        const extra = extraChoices(gig, persons);
        const add = h('select', { 'data-key': 'add-substitute', 'aria-label': t('Another substitute') },
            h('option', { value: '' }, t('+ Another substitute …')),
            extra.map((c, i) => h('option', { value: i }, `${persons.get(c.personId).name} (${roleName(c.role)})`)));
        add.addEventListener('change', () => {
            const c = extra[Number(add.value)];
            if (add.value !== '' && c) save(gig.id, g => ({ substitutes: [...g.substitutes.filter(s => s.personId !== c.personId), { ...c, replacesPersonId: null }] }));
        });
        const singers = known.filter(a => !member(a).instrumentalist), players = known.filter(a => member(a).instrumentalist);
        return [
            editable && h('p', { class: 'hint' }, t('Click a name: there, missing, not known yet.')),
            [singers, players].filter(g => g.length).map(g => h('div', { class: 'gig-members' }, g.map(chip))),
            known.filter(a => a.state === 'absent' || a.state === 'sought').map(replacement),
            extraSubstitutes(gig).map(s => h('div', { class: 'gig-sub' },
                h('span', {}, t('Substitute')), h('b', {}, `${persons.get(s.personId)?.name ?? '?'} (${roleName(s.role)})`),
                editable && h('button', {
                    type: 'button', class: 'icon', title: t('Remove substitute'),
                    onclick: () => save(gig.id, g => ({ substitutes: g.substitutes.filter(x => x.personId !== s.personId) })),
                }, '×'))),
            editable && extra.length > 0 && add,
            editable && !players.length && h('p', { class: 'hint' }, tx('Musicians who only play appear here once they are entered under {link} as “Band” with their instrument.', {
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
        panel.dataset.id = gig?.id ?? '';
        if (!gig) { panel.replaceChildren(); return; }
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

    function draw() {
        const years = yearsOf(gigs, thisYear);
        yearText.textContent = year;
        prevYear.disabled = year <= years[0];
        nextYear.disabled = year > years.at(-1);
        const shown = gigsOfYear(gigs, year, thisYear, stateSel.value);
        const focused = tbody.contains(document.activeElement) && document.activeElement.closest('tr')?.dataset.id;
        tbody.replaceChildren(...shown.map(row));
        if (focused) tbody.querySelector(`tr[data-id="${focused}"]`)?.focus({ preventScroll: true });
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
            const [me] = await Promise.all([api('/api/me'), load()]);
            if (!alive) return;
            admin = me.identity.roles.includes('admin');
            editable = admin || me.identity.roles.includes('setlist');
            newBtn.hidden = !editable;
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
    return () => { alive = false; resize.disconnect(); document.removeEventListener('keydown', onKey); };
}
