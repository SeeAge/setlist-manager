// Administration of the bands (#/bands), for admins: create, rename, delete, restore, choose or take over the MP3 folder.
import { locale, serverError, t, tn } from './i18n.js';
import { h } from './dom.js';
import { setTitle } from './nav.js';
import { currentBand, refreshBands, switchBand } from './bands.js';
import { api, messageBox, page } from './users.js';

/** How the sync with the Nextcloud is going. */
function cloudText(c) {
    if (c.running) return c.changes ? tn(c.changes, 'syncing, {n} change so far …', 'syncing, {n} changes so far …') : t('syncing …');
    if (c.error) return t('sync stopped: {error}', { error: serverError({ details: c.error }) });
    if (!c.syncAt) return t('waiting for the first sync …');
    const at = new Date(c.syncAt * 1000).toLocaleString(locale, { dateStyle: 'short', timeStyle: 'short' });
    return [tn(c.files, '{n} file synced', '{n} files synced'), t('last on {date}', { date: at }),
        c.problems.length && t('left out: {files}', { files: c.problems.map(p => `${p.file} (${serverError({ details: p.error })})`).join(', ') })].filter(Boolean).join(' · ');
}
const IMPORT_KEY = 'sv-band-import'; // band whose MP3s this device has started to take over
const MAX_NAME = 60; // as in internal/server/bandadmin.go

const contents = b => [tn(b.songs, '{n} song', '{n} songs'), tn(b.setlists, '{n} setlist', '{n} setlists'), tn(b.users, '{n} user', '{n} users')].join(' · ');

/** The MP3 folder of a band as shown in the list. */
const folderText = b => b.folder === '.' ? t('the whole music folder') : b.folder || b.otherFolder || t('none, all MP3s are in the app');
const megabytes = bytes => Math.ceil(bytes / 2 ** 20).toLocaleString(locale);

export function renderBands(app) {
    const [box, say] = messageBox();
    const list = h('ul', { class: 'setlists' }, h('li', { class: 'hint' }, t('Loading …')));
    const formSlot = h('div', {});
    const add = h('button', { type: 'button', class: 'button primary', hidden: true, onclick: () => openNameForm(null) }, t('+ Band'));
    const deletedList = h('ul', { class: 'setlists' });
    const deleted = h('section', { hidden: true }, h('h2', {}, t('Deleted bands')),
        h('p', { class: 'hint' }, t('The data is still on the server and can be restored completely.')), deletedList);
    const root = h('div', {}, box,
        h('p', { class: 'hint' }, t('Every band has its own repertoire with people, lyrics, sheet music and setlists. Administrators see all bands.')),
        formSlot, h('p', {}, add), list, deleted);

    // The header names the current band, so it is drawn again after every change.
    const draw = () => { setTitle(t('Bands')); app.replaceChildren(page(t('Bands'), root)); };

    let music = true; // there is a music folder to choose from
    let timer = 0; // keeps the state of the sync up to date
    async function reload() {
        let state;
        try { state = await api('/api/bands/manage'); } catch (e) {
            list.replaceChildren();
            say(e.message, true);
            return;
        }
        add.hidden = false;
        music = state.music;
        const busy = state.bands.find(b => b.importing);
        list.replaceChildren(...state.bands.map(b => row(b, busy)));
        // Started here, but the page was left before the end: show what came of it.
        const started = state.bands.find(b => b.id === localStorage.getItem(IMPORT_KEY));
        if (busy || started) followImport(busy || started);
        clearTimeout(timer);
        const syncing = state.bands.some(b => b.cloud?.folder && (b.cloud.running || !b.cloud.syncAt && !b.cloud.error));
        timer = setTimeout(() => { if (root.isConnected) reload(); }, syncing ? 2000 : 30000);
        deletedList.replaceChildren(...state.deleted.map(deletedRow));
        deleted.hidden = !state.deleted.length;
    }

    /** Sends a change and shows the result; false if it failed. */
    async function change(path, options, done) {
        const buttons = [...root.querySelectorAll('button')].filter(b => !b.disabled);
        buttons.forEach(b => { b.disabled = true; });
        try {
            const result = await api(path, options);
            formSlot.replaceChildren();
            await refreshBands();
            say(done(result));
            return true;
        } catch (e) {
            say(e.message, true);
            return false;
        } finally {
            buttons.forEach(b => { b.disabled = false; });
            if (root.isConnected) {
                draw();
                await reload();
                box.scrollIntoView({ block: 'nearest' });
            }
        }
    }

    /** busy: a band is taking over its MP3s, the others wait so that its result stays in view. */
    function row(b, busy) {
        const current = b.id === currentBand().id;
        return h('li', {},
            h('div', { class: 'setlist-info' },
                h('span', { class: 'setlist-name' }, b.name, current && t(' (open)')),
                h('span', { class: 'setlist-meta' }, contents(b)),
                h('span', { class: 'setlist-meta' }, t('MP3 folder: {folder}', { folder: folderText(b) })),
                b.cloud?.folder && h('span', { class: 'setlist-meta' }, t('Nextcloud: {folder}', { folder: b.cloud.folder }), ' · ', cloudText(b.cloud))),
            h('div', { class: 'setlist-actions' },
                !current && h('button', { type: 'button', class: 'button', onclick: () => switchBand(b.id) }, t('Open')),
                h('button', { type: 'button', class: 'button', onclick: () => openNameForm(b) }, t('Rename')),
                // A band that still has a folder can always give it up.
                music || b.folder || b.otherFolder ? h('button', { type: 'button', class: 'button', onclick: () => openFolderForm(b) }, t('MP3 folder'))
                    : h('button', { type: 'button', class: 'button', disabled: true, title: t('There is no music folder on the server (SV_HOST_MUSIC). It is not needed: all MP3s are in the app.') }, t('MP3 folder')),
                (b.folder || b.otherFolder) && h('button', { type: 'button', class: 'button', disabled: Boolean(busy), onclick: () => openImportForm(b) }, t('Take over MP3s')),
                b.cloud?.folder && h('button', {
                    type: 'button', class: 'button', disabled: b.cloud.running, title: t('Sync the MP3s with the Nextcloud now'),
                    onclick: () => change(`/api/bands/${b.id}/cloud`, { method: 'POST' }, () => ''), // the row shows how it is going
                }, b.cloud.running ? t('syncing …') : t('Sync Nextcloud')),
                b.cloud && h('button', { type: 'button', class: 'button', onclick: () => openCloudForm(b) }, t('Nextcloud')),
                b.first ? h('button', { type: 'button', class: 'button danger', disabled: true, title: t('The first band cannot be deleted.') }, t('Delete'))
                    : h('button', { type: 'button', class: 'button danger', onclick: () => openDeleteForm(b) }, t('Delete'))));
    }

    function deletedRow(d) {
        const at = new Date(d.deletedAt * 1000).toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' });
        return h('li', {},
            h('div', { class: 'setlist-info' },
                h('span', { class: 'setlist-name' }, d.name), h('span', { class: 'setlist-meta' }, t('deleted on {date}', { date: at }))),
            h('div', { class: 'setlist-actions' }, h('button', {
                type: 'button', class: 'button',
                onclick: () => change(`/api/bands/deleted/${encodeURIComponent(d.folder)}/restore`, { method: 'POST' }, r => t('“{name}” restored.', { name: r.name })),
            }, t('Restore'))));
    }

    function showForm(form, input) {
        say('');
        formSlot.replaceChildren(form);
        form.scrollIntoView({ block: 'nearest' });
        input.focus();
    }
    const cancel = () => h('button', { type: 'button', class: 'button', onclick: () => { formSlot.replaceChildren(); say(''); } }, t('Cancel'));

    function openNameForm(b) {
        const name = h('input', { type: 'text', autocomplete: 'off', maxlength: MAX_NAME, required: true, value: b?.name || '' });
        showForm(h('form', {
            class: 'ed-new', onsubmit: e => {
                e.preventDefault();
                const options = { method: b ? 'PUT' : 'POST', body: { name: name.value } };
                if (b) change(`/api/bands/${b.id}`, options, r => t('“{old}” is now called “{name}”.', { old: b.name, name: r.name }));
                else change('/api/bands', options, r => [t('“{name}” created. “Open” switches to it; it is best to add the people there first.', { name: r.name }),
                    music ? t('MP3s can be uploaded under “Audio”; to use an existing folder, choose “MP3 folder” here.') : t('MP3s can be uploaded under “Audio”.')]);
            },
        }, h('h2', {}, b ? t('Rename {name}', { name: b.name }) : t('New band')),
            h('div', { class: 'ed-fields' }, h('label', {}, t('Name'), name)),
            h('div', { class: 'setlist-actions' }, h('button', { type: 'submit', class: 'button primary' }, b ? t('Rename') : t('Create')), cancel())), name);
    }

    /** Goes through folders on the server, one level at a time. path: where to ask, top: name of the uppermost folder. */
    function folderBrowser(path, top, use) {
        const where = h('p', {});
        const folders = h('div', { class: 'setlist-actions' });
        const browser = { where, folders, open: null };
        browser.go = async folder => {
            let found;
            where.textContent = t('Loading …');
            try { found = await api(`${path}?in=${encodeURIComponent(folder)}`); } catch (e) {
                // The chosen folder may be gone: start at the top.
                if (folder !== '.') { await browser.go('.'); return; }
                where.textContent = e.message;
                return;
            }
            const open = browser.open = found.folder;
            const inside = open === '.' ? '' : `${open}/`;
            where.textContent = `${open === '.' ? top : open} (${tn(found.files, '{n} audio file directly in it', '{n} audio files directly in it')})`;
            folders.replaceChildren(...[
                open !== '.' && h('button', { type: 'button', class: 'button', onclick: () => browser.go(open.includes('/') ? open.slice(0, open.lastIndexOf('/')) : '.') }, t('↑ Up')),
                ...found.folders.map(name => h('button', { type: 'button', class: 'button', onclick: () => browser.go(inside + name) }, name)),
            ].filter(Boolean));
            use.disabled = false;
        };
        return browser;
    }

    async function openFolderForm(b) {
        const heading = h('h2', {}, t('MP3 folder of {name}', { name: b.name }));
        const use = h('button', { type: 'submit', class: 'button primary', disabled: true }, t('Use this folder'));
        const browser = folderBrowser('/api/bands/folders', t('Music folder'), use);
        const choose = folder => change(`/api/bands/${b.id}/folder`, { method: 'PUT', body: { folder } }, r => folder
            ? t('MP3 folder of “{name}” chosen: {files} files, {linked} songs linked.', { name: b.name, files: r.files, linked: r.linked })
            : t('“{name}” now only uses the MP3s in the app.', { name: b.name }));
        showForm(h('form', { class: 'ed-new', onsubmit: e => { e.preventDefault(); if (browser.open) choose(browser.open); } },
            heading,
            h('p', { class: 'hint' }, t('The app only reads this folder, including its subfolders. Several bands may use the same one.')),
            browser.where, browser.folders,
            h('div', { class: 'setlist-actions' }, use,
                (b.folder || b.otherFolder) && h('button', { type: 'button', class: 'button', onclick: () => choose('') }, t('No folder')), cancel())), use);
        await browser.go(b.folder || '.');
    }

    async function openCloudForm(b) {
        const heading = h('h2', {}, t('Sync the MP3s of {name} with the Nextcloud', { name: b.name }));
        if (b.folder || b.otherFolder) {
            const close = cancel();
            showForm(h('div', { class: 'ed-new' }, heading,
                h('p', {}, t('This band still uses an MP3 folder. First bring its files into the app with “Take over MP3s”.')), h('div', { class: 'setlist-actions' }, close)), close);
            return;
        }
        const path = `/api/bands/${b.id}/cloud`;
        const use = h('button', { type: 'submit', class: 'button primary', disabled: true }, b.cloud.folder ? t('Use this folder') : t('Sync with this folder'));
        const browser = folderBrowser(`${path}/folders`, t('All files of the account'), use);
        showForm(h('form', { class: 'ed-new', onsubmit: e => {
            e.preventDefault();
            if (browser.open) change(path, { method: 'PUT', body: { folder: browser.open } }, () => t('“{name}” is now synced with “{folder}”.', { name: b.name, folder: browser.open }));
        } }, heading,
        h('p', {}, t('Uploading, renaming, changing and deleting an MP3 in the app or in the Nextcloud then happens on the other side too, within a few minutes. This includes transposed recordings.')),
        h('p', { class: 'hint' }, t('The first sync brings both sides together and deletes nothing. After that, what you delete on one side is deleted on the other without asking.')),
        browser.where, browser.folders,
        h('div', { class: 'setlist-actions' }, use,
            b.cloud.folder && h('button', { type: 'button', class: 'button', onclick: () => change(path, { method: 'POST' }, () => '') }, t('Sync now')),
            b.cloud.folder && h('button', { type: 'button', class: 'button', onclick: () => change(path, { method: 'PUT', body: { folder: '' } }, () => t('“{name}” is no longer synced. All files stay on both sides.', { name: b.name })) }, t('Stop syncing')),
            cancel())), use);
        await browser.go(b.cloud.folder || '.');
    }

    function openImportForm(b) {
        const submit = h('button', { type: 'submit', class: 'button primary' }, t('Take over'));
        showForm(h('form', {
            class: 'ed-new', onsubmit: async e => {
                e.preventDefault();
                submit.disabled = true;
                try { await api(`/api/bands/${b.id}/import`, { method: 'POST' }); } catch (err) {
                    submit.disabled = false;
                    say(err.message, true);
                    return;
                }
                localStorage.setItem(IMPORT_KEY, b.id);
                formSlot.replaceChildren();
                await reload(); // follows it
            },
        }, h('h2', {}, t('Take over the MP3s of {name}', { name: b.name })),
            h('p', {}, t('All files of the MP3 folder “{folder}” are copied into the app, including its subfolders. After that the band only uses the copies, and they can be renamed and deleted under “Audio”.', { folder: folderText(b) })),
            h('p', {}, t('MP3s that songs use and that now lie elsewhere in the music folder are looked for by name and copied too.')),
            h('p', { class: 'hint' }, t('The MP3 folder itself is only read and stays as it is. The files need the same space on the server once more.')),
            h('div', { class: 'setlist-actions' }, submit, cancel())), submit);
    }

    /** Shows how far taking over the MP3s of a band is, and what came of it. */
    let following = '';
    async function followImport(b) {
        if (following) return;
        following = b.id;
        let state = null;
        while (root.isConnected) {
            try { state = await api(`/api/bands/${b.id}/import`); } catch { state = null; } // the connection may come back
            if (!root.isConnected) return;
            if (state && !state.running) break;
            if (state) {
                say(state.files ? t('Taking over the MP3s of “{name}”: {copied} of {files} ({size} MB in total). You can leave this page meanwhile.',
                    { name: b.name, copied: state.copied, files: state.files, size: megabytes(state.bytes) })
                    : t('Looking for the MP3s of “{name}” …', { name: b.name }));
            }
            await new Promise(resolve => { setTimeout(resolve, 1000); });
        }
        following = '';
        if (!root.isConnected) return;
        if (localStorage.getItem(IMPORT_KEY) === b.id) localStorage.removeItem(IMPORT_KEY);
        if (state.done) {
            say([t('MP3s of “{name}” taken over: {files} files, {linked} linked with songs.', { name: b.name, files: state.files, linked: state.linked }),
                state.found.length > 0 && t('From elsewhere in the music folder: {files}', { files: state.found.join(' · ') }),
                state.missing.length > 0 && t('Songs still without a file: {files}', { files: state.missing.join(' · ') })].filter(Boolean));
        } else {
            say([state.error ? serverError({ details: state.error }) : t('Taking over the MP3s was interrupted. Please start it again.'),
                state.failed.length > 0 && t('Not readable: {files}', { files: state.failed.join(' · ') })].filter(Boolean), true);
        }
        reload();
    }

    function openDeleteForm(b) {
        const name = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', required: true });
        const submit = h('button', { type: 'submit', class: 'button danger', disabled: true }, t('Delete band'));
        name.addEventListener('input', () => { submit.disabled = name.value.trim() !== b.name; });
        showForm(h('form', {
            class: 'ed-new', onsubmit: e => {
                e.preventDefault();
                change(`/api/bands/${b.id}?name=${encodeURIComponent(name.value.trim())}`, { method: 'DELETE' },
                    () => t('“{name}” deleted. It can be restored under “Deleted bands”.', { name: b.name }));
            },
        }, h('h2', {}, t('Delete {name}', { name: b.name })),
            h('p', {}, t('The band and all its data disappear for all users: {contents}.', { contents: contents(b) })),
            b.users > 0 && h('p', {}, t('Its users then have no access until you give them another band or restore this one.')),
            h('div', { class: 'ed-fields' }, h('label', {}, t('Enter the name to confirm: {name}', { name: b.name }), name)),
            h('div', { class: 'setlist-actions' }, submit, cancel())), name);
    }

    draw();
    reload();
}
