// The list where the band chooses the columns of a print version (print.js), of a live view (app.js)
// or of the tables of the repertoire and the gigs (songbase.js, gigs.js).
import { t } from './i18n.js';
import { h } from './dom.js';
import { FIXED_COLUMN, columnChoices, chosenColumns, moveChoice, columnsToStore, visibleColumns } from './columns-core.js';

/**
 * Column list of a print version or live view: check marks show or hide a column, the handle (or the arrow keys on it) moves it.
 * onChange(columns) is called with the visible columns after every change.
 */
export function columnPanel({ name, label: ariaLabel, hint, available, labelOf, standard, columns, onChange, onClose }) {
    let choices = columnChoices(columns, available);
    const list = h('ul', { class: 'pc-list' });
    const status = h('p', { class: 'pc-status', role: 'status' });
    const reset = h('button', { type: 'button', class: 'button small', onclick: () => { choices = columnChoices(standard, available); changed(); } }, t('Restore defaults'));

    const changed = focusKey => {
        render();
        if (focusKey) list.querySelector(`[data-key="${focusKey}"] .handle`)?.focus();
        onChange(chosenColumns(choices));
    };
    const startDrag = (ev, key) => {
        if (ev.button !== 0) return;
        ev.preventDefault();
        const handle = ev.currentTarget, row = handle.closest('li');
        const before = choices;
        row.classList.add('dragging');
        handle.setPointerCapture(ev.pointerId);
        // The row itself moves through the list; the rows keep their elements until the drop.
        const move = e => {
            const box = list.getBoundingClientRect();
            if (e.clientY < box.top + 24) list.scrollBy(0, -10);
            else if (e.clientY > box.bottom - 24) list.scrollBy(0, 10);
            const others = [...list.children].filter(li => li !== row);
            const next = others.find(li => { const r = li.getBoundingClientRect(); return e.clientY < r.top + r.height / 2; }) || null;
            if (row.nextElementSibling === next) return;
            // Move the neighbours, not the row: taking the row out of the page would end the pointer capture.
            const from = choices.findIndex(c => c.key === key);
            const to = next ? others.indexOf(next) : others.length;
            choices = moveChoice(choices, from, to);
            for (const li of others.slice(0, to)) list.insertBefore(li, row);
            for (const li of others.slice(to)) list.append(li);
        };
        const end = e => {
            handle.removeEventListener('pointermove', move);
            handle.removeEventListener('pointerup', end);
            handle.removeEventListener('pointercancel', end);
            row.classList.remove('dragging');
            if (e.type === 'pointercancel') { choices = before; render(); return; }
            if (choices !== before) changed();
        };
        handle.addEventListener('pointermove', move);
        handle.addEventListener('pointerup', end);
        handle.addEventListener('pointercancel', end);
    };
    function render() {
        const top = list.scrollTop;
        list.replaceChildren(...choices.map((c, i) => {
            const fixed = c.key === FIXED_COLUMN, label = labelOf(c.key);
            return h('li', { 'data-key': c.key, class: c.on ? '' : 'off' },
                h('span', {
                    class: 'handle', role: 'button', tabindex: '0', title: t('Drag to move'),
                    'aria-label': t('Move {name} (arrow keys)', { name: label }),
                    onpointerdown: ev => startDrag(ev, c.key),
                    onkeydown: ev => {
                        const step = { ArrowUp: -1, ArrowDown: 1 }[ev.key];
                        if (!step) return;
                        ev.preventDefault();
                        if (!choices[i + step]) return;
                        choices = moveChoice(choices, i, i + step);
                        changed(c.key);
                    },
                }, '⠿'),
                h('label', {},
                    h('input', {
                        type: 'checkbox', checked: c.on, disabled: fixed,
                        onchange: ev => {
                            choices = choices.map(x => x.key === c.key ? { ...x, on: ev.target.checked } : x);
                            ev.target.closest('li').classList.toggle('off', !ev.target.checked);
                            updateReset();
                            onChange(chosenColumns(choices));
                        },
                    }), label, fixed ? h('span', { class: 'hint' }, t(' always visible')) : null));
        }));
        list.scrollTop = top;
        updateReset();
    }
    const updateReset = () => { reset.disabled = !columnsToStore(chosenColumns(choices), standard).length; };
    render();
    return {
        status,
        element: h('aside', { class: 'column-panel', 'aria-label': ariaLabel },
            h('div', { class: 'pc-head' }, h('h2', {}, t('Columns: {name}', { name })),
                h('button', { type: 'button', class: 'icon', title: t('Close'), 'aria-label': t('Close'), onclick: onClose }, '×')),
            h('p', { class: 'hint' }, hint),
            list, status, reset),
    };
}

/**
 * Button “Columns” of a table with its list, which opens next to the table (in body).
 * labels: key -> name in the list, in the order of the standard columns; apply(columns) redraws the table, save(columns) stores
 * them ([] = standard). beforeOpen() may return false to keep the list closed. note() is added to the status.
 */
export function tableColumns({ name, labels, standard, body, apply, save, beforeOpen = () => true, note = () => '' }) {
    const available = Object.keys(labels);
    let columns = standard, panel = null;
    const button = h('button', { type: 'button', class: 'button', hidden: true, 'aria-expanded': 'false', onclick: () => panel ? close(true) : open() }, t('Columns'));
    let said = '';
    const say = text => {
        said = text;
        panel.status.classList.remove('error');
        panel.status.textContent = [text, note()].filter(Boolean).join(' · ');
    };
    // Also after “Restore defaults”, which is then disabled and loses the focus.
    const onEscape = e => {
        if (e.key !== 'Escape' || !(panel.element.contains(e.target) || e.target === document.body)) return;
        e.stopPropagation();
        close(true);
    };
    // What fits next to the list changes with the window.
    const resize = new ResizeObserver(() => { if (panel && !panel.status.classList.contains('error')) say(said); });
    function open() {
        if (beforeOpen() === false) return;
        const own = panel = columnPanel({
            name, label: t('Columns in {tool}', { tool: name }), hint: t('Applies to everybody in the band.'),
            available, labelOf: k => labels[k], standard, columns,
            onClose: () => close(true),
            onChange: next => {
                columns = next;
                apply(columns);
                say(t('Saving …##now'));
                save(columnsToStore(next, standard)).then(
                    () => { if (panel === own && columns === next) say(t('Saved')); },
                    e => {
                        if (panel !== own || columns !== next) return;
                        own.status.classList.add('error');
                        own.status.textContent = t('Not saved: {error}', { error: e.message });
                    });
            },
        });
        document.addEventListener('keydown', onEscape, true);
        body.append(own.element);
        body.classList.add('with-columns');
        button.setAttribute('aria-expanded', 'true');
        say('');
        resize.observe(body.firstElementChild);
        own.element.querySelector('.pc-head button').focus({ preventScroll: true });
    }
    function close(focus) {
        if (!panel) return;
        resize.disconnect();
        document.removeEventListener('keydown', onEscape, true);
        panel.element.remove();
        panel = null;
        body.classList.remove('with-columns');
        button.setAttribute('aria-expanded', 'false');
        if (focus) button.focus({ preventScroll: true });
    }
    return { button, close, load(stored) { columns = visibleColumns(stored, standard, available); return columns; } };
}
