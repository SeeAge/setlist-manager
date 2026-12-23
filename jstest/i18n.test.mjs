import test from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import de from '../ui/js/lang/de.js';
import { language, pickLanguage, serverError, t, tn, tx } from '../ui/js/i18n.js';
import { sectionData, sectionText, voiceData, voiceText } from '../ui/js/data-texts.js';

const root = new URL('../', import.meta.url);
const read = path => readFileSync(new URL(path, root), 'utf8');
const files = (dir, wanted) => readdirSync(new URL(dir, root), { recursive: true }).filter(wanted).map(f => dir + f);
const uiFiles = files('ui/js/', f => f.endsWith('.js') && !f.startsWith('lang'));
const goFiles = [...files('internal/', f => f.endsWith('.go') && !f.endsWith('_test.go')), ...readdirSync(root).filter(f => f.endsWith('.go') && !f.endsWith('_test.go'))];

const placeholders = text => [...new Set(text.match(/\{\w+\}/g) || [])].sort();
const JS_TEXT = String.raw`'((?:[^'\\]|\\.)*)'`, GO_TEXT = String.raw`"((?:[^"\\]|\\.)*)"`;
const unquote = text => text.replace(/\\u([0-9A-F]{4})/gi, (_, code) => String.fromCharCode(parseInt(code, 16))).replace(/\\n/g, '\n').replace(/\\(.)/g, '$1');

/** Texts in the code, with the file they are in. */
function textsInCode() {
    const found = new Map();
    const add = (re, group, file) => { for (const m of read(file).replace(/^\s*(\/\/|\*).*$/gm, '').matchAll(re)) found.set(unquote(m[group]), file); };
    for (const file of uiFiles) {
        add(new RegExp(String.raw`\btx?\(${JS_TEXT}`, 'g'), 1, file);
        add(new RegExp(String.raw`\btnx?\([^']*?,\s*${JS_TEXT},\s*${JS_TEXT}`, 'g'), 2, file);
    }
    for (const file of goFiles) add(new RegExp(String.raw`\b(?:msg\.New\(|invalid\(|(?:uniqueErr|foreignKey)\(err,\s*)${GO_TEXT}`, 'g'), 1, file);
    return found;
}

test('every text of the app and the server has a German translation, and none is left over', () => {
    const found = textsInCode();
    assert.ok(found.size > 900, `only ${found.size} texts found`);
    assert.deepEqual([...found].filter(([key]) => !Object.hasOwn(de.texts, key)), []);
    assert.deepEqual(Object.keys(de.texts).filter(key => !found.has(key)), []);
});

test('translations have the same placeholders as the English text', () => {
    for (const [key, entry] of Object.entries(de.texts)) {
        for (const text of typeof entry === 'string' ? [entry] : [entry.other]) assert.deepEqual(placeholders(text), placeholders(key), key);
        if (typeof entry !== 'string') assert.ok(entry.one, key);
    }
});

test('no German text is left in the code', () => {
    for (const file of uiFiles.filter(f => !f.endsWith('/data-texts.js'))) {
        const code = read(file).replace(/\/\*[\s\S]*?\*\/|^\s*\/\/.*$|\s\/\/ .*$/gm, '').replace(/ß/g, '');
        assert.doesNotMatch(code, /[äöüÄÖÜ„]/, file);
    }
});

test('all files of the app are stored for offline use', () => {
    const stored = read('ui/sw.js');
    for (const file of files('ui/js/', f => f.endsWith('.js'))) assert.ok(stored.includes(`'${file.slice(2)}'`), file);
});

test('the names stored in the data are the German texts', () => {
    for (const [key, name] of Object.entries({
        'Encore': 'Zugabe', 'Encore {n}': 'Zugabe {n}', 'Set {n}': 'Set {n}', 'Reserve': 'Reserve', 'Not today': 'Heute nicht', 'All': 'Alle',
        'no singer': 'kein Sänger', '!Guitar change': '!Gitarrenwechsel', '!Acoustic guitar': '!Akustikgitarre', 'Break ({min} min)': 'Pause ({min} min)',
    })) assert.equal(de.texts[key], name);
});

test('default section and voice names are shown in the language and stored in German', () => {
    assert.equal(language, 'en');
    for (const [stored, shown] of [['Set 2', 'Set 2'], ['Zugabe', 'Encore'], ['Zugabe 2', 'Encore 2'], ['Reserve', 'Reserve'], ['Heute nicht', 'Not today'], ['Akustikset', 'Akustikset']]) {
        assert.equal(sectionText(stored), shown);
        assert.equal(sectionData(shown), stored);
    }
    assert.equal(voiceText('Zweitstimme'), 'Second voice');
    assert.equal(voiceData('Second voice'), 'Zweitstimme');
    assert.equal(voiceData('Choir'), 'Choir');
});

test('the language: chosen one, otherwise the first of the browser the app has, otherwise English', () => {
    assert.equal(pickLanguage('de', ['en-US']), 'de');
    assert.equal(pickLanguage(null, ['fr-FR', 'de-AT', 'en']), 'de');
    assert.equal(pickLanguage('xx', ['fr']), 'en');
    assert.equal(pickLanguage(undefined, undefined), 'en');
});

test('placeholders, plural, context marks and elements', () => {
    assert.equal(t('Delete {name}', { name: 'A {n} B' }), 'Delete A {n} B');
    assert.equal(t('Key##heading'), 'Key');
    assert.equal(tn(1, '{n} song', '{n} songs'), '1 song');
    assert.equal(tn(2, '{n} song', '{n} songs'), '2 songs');
    const link = {};
    assert.deepEqual(tx('Add one under {link}.', { link }), ['Add one under ', link, '.']);
});

test('messages of the server are filled in, also nested ones', () => {
    assert.equal(serverError({ error: 'x', details: { message: 'failed: {error}', params: { error: { message: 'at most {max}', params: { max: 3 } } } } }, 400), 'failed: at most 3');
    assert.equal(serverError({ error: 'disk full' }, 500), 'disk full');
    assert.equal(serverError(null, 502), 'Error 502');
});
