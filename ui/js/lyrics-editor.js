// Lyrics editor (#/lyrics, #/lyrics/<id>, #/lyrics/new). Lyrics are edited
// in the app, also on a tablet on the road; DOCX files are only imported once.
// Formatting: the band's color conventions as buttons, in two modes per
// text: "Stimmen" (Hauptstimme, Zweitstimme, Duett, Publikum, Anweisungen, …) and "Personen" for
// songs everyone sings (Mehrstimmig + one color per singer). Colors and labels of the voices are
// configured under #/lyrics/colors, the singers' colors under #/people. Also size, bold, italic, underline, chord font, alignment. The toolbar
// shows the format of the selected text. Changes are saved automatically; a change made
// elsewhere in the meantime is detected (revision) and not overwritten silently.
//
// The sheets of the keyboarder (#/sheets) use the same list and editor (SHEETS):
// no voices, but plain text colors, images and the page format; DOCX files are uploaded from the device.
import { serverError, t, tx } from './i18n.js';
import { noteText, voiceText, voiceData } from './data-texts.js';
import { TOOLS, homeLink, setTitle, toolButton, viewButtons } from './nav.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { bandUrl } from './bands.js';
import { serverFetch } from './session.js';
import { formatTranspose } from './core.js';
import { applyFormat, applyVoiceColors, voiceColors } from './lyrics-view.js';

const SAVE_DELAY_MS = 1500;
const LEFT_RETRY_MS = 3000; // after leaving the page
const DEFAULT_SIZE = 20;
const SIZES = [12, 14, 16, 18, 20, 22, 24, 28, 32, 36, 44];
// Voice keys as in internal/richtext (ValidVoice).
const VOICE_RE = /^(1|2|bg|duet|all|audience|cue|multi|p[1-9]\d{0,8})$/;

/** What differs between lyrics and sheets. mode = color convention or page format. */
export const LYRICS = {
    tool: 'lyrics', route: '#/lyrics', api: '/api/texts', none: t('No lyrics yet.'),
    create: t('New lyrics'), remove: t('Delete lyrics'), confirm: t('Delete lyrics?'), changed: t('These lyrics have been changed on another device in the meantime.'), assign: t('After saving for the first time you can assign the lyrics to song versions.'),
    modes: { voices: [t('Voices'), t('Colors by voice')], persons: [t('People'), t('Colors by person (when everyone sings)')] },
    modesLabel: t('Color scheme'), pageWidth: () => 595,
    footer: [t('Edited lyrics appear at once under “Vocals”. On devices that have saved a setlist offline, '),
        t('tap “Update offline copy” there.')],
};
export const SHEETS = {
    tool: 'sheets', route: '#/sheets', api: '/api/sheets', none: t('No sheet music yet. Upload the DOCX files with “Import DOCX sheet music”.'),
    create: t('New sheet'), remove: t('Delete sheet'), confirm: t('Delete sheet?'), changed: t('This sheet has been changed on another device in the meantime.'), assign: t('After saving for the first time you can assign the sheet to song versions.'),
    modes: { landscape: [t('Landscape'), t('Landscape page: smaller text, more at a glance')],
        portrait: [t('Portrait'), t('Portrait page: larger on the tablet, but more scrolling')] },
    modesLabel: t('Page format'), pageWidth: mode => mode === 'portrait' ? 595 : 842,
    footer: [t('Edited sheets appear at once under “Keyboard”. On devices that have saved a setlist offline, '),
        t('tap “Update offline copy” there.')],
};
// Keys to choose for a sheet. Those of the linked songs come first, spelled as in the repertoire.
const KEYS = { [t('Major')]: ['C', 'Db', 'D', 'Eb', 'E', 'F', 'Gb', 'G', 'Ab', 'A', 'Bb', 'H'],
    [t('Minor')]: ['Cm', 'C#m', 'Dm', 'Ebm', 'Em', 'Fm', 'F#m', 'Gm', 'G#m', 'Am', 'Bbm', 'Hm'] };
const TEXT_COLORS = { '': t('White'), '#ffff00': t('Yellow'), '#ff9900': t('Orange'), '#ff5555': t('Red'), '#00ff00': t('Green'), '#00ffff': t('Light blue'), '#ff66ff': t('Pink') };

const WHITE_HINT = t('White background, white text turns black');

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body !== undefined && !(options.body instanceof FormData) ? { 'Content-Type': 'application/json' } : {},
            body: options.body === undefined || options.body instanceof FormData ? options.body : JSON.stringify(options.body),
        });
    } catch {
        throw Object.assign(new Error(t('Server not reachable. Editing needs a connection.')), { offline: true });
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw Object.assign(new Error(message), { status: res.status });
    }
    return res.status === 204 ? null : res.json();
}

function upload(path, file) {
    const body = new FormData();
    body.append('file', file, file.name);
    return api(path, { method: 'POST', body });
}

const canEdit = me => me.identity.roles.some(r => r === 'admin' || r === 'repertoire');

// ---------------------------------------------------------------- List

/** List of the lyrics or sheets (kind: LYRICS, SHEETS). */
export function renderTextList(app, kind) {
    const sheets = kind === SHEETS;
    let alive = true;
    setTitle(TOOLS[kind.tool].name);
    const message = h('div', { class: 'message', hidden: true });
    const list = h('ul', { class: 'setlists' });
    const search = h('input', { type: 'search', class: 'lx-search', placeholder: t('Search (title, artist, song)') });
    const actions = h('div', { class: 'upload' });
    let texts = [];
    let writable = false;
    // Sheets: the background of all sheets at once; pressed is what all of them have.
    const allWhite = [[false, t('Black')], [true, t('White')]].map(([white, label]) =>
        h('button', { type: 'button', class: 'lx-btn', 'data-white': String(white), onclick: () => setWhite(texts, white) }, label));
    const show = (lines, isError) => {
        message.replaceChildren(...[].concat(lines).flatMap((l, i) => i ? [h('br'), l] : [l]));
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !lines || lines.length === 0;
    };

    function draw() {
        const q = search.value.trim().toLowerCase();
        const shown = texts.filter(t => !q || t.title.toLowerCase().includes(q) ||
            t.songs.some(s => s.title.toLowerCase().includes(q)));
        list.replaceChildren(...shown.map(text => h('li', {},
            h('div', { class: 'setlist-info' },
                h('a', { class: 'setlist-name', href: `${kind.route}/${text.id}` }, text.title),
                h('span', { class: 'setlist-meta' },
                    text.songs.length ? t('Versions: {titles}', { titles: text.songs.map(s => s.title).join(', ') }) : t('not assigned to any version'),
                    sheets && (text.key ? ' · ' + t('key {key}', { key: text.key }) : h('span', { class: 'tag warn' }, t('Key missing'))))),
            h('div', { class: 'setlist-actions' },
                sheets && writable && h('label', { class: 'check', title: WHITE_HINT }, h('input', { type: 'checkbox', checked: text.white,
                    'aria-label': t('White background: {title}', { title: text.title }), onchange: e => setWhite([text], e.target.checked) }), t('White background')),
                h('a', { class: 'button', href: `${kind.route}/${text.id}` }, t('Open')),
                writable && h('button', { type: 'button', class: 'button danger', onclick: () => remove(text) }, t('Delete'))))));
        for (const b of allWhite) {
            b.setAttribute('aria-pressed', String(texts.length > 0 && texts.every(x => String(x.white) === b.dataset.white)));
            b.disabled = texts.length === 0;
        }
        if (shown.length === 0) list.append(h('li', { class: 'hint' }, texts.length ? t('Nothing found.') : kind.none));
    }
    search.addEventListener('input', draw);

    /** Background of one sheet or of all of them (changed = texts), stored at once. */
    async function setWhite(changed, white) {
        try {
            await api(changed === texts ? `${kind.api}/white` : `${kind.api}/${changed[0].id}/white`, { method: 'PUT', body: { white } });
            for (const x of changed) x.white = white;
            show([]);
        } catch (e) {
            show(e.message, true);
            message.scrollIntoView({ block: 'nearest' });
        }
        draw();
    }

    async function remove(text) {
        if (!await confirmDelete(kind.confirm, t('“{name}” is deleted. This cannot be undone.', { name: text.title }))) return;
        try {
            await api(`${kind.api}/${text.id}`, { method: 'DELETE' });
            texts = texts.filter(x => x.id !== text.id);
            show(t('“{name}” deleted.', { name: text.title }), false);
            draw();
        } catch (e) {
            show(e.message, true);
            message.scrollIntoView({ block: 'nearest' }); // the list can be long
        }
    }

    /** Uploads the chosen DOCX files one by one and links the new sheets to the songs of the same name. */
    async function importSheets(files) {
        const ids = [], existing = [], problems = [];
        for (const [i, file] of files.entries()) {
            show(t('Importing {i} of {n}: {name}', { i: i + 1, n: files.length, name: file.name }));
            try {
                const r = await upload('/api/sheets/import', file);
                if (r.existing) { existing.push(r.title); continue; }
                ids.push(r.id);
                if (r.notes.length) problems.push(`${r.title}: ${r.notes.map(noteText).join('; ')}.`);
            } catch (e) {
                problems.push(t('{name}: not imported ({error}).', { name: file.name, error: e.message }));
                if (e.offline) break;
            }
        }
        try {
            if (ids.length) await api('/api/sheets/link', { method: 'POST', body: { ids } });
            texts = await api(kind.api);
        } catch (e) { problems.push(e.message); }
        if (!alive) return;
        draw();
        const loose = texts.filter(t => ids.includes(t.id) && !t.songs.length).map(t => t.title);
        const noKey = texts.filter(t => ids.includes(t.id) && t.songs.length && !t.key).map(t => t.title);
        show([t('{n} newly imported, {existing} already there (not overwritten).', { n: ids.length, existing: existing.length }),
            ...(loose.length ? [t('No matching song found, please open and assign: {titles}', { titles: loose.join(', ') })] : []),
            ...(noKey.length ? [t('Please choose the key of the sheet music: {titles}', { titles: noKey.join(', ') })] : []),
            ...problems], problems.length > 0);
    }

    async function load() {
        try {
            const [me, list] = await Promise.all([api('/api/me'), api(kind.api)]);
            if (!alive) return;
            texts = list;
            writable = canEdit(me);
            if (sheets) {
                const input = h('input', { type: 'file', multiple: true, accept: '.docx' });
                const label = h('label', { class: 'button' }, t('Import DOCX sheet music'), input);
                input.addEventListener('change', async () => {
                    const files = [...input.files];
                    input.value = '';
                    if (!files.length || input.disabled) return;
                    input.disabled = true;
                    await importSheets(files);
                    input.disabled = false;
                });
                actions.replaceChildren(...(writable ? [h('a', { class: 'button primary', href: '#/sheets/new' }, kind.create), label] : []),
                    h('a', { class: 'button tool-link t-keyboard', href: TOOLS.keyboard.href }, `${TOOLS.keyboard.icon} ${TOOLS.keyboard.name}`),
                    ...(writable ? [h('span', { class: 'lx-all-white', title: WHITE_HINT }, h('span', { class: 'lx-label' }, t('Background of all sheets:')),
                        h('span', { class: 'lx-modes', role: 'group', 'aria-label': t('Background of all sheets') }, ...allWhite))] : []));
            } else if (writable) {
                const importButton = h('button', { class: 'button' }, t('Import DOCX lyrics'));
                importButton.addEventListener('click', async () => {
                    importButton.disabled = true;
                    try {
                        const r = await api('/api/texts/import', { method: 'POST' });
                        show([t('{n} newly imported, {existing} already there (not overwritten), assigned to {linked} versions.', { n: r.imported, existing: r.existing, linked: r.linked }),
                            ...(r.failed.length ? [t('Not readable: {names}', { names: r.failed.join(', ') })] : [])], r.failed.length > 0);
                        texts = await api('/api/texts');
                        draw();
                    } catch (e) { show(e.message, true); }
                    importButton.disabled = false;
                });
                actions.replaceChildren(h('a', { class: 'button primary', href: '#/lyrics/new' }, t('New lyrics')), importButton,
                    h('a', { class: 'button', href: '#/lyrics/colors' }, t('Colors')));
            } else {
                actions.replaceChildren(h('a', { class: 'button', href: '#/lyrics/colors' }, t('Colors')));
            }
            draw();
        } catch (e) {
            show(e.message, true);
        }
    }

    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS[kind.tool].name), viewButtons()),
        message, actions, search, list,
        h('footer', { class: 'hint' }, ...kind.footer)));
    load();
    return () => { alive = false; };
}

// ---------------------------------------------------------------- Colors (#/lyrics/colors)

/** Settings of the color conventions: voice labels/colors/buttons and the print color of duets.
 *  The singers' colors belong to the persons (persons.js). */
export function renderColorSettings(app) {
    let alive = true;
    let colors = null;
    let writable = false;
    const message = h('div', { class: 'message', hidden: true });
    const status = h('span', { class: 'lx-status' });
    const voices = h('div', { class: 'lx-colors' });
    const persons = h('div', { class: 'lx-colors' });
    const prints = h('div', { class: 'lx-colors print-colors' });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };

    async function save(change) {
        status.textContent = t('Saving …##now');
        try {
            colors = await api('/api/colors', { method: 'PUT', body: { voices: colors.voices, printMulti: colors.printMulti, ...change } });
            if (!alive) return;
            status.textContent = t('Saved');
            show(null);
        } catch (e) {
            status.textContent = t('Not saved');
            show(e.message, true);
        }
        draw();
    }
    const updateVoice = (key, patch) => save({ voices: colors.voices.map(v => v.key === key ? { ...v, ...patch } : v) });

    function voiceRow(v) {
        const label = h('input', { class: 'lx-color-label', value: voiceText(v.label), disabled: !writable, 'aria-label': t('Label'), style: { color: v.color } });
        label.addEventListener('change', () => { if (label.value.trim()) updateVoice(v.key, { label: voiceData(label.value.trim()) }); else label.value = voiceText(v.label); });
        return h('div', { class: 'lx-color-row' },
            h('input', { type: 'color', value: v.color, disabled: !writable, 'aria-label': t('Color {name}', { name: voiceText(v.label) }),
                onchange: e => updateVoice(v.key, { color: e.target.value }) }),
            label,
            h('label', { class: 'check' }, h('input', { type: 'checkbox', checked: v.button, disabled: !writable,
                onchange: e => updateVoice(v.key, { button: e.target.checked }) }), t('Button in the editor')));
    }
    function draw() {
        applyVoiceColors(colors);
        prints.replaceChildren(
            h('div', { class: 'lx-color-row' },
                h('input', { type: 'color', value: colors.printMulti || '#ff9900', disabled: !writable, 'aria-label': t('Print color duet/all'),
                    onchange: e => save({ printMulti: e.target.value }) }),
                h('span', { class: 'lx-color-label', style: { color: colors.printMulti || '#ff9900' } }, t('Duet / all'))));
        voices.replaceChildren(...colors.voices.filter(v => v.mode === 'voices').map(voiceRow));
        persons.replaceChildren(...colors.voices.filter(v => v.mode === 'persons').map(voiceRow));
    }

    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, homeLink(), h('a', { class: 'button', href: TOOLS.lyrics.href }, `← ${TOOLS.lyrics.name}`),
            toolButton('people', TOOLS.people.href, TOOLS.people.name),
            h('h1', {}, TOOLS.colors.name), status, viewButtons()),
        message,
        h('h2', {}, t('Voices')),
        h('p', { class: 'hint' }, t('Standard: who sings what. In the editor all lyrics have the switch “Voices / People”.')),
        voices,
        h('h2', {}, t('When everyone sings')),
        h('p', { class: 'hint' }, t('With the setting “People” every singer has their own color. Singers with a color get a button in the editor. '),
            tx('Their colors for screen and print are under {link}.', { link: h('a', { class: 't-people', href: TOOLS.people.href }, TOOLS.people.name) })),
        persons,
        h('h2', {}, t('Print color')),
        h('p', { class: 'hint' }, t('Title color in the print versions for songs with several singers.')),
        prints));

    (async () => {
        try {
            const [me, loaded] = await Promise.all([api('/api/me'), api('/api/colors')]);
            if (!alive) return;
            writable = canEdit(me);
            colors = loaded;
            draw();
            setTitle(TOOLS.colors.name);
        } catch (e) { show(e.message, true); }
    })();
    return () => { alive = false; };
}

// ---------------------------------------------------------------- Editor

/** Back to the setlist editor or Repertoire when the text was opened there, else to the list. */
function backLink(own) {
    const prev = window.svPreviousHash || '';
    const [from, tool] = /^#\/editor\/\d+/.test(prev) ? [t('Setlist'), 'setlists'] : /^#\/songs/.test(prev) ? [TOOLS.repertoire.name, 'repertoire'] : [];
    return from ? h('a', { class: `button tool-link t-${tool}`, href: prev }, `← ${from}`) : h('a', { class: 'button', href: own.href }, `← ${own.name}`);
}

/** Reads the format of an element: data attributes first, then inline styles the browser added while editing. */
function ownFormat(el, ptPx) {
    const f = {};
    const d = el.dataset || {};
    if (VOICE_RE.test(d.voice || '')) { f.voice = d.voice; f.color = ''; }
    if (/^#[0-9a-f]{6}$/i.test(d.color || '')) { f.color = d.color.toLowerCase(); f.voice = ''; }
    if (Number(d.size) > 0) f.size = Number(d.size);
    if (d.font === 'mono') f.mono = true; else if (d.font === 'normal') f.mono = false;
    if (d.b) f.bold = d.b === '1';
    if (d.i) f.italic = d.i === '1';
    if (d.u) f.underline = d.u === '1';
    const tag = el.tagName;
    if (tag === 'B' || tag === 'STRONG') f.bold = true;
    if (tag === 'I' || tag === 'EM') f.italic = true;
    if (tag === 'U') f.underline = true;
    const st = el.style;
    if (st) {
        if (st.color && !('color' in f) && !('voice' in f)) Object.assign(f, colorToFormat(st.color));
        if (st.fontSize && !('size' in f) && st.fontSize.endsWith('px') && ptPx > 0) f.size = Math.round(parseFloat(st.fontSize) / ptPx * 2) / 2;
        if (st.fontWeight && !('bold' in f)) f.bold = st.fontWeight === 'bold' || Number(st.fontWeight) >= 600;
        if (st.fontStyle && !('italic' in f)) f.italic = st.fontStyle === 'italic';
        if (st.fontFamily && !('mono' in f)) f.mono = /mono|consolas|courier/i.test(st.fontFamily);
    }
    if (tag === 'FONT' && el.getAttribute('color') && !('color' in f) && !('voice' in f)) Object.assign(f, colorToFormat(el.getAttribute('color')));
    return f;
}

function colorToFormat(css) {
    const probe = document.createElement('span');
    probe.style.color = css;
    const m = probe.style.color.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/);
    if (!m) return {};
    const [r, g, b] = m.slice(1).map(Number);
    if (r >= 0xd0 && g >= 0xd0 && b >= 0xd0) return { voice: '', color: '' };
    if (r <= 0x60 && g >= 0xc0 && b >= 0xc0) return { voice: '2', color: '' };
    return { voice: '', color: '#' + [r, g, b].map(v => v.toString(16).padStart(2, '0')).join('') };
}

const BLOCKS = new Set(['P', 'DIV', 'LI', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'BLOCKQUOTE', 'PRE']);

/** Reads the editable area into paragraphs of runs (whatever HTML the browser produced). */
function readDoc(root, ptPx) {
    const paras = [];
    let cur = null;
    const para = () => (cur ??= { align: '', size: 0, runs: [] });
    const flush = () => { if (cur) { paras.push(cur); cur = null; } };
    function walk(node, f) {
        if (node.nodeType === Node.TEXT_NODE) {
            const text = node.data.replace(/\r/g, '').replace(/\u200b/g, '');
            text.split('\n').forEach((line, i) => {
                if (i > 0) para().runs.push({ br: true });
                if (line) para().runs.push({ text: line, f });
            });
            return;
        }
        if (node.nodeType !== Node.ELEMENT_NODE) return;
        if (node.tagName === 'BR') { para().runs.push({ br: true }); return; }
        if (node.tagName === 'IMG') {
            if (node.dataset.img) para().runs.push({ img: node.dataset.img, width: Number(node.dataset.w) || 0 });
            return;
        }
        if (node.tagName === 'SCRIPT' || node.tagName === 'STYLE') return;
        const nf = { ...f, ...ownFormat(node, ptPx) };
        if (BLOCKS.has(node.tagName) && node !== root) {
            flush();
            const p = para();
            p.align = ['center', 'right', 'justify'].includes(node.dataset.align) ? node.dataset.align
                : ['center', 'right', 'justify'].includes(node.style.textAlign) ? node.style.textAlign : '';
            p.size = Number(node.dataset.size) || 0;
            for (const c of node.childNodes) walk(c, nf);
            if (cur && cur.runs.length && cur.runs[cur.runs.length - 1].br) cur.runs.pop();
            flush();
            return;
        }
        for (const c of node.childNodes) walk(c, nf);
    }
    for (const c of root.childNodes) walk(c, {});
    flush();
    return paras;
}

const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&#34;');

function formatAttrs(f) {
    let a = '';
    if (f.voice && f.voice !== '1' && VOICE_RE.test(f.voice)) a += ` data-voice="${f.voice}"`;
    if (f.color) a += ` data-color="${f.color}"`;
    if (f.size) a += ` data-size="${f.size}"`;
    if (f.mono) a += ' data-font="mono"';
    if (f.bold) a += ' data-b="1"';
    if (f.italic) a += ' data-i="1"';
    if (f.underline) a += ' data-u="1"';
    return a;
}

/** Writes paragraphs in the stored format (the server cleans it again). */
function writeDoc(paras) {
    return paras.map(p => {
        let out = '<p' + (p.align ? ` data-align="${p.align}"` : '') + (p.size ? ` data-size="${p.size}"` : '') + '>';
        let last = null;
        const runs = [];
        for (const r of p.runs) {
            if (r.img) { runs.push(last = r); continue; }
            if (!r.br && last && !last.br && !last.img && formatAttrs(last.f) === formatAttrs(r.f)) { last.text += r.text; continue; }
            last = r.br ? { br: true } : { text: r.text, f: r.f };
            runs.push(last);
        }
        for (const r of runs) {
            if (r.br) { out += '<br>'; continue; }
            if (r.img) { out += `<img data-img="${esc(r.img)}"${r.width ? ` data-w="${r.width}"` : ''}>`; continue; }
            const a = formatAttrs(r.f);
            out += a ? `<span${a}>${esc(r.text)}</span>` : esc(r.text);
        }
        if (runs.length === 0 || runs[runs.length - 1].br) out += '<br>';
        return out + '</p>';
    }).join('');
}

/** Editor of one text (kind: LYRICS, SHEETS). */
export function renderTextEditor(app, kind, idParam) {
    const sheets = kind === SHEETS;
    let alive = true;
    let text = null;          // as last saved on the server
    let dirty = false;
    let saving = false;
    let saveTimer = null;
    let conflict = false;
    let mode = Object.keys(kind.modes)[0]; // color convention or page format of this text
    let songKey = '';         // sheets: key they are written in
    let white = false;        // sheets: white background
    let colors = { voices: [], persons: [] };
    const undoStack = [], redoStack = [];

    const status = h('span', { class: 'lx-status' }, t('Loading …'));
    const message = h('div', { class: 'message', hidden: true });
    const title = h('input', { class: 'lx-title', placeholder: t('Title, artist'), 'aria-label': t('Title') });
    const doc = h('div', { class: 'lyrics-doc lx-doc', contenteditable: 'true', spellcheck: 'false' });
    const frame = h('div', { class: 'lx-frame' }, doc);
    const toolbar = h('div', { class: 'lx-toolbar' });
    const songs = h('div', { class: 'lx-songs' });
    const footer = h('div', { class: 'lx-footer' });
    const show = (content, isError) => {
        message.replaceChildren(...[].concat(content ?? []));
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = content == null;
    };
    const setStatus = s => { status.textContent = s; };
    const ptPx = () => doc.clientWidth / kind.pageWidth(mode) || 1;

    app.replaceChildren(h('div', { class: 'lx' },
        h('div', { class: 'lx-top' }, homeLink(), backLink(TOOLS[kind.tool]), title, status, viewButtons()),
        toolbar, message, frame, songs, footer));

    // --- toolbar
    const btn = (label, titleText, onclick, extra = {}) => {
        const b = h('button', { type: 'button', class: 'lx-btn', title: titleText, 'aria-label': titleText, ...extra }, label);
        // Keep the selection in the text when tapping a button.
        b.addEventListener('pointerdown', e => e.preventDefault());
        b.addEventListener('click', onclick);
        return b;
    };
    const sizeSelect = h('select', { class: 'lx-size', title: t('Text size'), 'aria-label': t('Text size') });
    // Sizes not in SIZES (imported texts) and mixed selections get an extra option.
    const otherSize = h('option', { value: '', hidden: true }, '–');
    sizeSelect.append(otherSize, ...SIZES.map(s => h('option', { value: s }, `${s} pt`)));
    sizeSelect.value = String(DEFAULT_SIZE);
    sizeSelect.addEventListener('change', () => {
        if (!sizeSelect.value) return;
        restoreSelection();
        format({ size: Number(sizeSelect.value) });
    });

    const modeButtons = Object.entries(kind.modes).map(([key, [label, hint]]) =>
        btn(label, hint, () => setMode(key),
            { class: 'lx-btn lx-mode', 'data-mode': key }));
    const voiceBar = h('span', { class: 'lx-voices' });
    const bold = btn(h('b', {}, t('B##bold')), t('Bold'), () => toggle('bold'));
    const italic = btn(h('i', {}, t('I##italic')), t('Italic'), () => toggle('italic'));
    const underline = btn(h('u', {}, 'U'), t('Underlined'), () => toggle('underline'));
    const mono = btn(t('Chords'), t('Chord font (characters of equal width)'), () => toggle('mono'), { class: 'lx-btn lx-mono' });
    // Sheets: plain colors instead of voices, and images.
    const colorSelect = h('select', { class: 'lx-size', title: t('Text color'), 'aria-label': t('Text color') });
    const otherColor = h('option', { value: '-', hidden: true }, t('other'));
    colorSelect.append(otherColor, ...Object.entries(TEXT_COLORS).map(([value, label]) => h('option', { value }, label)));
    colorSelect.addEventListener('change', () => {
        restoreSelection();
        format(colorSelect.value ? { voice: '', color: colorSelect.value } : { voice: '1', color: '' });
    });
    const imageInput = h('input', { type: 'file', accept: 'image/png,image/jpeg,image/gif,image/webp', hidden: true });
    imageInput.addEventListener('change', () => { const f = imageInput.files[0]; imageInput.value = ''; if (f) addImage(f); });
    const whiteButton = btn(t('White background'), WHITE_HINT, () => { white = !white; drawWhite(); saveWhite(); });
    /** White text is black on the white page, so the color is called like that, too. */
    function drawWhite() {
        doc.classList.toggle('white', white);
        whiteButton.setAttribute('aria-pressed', String(white));
        colorSelect.querySelector('option[value=""]').textContent = white ? t('Black') : TEXT_COLORS[''];
    }
    /** The background is stored apart from the text, at once. A new sheet gets it after it was saved for the first time. */
    async function saveWhite() {
        if (!text) return;
        const wanted = white;
        try {
            await api(`${kind.api}/${text.id}/white`, { method: 'PUT', body: { white: wanted } });
            text.white = wanted;
        } catch (e) {
            if (white === wanted) { white = !!text.white; drawWhite(); }
            show(e.message, true);
        }
    }
    const alignLeft = btn(t('Left'), t('Align left'), () => align(''));
    const alignCenter = btn(t('Center'), t('Centered'), () => align('center'));

    toolbar.append(
        h('span', { class: 'lx-modes', role: 'group', 'aria-label': kind.modesLabel }, ...modeButtons),
        voiceBar,
        h('span', { class: 'lx-sep' }),
        btn('A−', t('Smaller'), () => image ? resizeImage(-1) : format({ size: step(-1) })),
        sizeSelect,
        btn('A+', t('Larger'), () => image ? resizeImage(1) : format({ size: step(1) })),
        h('span', { class: 'lx-sep' }),
        bold, italic, underline, mono, ...(sheets ? [colorSelect, btn(t('Image'), t('Insert an image, e.g. a photo or scan of the sheet music'), () => imageInput.click()), imageInput, h('span', { class: 'lx-sep' }), whiteButton] : []),
        h('span', { class: 'lx-sep' }),
        alignLeft, alignCenter,
        h('span', { class: 'lx-sep' }),
        btn('↶', t('Undo'), undo),
        btn('↷', t('Redo'), redo),
    );

    /** Voice buttons of the current mode: the conventions, or Mehrstimmig + the singers with a color. */
    function voiceButtons() {
        const list = colors.voices.filter(v => v.mode === mode && v.button).map(v => ({ key: v.key, label: voiceText(v.label), color: v.color }));
        if (mode === 'persons') {
            for (const p of colors.persons) if (p.color && p.active) list.push({ key: 'p' + p.id, label: p.name, color: p.color });
        }
        return list;
    }
    function drawVoices() {
        for (const b of modeButtons) b.setAttribute('aria-pressed', String(b.dataset.mode === mode));
        if (sheets) { doc.dataset.page = mode; updateToolbar(); return; }
        voiceBar.replaceChildren(...voiceButtons().map(v =>
            btn(v.label, `${v.label} (${v.color})`, () => format({ voice: v.key, color: '' }),
                { class: 'lx-btn lx-voice', 'data-voice': v.key, style: { color: v.color, borderColor: v.color } })));
        if (mode === 'persons' && !voiceBar.querySelector('[data-voice^="p"]')) {
            voiceBar.append(h('a', { class: 'lx-hint', href: TOOLS.people.href }, t('Give the singers colors')));
        }
        updateToolbar();
    }
    function setMode(m) {
        if (m === mode) return;
        mode = m;
        drawVoices();
        changed();
    }

    // --- images (sheets)
    let image = null; // the tapped image: A− / A+ change its size
    function selectImage(img) {
        for (const el of doc.querySelectorAll('img.selected')) el.classList.remove('selected');
        image = img;
        image?.classList.add('selected');
        updateAlign();
    }
    doc.addEventListener('click', e => { if (canWrite) selectImage(e.target.tagName === 'IMG' ? e.target : null); });
    /** The document only has the hash of an image; the browser loads it from the server. */
    function showImages() {
        for (const img of doc.querySelectorAll('img[data-img]:not([src])')) img.src = bandUrl(`/api/sheet-images/${img.dataset.img}`);
    }
    const textWidth = () => kind.pageWidth(mode) - 56; // page without the padding of .lyrics-doc
    function resizeImage(direction) {
        snapshot();
        const width = Number(image.dataset.w) || image.clientWidth / ptPx();
        image.dataset.w = String(Math.round(Math.min(textWidth(), Math.max(30, width * (direction > 0 ? 1.1 : 1 / 1.1)))));
        applyFormat(doc);
        changed();
    }
    async function addImage(file) {
        setStatus(t('Loading image …'));
        try {
            const [{ hash }, size] = await Promise.all([upload('/api/sheet-images', file),
                createImageBitmap(file).then(b => b.width * 0.75, () => textWidth())]);
            if (!alive) return;
            snapshot();
            doc.focus();
            if (savedRange && doc.contains(savedRange.startContainer)) restoreSelection();
            else getSelection().selectAllChildren(doc.lastElementChild || doc);
            getSelection().collapseToEnd(); // after the selected text, not instead of it
            document.execCommand('insertHTML', false, `<img data-img="${hash}" data-w="${Math.round(Math.min(size, textWidth()))}">`);
            showImages();
            applyFormat(doc);
            show(null);
            changed();
        } catch (e) {
            setStatus(dirty ? t('Unsaved') : '');
            show(e.message, true);
        }
    }
    const imageFile = transfer => sheets ? [...(transfer?.files || [])].find(f => f.type.startsWith('image/')) : null;
    doc.addEventListener('drop', e => {
        const file = imageFile(e.dataTransfer);
        if (file) { e.preventDefault(); if (canWrite) addImage(file); }
    });

    // --- selection helpers
    let savedRange = null;
    document.addEventListener('selectionchange', onSelection);
    function onSelection() {
        const sel = getSelection();
        if (sel.rangeCount && doc.contains(sel.anchorNode)) {
            savedRange = sel.getRangeAt(0).cloneRange();
            updateToolbar();
        }
    }

    /** Formats of all text in the selection (the caret: the format at the caret). */
    function selectionFormats() {
        const sel = getSelection();
        if (!sel.rangeCount || !doc.contains(sel.anchorNode)) return [];
        const range = sel.getRangeAt(0);
        if (range.collapsed) return [formatAt(range.startContainer)];
        const out = [];
        const walker = document.createTreeWalker(doc, NodeFilter.SHOW_TEXT);
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
            if (!n.data.replace(/\u200b/g, '') || !range.intersectsNode(n)) continue;
            if (n === range.endContainer && range.endOffset === 0) continue;
            if (n === range.startContainer && range.startOffset >= n.length) continue;
            out.push(formatAt(n));
        }
        return out.length ? out : [formatAt(range.startContainer)];
    }
    /** Which voice button the format belongs to ("" for other colors). */
    function voiceKey(f) {
        if (f.color) return '';
        const v = !f.voice || f.voice === '1' || f.voice === 'multi' ? 'white' : f.voice === 'bg' ? '2' : f.voice;
        return v === 'white' ? (mode === 'persons' ? 'multi' : '1') : v;
    }
    /** Shows the format of the selection in the toolbar: active voice, F/K/U/Akkorde, size, alignment. */
    function updateToolbar() {
        const formats = selectionFormats();
        if (!formats.length) return;
        const common = get => {
            const v = get(formats[0]);
            return formats.every(f => get(f) === v) ? v : undefined;
        };
        const voice = common(voiceKey);
        for (const b of voiceBar.querySelectorAll('.lx-voice')) b.setAttribute('aria-pressed', String(b.dataset.voice === voice));
        for (const [b, prop] of [[bold, 'bold'], [italic, 'italic'], [underline, 'underline'], [mono, 'mono']]) {
            const v = common(f => !!f[prop]);
            b.setAttribute('aria-pressed', v === undefined ? 'mixed' : String(v));
        }
        const size = common(f => f.size || DEFAULT_SIZE);
        if (size !== undefined && SIZES.includes(size)) {
            otherSize.hidden = true;
            sizeSelect.value = String(size);
        } else {
            otherSize.textContent = size === undefined ? '–' : `${size} pt`;
            otherSize.hidden = false;
            sizeSelect.value = '';
        }
        const color = common(f => f.color || '');
        colorSelect.value = color !== undefined && color in TEXT_COLORS ? color : '-';
        updateAlign();
    }
    function updateAlign() {
        const lines = selectedLines();
        const all = value => lines.length > 0 && lines.every(p => (p.dataset.align || '') === value);
        alignLeft.setAttribute('aria-pressed', String(all('')));
        alignCenter.setAttribute('aria-pressed', String(all('center')));
    }
    /** The lines (paragraphs) the alignment applies to: the line of the tapped image, else those of the
     *  selection, also when the focus has moved on, e.g. to the title. */
    function selectedLines() {
        const lines = [...doc.children];
        if (image) return lines.filter(p => p.contains(image));
        const sel = getSelection();
        const range = sel.rangeCount && doc.contains(sel.anchorNode) ? sel.getRangeAt(0) : savedRange;
        if (!range || !doc.contains(range.startContainer)) return [];
        // Between two lines, e.g. after the text was replaced.
        if (range.collapsed && range.startContainer === doc) return lines.slice(Math.min(range.startOffset, lines.length - 1)).slice(0, 1);
        const hit = lines.filter(p => range.intersectsNode(p));
        // A triple click selects up to the start of the next line, which is not meant.
        if (hit.length > 1 && endsBefore(hit[hit.length - 1], range)) hit.pop();
        return hit;
    }
    /** Whether the range ends before the first content of the line. */
    function endsBefore(line, range) {
        if (!line.contains(range.endContainer)) return false;
        const head = document.createRange();
        head.setStart(line, 0);
        head.setEnd(range.endContainer, range.endOffset);
        return !head.toString() && !head.cloneContents().querySelector('img, br');
    }
    /** Every line is a <p>. When all text is deleted, browsers remove the last one too and then
     *  write loose text and <div>, which have no alignment. */
    function normalizeLines() {
        if (doc.firstChild && [...doc.childNodes].every(n => n.nodeName === 'P')) return;
        const sel = getSelection();
        const points = sel.rangeCount && doc.contains(sel.anchorNode)
            ? [[sel.anchorNode, sel.anchorOffset], [sel.focusNode, sel.focusOffset]] : null;
        let loose = null;
        for (const node of [...doc.childNodes]) {
            if (node.nodeName === 'P') { loose = null; continue; }
            if (BLOCKS.has(node.nodeName)) {
                const p = h('p');
                Object.assign(p.dataset, node.dataset);
                p.append(...node.childNodes);
                node.replaceWith(p);
                for (const point of points || []) if (point[0] === node) point[0] = p;
                loose = null;
                continue;
            }
            if (!loose) node.before(loose = h('p'));
            loose.append(node);
        }
        if (!doc.firstChild) doc.append(h('p', { 'data-size': DEFAULT_SIZE }, h('br')));
        applyFormat(doc);
        if (!points) return;
        for (const point of points) if (point[0] === doc) point.splice(0, 2, doc.children[Math.min(point[1], doc.children.length - 1)], 0);
        sel.setBaseAndExtent(...points[0], ...points[1]);
    }
    function restoreSelection() {
        if (!savedRange) return;
        const sel = getSelection();
        sel.removeAllRanges();
        sel.addRange(savedRange);
    }
    function formatAt(node) {
        const chain = [];
        for (let n = node?.nodeType === Node.TEXT_NODE ? node.parentElement : node; n && n !== doc.parentElement; n = n.parentElement) chain.unshift(n);
        let f = { size: DEFAULT_SIZE };
        for (const el of chain) f = { ...f, ...ownFormat(el, ptPx()) };
        return f;
    }
    function selectionInDoc() {
        const sel = getSelection();
        return sel.rangeCount && doc.contains(sel.anchorNode) && !sel.isCollapsed;
    }
    function step(dir) {
        const sizes = selectionFormats().map(f => f.size || DEFAULT_SIZE);
        const cur = dir > 0 ? Math.max(...sizes) : Math.min(...sizes);
        const i = SIZES.findIndex(s => s >= cur);
        const idx = i < 0 ? SIZES.length - 1 : (SIZES[i] === cur ? i + dir : (dir > 0 ? i : i - 1));
        return SIZES[Math.max(0, Math.min(SIZES.length - 1, idx))];
    }

    /** Applies format changes to the selection (marker technique: let the browser split the
     *  text at the selection, then turn the marker elements into formatted ones). */
    function format(change) {
        if (!selectionInDoc()) { show(t('Select text first, then format it.'), false); return; }
        show(null);
        snapshot();
        document.execCommand('styleWithCSS', false, false);
        document.execCommand('fontName', false, 'sv-marker');
        for (const el of doc.querySelectorAll('font[face="sv-marker"]')) {
            el.removeAttribute('face');
            const attrs = {};
            if ('voice' in change) { attrs.voice = change.voice; }
            if ('color' in change && change.color) { attrs.color = change.color; }
            if ('size' in change) attrs.size = String(change.size);
            if ('mono' in change) attrs.font = change.mono ? 'mono' : 'normal';
            for (const k of ['bold', 'italic', 'underline']) if (k in change) attrs[k[0]] = change[k] ? '1' : '0';
            // Inner elements must not override the new format.
            const keys = Object.keys(attrs);
            if ('voice' in change || 'color' in change) keys.push('voice', 'color');
            for (const inner of el.querySelectorAll('*')) {
                for (const k of keys) delete inner.dataset[k];
                if (keys.includes('voice')) inner.style.color = '';
                if (keys.includes('size')) inner.style.fontSize = '';
            }
            for (const [k, v] of Object.entries(attrs)) el.dataset[k] = v;
            if (attrs.voice === '1') el.dataset.voice = '1';
        }
        applyFormat(doc);
        changed();
        updateToolbar();
    }
    function toggle(prop) {
        if (!selectionInDoc()) { show(t('Select text first, then format it.'), false); return; }
        // Mixed selection: switch on for all, like word processors do.
        format({ [prop]: !selectionFormats().every(f => f[prop]) });
    }
    function align(value) {
        normalizeLines();
        const lines = selectedLines();
        if (!lines.length) { show(t('Tap a line first, then align it.'), false); return; }
        show(null);
        snapshot();
        for (const p of lines) {
            if (value) p.dataset.align = value; else delete p.dataset.align;
            p.style.textAlign = '';
        }
        changed();
        updateAlign();
    }

    // --- undo (own snapshots: formatting is done outside the browser's undo stack)
    function snapshot() {
        undoStack.push(doc.innerHTML);
        if (undoStack.length > 100) undoStack.shift();
        redoStack.length = 0;
    }
    /** Undo and redo replace all nodes. The caret stays in its line, else the next change would hit the first one. */
    function replaceContent(html) {
        const sel = getSelection();
        const path = [];
        if (sel.rangeCount && doc.contains(sel.focusNode)) {
            path.unshift(sel.focusOffset);
            for (let n = sel.focusNode; n !== doc; n = n.parentNode) path.unshift([...n.parentNode.childNodes].indexOf(n));
        }
        doc.innerHTML = html;
        savedRange = null;
        selectImage(null);
        if (!path.length) return;
        let node = doc;
        while (path.length > 1 && node.childNodes.length) node = node.childNodes[Math.min(path.shift(), node.childNodes.length - 1)];
        sel.collapse(node, Math.min(path[0], node.nodeType === Node.TEXT_NODE ? node.length : node.childNodes.length));
    }
    function undo() {
        if (!undoStack.length) return;
        redoStack.push(doc.innerHTML);
        replaceContent(undoStack.pop());
        changed();
        updateToolbar();
    }
    function redo() {
        if (!redoStack.length) return;
        undoStack.push(doc.innerHTML);
        replaceContent(redoStack.pop());
        changed();
        updateToolbar();
    }
    let typingSnapshot = null;
    doc.addEventListener('beforeinput', e => {
        if (e.inputType === 'historyUndo') { e.preventDefault(); undo(); return; }
        if (e.inputType === 'historyRedo') { e.preventDefault(); redo(); return; }
        // One undo step per typing burst.
        if (!typingSnapshot) { snapshot(); typingSnapshot = setTimeout(() => { typingSnapshot = null; }, 1000); }
    });
    doc.addEventListener('input', e => {
        if (image && !doc.contains(image)) image = null;
        if (!e.isComposing) normalizeLines(); // changing nodes would disturb the keyboard of a tablet
        applyFormat(doc);
        changed();
    });
    doc.addEventListener('keydown', e => {
        if (e.key === 'Tab') { e.preventDefault(); document.execCommand('insertText', false, '\t'); }
        const mod = e.ctrlKey || e.metaKey;
        if (image && (/^(Arrow|Page|Home|End)/.test(e.key) || !mod && e.key.length === 1)) selectImage(null); // the caret counts again
        if (mod && e.key.toLowerCase() === 'z') { e.preventDefault(); e.shiftKey ? redo() : undo(); }
        if (mod && e.key.toLowerCase() === 'y') { e.preventDefault(); redo(); }
        if (mod && e.key.toLowerCase() === 's') { e.preventDefault(); save(); }
        if (mod && e.key.toLowerCase() === 'b') { e.preventDefault(); toggle('bold'); }
        if (mod && e.key.toLowerCase() === 'i') { e.preventDefault(); toggle('italic'); }
        if (mod && e.key.toLowerCase() === 'u') { e.preventDefault(); toggle('underline'); }
    });
    // Paste as plain text: formatting from other apps would not fit the stage.
    doc.addEventListener('paste', e => {
        e.preventDefault();
        const file = imageFile(e.clipboardData);
        if (file) { addImage(file); return; }
        const plain = e.clipboardData.getData('text/plain');
        snapshot();
        document.execCommand('insertText', false, plain);
    });
    title.addEventListener('input', changed);

    // --- saving
    function changed() {
        if (!text && !title.value.trim()) { setStatus(t('Title missing')); return; }
        dirty = true;
        setStatus(t('Unsaved'));
        clearTimeout(saveTimer);
        if (!conflict) saveTimer = setTimeout(save, SAVE_DELAY_MS);
    }

    /** What is in the editor now, as the server expects it. */
    const content = () => ({ title: title.value, html: writeDoc(readDoc(doc, ptPx())), mode, ...(sheets ? { key: songKey } : {}) });
    let last = null; // content when the page was left

    async function save(force = false) {
        clearTimeout(saveTimer);
        if (!dirty || saving || (conflict && !force) || !canWrite) return;
        if (!title.value.trim()) { setStatus(t('Title missing')); title.focus(); return; }
        saving = true;
        dirty = false;
        let failed = false, rejected = false;
        setStatus(t('Saving …##now'));
        const body = { ...(last || content()), revision: text?.revision ?? 0 };
        try {
            if (text) {
                text = await api(`${kind.api}/${text.id}`, { method: 'PUT', body });
                if (sheets && body.key === songKey && alive) drawTransposes();
            } else {
                text = await api(kind.api, { method: 'POST', body });
                if (white) await saveWhite();
                if (alive) history.replaceState(null, '', `${kind.route}/${text.id}`);
                drawSongs();
                drawFooter();
            }
            if (alive) { setStatus(t('Saved')); show(null); }
        } catch (e) {
            dirty = true;
            failed = true;
            rejected = !alive && e.status >= 400 && e.status < 500; // trying again would not help
            if (e.status === 409) {
                conflict = true;
                setStatus(t('Conflict'));
                show([
                    kind.changed + ' ',
                    btnPlain(t('Load the other version (discard my changes)'), reloadText),
                    ' ',
                    btnPlain(t('Save my version'), overwrite),
                ], true);
            } else {
                setStatus(t('Not saved'));
                show(e.message, true);
            }
        }
        saving = false;
        // Also after the page was left: what was typed during the save, or a save that failed, is still to be sent.
        if (dirty && !conflict && !rejected) saveTimer = setTimeout(save, alive ? SAVE_DELAY_MS : failed ? LEFT_RETRY_MS : 0);
        else if (!alive) window.removeEventListener('beforeunload', beforeUnload);
    }
    const btnPlain = (label, fn) => h('button', { type: 'button', class: 'button', onclick: fn }, label);

    async function reloadText() {
        conflict = false;
        dirty = false;
        text = await api(`${kind.api}/${text.id}`);
        fill();
        show(null);
        setStatus(t('Reloaded'));
    }
    async function overwrite() {
        const current = await api(`${kind.api}/${text.id}`);
        text = { ...text, revision: current.revision };
        conflict = false;
        dirty = true;
        await save(true);
    }

    function fill() {
        title.value = text?.title ?? '';
        setTitle(text?.title || kind.create, TOOLS[kind.tool].name);
        mode = text?.mode in kind.modes ? text.mode : Object.keys(kind.modes)[0];
        songKey = text?.key || '';
        white = !!text?.white;
        drawWhite();
        doc.innerHTML = text?.html || `<p data-size="${DEFAULT_SIZE}"><br></p>`;
        savedRange = null;
        selectImage(null);
        showImages();
        applyFormat(doc);
        drawVoices();
        undoStack.length = redoStack.length = 0;
        drawSongs();
        drawFooter();
    }

    // --- songs (arrangements) using this text
    let arrangements = [];
    function drawSongs() {
        if (!text) { songs.replaceChildren(h('span', { class: 'hint' }, kind.assign)); return; }
        const input = h('input', { list: 'lx-arrangements', placeholder: t('Add a version …'), class: 'lx-song-input', disabled: !canWrite });
        const datalist = h('datalist', { id: 'lx-arrangements' },
            arrangements.filter(a => !text.songs.some(s => s.id === a.id)).map(a => h('option', { value: a.title })));
        input.addEventListener('change', async () => {
            const a = arrangements.find(x => x.title === input.value);
            if (!a) return;
            if (!await setSongs([...text.songs.map(s => s.id), a.id])) return;
            if (!sheets && a.texts.some(l => l.id !== text.id)) {
                show(tx('“{title}” has several lyrics now. {link} which singers use which one.', { title: a.title,
                    link: h('a', { href: `#/songs/${a.id}`, class: 't-repertoire' }, t('Choose in the repertoire')) }));
            }
        });
        songs.replaceChildren(...(sheets ? [h('span', { class: 'lx-label' }, t('Key of the sheet music:')), keySelect()] : []),
            h('span', { class: 'lx-label' }, t('Versions:')),
            ...text.songs.map(s => h('span', { class: 'lx-chip' }, s.title, sheets && h('span', { class: 'lx-plays', 'data-song': s.id }),
                canWrite && h('button', { type: 'button', title: t('Remove assignment'), 'aria-label': t('Remove {title}', { title: s.title }),
                    onclick: () => setSongs(text.songs.filter(x => x.id !== s.id).map(x => x.id)) }, '×'))),
            canWrite && input, datalist);
        if (sheets) drawTransposes();
    }
    /** Sheets: the keys each song is played in, and how far the keyboarder transposes from this sheet. */
    function drawTransposes() {
        for (const el of songs.querySelectorAll('.lx-plays')) {
            const plays = text.songs.find(s => String(s.id) === el.dataset.song)?.plays || [];
            el.textContent = plays.length ? plays.map(p => p.transpose === 0 ? p.key : `${p.key} (${formatTranspose(p.transpose)})`).join(', ') : t('no key');
        }
    }
    function keySelect() {
        const played = [...new Set([...(songKey ? [songKey] : []), ...text.songs.flatMap(s => s.plays.map(p => p.key))])];
        const group = (label, list) => list.length > 0 && h('optgroup', { label }, list.map(k => h('option', { value: k }, k)));
        const select = h('select', { class: 'lx-key', 'aria-label': t('Key of the sheet music'), disabled: !canWrite },
            h('option', { value: '' }, t('not set')), group(t('In the repertoire'), played),
            ...Object.entries(KEYS).map(([label, list]) => group(label, list.filter(k => !played.includes(k)))));
        select.value = songKey;
        select.addEventListener('change', () => { songKey = select.value; changed(); });
        return select;
    }
    async function setSongs(ids) {
        try {
            const updated = await api(`${kind.api}/${text.id}/songs`, { method: 'PUT', body: { arrangements: ids } });
            if (sheets && !songKey && updated.key) songKey = updated.key; // taken from the songs
            text = { ...text, songs: updated.songs };
            drawSongs();
            return true;
        } catch (e) { show(e.message, true); return false; }
    }

    function drawFooter() {
        if (!text || !canWrite) { footer.replaceChildren(); return; }
        footer.replaceChildren(h('button', { type: 'button', class: 'button danger', onclick: async () => {
            if (!await confirmDelete(kind.confirm, t('“{name}” is deleted. This cannot be undone.', { name: text.title }))) return;
            try {
                await api(`${kind.api}/${text.id}`, { method: 'DELETE' });
                dirty = false;
                location.hash = kind.route;
            } catch (e) { show(e.message, true); }
        } }, kind.remove));
    }

    // --- load
    let canWrite = false;
    (async () => {
        try {
            const [me, loaded, rep, loadedColors] = await Promise.all([
                api('/api/me'),
                idParam === 'new' ? null : api(`${kind.api}/${idParam}`),
                api('/api/repertoire').catch(() => ({ arrangements: [] })),
                sheets ? colors : api('/api/colors'),
            ]);
            if (!alive) return;
            colors = loadedColors;
            if (!sheets) applyVoiceColors(colors);
            canWrite = canEdit(me);
            arrangements = (rep.arrangements || []).map(a => ({ id: a.id, title: a.title, texts: a.lyricsTexts || [] }));
            text = loaded;
            fill();
            if (!canWrite) {
                doc.contentEditable = 'false';
                title.readOnly = true;
                toolbar.hidden = true;
                setStatus(t('Read only'));
            } else {
                setStatus(text ? t('Saved') : kind.create);
                if (!text) title.focus();
            }
        } catch (e) {
            setStatus('');
            show(e.message, true);
        }
    })();

    const beforeUnload = e => { if (dirty || saving) { e.preventDefault(); e.returnValue = ''; } };
    window.addEventListener('beforeunload', beforeUnload);
    return () => {
        alive = false;
        // Leaving the page saves what is pending.
        if (dirty && !conflict) {
            last = content(); // the elements are about to leave the page
            save();
        }
        document.removeEventListener('selectionchange', onSelection);
        // While something is still being sent, closing the browser asks first.
        if (!saving) window.removeEventListener('beforeunload', beforeUnload);
    };
}

export { readDoc, writeDoc };
