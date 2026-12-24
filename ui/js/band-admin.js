// Administration of the bands (#/bands), for admins: create, rename, delete, restore, choose the MP3 folder.
import { locale, t, tn } from './i18n.js';
import { h } from './dom.js';
import { setTitle } from './nav.js';
import { currentBand, refreshBands, switchBand } from './bands.js';
import { api, messageBox, page } from './users.js';

const MAX_NAME = 60; // as in internal/server/bandadmin.go

const contents = b => [tn(b.songs, '{n} song', '{n} songs'), tn(b.setlists, '{n} setlist', '{n} setlists'), tn(b.users, '{n} user', '{n} users')].join(' · ');

/** The MP3 folder of a band as shown in the list. */
const folderText = b => b.folder === '.' ? t('the whole music folder') : b.folder || b.otherFolder || t('none, only uploaded MP3s');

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

    async function reload() {
        let state;
        try { state = await api('/api/bands/manage'); } catch (e) {
            list.replaceChildren();
            say(e.message, true);
            return;
        }
        add.hidden = false;
        list.replaceChildren(...state.bands.map(row));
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

    function row(b) {
        const current = b.id === currentBand().id;
        return h('li', {},
            h('div', { class: 'setlist-info' },
                h('span', { class: 'setlist-name' }, b.name, current && t(' (open)')),
                h('span', { class: 'setlist-meta' }, contents(b)),
                h('span', { class: 'setlist-meta' }, t('MP3 folder: {folder}', { folder: folderText(b) }))),
            h('div', { class: 'setlist-actions' },
                !current && h('button', { type: 'button', class: 'button', onclick: () => switchBand(b.id) }, t('Open')),
                h('button', { type: 'button', class: 'button', onclick: () => openNameForm(b) }, t('Rename')),
                h('button', { type: 'button', class: 'button', onclick: () => openFolderForm(b) }, t('MP3 folder')),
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
                    t('MP3s can be uploaded under “Audio”; to use an existing folder, choose “MP3 folder” here.')]);
            },
        }, h('h2', {}, b ? t('Rename {name}', { name: b.name }) : t('New band')),
            h('div', { class: 'ed-fields' }, h('label', {}, t('Name'), name)),
            h('div', { class: 'setlist-actions' }, h('button', { type: 'submit', class: 'button primary' }, b ? t('Rename') : t('Create')), cancel())), name);
    }

    /** Goes through the folders of the music folder, one level at a time. */
    async function openFolderForm(b) {
        const heading = h('h2', {}, t('MP3 folder of {name}', { name: b.name }));
        const where = h('p', {});
        const folders = h('div', { class: 'setlist-actions' });
        const use = h('button', { type: 'submit', class: 'button primary', disabled: true }, t('Use this folder'));
        let open = null;
        const choose = folder => change(`/api/bands/${b.id}/folder`, { method: 'PUT', body: { folder } }, r => folder
            ? t('MP3 folder of “{name}” chosen: {files} files, {linked} songs linked.', { name: b.name, files: r.files, linked: r.linked })
            : t('“{name}” now only uses uploaded MP3s.', { name: b.name }));
        const go = async folder => {
            let found;
            try { found = await api(`/api/bands/folders?in=${encodeURIComponent(folder)}`); } catch (e) {
                // The chosen folder may be gone: start at the top.
                if (folder !== '.') { await go('.'); return; }
                where.textContent = e.message;
                return;
            }
            open = found.folder;
            const inside = open === '.' ? '' : `${open}/`;
            where.textContent = `${open === '.' ? t('Music folder') : open} (${tn(found.files, '{n} audio file directly in it', '{n} audio files directly in it')})`;
            folders.replaceChildren(...[
                open !== '.' && h('button', { type: 'button', class: 'button', onclick: () => go(open.includes('/') ? open.slice(0, open.lastIndexOf('/')) : '.') }, t('↑ Up')),
                ...found.folders.map(name => h('button', { type: 'button', class: 'button', onclick: () => go(inside + name) }, name)),
            ].filter(Boolean));
            use.disabled = false;
        };
        showForm(h('form', { class: 'ed-new', onsubmit: e => { e.preventDefault(); if (open) choose(open); } },
            heading,
            h('p', { class: 'hint' }, t('The app only reads this folder, including its subfolders. Several bands may use the same one.')),
            where, folders,
            h('div', { class: 'setlist-actions' }, use,
                (b.folder || b.otherFolder) && h('button', { type: 'button', class: 'button', onclick: () => choose('') }, t('No folder')), cancel())), use);
        await go(b.folder || '.');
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
