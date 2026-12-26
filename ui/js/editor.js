// Setlist editor: overview of gigs (#/editor) and the editor of one setlist (#/editor/<id>).
// Songs are added by typing (autocomplete), from the song list, and moved by drag and drop
// (mouse and touch, pointer events). Every change is saved automatically.
import { locale, serverError, t, tn, tnx, tx } from './i18n.js';
import { sectionText, sectionData } from './data-texts.js';
import { durationInput, h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { bandUrl } from './bands.js';
import { serverFetch, substituteView } from './session.js';
import { singerColor, duetTitle, guitarColor, formatTranspose } from './core.js';
import { getSettings } from './data.js';
import { TOOLS, homeLink, repertoireLink, setTitle, viewButtons } from './nav.js';
import {
    indexRepertoire, searchSongs, chooseCast, lyricsFor, castLabel, analyze, formatDuration, formatCount,
    moveEntries, stepTarget, isSong, padded, isDuet, isMultiVoice, setlistFromTemplate, schedule, targetLevel, formatClockTime, listStats,
    insertSectionAfter, tidySections, nextSectionKind, GUITAR_CHANGE_TITLE, GUITAR_CHANGE_SEC,
    substituteRoleOptions, parseSubstituteRole, substituteRoleKey, helpersFor, substituteIssues, songsToLearn,
} from './editor-core.js';
import { isSubstitute } from './session-core.js';
import { gigsWithoutSetlist } from './gigs-core.js';
import { calendarDay } from './calendar.js';
import { clickSelection, READINESS } from './songbase-core.js';
import { change as changeRepertoire } from './songbase.js';

const LIB_HIDDEN_KEY = 'sv-editor-song-list-hidden', FORMER_LIB_HIDDEN_KEY = 'sv-editor-songliste-aus'; // '1' = song list hidden on this device
const SECTION_KINDS = { set: t('Set'), encore: t('Encore'), reserve: t('Reserve'), excluded: t('Not today') };
const SAVE_DELAY_MS = 800;
const LONG_PRESS_MS = 500;

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw Object.assign(new Error(t('Server not reachable. The editor needs a connection.')), { offline: true });
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw Object.assign(new Error(message), { status: res.status });
    }
    return res.status === 204 ? null : res.json();
}

const canEdit = me => me.identity.roles.some(r => r === 'admin' || r === 'setlist');
const canEditRepertoire = me => me.identity.roles.some(r => r === 'admin' || r === 'repertoire');
const isAdmin = me => me.identity.roles.includes('admin');
const today = () => new Date().toISOString().slice(0, 10);
const formatDate = d => d ? new Date(d + 'T12:00:00').toLocaleDateString(locale, { weekday: 'short', day: '2-digit', month: '2-digit', year: 'numeric' }) : '';

function parseHours(text) {
    const m = String(text).trim().match(/^(\d+)(?::(\d{1,2}))?$/);
    if (!m) return 0;
    return m[2] === undefined ? Number(m[1]) * 60 : Number(m[1]) * 3600 + Number(m[2]) * 60;
}
const formatHours = sec => sec ? `${Math.floor(sec / 3600)}:${String(Math.floor(sec % 3600 / 60)).padStart(2, '0')}` : '';

// ---------------------------------------------------------------- Overview

export function renderEditorList(app) {
    let alive = true;
    const message = h('div', { class: 'message', hidden: true });
    const list = h('ul', { class: 'setlists' });
    const form = h('form', { class: 'ed-new', hidden: true });
    const settingsBox = h('section', { class: 'ed-settings', hidden: true });
    const show = (text, isError) => {
        message.textContent = text;
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };

    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS.setlists.name), !substituteView() && repertoireLink(), viewButtons()),
        message, form,
        h('section', {}, h('h2', {}, t('All setlists')), list),
        settingsBox));

    (async () => {
        let me, setlists, gigs;
        try {
            [me, setlists, { gigs }] = await Promise.all([api('/api/me'), api('/api/editor/setlists'), api('/api/gigs')]);
        } catch (e) { show(e.message, true); return; }
        if (!alive) return;
        setTitle(TOOLS.setlists.name);

        // New setlist from an old one: #/editor?template=<id> (from the editor) or "Use as template" in the list.
        // For a gig that is already planned: #/editor?gig=<id> (from the gigs).
        let useTemplate = () => { };
        if (canEdit(me)) {
            const date = h('input', { type: 'date', required: true, value: today() });
            const venue = h('input', { type: 'text', placeholder: t('e.g. Berlin'), maxlength: 100 });
            const title = h('input', { type: 'text', placeholder: t('optional, e.g. Christmas market'), maxlength: 100 });
            const template = h('select', {}, h('option', { value: '' }, t('none: empty with Set 1, Set 2, Encore')),
                setlists.map(s => h('option', { value: s.id }, [formatDate(s.date), s.name].filter(Boolean).join(' · '))));
            const params = new URLSearchParams(location.hash.split('?')[1] || '');
            const planned = gigs.filter(g => gigsWithoutSetlist([g], today()).length || (String(g.id) === params.get('gig') && g.date && !g.setlistId));
            const gigSel = h('select', {}, h('option', { value: '' }, t('new gig, not planned yet')),
                planned.map(g => h('option', { value: g.id }, [formatDate(g.date), g.title || g.venue].filter(Boolean).join(' · '))));
            const heading = h('h2', {}, t('New setlist'));
            const hint = h('p', { class: 'hint', hidden: true },
                t('All sets are copied with their songs, order, reserve and fixed singers, plus target length and start time. The padding comes from the setting below. '),
                t('Attendance and substitutes are entered anew for the new gig.'));
            const gigHint = h('p', { class: 'hint', hidden: true }, t('Date, start, venue, length and line-up come from the gig.'));
            const onDay = calendarDay();
            date.addEventListener('change', () => onDay.show(date.value));
            const sync = () => {
                const src = setlists.find(s => String(s.id) === template.value);
                const gig = planned.find(g => String(g.id) === gigSel.value);
                heading.textContent = src ? t('New setlist from “{name}”', { name: src.name }) : t('New setlist');
                hint.hidden = !src || !!gig;
                gigHint.hidden = !gig;
                for (const input of [date, venue, title]) input.disabled = !!gig;
                if (gig) [date.value, venue.value, title.value] = [gig.date, gig.venue, gig.title];
                onDay.show(date.value, gig?.id);
            };
            gigSel.addEventListener('change', () => {
                if (!gigSel.value) [date.value, venue.value, title.value] = [today(), '', ''];
                sync();
            });
            template.addEventListener('change', sync);
            useTemplate = id => {
                template.value = String(id);
                sync();
                form.scrollIntoView({ behavior: 'smooth', block: 'start' });
                form.classList.remove('flash'); void form.offsetWidth; form.classList.add('flash');
                date.focus();
            };
            form.append(
                heading,
                h('div', { class: 'ed-fields' },
                    h('label', {}, t('Gig'), gigSel), h('label', {}, t('Template (old setlist)'), template),
                    h('label', {}, t('Date'), date), h('label', {}, t('Venue'), venue), h('label', {}, t('Occasion'), title)),
                onDay.element, hint, gigHint,
                h('button', { class: 'button primary', type: 'submit' }, t('Create and edit')));
            form.hidden = false;
            sync();
            form.addEventListener('submit', async ev => {
                ev.preventDefault();
                try {
                    const gig = gigSel.value ? { id: Number(gigSel.value), date: date.value } : { date: date.value, venue: venue.value, title: title.value };
                    const body = template.value
                        ? setlistFromTemplate(await api(`/api/editor/setlists/${template.value}`), gig)
                        : { gig, sections: [] };
                    const created = await api('/api/editor/setlists', { method: 'POST', body });
                    location.hash = `#/editor/${created.id}`;
                } catch (e) { show(e.message, true); }
            });
            if (planned.some(g => String(g.id) === params.get('gig'))) { gigSel.value = params.get('gig'); sync(); template.focus(); }
            const from = Number(params.get('template'));
            if (from && setlists.some(s => s.id === from)) useTemplate(from);
        }

        // General setting: padding on song durations (old sheet: AB7), default for new setlists.
        if (!substituteView()) try {
            const settings = await api('/api/editor/settings');
            const pct = h('input', { type: 'number', min: 0, max: 100, step: 0.5, value: settings.paddingPct, disabled: !isAdmin(me), 'aria-label': t('Padding in percent') });
            const status = h('span', { class: 'hint' });
            const save = async () => {
                try {
                    const res = await api('/api/editor/settings', { method: 'PUT', body: { paddingPct: Number(pct.value) || 0 } });
                    status.textContent = t('Saved: new setlists get {pct}%.', { pct: res.paddingPct });
                } catch (e) { status.textContent = e.message; }
            };
            settingsBox.append(
                h('h2', {}, t('Settings')),
                h('div', { class: 'ed-fields' },
                    h('label', {}, t('Padding on song length (%)'), pct)),
                h('p', { class: 'hint' }, t('Applies to new setlists, also to copies from a template. It can still be changed in each setlist.')),
                isAdmin(me) ? h('div', { class: 'setlist-actions' },
                    h('button', { type: 'button', class: 'button primary', onclick: save }, t('Save')),
                    status) : h('p', { class: 'hint' }, t('Only admins can change this.')));
            settingsBox.hidden = false;
        } catch { }

        const draw = () => {
            list.replaceChildren(...setlists.map(s => h('li', {},
                h('div', { class: 'setlist-info' },
                    h('a', { class: 'setlist-name', href: `#/editor/${s.id}` }, s.name),
                    h('span', { class: 'setlist-meta' }, [formatDate(s.date), s.venue, listStats(s)].filter(Boolean).join(' · '))),
                h('div', { class: 'setlist-actions' },
                    h('a', { class: 'button primary', href: `#/editor/${s.id}` }, canEdit(me) ? t('Edit') : t('View')),
                    canEdit(me) && h('button', { class: 'button', title: t('Create a new setlist with the songs of this one'), onclick: () => useTemplate(s.id) }, t('Use as template')),
                    h('a', { class: 'button', href: `#/print/${s.id}/normal` }, t('Print')),
                    h('a', { class: 'button tool-link t-vocals', href: `#/vocals/e${s.id}` }, TOOLS.vocals.name),
                    h('a', { class: 'button tool-link t-metronome', href: `#/metronome/e${s.id}`, title: t('Metronome for the drummer') }, TOOLS.metronome.name),
                    h('a', { class: 'button tool-link t-keyboard', href: `#/keyboard/e${s.id}`, title: t('Sheet music for the keyboard player') }, TOOLS.keyboard.name),
                    h('a', { class: 'button tool-link t-practice', href: `#/practice/e${s.id}`, title: t('Practice with the MP3s of the setlist') }, TOOLS.practice.name),
                    canEdit(me) && h('button', {
                        class: 'button danger', onclick: async () => {
                            if (!await confirmDelete(t('Delete setlist?'), t('“{name}” is deleted with its order of songs. The gig stays in the list of gigs. This cannot be undone.', { name: s.name }))) return;
                            try {
                                await api(`/api/editor/setlists/${s.id}`, { method: 'DELETE' });
                                setlists = setlists.filter(x => x.id !== s.id);
                                show(t('“{name}” deleted.', { name: s.name }), false);
                                draw();
                            } catch (e) { show(e.message, true); }
                        },
                    }, t('Delete'))))));
            if (!setlists.length) list.append(h('li', { class: 'hint' }, substituteView() ? t('No setlists with you as a substitute yet.') : t('No setlists yet.')));
        };
        draw();
    })();
    return () => { alive = false; };
}

// ---------------------------------------------------------------- Editor

export function renderEditor(app, id) {
    const ctx = { alive: true, cleanups: [] };
    app.replaceChildren(h('div', { class: 'home' }, h('p', {}, t('Loading setlist …'))));
    (async () => {
        try {
            const [me, repData, sl, settings] = await Promise.all([
                api('/api/me'), api('/api/repertoire'), api(`/api/editor/setlists/${id}`), getSettings()]);
            if (ctx.alive) mountEditor(app, ctx, { me, rep: indexRepertoire(repData), sl, settings });
        } catch (e) {
            if (!ctx.alive) return;
            app.replaceChildren(h('div', { class: 'home' },
                h('div', { class: 'message error' }, e.status === 404 ? t('Setlist not found.') : e.message),
                h('a', { class: 'button', href: TOOLS.setlists.href }, `← ${TOOLS.setlists.name}`), ' ', homeLink()));
        }
    })();
    return () => { ctx.alive = false; ctx.cleanups.forEach(fn => fn()); };
}

function mountEditor(app, ctx, { me, rep, sl, settings }) {
    const editable = canEdit(me);
    // The server gives substitutes only the songs of their setlists: no song list, and no way into the other tools.
    const substitute = isSubstitute(me.identity);
    tidySections(sl.sections); // older setlists may have "Heute nicht" above "Reserve"; saved with the next change
    let analysis = null, timeline = null;
    let activeSection = Math.max(0, sl.sections.findIndex(s => s.kind === 'set'));
    // {json, selected}: the setlist before a change (redo: before an undo) and the positions selected then
    const undoStack = [], redoStack = [];
    let selection = new Set(), anchor = null; // entries to move as a block, see "selection" below
    let saveTimer = null, saving = false, dirty = false, conflict = false;
    const heading = h('h1');
    /** The server makes the name from the band and the gig. */
    function showName() {
        heading.textContent = sl.name;
        setTitle(sl.name, TOOLS.setlists.name);
    }

    const members = [...rep.persons.values()].filter(p => p.isMember && p.isSinger);
    const helpers = [...rep.persons.values()].filter(p => !p.isMember);
    // Sheet colors: one singer = colored cell, duet/"Alle" = white on black.
    const singerStyle = label => !label ? {} : isMultiVoice(label) ? { '--c': 'var(--muted)' }
        : { '--c': singerColor(settings, label), '--t': '#000' };

    // A duet has a mark, so its title does not need "(Duett)".
    const shownTitle = (a, cast) => isDuet(cast) ? duetTitle(a.title) : a.title;
    const duetTag = cast => isDuet(cast) && h('span', { class: 'tag duet' }, t('Duet'));

    // ------------------------------------------------ saving and undo
    const saveStatus = h('span', { class: 'ed-save' }, t('Saved'));
    const conflictBox = h('div', { class: 'message error', hidden: true },
        t('Someone else has changed this setlist in the meantime. Your last change is not saved. '),
        h('button', { class: 'button', onclick: () => location.reload() }, t('Reload')));
    const undoButton = h('button', { class: 'button small', disabled: true, title: t('Undo (Ctrl+Z)'), onclick: undo }, t('↶ Undo'));
    const redoButton = h('button', { class: 'button small', disabled: true, title: t('Redo (Ctrl+Y)'), onclick: redo }, t('↷ Redo'));

    function setStatus(text, cls = '') { saveStatus.textContent = text; saveStatus.className = 'ed-save ' + cls; }

    const snapshot = () => ({ json: JSON.stringify(sl), selected: selectedPositions() });

    function updateUndoButtons() {
        undoButton.disabled = !undoStack.length;
        redoButton.disabled = !redoStack.length;
    }

    function commit(mutate, { render = true } = {}) {
        if (!editable || conflict) return;
        undoStack.push(snapshot());
        if (undoStack.length > 100) undoStack.shift();
        redoStack.length = 0;
        mutate(sl);
        updateUndoButtons();
        scheduleSave();
        if (render) renderDynamic();
    }

    function undo() { restore(undoStack, redoStack); }
    function redo() { restore(redoStack, undoStack); }

    /** Goes back to the last state in "from" and keeps the current one in "to". */
    function restore(from, to) {
        if (!from.length || conflict) return;
        to.push(snapshot());
        const row = document.activeElement?.closest?.('.entry');
        if (row) focusAfterRender = { type: 'entry', section: Number(row.dataset.s), index: Number(row.dataset.i) };
        const { version, name } = sl;
        const { json, selected } = from.pop();
        sl = Object.assign(JSON.parse(json), { version, name });
        selection = new Set(selected.map(entryAt));
        anchor = null;
        activeSection = Math.min(activeSection, sl.sections.length - 1); // the restored state may have fewer sections
        updateUndoButtons();
        scheduleSave();
        renderHeaderValues();
        renderDynamic();
    }

    function scheduleSave() {
        dirty = true;
        setStatus(t('Unsaved …'));
        clearTimeout(saveTimer);
        saveTimer = setTimeout(save, SAVE_DELAY_MS);
    }

    async function save() {
        clearTimeout(saveTimer);
        if (!dirty || conflict) return;
        if (saving) { saveTimer = setTimeout(save, SAVE_DELAY_MS); return; }
        saving = true; dirty = false;
        setStatus(t('Saving …##now'));
        try {
            const res = await api(`/api/editor/setlists/${sl.id}`, { method: 'PUT', body: sl });
            sl.version = res.version;
            sl.name = res.name;
            if (ctx.alive) showName();
            setStatus(dirty ? t('Unsaved …') : t('Saved'), dirty ? '' : 'ok');
        } catch (e) {
            if (e.status === 409) { conflict = true; conflictBox.hidden = false; setStatus(t('Not saved'), 'error'); }
            else { dirty = true; setStatus(t('Not saved: {error}', { error: e.message }), 'error'); saveTimer = setTimeout(save, 5000); }
        }
        saving = false;
    }

    const onBeforeUnload = e => { if (dirty || saving) { e.preventDefault(); save(); } };
    window.addEventListener('beforeunload', onBeforeUnload);
    const onKey = e => {
        const key = e.key?.toLowerCase(); // autofill sends keydown without a key
        if ((e.ctrlKey || e.metaKey) && (key === 'z' || key === 'y')
            && !(e.target.matches?.('input[type=text], input:not([type]), textarea'))) {
            e.preventDefault();
            if (key === 'y' || e.shiftKey) redo(); else undo();
        } else if (e.key === 'Escape' && selection.size && !drag && !e.target.closest?.('input:not(.ed-box), select, textarea')) {
            e.preventDefault(); clearSelection();
        } else if (editable && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && key === 'a' && !drag
            && !e.target.closest?.('input:not(.ed-box), select, textarea')) {
            e.preventDefault(); setSelection(new Set(allEntries()));
        } else if (editable && selection.size && !drag) selectionKey(e, key);
    };
    // After a click on the bar, undo or redo the focus is on no row: the keys then apply to the selection.
    function selectionKey(e, key) {
        if (e.ctrlKey || e.metaKey) return;
        if (![document.body, undoButton, redoButton].includes(e.target) && !(selBar.contains(e.target) && e.target !== selTo)) return;
        const arrow = key === 'arrowup' ? -1 : key === 'arrowdown' ? 1 : 0;
        const positions = selectedPositions();
        if (arrow && e.altKey) barMove(stepTarget(sl.sections, positions, arrow));
        else if (arrow) {
            const p = positions.at(arrow < 0 ? 0 : -1);
            const rows = [...sectionsBox.querySelectorAll('.entry')];
            const at = rows.findIndex(el => Number(el.dataset.s) === p.section && Number(el.dataset.i) === p.index);
            const next = rows[at + arrow] ?? rows[at];
            next.focus();
            if (e.shiftKey) pickEntry(rowEntry(next), { range: true });
        } else if (key === 'delete' || key === 'backspace') {
            focusAfterRender = { type: 'entry', ...positions[0] };
            removeEntries(positions);
        } else if (key === 'r') reserveEntries(positions);
        else return;
        e.preventDefault();
    }
    document.addEventListener('keydown', onKey);
    ctx.cleanups.push(() => {
        window.removeEventListener('beforeunload', onBeforeUnload);
        document.removeEventListener('keydown', onKey);
        if (dirty) save();
    });

    // ------------------------------------------------ header: gig, attendance, substitutes
    const field = (label, input) => h('label', {}, label, input);
    const inputs = {
        date: h('input', { type: 'date', required: true }),
        start: h('input', { type: 'time' }),
        venue: h('input', { type: 'text', maxlength: 100 }),
        title: h('input', { type: 'text', maxlength: 100 }),
        // Same picker as "Beginn"; a duration is entered as hh:mm.
        target: durationInput({ title: t('Target length including breaks in hours:minutes') }),
        padding: h('input', { type: 'number', min: 0, max: 100, step: 1 }),
    };
    function renderHeaderValues() {
        inputs.date.value = sl.gig.date;
        inputs.start.value = sl.gig.startTime;
        inputs.venue.value = sl.gig.venue;
        inputs.title.value = sl.gig.title;
        inputs.target.value = sl.gig.targetDurationSec ? formatHours(sl.gig.targetDurationSec).padStart(5, '0') : '';
        inputs.padding.value = sl.paddingPct || 0;
        showName();
    }
    const bind = (input, apply) => input.addEventListener('change', () => commit(s => apply(s, input.value)));
    bind(inputs.date, (s, v) => { if (v) s.gig.date = v; });
    bind(inputs.start, (s, v) => { s.gig.startTime = v; });
    bind(inputs.venue, (s, v) => { s.gig.venue = v; });
    bind(inputs.title, (s, v) => { s.gig.title = v; });
    bind(inputs.target, (s, v) => { s.gig.targetDurationSec = parseHours(v); });
    bind(inputs.padding, (s, v) => { s.paddingPct = Math.max(0, Math.min(100, Number(v) || 0)); });
    renderHeaderValues();
    if (!editable) Object.values(inputs).forEach(i => { i.disabled = true; });

    const attendance = h('div', { class: 'ed-attendance' });
    const substitutes = h('div', { class: 'ed-subs' });
    let draftSub = null; // {roleKey} while a new substitute is being chosen

    function renderPeople() {
        const present = new Set(sl.present);
        attendance.replaceChildren(h('span', { class: 'ed-label' }, t('Present:')), ...members.map(p => h('button', {
            // Same look as the singer selection in the setlist rows (.who select.cast): tint and bar in the person's color.
            class: 'chip att' + (present.has(p.id) ? ' on' : ''), disabled: !editable, 'aria-pressed': String(present.has(p.id)),
            title: present.has(p.id) ? t('{name} is present (click: not present)', { name: p.name }) : t('{name} is not present (click: present)', { name: p.name }),
            style: { '--c': singerColor(settings, p.name) },
            onclick: () => commit(s => {
                s.present = present.has(p.id) ? s.present.filter(x => x !== p.id) : [...s.present, p.id];
            }),
        }, p.name)));

        // First what the substitute is for (instrument or the singer they replace), then only the people who fit.
        const roleOptions = substituteRoleOptions(members);
        const roleSelect = (value, placeholder) => {
            const el = h('select', { disabled: !editable, 'aria-label': t('Substitute for') },
                placeholder && h('option', { value: '' }, placeholder),
                roleOptions.map(([v, t]) => h('option', { value: v }, t)));
            el.value = value;
            return el;
        };
        const personSelect = (roleKey, currentId, placeholder) => {
            const list = roleKey ? helpersFor(parseSubstituteRole(roleKey), helpers, currentId, rep.persons) : [];
            // Nobody fits: no person to choose.
            if (roleKey && !list.length) placeholder = t('no matching substitute');
            const el = h('select', { disabled: !editable || !list.length, 'aria-label': t('Person') },
                placeholder && h('option', { value: '' }, placeholder),
                list.map(p => h('option', { value: p.id }, p.name)));
            el.value = currentId ?? '';
            return el;
        };
        const rows = sl.substitutes.map((sub, i) => {
            const key = substituteRoleKey(sub);
            const role = roleSelect(key);
            const person = personSelect(key, sub.personId);
            role.addEventListener('change', () => commit(s => {
                const next = parseSubstituteRole(role.value);
                // Keep the person if they fit the new role, otherwise take the first one who does.
                const fitting = helpersFor(next, helpers, null, rep.persons);
                // Keep the person if they fit (or if nobody does), otherwise take the first one who fits.
                const personId = fitting.some(p => p.id === sub.personId) || !fitting.length ? sub.personId : fitting[0].id;
                s.substitutes[i] = { personId, ...next };
            }));
            person.addEventListener('change', () => commit(s => { s.substitutes[i] = { ...s.substitutes[i], personId: Number(person.value) }; }));
            return h('span', { class: 'ed-sub' }, role, person,
                canEditRepertoire(me) && h('button', {
                    class: 'button small', title: t('After the gig: enter in the repertoire that {name} can play the songs of this setlist', { name: rep.persons.get(sub.personId)?.name ?? '?' }),
                    onclick: () => learnDialog(sub.personId),
                }, t('Can play the songs …')),
                editable && h('button', { class: 'icon', title: t('Remove substitute'), onclick: () => commit(s => { s.substitutes.splice(i, 1); }) }, '×'));
        });
        if (draftSub) {
            // New substitute: not stored until both are chosen.
            const role = roleSelect(draftSub.roleKey, t('Substitute for …'));
            const person = personSelect(draftSub.roleKey, null, draftSub.roleKey ? t('Person …') : '');
            role.addEventListener('change', () => { draftSub.roleKey = role.value; renderPeople(); substitutes.querySelector('.ed-sub.draft select:nth-of-type(2)')?.focus(); });
            person.addEventListener('change', () => {
                if (!person.value) return;
                const add = { personId: Number(person.value), ...parseSubstituteRole(draftSub.roleKey) };
                draftSub = null;
                commit(s => { s.substitutes.push(add); });
            });
            rows.push(h('span', { class: 'ed-sub draft' }, role, person,
                h('button', { class: 'icon', title: t('Cancel'), onclick: () => { draftSub = null; renderPeople(); } }, '×')));
        }
        substitutes.replaceChildren(...[h('span', { class: 'ed-label' }, t('Substitutes:')), ...rows,
            editable && helpers.length > 0 && !draftSub && h('button', {
                class: 'button small', onclick: () => { draftSub = { roleKey: '' }; renderPeople(); substitutes.querySelector('.ed-sub.draft select')?.focus(); },
            }, t('+ Substitute')),
            !helpers.length && h('span', { class: 'hint' }, t('no substitutes in the song database'))].filter(Boolean));
    }

    /** After the gig: sets the songs of the setlist to "Yes" for a substitute in the repertoire. */
    function learnDialog(personId) {
        const name = rep.persons.get(personId)?.name ?? '?';
        const { open, known } = songsToLearn(sl.sections, rep.arrangements, personId);
        const boxes = open.map(s => h('input', { type: 'checkbox', value: s.a.id, checked: !s.reserve }));
        const chosen = () => boxes.filter(b => b.checked).map(b => Number(b.value));
        const submit = h('button', { type: 'submit', class: 'button primary' });
        const error = h('p', { class: 'au-warn', role: 'alert', hidden: true });
        const update = () => {
            const n = chosen().length;
            submit.textContent = tn(n, 'Set {n} song to “Yes”', 'Set {n} songs to “Yes”');
            submit.disabled = !n;
        };
        const title = t('{name} can play these songs', { name });
        const dialog = h('dialog', { class: 'au-dialog', 'aria-label': title }, h('form', {
            onchange: update,
            onsubmit: async e => {
                e.preventDefault();
                const ids = chosen();
                submit.disabled = true;
                error.hidden = true;
                try {
                    await changeRepertoire('/api/songs/bulk', tn(ids.length, '{name} can play {n} song', '{name} can play {n} songs', { name }),
                        { method: 'POST', body: { ids, set: { readiness: { [personId]: 'yes' } } } });
                } catch (err) {
                    error.textContent = err.message;
                    error.hidden = false;
                    submit.disabled = false;
                    return;
                }
                for (const id of ids) rep.arrangements.get(id).readiness[String(personId)] = 'yes';
                dialog.close();
                if (!ctx.alive) return;
                renderDynamic();
                if (!dirty && !saving) setStatus(tn(ids.length, '{name}: {n} song set to “Yes”', '{name}: {n} songs set to “Yes”', { name }), 'ok');
            },
        }, h('h2', {}, title),
        open.length > 0 && h('p', { class: 'hint' }, t('Sets “Substitutes can play the song” to “Yes” in the repertoire. Songs in reserve are not ticked. You can take it back in the repertoire with “Undo”.')),
        known > 0 && h('p', { class: 'hint' }, tn(known, '{n} song is already set to “Yes”.', '{n} songs are already set to “Yes”.')),
        !open.length && !known && h('p', { class: 'hint' }, t('There are no songs in this setlist yet.')),
        open.length > 0 && h('div', { class: 'au-choose' }, open.map((s, i) => h('label', {}, boxes[i], h('span', {}, s.a.title),
            s.reserve && h('span', { class: 'tag' }, t('Reserve')),
            s.readiness && h('span', { class: 'tag ' + (s.readiness === 'no' ? 'bad' : 'warn') }, t('so far: {answer}', { answer: READINESS[s.readiness] }))))),
        error,
        h('div', { class: 'au-buttons' }, open.length > 0 && submit,
            h('button', { type: 'button', class: 'button', onclick: () => dialog.close() }, open.length ? t('Cancel') : t('Close')))));
        dialog.addEventListener('keydown', e => e.stopPropagation()); // not for the setlist behind it
        dialog.addEventListener('close', () => dialog.remove());
        update();
        app.append(dialog);
        dialog.showModal();
    }

    const header = h('details', { class: 'ed-gig', open: true },
        h('summary', {}, t('Gig and line-up')),
        h('div', { class: 'ed-fields' },
            field(t('Date'), inputs.date), field(t('Start'), inputs.start),
            field(t('Venue'), inputs.venue), field(t('Occasion'), inputs.title),
            field(t('Target length'), inputs.target), field(t('Padding %'), inputs.padding)),
        attendance, substitutes);

    // ------------------------------------------------ summary
    const summary = h('div', { class: 'ed-summary' });
    function renderSummary() {
        const totals = analysis.totals;
        const diff = timeline.targetDiffSec;
        summary.replaceChildren(...[
            h('span', { class: 'stat' }, tnx(totals.songs, '{n} song', '{n} songs', { n: h('b', {}, totals.songs) })),
            h('span', { class: 'stat' }, tx('Length {time}', { time: h('b', {}, formatDuration(totals.durationSec)) })),
            sl.paddingPct ? h('span', { class: 'stat' }, tx('with {pct}% {time}', { pct: sl.paddingPct, time: h('b', {}, formatDuration(totals.paddedSec)) })) : null,
            timeline.breakSec ? h('span', { class: 'stat' }, tx('Breaks {time}', { time: h('b', {}, formatDuration(timeline.breakSec)) })) : null,
            timeline.totalSec ? h('span', { class: 'stat', title: t('Sets and encores with padding plus breaks') }, tx('Total with breaks {time}', { time: h('b', {}, formatDuration(timeline.totalSec)) })) : null,
            totals.targetSec ? h('span', { class: 'stat target ' + targetLevel(diff), title: t('Target length including breaks, in brackets the deviation from “Total with breaks”: under 3 min green, up to 10 min yellow, above that red') },
                t('Target incl. breaks {time} ({diff})', { time: formatHours(totals.targetSec), diff: (diff >= 0 ? '+' : '−') + formatDuration(Math.abs(diff)) })) : null,
            timeline.startSec != null && timeline.totalSec ? h('span', { class: 'stat', title: t('Start + songs with padding + breaks') },
                tx('{start} to about {end}', { start: formatClockTime(timeline.startSec), end: h('b', {}, formatClockTime(timeline.startSec + timeline.totalSec)) })) : null,
            h('span', { class: 'stat muted' }, t('Reserve {n} ({time})', { n: totals.reserveSongs, time: formatDuration(padded(totals.reserveSec, sl.paddingPct)) })),
            h('span', { class: 'ed-singers' }, analysis.perSinger.map(p => h('span', {
                class: 'singer-count' + (p.present ? '' : ' absent'), style: { '--c': singerColor(settings, p.name) },
                title: p.present ? t('Songs without reserve') : t('not present'),
            }, `${p.name} ${formatCount(p.count)}`))),
            analysis.warnings ? h('span', { class: 'stat warn' }, tn(analysis.warnings, '⚠ {n} warning', '⚠ {n} warnings'))
                : h('span', { class: 'stat ok' }, t('✓ no duplicates'))].filter(Boolean)); // DOM replaceChildren would print null
    }

    // ------------------------------------------------ sections and entries
    const sectionsBox = h('div', { class: 'ed-sections' });
    let focusAfterRender = null; // {type:'add', section} | {type:'insert'} | {type:'entry', section, index}
    // Open insert field between two rows: {section, index} (new entries go to that index), else null.
    let insertAt = null;
    function openInsert(si, index) {
        insertAt = { section: si, index };
        activeSection = si;
        focusAfterRender = { type: 'insert' };
        renderSections();
        markActive();
    }
    function closeInsert() {
        if (!insertAt) return;
        if (drag) { setTimeout(closeInsert, 200); return; } // redrawing would remove the row being dragged
        insertAt = null;
        renderSections();
    }

    /** Link to the sheet for this cast, with what the keyboarder has to transpose (not shown for 0). */
    function sheetLink(a, cast) {
        const sheet = cast?.sheet || a.sheets?.[0];
        if (!sheet || substitute) return null;
        const n = cast?.sheet ? cast.sheet.transpose : 0;
        const hint = n === 0 ? t('Open the sheet music for the keyboard player') : n == null
            ? t('Transposition unknown: {reason}', { reason: !sheet.key ? t('The key of the sheet music is missing') : !cast.key ? t('The key in the repertoire is missing') : t('Sheet music in {sheet}, played in {key}', { sheet: sheet.key, key: cast.key }) })
            : t('Sheet music in {sheet}, played in {key}: transpose the keyboard by {n}', { sheet: sheet.key, key: cast.key, n: formatTranspose(n) });
        return h('a', { class: 'lyrics-link t-sheets', href: `#/sheets/${sheet.id}`, title: hint, onclick: () => save() },
            n === 0 ? t('Sheet music') : t('Sheet music {n}', { n: formatTranspose(n) }));
    }

    function entryRow(sec, si, e, ei, info) {
        const a = rep.arrangements.get(e.arrangementId);
        const cast = info.cast;
        const row = h('div', {
            class: 'entry' + (info.reserve ? ' reserve' : '') + (info.transitions.some(t => t.state === 'ok') || info.linkedFrom ? ' linked' : '') + (a && !isSong(a) ? ' filler' : '') + (sec.kind === 'excluded' ? ' excluded' : ''),
            tabindex: editable ? 0 : null, 'data-s': si, 'data-i': ei,
        });
        if (!a) {
            row.append(h('span', { class: 'title' }, t('Unknown song (deleted?)')),
                editable && h('button', { class: 'icon', onclick: () => removeEntry(si, ei) }, '×'));
            return row;
        }
        const nr = analysisNumber(si, ei);
        let singerEl;
        if (editable && a.casts.length > 1) {
            singerEl = h('select', { class: 'cast', title: t('Singers##cast'), style: singerStyle(info.label) },
                h('option', { value: '' }, t('Auto: {singer}', { singer: castLabel(chooseCast(a, null, new Set(sl.present)), rep.persons) })),
                a.casts.map(c => h('option', { value: c.id }, `${c.priority}. ${castLabel(c, rep.persons)}`)));
            singerEl.value = e.castId ?? '';
            singerEl.addEventListener('change', () => commit(s => {
                s.sections[si].entries[ei].castId = singerEl.value ? Number(singerEl.value) : null;
            }));
        } else {
            singerEl = h('span', { class: 'singer' + (info.noSinger ? ' bad' : ''), style: info.noSinger ? {} : singerStyle(info.label) }, info.label);
        }
        const guitarBg = cast ? guitarColor(settings, cast.guitar) : null;
        const warn = [];
        const lyrics = lyricsFor(a, cast);
        if (lyrics.open) warn.push(h('span', { class: 'tag warn', title: t('This song has several lyrics. Choose in the repertoire which one these singers use; until then it is “{title}”.', { title: lyrics.title }) }, t('Choose lyrics')));
        if (info.noSinger) warn.push(h('span', { class: 'tag bad' }, t('no singer present')));
        if (info.duplicate) warn.push(h('span', { class: 'tag bad' }, t('duplicate')));
        for (const link of info.transitions) {
            if (link.state === 'ok') warn.push(h('span', { class: 'tag ok', title: t('fixed transition') }, `→ ${link.title}`));
            else warn.push(h('span', { class: 'tag warn' }, link.state === 'broken' ? t('Transition to “{title}” broken', { title: link.title }) : t('Transition: “{title}” is missing', { title: link.title }) + ' ',
                editable && link.state === 'missing' && h('button', { class: 'link', onclick: () => commit(s => {
                    s.sections[si].entries.splice(ei + 1, 0, { arrangementId: link.to, castId: null, isReserve: e.isReserve, note: '' });
                }) }, t('insert'))));
        }
        if (info.solosWarning) warn.push(h('span', { class: 'tag bad', title: t('Solos / info') }, a.solos));
        else if (info.acoustic) warn.push(h('span', { class: 'tag info', title: t('Acoustic guitar needed (Solos / info: {info})', { info: a.solos }) }, t('Acoustic')));
        for (const sub of info.substitutes) warn.push(h('span', { class: 'tag ' + (sub.readiness === 'no' ? 'bad' : 'warn') }, `${sub.name}: ${sub.text}`));

        row.append(
            editable ? h('span', { class: 'handle', title: t('Drag to move'), onpointerdown: ev => startDrag(ev, { type: 'entry', section: si, index: ei }) }, '⠿') : h('span'),
            editable ? h('input', { type: 'checkbox', class: 'ed-box', tabindex: -1, title: t('Select to move several songs together'), 'aria-label': t('Select {title}', { title: a.title }) }) : h('span', { class: 'ed-box' }),
            h('span', { class: 'nr' }, nr),
            h('span', { class: 'title' }, h('span', { class: 'name' }, shownTitle(a, cast)), a.artist && h('span', { class: 'artist' }, a.artist), duetTag(cast),
                lyrics.id && !substitute ? h('a', { class: 'lyrics-link t-lyrics', href: `#/lyrics/${lyrics.id}`, title: t('Open lyrics “{title}”', { title: lyrics.title }), onclick: () => save() }, t('Lyrics')) : null,
                sheetLink(a, cast),
                warn.length ? h('span', { class: 'tags' }, warn) : null),
            h('span', { class: 'who' }, singerEl),
            h('span', { class: 'pitch', title: t('Pitch') }, cast?.pitch || ''),
            h('span', { class: 'guitar', title: t('Guitar tuning'), style: guitarBg ? { background: guitarBg, color: '#000' } : {} }, cast?.guitar || ''),
            h('span', { class: 'dur' }, a.durationSec ? formatDuration(a.durationSec) : ''),
            h('span', { class: 'year', title: t('Release year') }, a.year || ''),
            editable && sec.kind !== 'reserve' && sec.kind !== 'excluded'
                ? h('button', { class: 'res' + (e.isReserve ? ' on' : ''), title: t('Reserve (R)'), 'aria-pressed': String(!!e.isReserve), onclick: () => toggleReserve(si, ei) }, 'R')
                : h('span', { class: 'res-placeholder' }, e.isReserve ? 'R' : ''),
            editable ? h('button', { class: 'icon', title: t('Remove (Del)'), onclick: () => removeEntry(si, ei) }, '×') : h('span'));

        if (editable) {
            row.addEventListener('focus', () => { activeSection = si; markActive(); });
            row.addEventListener('keydown', ev => {
                if (ev.target !== row) return;
                if (ev.altKey && (ev.key === 'ArrowUp' || ev.key === 'ArrowDown')) {
                    ev.preventDefault();
                    keyMove(si, ei, ev.key === 'ArrowUp' ? -1 : 1);
                } else if (ev.key === 'ArrowUp' || ev.key === 'ArrowDown') {
                    ev.preventDefault();
                    const rows = [...sectionsBox.querySelectorAll('.entry')];
                    const next = rows[rows.indexOf(row) + (ev.key === 'ArrowUp' ? -1 : 1)];
                    if (!next) return;
                    next.focus();
                    if (ev.shiftKey) {
                        if (!selection.size) anchor = e;
                        pickEntry(rowEntry(next), { range: true });
                    }
                } else if (ev.key === ' ') {
                    ev.preventDefault();
                    pickEntry(e, { toggle: true });
                } else if (ev.key === 'Delete' || ev.key === 'Backspace') {
                    ev.preventDefault();
                    focusAfterRender = { type: 'entry', section: si, index: ei };
                    removeEntries(blockOf(si, ei));
                } else if ((ev.key === 'Insert' || ev.key === '+' || ev.key === 'Enter') && !ev.ctrlKey && !ev.metaKey) {
                    // Insert below this row (Shift: above).
                    ev.preventDefault();
                    openInsert(si, ev.shiftKey ? ei : ei + 1);
                } else if (ev.key.toLowerCase() === 'r' && !ev.ctrlKey && !ev.metaKey) {
                    ev.preventDefault();
                    focusAfterRender = { type: 'entry', section: si, index: ei };
                    reserveEntries(blockOf(si, ei));
                }
            });
        }
        return row;
    }

    // Running number over sets and encore, like the printed setlist; fillers get none.
    let numbers = new Map();
    function computeNumbers() {
        numbers = new Map();
        let n = 0;
        sl.sections.forEach((sec, si) => sec.entries.forEach((e, ei) => {
            const a = rep.arrangements.get(e.arrangementId);
            if ((sec.kind === 'set' || sec.kind === 'encore') && isSong(a)) numbers.set(si + ':' + ei, ++n);
        }));
    }
    const analysisNumber = (si, ei) => numbers.get(si + ':' + ei) ?? '';

    function removeEntry(si, ei) { commit(s => { s.sections[si].entries.splice(ei, 1); }); }
    function toggleReserve(si, ei) { commit(s => { const e = s.sections[si].entries[ei]; e.isReserve = !e.isReserve; }); }

    // ------------------------------------------------ selection: several songs, moved as a block
    // A click anywhere on a row does exactly what a click on its checkbox does: it adds the
    // song to the selection or takes it out. Shift adds the range from the last clicked row.
    // The set holds the entry objects, so it survives inserts and moves.
    const allEntries = () => sl.sections.flatMap(s => s.entries);
    const entryAt = p => sl.sections[p.section]?.entries[p.index];
    const selectedPositions = () => sl.sections.flatMap((s, si) => s.entries.flatMap((e, ei) => selection.has(e) ? [{ section: si, index: ei }] : []));
    /** What an action on a row applies to: the whole selection if the row belongs to it, otherwise only the row. */
    const blockOf = (si, ei) => selection.has(entryAt({ section: si, index: ei })) ? selectedPositions() : [{ section: si, index: ei }];

    function setSelection(next, nextAnchor = anchor) {
        selection = next;
        anchor = nextAnchor;
        markSelection();
    }
    function clearSelection() { setSelection(new Set(), null); }
    function pickEntry(entry, options) {
        const r = clickSelection(selection, anchor, entry, allEntries(), options);
        setSelection(r.selection, r.anchor);
    }

    // Shows the selection without rebuilding the rows.
    function markSelection() {
        const existing = new Set(allEntries());
        selection = new Set([...selection].filter(e => existing.has(e)));
        sectionsBox.querySelectorAll('.entry').forEach(row => {
            const on = selection.has(entryAt({ section: Number(row.dataset.s), index: Number(row.dataset.i) }));
            row.classList.toggle('selected', on);
            const box = row.querySelector('.ed-box');
            if (box) box.checked = on;
        });
        selBar.hidden = !selection.size;
        if (selBar.hidden) return;
        const positions = selectedPositions();
        selCount.textContent = t('{n} selected', { n: selection.size });
        selUp.disabled = !stepTarget(sl.sections, positions, -1);
        selDown.disabled = !stepTarget(sl.sections, positions, 1);
        const marks = positions.filter(canReserve).map(entryAt);
        const allReserve = marks.length > 0 && marks.every(e => e.isReserve);
        selReserve.disabled = !marks.length;
        selReserve.classList.toggle('on', allReserve);
        selReserve.setAttribute('aria-pressed', String(allReserve));
        selTo.replaceChildren(h('option', { value: '' }, t('Move to …')),
            ...sl.sections.map((s, si) => h('option', { value: si }, t('To the end of {section}', { section: sectionText(s.name) }))));
    }

    /** Moves the entries at positions as a block; a moved selection stays selected. Returns the result, null if nothing changes. */
    function moveBlock(positions, to, focusEntry = null) {
        const r = to && moveEntries(sl.sections, positions, to);
        if (!r?.changed) return null;
        const old = positions.map(entryAt);
        if (focusEntry) focusAfterRender = { type: 'entry', section: r.section, index: r.index + old.indexOf(focusEntry) };
        activeSection = r.section;
        commit(s => {
            s.sections = r.sections;
            // The move may replace an entry object (skipChange), so selection and anchor follow the block.
            const follow = e => old.includes(e) ? r.moved[old.indexOf(e)] : e;
            selection = new Set([...selection].map(follow));
            anchor = follow(anchor);
        });
        return r;
    }
    function keyMove(si, ei, dir) {
        const positions = blockOf(si, ei);
        moveBlock(positions, stepTarget(sl.sections, positions, dir), sl.sections[si].entries[ei]);
    }
    function barMove(to) {
        const r = moveBlock(selectedPositions(), to);
        if (r) sectionsBox.querySelector(`.entry[data-s="${r.section}"][data-i="${r.index}"]`)?.scrollIntoView({ block: 'nearest' });
    }

    function removeEntries(positions) {
        const gone = new Set(positions.map(entryAt));
        commit(s => { s.sections.forEach(sec => { sec.entries = sec.entries.filter(e => !gone.has(e)); }); });
    }
    // Songs in a reserve block or in "Heute nicht" have no reserve mark of their own (no R button either).
    const canReserve = p => !['reserve', 'excluded'].includes(sl.sections[p.section].kind);
    function reserveEntries(positions) {
        const entries = positions.filter(canReserve).map(entryAt);
        if (!entries.length) return;
        const on = !entries.every(e => e.isReserve);
        commit(() => entries.forEach(e => { e.isReserve = on; }));
    }

    // The whole row can be dragged, not only the handle. Mouse: press and move.
    // Touch: a swipe scrolls, so a long press comes first; lifting the finger without moving is an ordinary tap.
    const NOT_DRAGGABLE = 'a, button, select, input, .handle';
    let press = null; // {x, y, entry, timer, row, held}
    let suppressClick = false, lastPointer = 'mouse';
    const cancelPress = () => { clearTimeout(press?.timer); press?.row?.classList.remove('held'); press = null; };
    // Moves and releases are watched on the whole page: a fast mouse has left the list before the drag starts.
    const onPage = (type, fn) => {
        document.addEventListener(type, fn);
        ctx.cleanups.push(() => document.removeEventListener(type, fn));
    };
    const movedBy = (ev, px) => Math.hypot(ev.clientX - press.x, ev.clientY - press.y) > px;
    const rowEntry = row => entryAt({ section: Number(row.dataset.s), index: Number(row.dataset.i) });
    if (editable) {
        sectionsBox.addEventListener('click', ev => {
            const suppressed = suppressClick;
            suppressClick = false;
            const row = ev.target.closest('.entry');
            if (suppressed || !row || ev.target.closest('a, button, select')) return;
            const entry = rowEntry(row);
            pickEntry(entry, { toggle: true, range: ev.shiftKey });
            row.focus({ preventScroll: true }); // also after a click on the checkbox, for the keys
        });
        sectionsBox.addEventListener('pointerdown', ev => {
            lastPointer = ev.pointerType;
            suppressClick = false;
            cancelPress();
            const row = ev.target.closest('.entry');
            if (!row || ev.target.closest(NOT_DRAGGABLE) || (ev.pointerType === 'mouse' && ev.button !== 0)) return;
            const entry = rowEntry(row);
            press = { x: ev.clientX, y: ev.clientY, entry, held: false };
            if (ev.pointerType === 'mouse') return;
            press.timer = setTimeout(() => {
                press.held = true;
                press.row = row;
                row.classList.add('held');
                suppressClick = true;
                navigator.vibrate?.(25);
            }, LONG_PRESS_MS);
        });
        onPage('pointermove', ev => {
            if (!press) return;
            if (ev.pointerType === 'mouse' ? !(ev.buttons & 1) : !press.held && movedBy(ev, 10)) { cancelPress(); return; }
            if ((ev.pointerType !== 'mouse' && !press.held) || !movedBy(ev, 5)) return;
            const { entry } = press;
            cancelPress();
            // Look the row up again: the list may have been redrawn since the press.
            const row = [...sectionsBox.querySelectorAll('.entry')].find(el => rowEntry(el) === entry);
            if (!row) return;
            startDrag(ev, { type: 'entry', section: Number(row.dataset.s), index: Number(row.dataset.i) }, row);
        });
        onPage('pointerup', () => {
            if (press?.held) pickEntry(press.entry, { toggle: true });
            cancelPress();
        });
        onPage('pointercancel', cancelPress);
        // Once a long press has taken hold, the finger moves songs instead of scrolling the page.
        sectionsBox.addEventListener('touchmove', ev => { if ((press?.held || drag) && ev.cancelable) ev.preventDefault(); }, { passive: false });
        // After a long press the browser would open its context menu instead.
        sectionsBox.addEventListener('contextmenu', ev => {
            if (lastPointer !== 'mouse' && ev.target.closest('.entry') && !ev.target.closest('a')) ev.preventDefault();
        });
        ctx.cleanups.push(cancelPress);
    }

    const selCount = h('b', { 'aria-live': 'polite' });
    const selUp = h('button', { type: 'button', class: 'button small', title: t('Move selection up (Alt+↑)'), onclick: () => barMove(stepTarget(sl.sections, selectedPositions(), -1)) }, t('↑ Up'));
    const selDown = h('button', { type: 'button', class: 'button small', title: t('Move selection down (Alt+↓)'), onclick: () => barMove(stepTarget(sl.sections, selectedPositions(), 1)) }, t('↓ Down'));
    const selTo = h('select', { 'aria-label': t('Move selection to a section') });
    selTo.addEventListener('change', () => {
        if (selTo.value === '') return;
        const section = Number(selTo.value);
        selTo.value = '';
        barMove({ section, index: sl.sections[section].entries.length });
    });
    const selReserve = h('button', { type: 'button', class: 'button small', title: t('Mark the selected songs as reserve or remove the mark (R)'), onclick: () => reserveEntries(selectedPositions()) }, t('Reserve'));
    const selBar = h('div', { class: 'ed-selbar', role: 'toolbar', 'aria-label': t('Selected songs'), hidden: true },
        selCount, selUp, selDown, selTo,
        selReserve,
        h('button', { type: 'button', class: 'button small danger', title: t('Remove the selected songs from the setlist (Del)'), onclick: () => removeEntries(selectedPositions()) }, t('Remove')),
        h('button', { type: 'button', class: 'button small', title: t('Clear selection (Esc)'), onclick: clearSelection }, t('Clear selection')));

    // From the song list: into the open insert gap if there is one, else at the end of the marked section.
    function libAdd(arrangementId) {
        if (insertAt) {
            const at = insertAt.index++;
            focusAfterRender = { type: 'insert' };
            addSong(insertAt.section, arrangementId, at);
        } else addSong(activeSection, arrangementId);
    }

    function addSong(si, arrangementId, index) {
        activeSection = si;
        commit(s => {
            const list = s.sections[si].entries;
            list.splice(index ?? list.length, 0, { arrangementId, castId: null, isReserve: false, note: '' });
        });
    }

    function addInput(si, insert = false) {
        const input = h('input', {
            type: 'text', class: 'ed-add' + (insert ? ' ed-insert' : ''), 'data-s': insert ? null : si, autocomplete: 'off', spellcheck: 'false',
            placeholder: insert ? t('Insert here: song or “!” comment … (Enter inserts, Esc closes)') : t('Type a song … (Enter adds it)'),
            'aria-label': insert ? t('Insert a song here') : t('Add a song'), role: 'combobox', 'aria-expanded': 'false',
        });
        const box = h('ul', { class: 'ed-suggest', role: 'listbox', hidden: true });
        let items = [], selected = 0;
        const present = new Set(sl.present);
        const used = new Set(sl.sections.filter(s => s.kind !== 'excluded').flatMap(s => s.entries.map(e => e.arrangementId)));
        function draw() {
            box.replaceChildren(...items.map((a, i) => {
                const cast = chooseCast(a, null, present), label = castLabel(cast, rep.persons);
                return h('li', {
                    class: 'sugg' + (i === selected ? ' sel' : '') + (used.has(a.id) ? ' used' : ''), role: 'option',
                    onpointerdown: ev => { ev.preventDefault(); pick(i); },
                },
                    h('span', {}, h('span', { class: 'name' }, shownTitle(a, cast)), ' ', duetTag(cast)), h('span', { class: 'artist' }, a.artist),
                    h('span', { class: 'singer sc', style: { '--c': isMultiVoice(label) ? null : singerColor(settings, label) } }, label),
                    h('span', { class: 'dur' }, a.durationSec ? formatDuration(a.durationSec) : ''),
                    used.has(a.id) ? h('span', { class: 'tag warn' }, t('already in')) : null);
            }));
            box.hidden = !items.length;
            input.setAttribute('aria-expanded', String(!box.hidden));
        }
        function pick(i) {
            const a = items[i];
            if (!a) return;
            if (insert && insertAt) {
                // Stay in the gap: the next song goes below the one just inserted.
                const at = insertAt.index++;
                focusAfterRender = { type: 'insert' };
                addSong(si, a.id, at);
                return;
            }
            focusAfterRender = { type: 'add', section: si };
            addSong(si, a.id);
        }
        input.addEventListener('input', () => {
            items = input.value.trim() ? searchSongs(rep, input.value, { limit: 10 }) : [];
            selected = 0;
            draw();
        });
        input.addEventListener('keydown', ev => {
            if (ev.key === 'ArrowDown' && items.length) { ev.preventDefault(); selected = (selected + 1) % items.length; draw(); }
            else if (ev.key === 'ArrowUp' && items.length) { ev.preventDefault(); selected = (selected - 1 + items.length) % items.length; draw(); }
            else if (ev.key === 'Enter') { ev.preventDefault(); pick(selected); }
            else if (ev.key === 'Escape') {
                if (insert && !input.value) { ev.preventDefault(); closeInsert(); return; }
                input.value = ''; items = []; draw();
            }
        });
        if (insert) input.addEventListener('blur', () => setTimeout(() => {
            // Leaving an empty insert field closes it (not while a suggestion is being clicked).
            if (!input.value && insertAt && document.activeElement !== input && input.isConnected) closeInsert();
        }, 200));
        input.addEventListener('focus', () => { activeSection = si; markActive(); });
        input.addEventListener('blur', () => setTimeout(() => { box.hidden = true; }, 150));
        return h('div', { class: 'ed-addrow' }, input, box);
    }

    function sectionHeader(sec, si) {
        const info = analysis.sections[si];
        const counted = sec.kind === 'set' || sec.kind === 'encore';
        const time = timeline.sections[si];
        const clock = off => timeline.startSec != null ? formatClockTime(timeline.startSec + off) : null;
        const meta = counted
            ? [tn(info.songs, '{n} song', '{n} songs'), formatDuration(padded(info.durationSec, sl.paddingPct)),
                clock(0) != null && `${clock(time.startSec)}–${clock(time.endSec)}`].filter(Boolean).join(' · ')
            : tn(sec.entries.length, '{n} entry', '{n} entries');
        if (!editable) return h('div', { class: 'sec-head' }, h('h3', {}, sectionText(sec.name)), h('span', { class: 'meta' }, meta));

        const name = h('input', { type: 'text', class: 'sec-name', value: sectionText(sec.name), maxlength: 60, 'aria-label': t('Name of the section') });
        name.addEventListener('change', () => commit(s => { s.sections[si].name = sectionData(name.value.trim()) || s.sections[si].name; }));
        const kind = h('select', { class: 'sec-kind', 'aria-label': t('Type') }, Object.entries(SECTION_KINDS).map(([v, t]) => h('option', { value: v }, t)));
        kind.value = sec.kind;
        kind.addEventListener('change', () => commit(s => {
            // A default name follows the new kind ("Set 3" -> "Zugabe"), a typed name stays.
            s.sections[si].kind = kind.value;
            tidySections(s.sections);
        }));
        return h('div', { class: 'sec-head' }, name, kind, h('span', { class: 'meta' }, meta),
            h('span', { class: 'sec-tools' },
                h('button', { class: 'icon', title: t('Move section up'), disabled: si === 0 || (sec.kind === 'excluded' && sl.sections[si - 1].kind !== 'excluded'), onclick: () => commit(s => { s.sections.splice(si - 1, 0, ...s.sections.splice(si, 1)); tidySections(s.sections); }) }, '↑'),
                h('button', { class: 'icon', title: t('Move section down'), disabled: si === sl.sections.length - 1 || (sec.kind !== 'excluded' && sl.sections[si + 1].kind === 'excluded'), onclick: () => commit(s => { s.sections.splice(si + 1, 0, ...s.sections.splice(si, 1)); tidySections(s.sections); }) }, '↓'),
                h('button', {
                    class: 'icon', title: sec.entries.length ? t('Only empty sections can be deleted') : t('Delete section'),
                    disabled: sec.entries.length > 0 || sl.sections.length === 1,
                    onclick: () => commit(s => { s.sections.splice(si, 1); tidySections(s.sections); activeSection = Math.min(activeSection, s.sections.length - 1); }),
                }, '×')));
    }

    /** Adds an empty section after section si (-1 = as first section) and puts the cursor into it. */
    function addSectionAfter(si) {
        insertAt = null; // an open insert field would point to the wrong section now
        commit(s => {
            activeSection = insertSectionAfter(s.sections, si);
            focusAfterRender = { type: 'add', section: activeSection };
        });
    }

    // Break after the set, at its end (replaces the old "!Pause" comment at the end of a set).
    // Foot of a section: "+ Set" for every block except "Heute nicht", the break only after sets and encores.
    function sectionBreak(sec, si) {
        if (sec.kind === 'excluded') return null;
        const played = sec.kind === 'set' || sec.kind === 'encore';
        const time = timeline.sections[si];
        const clock = off => timeline.startSec != null ? formatClockTime(timeline.startSec + off) : null;
        let breakEl = null;
        const until = played && time.breakSec && clock(0) != null ? t(' until {time}', { time: clock(time.breakEndSec) }) : '';
        if (!played) { /* no break after a reserve block, it has no timeline entry */ } else if (editable) {
            const min = h('input', { type: 'number', class: 'sec-break', min: 0, max: 240, step: 5, value: Math.round(time.breakSec / 60) || '', placeholder: '0', 'aria-label': t('Break after {section} in minutes', { section: sectionText(sec.name) }) });
            min.addEventListener('change', () => commit(s => { s.sections[si].breakAfterSec = Math.max(0, Math.min(240, Math.round(Number(min.value) || 0))) * 60; }));
            breakEl = h('label', { class: 'sec-breaklabel', title: t('Break after this set: counts for the clock times and the ETA on stage') }, tx('Break afterwards {min} min', { min }), until);
        } else if (time.breakSec) {
            breakEl = h('span', { class: 'meta' }, t('Break {min} min', { min: Math.round(time.breakSec / 60) }) + until);
        }
        // "+ Set" at the end of every block ("+ Zugabe" after an encore): adds the next block right here.
        const kindName = SECTION_KINDS[nextSectionKind(sl.sections, si)];
        const add = editable && h('button', {
            type: 'button', class: 'button small sec-add', title: t('Insert a new section ({kind}) right after {section}', { kind: kindName, section: sectionText(sec.name) }),
            onclick: () => addSectionAfter(si),
        }, `+ ${kindName}`);
        return (add || breakEl) && h('div', { class: 'sec-foot' }, add, breakEl);
    }

    // Computed guitar change before a song (not stored, counts 60 s): shown like a filler, without controls.
    // Can be switched off per song (crossed out, not counted) and back on.
    function autoChangeRow(si, ei, info) {
        if (!info?.changeBefore) return null;
        const off = info.changeSkipped;
        const toggle = editable && h('button', {
            type: 'button', class: off ? 'link' : 'icon', title: off ? t('Include again') : t('Skip this change'),
            onclick: () => commit(s => { const e = s.sections[si].entries[ei]; if (off) delete e.skipChange; else e.skipChange = true; }),
        }, off ? t('include again') : '×');
        return h('div', {
            class: 'auto-change' + (off ? ' off' : ''),
            title: off ? t('Automatic change skipped: does not count towards the length and appears neither in print nor on stage.')
                : t('Automatic: the guitar changes (column Gtr or acoustic). Counts 1:00 towards the length.'),
        },
            h('span', { class: 'ac-title' }, GUITAR_CHANGE_TITLE[info.changeBefore]), h('span', { class: 'tag' }, off ? t('skipped') : t('automatic')),
            off ? null : h('span', { class: 'dur' }, formatDuration(GUITAR_CHANGE_SEC)), toggle || null);
    }

    function renderSections() {
        computeNumbers();
        const hasPlayed = sl.sections.some(s => s.kind === 'set' || s.kind === 'encore');
        sectionsBox.replaceChildren(
            // Above the first section; without any set the button below the list does the same.
            editable && hasPlayed ? h('div', { class: 'ed-addfirst' }, h('button', {
                type: 'button', class: 'button small', title: t('Insert a new set before {section}', { section: sectionText(sl.sections[0].name) }), onclick: () => addSectionAfter(-1),
            }, t('+ Set before'))) : '',
            ...sl.sections.map((sec, si) => h('section', {
            class: `ed-section kind-${sec.kind}` + (si === activeSection ? ' active' : ''), 'data-s': si,
            onpointerdown: () => { if (activeSection !== si) { activeSection = si; markActive(); } },
        },
            sectionHeader(sec, si),
            h('div', { class: 'entries' }, sec.entries.flatMap((e, ei) => [
                editable && insertAt?.section === si && insertAt.index === ei ? addInput(si, true)
                    : editable && h('button', { type: 'button', class: 'ins-gap', tabindex: -1, title: t('Insert here'), 'aria-label': t('Insert here'), onclick: () => openInsert(si, ei) }, '+'),
                autoChangeRow(si, ei, analysis.sections[si].entries[ei]),
                entryRow(sec, si, e, ei, analysis.sections[si].entries[ei]),
            ]), editable && insertAt?.section === si && insertAt.index >= sec.entries.length ? addInput(si, true) : null),
            editable && addInput(si),
            sectionBreak(sec, si))),
            editable ? h('div', { class: 'ed-addsection' },
                // Only needed when no set or encore is left: otherwise "+ Set" sits at the end of each set.
                !hasPlayed && h('button', {
                    class: 'button small', onclick: () => addSectionAfter(-1),
                }, t('+ Set')),
                !sl.sections.some(s => s.kind === 'reserve') && h('button', {
                    class: 'button small', onclick: () => commit(s => {
                        const at = s.sections.findIndex(x => x.kind === 'excluded');
                        s.sections.splice(at < 0 ? s.sections.length : at, 0, { kind: 'reserve', name: 'Reserve', entries: [] });
                    }),
                }, t('+ Reserve block')),
                h('span', { class: 'hint' }, t('Keyboard: ↑/↓ move the focus, Enter/Ins = insert below, space or Shift+↑/↓ = select, Ctrl+A = select all, Alt+↑/↓ move the song, R = reserve, Del = remove, Ctrl+Z = undo, Ctrl+Y = redo'))) : '');
        markSelection();
        if (focusAfterRender) {
            const f = focusAfterRender;
            focusAfterRender = null;
            if (f.type === 'insert') sectionsBox.querySelector('.ed-insert')?.focus();
            else if (f.type === 'add') sectionsBox.querySelector(`.ed-add[data-s="${f.section}"]`)?.focus();
            else {
                const rows = sectionsBox.querySelectorAll(`.entry[data-s="${f.section}"]`);
                const row = rows[Math.min(f.index, rows.length - 1)];
                (row || sectionsBox.querySelector(`.ed-add[data-s="${f.section}"]`))?.focus();
            }
        }
    }

    function markActive() {
        sectionsBox.querySelectorAll('.ed-section').forEach(el => el.classList.toggle('active', Number(el.dataset.s) === activeSection));
        libTarget.textContent = sectionText(sl.sections[activeSection]?.name);
    }

    // ------------------------------------------------ song list (library)
    const libSearch = h('input', { type: 'search', placeholder: t('Search: title, artist … (! for comments)'), 'aria-label': t('Filter the song list') });
    const libGenre = h('select', { 'aria-label': t('Genre') }, h('option', { value: '' }, t('All genres')), rep.genres.map(g => h('option', { value: g }, g)));
    libGenre.value = sl.genreFilter || '';
    const libSinger = h('select', { 'aria-label': t('Singer') }, h('option', { value: '' }, t('All singers')), members.map(p => h('option', { value: p.id }, p.name)));
    const libUnused = h('input', { type: 'checkbox' });
    const libFitting = h('input', { type: 'checkbox' });
    const libSubs = h('input', { type: 'checkbox' });
    const libAcoustic = h('input', { type: 'checkbox' });
    const libList = h('ul', { class: 'lib-list' });
    const libTarget = h('b');
    const libCount = h('span', { class: 'hint' });
    [libSearch].forEach(el => el.addEventListener('input', renderLibrary));
    [libSinger, libUnused, libFitting, libSubs, libAcoustic].forEach(el => el.addEventListener('change', renderLibrary));
    libGenre.addEventListener('change', () => {
        renderLibrary();
        if (editable) commit(s => { s.genreFilter = libGenre.value; }, { render: false });
    });

    function renderLibrary() {
        const present = new Set(sl.present);
        const used = new Set(sl.sections.filter(s => s.kind !== 'excluded').flatMap(s => s.entries.map(e => e.arrangementId)));
        let items = searchSongs(rep, libSearch.value, { genre: libGenre.value, singer: Number(libSinger.value) || 0, limit: 0 });
        if (libUnused.checked) items = items.filter(a => !used.has(a.id) || !isSong(a));
        if (libFitting.checked) items = items.filter(a => !isSong(a) || chooseCast(a, null, present));
        // Only songs every substitute of this gig can play (no "Nein", "Teilweise" or "Mit Vorbereitung").
        if (libSubs.checked) items = items.filter(a => !substituteIssues(a, sl.substitutes, rep.persons).length);
        if (libAcoustic.checked) items = items.filter(a => !isSong(a) || a.acousticOk);
        libCount.textContent = tn(items.length, '{n} entry', '{n} entries');
        libList.replaceChildren(...items.map(a => {
            const cast = chooseCast(a, null, present);
            const label = castLabel(cast, rep.persons);
            return h('li', {
                'data-id': a.id,
                class: 'lib-item' + (used.has(a.id) && isSong(a) ? ' used' : '') + (isSong(a) ? '' : ' filler'),
                ondblclick: () => editable && libAdd(a.id),
            },
                editable ? h('span', { class: 'handle', title: t('Drag into the setlist'), onpointerdown: ev => startDrag(ev, { type: 'library', arrangementId: a.id }) }, '⠿') : h('span'),
                h('span', { class: 'title' }, h('span', {}, h('span', { class: 'name' }, shownTitle(a, cast)), ' ', duetTag(cast)), h('span', { class: 'artist' }, [a.artist, a.genre].filter(Boolean).join(' · '))),
                h('span', { class: 'singer sc' + (isSong(a) && !cast ? ' bad' : ''), style: { '--c': isMultiVoice(label) ? null : singerColor(settings, label) } }, label),
                h('span', { class: 'dur' }, a.durationSec ? formatDuration(a.durationSec) : ''),
                editable && h('button', { class: 'icon add', title: t('Add to the marked section (or at the open insert field)'), onpointerdown: ev => { if (insertAt) ev.preventDefault(); }, onclick: () => libAdd(a.id) }, '+'));
        }));
    }

    const library = h('aside', { class: 'ed-lib' },
        h('div', { class: 'lib-head' },
            h('h2', {}, t('Song list')),
            h('button', { class: 'button small lib-close', title: t('Hide the song list'), onclick: () => { showLibrary(false); libToggle.focus(); } }, t('Hide'))),
        libSearch,
        h('div', { class: 'lib-filters' }, libGenre, libSinger),
        h('div', { class: 'lib-filters' },
            h('label', { class: 'check' }, libUnused, t('unplanned only')),
            h('label', { class: 'check' }, libFitting, t('only with singers who are present')),
            h('label', { class: 'check', title: t('Hides songs for which a substitute of this gig has “No”, “Partly” or “With preparation”') }, libSubs, t('only what the substitutes can play')),
            h('label', { class: 'check', title: t('Only songs marked as suitable for acoustic sets in the repertoire (column “Ac.”)') }, libAcoustic, t('only suitable for acoustic'))),
        editable && h('div', { class: 'hint' }, tx('+ adds to {section}, or drag into the setlist (touch: by ⠿).', { section: libTarget }), ' ', libCount),
        libList);

    // Wide screens: column on the right, shown or hidden as last chosen on this device.
    // Narrow screens: overlay that always starts closed (body.lib-open).
    const narrow = matchMedia('(max-width: 900px)');
    const libToggle = h('button', { class: 'button small lib-toggle', onclick: () => showLibrary(!libraryShown()) }, t('Song list'));
    let libHidden = substitute;
    if (!substitute) try { libHidden = (localStorage.getItem(LIB_HIDDEN_KEY) ?? localStorage.getItem(FORMER_LIB_HIDDEN_KEY)) === '1'; } catch { /* private mode */ }

    function libraryShown() {
        return narrow.matches ? document.body.classList.contains('lib-open') : !libHidden;
    }

    function showLibrary(show) {
        if (narrow.matches) document.body.classList.toggle('lib-open', show);
        else {
            libHidden = !show;
            try { localStorage.setItem(LIB_HIDDEN_KEY, libHidden ? '1' : '0'); } catch { /* private mode */ }
        }
        updateLibrary();
    }

    function updateLibrary() {
        const shown = libraryShown();
        app.querySelector('.editor')?.classList.toggle('lib-hidden', libHidden);
        libToggle.setAttribute('aria-pressed', String(shown));
        libToggle.title = shown ? t('Hide the song list') : t('Show the song list');
    }
    narrow.addEventListener('change', updateLibrary);
    ctx.cleanups.push(() => narrow.removeEventListener('change', updateLibrary));

    // ------------------------------------------------ drag and drop (mouse and touch)
    let drag = null;
    // handle: the element that was pressed (drag handle or whole row).
    function startDrag(ev, source, handle = ev.currentTarget) {
        if (ev.type === 'pointerdown' && ev.button !== 0 && ev.pointerType === 'mouse') return;
        ev.preventDefault();
        const origin = handle.closest('.entry, .lib-item');
        // A selected song takes the whole selection along, any other one moves alone and leaves the selection as it is.
        const positions = source.type === 'entry' ? blockOf(source.section, source.index) : [];
        const origins = positions.length > 1 ? [...sectionsBox.querySelectorAll('.entry.selected')] : [origin];
        const a = rep.arrangements.get(source.type === 'entry' ? sl.sections[source.section].entries[source.index].arrangementId : source.arrangementId);
        const ghost = h('div', { class: 'drag-ghost' }, positions.length > 1 ? tn(positions.length, '{n} song', '{n} songs') : a?.title ?? '');
        document.body.append(ghost);
        origins.forEach(el => el.classList.add('dragging'));
        document.body.classList.add('is-dragging');
        drag = { source, positions, ghost, origins, target: null, marker: null, x: ev.clientX, y: ev.clientY, raf: 0 };
        handle.setPointerCapture?.(ev.pointerId);
        const move = e => { drag.x = e.clientX; drag.y = e.clientY; updateDrag(); };
        const end = e => {
            handle.removeEventListener('pointermove', move);
            handle.removeEventListener('pointerup', end);
            handle.removeEventListener('pointercancel', end);
            finishDrag(e.type === 'pointerup');
        };
        handle.addEventListener('pointermove', move);
        handle.addEventListener('pointerup', end);
        handle.addEventListener('pointercancel', end);
        updateDrag();
        autoScroll();
    }

    // Songs in the song list: with the mouse the whole row drags too (touch: only the handle, a swipe scrolls).
    if (editable) {
        let from = null;
        libList.addEventListener('pointerdown', ev => {
            const item = ev.target.closest('.lib-item');
            from = item && ev.pointerType === 'mouse' && ev.button === 0 && !ev.target.closest(NOT_DRAGGABLE) ? { item, x: ev.clientX, y: ev.clientY } : null;
        });
        onPage('pointermove', ev => {
            if (!from || drag) return;
            if (!(ev.buttons & 1) || !from.item.isConnected) { from = null; return; }
            if (Math.hypot(ev.clientX - from.x, ev.clientY - from.y) <= 5) return;
            const { item } = from;
            from = null;
            startDrag(ev, { type: 'library', arrangementId: Number(item.dataset.id) }, item);
        });
    }

    function updateDrag() {
        const { x, y, ghost } = drag;
        ghost.style.transform = `translate(${x + 12}px, ${y - 14}px)`;
        drag.marker?.classList.remove('drop-before', 'drop-after', 'drop-into');
        drag.target = null; drag.marker = null;
        const el = document.elementFromPoint(x, y);
        let row = el?.closest('.ed-sections .entry');
        // On the "+" gap or an automatic guitar change between two songs: before the song that follows.
        let between = row ? null : el?.closest('.ed-sections :is(.ins-gap, .auto-change)');
        while (between && !between.matches('.entry')) between = between.nextElementSibling;
        row ??= between;
        const section = el?.closest('.ed-section');
        if (row) {
            const r = row.getBoundingClientRect();
            const after = !between && y > r.top + r.height / 2;
            drag.target = { section: Number(row.dataset.s), index: Number(row.dataset.i) + (after ? 1 : 0) };
            drag.marker = row;
            row.classList.add(after ? 'drop-after' : 'drop-before');
        } else if (section) {
            const si = Number(section.dataset.s);
            const rows = section.querySelectorAll('.entry');
            // Above the first row (section header) = start, otherwise end of the section.
            const first = rows[0]?.getBoundingClientRect();
            drag.target = { section: si, index: first && y < first.top ? 0 : sl.sections[si].entries.length };
            drag.marker = section;
            section.classList.add('drop-into');
        }
    }

    // Scroll the page or the setlist while dragging near the edge.
    function autoScroll() {
        if (!drag) return;
        const edge = 70, speed = 14;
        const scroller = document.scrollingElement;
        if (drag.y < edge) scroller.scrollBy(0, -speed);
        else if (drag.y > innerHeight - edge) scroller.scrollBy(0, speed);
        else { drag.raf = requestAnimationFrame(autoScroll); return; }
        updateDrag();
        drag.raf = requestAnimationFrame(autoScroll);
    }

    function finishDrag(drop) {
        cancelAnimationFrame(drag.raf);
        suppressClick = true; // the release may still count as a click on the row
        drag.ghost.remove();
        drag.origins.forEach(el => el.classList.remove('dragging'));
        drag.marker?.classList.remove('drop-before', 'drop-after', 'drop-into');
        document.body.classList.remove('is-dragging');
        const { source, positions, target } = drag;
        drag = null;
        if (!drop || !target) return;
        activeSection = target.section;
        if (source.type === 'library') {
            addSong(target.section, source.arrangementId, target.index);
        } else moveBlock(positions, target);
    }

    // ------------------------------------------------ layout
    function renderDynamic() {
        analysis = analyze(sl, rep);
        timeline = schedule(sl, analysis);
        renderPeople();
        renderSummary();
        renderSections();
        renderLibrary();
        markActive();
    }

    app.replaceChildren(h('div', { class: 'editor' + (editable ? '' : ' readonly') },
        h('header', { class: 'ed-top' },
            homeLink({ small: true, onclick: () => save() }),
            h('a', { class: 'button small', href: TOOLS.setlists.href, onclick: () => save() }, `← ${TOOLS.setlists.name}`),
            sl.gig.id && h('a', {
                class: 'button small tool-link t-gigs', href: `#/gigs/${sl.gig.id}`, title: t('Everything else about this gig: times, address, line-up, technology'),
                // Saved first, so that the gig already shows the last change.
                onclick: async e => { if (!dirty && !saving) return; e.preventDefault(); const { href } = e.currentTarget; await save(); location.href = href; },
            }, `${TOOLS.gigs.icon} ${t('Gig')}`),
            !substitute && repertoireLink({ small: true, onclick: () => save() }),
            heading,
            editable ? saveStatus : h('span', { class: 'ed-save' }, t('View only')),
            editable && undoButton,
            editable && redoButton,
            !substitute && libToggle,
            editable && h('a', { class: 'button small', href: `${TOOLS.setlists.href}?template=${sl.id}`, title: t('Create a new setlist with the songs of this one'), onclick: () => save() }, t('New setlist from this')),
            h('a', { class: 'button small', href: `#/print/${sl.id}/normal`, onclick: () => save() }, t('Print')),
            viewButtons()),
        conflictBox,
        h('div', { class: 'ed-body' },
            h('main', { class: 'ed-main' }, header, summary, sectionsBox, selBar),
            !substitute && library)));
    updateLibrary();
    renderDynamic();
    ctx.cleanups.push(() => document.body.classList.remove('lib-open', 'is-dragging'));
    if (editable && !sl.sections.some(s => s.entries.length)) sectionsBox.querySelector('.ed-add')?.focus();
}
