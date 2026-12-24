import './setup-de.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { STAGE_COLUMNS, STAGE_VIEWS } from '../ui/js/stage-columns.js';

const text = (key, e) => String(STAGE_COLUMNS[key].value(e) ?? '');

test('every view offers its standard columns, transposing only for the keyboarder', () => {
    for (const v of Object.values(STAGE_VIEWS)) {
        assert.ok(v.standard.includes('title'));
        assert.ok(v.standard.every(k => v.available.includes(k)));
        assert.ok(v.available.every(k => STAGE_COLUMNS[k]));
    }
    assert.ok(!STAGE_VIEWS.vocals.available.includes('transpose'));
    assert.ok(STAGE_VIEWS.keyboard.available.includes('transpose'));
});

test('values: duration without padding, CSV duration as fallback, empty where there is nothing', () => {
    assert.equal(text('dur', { durationSec: 200, duration: '3:40' }), '3:20');
    assert.equal(text('dur', { duration: '3:40' }), '3:40');
    assert.equal(text('dur', {}), '');
    assert.equal(text('reserve', { reserve: 'x' }), 'R');
    assert.equal(text('transpose', { transpose: 2 }), '');
    assert.equal(text('transpose', { sheetId: 1, transpose: 2 }), '+2');
    for (const k of Object.keys(STAGE_COLUMNS)) assert.equal(text(k, {}), '', k);
});
