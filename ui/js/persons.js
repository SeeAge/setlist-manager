// Persons (#/people): band members and substitutes with roles and their colors. A color belongs to the
// person and holds in the whole app: lyrics, setlists and stage (screen color), print versions (print color).
// Viewing works for everyone signed in, changes need the role repertoire (or admin).
import { serverError, t, tn, tx } from './i18n.js';
import { h } from './dom.js';
import { bandUrl } from './bands.js';
import { confirmDelete } from './confirm.js';
import { serverFetch } from './session.js';
import { TOOLS, homeLink, repertoireLink, setTitle, toolButton, viewButtons } from './nav.js';
import { ROLES } from './songbase-core.js';

const NO_COLOR = '#808080';     // what the color field shows for a person without a color
const MAX_STEPS = 100;

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable. The people page needs a connection.'));
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw Object.assign(new Error(message), { status: res.status });
    }
    return { data: res.status === 204 ? null : await res.json(), step: Number(res.headers.get('Undo-Step')) };
}

export function renderPersons(app) {
    let alive = true;
    let persons = [];
    let editable = false;
    const undo = [], redo = [];         // own changes on this page: { id, label }, see internal/editor/undo.go
    let queue = Promise.resolve();      // one request after the other, each based on the result of the last
    let waiting = 0;

    const message = h('div', { class: 'message', hidden: true });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };
    const status = h('span', { class: 'lx-status', role: 'status' });
    const undoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(true) }, t('↶ Undo'));
    const redoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(false) }, t('↷ Redo'));
    const list = h('div', { class: 'persons' });

    function updateSteps() {
        undoBtn.hidden = redoBtn.hidden = !editable;
        undoBtn.disabled = !undo.length && !waiting;
        redoBtn.disabled = !redo.length;
        undoBtn.title = t('Undo (Ctrl+Z)') + (undo.length ? ` – ${undo.at(-1).label}` : '');
        redoBtn.title = t('Redo (Ctrl+Y)') + (redo.length ? ` – ${redo.at(-1).label}` : '');
    }

    const load = async () => { persons = (await api('/api/persons')).data; };

    /** Runs a change after the ones before it and shows the new state. job returns the text for the status. */
    function enqueue(job) {
        waiting++;
        status.textContent = t('Saving …##now');
        updateSteps();
        queue = queue.then(async () => {
            try {
                const text = await job();
                await load();
                if (alive) { show(''); status.textContent = text; }
            } catch (e) {
                if (alive) { show(e.message, true); message.scrollIntoView({ block: 'center' }); status.textContent = t('Not saved'); }
            }
            waiting--;
            if (alive) { draw(); updateSteps(); }
        });
    }

    function add(step, label) {
        if (step) undo.push({ id: step, label });
        if (undo.length > MAX_STEPS) undo.shift();
        redo.length = 0;
    }

    /** patch: changed fields, or a function that gives them from the person as saved last. */
    const save = (id, patch) => enqueue(async () => {
        const saved = persons.find(p => p.id === id);
        const p = { ...saved, ...(typeof patch === 'function' ? patch(saved) : patch) };
        const { step } = await api(`/api/persons/${id}`, { method: 'PUT', body: p });
        add(step, t('person “{name}” changed', { name: p.name }));
        return t('“{name}” saved', { name: p.name });
    });
    const toggleRole = (id, role) => save(id, ({ roles }) => ({
        roles: roles.includes(role) ? roles.filter(r => r !== role) : [...roles, role],
    }));
    const create = p => enqueue(async () => {
        const { step } = await api('/api/persons', { method: 'POST', body: p });
        add(step, t('person “{name}” added', { name: p.name }));
        return t('“{name}” added', { name: p.name });
    });

    async function remove(p) {
        const text = p.isMember ? t('“{name}” is deleted with roles and colors. “Undo” brings the person back.', { name: p.name })
            : t('“{name}” is also removed from the repertoire and from past gigs and setlists, and their user account is locked. “Undo” brings the person and the entries back, the account stays locked.', { name: p.name });
        if (!await confirmDelete(t('Delete person?'), text) || !alive) return;
        enqueue(async () => {
            const { step } = await api(`/api/persons/${p.id}`, { method: 'DELETE' });
            add(step, t('person “{name}” deleted', { name: p.name }));
            return t('“{name}” deleted', { name: p.name });
        });
    }

    function stepBack(back) {
        if (!editable) return;
        enqueue(async () => {
            const [from, to] = back ? [undo, redo] : [redo, undo];
            const step = from.pop();
            if (!step) return '';
            try {
                const { data } = await api('/api/songs/undo', { method: 'POST', body: { step: step.id } });
                if (data.step) to.push({ id: data.step, label: step.label });
            } catch (e) {
                if (!e.status || e.status >= 500) from.push(step); // try again later
                if (e.status === 404) from.length = 0; // server restarted: the older steps are gone too
                throw new Error(back ? t('Undo not possible ({step}): {error}', { step: step.label, error: e.message })
                    : t('Redo not possible ({step}): {error}', { step: step.label, error: e.message }));
            }
            return back ? t('Undone: {step}', { step: step.label }) : t('Redone: {step}', { step: step.label });
        });
    }

    // ------------------------------------------------------------ list

    /** Color field with the name as sample: black like the stage or white like paper. */
    function colorField(p, { key, label, cls, shown, note, reset }) {
        return h('div', { class: 'person-color ' + cls },
            h('span', { class: 'person-color-title' }, label),
            h('input', {
                type: 'color', value: shown || NO_COLOR, 'data-key': `${p.id}-${key}`, 'aria-label': `${label} ${p.name}`,
                onchange: e => save(p.id, { [key]: e.target.value }),
            }),
            h('span', { class: 'person-sample', style: { color: shown || null } }, p.name),
            p[key] ? editable && h('button', {
                type: 'button', class: 'button small', 'data-key': `${p.id}-${key}-reset`, onclick: () => save(p.id, { [key]: '' }),
            }, reset) : h('span', { class: 'person-note' }, note));
    }

    /** Only people who may edit get the addresses from the server. */
    function emailField(p) {
        const input = h('input', { type: 'email', value: p.email || '', maxlength: 200, autocomplete: 'off', 'data-key': `${p.id}-email`, 'data-saved': p.email || '' });
        input.addEventListener('change', () => { if (input.reportValidity()) save(p.id, { email: input.value.trim() }); });
        return h('label', { class: 'person-email', title: t('For invitations to confirmed gigs from the Google calendar') }, t('E-mail'), input);
    }

    function card(p) {
        const name = h('input', { type: 'text', value: p.name, class: 'sb-pname', 'data-key': `${p.id}-name`, 'data-saved': p.name, 'aria-label': t('Name') });
        name.addEventListener('change', () => {
            if (name.value.trim()) save(p.id, { name: name.value.trim() }); else name.value = p.name;
        });
        return h('li', { class: 'person' },
            h('div', { class: 'person-head' },
                name,
                h('select', { 'data-key': `${p.id}-member`, 'aria-label': t('{name}: band or substitute', { name: p.name }), onchange: e => save(p.id, { isMember: e.target.value === '1' }) },
                    h('option', { value: '1', selected: p.isMember }, t('Band')), h('option', { value: '0', selected: !p.isMember }, t('Substitute'))),
                h('label', { class: 'check' }, h('input', {
                    type: 'checkbox', checked: p.active, 'data-key': `${p.id}-active`, onchange: e => save(p.id, { active: e.target.checked }),
                }), t('active')),
                h('span', { class: 'hint' }, p.songs ? tn(p.songs, 'sings in {n} song', 'sings in {n} songs') : ''),
                editable && p.deletable && h('button', {
                    type: 'button', class: 'button small danger person-delete', 'aria-label': t('Delete “{name}”', { name: p.name }), onclick: () => remove(p),
                }, t('Delete'))),
            h('div', { class: 'sb-roles' }, Object.entries(ROLES).map(([r, label]) => h('button', {
                type: 'button', class: 'chip small' + (p.roles.includes(r) ? ' on' : ''), 'aria-pressed': String(p.roles.includes(r)),
                'data-key': `${p.id}-${r}`, onclick: () => toggleRole(p.id, r),
            }, label))),
            editable && emailField(p),
            h('div', { class: 'person-colors' },
                colorField(p, { key: 'color', label: t('Screen'), cls: 'on-screen', shown: p.color, note: t('no color'), reset: t('No color') }),
                colorField(p, {
                    key: 'printColor', label: t('Print##color'), cls: 'on-paper', shown: p.printColor || p.color,
                    note: p.color ? t('same as screen') : t('black'), reset: p.color ? t('Same as screen') : t('No color'),
                })));
    }

    const newName = h('input', { type: 'text', placeholder: t('Name'), class: 'sb-pname', 'aria-label': t('Name of the new person') });
    const newKind = h('select', { 'aria-label': t('Band or substitute') }, h('option', { value: '0' }, t('Substitute')), h('option', { value: '1' }, t('Band')));
    const newForm = h('form', {
        class: 'person-new', hidden: true, onsubmit: e => {
            e.preventDefault();
            const name = newName.value.trim();
            if (!name) return;
            create({ name, fullName: '', notes: '', isMember: newKind.value === '1', active: true, roles: [] });
            newName.value = '';
        },
    }, newName, newKind, h('button', { class: 'button primary', type: 'submit' }, t('+ Person')));

    function draw() {
        // The list is rebuilt after each change: keep the focus and what is just being typed.
        const active = list.contains(document.activeElement) ? document.activeElement : null;
        const at = active?.dataset.key;
        const typed = active?.dataset.saved !== undefined && active.value !== active.dataset.saved ? active.value : null;
        const groups = [
            [t('Band'), persons.filter(p => p.active && p.isMember)],
            [t('Substitutes'), persons.filter(p => p.active && !p.isMember)],
            [t('No longer active'), persons.filter(p => !p.active)],
        ];
        list.replaceChildren(h('fieldset', { disabled: !editable }, groups.filter(([, g]) => g.length).map(([title, group]) => h('section', {},
            h('h2', {}, title), h('ul', { class: 'person-list' }, group.map(card))))));
        if (!persons.length) list.append(h('p', { class: 'hint' }, t('No people yet.')));
        const field = at && list.querySelector(`[data-key="${at}"]`);
        if (!field) return;
        if (typed !== null) field.value = typed;
        field.focus({ preventScroll: true });
    }

    const prev = window.svPreviousHash || '';
    app.replaceChildren(h('div', { class: 'home persons-page' },
        h('header', { class: 'home-header' }, homeLink(),
            /^#\/lyrics\/(\d+|colors)/.test(prev) ? toolButton('lyrics', prev, '← Lyrics') : repertoireLink(),
            h('h1', {}, TOOLS.people.name), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), viewButtons()),
        message,
        h('p', { class: 'hint' }, t('The band and its substitutes. Somebody who only plays needs their instrument as a role and is then part of the line-up of the gigs, but no choice as a singer. '),
            t('If someone has left, switch “active” off so the history is kept. ') +
            t('Substitutes can be deleted unless they are planned for an upcoming gig, members only without entries in songs, gigs or lyrics.')),
        h('p', { class: 'hint' }, t('The screen color applies to setlists, repertoire, lyrics and the stage, the print color to the titles in the print versions. '),
            tx('White paper needs darker colors. Colors for voices such as second voice or duet are under {link}.', {
                link: h('a', { class: 't-lyrics', href: TOOLS.colors.href }, TOOLS.colors.name),
            })),
        newForm, list));
    setTitle(TOOLS.people.name);

    function onKey(e) {
        const key = e.key?.toLowerCase(); // autofill sends keydown without a key
        if (!(e.ctrlKey || e.metaKey) || e.altKey || (key !== 'z' && key !== 'y')) return;
        // While typing, the browser takes back the typing.
        const el = e.target;
        if (el.matches?.('input[type=text], input[type=email]') && el.value !== (el.dataset.saved ?? '')) return;
        e.preventDefault();
        stepBack(!(key === 'y' || e.shiftKey));
    }
    document.addEventListener('keydown', onKey);

    (async () => {
        try {
            const { data: me } = await api('/api/me');
            if (!alive) return;
            if (!me.editor) { show(t('The people page needs the database.'), true); return; }
            await load();
            if (!alive) return;
            editable = me.identity.roles.some(r => r === 'admin' || r === 'repertoire');
            newForm.hidden = !editable;
            draw();
            updateSteps();
        } catch (e) { if (alive) show(e.message, true); }
    })();
    return () => { alive = false; document.removeEventListener('keydown', onKey); };
}
