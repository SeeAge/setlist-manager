// Which columns a print version or a live view (Vocals, Metronome, Keyboard) shows
// (pure logic, tested in jstest/columns-core.test.mjs).
// The band stores per version the visible columns in their order; nothing stored = standard.

/** The title is always visible. */
export const FIXED_COLUMN = 'title';

const same = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);

/** Visible columns: the stored ones that (still) exist, or the standard. */
export function visibleColumns(stored, standard, available) {
    if (!Array.isArray(stored)) return [...standard];
    const keys = [...new Set(stored)].filter(k => available.includes(k));
    if (!keys.length) return [...standard];
    return keys.includes(FIXED_COLUMN) ? keys : [FIXED_COLUMN, ...keys];
}

/** Rows of the column list: the visible columns in their order, then the hidden ones. */
export function columnChoices(visible, available) {
    return [...visible.map(key => ({ key, on: true })),
        ...available.filter(k => !visible.includes(k)).map(key => ({ key, on: false }))];
}

export const chosenColumns = choices => choices.filter(c => c.on || c.key === FIXED_COLUMN).map(c => c.key);

/** Moves the row at index from so that it ends up at index to. */
export function moveChoice(choices, from, to) {
    const list = [...choices];
    const [row] = list.splice(from, 1);
    list.splice(Math.min(Math.max(to, 0), list.length), 0, row);
    return list;
}

/** What to store: [] removes the stored choice, so the version follows the standard again. */
export const columnsToStore = (visible, standard) => same(visible, standard) ? [] : visible;
