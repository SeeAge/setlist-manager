import { test } from 'node:test';
import assert from 'node:assert/strict';
import { visibleColumns, columnChoices, chosenColumns, moveChoice, columnsToStore } from '../ui/js/columns-core.js';

const available = ['nr', 'title', 'singer', 'guitar', 'bpm'];
const standard = ['title', 'guitar'];

test('visible columns: standard, stored order, unknown and double keys, title always there', () => {
    assert.deepEqual(visibleColumns(undefined, standard, available), standard);
    assert.deepEqual(visibleColumns([], standard, available), standard);
    assert.deepEqual(visibleColumns(['bpm', 'title'], standard, available), ['bpm', 'title']);
    assert.deepEqual(visibleColumns(['title', 'gone', 'bpm', 'bpm'], standard, available), ['title', 'bpm']);
    assert.deepEqual(visibleColumns(['gone'], standard, available), standard);
    assert.deepEqual(visibleColumns(['bpm'], standard, available), ['title', 'bpm']);
});

test('column list: visible first, hidden after; hiding and moving', () => {
    let list = columnChoices(['guitar', 'title'], available);
    assert.deepEqual(list.map(c => c.key), ['guitar', 'title', 'nr', 'singer', 'bpm']);
    assert.deepEqual(chosenColumns(list), ['guitar', 'title']);
    list = moveChoice(list, 4, 0);
    list[0].on = true;
    assert.deepEqual(chosenColumns(list), ['bpm', 'guitar', 'title']);
    assert.deepEqual(moveChoice(list, 0, 99).map(c => c.key), ['guitar', 'title', 'nr', 'singer', 'bpm']);
    list.forEach(c => { c.on = false; });
    assert.deepEqual(chosenColumns(list), ['title']);
});

test('the standard is stored as "nothing", another order is not the standard', () => {
    assert.deepEqual(columnsToStore(['title', 'guitar'], standard), []);
    assert.deepEqual(columnsToStore(['guitar', 'title'], standard), ['guitar', 'title']);
});
