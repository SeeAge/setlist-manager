// Practice: MP3s of a setlist in setlist order (#/practice, #/practice/<id>).
// The MP3s stay in the Nextcloud; the server links and streams them.
// "Offline speichern" puts setlist, lyrics and MP3s on the phone, so practice works without internet.
// Lock screen and headphone buttons via the Media Session API.
import { t, tn } from './i18n.js';
import { sectionText, breakText, singerText } from './data-texts.js';
import * as data from './data.js';
import { h } from './dom.js';
import { bandKey } from './bands.js';
import { substituteView } from './session.js';
import { recordingId, recordingName, buildTracks, nextAfterEnd, previousIndex, formatTime, formatBytes, startVolume, DEFAULT_VOLUME } from './player-core.js';
import { createLoop } from './practice-loop.js';
import { renderLyrics, applyVoiceColors } from './lyrics-view.js';
import { isFiller, isEditorSetlist, isoDate, sortByGig } from './core.js';
import { TOOLS, gigDate, homeLink, setTitle, viewButtons } from './nav.js';

const POSITION_KEY = () => bandKey('sv-player-position');
export const VOLUME_KEY = 'sv-player-volume';

// Icons as SVG (centered exactly in the round buttons, unlike text glyphs that vary per font).
const ICONS = {
    play: '<path d="M8 5.5v13l11-6.5z"/>',
    pause: '<path d="M6.5 5h4v14h-4zM13.5 5h4v14h-4z"/>',
    prev: '<path d="M6 5h2.5v14H6zM19 5.5v13L9.5 12z"/>',
    next: '<path d="M15.5 5H18v14h-2.5zM5 5.5v13l9.5-6.5z"/>',
    volume: '<path d="M4 9h4l5-4v14l-5-4H4z"/><path d="M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/>',
    muted: '<path d="M4 9h4l5-4v14l-5-4H4z"/><path d="M16.5 9.5l5 5m0-5l-5 5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/>',
};
export function icon(name) {
    const span = document.createElement('span');
    span.className = 'icon';
    span.setAttribute('aria-hidden', 'true');
    span.innerHTML = `<svg viewBox="0 0 24 24" fill="currentColor">${ICONS[name]}</svg>`; // constant markup
    return span;
}
export const setIcon = (btn, name) => btn.replaceChildren(icon(name));

// ---------------------------------------------------------------- List

export function renderPracticeList(app) {
    setTitle(TOOLS.practice.name);
    const status = h('span', { class: 'status' }, t('Loading …'));
    const mediaBox = h('div', { class: 'media-status', hidden: true });
    const message = h('div', { class: 'message', hidden: true });
    const list = h('ul', { class: 'setlists' }, h('li', { class: 'hint' }, t('Loading …')));
    let alive = true;
    let busy = false; // one download at a time

    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS.practice.name),
            h('a', { class: 'button tool-link t-setlists', href: TOOLS.setlists.href, title: substituteView() ? null : t('Edit setlists') }, `${TOOLS.setlists.icon} ${TOOLS.setlists.name}`),
            status, viewButtons()),
        mediaBox,
        message,
        h('section', {}, h('h2', {}, t('Setlists')), list),
        h('footer', { class: 'hint' },
            t('Plays the MP3s of a setlist in order, on the phone also with the screen locked. '),
            t('“Save offline” puts the setlist, lyrics and MP3s on the device, so it also works without internet.'))));

    async function showMedia() {
        const m = await data.mediaStatus();
        if (!alive || !m?.enabled) return;
        const r = m.report || {};
        const missing = r.missing || [];
        const details = missing.length ? h('details', {},
            h('summary', {}, tn(missing.length, '{n} song without a matching MP3', '{n} songs without a matching MP3')),
            h('p', { class: 'hint' }, t('Assign the files to the songs under “Audio”.')),
            h('ul', {}, missing.map(n => h('li', {}, n)))) : null;
        const scan = m.canScan && h('button', {
            class: 'button small', onclick: async () => {
                scan.disabled = true;
                scan.textContent = t('Searching …');
                try { await data.scanMedia(); } catch (e) { mediaBox.append(h('p', { class: 'warn' }, e.message)); }
                showMedia();
            },
        }, t('Scan for MP3s'));
        const line = !r.scannedAt ? t('Scanning the MP3 folder …')
            : r.rootOk ? t('MP3 folder: {files} files, {linked} songs linked.', { files: r.files, linked: r.linked })
                : r.root ? t('MP3 folder not readable ({path}).', { path: r.root })
                    : t('Songs use an MP3 folder, but none is chosen for this band. An administrator can do that under “Bands”.');
        mediaBox.className = 'media-status' + (r.scannedAt && !r.rootOk ? ' error' : '');
        mediaBox.replaceChildren(...[h('div', { class: 'media-line' }, h('span', {}, line), scan), details].filter(Boolean));
        mediaBox.hidden = false;
    }

    const show = (text, isError) => {
        message.textContent = text;
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = false;
    };

    async function action(fn) {
        if (busy) return;
        busy = true;
        message.hidden = true;
        for (const b of list.querySelectorAll('button')) b.disabled = true;
        try { await fn(); } catch (e) {
            show(e instanceof data.OfflineError ? t('No connection to the server.') : e.message, true);
        }
        busy = false;
        if (alive) await reload();
    }

    const save = (s, button) => action(async () => {
        button.textContent = t('Loading …');
        const r = await data.saveAudioOffline(s.id, (done, total) => {
            if (total) button.textContent = t('Loading MP3s … {done} of {total}', { done, total });
        });
        show(r.failed.length ? t('Not downloaded: {names}', { names: r.failed.join(', ') })
            : t('“{name}” saved on this device with {n} MP3s.', { name: s.name, n: r.saved }), r.failed.length > 0);
    });

    function row(s, onServer, audio) {
        // Saved under "Vocals" means setlist and lyrics only, so the badge counts the MP3s.
        const complete = audio && audio.saved === audio.total;
        const saveBtn = onServer && h('button', { class: 'button', onclick: () => save(s, saveBtn) },
            complete ? t('Update offline copy') : t('Save offline'));
        return h('li', {},
            h('div', { class: 'setlist-info' },
                h('a', { class: 'setlist-name', href: `#/practice/${s.id}` }, s.name),
                h('span', { class: 'setlist-meta' }, s.date && gigDate(s.date) + ' · ', tn(s.songCount, '{n} song', '{n} songs'),
                    audio && (complete ? h('span', { class: 'badge' }, t('available offline'))
                        : ' · ' + t('{saved} of {total} MP3s on this device', { saved: audio.saved, total: audio.total })))),
            h('div', { class: 'setlist-actions' },
                h('a', { class: 'button primary', href: `#/practice/${s.id}` }, t('▶\uFE0E Practice')),
                saveBtn,
                audio && h('button', {
                    class: 'button', onclick: () => action(async () => {
                        await data.removeOffline(s.id);
                        show(t('“{name}” removed from this device with its MP3s.', { name: s.name }), false);
                    }),
                }, t('Remove from device'))));
    }

    async function reload() {
        const result = await data.listSetlists();
        // MP3s on this device per saved setlist.
        const saved = new Map();
        for (const s of result.offline) {
            const setlist = await data.getSetlist(s.id);
            if (setlist) saved.set(s.id, await data.audioOfflineState(setlist));
        }
        if (!alive) return result;
        status.textContent = result.serverReachable ? t('Server connected') : t('Offline – saved setlists only');
        status.className = 'status ' + (result.serverReachable ? 'online' : 'offline');
        // Only setlists from "Setlisten" have MP3s (CSV uploads do not).
        const serverIds = new Set(result.server.map(s => s.id));
        const all = sortByGig([...result.server.filter(s => isEditorSetlist(s.id)),
            ...result.offline.filter(s => !serverIds.has(s.id) && isEditorSetlist(s.id))], isoDate(new Date()));
        list.replaceChildren(...all.map(s => row(s, serverIds.has(s.id), saved.get(s.id))));
        if (!all.length) list.append(h('li', { class: 'hint' }, result.serverReachable
            ? substituteView() ? t('No setlists with you as a substitute yet.') : t('No setlists yet. Add new ones under “Setlists”.')
            : t('Without a connection there are only setlists downloaded beforehand with “Save offline”.')));
        return result;
    }

    (async () => {
        const result = await reload();
        if (alive && result.serverReachable && !substituteView()) showMedia();
    })();

    return () => { alive = false; };
}

// ---------------------------------------------------------------- Player

export function renderPlayer(app, id) {
    let alive = true;
    const audio = new Audio();
    audio.preload = 'metadata';
    let blobUrl = null;
    let tracks = [], current = -1, repeatOne = false, showText = false;
    let setlist = null, settings = null;
    let loadRequest = 0;

    app.replaceChildren(h('div', { class: 'home player' }, h('p', { class: 'hint' }, t('Loading setlist …'))));

    (async () => {
        [setlist, settings] = await Promise.all([data.getSetlist(id), data.getSettings()]);
        if (!alive) return;
        if (!setlist) {
            app.replaceChildren(h('div', { class: 'home' },
                h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS.practice.name)),
                h('p', { class: 'message error' }, t('Setlist not found. Without internet there are only setlists saved on this device.')),
                h('a', { class: 'button', href: TOOLS.practice.href }, `← ${TOOLS.practice.name}`)));
            return;
        }
        applyVoiceColors(settings);
        build();
        // Recordings added since the setlist was saved here. Not while listening: they show up the next time.
        const { changed, outdated } = await data.refreshRecordings(setlist);
        if (!alive) return;
        if (changed && audio.paused) { savePosition(); rebuild(); }
        if (outdated) showMessage(tn(outdated, '{n} song now has another recording for this setlist. “Update offline copy” loads it.',
            '{n} songs now have another recording for this setlist. “Update offline copy” loads them.'), false);
    })();

    // --- UI parts, filled in build()
    const title = h('div', { class: 'np-title' }), sub = h('div', { class: 'np-sub' }), pitchNote = h('p', { class: 'np-pitch', hidden: true });
    const seek = h('input', { type: 'range', class: 'np-seek', min: 0, max: 0, step: 'any', value: 0, 'aria-label': t('Position') });
    const timeNow = h('span', {}, '0:00'), timeAll = h('span', {}, '0:00');
    const playBtn = h('button', { class: 'button primary np-play', 'aria-label': t('Play') }, icon('play'));
    const prevBtn = h('button', { class: 'button np-btn', 'aria-label': t('Back'), title: t('Back (at the start of the song: previous song)') }, icon('prev'));
    const nextBtn = h('button', { class: 'button np-btn', 'aria-label': t('Next') }, icon('next'));
    // Volume of the player (on top of the device volume), remembered per device.
    audio.volume = startVolume(localStorage.getItem(VOLUME_KEY));
    const volume = h('input', { type: 'range', class: 'np-volume', min: 0, max: 1, step: 0.05, value: audio.volume, 'aria-label': t('Volume') });
    const muteBtn = h('button', { class: 'button np-mute', 'aria-label': t('Mute'), title: t('Mute##title') });
    const showVolume = () => {
        const silent = audio.muted || audio.volume === 0;
        setIcon(muteBtn, silent ? 'muted' : 'volume');
        muteBtn.setAttribute('aria-label', silent ? t('Unmute') : t('Mute'));
        muteBtn.title = silent ? t('Unmute##title') : t('Mute##title');
        volume.value = audio.muted ? 0 : audio.volume;
    };
    volume.addEventListener('input', () => {
        audio.volume = Number(volume.value);
        audio.muted = false;
        localStorage.setItem(VOLUME_KEY, String(audio.volume));
        showVolume();
    });
    muteBtn.addEventListener('click', () => {
        if (audio.volume === 0) { audio.volume = DEFAULT_VOLUME; localStorage.setItem(VOLUME_KEY, String(DEFAULT_VOLUME)); audio.muted = false; }
        else audio.muted = !audio.muted;
        showVolume();
    });
    showVolume();
    const recordings = h('div', { class: 'np-recordings', role: 'group', 'aria-label': t('Recording'), hidden: true });
    const repeatBtn = h('button', { class: 'button small', 'aria-pressed': 'false', title: t('Play the current song again and again') }, t('↻ Repeat song'));
    const textBtn = h('button', { class: 'button small', 'aria-pressed': 'false' }, t('¶ Lyrics'));
    const loopBtn = h('button', { class: 'button small', 'aria-pressed': 'false', title: t('Mark a passage and repeat it') }, t('⇄ Passage'));
    const loop = createLoop(audio, showMessage);
    const lyricsBox = h('div', { class: 'player-lyrics lyrics-body', hidden: true });
    const offlineInfo = h('span', { class: 'hint' });
    const offlineBtn = h('button', { class: 'button small' }, t('Save offline'));
    const removeBtn = h('button', { class: 'button small', hidden: true }, t('Remove from device'));
    const allBox = h('input', { type: 'checkbox', checked: data.offlineAll(), onchange: () => { data.setOfflineAll(allBox.checked); refreshOffline(); } });
    const allLabel = h('label', { class: 'check', hidden: true }, allBox, t('all recordings'));
    const progress = h('progress', { max: 1, value: 0, hidden: true });
    const message = h('div', { class: 'message', hidden: true });
    let rows = new Map(); // track index -> row element

    function rebuild() {
        rows = new Map();
        build();
    }

    function build() {
        setTitle(setlist.name, TOOLS.practice.name);
        tracks = buildTracks(setlist.entries, data.recordingChoices());
        const byRow = new Map(tracks.map((t, i) => [t.row, i]));
        const list = h('ol', { class: 'player-list' });
        let n = 0;
        setlist.entries.forEach((e, row) => {
            if (e.isHeader) { list.append(h('li', { class: 'player-section' }, sectionText(e.songName))); return; }
            if (e.isBreak) { list.append(h('li', { class: 'player-break' }, '☕\uFE0E ', breakText(e.songName))); return; }
            // Comments like "!Gitarrenwechsel" never have an MP3, so practice leaves them out.
            if (isFiller(e)) return;
            n++;
            const i = byRow.get(row);
            const li = h('li', {
                class: 'player-row' + (i == null ? ' no-audio' : '') + (e.reserve ? ' reserve' : ''),
                onclick: i == null ? null : () => play(i),
            },
                h('span', { class: 'pl-no' }, n),
                h('span', { class: 'pl-title' }, e.songName, e.reserve && h('span', { class: 'tag' }, t('Reserve'))),
                h('span', { class: 'pl-singer' }, singerText(e.singer)),
                i == null && h('span', { class: 'pl-missing' }, t('no MP3')));
            if (i != null) rows.set(i, li);
            list.append(li);
        });

        const noAudio = !tracks.length;
        app.replaceChildren(h('div', { class: 'home player' },
            h('header', { class: 'home-header' },
                h('a', { class: 'button', href: TOOLS.practice.href }, `← ${TOOLS.practice.name}`), homeLink(),
                // Editor setlists ("e<id>") open directly in the setlist editor; CSV setlists only have the overview.
                !substituteView() && h('a', { class: 'button tool-link t-setlists', href: isEditorSetlist(id) ? `#/editor/${String(id).slice(1)}` : TOOLS.setlists.href,
                    title: t('Open this setlist in the setlist editor') }, t('{icon} Edit setlist', { icon: TOOLS.setlists.icon })),
                h('h1', {}, setlist.name), viewButtons()),
            message,
            noAudio && h('p', { class: 'message error' }, t('This setlist has no songs with an MP3. '),
                t('If it is saved offline, “Update offline copy” helps; otherwise assign the MP3s under “Audio”.')),
            h('section', { class: 'now-playing' },
                title, sub, pitchNote, recordings,
                h('div', { class: 'np-seekrow' }, timeNow, h('div', { class: 'np-seekbox' }, seek, loop.range), timeAll),
                h('div', { class: 'np-controls' }, prevBtn, playBtn, nextBtn),
                h('div', { class: 'np-volumerow' }, muteBtn, volume),
                h('div', { class: 'np-options' }, repeatBtn, loopBtn, textBtn),
                loop.panel),
            lyricsBox,
            h('section', { class: 'player-offline' }, offlineInfo, progress, allLabel, offlineBtn, removeBtn),
            list));

        // Last position in this setlist: selected again, but not played automatically.
        const saved = JSON.parse(localStorage.getItem(POSITION_KEY()) || '{}')[id];
        const start = saved && tracks[saved.index]?.audio.url === saved.url ? saved.index : 0;
        if (tracks.length) load(start, false, saved?.index === start ? saved.time : 0);
        else showNowPlaying();
        refreshOffline();
    }

    // --- Playback

    async function load(i, autoplay, startAt = 0) {
        const track = tracks[i];
        if (!track) return;
        const request = ++loadRequest;
        loop.setSong(track.songId, i === current);
        current = i;
        showNowPlaying();
        const source = await data.audioSource(track.audio);
        if (!alive || request !== loadRequest) { if (source.revoke) URL.revokeObjectURL(source.src); return; }
        if (blobUrl) URL.revokeObjectURL(blobUrl);
        blobUrl = source.revoke ? source.src : null;
        audio.src = source.src;
        if (startAt > 0) audio.addEventListener('loadedmetadata', () => { audio.currentTime = Math.min(startAt, audio.duration || startAt); }, { once: true });
        if (autoplay) {
            try { await audio.play(); }
            catch (e) {
                if (e?.name !== 'AbortError') showMessage(navigator.onLine === false && !source.offline
                    ? t('“{title}” is not saved on this device and cannot be played without internet.', { title: track.title })
                    : t('“{title}” cannot be played.', { title: track.title }), true);
            }
        }
        if (showText) loadLyrics();
    }

    const play = i => load(i, true);
    const toggle = () => {
        if (current < 0 && tracks.length) return play(0);
        if (audio.paused) audio.play().catch(() => { }); else audio.pause();
    };
    const next = () => { if (current + 1 < tracks.length) play(current + 1); };
    const previous = () => {
        const p = previousIndex(current, audio.currentTime);
        if (p.restart) { audio.currentTime = 0; if (p.index !== current) play(p.index); }
        else play(p.index);
    };

    function showNowPlaying() {
        const track = tracks[current];
        title.textContent = track ? track.title : t('No MP3s');
        sub.textContent = track ? [singerText(track.singer), track.artist, sectionText(track.section)].filter(Boolean).join(' · ') : '';
        pitchNote.hidden = !track?.missingPitch;
        pitchNote.textContent = track?.missingPitch ? t('There is no recording at {pitch}, so this one is at another pitch. It can be transposed under “Audio”.', { pitch: track.missingPitch }) : '';
        rows.forEach((li, i) => li.classList.toggle('current', i === current));
        rows.get(current)?.scrollIntoView({ block: 'nearest' });
        playBtn.disabled = prevBtn.disabled = nextBtn.disabled = !track;
        showRecordings();
        updateMediaSession();
    }

    /** Buttons to choose between the recordings of the current song; the choice holds for the song at this pitch on this device. */
    function showRecordings() {
        const track = tracks[current];
        const list = track?.recordings || [];
        recordings.hidden = list.length < 2;
        recordings.replaceChildren(...(list.length < 2 ? [] : list).map(r => {
            const on = recordingId(r) === recordingId(track.audio);
            return h('button', {
                type: 'button', class: 'chip small' + (on ? ' on' : ''), 'aria-pressed': String(on), title: r.name,
                onclick: () => { if (!on) switchTo(r); },
            }, recordingName(r, list));
        }));
    }
    function switchTo(rec) {
        const playing = !audio.paused;
        data.chooseRecording(tracks[current].choiceKey, recordingId(rec));
        // The song may be in the setlist more than once.
        tracks = buildTracks(setlist.entries, data.recordingChoices());
        showMessage('', false);
        load(current, playing, audio.currentTime); // usually the same song in another key: go on at the same place
        refreshOffline();
    }

    function showMessage(text, isError) {
        message.textContent = text;
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    }

    function savePosition() {
        const t = tracks[current];
        if (!t) return;
        const all = JSON.parse(localStorage.getItem(POSITION_KEY()) || '{}');
        all[id] = { index: current, url: t.audio.url, time: Math.floor(audio.currentTime || 0) };
        localStorage.setItem(POSITION_KEY(), JSON.stringify(all));
    }

    // --- Media Session: lock screen, notification, headphone and car buttons
    const ms = 'mediaSession' in navigator ? navigator.mediaSession : null;
    function updateMediaSession() {
        const t = tracks[current];
        if (!ms || !t || typeof MediaMetadata === 'undefined') return;
        ms.metadata = new MediaMetadata({
            title: t.title, artist: [singerText(t.singer), t.artist].filter(Boolean).join(' · '), album: setlist.name,
            artwork: [{ src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png' },
                { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png' }],
        });
    }
    function updatePositionState() {
        if (!ms?.setPositionState || !Number.isFinite(audio.duration) || audio.duration <= 0) return;
        try { ms.setPositionState({ duration: audio.duration, playbackRate: audio.playbackRate, position: Math.min(audio.currentTime, audio.duration) }); }
        catch { }
    }
    const handlers = {
        play: () => audio.play().catch(() => { }),
        pause: () => audio.pause(),
        stop: () => { audio.pause(); audio.currentTime = 0; },
        previoustrack: previous,
        nexttrack: next,
        seekbackward: d => { audio.currentTime = Math.max(0, audio.currentTime - (d?.seekOffset || 10)); },
        seekforward: d => { audio.currentTime = Math.min(audio.duration || 0, audio.currentTime + (d?.seekOffset || 10)); },
        seekto: d => { if (d?.seekTime != null) audio.currentTime = d.seekTime; },
    };
    if (ms) for (const [action, fn] of Object.entries(handlers)) { try { ms.setActionHandler(action, fn); } catch { } }

    // --- Audio events
    let seeking = false, lastSaved = 0;
    audio.addEventListener('play', () => { setIcon(playBtn, 'pause'); playBtn.setAttribute('aria-label', t('Pause##player')); if (ms) ms.playbackState = 'playing'; });
    audio.addEventListener('pause', () => { setIcon(playBtn, 'play'); playBtn.setAttribute('aria-label', t('Play')); if (ms) ms.playbackState = 'paused'; savePosition(); });
    audio.addEventListener('loadedmetadata', () => { seek.max = audio.duration || 0; timeAll.textContent = formatTime(audio.duration); updatePositionState(); });
    audio.addEventListener('timeupdate', () => {
        if (!seeking) seek.value = audio.currentTime;
        timeNow.textContent = formatTime(audio.currentTime);
        if (Date.now() - lastSaved > 5000) { lastSaved = Date.now(); savePosition(); updatePositionState(); }
    });
    audio.addEventListener('ended', () => {
        if (loop.ended()) return;
        const n = nextAfterEnd(current, tracks.length, repeatOne);
        if (n === current) { audio.currentTime = 0; audio.play().catch(() => { }); }
        else if (n >= 0) play(n);
        else { if (ms) ms.playbackState = 'none'; }
    });
    audio.addEventListener('error', () => {
        if (!audio.src) return;
        const track = tracks[current];
        showMessage(track ? navigator.onLine === false
            ? t('“{title}” could not be loaded (offline and not saved on this device).', { title: track.title })
            : t('“{title}” could not be loaded.', { title: track.title }) : '', true);
    });
    seek.addEventListener('input', () => { seeking = true; timeNow.textContent = formatTime(Number(seek.value)); });
    seek.addEventListener('change', () => { audio.currentTime = Number(seek.value); seeking = false; });

    playBtn.addEventListener('click', toggle);
    prevBtn.addEventListener('click', previous);
    nextBtn.addEventListener('click', next);
    repeatBtn.addEventListener('click', () => {
        repeatOne = !repeatOne;
        repeatBtn.setAttribute('aria-pressed', String(repeatOne));
        repeatBtn.classList.toggle('active', repeatOne);
    });
    loopBtn.addEventListener('click', () => {
        const open = loop.panel.hidden;
        loop.panel.hidden = !open;
        loopBtn.setAttribute('aria-pressed', String(open));
        loopBtn.classList.toggle('active', open);
    });
    textBtn.addEventListener('click', () => {
        showText = !showText;
        textBtn.setAttribute('aria-pressed', String(showText));
        textBtn.classList.toggle('active', showText);
        lyricsBox.hidden = !showText;
        if (showText) { loadLyrics(); revealLyrics(); }
    });

    // The player card is sticky, so after scrolling down the song list the lyrics box sits above the
    // viewport behind it. Scroll up until the lyrics start right below the card.
    function revealLyrics() {
        const card = lyricsBox.previousElementSibling;
        const cardBottom = card ? card.getBoundingClientRect().bottom : 0;
        const top = lyricsBox.getBoundingClientRect().top;
        if (top >= cardBottom) return;
        const gap = 8;
        window.scrollTo({ top: Math.max(0, window.scrollY + top - cardBottom - gap), behavior: 'smooth' });
    }

    let lyricsRequest = 0;
    async function loadLyrics() {
        const track = tracks[current];
        const request = ++lyricsRequest;
        if (!track?.lyrics) { lyricsBox.replaceChildren(h('p', { class: 'hint' }, t('No lyrics for this song.'))); return; }
        if (lyricsBox.dataset.file === track.lyrics) return;
        lyricsBox.dataset.file = track.lyrics;
        lyricsBox.replaceChildren(h('p', { class: 'hint' }, t('Loading lyrics …')));
        const doc = await data.getLyrics(track.lyrics);
        if (request !== lyricsRequest || !alive) return;
        if (!doc) { lyricsBox.replaceChildren(h('p', { class: 'hint' }, t('Lyrics not available.'))); delete lyricsBox.dataset.file; return; }
        const page = h('div', { class: 'lyrics-doc' });
        renderLyrics(page, doc.html);
        lyricsBox.replaceChildren(page);
        lyricsBox.scrollTop = 0;
    }

    // --- Offline
    let offlineBusy = false;
    async function refreshOffline() {
        if (!setlist) return;
        const s = await data.audioOfflineState(setlist);
        const local = (await data.listSetlists()).offline.some(x => x.id === id);
        if (!alive || offlineBusy) return;
        allLabel.hidden = !setlist.entries.some(e => e.recordings?.length > 1);
        if (!s.total) { offlineInfo.textContent = ''; offlineBtn.hidden = true; removeBtn.hidden = !local; return; }
        offlineInfo.textContent = s.saved === s.total
            ? t('All {n} MP3s on this device ({size}).', { n: s.total, size: formatBytes(s.bytes) })
            : s.saved ? t('{saved} of {total} MP3s on this device, {size} in total.', { saved: s.saved, total: s.total, size: formatBytes(s.bytes) })
                : t('{n} MP3s, {size}. Download them to the device to practice without internet.', { n: s.total, size: formatBytes(s.bytes) });
        offlineBtn.hidden = false;
        offlineBtn.textContent = local ? t('Update offline copy') : t('Save offline');
        removeBtn.hidden = !local;
    }
    offlineBtn.addEventListener('click', async () => {
        if (offlineBusy) return;
        offlineBusy = true;
        offlineBtn.disabled = removeBtn.disabled = true;
        progress.hidden = false;
        showMessage('', false);
        try {
            const r = await data.saveAudioOffline(id, (done, total) => {
                progress.max = Math.max(1, total);
                progress.value = done;
                offlineInfo.textContent = t('Loading MP3s … {done} of {total}', { done, total });
            });
            showMessage(r.failed.length ? t('Not downloaded: {names}', { names: r.failed.join(', ') }) : t('“{name}” saved on this device with {n} MP3s.', { name: setlist.name, n: r.saved }), r.failed.length > 0);
            // The saved copy is the newest one: use it from now on (same order, maybe new MP3s).
            if (alive && r.setlist.entries.length && JSON.stringify(buildTracks(r.setlist.entries, data.recordingChoices())) !== JSON.stringify(tracks) && audio.paused) {
                setlist = r.setlist;
                rebuild();
            }
        } catch (e) {
            showMessage(t('Saving offline failed: {error}', { error: e instanceof data.OfflineError ? t('no connection to the server') : e.message }), true);
        }
        offlineBusy = false;
        offlineBtn.disabled = removeBtn.disabled = false;
        progress.hidden = true;
        refreshOffline();
    });
    removeBtn.addEventListener('click', async () => {
        await data.removeOffline(id);
        showMessage(t('“{name}” removed from this device with its MP3s.', { name: setlist.name }), false);
        refreshOffline();
    });

    function onKey(e) {
        if (e.target.closest?.('input, textarea, [contenteditable]') || e.ctrlKey || e.altKey || e.metaKey) return;
        if (e.key === ' ') { e.preventDefault(); toggle(); }
    }
    document.addEventListener('keydown', onKey);

    return () => {
        alive = false;
        savePosition();
        loop.stop();
        audio.pause();
        audio.removeAttribute('src');
        audio.load();
        if (blobUrl) URL.revokeObjectURL(blobUrl);
        document.removeEventListener('keydown', onKey);
        if (ms) {
            for (const action of Object.keys(handlers)) { try { ms.setActionHandler(action, null); } catch { } }
            ms.metadata = null;
            ms.playbackState = 'none';
        }
    };
}
