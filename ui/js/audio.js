// Audio (#/audio): the repertoire with one column per kind of recording (original, transposed, rehearsal ...),
// played right on the page. Files of the MP3 folder are only linked; files in the app can be renamed and deleted.
// Viewing and listening work for everyone signed in, changes need the role repertoire (or admin).
import { serverError, t, tn } from './i18n.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { columnWidths, deviceWidths } from './column-widths.js';
import { bandUrl } from './bands.js';
import { serverFetch, substituteView } from './session.js';
import { TOOLS, homeLink, repertoireLink, setTitle, toolButton, viewButtons } from './nav.js';
import { KINDS, displayPath, filesFor, formatTime, isOwnFile, searchSongs, shortName, songsFor, startVolume } from './player-core.js';
import { VOLUME_KEY, icon, setIcon } from './player.js';

// Which songs the table shows, kept while the app is open: active, inactive (no longer in the repertoire), all.
let shownSongs = 'active';

const MAX_STEPS = 100;
const MAX_FILES = 100; // shown at once when choosing a file

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body && !(options.body instanceof File) ? { 'Content-Type': 'application/json' } : {},
            body: options.body && !(options.body instanceof File) ? JSON.stringify(options.body) : options.body,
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

const AUDIO_TYPES = 'audio/*,.mp3,.m4a,.aac,.ogg,.opus,.wav,.flac';
const MAX_MB = 200; // as on the server (internal/server/media.go)
const fileName = path => path.replace(/^.*\//, '').replace(/\.\w{3,4}$/, '');

export function renderAudio(app) {
    let alive = true;
    let editable = false, canUpload = false, canTranspose = false;
    let jobs = [], timer = 0;           // recordings the server is transposing, see internal/transpose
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
    const statusSel = h('select', { title: t('Status'), 'aria-label': t('Status'), onchange: () => { shownSongs = statusSel.value; draw(); } },
        [['active', t('in the repertoire')], ['inactive', t('no longer in the repertoire')], ['all', t('all')]]
            .map(([value, name]) => h('option', { value, selected: value === shownSongs }, name)));
    const count = h('span', { class: 'hint' });
    const picker = h('input', { type: 'file', multiple: true, accept: AUDIO_TYPES, hidden: true, onchange: () => { const list = [...picker.files]; picker.value = ''; uploadAll(list); } });
    const uploadBtn = h('button', { type: 'button', class: 'button primary', hidden: true, onclick: () => picker.click() }, t('Upload MP3s'));
    const tagsBtn = h('button', { type: 'button', class: 'button', hidden: true, title: t('Set title and artist in the MP3s from the file names'), onclick: () => tagsDialog() }, t('ID3 tags …'));
    const namesBtn = h('button', { type: 'button', class: 'button', hidden: true, title: t('How to name files so that the app recognizes song and kind'), onclick: () => namesDialog() }, t('File names …'));
    const syncBtn = h('button', { type: 'button', class: 'button', hidden: true, title: t('Sync the MP3s with the Nextcloud now'), onclick: () => syncCloud() }, t('Sync Nextcloud'));
    const body = h('tbody');
    const table = h('table', { class: 'au-table', hidden: true },
        h('thead', {}, h('tr', {}, h('th', { 'data-col': 'song' }, t('Song')), Object.entries(KINDS).map(([kind, name]) => h('th', { 'data-col': kind }, name)))), body);
    const widths = columnWidths(table, deviceWidths(() => 'audio'));
    const unassigned = h('div');

    function updateSteps() {
        undoBtn.hidden = redoBtn.hidden = namesBtn.hidden = !editable;
        undoBtn.disabled = busy || !undo.length;
        redoBtn.disabled = busy || !redo.length;
        uploadBtn.hidden = tagsBtn.hidden = !canUpload;
        uploadBtn.disabled = tagsBtn.disabled = busy;
        undoBtn.title = t('Undo (Ctrl+Z)') + (undo.length ? ` – ${undo.at(-1).label}` : '');
        redoBtn.title = t('Redo (Ctrl+Y)') + (redo.length ? ` – ${redo.at(-1).label}` : '');
    }

    async function load() {
        songs = (await api('/api/recordings')).data;
        const now = playing && songs.find(s => s.id === playing.song.id)?.recordings.find(r => r.mediaId === playing.rec.mediaId);
        if (now) { playing.rec = now; sub.textContent = playingName(); } // may have been renamed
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

    /** Sends a change that can be undone. request: arguments for api, or a function that returns them. */
    const send = (label, request, options) => change(async () => {
        const { step } = await api(...typeof request === 'function' ? await request() : [request, options]);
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

    // ------------------------------------------------------------ files

    /** Uploads one file and returns its path. */
    async function upload(file) {
        if (file.size > MAX_MB * 2 ** 20) throw new Error(t('the file is too large (max. {max} MB)', { max: MAX_MB }));
        // macOS takes umlauts apart in file names.
        return (await api('/api/media/files?name=' + encodeURIComponent(file.name.normalize('NFC')), { method: 'POST', body: file })).data.path;
    }

    /** Uploads files one after the other. They then show up among the files without a song, with suggestions. */
    function uploadAll(list) {
        if (!list.length) return;
        change(async () => {
            const failed = [];
            for (const [i, file] of list.entries()) {
                if (!alive) break;
                status.textContent = t('Uploading {n} of {total}: {name}', { n: i + 1, total: list.length, name: file.name });
                try { await upload(file); } catch (e) { failed.push(`${file.name}: ${e.message}`); }
            }
            showFiles = true;
            if (failed.length) uploadError = t('Not uploaded: {files}', { files: failed.join(' · ') });
            const done = list.length - failed.length;
            return done ? tn(done, '{n} file uploaded', '{n} files uploaded') : '';
        }).then(() => { if (alive && uploadError) show(uploadError, true); uploadError = ''; });
    }
    let showFiles = false, uploadError = '';

    const isMp3 = path => /\.mp3$/i.test(path);

    /** Rename or delete an uploaded file, or change title and artist in it. */
    async function fileDialog(path) {
        const using = songs.filter(s => s.recordings.some(r => r.path === path)).map(s => s.title);
        const name = h('input', { type: 'text', value: fileName(path), required: true, maxlength: 150 });
        const newName = () => name.value.normalize('NFC');
        const tags = isMp3(path) ? await tagFields(path, newName) : null;
        if (!alive) return;
        const remove = h('button', { type: 'button', class: 'button small danger', onclick: async () => {
            if (!await confirmDelete(t('Delete file?'), using.length
                ? t('The file is deleted from the server and taken away from: {songs}. This cannot be undone.', { songs: using.join(', ') })
                : t('The file is deleted from the server. This cannot be undone.'))) return;
            if (playing?.rec.path === path) stop(); // Windows does not delete a file that is being read
            await change(async () => { await api('/api/media/files?path=' + encodeURIComponent(path), { method: 'DELETE' }); return t('File deleted'); });
            close(); // an error is shown on the page
        } }, t('Delete file …'));
        const close = openDialog(t('Uploaded file'), t('Save'), async () => {
            let problem = '';
            if (playing?.rec.path === path) stop(); // as above
            const ok = await change(async () => {
                const { data } = await api('/api/media/files', { method: 'PUT', body: { path, name: newName(), tags: tags?.changed() } });
                if (data.tagError) problem = t('The tags were not changed: {error}', { error: serverError({ details: data.tagError }) });
                return problem ? '' : t('File saved');
            });
            if (problem && alive) show(problem, true);
            return ok;
        }, field(t('File name'), name), tags?.fields, h('p', { class: 'hint' }, using.length ? t('Used by: {songs}', { songs: using.join(', ') }) : t('Not used by any song.')),
        h('div', { class: 'au-remove' }, remove));
    }

    /** Fields for title and artist in the MP3. As long as nobody changes them, the server lets them follow the file name. */
    async function tagFields(path, newName) {
        const url = '/api/media/tags?path=' + encodeURIComponent(path);
        let now;
        try { now = (await api(url)).data; } catch (e) { return { fields: h('p', { class: 'au-warn' }, e.message), changed: () => undefined }; }
        if (now.error) return { fields: h('p', { class: 'au-warn' }, t('ID3 tags: {error}', { error: serverError({ details: now.error }) })), changed: () => undefined };
        const title = h('input', { type: 'text', value: now.title, maxlength: 250 }), artist = h('input', { type: 'text', value: now.artist, maxlength: 250 });
        const note = h('span', { class: 'hint', role: 'status' });
        const fromName = h('button', { type: 'button', class: 'button small', onclick: async () => {
            note.textContent = '';
            try {
                const { suggested } = (await api(`${url}&name=${encodeURIComponent(newName())}`)).data;
                if (suggested) { title.value = suggested.title; artist.value = suggested.artist; } else note.textContent = t('The file name does not tell title and artist.');
            } catch (e) { note.textContent = e.message; }
        } }, t('From the file name'));
        return {
            fields: h('fieldset', { class: 'au-tags' }, h('legend', {}, t('ID3 tags')), field(t('Title'), title), field(t('Artist'), artist), h('p', {}, fromName, ' ', note)),
            changed: () => title.value !== now.title || artist.value !== now.artist ? { title: title.value, artist: artist.value } : undefined,
        };
    }

    /** All MP3s whose tags differ from what their name says, to set them in one go. */
    async function tagsDialog() {
        let list;
        tagsBtn.disabled = true;
        status.textContent = t('Reading the ID3 tags …');
        try { list = (await api('/api/media/tags')).data; } catch (e) { if (alive) show(e.message, true); return; } finally { status.textContent = ''; updateSteps(); }
        if (!alive) return;
        const differs = f => !f.error && f.suggested && (f.suggested.title !== f.title || f.suggested.artist !== f.artist);
        const open = list.filter(differs), unclear = list.filter(f => !f.error && !f.suggested), broken = list.filter(f => f.error);
        const both = x => [x.title, x.artist].filter(Boolean).join(' · ') || t('empty');
        const boxes = open.map(() => h('input', { type: 'checkbox', checked: true, onchange: () => update() }));
        const all = h('input', { type: 'checkbox', checked: true, onchange: () => { for (const b of boxes) b.checked = all.checked; update(); } });
        const chosen = () => open.filter((_, i) => boxes[i].checked);
        const text = () => tn(chosen().length, 'Set the tags of {n} file', 'Set the tags of {n} files');
        const fine = list.length - open.length - unclear.length - broken.length;
        const edit = f => h('button', { type: 'button', class: 'button small', onclick: () => { close(); fileDialog(f.path); } }, t('Edit …'));
        const others = (title, files, more) => files.length > 0 && h('details', {}, h('summary', {}, title),
            h('ul', { class: 'au-taglist' }, files.map(f => h('li', {}, h('span', { class: 'au-path' }, displayPath(f.path), h('small', {}, more(f))), !f.error && edit(f)))));
        const close = openDialog(t('ID3 tags from the file names'), text(), () => {
            const files = chosen();
            return files.length > 0 && setTags(files);
        },
        open.length ? h('p', { class: 'hint' }, t('Title and artist in the MP3s are replaced by what the file name says. All other tags stay. This cannot be undone.')) : h('p', {}, t('The tags of all files fit their names.')),
        open.length > 0 && h('label', { class: 'check' }, all, t('All')),
        open.length > 0 && h('ul', { class: 'au-taglist' }, open.map((f, i) => h('li', {}, h('label', {}, boxes[i],
            h('span', { class: 'au-path' }, h('b', {}, both(f.suggested)), h('small', {}, t('so far: {tags}', { tags: both(f) })), h('small', {}, displayPath(f.path)))), edit(f)))),
        fine > 0 && open.length > 0 && h('p', { class: 'hint' }, tn(fine, '{n} file fits already.', '{n} files fit already.')),
        others(tn(unclear.length, '{n} file whose name does not tell title and artist', '{n} files whose names do not tell title and artist'), unclear, both),
        others(tn(broken.length, '{n} file that cannot be changed', '{n} files that cannot be changed'), broken, f => serverError({ details: f.error })));
        const submit = app.querySelector('dialog[open] button[type=submit]');
        function update() {
            submit.hidden = !open.length;
            submit.textContent = text();
            submit.disabled = !chosen().length;
            all.checked = chosen().length === open.length;
        }
        update();
    }

    /** Sets the suggested tags, a few files at a time so that one sees how far it is. */
    async function setTags(files) {
        const failed = [];
        let done = 0;
        if (files.some(f => f.path === playing?.rec.path)) stop(); // Windows does not replace a file that is being read
        const ok = await change(async () => {
            for (let i = 0; i < files.length && alive; i += 5) {
                status.textContent = t('Setting tags: {n} of {total}', { n: i, total: files.length });
                const part = files.slice(i, i + 5);
                const { data } = await api('/api/media/tags', { method: 'POST', body: part.map(f => ({ path: f.path, version: f.version, ...f.suggested })) });
                done += part.length - data.failed.length;
                failed.push(...data.failed.map(f => `${displayPath(f.path)}: ${serverError({ details: f.error })}`));
            }
            return done ? tn(done, 'Tags of {n} file set', 'Tags of {n} files set') : '';
        });
        if (alive && failed.length) show(t('Not changed: {files}', { files: failed.join(' · ') }), true);
        return ok;
    }

    // ------------------------------------------------------------ Nextcloud

    let syncTimer = 0;
    /** Starts the sync with the Nextcloud and follows it to its end. */
    async function syncCloud() {
        show('');
        syncBtn.disabled = true;
        syncBtn.textContent = t('syncing …');
        try { await api('/api/media/sync', { method: 'POST' }); } catch (e) {
            if (alive) { show(e.message, true); syncEnded(); }
            return;
        }
        if (alive) followSync();
    }
    function syncEnded() {
        syncBtn.disabled = false;
        syncBtn.textContent = t('Sync Nextcloud');
    }
    async function followSync() {
        let now = null;
        try { now = (await api('/api/media/sync')).data; } catch { /* the server may be starting anew */ }
        if (!alive) return;
        if (now?.running && now.changes) syncBtn.textContent = tn(now.changes, 'syncing, {n} change so far …', 'syncing, {n} changes so far …');
        if (!now || now.running || busy) { // busy: a change is being saved, load the files after it
            syncTimer = setTimeout(followSync, now ? 1000 : 5000);
            return;
        }
        syncEnded();
        try { await load(); } catch (e) { if (alive) show(e.message, true); return; }
        if (!alive) return;
        draw();
        if (now.error) { show(t('sync stopped: {error}', { error: serverError({ details: now.error }) }), true); return; }
        status.textContent = now.changes ? tn(now.changes, 'Nextcloud synced, {n} change', 'Nextcloud synced, {n} changes') : t('Nextcloud synced, nothing new');
        if (now.problems.length) show(t('left out: {files}', { files: now.problems.map(p => `${p.file} (${serverError({ details: p.error })})`).join(', ') }), true);
    }

    // ------------------------------------------------------------ transposing

    const inWork = job => job.state === 'waiting' || job.state === 'running';

    /** Looks how far the server is, as long as there is something to wait for. */
    async function followJobs() {
        clearTimeout(timer);
        const before = jobs.filter(inWork).map(j => j.id);
        let wait = 3000;
        try {
            const now = (await api('/api/transpose')).data;
            if (!alive) return;
            const ended = now.filter(j => before.includes(j.id) && !inWork(j));
            if (ended.length && !busy) await load();
            else if (ended.length) wait = 500; // a change is being saved, look again after it
            if (!alive) return;
            if (!ended.length || wait === 3000) {
                jobs = now;
                for (const job of ended) {
                    const name = `${songs.find(s => s.id === job.arrangementId)?.title || ''} ${job.label}`;
                    if (job.state === 'failed') show(t('{name} could not be made: {error}', { name, error: serverError({ details: job.error }) }), true);
                    else status.textContent = t('{name} is ready', { name });
                }
                draw();
            }
        } catch { wait = 10000; } // the server may be starting anew
        clearTimeout(timer);
        if (alive && jobs.some(inWork)) timer = setTimeout(followJobs, wait);
    }

    const noTools = () => t('Transposing is not possible here: the programs for it (Rubber Band and LAME) are not installed on this server. They are in the Docker image.');
    const semitones = n => `${n > 0 ? '+' : '−'}${Math.abs(n)}`;
    function transposeDialog(song, rec) {
        const wanted = song.shifts || [];
        const choices = Array.from({ length: 25 }, (_, i) => 12 - i).filter(Boolean);
        const steps = h('select', {}, choices.map(n => h('option', { value: n, selected: n === (wanted[0] || -1) }, tn(Math.abs(n), '{by} semitone', '{by} semitones', { by: semitones(n) }))));
        const def = h('input', { type: 'checkbox', checked: rec.default });
        openDialog(t('Transpose {song}', { song: song.title }), t('Transpose'), async () => {
            const ok = await change(async () => {
                const { data: job } = await api(`/api/recordings/${song.id}/${rec.mediaId}/transpose`, { method: 'POST', body: { semitones: Number(steps.value), default: def.checked } });
                if (!jobs.some(j => j.id === job.id)) jobs.push(job);
                return t('The server is transposing …');
            });
            if (ok) followJobs();
            return ok;
        }, h('p', { class: 'hint au-path' }, displayPath(rec.path)), field(t('Higher or lower'), steps),
        wanted.length > 0 && h('p', { class: 'hint' }, t('In the repertoire: {pitches}', { pitches: wanted.map(n => `${semitones(n)}HT`).join(', ') })),
        h('label', { class: 'check' }, def, t('Default in Practice')),
        h('p', { class: 'hint' }, t('This takes a few minutes. You can leave the page meanwhile. The recording it is made from stays as it is.')));
    }

    // ------------------------------------------------------------ table

    /** Marks a song that is no longer in the repertoire, where it stands among the others. */
    const formerTag = song => song.active ? [] : [' ', h('span', { class: 'tag au-former' }, t('no longer in the repertoire'))];

    const isPlaying = (song, rec) => playing?.song.id === song.id && playing.rec.mediaId === rec.mediaId;

    function recording(song, rec) {
        const name = shortName(rec, song);
        return h('div', { class: 'au-rec' + (isPlaying(song, rec) ? ' current' : '') },
            h('button', {
                type: 'button', class: 'au-play', disabled: !rec.linked, title: rec.linked ? displayPath(rec.path) : t('File not found: {path}', { path: displayPath(rec.path) }),
                'aria-label': t('Play {song}: {name}', { song: song.title, name }), onclick: () => play(song, rec),
            }, h('span', { 'aria-hidden': 'true' }, isPlaying(song, rec) && !audio.paused ? '❚❚' : '▶\uFE0E'), h('span', { class: 'au-name' }, name)),
            rec.default && song.recordings.length > 1 && h('span', { class: 'au-default', title: t('Plays in Practice if no recording has the pitch of the setlist') }, '★'),
            !rec.linked && h('span', { class: 'tag warn' }, t('missing')),
            editable && h('button', { type: 'button', class: 'au-more', title: t('Edit recording'), 'aria-label': t('Edit recording'), onclick: () => editDialog(song, rec) }, '⋯'));
    }

    function draw() {
        const shown = songs.filter(s => shownSongs === 'all' || s.active === (shownSongs === 'active'));
        const rows = searchSongs(shown, search.value);
        count.textContent = rows.length === shown.length ? tn(rows.length, '{n} song', '{n} songs') : t('{n} of {total} songs', { n: rows.length, total: shown.length });
        table.hidden = false;
        widths.apply();
        body.replaceChildren(...rows.map(song => h('tr', {},
            h('th', { scope: 'row', title: song.artist }, song.title, shownSongs === 'all' && formerTag(song)),
            Object.keys(KINDS).map(kind => {
                const recs = song.recordings.filter(r => r.kind === kind).map(r => recording(song, r));
                recs.push(...jobs.filter(j => inWork(j) && j.arrangementId === song.id && j.kind === kind)
                    .map(j => h('div', { class: 'au-rec au-job' }, h('span', { class: 'au-name' }, t('{label} in progress …', { label: j.label })))));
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
        const entries = f => f.songs.map(id => ({ arrangementId: id, path: f.path, kind: f.kind, label: f.label || '' }));
        const known = files.filter(f => f.songs.length);
        const open = showFiles || unassigned.querySelector('details')?.open;
        showFiles = false;
        const row = f => h('li', {},
            h('div', { class: 'au-file' },
                h('span', { class: 'au-path' }, displayPath(f.path), isOwnFile(f.path) && canUpload && [' ', h('span', { class: 'tag' }, t('uploaded'))]),
                f.songs.length > 0 && h('span', { class: 'au-guess' }, '→ ', f.songs.map(id => songs.find(s => s.id === id)).filter(Boolean).flatMap((s, i) => [i > 0 && ', ', s.title, ...formerTag(s)]), ' · ', KINDS[f.kind], f.label ? ` · ${f.label}` : '')),
            h('span', { class: 'au-actions' },
                f.songs.length > 0 && h('button', { type: 'button', class: 'button small', onclick: () => assign(fileName(f.path), entries(f)) }, t('Assign')),
                h('button', { type: 'button', class: 'button small', onclick: () => addDialog({ file: f }) }, f.songs.length ? t('Other …') : t('Assign …')),
                isOwnFile(f.path) && canUpload && h('button', { type: 'button', class: 'au-more', title: t('Rename, ID3 tags, delete'), 'aria-label': t('Rename, ID3 tags, delete'), onclick: () => fileDialog(f.path) }, '⋯')));
        unassigned.replaceChildren(h('details', { class: 'au-files', open },
            h('summary', {}, tn(files.length, '{n} file without a song', '{n} files without a song'), known.length > 0 && ` · ${tn(known.length, '{n} suggestion', '{n} suggestions')}`),
            known.length > 0 && h('p', {}, h('button', {
                type: 'button', class: 'button primary', onclick: () => assign(tn(known.length, '{n} file assigned', '{n} files assigned'), known.flatMap(entries)),
            }, tn(known.length, 'Assign {n} suggestion', 'Assign all {n} suggestions')), ' ',
            h('span', { class: 'hint' }, t('Suggested by the file names. You can undo this.'))),
            h('ul', {}, [...known, ...files.filter(f => !f.songs.length)].map(row))));
    }

    // ------------------------------------------------------------ dialogs

    /** How to name files, the rules of internal/recording. The additions of both languages count, those of the app come first. */
    function namesDialog() {
        const rows = [
            ['original', t('none##addition'), 'Angels - Robbie Williams.mp3'],
            ['transposed', t('-1HT, +2HT (semitones)'), 'Angels - Robbie Williams -1HT.mp3'],
            ['live', t('Rehearsal, Gig'), t('Angels (Rehearsal 2026-05-12) - Robbie Williams.mp3')],
            ['karaoke', t('Karaoke, Playback, Backing Track, Instrumental'), 'Angels (Karaoke) - Robbie Williams.mp3'],
            ['voice', t('Second Voice, 2nd Voice, Single Voice, Harmony'), t('Angels (Second Voice Anna) - Robbie Williams.mp3')],
        ];
        openDialog(t('How to name the files'), '', null,
            h('p', {}, t('Title and artist as in the repertoire, in either order:'), ' ', h('code', {}, t('Title - Artist.mp3'))),
            h('p', {}, t('An addition tells the type. It is best in brackets behind the title, because it then is in the title of the ID3 tags too.')),
            h('table', { class: 'au-names' },
                h('thead', {}, h('tr', {}, [t('Type'), t('Addition'), t('Example')].map(name => h('th', { scope: 'col' }, name)))),
                h('tbody', {}, rows.map(([kind, addition, example]) => h('tr', {}, h('th', { scope: 'row' }, KINDS[kind]), h('td', {}, addition), h('td', {}, h('code', {}, example)))))),
            h('p', {}, t('German additions count too: Probe, Proberaum, Auftritt, Mitschnitt, Zweitstimme, Einzelstimme, Stimmen.')),
            h('ul', {}, [
                t('Without the artist: enough for rehearsals, gigs, karaoke and second voices, if only one song in the repertoire has the title.'),
                t('Versions of a song keep their own addition: Angels (Acoustic) (Karaoke).mp3. If the repertoire has no such version, the song without a version is suggested.'),
                t('A date or name in the brackets of a rehearsal, gig or second voice becomes the name of the recording.'),
                t('A subfolder such as “Karaoke” works as well, but is not in the ID3 title. The pitch (-1HT) has to be in the file name.'),
                t('“Live” does not count as a gig, because it is usually a published live version.'),
                t('File types: MP3, M4A, AAC, OGG, OPUS, WAV and FLAC. Only MP3s get ID3 tags; M4A and AAC cannot be transposed.'),
            ].map(text => h('li', {}, text))));
    }

    /** Without submitText the dialog only shows something and has just a button to close it. */
    function openDialog(title, submitText, onSubmit, ...content) {
        const close = () => { dialog.close(); dialog.remove(); };
        const submit = h('button', { type: 'submit', class: 'button primary' }, submitText);
        const error = h('p', { class: 'au-warn', role: 'alert', hidden: true });
        const dialog = h('dialog', { class: 'au-dialog', 'aria-label': title }, h('form', {
            onsubmit: async e => {
                e.preventDefault();
                submit.disabled = true;
                error.hidden = true;
                if (await onSubmit()) { close(); return; }
                submit.disabled = false;
                error.textContent = message.textContent; // the page is behind the dialog
                error.hidden = message.hidden;
            },
        }, h('h2', {}, title), content.flat(), error,
        h('div', { class: 'au-buttons' }, submitText && submit,
            h('button', { type: 'button', class: 'button', onclick: close }, submitText ? t('Cancel') : t('Close')))));
        dialog.addEventListener('cancel', () => dialog.remove()); // Esc
        app.append(dialog);
        dialog.showModal();
        if (!submitText) dialog.scrollTop = 0; // the focus is on the button at its end
        return close;
    }
    const kindSelect = value => h('select', {}, Object.entries(KINDS).map(([k, name]) => h('option', { value: k, selected: k === value }, name)));
    const labelInput = value => h('input', { type: 'text', value, maxlength: 60, placeholder: t('e.g. −1HT or Rehearsal in May') });
    const field = (label, el) => h('label', { class: 'au-field' }, h('span', {}, label), el);

    function editDialog(song, rec) {
        const kind = kindSelect(rec.kind), label = labelInput(rec.label || '');
        const def = h('input', { type: 'checkbox', checked: rec.default, disabled: rec.default });
        const path = `/api/recordings/${song.id}/${rec.mediaId}`;
        const others = songs.filter(s => s.id !== song.id && s.recordings.some(r => r.mediaId === rec.mediaId)).map(s => s.title);
        const close = openDialog(song.title, t('Save'),
            () => send(song.title, path, { method: 'PUT', body: { kind: kind.value, label: label.value, default: def.checked } }),
            h('p', { class: 'hint au-path' }, displayPath(rec.path)),
            others.length > 0 && h('p', { class: 'hint' }, t('Also used by: {songs}', { songs: others.join(', ') })),
            field(t('Type'), kind), field(t('Name (optional)'), label),
            h('label', { class: 'check' }, def, t('Default in Practice')),
            h('p', {}, h('button', {
                type: 'button', class: 'button small danger', onclick: async () => { if (await send(song.title, path, { method: 'DELETE' })) close(); },
            }, t('Remove from song')), ' ', h('span', { class: 'hint' }, t('The file itself stays.'))),
            rec.linked && files && h('p', {}, h('button', { type: 'button', class: 'button small', onclick: () => {
                close();
                addDialog({ file: { path: rec.path, kind: rec.kind, label: rec.label, songs: [] } });
            } }, t('Use for other songs too …'))),
            !canTranspose && rec.kind === 'original' && h('p', { class: 'hint' }, noTools()),
            canTranspose && rec.linked && rec.kind !== 'transposed' && h('p', {}, h('button', {
                type: 'button', class: 'button small', onclick: () => { close(); transposeDialog(song, rec); } }, t('Transpose …'))),
            isOwnFile(rec.path) && canUpload && rec.linked
                ? h('p', {}, h('button', { type: 'button', class: 'button small', onclick: () => { close(); fileDialog(rec.path); } }, t('Rename file, ID3 tags, delete …')))
                : !isOwnFile(rec.path) && h('p', { class: 'hint' }, t('This file is in the MP3 folder. The app only reads it; rename or delete it there.')));
    }

    /**
     * Assigns a file to songs: from a cell (song and kind are known, the file is chosen) or from a file (the songs are chosen).
     * file: { path, kind, label, songs }, songs = ids suggested for it. Several songs can share a file.
     */
    function addDialog({ song, kind, file }) {
        let chosen = file;
        const kinds = kindSelect(kind || file.kind), label = labelInput(file?.label || '');
        const items = song ? filesFor(song, files, songs) : songsFor(file, songs);
        const checked = new Set(song ? [] : items.filter(s => file.songs.includes(s.id)));
        const searchText = song ? t('Search: title, file') : t('Search songs');
        const filter = h('input', { type: 'search', placeholder: searchText, 'aria-label': searchText, oninput: () => drawList() });
        const list = h('div', { class: 'au-choose', role: song ? 'radiogroup' : 'group', 'aria-label': song ? t('File') : t('Songs') });
        // From a cell a new file can be uploaded right away, instead of choosing one that is there.
        const fresh = song && canUpload && h('input', { type: 'file', accept: AUDIO_TYPES, onchange: () => {
            const has = fresh.files.length > 0;
            choose.hidden = has;
            if (has) { chosen = null; drawList(); }
        } });
        const fileRow = f => h('label', {},
            h('input', { type: 'radio', name: 'au-file', checked: f === chosen, onchange: () => { chosen = f; if (!label.value) label.value = f.label || ''; } }),
            h('span', {}, displayPath(f.path), f.usedBy.length > 0 && h('span', { class: 'hint au-used' }, t('Used by: {songs}', { songs: f.usedBy.join(', ') }))));
        const songRow = s => h('label', {},
            h('input', { type: 'checkbox', checked: checked.has(s), onchange: e => { if (e.target.checked) checked.add(s); else checked.delete(s); } }),
            h('span', {}, s.title, formerTag(s), s.artist && h('span', { class: 'hint au-used' }, s.artist)));
        function drawList() {
            const words = filter.value.toLowerCase().split(/\s+/).filter(Boolean);
            const text = song ? f => [displayPath(f.path), ...f.usedBy].join(' ') : s => `${s.title} ${s.artist}`;
            const hits = items.filter(x => words.every(w => text(x).toLowerCase().includes(w)));
            list.replaceChildren(...hits.slice(0, song ? MAX_FILES : hits.length).map(song ? fileRow : songRow));
            if (!hits.length) list.append(h('p', { class: 'hint' }, song ? t('No file matches.') : t('No song matches.')));
            if (song && hits.length > MAX_FILES) list.append(h('p', { class: 'hint' }, t('More files: please search.')));
        }
        const choose = h('div', { class: 'au-pick' }, field(!song ? t('Songs') : fresh ? t('or choose one that is there') : t('File'), filter), list);
        drawList();
        const transposed = song && kind === 'transposed';
        const original = transposed && song.recordings.find(r => r.kind === 'original' && r.linked);
        const entry = (target, path) => ({ arrangementId: target.id, path, kind: kinds.value, label: label.value });
        const close = openDialog(song ? song.title : fileName(file.path), t('Assign'), () => {
            if (fresh && fresh.files.length) {
                const file = fresh.files[0];
                return send(song.title, async () => {
                    status.textContent = t('Uploading {name} …', { name: file.name });
                    return ['/api/recordings', { method: 'POST', body: [entry(song, await upload(file))] }];
                });
            }
            if (song ? !chosen : !checked.size) { show(''); filter.focus(); return false; }
            return song ? assign(song.title, [entry(song, chosen.path)]) : assign(fileName(file.path), [...checked].map(s => entry(s, file.path)));
        },
        transposed && !(original && canTranspose) && h('p', { class: 'hint' }, canTranspose
            ? t('Assign a file in the column Original first, then the app can make the transposed recording from it.') : noTools()),
        original && canTranspose && h('p', {}, h('button', { type: 'button', class: 'button', onclick: () => { close(); transposeDialog(song, original); } }, t('Make it from the original …'))),
        !song && h('p', { class: 'hint au-path' }, displayPath(file.path)),
        fresh && field(t('Upload a new file'), fresh), choose,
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
    // The whole file name, as touch screens cannot show it by hovering over the short one.
    const playingName = () => [KINDS[playing.rec.kind], fileName(playing.rec.path)].join(' · ');
    function play(song, rec) {
        if (isPlaying(song, rec)) { toggle(); return; }
        // Another recording of the same song goes on at the same place, to compare them.
        const at = playing?.song.id === song.id ? audio.currentTime : 0;
        playing = { song, rec };
        title.textContent = song.title;
        sub.textContent = playingName();
        bar.hidden = false;
        show('');
        audio.src = bandUrl(`/api/media/${rec.mediaId}?v=${encodeURIComponent(rec.version || '')}`);
        if (at) audio.addEventListener('loadedmetadata', () => { if (at < audio.duration) audio.currentTime = at; }, { once: true });
        if ('mediaSession' in navigator && typeof MediaMetadata !== 'undefined') {
            navigator.mediaSession.metadata = new MediaMetadata({ title: song.title, artist: sub.textContent, album: TOOLS.audio.name });
        }
        audio.play().catch(failed);
    }
    function stop() {
        audio.pause();
        audio.removeAttribute('src');
        audio.load();
        playing = null;
        bar.hidden = true;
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
        h('header', { class: 'home-header' }, homeLink(), !substituteView() && repertoireLink(), toolButton('practice', TOOLS.practice.href, `${TOOLS.practice.icon} ${TOOLS.practice.name}`),
            h('h1', {}, TOOLS.audio.name), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), viewButtons()),
        message, unassigned,
        h('div', { class: 'au-tools' }, search, statusSel, count, widths.reset, namesBtn, syncBtn, tagsBtn, uploadBtn, picker),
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
            if (!me.editor) { show(t('The audio page needs the database.'), true); return; }
            await load();
            if (!alive) return;
            editable = me.identity.roles.some(r => r === 'admin' || r === 'repertoire');
            const media = (await api('/api/media')).data;
            canUpload = editable && !!media.canUpload;
            canTranspose = editable && !!media.canTranspose;
            syncBtn.hidden = !media.canSync;
            if (!alive) return;
            draw();
            updateSteps();
            followJobs();
        } catch (e) { if (alive) show(e.message, true); }
    })();
    return () => {
        alive = false;
        clearTimeout(timer);
        clearTimeout(syncTimer);
        audio.pause();
        audio.removeAttribute('src');
        audio.load();
        if ('mediaSession' in navigator) navigator.mediaSession.metadata = null;
        document.removeEventListener('keydown', onKey);
    };
}
