// “My exercises” on the page “My account”: audio files that only this user has, as a playlist in the Android app and
// in player apps (internal/server/exercises.go).
import { serverError, t, tn } from './i18n.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { formatBytes } from './player-core.js';
import { fetchSession, serverFetch } from './session.js';

const AUDIO_TYPES = '.mp3,.m4a,.aac,.ogg,.opus,.wav,.flac';

/** The section; api and messageBox are those of users.js. */
export function exercises(api, messageBox) {
    const [box, say] = messageBox(); // its own one: the section can be far below the top of the page
    const name = h('input', { type: 'text', maxlength: 60, required: true, onchange: () => {
        if (name.value.trim()) run(() => api('/api/exercises', { method: 'PUT', body: { name: name.value } }));
        else load();
    } });
    const nameRow = h('div', { class: 'ed-fields', hidden: true }, h('label', {}, t('Name of the playlist'), name));
    const rows = h('ol', { class: 'exercises', hidden: true });
    const picker = h('input', { type: 'file', multiple: true, accept: AUDIO_TYPES, hidden: true, onchange: () => {
        // By name, because the order of a file dialog is not the one it shows.
        const files = [...picker.files].sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
        picker.value = '';
        if (files.length) uploadAll(files);
    } });
    const uploadBtn = h('button', { type: 'button', class: 'button', onclick: () => picker.click() }, t('Upload MP3s'));
    const audio = new Audio();
    let playing = 0; // ID of the exercise
    for (const event of ['play', 'pause', 'ended']) audio.addEventListener(event, marks);
    audio.addEventListener('error', () => { if (playing) say(t('This file cannot be played here.'), true); playing = 0; marks(); });
    window.addEventListener('hashchange', () => audio.pause(), { once: true }); // leaving the page

    function marks() {
        for (const b of rows.querySelectorAll('.ex-play')) {
            const on = Number(b.dataset.id) === playing && !audio.paused;
            b.textContent = on ? '❚❚' : '▶';
            b.title = on ? t('Pause') : t('Play');
            b.setAttribute('aria-label', b.title);
        }
    }

    function toggle(id, base) {
        if (playing !== id) {
            playing = id;
            audio.src = `${base}/api/media/${id}`;
        } else if (!audio.paused) { audio.pause(); return; }
        say('');
        audio.play().catch(() => { }); // reported by the event "error"
    }

    /** A change, then the list as the server has it, also after an error. */
    async function run(change, done = '') {
        let error = '';
        rows.inert = uploadBtn.disabled = true;
        try { await change(); } catch (e) { error = e.message; }
        try { await load(); } catch (e) { error ||= e.message; }
        rows.inert = uploadBtn.disabled = false;
        say(error || done, !!error);
    }

    async function uploadAll(files) {
        const failed = [];
        let done = 0;
        await run(async () => {
            for (const [i, file] of files.entries()) {
                say(t('Uploading {n} of {total}: {name}', { n: i + 1, total: files.length, name: file.name }));
                try {
                    const q = new URLSearchParams({ name: file.name, list: t('Warm-up') });
                    const res = await serverFetch('/api/exercises?' + q, { method: 'POST', body: file }).catch(() => { throw new Error(t('Server not reachable.')); });
                    if (!res.ok) throw new Error(serverError(await res.json().catch(() => null), res.status));
                    done++;
                } catch (e) { failed.push(`${file.name}: ${e.message}`); }
            }
            if (failed.length) throw new Error(t('Not uploaded: {files}', { files: failed.join(' · ') }));
        });
        if (!failed.length) say(tn(done, '{n} file uploaded', '{n} files uploaded'));
    }

    async function load() {
        const list = await api('/api/exercises');
        const all = list.exercises;
        name.value = list.name || t('Warm-up');
        nameRow.hidden = rows.hidden = !all.length;
        const move = (i, to) => {
            const ids = all.map(e => e.id);
            ids.splice(to, 0, ...ids.splice(i, 1));
            run(() => api('/api/exercises', { method: 'PUT', body: { ids } }));
        };
        rows.replaceChildren(...all.map((e, i) => {
            const title = h('input', { type: 'text', maxlength: 200, value: e.title, 'aria-label': t('Name of the exercise'), onchange: () => {
                if (title.value.trim()) run(() => api(`/api/exercises/${e.id}`, { method: 'PUT', body: { title: title.value } }));
                else title.value = e.title;
            } });
            return h('li', {},
                h('button', { type: 'button', class: 'icon ex-play', 'data-id': e.id, onclick: () => toggle(e.id, list.base) }),
                title,
                h('span', { class: 'hint' }, formatBytes(e.size)),
                h('button', { type: 'button', class: 'icon', title: t('Move up'), 'aria-label': t('Move up'), disabled: i === 0, onclick: () => move(i, i - 1) }, '↑'),
                h('button', { type: 'button', class: 'icon', title: t('Move down'), 'aria-label': t('Move down'), disabled: i === all.length - 1, onclick: () => move(i, i + 1) }, '↓'),
                h('button', { type: 'button', class: 'icon', title: t('Delete'), 'aria-label': t('Delete'), onclick: async () => {
                    if (!await confirmDelete(t('Delete exercise?'), t('“{name}” is deleted from the server. This cannot be undone.', { name: e.title }))) return;
                    if (playing === e.id) { audio.pause(); playing = 0; }
                    run(() => api(`/api/exercises/${e.id}`, { method: 'DELETE' }));
                } }, '×'));
        }));
        marks();
    }

    fetchSession().then(info => { if (info?.loginRequired) load().catch(e => say(e.message, true)); });
    return h('section', { class: 'ed-new' }, h('h2', {}, t('My exercises')),
        h('p', { class: 'hint' }, t('Your own audio files, for example to warm up your voice. They appear as a playlist in the Android app, in Android Auto and in player apps. Only you can see and hear them, administrators cannot either.')),
        box, nameRow, rows, h('div', { class: 'setlist-actions' }, uploadBtn, picker));
}
