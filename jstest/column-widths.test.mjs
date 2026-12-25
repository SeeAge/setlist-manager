import test from 'node:test';
import assert from 'node:assert/strict';
import { dragWidths, dragWidthsOnPaper, measuredWidths, validWidths } from '../ui/js/column-widths-core.js';

const columns = [{ key: 'title', width: 200 }, { key: 'singer', width: 100 }, { key: 'key', width: 50 }, { key: 'info', width: 300 }];

test('on the screen only the dragged column changes, hidden columns keep their width', () => {
    assert.deepEqual(dragWidths(columns, { genre: 90 }, 'singer', 40, 28), { title: 200, singer: 140, key: 50, info: 300, genre: 90 });
    assert.deepEqual(dragWidths(columns, {}, 'info', -500, 28), { title: 200, singer: 100, key: 50, info: 28 });
});

test('on paper dragging sets the column and keeps the ones to its left', () => {
    assert.deepEqual(dragWidthsOnPaper(columns, {}, 'singer', 40, 28), { title: 200, singer: 140 });
    assert.deepEqual(dragWidthsOnPaper(columns, { key: 60 }, 'title', -50, 28), { title: 150, key: 60 });
});

test('a column does not get narrower than the minimum', () => {
    assert.deepEqual(dragWidthsOnPaper(columns, {}, 'title', -500, 28), { title: 28 });
});

test('one column to the right stays free, hidden columns keep their width', () => {
    assert.deepEqual(dragWidthsOnPaper(columns, { info: 300, key: 50, genre: 90 }, 'singer', 10, 28), { title: 200, singer: 110, key: 50, genre: 90 });
    assert.deepEqual(dragWidthsOnPaper(columns, { title: 200 }, 'gone', 10, 28), { title: 200 });
});

test('stored are the widths as shown, only for columns with an own width', () => {
    assert.deepEqual(measuredWidths(columns, { title: 20, genre: 90 }), { title: 200, genre: 90 });
});

test('unusable stored widths are left out', () => {
    assert.deepEqual(validWidths({ title: 100, key: 'x', info: -1, nr: null }), { title: 100 });
    assert.deepEqual(validWidths(null), {});
});
