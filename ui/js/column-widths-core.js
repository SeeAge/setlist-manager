// Widths of table columns set by dragging (pure logic, tested in jstest/column-widths.test.mjs).
// Widths are stored by column key: hidden or unknown columns do not matter, columns without one get their automatic width.
// columns: the visible ones from left to right, { key, width } as measured; stored: the widths set before.

/** Widths while the right edge of a column is dragged by dx, on the screen: the other columns keep their width, the table grows or shrinks. */
export function dragWidths(columns, stored, key, dx, min) {
    const widths = { ...stored };
    for (const c of columns) widths[c.key] = c.key === key ? Math.max(min, c.width + dx) : c.width;
    return widths;
}

/**
 * The same on paper, where the table always takes the whole width: the columns to the left keep what they have now,
 * the ones to the right give or take.
 */
export function dragWidthsOnPaper(columns, stored, key, dx, min) {
    const at = columns.findIndex(c => c.key === key);
    if (at < 0) return stored;
    const widths = { ...stored };
    for (const c of columns.slice(0, at)) widths[c.key] = c.width;
    widths[key] = Math.max(min, columns[at].width + dx);
    // One column has to stay free, or the browser spreads the difference over all of them.
    const right = columns.slice(at + 1);
    if (right.length && right.every(c => widths[c.key])) delete widths[right.at(-1).key];
    return widths;
}

/** The widths to store after dragging: as the browser really made them, because a cell does not get narrower than its content. */
export function measuredWidths(columns, widths) {
    const result = { ...widths };
    for (const c of columns) if (result[c.key]) result[c.key] = c.width;
    return result;
}

/** Stored widths that can be used; anything else is left out. */
export const validWidths = stored => Object.fromEntries(Object.entries(stored && typeof stored === 'object' ? stored : {})
    .filter(([, width]) => Number.isFinite(width) && width > 0));
