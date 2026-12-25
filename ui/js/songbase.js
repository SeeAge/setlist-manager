// Songbase: the repertoire as a table like the old Songbase sheet (#/songs), with a form to edit
// one song (#/songs/<id>, #/songs/new). Band members and substitutes have their own page (persons.js).
// Viewing works for everyone signed in, changes need the role repertoire (or admin).
import { locale, serverError, t, tn, tx } from './i18n.js';
import { durationInput, h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { columnWidths, deviceWidths } from './column-widths.js';
import { bandUrl } from './bands.js';
import { serverFetch } from './session.js';
import { singerColor, guitarColor } from './core.js';
import { getSettings, saveStageColumns } from './data.js';
import { tableColumns } from './column-panel.js';
import { isMultiVoice, normalize as normalizeText } from './editor-core.js';
import { TOOLS, homeLink, setTitle, setlistLink, toolButton, viewButtons } from './nav.js';
import {
    KINDS, CAST_MODES, READINESS, ROLES, parseLength, formatLength, stageTitle, castText, countHint, filterSongs, sortSongs,
    emptySong, newCast, asNewVariant, toggleSinger, toPayload, castsWithoutLyrics, clickSelection, readinessCounts, valueCounts, bulkChange,
    COLUMN_VALUES, filterColumns, activeColumnFilters, columnValues, menuToHidden,
    startNotes, singerChoices, onlyPlays, cellValue, applyCell, lengthToTime, ROW_FIELDS, WORK_FIELDS,
} from './songbase-core.js';
import { sectionText } from './data-texts.js';
import { displayPath } from './player-core.js';

const TUNINGS = ['E', 'Es', 'D', 'DD', 'DDs', 'A'];

// Filters and sort survive switching between songs and coming back.
// edit: cells of the table are inputs ("Direkt bearbeiten").
const view = { query: '', genre: '', singer: 0, status: 'active', kind: 'songs', sub: 0, subState: 'all', sort: 'title', dir: 1, cols: {}, edit: false };
const LONG_PRESS_MS = 450;
let setlistsOpen = false; // list of setlists in the side panel, stays unfolded from song to song
let prefill = null; // song for #/songs/new ("New version")

// Own changes since the page was loaded, for undo and redo: { id, label }. The server keeps what each step
// changed and sends its id in the header Undo-Step (internal/editor/undo.go).
const steps = { undo: [], redo: [], pending: new Set(), changed: () => { } };
const MAX_STEPS = 100;

function addStep(id, label) {
    steps.undo.push({ id, label });
    if (steps.undo.length > MAX_STEPS) steps.undo.shift();
    steps.redo.length = 0;
}

/** Keeps undo waiting for a save that is still running. */
function track(job) {
    const p = job.finally(() => { steps.pending.delete(p); steps.changed(); });
    p.catch(() => { });
    steps.pending.add(p);
    steps.changed();
    return p;
}

/** Request that changes the repertoire; label names it for undo, as text or as a function of the answer. */
export const change = (path, label, options) => track(api(path, { ...options, label }));

async function api(path, { label, ...options } = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable. The repertoire needs a connection.'));
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw Object.assign(new Error(message), { status: res.status });
    }
    const data = res.status === 204 ? null : await res.json();
    const step = Number(res.headers.get('Undo-Step'));
    if (label && step) addStep(step, typeof label === 'function' ? label(data) : label);
    return data;
}

const canEdit = me => me.identity.roles.some(r => r === 'admin' || r === 'repertoire');

/**
 * Renders the Songbase. sel: undefined (only the table), 'new', 'selection' (several songs) or a song id.
 * Returns { select(sel), cleanup() }: select switches the panel without rebuilding the table.
 */
export function renderSongbase(app, sel) {
    let alive = true;
    let me, rep, persons = [], personsById = new Map(), settings;
    let current = null;      // open panel: { kind: 'song'|'bulk', id, dirty(), save() }
    let pending;             // navigation waiting for "save or discard"; { href } leads out of the Repertoire
    let pendingSel = null;   // selection waiting for "save or discard"
    // Multi-selection: Ctrl/Cmd toggles, Shift selects a range, checkbox or long press (tablet) starts
    // "select mode", in which a plain tap toggles too. One selected song opens its form, several the bulk form.
    let selection = new Set();
    let anchor = null;
    let selectMode = false;
    let bulkForm = { readiness: {} }; // choices of the bulk form, kept while the selection changes
    let cursor = null;                // song the keyboard is on: the row that gets the focus
    let clicked = null;               // {id, top}: row that must not move on the screen when the rows are redrawn
    let keepSelection = false;        // back to the list (tablet) without losing the selection
    let nextMessage = null;           // shown after the next panel switch
    const narrow = () => matchMedia('(max-width: 900px)').matches;

    const message = h('div', { class: 'message', hidden: true });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };
    const count = h('span', { class: 'hint' });
    const search = h('input', { type: 'search', class: 'sb-search', placeholder: t('Search: title, artist, singer, info …  ( / )'), value: view.query });
    const genreSel = h('select', { title: t('Genre') });
    const singerSel = h('select', { title: t('Singer') });
    const statusSel = h('select', { title: t('Status') },
        h('option', { value: 'active' }, t('in the repertoire')), h('option', { value: 'inactive' }, t('no longer in the repertoire')),
        h('option', { value: 'all' }, t('all')));
    const kindSel = h('select', { title: t('Type') },
        h('option', { value: 'all' }, t('Songs and fillers')), h('option', { value: 'songs' }, t('songs only')),
        h('option', { value: 'fillers' }, t('fillers/breaks only')));
    const subSel = h('select', { title: t('Substitute') });
    const subStateSel = h('select', { title: t('Whether the substitute can play it') },
        h('option', { value: 'all' }, t('all songs')), h('option', { value: 'open' }, t('still open')),
        ['yes', 'prep', 'partial', 'no'].map(k => h('option', { value: k }, READINESS[k])));
    const selInfo = h('span', {});
    const editSelBtn = h('button', { type: 'button', class: 'button small primary', onclick: () => go(targetFor(selection)) }, t('Edit …'));
    const selBar = h('div', { class: 'sb-selbar', role: 'toolbar', 'aria-label': t('Selected songs'), hidden: true },
        selInfo,
        editSelBtn,
        h('button', { type: 'button', class: 'button small', onclick: () => selectAllVisible() }, t('Select all visible')),
        h('span', { class: 'hint sb-selhint' }, t('Ctrl+click or space = one by one, Shift+click = range')),
        h('button', { type: 'button', class: 'button small', title: t('Clear selection (Esc)'), onclick: () => setSelection(new Set(), null) }, t('Clear selection')));
    const colReset = h('button', {
        type: 'button', class: 'button small sb-colreset', hidden: true, title: t('Clear all filters in the column headings'),
        onclick: () => { view.cols = {}; closeMenu(); drawHead(); drawRows(); },
    });
    const newBtn = h('a', { class: 'button primary', href: '#/songs/new', hidden: true }, t('+ Song'));
    const editBtn = h('button', {
        type: 'button', class: 'button', hidden: true, onclick: () => setEdit(!view.edit),
        title: t('Change title, length, singers, keys, info, BPM, year and genre right in the table'),
    });
    const undoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack('undo') }, t('↶ Undo'));
    const redoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack('redo') }, t('↷ Redo'));
    const stepInfo = h('span', { class: 'hint sb-stepinfo', role: 'status' });
    let genres = []; // all genres of the repertoire, for the genre select in the table
    const thead = h('thead');
    const tbody = h('tbody');
    const table = h('table', { class: 'sb-table' }, thead, tbody);
    const panel = h('aside', { class: 'sb-panel', hidden: true });
    const body = h('div', { class: 'sb-body' }, h('div', { class: 'sb-main' }, h('div', { class: 'sb-list' }, table), selBar), panel);

    // Next to the open panel there are fewer columns, and the inputs need more room, so these widths are kept apart.
    const widths = columnWidths(table, deviceWidths(() => body.classList.contains('with-panel') ? 'songs-panel' : view.edit ? 'songs-edit' : 'songs'));

    const head = h('div', { class: 'sb-head' },
        h('header', { class: 'sb-top' },
            homeLink({ onclick: leaveGuard }),
            setlistLink({ onclick: leaveGuard }),
            h('h1', {}, TOOLS.repertoire.name), count,
            h('span', { class: 'sb-spacer' }),
            stepInfo, h('span', { class: 'sb-steps' }, undoBtn, redoBtn),
            editBtn,
            newBtn,
            h('a', { class: 'button tool-link t-people', href: TOOLS.people.href, onclick: leaveGuard }, TOOLS.people.name),
            viewButtons()),
        h('div', { class: 'sb-toolbar' }, search, genreSel, singerSel, statusSel, kindSel, subSel, subStateSel, colReset, widths.reset));
    const root = h('div', { class: 'songbase' }, head, message, body);
    const stripes = h('style'); // column stripes, see stripeColumns
    root.append(stripes);
    app.replaceChildren(root);
    // Table header and panel stick below the (wrapping) top bar.
    const resize = new ResizeObserver(() => root.style.setProperty('--head-h', head.offsetHeight + 'px'));
    resize.observe(head);
    statusSel.value = view.status;
    kindSel.value = view.kind;
    subStateSel.value = view.subState;

    // ------------------------------------------------------------ table

    // name: in the list of columns, where label alone is too short.
    const COLS = [
        { key: 'title', label: t('Title'), sort: 'title' },
        { key: 'duration', label: t('Length'), sort: 'duration', cls: 'sb-len' },
        { key: 'c1', label: t('1st singer'), group: 1 },
        { key: 'p1', name: t('Pitch, 1st singer'), wide: true, label: t('Pitch##short'), opt: true, group: 1, cls: 'sb-voice' },
        { key: 'g1', name: t('Gtr, 1st singer'), label: t('Gtr'), group: 1 },
        { key: 'k1', name: t('Key, 1st singer'), label: t('Key'), opt: true, group: 1, cls: 'sb-voice' },
        { key: 'c2', label: t('2nd singer'), group: 2 },
        { key: 'p2', name: t('Pitch, 2nd singer'), wide: true, label: t('Pitch##short'), opt: true, group: 2, cls: 'sb-voice' },
        { key: 'g2', name: t('Gtr, 2nd singer'), label: t('Gtr'), group: 2 },
        { key: 'k2', name: t('Key, 2nd singer'), wide: true, label: t('Key'), opt: true, group: 2, cls: 'sb-voice' },
        { key: 'note', wide: true, label: t('Starting note'), head: t('Starting note##heading'), opt: true, cls: 'sb-note' },
        { key: 'start', wide: true, label: t('Starts'), opt: true },
        { key: 'solos', wide: true, label: t('Solos / info'), opt: true },
        { key: 'acoustic', name: t('suitable for acoustic'), label: t('Ac.'), title: t('suitable for acoustic'), opt: true, narrow: true },
        { key: 'bpm', label: t('BPM'), sort: 'bpm', opt: true },
        { key: 'year', label: t('Year'), sort: 'year', opt: true },
        { key: 'genre', label: t('Genre'), sort: 'genre', opt: true },
        { key: 'files', wide: true, label: t('Files'), opt: true },
    ];
    const byKey = new Map(COLS.map(c => [c.key, c]));
    let cols = COLS; // the columns the band has chosen, in their order
    const picker = tableColumns({
        name: TOOLS.repertoire.name, body, standard: COLS.map(c => c.key),
        labels: Object.fromEntries(COLS.map(c => [c.key, c.name || c.label])),
        beforeOpen() {
            // The form needs the place next to the table.
            if (current?.dirty()) { pending = ''; current.warn(); return false; }
            if (current) go('');
        },
        apply(columns) { useColumns(columns); closeMenu(); drawHead(); drawRows(); },
        save: columns => saveStageColumns('repertoire', columns),
        note() {
            const missing = [...thead.querySelectorAll('th[data-col]')].filter(th => !th.getClientRects().length).map(th => byKey.get(th.dataset.col));
            return missing.length ? t('Not shown here because the window is too narrow: {names}', { names: missing.map(c => c.name || c.label).join(', ') }) : '';
        },
    });
    editBtn.before(picker.button);

    function useColumns(columns) {
        cols = columns.map(k => byKey.get(k));
        // A filter or an order nobody can see would only confuse.
        for (const key of Object.keys(view.cols)) if (!columns.includes(key)) delete view.cols[key];
        if (!cols.some(c => c.sort === view.sort)) { view.sort = 'title'; view.dir = 1; }
    }

    const subName = () => personsById.get(view.sub)?.name;
    const allBox = h('input', { type: 'checkbox', class: 'sb-box', title: t('select all visible') });
    allBox.addEventListener('click', e => {
        e.stopPropagation();
        const ids = visibleSongs().map(a => a.id);
        if (ids.length && ids.every(id => selection.has(id))) setSelection(new Set(), null);
        else selectAllVisible();
    });

    function drawHead() {
        thead.replaceChildren(h('tr', {},
            h('th', { class: 'sb-check' }, view.edit ? '' : allBox),
            view.sub ? h('th', { 'data-col': 'sub' }, subName() || t('Substitute')) : null,
            cols.map(c => {
                const filtered = !!view.cols[c.key]?.size;
                return h('th', {
                    class: [c.cls, (c.opt || c.wide) && 'opt', c.wide && 'wide', c.narrow && 'sb-acoustic', c.sort && 'sortable', view.sort === c.sort && 'sorted', filtered && 'filtered'].filter(Boolean).join(' '),
                    'data-col': c.key, 'data-group': c.group, title: c.title,
                    onclick: c.sort ? () => setSort(c.sort, view.sort === c.sort ? -view.dir : 1) : null,
                }, h('span', { class: 'sb-th' },
                    h('span', {}, c.head || c.label, view.sort === c.sort ? (view.dir > 0 ? ' ▲' : ' ▼') : ''),
                    COLUMN_VALUES[c.key] && h('button', {
                        type: 'button', class: 'sb-filterbtn' + (filtered ? ' on' : ''),
                        title: filtered ? t('Filter “{name}” active – change', { name: c.label }) : t('Filter by “{name}”', { name: c.label }),
                        'aria-label': t('Filter {name}', { name: c.label }),
                        onclick: e => { e.stopPropagation(); toggleMenu(c, e.currentTarget); },
                    }, filtered ? '⧩' : '▾')));
            })));
        widths.apply();
        stripeColumns();
        const n = activeColumnFilters(view.cols);
        colReset.hidden = !n;
        colReset.textContent = tn(n, '× Clear column filter', '× Clear {n} column filters');
    }
    // Every second visible column slightly tinted, for orientation in the wide table. The columns of the 1. and
    // 2. Sänger are framed as a group. Which columns are visible depends on CSS (window width, open panel), so
    // stripes and frame edges are counted over the visible header cells.
    function stripeColumns() {
        let n = 0;
        const rules = [];
        const groups = []; // [first, last] nth-child index of neighbouring visible columns of a group
        let last = null;
        [...thead.querySelectorAll('th')].forEach((th, i) => {
            if (!th.getClientRects().length || th.classList.contains('sb-check')) return;
            if (n++ % 2) rules.push(`.sb-table tr > :nth-child(${i + 1})`);
            const g = th.dataset.group;
            if (g && g === last) groups.at(-1)[1] = i + 1;
            else if (g) groups.push([i + 1, i + 1]);
            last = g;
        });
        let css = rules.length ? `${rules.join(',')} { background-image: linear-gradient(var(--col-stripe), var(--col-stripe)); }` : '';
        const cell = k => `.sb-table tr > :nth-child(${k})`;
        const firsts = groups.map(([f]) => cell(f));
        const lasts = groups.map(([, l]) => cell(l));
        if (firsts.length) css += `\n${firsts.join(',')} { border-left: 2px solid var(--group-line); }`
            + `\n${lasts.join(',')} { border-right: 2px solid var(--group-line); }`;
        if (stripes.textContent !== css) stripes.textContent = css;
    }
    const stripeObserver = new ResizeObserver(() => stripeColumns());
    stripeObserver.observe(table);

    function setSort(key, dir) { view.sort = key; view.dir = dir; drawHead(); drawRows(); }

    // ------------------------------------------------------------ column filter menu (like Excel / Google Sheets)

    let menu = null; // { el, key, button }
    function closeMenu() {
        if (!menu) return;
        menu.el.remove();
        document.removeEventListener('pointerdown', outside, true);
        window.removeEventListener('resize', closeMenu);
        menu = null;
    }
    function outside(e) {
        if (menu && !menu.el.contains(e.target) && !menu.button.contains(e.target)) closeMenu();
    }
    function toggleMenu(col, button) {
        const same = menu?.key === col.key;
        closeMenu();
        if (!same) openMenu(col, button);
    }
    function openMenu(col, button) {
        // Values as they are left by every other filter, like in a spreadsheet.
        const base = filterColumns(filterSongs(rep.arrangements, personsById, view), personsById, view.cols, col.key);
        const values = columnValues(base, personsById, col.key);
        const hidden = view.cols[col.key] || new Set();
        const checked = new Set(values.map(v => v.value).filter(v => !hidden.has(v)));
        const find = h('input', { type: 'search', class: 'sb-fm-find', placeholder: t('Search values …') });
        const allBoxM = h('input', { type: 'checkbox' });
        const list = h('div', { class: 'sb-fm-list' });
        const visibleValues = () => {
            const q = normalizeText(find.value);
            return values.filter(v => !q || normalizeText(v.value).includes(q));
        };
        function drawList() {
            const vis = visibleValues();
            const on = vis.filter(v => checked.has(v.value)).length;
            allBoxM.checked = vis.length > 0 && on === vis.length;
            allBoxM.indeterminate = on > 0 && on < vis.length;
            list.replaceChildren(...vis.map(v => h('label', { class: 'sb-fm-item' },
                h('input', {
                    type: 'checkbox', checked: checked.has(v.value),
                    onchange: e => { if (e.target.checked) checked.add(v.value); else checked.delete(v.value); drawList(); },
                }),
                h('span', { class: 'sb-fm-val' + (v.value ? '' : ' hint') }, v.value || t('(empty)')),
                h('span', { class: 'hint sb-fm-count' }, v.count))));
            if (!vis.length) list.append(h('div', { class: 'hint sb-fm-none' }, t('No matching values')));
            ok.disabled = !vis.some(v => checked.has(v.value));
        }
        allBoxM.addEventListener('change', () => {
            for (const v of visibleValues()) if (allBoxM.checked) checked.add(v.value); else checked.delete(v.value);
            drawList();
        });
        const apply = () => {
            if (ok.disabled) return;
            const next = menuToHidden(values.map(v => v.value), checked, find.value, hidden);
            if (next.size) view.cols[col.key] = next; else delete view.cols[col.key];
            closeMenu(); drawHead(); drawRows();
        };
        const ok = h('button', { type: 'button', class: 'button small primary', onclick: apply }, t('OK'));
        find.addEventListener('input', () => {
            // As in Excel: searching ticks exactly the matching values.
            if (find.value.trim()) { checked.clear(); for (const v of visibleValues()) checked.add(v.value); }
            else { checked.clear(); for (const v of values) if (!hidden.has(v.value)) checked.add(v.value); }
            drawList();
        });
        const el = h('div', { class: 'sb-filtermenu', role: 'dialog', 'aria-label': t('Filter {name}', { name: col.label }) },
            col.sort && h('div', { class: 'sb-fm-sort' },
                h('button', { type: 'button', class: 'button small', onclick: () => { setSort(col.sort, 1); closeMenu(); } }, t('Sort A → Z')),
                h('button', { type: 'button', class: 'button small', onclick: () => { setSort(col.sort, -1); closeMenu(); } }, t('Sort Z → A'))),
            find,
            h('label', { class: 'sb-fm-item sb-fm-all' }, allBoxM, h('span', {}, find.value ? t('(Select all matches)') : t('(Select all)'))),
            list,
            h('div', { class: 'sb-fm-actions' },
                h('button', {
                    type: 'button', class: 'button small', disabled: !hidden.size,
                    onclick: () => { delete view.cols[col.key]; closeMenu(); drawHead(); drawRows(); },
                }, t('Clear filter')),
                h('span', { class: 'sb-spacer' }),
                h('button', { type: 'button', class: 'button small', onclick: closeMenu }, t('Cancel')),
                ok));
        el.addEventListener('keydown', e => {
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeMenu(); button.focus(); }
            if (e.key === 'Enter' && e.target.type !== 'checkbox') { e.preventDefault(); apply(); }
        });
        el.addEventListener('click', e => e.stopPropagation());
        drawList();
        document.body.append(el);
        // Below the button, kept inside the window.
        const r = button.getBoundingClientRect();
        const w = el.offsetWidth;
        el.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + scrollX + 'px';
        el.style.top = r.bottom + 4 + scrollY + 'px';
        menu = { el, key: col.key, button };
        document.addEventListener('pointerdown', outside, true);
        window.addEventListener('resize', closeMenu);
        if (matchMedia('(pointer: fine)').matches) find.focus();
    }
    const READY_CLASS = { yes: 'ok', prep: 'warn', partial: 'warn', no: 'bad' };

    const singerCell = (cast, opt) => {
        const label = castText(cast, personsById);
        const color = !cast || cast.mode !== 'persons' || isMultiVoice(label) ? null : singerColor(settings, label);
        // A line break may follow "&" ("Ben&Lena"), so the table fits next to the open panel.
        const parts = label.split('&').flatMap((part, i) => i ? ['&', h('wbr'), part] : [part]);
        return h('td', { class: 'sb-singer sc' + (opt ? ' opt' : ''), style: { '--c': color } }, parts);
    };
    const guitarCell = (cast, opt) => {
        const bg = cast ? guitarColor(settings, cast.guitar) : null;
        return h('td', { class: opt || null }, cast?.guitar ? h('span', { class: 'guitar', style: bg ? { background: bg, color: '#000' } : {} }, cast.guitar) : '');
    };

    // "Akustikgeeignet" as a checkbox right in the table; ticking saves at once (role repertoire).
    function acousticBox(a) {
        const editable = canEdit(me);
        return h('input', {
            type: 'checkbox', class: 'sb-akubox', checked: a.acousticOk, disabled: !editable, tabindex: -1,
            title: editable ? t('suitable for acoustic – tap to change') : t('suitable for acoustic'),
            onclick: async e => {
                e.stopPropagation();
                const box = e.currentTarget;
                box.disabled = true;
                try {
                    await change('/api/songs/bulk', t('“{title}”: suitable for acoustic', { title: a.title }), { method: 'POST', body: { ids: [a.id], set: { acousticOk: box.checked } } });
                    a.acousticOk = box.checked;
                    show('');
                } catch (err) { box.checked = a.acousticOk; show(err.message, true); }
                box.disabled = false;
            },
        });
    }

    function visibleSongs() {
        return sortSongs(filterColumns(filterSongs(rep.arrangements, personsById, view), personsById, view.cols), view.sort, view.dir);
    }

    const rowOf = id => tbody.querySelector(`tr[data-id="${id}"]`);

    function drawRows() {
        const list = visibleSongs();
        count.textContent = tn(rep.arrangements.length, '{shown} of {n} entry', '{shown} of {n} entries', { shown: list.length });
        const shown = list.filter(a => selection.has(a.id)).length;
        allBox.checked = list.length > 0 && shown === list.length;
        allBox.indeterminate = shown > 0 && shown < list.length;
        selBar.hidden = !(selection.size > 1 || selectMode);
        const hidden = selection.size - shown;
        editSelBtn.hidden = !selection.size || !!current;
        selInfo.replaceChildren(h('b', {}, t('{n} selected', { n: selection.size })), hidden > 0 ? ' ' + t('({n} of them hidden)', { n: hidden }) : '');
        const choices = view.edit ? singerChoices(rep.arrangements, personsById) : null;
        const focused = !view.edit && tbody.contains(document.activeElement);
        if (!list.some(a => a.id === cursor)) cursor = list[0]?.id ?? null;
        tbody.replaceChildren(...list.map(a => rowFor(a, choices)));
        if (focused) rowOf(cursor)?.focus({ preventScroll: true });
        // The panel next to the table changes the row heights: keep the clicked row under the mouse.
        const row = clicked && rowOf(clicked.id);
        if (row?.offsetParent) scrollBy(0, row.getBoundingClientRect().top - clicked.top);
        clicked = null;
        if (!list.length) tbody.append(h('tr', {}, h('td', { colspan: cols.length + 2, class: 'hint' }, t('No entries for this search.'))));
    }

    // Which singer has which Tonvorgabe, as a tooltip when the casts differ.
    const noteTitle = a => startNotes(a).includes(' / ')
        ? a.casts.filter(c => c.startNote).map(c => `${castText(c, personsById)}: ${c.startNote}`).join('\n') : null;

    function rowFor(a, choices) {
        const [c1, c2] = [a.casts[0], a.casts[1]];
        const isSong = a.kind === 'song' || a.kind === 'medley';
        const ed = view.edit;
        const cell = (col, cls, kind) => editCell(a, col, cls, kind, choices);
        const cells = {
            title: () => ed ? h('td', { class: 'sb-title' },
                h('div', { class: 'sb-names' }, cellInput(a, 'title', 'name'), cellInput(a, 'variant', 'variant')), cellInput(a, 'artist', 'artist'))
                : h('td', { class: 'sb-title' }, h('span', { class: 'name' }, a.title), h('span', { class: 'artist' }, a.artist)),
            duration: () => ed ? cell('duration', 'sb-len') : h('td', { class: 'num sb-len' }, formatLength(a.durationSec)),
            c1: () => ed ? cell('c1', 'sb-singer', 'singer') : singerCell(c1),
            p1: () => ed ? cell('p1', 'opt wide sb-voice') : h('td', { class: 'opt wide sb-voice' }, c1?.pitch || ''),
            g1: () => ed ? cell('g1', '', 'guitar') : guitarCell(c1),
            k1: () => ed ? cell('k1', 'opt sb-voice') : h('td', { class: 'opt sb-voice' }, c1?.key || ''),
            c2: () => ed ? cell('c2', 'sb-singer', 'singer') : singerCell(c2),
            p2: () => ed ? cell('p2', 'opt wide sb-voice') : h('td', { class: 'opt wide sb-voice' }, c2?.pitch || ''),
            g2: () => ed ? cell('g2', '', 'guitar') : guitarCell(c2),
            k2: () => ed ? cell('k2', 'opt wide sb-voice') : h('td', { class: 'opt wide sb-voice' }, c2?.key || ''),
            // Usually the same for all casts; while editing, one field per singer (1. above 2.) like title and artist.
            note: () => ed ? h('td', { class: 'sb-cell opt wide sb-note' }, cellInput(a, 'n1'), cellInput(a, 'n2'))
                : h('td', { class: 'opt wide sb-note', title: noteTitle(a) }, startNotes(a)),
            start: () => ed ? cell('start', 'opt wide') : h('td', { class: 'opt wide' }, a.startBy),
            solos: () => ed ? cell('solos', 'opt wide sb-solos') : h('td', { class: 'opt wide sb-solos' }, a.solos),
            acoustic: () => h('td', { class: 'opt sb-acoustic' }, acousticBox(a)),
            bpm: () => ed ? cell('bpm', 'opt') : h('td', { class: 'num opt' }, a.bpm || ''),
            year: () => ed ? cell('year', 'opt') : h('td', { class: 'num opt' }, a.year || ''),
            genre: () => ed ? cell('genre', 'opt', 'genre') : h('td', { class: 'opt' }, a.genre),
            files: () => h('td', { class: 'opt wide sb-files' },
                a.lyricsId ? (a.lyricsTexts?.length ? a.lyricsTexts : [{ id: a.lyricsId, title: a.lyrics }]).map((l, i, all) =>
                    h('a', { class: 'tag ok lyrics-link t-lyrics', href: `#/lyrics/${l.id}`, title: t('Open lyrics “{title}”', { title: l.title }), onclick: e => e.stopPropagation() }, all.length > 1 ? t('Lyrics {n}', { n: i + 1 }) : t('Lyrics')))
                    : a.lyrics && h('span', { class: 'tag', title: t('Lyrics DOCX “{title}”, not in the lyrics editor yet', { title: a.lyrics }) }, t('Lyrics')),
                castsWithoutLyrics(a).length > 0 && h('span', { class: 'tag warn', title: t('Several lyrics, but not chosen for all singers yet') }, t('Choose lyrics')),
                (a.sheets || []).map(s => h('a', { class: 'tag ok lyrics-link t-sheets', href: `#/sheets/${s.id}`, title: t('Open sheet music “{title}”', { title: s.title }), onclick: e => e.stopPropagation() },
                    a.sheets.length > 1 && s.key ? t('Sheet music {key}', { key: s.key }) : t('Sheet music'))),
                a.audio && h('span', { class: 'tag' + (a.audioLinked ? ' ok' : ''), title: t('MP3: {name}', { name: a.audio }) }, t('MP3'))),
        };
        return h('tr', {
            class: [selection.has(a.id) && 'selected', !a.active && 'inactive', !isSong && 'filler', ed && 'editing'].filter(Boolean).join(' '),
            'data-id': a.id, tabindex: ed ? null : a.id === cursor ? 0 : -1, onclick: e => rowClick(e, a.id),
        },
            h('td', { class: 'sb-check' }, ed
                ? h('button', { type: 'button', class: 'icon sb-open', title: t('Open in the form (all fields)'), tabindex: -1, onclick: () => openForm(a.id) }, '›')
                : h('input', { type: 'checkbox', class: 'sb-box', checked: selection.has(a.id), tabindex: -1 })),
            view.sub ? h('td', {}, a.readiness[view.sub]
                ? h('span', { class: 'tag ' + (READY_CLASS[a.readiness[view.sub]] || '') }, READINESS[a.readiness[view.sub]])
                : h('span', { class: 'hint' }, t('open'))) : null,
            cols.map(c => {
                const td = cells[c.key]();
                td.dataset.col = c.key;
                return td;
            }));
    }

    // ------------------------------------------------------------ editing right in the table

    const CELL_LABEL = {
        title: t('Title (without variant)'), variant: t('Variant'), artist: t('Artist'), duration: t('Length (m:ss)'), c1: t('1st singer'), p1: t('Pitch, 1st singer'), g1: t('Gtr, 1st singer'),
        k1: t('Key, 1st singer'), c2: t('2nd singer'), p2: t('Pitch, 2nd singer'), g2: t('Gtr, 2nd singer'), k2: t('Key, 2nd singer'),
        n1: t('Starting note, 1st singer'), n2: t('Starting note, 2nd singer'),
        start: t('Starts (who begins)'), solos: t('Solos / info'), bpm: t('BPM'), year: t('Year'), genre: t('Genre'),
    };
    const castMissing = (a, col) => /^[pgkn][12]$/.test(col) && !a.casts[Number(col[1]) - 1];

    // Options of the selects in the table. Git and Genre always offer the whole list (no filtering while typing).
    const NEW_GENRE = '\u0000new';
    function selectOptions(kind, value, choices) {
        let opts;
        if (kind === 'singer') opts = choices;
        else if (kind === 'guitar') opts = [{ value: '', label: '–' }, ...TUNINGS.map(t => ({ value: t, label: t }))];
        else opts = [{ value: '', label: '–' }, ...genres.map(g => ({ value: g, label: g }))];
        if (!opts.some(o => o.value === value)) {
            const label = kind === 'singer' ? singerChoices([], personsById, [value]).find(c => c.value === value)?.label ?? value : value;
            opts = [...opts, { value, label }];
        }
        if (kind === 'genre') opts = [...opts, { value: NEW_GENRE, label: t('+ new genre …') }];
        return opts.map(o => h('option', { value: o.value }, o.label));
    }

    // One input of an editable cell. Saves on change (Enter, Tab, leaving the field, picking in a select).
    function cellInput(a, col, cls = '', kind = 'text', choices = null) {
        const value = cellValue(a, col);
        let input;
        if (kind === 'singer' || kind === 'guitar' || kind === 'genre') {
            input = h('select', {}, selectOptions(kind, value, choices));
            input.value = value;
            input.dataset.kind = kind;
        } else if (col === 'duration') {
            // Same picker as the target duration of a setlist: hh:mm, here read as minutes:seconds.
            input = durationInput({ value, min: '00:00', max: '23:59' });
        } else {
            input = h('input', {
                type: 'text', value, autocomplete: 'off', spellcheck: false,
                inputmode: col === 'year' ? 'numeric' : col === 'bpm' ? 'decimal' : null,
                placeholder: { title: t('Title'), variant: t('Variant'), artist: t('Artist') }[col] ?? null,
            });
        }
        input.className = ['sb-in', cls].filter(Boolean).join(' ');
        input.dataset.col = col;
        input.dataset.orig = value;
        input.title = CELL_LABEL[col] + (castMissing(a, col) ? t(' – choose the singer first') : '');
        input.disabled = castMissing(a, col);
        input.setAttribute('aria-label', `${CELL_LABEL[col]} – ${a.title}`);
        input.addEventListener('change', () => {
            if (input.value === NEW_GENRE) { newGenre(a, input); return; }
            if (input.validity?.badInput) { input.classList.add('invalid'); return; } // half-typed time
            saveCell(a.id, col, input);
        });
        tint(input, a);
        return input;
    }

    // "+ neues Genre …": a text field in place of the select; Esc or leaving it empty brings the select back.
    function newGenre(a, select) {
        const text = h('input', { type: 'text', class: 'sb-in', placeholder: t('new genre'), autocomplete: 'off' });
        text.dataset.col = 'genre';
        text.dataset.orig = select.dataset.orig;
        const back = () => {
            select.value = cellValue(a, 'genre');
            if (text.isConnected) text.replaceWith(select);
        };
        text.addEventListener('change', () => {
            if (!text.value.trim()) { back(); return; }
            saveCell(a.id, 'genre', text);
        });
        text.addEventListener('keydown', e => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); back(); select.focus(); } });
        text.addEventListener('blur', () => { if (!text.value.trim()) back(); });
        select.replaceWith(text);
        text.focus();
    }
    const editCell = (a, col, cls, kind, choices) =>
        h('td', { class: ['sb-cell', cls].filter(Boolean).join(' ') }, cellInput(a, col, '', kind || 'text', choices));

    // Saves of one work run one after the other (each reads the song fresh, so its revision matches).
    const saving = new Map(); // by work: its arrangements share fields
    function saveCell(id, col, input) {
        const a = rep.arrangements.find(x => x.id === id);
        if (!a) return;
        const value = input.value;
        if (value.trim() === input.dataset.orig.trim() && value.trim() === cellValue(a, col)) {
            input.classList.remove('invalid');
            if (message.dataset.cell) { show(''); delete message.dataset.cell; }
            return;
        }
        // Check right away, without the server.
        const err = applyCell(structuredClone(a), col, value);
        if (err) { input.classList.add('invalid'); show(err, true); message.dataset.cell = '1'; return; }
        input.classList.remove('invalid', 'saved');
        input.classList.add('saving');
        const job = track((saving.get(a.songId) || Promise.resolve()).then(async () => {
            const song = await api(`/api/songs/${id}`);
            const e = applyCell(song, col, value);
            if (e) throw new Error(e);
            const label = t('“{title}”: {field}', { title: song.title || a.title, field: CELL_LABEL[col].replace(/ \(m:ss\)$/, '') });
            const saved = await api(`/api/songs/${id}`, { method: 'PUT', body: toPayload(song), label });
            if (!alive) return;
            patchSong(saved);
            input.classList.remove('saving');
            input.classList.add('saved');
            setTimeout(() => input.classList.remove('saved'), 1200);
            if (message.dataset.cell) { show(''); delete message.dataset.cell; }
        }).catch(e => {
            if (!alive) return;
            input.classList.remove('saving');
            input.classList.add('invalid');
            show(t('“{title}”, {field}: {error}', { title: a.title, field: CELL_LABEL[col], error: e.message }), true);
            message.dataset.cell = '1';
        }));
        saving.set(a.songId, job);
    }

    // Takes a saved song into the list: its row and, for fields of the work (artist, genre, …), the other
    // arrangements of the same work. Inputs are updated in place, so focus and typing elsewhere stay.
    function patchSong(saved) {
        const a = rep.arrangements.find(x => x.id === saved.id);
        if (!a) return;
        const renamed = a.songTitle !== saved.songTitle;
        for (const f of ROW_FIELDS) a[f] = structuredClone(saved[f]);
        const changed = [a];
        for (const b of rep.arrangements) {
            if (b !== a && b.songId === saved.songId) {
                for (const f of WORK_FIELDS) b[f] = saved[f];
                if (renamed) b.title = stageTitle(b.songTitle, b.variant);
                changed.push(b);
            }
        }
        fillGenres();
        for (const x of changed) refreshRow(x);
    }

    function refreshRow(a) {
        const tr = tbody.querySelector(`tr[data-id="${a.id}"]`);
        if (!tr || !view.edit) return;
        for (const input of tr.querySelectorAll('.sb-in')) {
            const col = input.dataset.col;
            const value = cellValue(a, col);
            const typing = input === document.activeElement && input.value !== input.dataset.orig;
            input.dataset.orig = value;
            input.disabled = castMissing(a, col);
            input.title = CELL_LABEL[col] + (input.disabled ? t(' – choose the singer first') : '');
            if (typing) continue;
            if (input.tagName === 'SELECT' && ![...input.options].some(o => o.value === value)) {
                input.replaceChildren(...selectOptions(input.dataset.kind, value, view.edit ? singerChoices(rep.arrangements, personsById) : []));
            }
            input.value = value;
            tint(input, a);
        }
    }

    // Colors as in the normal table: singer color as a bar on the select, guitar tuning as background.
    function tint(input, a) {
        const m = input.dataset.col.match(/^([cg])([12])$/);
        if (!m) return;
        const cast = a.casts[Number(m[2]) - 1];
        if (m[1] === 'c') {
            const label = castText(cast, personsById);
            const color = cast?.mode === 'persons' && !isMultiVoice(label) ? singerColor(settings, label) : null;
            input.style.setProperty('--c', color || 'transparent');
        } else {
            const bg = cast?.guitar ? guitarColor(settings, cast.guitar) : null;
            input.style.background = bg || '';
            input.classList.toggle('tinted', !!bg);
        }
    }

    // Genre list; a genre that is new since the table was drawn also goes into the other genre selects.
    function fillGenres() {
        const before = new Set(genres);
        genres = [...new Set(rep.arrangements.map(a => a.genre).filter(Boolean))].sort((x, y) => x.localeCompare(y, locale));
        if (!before.size || genres.every(g => before.has(g))) return;
        for (const sel of tbody.querySelectorAll('select.sb-in[data-kind="genre"]')) {
            if (sel === document.activeElement) continue;
            const v = sel.value;
            sel.replaceChildren(...selectOptions('genre', v));
            sel.value = v;
        }
    }

    // Keys in the table like in a spreadsheet: Enter / ↓ next row, Umschalt+Enter / ↑ row above, Esc undoes the typing.
    tbody.addEventListener('keydown', e => {
        if (e.target.matches?.('tr[data-id]')) { rowKey(e, Number(e.target.dataset.id)); return; }
        const input = e.target.closest?.('.sb-in');
        if (!input) return;
        const isText = input.tagName === 'INPUT' && input.type === 'text';
        if (e.key === 'Escape') {
            e.preventDefault(); e.stopPropagation();
            input.value = input.dataset.orig;
            input.classList.remove('invalid');
            input.blur();
            return;
        }
        const down = (e.key === 'Enter' && !e.shiftKey) || (isText && e.key === 'ArrowDown' && !e.altKey);
        const up = (e.key === 'Enter' && e.shiftKey) || (isText && e.key === 'ArrowUp' && !e.altKey);
        if (!down && !up) return;
        e.preventDefault();
        let tr = input.closest('tr');
        const col = input.dataset.col;
        let next = null;
        while (!next && (tr = down ? tr.nextElementSibling : tr.previousElementSibling)) {
            const cand = tr.querySelector(`.sb-in[data-col="${col}"]`);
            if (cand && !cand.disabled) next = cand;
        }
        if (next) { next.focus(); if (next.select) next.select(); }
        else if (e.key === 'Enter') input.blur(); // saves via change
    });

    function setEdit(on) {
        if (on && current?.dirty()) { pending = ''; current.warn(); return; }
        view.edit = on;
        updateEditBtn();
        if (on) { selection = new Set(); selectMode = false; anchor = null; }
        drawHead();
        if (on && current) { go(''); return; }
        drawRows();
    }
    function updateEditBtn() {
        root.classList.toggle('sb-editing', view.edit);
        editBtn.textContent = view.edit ? t('✓ Done') : t('✎ Edit in the table');
        editBtn.classList.toggle('primary', view.edit);
    }
    // The form and the table must not edit the same song at once: the form ends table editing.
    function openForm(id) {
        view.edit = false;
        updateEditBtn();
        drawHead();
        go(String(id));
    }

    function fillFilters() {
        const genres = [...new Set(rep.arrangements.map(a => a.genre).filter(Boolean))].sort((x, y) => x.localeCompare(y, locale));
        genreSel.replaceChildren(h('option', { value: '' }, t('All genres')), ...genres.map(g => h('option', { value: g }, g)));
        genreSel.value = view.genre;
        const singers = persons.filter(p => p.songs > 0);
        singerSel.replaceChildren(h('option', { value: '0' }, t('All singers')), ...singers.map(p => h('option', { value: p.id }, p.name)));
        singerSel.value = String(view.singer);
        const subs = persons.filter(p => !p.isMember && p.active);
        if (view.sub && !subs.some(p => p.id === view.sub)) view.sub = 0;
        subSel.replaceChildren(h('option', { value: '0' }, t('Substitute …')), ...subs.map(p => h('option', { value: p.id }, p.name)));
        subSel.value = String(view.sub);
        subStateSel.hidden = !view.sub;
        fillGenres();
    }

    search.addEventListener('input', () => { view.query = search.value; drawRows(); });
    search.addEventListener('keydown', e => {
        if (e.key === 'Enter') {
            const first = visibleSongs()[0];
            if (first) location.hash = `#/songs/${first.id}`;
        } else if (e.key === 'ArrowDown' && !view.edit) {
            const first = visibleIds()[0];
            if (first) { e.preventDefault(); focusRow(first); }
        }
    });
    genreSel.addEventListener('change', () => { view.genre = genreSel.value; drawRows(); });
    singerSel.addEventListener('change', () => { view.singer = Number(singerSel.value); drawRows(); });
    statusSel.addEventListener('change', () => { view.status = statusSel.value; drawRows(); });
    kindSel.addEventListener('change', () => { view.kind = kindSel.value; drawRows(); });
    subSel.addEventListener('change', () => {
        view.sub = Number(subSel.value);
        if (!view.sub) view.subState = 'all';
        subStateSel.value = view.subState;
        subStateSel.hidden = !view.sub;
        drawHead(); drawRows();
    });
    subStateSel.addEventListener('change', () => { view.subState = subStateSel.value; drawRows(); });

    // ------------------------------------------------------------ selection

    const visibleIds = () => visibleSongs().map(a => a.id);
    // One song opens its form; several songs, or select mode (checkbox, long press), the bulk form.
    const targetFor = sel => sel.size === 0 ? '' : sel.size === 1 && !selectMode ? String([...sel][0]) : 'selection';

    function rowClick(e, id) {
        if (suppressClick) { suppressClick = false; return; }
        if (view.edit) return; // cells are inputs; "›" opens the form
        if (e.target.closest('a')) return;
        const viaBox = e.target.classList?.contains('sb-box');
        if (viaBox) selectMode = true;
        const toggle = e.ctrlKey || e.metaKey || viaBox || selectMode;
        const r = clickSelection(selection, anchor, id, visibleIds(), { toggle, range: e.shiftKey });
        cursor = id;
        setSelection(r.selection, r.anchor, id);
    }

    function focusRow(id) {
        const row = rowOf(id);
        if (!row) return;
        rowOf(cursor)?.setAttribute('tabindex', -1);
        cursor = id;
        row.setAttribute('tabindex', 0);
        row.focus({ preventScroll: true });
        row.scrollIntoView({ block: 'nearest' });
    }

    // Keys on a row, as in the setlist editor: ↑/↓ move, Leertaste and Umschalt+↑/↓ select, Enter opens the form.
    function rowKey(e, id) {
        if (e.ctrlKey || e.metaKey || e.altKey) return;
        const select = (target, options) => {
            selectMode = true;
            const r = clickSelection(selection, anchor, target, visibleIds(), options);
            setSelection(r.selection, r.anchor, target);
        };
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const ids = visibleIds();
            const next = ids[ids.indexOf(id) + (e.key === 'ArrowDown' ? 1 : -1)];
            if (next == null) return;
            focusRow(next);
            if (!e.shiftKey) return;
            if (!selection.size) anchor = id;
            select(next, { range: true });
        } else if (e.key === ' ') {
            e.preventDefault();
            select(id, { toggle: true });
        } else if (e.key === 'Enter') {
            e.preventDefault();
            go(String(id));
        }
    }

    function selectAllVisible() {
        const ids = visibleIds();
        if (!ids.length) return;
        selectMode = true;
        setSelection(new Set([...selection, ...ids]), anchor ?? ids[0]);
    }

    // Applies a selection and shows the matching panel (form of one song, bulk form, or none).
    // rowId: the row it was made on; it keeps its place on the screen.
    function setSelection(next, nextAnchor, rowId = null) {
        const row = rowId != null && rowOf(rowId);
        clicked = row ? { id: rowId, top: row.getBoundingClientRect().top } : null;
        const target = targetFor(next);
        if (current?.dirty()) {
            pendingSel = { selection: next, anchor: nextAnchor };
            pending = target;
            current.warn();
            drawRows(); // undo the checkbox change
            return;
        }
        selection = next;
        anchor = nextAnchor;
        if (!selection.size) selectMode = false;
        const multi = selectMode || selection.size > 1;
        if (multi && current?.kind === 'bulk') { current = bulkPanel(); drawRows(); return; }
        // On tablet and phone the panel covers the list: keep selecting, "Bearbeiten …" opens the panel.
        if (multi && narrow()) { if (current) showList(); else drawRows(); return; }
        const t = targetFor(selection);
        const here = location.hash.replace(/^#\/songs\/?/, '');
        if (here === t) { open(t); return; }
        go(t);
    }

    function showList() { keepSelection = true; go(''); }

    // Long press on touch devices: start select mode and toggle the row, like most tablet apps.
    let pressTimer = null, pressStart = null, suppressClick = false, lastPointer = 'mouse';
    const cancelPress = () => { clearTimeout(pressTimer); pressTimer = null; };
    tbody.addEventListener('pointerdown', e => {
        lastPointer = e.pointerType;
        suppressClick = false; // a long press that ended without a click must not swallow this tap
        if (e.pointerType === 'mouse' || view.edit) return;
        const row = e.target.closest('tr[data-id]');
        if (!row || e.target.closest('a, input')) return;
        pressStart = { x: e.clientX, y: e.clientY };
        cancelPress();
        pressTimer = setTimeout(() => {
            pressTimer = null;
            suppressClick = true;
            selectMode = true;
            navigator.vibrate?.(25);
            const r = clickSelection(selection, anchor, Number(row.dataset.id), visibleIds(), { toggle: true });
            cursor = Number(row.dataset.id);
            setSelection(r.selection, r.anchor, cursor);
        }, LONG_PRESS_MS);
    });
    tbody.addEventListener('pointermove', e => {
        if (pressTimer && pressStart && Math.hypot(e.clientX - pressStart.x, e.clientY - pressStart.y) > 10) cancelPress();
    });
    for (const ev of ['pointerup', 'pointercancel', 'pointerleave']) tbody.addEventListener(ev, cancelPress);
    // After a long press the browser would open its context menu (or text selection) instead.
    tbody.addEventListener('contextmenu', e => { if (lastPointer !== 'mouse') e.preventDefault(); });

    async function reload() {
        const [r, p] = await Promise.all([api('/api/repertoire'), api('/api/persons')]);
        rep = r;
        persons = p;
        personsById = new Map(persons.map(x => [x.id, x]));
        fillFilters();
        drawRows();
    }

    // ------------------------------------------------------------ undo and redo

    let stepping = false;
    function updateStepButtons() {
        const last = list => list[list.length - 1]?.label;
        // What is just being typed into a cell is saved by the click on the button; undo waits for that save.
        const typing = [...tbody.querySelectorAll('.sb-in:focus, .sb-in.invalid')].some(el => el.value !== el.dataset.orig);
        undoBtn.disabled = stepping || !(steps.undo.length || steps.pending.size || typing);
        redoBtn.disabled = stepping || !steps.redo.length;
        undoBtn.title = t('Undo (Ctrl+Z)') + (last(steps.undo) ? ` – ${last(steps.undo)}` : '');
        redoBtn.title = t('Redo (Ctrl+Y)') + (last(steps.redo) ? ` – ${last(steps.redo)}` : '');
    }
    steps.changed = updateStepButtons;
    tbody.addEventListener('input', updateStepButtons);
    tbody.addEventListener('focusout', () => setTimeout(updateStepButtons));
    updateStepButtons();

    let stepTimer = null;
    function showStep(text) {
        if (narrow()) { show(text); message.dataset.cell = '1'; return; } // no room in the header
        stepInfo.textContent = stepInfo.title = text;
        clearTimeout(stepTimer);
        stepTimer = setTimeout(() => { stepInfo.textContent = stepInfo.title = ''; }, 6000);
    }

    async function stepBack(kind) {
        if (stepping || !canEdit(me)) return;
        if (current?.dirty()) { show(t('The form has unsaved changes. Please save first or close the form.'), true); return; }
        // A value that was not accepted: take back the typing, nothing was saved.
        const rejected = kind === 'undo' && tbody.querySelector('.sb-in.invalid');
        if (rejected) {
            rejected.value = rejected.dataset.orig;
            rejected.classList.remove('invalid');
            show('');
            updateStepButtons();
            return;
        }
        const [from, to] = kind === 'undo' ? [steps.undo, steps.redo] : [steps.redo, steps.undo];
        stepping = true;
        updateStepButtons();
        try {
            while (steps.pending.size) await Promise.allSettled([...steps.pending]);
            const step = from.pop();
            if (!step) return;
            let done;
            try {
                done = await api('/api/songs/undo', { method: 'POST', body: { step: step.id } });
            } catch (e) {
                if (!e.status || e.status >= 500) from.push(step); // try again later
                if (e.status === 404) from.length = 0; // server restarted: the older steps are gone too
                if (alive) show(kind === 'undo' ? t('Undo not possible ({step}): {error}', { step: step.label, error: e.message })
                    : t('Redo not possible ({step}): {error}', { step: step.label, error: e.message }), true);
                return;
            }
            if (done.step) to.push({ id: done.step, label: step.label });
            if (!alive) return;
            await refreshAll();
            if (!alive) return;
            show('');
            const rows = done.songs.map(id => tbody.querySelector(`tr[data-id="${id}"]`)).filter(Boolean);
            if (rows.length && !rows.some(inView)) rows[0].scrollIntoView({ block: 'center' });
            for (const tr of rows) tr.classList.add('sb-stepped');
            showStep((kind === 'undo' ? t('Undone: {step}', { step: step.label }) : t('Redone: {step}', { step: step.label }))
                + (done.songs.length && !rows.length ? t(' (currently hidden)') : ''));
        } catch (e) {
            if (alive) show(e.message, true);
        } finally {
            stepping = false;
            steps.changed();
        }
    }

    const inView = tr => { const r = tr.getBoundingClientRect(); return r.top >= head.offsetHeight && r.bottom <= innerHeight; };

    // Loads everything anew and rebuilds the open panel; the focused cell of the table keeps the focus.
    async function refreshAll() {
        const cell = document.activeElement?.closest?.('.sb-in');
        const at = cell && { id: cell.closest('tr').dataset.id, col: cell.dataset.col };
        await reload();
        if (!alive) return;
        const exists = id => rep.arrangements.some(a => a.id === id);
        if (![...selection].every(exists)) selection = new Set([...selection].filter(exists));
        if (current?.kind === 'song' && current.id) { if (exists(current.id)) open(String(current.id)); else { current = null; go(''); } }
        else if (current?.kind === 'bulk') { if (selection.size) { current = bulkPanel(); drawRows(); } else { current = null; go(''); } }
        else drawRows();
        if (at) tbody.querySelector(`tr[data-id="${at.id}"] .sb-in[data-col="${at.col}"]`)?.focus({ preventScroll: true });
    }

    // ------------------------------------------------------------ panel switching

    // Leaving the Repertoire with unsaved changes: stay and show the warning of the open panel.
    function leaveGuard(e) {
        if (current?.dirty()) { e.preventDefault(); pending = { href: e.currentTarget.getAttribute('href') }; current.warn(); }
    }

    function select(next) {
        if (!rep) { sel = next; return; }
        if (current?.dirty()) {
            const here = current.id || 'new';
            if (String(next) === String(here)) return;
            history.replaceState(null, '', `#/songs/${here}`);
            pending = next;
            current.warn();
            return;
        }
        open(next);
    }

    function open(next) {
        pending = undefined;
        if (pendingSel) { selection = pendingSel.selection; anchor = pendingSel.anchor; pendingSel = null; }
        show(nextMessage?.[0] || '', nextMessage?.[1]);
        nextMessage = null;
        const keep = keepSelection;
        keepSelection = false;
        if (next === 'selection' && selection.size < 1) {
            history.replaceState(null, '', selection.size ? `#/songs/${[...selection][0]}` : '#/songs');
            next = selection.size ? String([...selection][0]) : undefined;
        }
        if (next !== 'selection') {
            const id = Number(next);
            if (id > 0 && view.edit) { view.edit = false; updateEditBtn(); drawHead(); }
            if (id > 0) { if (!(selection.size === 1 && selection.has(id))) { selection = new Set([id]); anchor = id; } selectMode = false; }
            else if (!keep) { selection = new Set(); selectMode = false; }
            if (!id && !keep) bulkForm = { readiness: {} };
        }
        if (next === undefined || next === '') {
            current = null;
            panel.hidden = true;
            body.classList.remove('with-panel');
            widths.apply();
            setTitle(TOOLS.repertoire.name);
            drawRows();
            return;
        }
        picker.close();
        body.classList.add('with-panel');
        widths.apply();
        panel.hidden = false;
        if (next === 'selection') {
            current = bulkPanel();
        } else if (next === 'new') {
            current = songPanel(prefill || emptySong());
            prefill = null;
        } else {
            current = { kind: 'song', id: Number(next), dirty: () => false, warn() { } };
            panel.replaceChildren(h('p', { class: 'hint' }, t('Loading …')));
            api(`/api/songs/${next}`).then(song => {
                if (alive && current?.id === Number(next)) current = songPanel(song);
            }).catch(e => { if (alive) panel.replaceChildren(h('p', { class: 'message error' }, e.message)); });
        }
        const fromRow = !!clicked;
        if (!fromRow && Number(next) > 0) cursor = Number(next);
        drawRows();
        if (!fromRow) tbody.querySelector('tr.selected')?.scrollIntoView({ block: 'nearest' });
    }

    function close() { location.hash = '#/songs'; }
    function go(next) { location.hash = next?.href ? next.href : next ? `#/songs/${next}` : '#/songs'; }

    // ------------------------------------------------------------ song form

    function songPanel(song) {
        const editable = canEdit(me);
        let cur = structuredClone(song);
        cur.year = cur.year || '';
        cur.bpm = cur.bpm || '';
        const orig = JSON.stringify(toPayload(cur));
        const state = { kind: 'song', id: song.id };
        const status = h('span', { class: 'ed-save' });
        const note = h('div', { class: 'message error', hidden: true });
        const saveBtn = h('button', { class: 'button primary', type: 'submit', disabled: true }, t('Save'));

        const dirty = () => editable && JSON.stringify(toPayload(cur)) !== orig;
        const changed = () => {
            const d = dirty();
            saveBtn.disabled = !d;
            status.textContent = d ? t('Unsaved changes') : (cur.id ? '' : t('New'));
            status.className = 'ed-save';
            note.hidden = true;
        };
        const fail = text => { note.textContent = text; note.hidden = false; };

        // Field helpers: bind an input to cur[key].
        const text = (label, key, attrs = {}) => {
            const input = h(attrs.multiline ? 'textarea' : 'input', {
                type: 'text', value: cur[key] ?? '', ...attrs, multiline: null,
                oninput: () => { cur[key] = input.value; changed(); attrs.after?.(); }, after: null,
            });
            if (attrs.multiline) input.value = cur[key] ?? '';
            return h('label', { class: 'sb-f' + (attrs.wide ? ' wide' : '') + (attrs.class === 'short' ? ' narrow' : '') }, label, input);
        };
        const check = (label, key) => h('label', { class: 'check' },
            h('input', { type: 'checkbox', checked: !!cur[key], onchange: e => { cur[key] = e.target.checked; changed(); } }), label);

        // Always follows from title and variant.
        const titleOut = h('output', { class: 'sb-derived' });
        // A new entry with the artist and title of an existing work becomes another version of it.
        const joinNote = h('p', { class: 'hint', role: 'status', hidden: true });
        const updateJoin = () => {
            const same = !cur.id && !cur.songId && cur.songTitle.trim()
                && rep.arrangements.find(a => a.songTitle === cur.songTitle.trim() && a.artist === cur.artist.trim());
            joinNote.hidden = !same;
            joinNote.textContent = same ? t('“{title}” is already in the repertoire. This becomes another version of it; fields left empty here keep the values it has.', { title: same.songTitle }) : '';
        };
        const updateTitle = () => {
            updateJoin();
            const title = stageTitle(cur.songTitle, cur.variant);
            titleOut.textContent = title || '–';
            // Older entries may differ; say so before saving replaces the title.
            if (cur.id && song.title !== stageTitle(song.songTitle, song.variant)) titleOut.append(h('span', { class: 'hint' }, t(' (so far “{title}”)', { title: song.title })));
        };
        updateTitle();

        // Same picker as the target duration of a setlist: hh:mm, here read as minutes:seconds.
        const lengthInput = durationInput({ value: lengthToTime(cur.durationSec), class: 'short', title: t('Length in minutes:seconds') });
        lengthInput.addEventListener('input', () => {
            const sec = lengthInput.validity.badInput ? null : parseLength(lengthInput.value);
            lengthInput.classList.toggle('invalid', sec === null);
            if (sec !== null) { cur.durationSec = sec; changed(); }
        });

        const kindSelect = h('select', { onchange: e => { cur.kind = e.target.value; changed(); } },
            Object.entries(KINDS).map(([k, v]) => h('option', { value: k }, v)));
        kindSelect.value = cur.kind;

        const genres = [...new Set(rep.arrangements.map(a => a.genre).filter(Boolean))].sort();
        const genreList = h('datalist', { id: 'sb-genres' }, genres.map(g => h('option', { value: g })));

        // Casts
        const castsBox = h('div', { class: 'sb-casts' });
        // Band members first; substitute singers behind "Aushilfen". Chosen singers are always shown.
        const bandSingers = c => persons.filter(p => (p.active && p.isMember && !onlyPlays(p)) || c.singers.includes(p.id));
        const subSingers = c => persons.filter(p => p.active && !p.isMember && p.roles.some(r => r.startsWith('vocal')) && !c.singers.includes(p.id));
        const subsOpen = new Set(); // casts (objects) with the substitutes unfolded
        const singerChip = (c, p) => {
            const pos = c.singers.indexOf(p.id);
            return h('button', {
                type: 'button', class: 'chip' + (pos >= 0 ? ' on' : ''), style: { '--c': singerColor(settings, p.name) },
                title: pos === 0 ? t('Voice 1 (lyrics white)') : pos > 0 ? t('Voice 2 / backing (lyrics cyan)') : t('add'),
                onclick: () => { toggleSinger(c, p.id); changed(); drawCasts(); },
            }, pos >= 0 ? `${pos + 1} ${p.name}` : p.name);
        };
        // Git: always the full list, like in the table (no filtering by what is typed).
        const guitarField = c => {
            const opts = ['', ...TUNINGS];
            if (c.guitar && !opts.includes(c.guitar)) opts.push(c.guitar);
            const sel = h('select', { class: 'short', onchange: () => { c.guitar = sel.value; changed(); } },
                opts.map(t => h('option', { value: t }, t || '–')));
            sel.value = c.guitar || '';
            return h('label', { class: 'sb-f' }, t('Gtr'), sel);
        };
        // With a single text it applies to all singers; from two on, every cast chooses.
        const lyricsField = c => {
            const chosen = cur.lyricsTexts.some(l => l.id === c.lyricsId);
            const sel = h('select', { class: 'sb-lyrics' + (chosen ? '' : ' invalid'), onchange: () => { c.lyricsId = Number(sel.value); changed(); sel.classList.toggle('invalid', !c.lyricsId); } },
                h('option', { value: 0, disabled: true }, t('– please choose –')), cur.lyricsTexts.map(l => h('option', { value: l.id }, l.title)));
            sel.value = String(chosen ? c.lyricsId : 0);
            return h('label', { class: 'sb-f' }, t('Lyrics'), sel);
        };
        function drawCasts() {
            castsBox.replaceChildren(...cur.casts.map((c, i) => {
                const mode = h('select', { onchange: e => { c.mode = e.target.value; changed(); drawCasts(); } },
                    Object.entries(CAST_MODES).map(([k, v]) => h('option', { value: k }, v)));
                mode.value = c.mode;
                const castField = (label, key, attrs = {}) => {
                    const input = h('input', { type: 'text', value: c[key] || '', class: 'short', ...attrs });
                    input.addEventListener('input', () => { c[key] = input.value; changed(); });
                    return h('label', { class: 'sb-f' }, label, input);
                };
                return h('div', { class: 'sb-cast' },
                    h('div', { class: 'sb-cast-head' },
                        h('b', {}, t('Singer {n}', { n: i + 1 })),
                        h('span', { class: 'hint' }, i === 0 ? t('preferred') : t('if singer {n} is absent', { n: i })),
                        mode,
                        h('span', { class: 'sb-spacer' }),
                        h('button', { type: 'button', class: 'icon', title: t('move up (swap the order)'), disabled: i === 0,
                            onclick: () => { [cur.casts[i - 1], cur.casts[i]] = [cur.casts[i], cur.casts[i - 1]]; changed(); drawCasts(); } }, '↑'),
                        h('button', { type: 'button', class: 'icon', title: t('Remove these singers'),
                            onclick: () => { cur.casts.splice(i, 1); changed(); drawCasts(); } }, '×')),
                    c.mode === 'persons' && (() => {
                        const subs = subSingers(c);
                        const open = subsOpen.has(c);
                        return h('div', { class: 'sb-singers' },
                            bandSingers(c).map(p => singerChip(c, p)),
                            subs.length > 0 && h('button', {
                                type: 'button', class: 'link sb-subs-toggle', 'aria-expanded': String(open),
                                onclick: () => { if (open) subsOpen.delete(c); else subsOpen.add(c); drawCasts(); },
                            }, t('{arrow} Substitutes ({n})', { arrow: open ? '▾' : '▸', n: subs.length })),
                            open && h('div', { class: 'sb-singers sb-subs' }, subs.map(p => singerChip(c, p))));
                    })(),
                    c.mode === 'persons' && c.singers.length > 1 && h('div', { class: 'sb-duet' },
                        h('label', { class: 'check' },
                            h('input', { type: 'checkbox', checked: !!c.duet, onchange: e => { c.duet = e.target.checked; changed(); drawCasts(); } }),
                            t(' Duet')),
                        h('span', { class: 'hint' }, countHint(c))),
                    c.mode === 'persons' && c.singers.length > 1 && h('div', { class: 'hint' },
                        t('The order counts: 1 = first voice (lyrics white), 2 = second voice/backing (cyan). To change it, deselect and select again.')),
                    c.mode !== 'none' && cur.lyricsTexts.length > 1 && lyricsField(c),
                    h('div', { class: 'sb-fields' },
                        castField(t('Pitch##short'), 'pitch'),
                        guitarField(c),
                        castField(t('Key'), 'key'),
                        castField(t('Bass'), 'bass'),
                        castField(t('Starting note'), 'startNote')));
            }), h('button', { type: 'button', class: 'button small', onclick: () => { cur.casts.push(newCast()); changed(); drawCasts(); } },
                cur.casts.length ? t('+ Other singers') : t('+ Singers')));
        }
        drawCasts();

        // Lyrics of the song
        const lyricsBox = h('div', { class: 'sb-trans' });
        const lyricsHint = h('p', { class: 'hint' });
        const lyricsTitles = h('datalist', { id: 'sb-lyrics' });
        const lyricsInput = h('input', { type: 'text', list: 'sb-lyrics', placeholder: t('Add lyrics …'), 'aria-label': t('Add lyrics …') });
        let texts = null; // all lyrics of the band, loaded when needed
        const loadTexts = () => texts ??= api('/api/texts').then(list => {
            lyricsTitles.replaceChildren(...list.map(l => h('option', { value: l.title })));
            return list;
        }).catch(e => { texts = null; fail(e.message); return []; });
        lyricsInput.addEventListener('focus', loadTexts);
        lyricsInput.addEventListener('change', async () => {
            const title = lyricsInput.value.trim().toLowerCase();
            const l = title && (await loadTexts()).find(x => x.title.toLowerCase() === title);
            if (!l) return;
            lyricsInput.value = '';
            if (cur.lyricsTexts.some(x => x.id === l.id)) return;
            cur.lyricsTexts.push({ id: l.id, title: l.title });
            changed(); drawLyrics(); drawCasts();
        });
        function drawLyrics() {
            lyricsBox.replaceChildren(
                ...cur.lyricsTexts.map((l, i) => h('span', { class: 'sb-pill' },
                    h('a', { href: `#/lyrics/${l.id}`, class: 'lyrics-link t-lyrics', title: t('Open lyrics “{title}”', { title: l.title }) }, l.title),
                    editable && h('button', { type: 'button', class: 'icon', title: t('Remove assignment'), 'aria-label': t('Remove {title}', { title: l.title }), onclick: () => {
                        cur.lyricsTexts.splice(i, 1);
                        for (const c of cur.casts) if (c.lyricsId === l.id) c.lyricsId = 0;
                        changed(); drawLyrics(); drawCasts();
                    } }, '×'))),
                editable ? lyricsInput : '');
            lyricsHint.replaceChildren(...(cur.lyricsTexts.length > 1 ? [t('Several lyrics: choose below for all singers which one applies.')]
                : cur.lyricsTexts.length ? [t('Applies to all singers. With a second text you choose for all singers which one applies.')]
                    : tx('no text assigned yet – create or import one in the {link}', { link: h('a', { href: '#/lyrics' }, t('lyrics editor')) })));
        }
        drawLyrics();

        // Substitutes
        const subs = persons.filter(p => !p.isMember && (p.active || cur.readiness[p.id]));
        const readinessBox = h('div', { class: 'sb-ready' }, subs.map(p => {
            const s = h('select', { onchange: e => { cur.readiness[p.id] = e.target.value; changed(); } },
                Object.entries(READINESS).map(([k, v]) => h('option', { value: k }, v)));
            s.value = cur.readiness[p.id] || '';
            return h('label', { class: 'sb-f' }, p.name + (p.roles.length ? ` (${p.roles.map(r => ROLES[r] || r).join(', ')})` : ''), s);
        }));

        // Transitions
        const transBox = h('div', { class: 'sb-trans' });
        const titles = h('datalist', { id: 'sb-titles' }, rep.arrangements.filter(a => a.id !== cur.id).map(a => h('option', { value: a.title })));
        const transInput = h('input', { type: 'text', list: 'sb-titles', placeholder: t('Type the following song …') });
        transInput.addEventListener('change', () => {
            const a = rep.arrangements.find(x => x.title === transInput.value && x.id !== cur.id);
            if (a && !cur.transitionsTo.includes(a.id)) { cur.transitionsTo.push(a.id); changed(); drawTrans(); }
            transInput.value = '';
        });
        function drawTrans() {
            transBox.replaceChildren(
                ...cur.transitionsTo.map((id, i) => h('span', { class: 'sb-pill' },
                    rep.arrangements.find(a => a.id === id)?.title ?? `#${id}`,
                    h('button', { type: 'button', class: 'icon', title: t('remove'), onclick: () => { cur.transitionsTo.splice(i, 1); changed(); drawTrans(); } }, '×'))),
                transInput);
        }
        drawTrans();

        async function save() {
            if (lengthInput.validity.badInput || parseLength(lengthInput.value) === null) { fail(t('Please enter the length as m:ss, e.g. 4:25.')); return false; }
            if (castsWithoutLyrics(cur).length) {
                fail(t('This song has several lyrics. Please choose for all singers which one applies.'));
                castsBox.querySelector('.sb-lyrics.invalid')?.focus();
                return false;
            }
            saveBtn.disabled = true;
            status.textContent = t('Saving …##now');
            try {
                const payload = toPayload(cur);
                const saved = cur.id
                    ? await change(`/api/songs/${cur.id}`, t('“{title}” changed', { title: payload.title }), { method: 'PUT', body: payload })
                    : await change('/api/songs', t('“{title}” added', { title: payload.title }), { method: 'POST', body: payload });
                const wasNew = !cur.id;
                await reload();
                if (!alive) return true;
                if (wasNew) {
                    // Rebuild the panel under the new id.
                    current = { kind: 'song', id: saved.id, dirty: () => false, warn() { } };
                    history.replaceState(null, '', `#/songs/${saved.id}`);
                    current = songPanel(saved);
                    current.flash(t('Added'));
                } else {
                    current = songPanel(saved);
                    current.flash(t('Saved'));
                }
                return true;
            } catch (e) {
                fail(e.status === 409 ? `${e.message}. ` + t('Reload the song (close and open it again); your changes will be lost.') : e.message);
                changed();
                note.hidden = false;
                return false;
            }
        }

        async function remove() {
            if (!await confirmDelete(t('Delete song?'), t('“{name}” is deleted from the repertoire. You can take this back with “Undo”.', { name: song.title }))) return;
            try {
                await change(`/api/songs/${cur.id}`, t('“{title}” deleted', { title: song.title }), { method: 'DELETE' });
                current = null;
                await reload();
                show(t('“{name}” deleted.', { name: song.title }), false);
                close();
            } catch (e) { fail(e.message); }
        }

        const form = h('form', { class: 'sb-form', autocomplete: 'off' },
            h('fieldset', { disabled: !editable },
                h('section', {},
                    h('h3', {}, t('Work'), cur.siblings.length ? h('span', { class: 'hint' }, t(' · applies to all {n} versions', { n: cur.siblings.length + 1 })) : ''),
                    h('div', { class: 'sb-fields' },
                        text(t('Artist'), 'artist', { wide: true, after: updateJoin }),
                        text(t('Title (without variant)'), 'songTitle', { wide: true, required: true, after: updateTitle }),
                        h('label', { class: 'sb-f' }, t('Type'), kindSelect),
                        text(t('Genre'), 'genre', { list: 'sb-genres' }),
                        text(t('Year'), 'year', { inputmode: 'numeric', class: 'short' }),
                        text(t('BPM'), 'bpm', { inputmode: 'decimal', class: 'short' }),
                        text(t('Original title (GEMA, if different)'), 'originalTitle', { wide: true })),
                    joinNote,
                    h('div', { class: 'sb-checks' }, check(t('Relevant for GEMA'), 'gemaRelevant'), check(t('Own composition'), 'isOwnWork'))),
                h('section', {},
                    h('h3', {}, t('Version')),
                    h('div', { class: 'sb-fields' },
                        text(t('Variant'), 'variant', { placeholder: t('L, Acoustic, Duet …'), after: updateTitle }),
                        h('div', { class: 'sb-f wide' }, t('Title in repertoire and setlist (automatic)'), titleOut),
                        h('label', { class: 'sb-f narrow' }, t('Length'), lengthInput),
                        text(t('Starts (who begins)'), 'startBy'),
                        text(t('Solos / more info (for the mixer)'), 'solos', { wide: true }),
                        text(t('Stage lights'), 'stageLight', { wide: true }),
                        text(t('Comment'), 'comment', { wide: true })),
                    h('div', { class: 'sb-checks' }, check(t('in the repertoire'), 'active'), check(t('suitable for acoustic'), 'acousticOk'))),
                h('section', {}, h('h3', {}, t('Lyrics')), lyricsBox, lyricsHint),
                h('section', {}, h('h3', {}, t('Singers##cast')), castsBox),
                subs.length > 0 && h('section', {}, h('h3', {}, t('Substitutes can play the song')), readinessBox),
                h('section', {}, h('h3', {}, t('Fixed transition: always followed by')), transBox),
                h('section', {},
                    h('h3', {}, t('Files')),
                    h('div', { class: 'sb-fields' },
                        h('div', { class: 'sb-f wide' }, t('Sheet music for the keyboard player'),
                            song.sheets?.length
                                ? h('span', { class: 'sb-sheets' }, song.sheets.map(s => h('a', { href: `#/sheets/${s.id}`, class: 'button small tool-link t-sheets' },
                                    s.key ? t('Edit “{title}” ({key})', { title: s.title, key: s.key }) : t('Edit “{title}”', { title: s.title }))))
                                : h('span', { class: 'hint' }, tx('none assigned yet – create or import it under {link}', { link: h('a', { href: '#/sheets', class: 't-sheets' }, TOOLS.sheets.name) }))),
                        text(t('Lyrics DOCX (old file name without .docx, for the import)'), 'lyrics', { wide: true, placeholder: t('Title, artist') }),
                        h('div', { class: 'sb-f wide' }, t('Original (MP3)'),
                            song.original
                                ? h('span', {}, displayPath(song.original.path), ' ', h('span', { class: 'tag' + (song.original.linked ? ' ok' : ' warn') }, song.original.linked ? t('found') : t('not linked yet')))
                                : h('span', { class: 'hint' }, t('no original assigned yet')),
                            song.original?.linked && h('audio', { class: 'sb-audio', controls: true, preload: 'none', src: bandUrl(`/api/media/${song.original.mediaId}`) }),
                            h('span', {}, toolButton('audio', TOOLS.audio.href, t('All recordings under “Audio”'))))),
                    )),
            genreList, titles, lyricsTitles);

        form.addEventListener('submit', e => { e.preventDefault(); if (dirty()) save(); });

        const top = h('div', { class: 'sb-panel-head' },
            h('h2', {}, cur.id ? cur.title : t('New song')),
            h('button', { type: 'button', class: 'icon', title: t('Close (Esc)'), onclick: close }, '×'));
        const info = h('div', { class: 'hint sb-info' },
            cur.id && usedInSetlists(cur),
            ...(cur.siblings.length ? [t(' Other versions: '), ...cur.siblings.flatMap((s, i) => [i ? ', ' : '',
                h('a', { href: `#/songs/${s.id}`, class: s.active ? null : 'inactive' }, s.title)])] : []));
        const actions = h('div', { class: 'sb-actions' },
            editable && saveBtn,
            editable && cur.id && h('button', { type: 'button', class: 'button', title: t('Copy as another version of the same song'),
                onclick: () => { prefill = asNewVariant(cur); location.hash = '#/songs/new'; } }, t('New version')),
            editable && cur.id && h('button', { type: 'button', class: 'button danger', onclick: remove }, t('Delete')),
            h('span', { class: 'sb-spacer' }), status,
            h('button', { type: 'button', class: 'button', title: t('Close the side panel (Esc)'), onclick: close }, t('Close')));
        saveBtn.addEventListener('click', e => { e.preventDefault(); if (dirty()) save(); });
        panel.replaceChildren(top, info, note, form, actions);
        if (!cur.id) form.querySelector('input')?.focus();
        changed();
        setTitle(cur.id ? cur.title : t('New song'), TOOLS.repertoire.name);

        Object.assign(state, {
            dirty, save,
            flash(text) { status.textContent = text; status.className = 'ed-save ok'; },
            warn() {
                note.replaceChildren(...tx('Unsaved changes. {save} or {discard}?', {
                    save: h('button', { type: 'button', class: 'link', onclick: async () => { const next = pending; if (await save()) go(next); } }, t('Save')),
                    discard: h('button', { type: 'button', class: 'link', onclick: () => { const next = pending; current = null; go(next); } }, t('Discard')),
                }));
                note.hidden = false;
            },
        });
        return state;
    }

    /** "Used in 3 setlists.", unfolds into links to these setlists. */
    function usedInSetlists(song) {
        const text = tn(song.usedIn, 'Used in {n} setlist.', 'Used in {n} setlists.');
        if (!song.setlists.length) return text;
        const date = d => new Date(d + 'T12:00:00').toLocaleDateString(locale, { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric' });
        return h('details', { class: 'sb-used', open: setlistsOpen, ontoggle: e => { setlistsOpen = e.currentTarget.open; } },
            h('summary', { title: t('Show the setlists with this song') }, text),
            h('ul', {}, song.setlists.map(s => h('li', {},
                h('a', { href: `#/editor/${s.id}`, title: t('Open setlist'), onclick: leaveGuard }, [s.date && date(s.date), s.name].filter(Boolean).join(' · ')),
                ' ', h('span', {}, s.sections.map(sectionText).join(', '))))));
    }

    // ------------------------------------------------------------ bulk form (several songs)

    function bulkPanel() {
        const editable = canEdit(me);
        const songs = [...selection].map(id => rep.arrangements.find(a => a.id === id)).filter(Boolean);
        const n = songs.length;
        const songsN = tn(n, '{n} song', '{n} songs');
        const note = h('div', { class: 'message', hidden: true });
        const say = (content, isError) => {
            note.replaceChildren(...[].concat(content));
            note.className = 'message' + (isError ? ' error' : '');
            note.hidden = !content;
        };
        const f = bulkForm;
        const applyBtn = h('button', { class: 'button primary', type: 'submit' });
        const refresh = () => {
            const change = bulkChange(f);
            applyBtn.disabled = !change;
            applyBtn.textContent = change ? t('Apply to {songs}', { songs: songsN }) : t('Choose a change …');
        };
        const counts = list => list.map(([v, c]) => `${v === '' ? t('(empty)') : v} ${c}×`).join(', ');
        const now = text => h('span', { class: 'sb-now' }, t('now: {values}', { values: text }));

        const pick = (label, key, options, current) => {
            const sel = h('select', { onchange: e => { f[key] = e.target.value; refresh(); } },
                h('option', { value: '' }, t('– do not change –')), options.map(([v, l]) => h('option', { value: v }, l)));
            sel.value = f[key] || '';
            return h('label', { class: 'sb-f' }, label, sel, current && now(current));
        };
        const yesNo = (a, key, yes = t('yes'), no = t('no')) => {
            const c = valueCounts(songs, x => a(x) ? yes : no);
            return counts(c);
        };
        const textField = (label, key, list, current) => {
            const input = h('input', { type: 'text', value: f[key] || '', placeholder: t('– do not change –'), list });
            input.addEventListener('input', () => { f[key] = input.value; refresh(); });
            return h('label', { class: 'sb-f' }, label, input, current && now(current));
        };

        const subs = persons.filter(p => !p.isMember && p.active);
        const readiness = subs.map(p => {
            const sel = h('select', { onchange: e => { f.readiness[p.id] = e.target.value; refresh(); } },
                h('option', { value: '' }, t('– do not change –')),
                ['yes', 'prep', 'partial', 'no'].map(k => h('option', { value: k }, READINESS[k])),
                h('option', { value: 'clear' }, t('open (remove the entry)')));
            sel.value = f.readiness[p.id] || '';
            const c = readinessCounts(songs, p.id);
            const label = Object.entries(c).sort((x, y) => y[1] - x[1])
                .map(([k, v]) => `${k === 'open' ? t('open') : READINESS[k]} ${v}×`).join(', ');
            return h('label', { class: 'sb-f' }, p.name, sel, now(label));
        });

        const genres = [...new Set(rep.arrangements.map(a => a.genre).filter(Boolean))].sort();
        const genreList = h('datalist', { id: 'sb-bulk-genres' }, genres.map(g => h('option', { value: g })));

        async function apply() {
            const set = bulkChange(f);
            if (!set) return;
            applyBtn.disabled = true;
            try {
                const r = await change('/api/songs/bulk', t('{songs} changed', { songs: songsN }), { method: 'POST', body: { ids: songs.map(a => a.id), set } });
                bulkForm = { readiness: {} };
                await reload();
                if (!alive) return;
                current = bulkPanel();
                current.say(tn(r.updated, '{n} song changed.', '{n} songs changed.'));
            } catch (e) { say(e.message, true); refresh(); }
        }

        async function remove() {
            if (!await confirmDelete(t('Delete {songs}?', { songs: songsN }), t('Songs used in a setlist are kept. You can take this back with “Undo”.'))) return;
            try {
                const r = await change('/api/songs/bulk-delete', x => tn(x.deleted.length, '{n} song deleted', '{n} songs deleted'), { method: 'POST', body: { ids: songs.map(a => a.id) } });
                await reload();
                if (!alive) return;
                const kept = new Set(r.skipped.map(x => x.id));
                selection = kept;
                if (kept.size === 0) {
                    nextMessage = [tn(r.deleted.length, '{n} song deleted.', '{n} songs deleted.'), false];
                    selectMode = false;
                    go('');
                    return;
                }
                current = bulkPanel();
                current.say([tn(r.deleted.length, '{n} song deleted.', '{n} songs deleted.'), ' ',
                    tn(kept.size, 'This one is used in a setlist and stays: {titles}.', 'These {n} are used in setlists and stay: {titles}.', { titles: r.skipped.map(x => x.title).join(', ') }), ' ',
                    editable && h('button', {
                        type: 'button', class: 'link', onclick: () => { bulkForm = { readiness: {}, active: 'false' }; current = bulkPanel(); },
                    }, t('Set to “no longer in the repertoire” …'))], true);
            } catch (e) { say(e.message, true); }
        }

        const MAX_LIST = 40;
        const list = h('div', { class: 'sb-sel-list' },
            songs.slice(0, MAX_LIST).map(a => h('span', { class: 'sb-pill' }, a.title,
                h('button', {
                    type: 'button', class: 'icon', title: t('remove from the selection'),
                    onclick: () => { const next = new Set(selection); next.delete(a.id); setSelection(next, anchor); },
                }, '×'))),
            n > MAX_LIST ? h('span', { class: 'hint' }, t(' and {n} more', { n: n - MAX_LIST })) : '');

        const form = h('form', { class: 'sb-form', autocomplete: 'off' },
            h('fieldset', { disabled: !editable },
                subs.length > 0 && h('section', {},
                    h('h3', {}, t('Substitutes can play the songs')),
                    h('div', { class: 'sb-ready' }, readiness)),
                h('section', {},
                    h('h3', {}, t('Version')),
                    h('div', { class: 'sb-fields' },
                        pick(t('In the repertoire'), 'active', [['true', t('yes')], ['false', t('no, not any more')]], yesNo(a => a.active)),
                        pick(t('Suitable for acoustic'), 'acousticOk', [['true', t('yes')], ['false', t('no')]]),
                        textField(t('Starts (who begins)'), 'startBy', null, counts(valueCounts(songs, a => a.startBy).slice(0, 4))))),
                h('section', {},
                    h('h3', {}, t('Work'), h('span', { class: 'hint' }, t(' · also applies to the other versions of these songs'))),
                    h('div', { class: 'sb-fields' },
                        textField(t('Genre'), 'genre', 'sb-bulk-genres', counts(valueCounts(songs, a => a.genre).slice(0, 4))),
                        pick(t('Type'), 'kind', Object.entries(KINDS), counts(valueCounts(songs, a => KINDS[a.kind]))),
                        pick(t('Relevant for GEMA'), 'gemaRelevant', [['true', t('yes')], ['false', t('no')]])))),
            genreList);
        form.addEventListener('submit', e => { e.preventDefault(); apply(); });
        applyBtn.addEventListener('click', e => { e.preventDefault(); apply(); });

        panel.replaceChildren(
            h('div', { class: 'sb-panel-head' },
                h('h2', {}, tn(n, '{n} song selected', '{n} songs selected')),
                h('button', { type: 'button', class: 'button small sb-tolist', onclick: showList }, t('← List')),
                h('button', { type: 'button', class: 'icon', title: t('Clear selection (Esc)'), onclick: () => setSelection(new Set(), null) }, '×')),
            list, note, form,
            h('div', { class: 'sb-actions' },
                editable && applyBtn,
                editable && h('button', { type: 'button', class: 'button danger', onclick: remove }, t('Delete {songs}', { songs: songsN })),
                h('span', { class: 'hint' }, t('Fields with “do not change” stay as they are.')),
                h('span', { class: 'sb-spacer' }),
                h('button', { type: 'button', class: 'button', title: t('Clear the selection and close the side panel (Esc)'), onclick: () => setSelection(new Set(), null) }, t('Close'))));
        refresh();
        setTitle(songsN, TOOLS.repertoire.name);
        return { kind: 'bulk', id: 0, dirty: () => false, warn() { }, say };
    }

    // ------------------------------------------------------------ keys, start

    function onKey(e) {
        if ((e.ctrlKey || e.metaKey) && e.key === 's') {
            if (current?.dirty()) { e.preventDefault(); current.save(); }
            else if (current) e.preventDefault();
            return;
        }
        const key = e.key?.toLowerCase(); // autofill sends keydown without a key
        if ((e.ctrlKey || e.metaKey) && !e.altKey && (key === 'z' || key === 'y')) {
            // While typing, the browser takes back the typing; in an untouched cell of the table the last change.
            const el = e.target;
            const typing = el.matches?.('textarea, input:not([type=checkbox])')
                && !(el.classList.contains('sb-in') && el.value === el.dataset.orig);
            if (typing) return;
            e.preventDefault();
            stepBack(key === 'y' || e.shiftKey ? 'redo' : 'undo');
            return;
        }
        const inField = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName) && !document.activeElement.classList.contains('sb-box');
        if (e.key === '/' && !inField) { e.preventDefault(); search.focus(); search.select(); }
        if ((e.ctrlKey || e.metaKey) && e.key === 'a' && !inField) { e.preventDefault(); if (!view.edit) selectAllVisible(); return; }
        if (e.key === 'Escape' && !current && selection.size) { setSelection(new Set(), null); return; }
        if (e.key === 'Escape' && current && !current.dirty()) {
            if (inField) document.activeElement.blur();
            close();
        }
    }
    const onBeforeUnload = e => { if (current?.dirty()) { e.preventDefault(); e.returnValue = ''; } };
    document.addEventListener('keydown', onKey);
    window.addEventListener('beforeunload', onBeforeUnload);

    (async () => {
        try {
            [me, settings] = await Promise.all([api('/api/me'), getSettings()]);
            if (!me.editor) { show(t('The repertoire needs the database.'), true); return; }
            await reload();
        } catch (e) { show(e.message, true); return; }
        if (!alive) return;
        newBtn.hidden = !canEdit(me);
        useColumns(picker.load(settings.columns?.repertoire));
        picker.button.hidden = editBtn.hidden = undoBtn.hidden = redoBtn.hidden = !canEdit(me);
        if (!canEdit(me)) view.edit = false;
        updateEditBtn();
        drawHead();
        open(sel);
    })();

    return {
        select,
        cleanup() {
            alive = false;
            steps.changed = () => { };
            clearTimeout(stepTimer);
            closeMenu();
            picker.close();
            stripeObserver.disconnect();
            resize.disconnect();
            document.removeEventListener('keydown', onKey);
            window.removeEventListener('beforeunload', onBeforeUnload);
        },
    };
}
