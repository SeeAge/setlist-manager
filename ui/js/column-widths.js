// Column widths of a table, changed by dragging the right edge of a heading like in a spreadsheet.
// A double click gives the column its automatic width again.
import { t } from './i18n.js';
import { h } from './dom.js';
import { dragWidths, dragWidthsOnPaper, measuredWidths, validWidths } from './column-widths-core.js';

const KEY = 'sv-column-widths'; // { table: { column: px } }, on this device: screens differ
const MIN = 28;

const loadAll = () => { try { return JSON.parse(localStorage.getItem(KEY)) || {}; } catch { return {}; } };
/** Widths kept on this device. name: function, a table can have several sets (for example next to an open panel). */
export const deviceWidths = name => ({
    load: () => loadAll()[name()],
    save: widths => {
        const all = loadAll();
        if (Object.keys(widths).length) all[name()] = widths; else delete all[name()];
        try { localStorage.setItem(KEY, JSON.stringify(all)); } catch { /* private mode: until the page is left */ }
    },
});

/**
 * Makes the columns of a table adjustable. Headings need data-col; call apply() whenever they are drawn anew.
 * store: { load(), save(widths) }. paper: widths in percent of the table, which stays as wide as the page and cuts nothing off;
 * otherwise px, and the table gets as wide as its columns.
 * Returns { apply, reset }, reset = button that brings back the automatic widths, visible when there is something to reset.
 */
export function columnWidths(table, store, { paper = false, onChange } = {}) {
    let widths = {};
    let dragging = null; // the grip
    const headings = () => [...table.querySelectorAll('thead th')].filter(th => th.getClientRects().length);
    const measure = () => {
        const total = paper ? table.getBoundingClientRect().width / 100 : 1;
        return headings().filter(th => th.dataset.col)
            .map(th => ({ key: th.dataset.col, width: Math.round(th.getBoundingClientRect().width / total * 100) / 100 }));
    };

    function clear() {
        table.classList.remove('own-widths');
        table.style.width = '';
        for (const th of table.querySelectorAll('thead th')) th.style.width = '';
    }
    function draw() {
        const own = Object.keys(widths).length > 0;
        let shown = widths;
        if (!own || !dragging) clear();
        const visible = headings(); // none on a phone that shows cards instead of the table
        reset.hidden = !own || !visible.length;
        if (!own || !visible.length) return;
        // Columns that were hidden when the widths were set: as wide as they would be by themselves.
        if (!paper && visible.some(th => th.dataset.col && !widths[th.dataset.col])) {
            shown = { ...widths };
            for (const c of measure()) shown[c.key] ??= Math.max(c.width, 80);
        }
        let sum = 0;
        for (const th of visible) {
            const width = shown[th.dataset.col];
            if (width) th.style.width = width + (paper ? '%' : 'px');
            sum += width || th.getBoundingClientRect().width;
        }
        table.classList.add('own-widths');
        if (!paper) table.style.width = `${sum}px`;
    }
    function change(next) {
        widths = next;
        draw();
        store.save(widths);
        onChange?.();
    }

    const reset = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => change({}) }, t('↔ Reset column widths'));

    function startDrag(ev, key) {
        ev.stopPropagation();
        if (ev.button !== 0 || dragging) return;
        ev.preventDefault();
        const grip = ev.currentTarget, before = widths, columns = measure();
        const unit = paper ? 100 / table.getBoundingClientRect().width : 1;
        dragging = grip;
        grip.setPointerCapture(ev.pointerId);
        grip.classList.add('dragging');
        const move = e => {
            const dx = e.clientX - ev.clientX;
            // A double click must not count as dragging.
            if (widths === before && Math.abs(dx) < 3) return;
            widths = (paper ? dragWidthsOnPaper : dragWidths)(columns, before, key, dx * unit, MIN * unit);
            draw();
        };
        const end = e => {
            for (const type of ['pointermove', 'pointerup', 'pointercancel']) grip.removeEventListener(type, type === 'pointermove' ? move : end);
            grip.classList.remove('dragging');
            dragging = null;
            if (widths === before) return;
            if (e.type === 'pointercancel') { widths = before; draw(); } else change(measuredWidths(measure(), widths));
        };
        grip.addEventListener('pointermove', move);
        grip.addEventListener('pointerup', end);
        grip.addEventListener('pointercancel', end);
    }

    function apply() {
        if (dragging?.isConnected) return;
        dragging = null; // the headings were drawn anew while dragging
        widths = validWidths(store.load());
        for (const th of table.querySelectorAll('thead th[data-col]')) {
            if (th.querySelector('.col-grip')) continue;
            const key = th.dataset.col;
            th.append(h('span', {
                class: 'col-grip', title: t('Drag to change the column width, double-click for the automatic width'),
                onpointerdown: ev => startDrag(ev, key),
                onclick: ev => ev.stopPropagation(), // the heading itself sorts
                ondblclick: ev => {
                    ev.stopPropagation();
                    const { [key]: _, ...others } = widths;
                    change(others);
                },
            }));
        }
        draw();
        if (table.parentElement) resize.observe(table.parentElement);
    }

    // Another window size can show other columns.
    let room = 0;
    const resize = new ResizeObserver(([entry]) => {
        if (dragging || entry.contentRect.width === room) return;
        room = entry.contentRect.width;
        draw();
    });
    return { apply, reset };
}
