// Audio (#/audio): the repertoire with one column per kind of recording (original, transposed, rehearsal ...),
// played right on the page. Files are only linked here, never changed.
// Viewing and listening work for everyone signed in, changes need the role repertoire (or admin).
import { serverError, t, tn } from './i18n.js';
import { h } from './dom.js';
import { bandUrl } from './bands.js';
import { serverFetch } from './session.js';
import { TOOLS, homeLink, repertoireLink, setTitle, toolButton, viewButtons } from './nav.js';
import { KINDS, formatTime, searchSongs, startVolume } from './player-core.js';
import { VOLUME_KEY, icon, setIcon } from './player.js';

const MAX_STEPS = 100;
const MAX_FILES = 100; // shown at once when choosing a file

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable. The audio page needs a connection.'));
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw Object.assign(new Error(message), { status: res.status });
    }
    return { data: res.status === 204 ? null : await res.json(), step: Number(res.headers.get('Undo-Step')) };
}

const fileName = path => path.replace(/^.*\//, '').replace(/\.\w{3,4}$/, '');

export function renderAudio(app) {
    let alive = true;
    let editable = false;
    let songs = [], files = null;       // files: not assigned to any song; null = not loaded
    const undo = [], redo = [];         // own changes on this page: { id, label }, see internal/editor/undo.go
    let busy = false;
    let playing = null;                 // { song, rec }

    const message = h('div', { class: 'message', hidden: true });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };
    const status = h('span', { class: 'lx-status', role: 'status' });
    const undoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(true) }, t('↶ Undo'));
    const redoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(false) }, t('↷ Redo'));
    const search = h('input', { type: 'search', class: 'sb-search', placeholder: t('Search: title, artist, file'), 'aria-label': t('Search: title, artist, file'), oninput: () => draw() });
    const count = h('span', { class: 'hint' });
    const body = h('tbody');
    const table = h('table', { class: 'au-table', hidden: true },
        h('thead', {}, h('tr', {}, h('th', {}, t('Song')), Object.values(KINDS).map(k => h('th', {}, k)))), body);
    const unassigned = h('div');

    function updateSteps() {
        undoBtn.hidden = redoBtn.hidden = !editable;
        undoBtn.disabled = busy || !undo.length;
        redoBtn.disabled = busy || !redo.length;
        undoBtn.title = t('Undo (Ctrl+Z)') + (undo.length ? ` – ${undo.at(-1).label}` : '');
        redoBtn.title = t('Redo (Ctrl+Y)') + (redo.length ? ` – ${redo.at(-1).label}` : '');
    }

    async function load() {
        songs = (await api('/api/recordings')).data;
        // Without a readable MP3 folder the page still shows what is assigned.
        try { files = (await api('/api/recordings/unassigned')).data; } catch (e) { files = null; if (alive) show(e.message, true); }
    }

    /** Runs a change and shows the new state. job returns the text for the status. Returns whether it worked. */
    async function change(job) {
        if (busy) return false;
        busy = true;
        status.textContent = t('Saving …##now');
        updateSteps();
        let ok = false;
        try {
            show('');
            const text = await job();
            ok = true;
            await load();
            if (alive) status.textContent = text;
        } catch (e) {
            if (alive) { show(e.message, true); status.textContent = ok ? '' : t('Not saved'); }
        }
        busy = false;
        if (alive) { draw(); updateSteps(); }
        return ok;
    }

    const send = (label, path, options) => change(async () => {
        const { step } = await api(path, options);
        if (step) undo.push({ id: step, label });
        if (undo.length > MAX_STEPS) undo.shift();
        redo.length = 0;
        return t('Saved');
    });
    const assign = (label, list) => send(label, '/api/recordings', { method: 'POST', body: list });

    function stepBack(back) {
        const [from, to] = back ? [undo, redo] : [redo, undo];
        if (!editable || busy || !from.length) return;
        change(async () => {
            const step = from.pop();
            try {
                const { data } = await api('/api/songs/undo', { method: 'POST', body: { step: step.id } });
                if (data.step) to.push({ id: data.step, label: step.label });
            } catch (e) {
                if (!e.status || e.status >= 500) from.push(step); // try again later
                if (e.status === 404) from.length = 0; // server restarted: the older steps are gone too
                throw new Error(back ? t('Undo not possible ({step}): {error}', { step: step.label, error: e.message })
                    : t('Redo not possible ({step}): {error}', { step: step.label, error: e.message }));
            }
            return back ? t('Undone: {step}', { step: step.label }) : t('Redone: {step}', { step: step.label });
        });
    }

    // ------------------------------------------------------------ table

    const isPlaying = (song, rec) => playing?.song.id === song.id && playing.rec.mediaId === rec.mediaId;

    function recording(song, rec) {
        const name = rec.label || fileName(rec.path);
        return h('div', { class: 'au-rec' + (isPlaying(song, rec) ? ' current' : '') },
            h('button', {
                type: 'button', class: 'au-play', disabled: !rec.linked, title: rec.linked ? rec.path : t('File not found: {path}', { path: rec.path }),
                'aria-label': t('Play {song}: {name}', { song: song.title, name }), onclick: () => play(song, rec),
            }, h('span', { 'aria-hidden': 'true' }, isPlaying(song, rec) && !audio.paused ? '❚❚' : '▶\uFE0E'), h('span', { class: 'au-name' }, name)),
            rec.default && song.recordings.length > 1 && h('span', { class: 'au-default', title: t('Plays in Practice unless you choose another recording there') }, '★'),
            !rec.linked && h('span', { class: 'tag warn' }, t('missing')),
            editable && h('button', { type: 'button', class: 'au-more', title: t('Edit recording'), 'aria-label': t('Edit recording'), onclick: () => editDialog(song, rec) }, '⋯'));
    }

    function draw() {
        const active = songs.filter(s => s.active);
        const rows = searchSongs(active, search.value);
        count.textContent = rows.length === active.length ? tn(rows.length, '{n} song', '{n} songs') : t('{n} of {total} songs', { n: rows.length, total: active.length });
        table.hidden = false;
        body.replaceChildren(...rows.map(song => h('tr', {},
            h('th', { scope: 'row', title: song.artist }, song.title),
            Object.keys(KINDS).map(kind => {
                const recs = song.recordings.filter(r => r.kind === kind).map(r => recording(song, r));
                const add = editable && files && h('button', {
                    type: 'button', class: 'au-add', title: t('Add recording: {kind}', { kind: KINDS[kind] }),
                    'aria-label': t('Add recording: {kind}', { kind: KINDS[kind] }), onclick: () => addDialog({ song, kind }),
                }, '+');
                if (add && recs.length) recs.at(-1).append(add); // in the last line, so the row does not get higher
                return h('td', {}, recs.length ? recs : add);
            }))));
        drawUnassigned();
    }

    /** Files of the MP3 folder without a song. Most of them can be told by their name, those are assigned in one go. */
    function drawUnassigned() {
        if (!editable || !files?.length) { unassigned.replaceChildren(); return; }
        const title = id => songs.find(s => s.id === id)?.title;
        const entries = f => f.songs.map(id => ({ arrangementId: id, path: f.path, kind: f.kind, label: f.label || '' }));
        const known = files.filter(f => f.songs.length);
        const open = unassigned.querySelector('details')?.open;
        const row = f => h('li', {},
            h('span', { class: 'au-path' }, f.path),
            f.songs.length > 0 && h('span', { class: 'au-guess' }, '→ ', f.songs.map(title).join(', '), ' · ', KINDS[f.kind], f.label ? ` · ${f.label}` : ''),
            h('span', { class: 'au-actions' },
                f.songs.length > 0 && h('button', { type: 'button', class: 'button small', onclick: () => assign(fileName(f.path), entries(f)) }, t('Assign')),
                h('button', { type: 'button', class: 'button small', onclick: () => addDialog({ file: f }) }, f.songs.length ? t('Other …') : t('Assign …'))));
        unassigned.replaceChildren(h('details', { class: 'au-files', open },
            h('summary', {}, tn(files.length, '{n} file without a song', '{n} files without a song'), known.length > 0 && ` · ${tn(known.length, '{n} suggestion', '{n} suggestions')}`),
            known.length > 0 && h('p', {}, h('button', {
                type: 'button', class: 'button primary', onclick: () => assign(tn(known.length, '{n} file assigned', '{n} files assigned'), known.flatMap(entries)),
            }, tn(known.length, 'Assign {n} suggestion', 'Assign all {n} suggestions')), ' ',
            h('span', { class: 'hint' }, t('Suggested by the file names. You can undo this.'))),
            h('ul', {}, [...known, ...files.filter(f => !f.songs.length)].map(row))));
    }

    // ------------------------------------------------------------ dialogs

    function openDialog(title, submitText, onSubmit, ...content) {
        const close = () => { dialog.close(); dialog.remove(); };
        const dialog = h('dialog', { class: 'au-dialog', 'aria-label': title }, h('form', {
            onsubmit: async e => { e.preventDefault(); if (await onSubmit()) close(); },
        }, h('h2', {}, title), content.flat(),
        h('div', { class: 'au-buttons' }, h('button', { type: 'submit', class: 'button primary' }, submitText),
            h('button', { type: 'button', class: 'button', onclick: close }, t('Cancel')))));
        dialog.addEventListener('cancel', () => dialog.remove()); // Esc
        app.append(dialog);
        dialog.showModal();
        return close;
    }
    const kindSelect = value => h('select', {}, Object.entries(KINDS).map(([k, name]) => h('option', { value: k, selected: k === value }, name)));
    const labelInput = value => h('input', { type: 'text', value, maxlength: 60, placeholder: t('e.g. −1HT or Rehearsal in May') });
    const field = (label, el) => h('label', { class: 'au-field' }, h('span', {}, label), el);

    function editDialog(song, rec) {
        const kind = kindSelect(rec.kind), label = labelInput(rec.label || '');
        const def = h('input', { type: 'checkbox', checked: rec.default, disabled: rec.default });
        const path = `/api/recordings/${song.id}/${rec.mediaId}`;
        const close = openDialog(song.title, t('Save'),
            () => send(song.title, path, { method: 'PUT', body: { kind: kind.value, label: label.value, default: def.checked } }),
            h('p', { class: 'hint au-path' }, rec.path),
            field(t('Type'), kind), field(t('Name (optional)'), label),
            h('label', { class: 'check' }, def, t('Default in Practice')),
            h('p', {}, h('button', {
                type: 'button', class: 'button small danger', onclick: async () => { if (await send(song.title, path, { method: 'DELETE' })) close(); },
            }, t('Remove from song')), ' ', h('span', { class: 'hint' }, t('The file itself stays.'))));
    }

    /** Assigns a file to a song: from a cell (song and kind are known) or from the list of files (file is known). */
    function addDialog({ song, kind, file }) {
        let chosen = file;
        const kinds = kindSelect(kind || file.kind), label = labelInput(file?.label || '');
        const songSelect = !song && h('select', { required: true }, h('option', { value: '' }, t('Choose a song')),
            songs.filter(s => s.active).map(s => h('option', { value: s.id, selected: file.songs[0] === s.id }, s.title)));
        const filter = h('input', { type: 'search', placeholder: t('Search files'), oninput: () => drawFiles() });
        const list = h('div', { class: 'au-choose', role: 'radiogroup', 'aria-label': t('File') });
        function drawFiles() {
            const words = filter.value.toLowerCase().split(/\s+/).filter(Boolean);
            const hits = files.filter(f => words.every(w => f.path.toLowerCase().includes(w)))
                .sort((a, b) => b.songs.includes(song.id) - a.songs.includes(song.id));
            list.replaceChildren(...hits.slice(0, MAX_FILES).map(f => h('label', {},
                h('input', { type: 'radio', name: 'au-file', checked: f === chosen, onchange: () => { chosen = f; if (!label.value) label.value = f.label || ''; } }), h('span', {}, f.path))));
            if (!hits.length) list.append(h('p', { class: 'hint' }, t('No file without a song matches.')));
            if (hits.length > MAX_FILES) list.append(h('p', { class: 'hint' }, t('More files: please search.')));
        }
        if (song) drawFiles();
        openDialog(song ? song.title : fileName(file.path), t('Assign'), () => {
            if (!chosen) { list.scrollIntoView(); filter.focus(); return false; }
            const target = song || songs.find(s => s.id === Number(songSelect.value));
            return assign(target.title, [{ arrangementId: target.id, path: chosen.path, kind: kinds.value, label: label.value }]);
        },
        song ? [field(t('File'), filter), list] : [h('p', { class: 'hint au-path' }, file.path), field(t('Song'), songSelect)],
        field(t('Type'), kinds), field(t('Name (optional)'), label));
    }

    // ------------------------------------------------------------ player

    const audio = new Audio();
    audio.volume = startVolume(localStorage.getItem(VOLUME_KEY));
    const title = h('div', { class: 'np-title' }), sub = h('div', { class: 'np-sub' });
    const toggleBtn = h('button', { type: 'button', class: 'button primary np-btn', 'aria-label': t('Play'), onclick: () => toggle() }, icon('play'));
    const seek = h('input', { type: 'range', class: 'np-seek', min: 0, max: 0, step: 'any', value: 0, 'aria-label': t('Position') });
    const timeNow = h('span', {}, '0:00'), timeAll = h('span', {}, '0:00');
    const volume = h('input', {
        type: 'range', class: 'np-volume', min: 0, max: 1, step: 0.05, value: audio.volume, 'aria-label': t('Volume'),
        oninput: () => { audio.volume = Number(volume.value); localStorage.setItem(VOLUME_KEY, String(audio.volume)); },
    });
    const bar = h('section', { class: 'au-player', hidden: true, 'aria-label': t('Player') },
        toggleBtn, h('div', { class: 'au-now' }, title, sub),
        h('div', { class: 'np-seekrow' }, timeNow, seek, timeAll),
        h('div', { class: 'au-volume' }, icon('volume'), volume));

    const failed = e => { if (alive && e?.name !== 'AbortError') show(t('“{title}” cannot be played.', { title: playing.song.title }), true); };
    const toggle = () => { if (!playing) return; if (audio.paused) audio.play().catch(failed); else audio.pause(); };
    function play(song, rec) {
        if (isPlaying(song, rec)) { toggle(); return; }
        // Another recording of the same song goes on at the same place, to compare them.
        const at = playing?.song.id === song.id ? audio.currentTime : 0;
        playing = { song, rec };
        title.textContent = song.title;
        sub.textContent = [KINDS[rec.kind], rec.label || fileName(rec.path)].join(' · ');
        bar.hidden = false;
        show('');
        audio.src = bandUrl(`/api/media/${rec.mediaId}?v=${encodeURIComponent(rec.version || '')}`);
        if (at) audio.addEventListener('loadedmetadata', () => { if (at < audio.duration) audio.currentTime = at; }, { once: true });
        if ('mediaSession' in navigator && typeof MediaMetadata !== 'undefined') {
            navigator.mediaSession.metadata = new MediaMetadata({ title: song.title, artist: sub.textContent, album: TOOLS.audio.name });
        }
        audio.play().catch(failed);
    }
    const showState = () => {
        setIcon(toggleBtn, audio.paused ? 'play' : 'pause');
        toggleBtn.setAttribute('aria-label', audio.paused ? t('Play') : t('Pause##player'));
        if (alive) draw();
    };
    let seeking = false;
    audio.addEventListener('play', showState);
    audio.addEventListener('pause', showState);
    audio.addEventListener('loadedmetadata', () => { seek.max = audio.duration || 0; timeAll.textContent = formatTime(audio.duration); });
    audio.addEventListener('timeupdate', () => {
        if (seeking) return;
        seek.value = audio.currentTime;
        timeNow.textContent = formatTime(audio.currentTime);
    });
    seek.addEventListener('input', () => { seeking = true; timeNow.textContent = formatTime(Number(seek.value)); });
    seek.addEventListener('change', () => { audio.currentTime = Number(seek.value); seeking = false; });

    // ------------------------------------------------------------ page

    app.replaceChildren(h('div', { class: 'home audio-page' },
        h('header', { class: 'home-header' }, homeLink(), repertoireLink(), toolButton('ueben', TOOLS.ueben.href, `${TOOLS.ueben.icon} ${TOOLS.ueben.name}`),
            h('h1', {}, TOOLS.audio.name), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), viewButtons()),
        message, unassigned,
        h('div', { class: 'au-tools' }, search, count),
        h('div', { class: 'au-scroll' }, table),
        bar));
    setTitle(TOOLS.audio.name);

    function onKey(e) {
        if (document.querySelector('dialog[open]') || e.target.closest?.('input:not([type=range]), textarea, select')) return;
        const key = e.key?.toLowerCase();
        if ((e.ctrlKey || e.metaKey) && !e.altKey && (key === 'z' || key === 'y')) {
            e.preventDefault();
            stepBack(!(key === 'y' || e.shiftKey));
        } else if (key === ' ' && playing && !e.target.closest?.('button, summary, a')) {
            e.preventDefault();
            toggle();
        }
    }
    document.addEventListener('keydown', onKey);

    (async () => {
        try {
            const { data: me } = await api('/api/me');
            if (!alive) return;
            if (!me.editor) { show(t('The audio page needs the database (SV_DB).'), true); return; }
            await load();
            if (!alive) return;
            editable = me.identity.roles.some(r => r === 'admin' || r === 'repertoire');
            draw();
            updateSteps();
        } catch (e) { if (alive) show(e.message, true); }
    })();
    return () => {
        alive = false;
        audio.pause();
        audio.removeAttribute('src');
        audio.load();
        if ('mediaSession' in navigator) navigator.mediaSession.metadata = null;
        document.removeEventListener('keydown', onKey);
    };
}
