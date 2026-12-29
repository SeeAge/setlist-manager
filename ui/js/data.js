// Loads setlists, lyrics and settings from the server and keeps a copy on the device,
// so the stage view works without internet. Server first, device copy as fallback.

import { currentViews } from './addresses.js';
import { serverError, t } from './i18n.js';
import { bandKey, bandUrl } from './bands.js';
import { isSetlistKey } from './bands-core.js';
import { isEditorSetlist, songGaps, stageDiffers, takeSheetBackgrounds } from './core.js';
import { chosenAudio, recordingId } from './player-core.js';
import { knownSession, serverFetch } from './session.js';

const DATA_CACHE = 'setlist-data-v1';
const keyUrl = key => new URL('/__offline__/' + encodeURIComponent(key), location.origin).href;
const TIMEOUT_MS = 10000;

// Keys are per band (bandKey); storedGet/storedKeys see the copies of all bands.
async function storedGet(key) {
    const cache = await caches.open(DATA_CACHE);
    const res = await cache.match(keyUrl(key));
    return res ? res.json() : null;
}
const localGet = key => storedGet(bandKey(key));
async function localSet(key, value) {
    const cache = await caches.open(DATA_CACHE);
    await cache.put(keyUrl(bandKey(key)), new Response(JSON.stringify(value), { headers: { 'Content-Type': 'application/json' } }));
}
async function localRemove(key) {
    const cache = await caches.open(DATA_CACHE);
    await cache.delete(keyUrl(bandKey(key)));
}
async function storedKeys() {
    const cache = await caches.open(DATA_CACHE);
    const base = keyUrl('');
    return (await cache.keys())
        .map(r => decodeURIComponent(r.url.substring(base.length)));
}
/** Keys of this band that start with prefix, without the band part. */
async function localKeys(prefix) {
    const own = bandKey('');
    return (await storedKeys()).filter(k => k.startsWith(own + prefix)).map(k => k.substring(own.length));
}

/** Error for "server not reachable" (offline, timeout, proxy down) or not signed in: the copies on the device count. */
export class OfflineError extends Error { }

async function api(path, options = {}, timeout = TIMEOUT_MS) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), { ...options, cache: 'no-store' }, { timeout });
    } catch {
        throw new OfflineError(t('Server not reachable'));
    }
    if (res.status === 401) throw new OfflineError(t('Please sign in'));
    if (res.status === 404) return null;
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw new Error(message);
    }
    return res.status === 204 ? true : res.json();
}

const sheetIds = entries => [...new Set(entries.map(e => e.sheetId).filter(id => id > 0))];

const summary = s => ({
    id: s.id, name: s.name, uploaded: s.uploaded, date: s.date,
    songCount: s.entries.filter(e => !e.isHeader && e.lyricsFileName).length,
    sheetCount: s.entries.filter(e => e.sheetId > 0 && e.reserve !== 'x').length,
    sheetsSaved: !!s.sheetsSaved, // copies from before there were sheets have none
    gaps: isEditorSetlist(s.id) ? songGaps(s.entries, s.missingLyrics) : undefined,
});

/** Server list and device list. serverReachable=false when offline. */
export async function listSetlists() {
    const offline = [];
    for (const key of await localKeys('setlist:')) {
        const s = await localGet(key);
        if (s) offline.push(summary(s));
    }
    try {
        const server = await api('/api/setlists') || [];
        await updateNames(server, offline);
        return { server, offline, serverReachable: true };
    } catch (e) {
        if (e instanceof OfflineError) return { server: [], offline, serverReachable: false };
        throw e;
    }
}

/** Copies on the device take over the name and the date of the gig, so that they are found and in the right order offline too. */
async function updateNames(server, offline) {
    const current = new Map(server.map(s => [s.id, s]));
    for (const copy of offline) {
        const now = current.get(copy.id);
        if (!now || now.date === copy.date && now.name === copy.name) continue;
        const setlist = await localGet('setlist:' + copy.id);
        if (!setlist) continue;
        copy.date = setlist.date = now.date;
        copy.name = setlist.name = now.name;
        await localSet('setlist:' + copy.id, setlist);
    }
}

/** Setlist from the device if saved there, otherwise from the server. */
export async function getSetlist(id) {
    const local = await localGet('setlist:' + id);
    if (local) return local;
    try { return await api(`/api/setlists/${encodeURIComponent(id)}`); }
    catch { return null; }
}

/**
 * Setlist with a field that copies saved on the device before that feature do not have.
 * With a connection it is added once and kept.
 */
async function getSetlistWith(field, id) {
    const setlist = await getSetlist(id);
    if (!setlist || setlist.entries.some(e => e[field]) || !(await localGet('setlist:' + id))) return setlist;
    try {
        const fresh = await api(`/api/setlists/${encodeURIComponent(id)}`);
        const values = new Map((fresh?.entries || []).filter(e => e[field]).map(e => [e.songName, e[field]]));
        if (values.size) {
            for (const e of setlist.entries) if (values.has(e.songName)) e[field] = values.get(e.songName);
            await localSet('setlist:' + id, setlist);
        }
    } catch { }
    return setlist;
}
/** For each row of a setlist its row in the server's version (undefined = not there any more). */
function matchRows(setlist, fresh) {
    // The same song can be in the setlist with different singers, so the position decides if nothing moved.
    const same = fresh.length === setlist.entries.length && fresh.every((e, i) => e.songName === setlist.entries[i].songName && e.singer === setlist.entries[i].singer);
    return setlist.entries.map((e, i) => same ? fresh[i] : fresh.find(x => x.songName === e.songName && x.singer === e.singer));
}

/** Is the setlist on the server newer than the copy on this device? Both as in the lists (summary). */
export const copyOutdated = (server, copy) => !!server && !!copy && Date.parse(server.uploaded) > Date.parse(copy.uploaded);

// Fields of the columns a band can add to the live views (stage-columns.js), and the mark for duets.
const COLUMN_FIELDS = ['nr', 'durationSec', 'bass', 'startNote', 'startBy', 'solos', 'genre', 'year', 'comment', 'artist', 'key', 'bpm', 'duet'];
/**
 * Copies saved on the device before the columns could be chosen or duets were marked lack some of their fields. With a connection they are
 * added once and kept. Returns true when the setlist got new values.
 */
export async function addColumnFields(setlist) {
    if ((setlist.columnFields && setlist.duetField) || !(await localGet('setlist:' + setlist.id))) return false;
    try {
        const fresh = await api(`/api/setlists/${encodeURIComponent(setlist.id)}`);
        if (!fresh) return false;
        matchRows(setlist, fresh.entries).forEach((f, i) => {
            for (const field of COLUMN_FIELDS) setlist.entries[i][field] ??= f?.[field];
        });
        setlist.columnFields = setlist.duetField = true;
        await localSet('setlist:' + setlist.id, setlist);
        return true;
    } catch { return false; }
}

/**
 * Has the setlist been changed on the server since it was saved on this device? false without a copy or a connection.
 * The background of the sheets is no such change: setlist (as shown) and the copy just take it over.
 */
export async function setlistOutdated(setlist) {
    const key = 'setlist:' + setlist.id;
    const copy = await localGet(key);
    if (!copy) return false;
    try {
        const fresh = await api(`/api/setlists/${encodeURIComponent(setlist.id)}`);
        if (fresh) {
            takeSheetBackgrounds(setlist.entries, fresh.entries);
            if (takeSheetBackgrounds(copy.entries, fresh.entries)) await localSet(key, copy);
        }
        return stageDiffers(copy, fresh);
    } catch { return false; }
}

/** Setlist for the metronome. */
export const getSetlistWithTempo = id => getSetlistWith('bpm', id);
/** Setlist for the keyboarder. */
export async function getSetlistWithSheets(id) {
    const setlist = await getSetlist(id);
    // Copies saved before there were keys: take over which sheet belongs to which row, and its key.
    if (!setlist || setlist.entries.some(e => e.key) || !(await localGet('setlist:' + id))) return setlist;
    try {
        const fresh = (await api(`/api/setlists/${encodeURIComponent(id)}`))?.entries || [];
        matchRows(setlist, fresh).forEach((f, i) => {
            if (!f) return;
            const e = setlist.entries[i];
            if ((f.sheetId || 0) !== (e.sheetId || 0)) setlist.sheetsSaved = false;
            for (const field of ['sheetId', 'sheetKey', 'key', 'transpose']) e[field] = f[field];
        });
        await localSet('setlist:' + id, setlist);
    } catch { }
    return setlist;
}

// Column changes are sent one after the other; opening a view waits for them, so it never shows an older choice.
let savingColumns = Promise.resolve();
/** Stores the columns of a live view for the whole band ([] = standard) and on this device. */
export function saveStageColumns(view, columns) {
    const sent = savingColumns.then(async () => {
        const stored = await api('/api/stage/columns', {
            method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ view, columns }),
        });
        const settings = await localGet('settings');
        if (settings) await localSet('settings', { ...settings, columns: stored });
    });
    savingColumns = sent.catch(() => { });
    return sent;
}

/** May this user change setlists, and with them the columns of the live views? false when offline. */
export async function canEditSetlists() {
    try { return !!(await api('/api/me'))?.identity?.roles?.some(r => r === 'admin' || r === 'setlist'); } catch { return false; }
}

export async function getSettings() {
    await savingColumns;
    try {
        const s = await api('/api/settings');
        if (s) { await localSet('settings', s); return s; }
    } catch { }
    const saved = await localGet('settings');
    return saved ? { ...saved, columns: currentViews(saved.columns) } : { singers: [], guitars: [] };
}

async function fetchLyrics(fileName) {
    try {
        const doc = await api(`/api/lyrics/${encodeURIComponent(fileName)}`);
        if (doc) await localSet('lyrics:' + fileName, doc);
        return doc;
    } catch { return null; }
}

/** Lyrics HTML from the device, otherwise from the server. */
export async function getLyrics(fileName) {
    return (await localGet('lyrics:' + fileName)) || fetchLyrics(fileName);
}

// Scans can be large, so a sheet gets more time than the other requests.
async function fetchSheet(id) {
    try {
        const doc = await api(`/api/sheets/${id}/stage`, {}, 60000);
        if (doc) await localSet('sheet:' + id, doc);
        return doc;
    } catch { return null; }
}

/** Sheet of the keyboarder with its images from the device, otherwise from the server. */
export async function getSheet(id) {
    return (await localGet('sheet:' + id)) || fetchSheet(id);
}

/**
 * Downloads a setlist with all lyrics, the sheets of the keyboarder and the settings onto this device.
 * Lyrics are always downloaded again, so changed DOCX files are picked up.
 */
export async function saveOffline(id) {
    const setlist = await api(`/api/setlists/${encodeURIComponent(id)}`);
    if (!setlist) throw new Error(t('Setlist not found'));
    if (navigator.storage?.persist) { try { await navigator.storage.persist(); } catch { } }
    await getSettings();
    const files = [...new Set(setlist.entries.filter(e => !e.isHeader && e.lyricsFileName).map(e => e.lyricsFileName))];
    const missing = [];
    let saved = 0;
    for (const f of files) {
        if (await fetchLyrics(f)) saved++; else missing.push(f);
    }
    const sheets = sheetIds(setlist.entries);
    const missingSheets = [];
    for (const id of sheets) {
        if (!(await fetchSheet(id))) missingSheets.push(setlist.entries.find(e => e.sheetId === id).songName);
    }
    setlist.missingLyrics = missing;
    setlist.sheetsSaved = missingSheets.length === 0;
    setlist.columnFields = setlist.duetField = true;
    await localSet('setlist:' + id, setlist);
    await pruneAudio(); // MP3s of an older version of this setlist
    return { setlist, saved, missing, sheets: sheets.length - missingSheets.length, missingSheets };
}

/** Removes a setlist from the device, and the MP3s no other saved setlist needs. */
export async function removeOffline(id) {
    await localRemove('setlist:' + id);
    await pruneAudio();
}

// ---------------------------------------------------------------- MP3s (player)
// MP3s of a setlist are kept in their own cache, keyed by their URL with the file version (?v=),
// so a changed file in the Nextcloud gets downloaded again and the old copy is dropped.

const AUDIO_CACHE = 'setlist-audio-v1';

const CHOICES_KEY = () => bandKey('sv-recordings');
/** Recording chosen per song on this device: choiceKey -> recordingId; songs without a choice play the one the server suggests. */
export function recordingChoices() {
    try { return JSON.parse(localStorage.getItem(CHOICES_KEY())) || {}; } catch { return {}; }
}
export function chooseRecording(key, id) {
    localStorage.setItem(CHOICES_KEY(), JSON.stringify({ ...recordingChoices(), [key]: id }));
}

const ALL_KEY = 'sv-offline-all-recordings';
/** "Save offline" takes all recordings of the songs instead of only the ones to play. Per device. */
export const offlineAll = () => localStorage.getItem(ALL_KEY) === '1';
export const setOfflineAll = on => localStorage.setItem(ALL_KEY, on ? '1' : '');

const distinct = files => [...new Map(files.filter(f => f?.url).map(f => [f.url, f])).values()];
const allAudio = setlist => distinct(setlist.entries.flatMap(e => [e.audio, ...(e.recordings || [])]));
/** Distinct audio files of a setlist to save on this device, in setlist order. */
export function audioFiles(setlist) {
    if (offlineAll()) return allAudio(setlist);
    const choices = recordingChoices();
    return distinct(setlist.entries.map(e => chosenAudio(e, choices)));
}

/**
 * Takes over recordings added on the server since the setlist was saved on this device. The one to play stays
 * as in the copy, because its file is on the device, unless the new one is there, too.
 * Returns { changed, outdated }: something is new; songs that would play another recording after updating the copy.
 */
export async function refreshRecordings(setlist) {
    const nothing = { changed: false, outdated: 0 };
    if (!(await localGet('setlist:' + setlist.id))) return nothing;
    try {
        const fresh = await api(`/api/setlists/${encodeURIComponent(setlist.id)}`);
        if (!fresh) return nothing;
        const before = JSON.stringify(setlist.entries);
        const cache = await caches.open(AUDIO_CACHE);
        let outdated = 0;
        const rows = matchRows(setlist, fresh.entries);
        for (const [i, f] of rows.entries()) {
            if (!f) continue;
            const e = setlist.entries[i];
            e.recordings = f.recordings;
            e.songId = f.songId;
            const other = e.audio && f.audio && recordingId(e.audio) !== recordingId(f.audio);
            if (other && !(await cache.match(f.audio.url))) { outdated++; continue; }
            if (other || !e.audio) e.audio = f.audio;
            e.tune = f.tune;
            e.pitchMissing = f.pitchMissing;
        }
        if (JSON.stringify(setlist.entries) === before) return { changed: false, outdated };
        await localSet('setlist:' + setlist.id, setlist);
        return { changed: true, outdated };
    } catch { return nothing; }
}

// The passages belong to the user, and somebody else may sign in on this device.
const marksKey = () => 'marks:' + (knownSession()?.identity?.user || '');
/** Own passages of all songs of the band; offline the ones last seen on this device. */
export async function practiceMarks() {
    try {
        const list = await api('/api/practice/marks');
        if (list) { await localSet(marksKey(), list); return list; }
    } catch { }
    return await localGet(marksKey()) || [];
}
/** Adds a passage (id 0) or changes one; returns it as saved. */
export async function savePracticeMark(mark) {
    const { id, ...rest } = mark;
    const saved = await api('/api/practice/marks' + (id ? `/${id}` : ''), {
        method: id ? 'PUT' : 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(rest),
    });
    if (!saved) throw new Error(t('This passage no longer exists.'));
    return saved;
}
export const deletePracticeMark = id => api(`/api/practice/marks/${id}`, { method: 'DELETE' });

/** Which of the setlist's MP3s are on this device: { total, saved, bytes, savedBytes }. */
export async function audioOfflineState(setlist) {
    const files = audioFiles(setlist);
    const cache = await caches.open(AUDIO_CACHE);
    let saved = 0, savedBytes = 0;
    for (const f of files) {
        if (await cache.match(f.url)) { saved++; savedBytes += f.size || 0; }
    }
    return { total: files.length, saved, bytes: files.reduce((n, f) => n + (f.size || 0), 0), savedBytes };
}

/**
 * Saves a setlist for practice on this device: setlist, lyrics (saveOffline) and all MP3s.
 * onProgress(done, total) after each file. Files already on the device are skipped.
 */
export async function saveAudioOffline(id, onProgress = () => { }) {
    const { setlist } = await saveOffline(id);
    const files = audioFiles(setlist);
    const cache = await caches.open(AUDIO_CACHE);
    const failed = [];
    let done = 0;
    onProgress(done, files.length);
    for (const f of files) {
        if (!(await cache.match(f.url))) {
            try {
                const res = await serverFetch(f.url, { cache: 'no-store' });
                if (!res.ok) throw new Error(serverError(null, res.status));
                await cache.put(f.url, res);
            } catch (e) {
                if (e?.name === 'QuotaExceededError') throw new Error(t('No storage space left on this device.'));
                failed.push(setlist.entries.find(e => e.audio?.url === f.url || e.recordings?.some(r => r.url === f.url))?.songName || f.url);
            }
        }
        onProgress(++done, files.length);
    }
    await pruneAudio();
    return { setlist, saved: files.length - failed.length, failed };
}

/**
 * Deletes MP3s that no setlist saved on this device needs, of any band (also old versions of changed files).
 * Every recording of its songs counts as needed, so changing the choice loses nothing.
 */
export async function pruneAudio() {
    const keep = new Set();
    for (const key of (await storedKeys()).filter(isSetlistKey)) {
        const s = await storedGet(key);
        for (const f of s ? allAudio(s) : []) keep.add(new URL(f.url, location.origin).href);
    }
    const cache = await caches.open(AUDIO_CACHE);
    for (const req of await cache.keys()) {
        if (!keep.has(req.url)) await cache.delete(req);
    }
}

/**
 * Source for the audio element: the copy on the device as a blob URL (works offline, seeking included),
 * otherwise the server URL. The caller revokes blob URLs (revoke === true).
 */
export async function audioSource(audio) {
    try {
        const cache = await caches.open(AUDIO_CACHE);
        const res = await cache.match(audio.url);
        if (res) return { src: URL.createObjectURL(await res.blob()), revoke: true, offline: true };
    } catch { }
    return { src: audio.url, revoke: false, offline: false };
}

/** Removes everything saved for offline use, of all bands. */
export async function clearDevice() {
    await Promise.all([caches.delete(DATA_CACHE), caches.delete(AUDIO_CACHE)]);
}

/** Link status of the MP3 folder on the server ({ enabled, report, canScan }); null when offline. */
export async function mediaStatus() {
    try { return await api('/api/media'); } catch { return null; }
}

export const scanMedia = () => api('/api/media/scan', { method: 'POST' });

export async function uploadSetlist(file) {
    const form = new FormData();
    form.append('file', file, file.name);
    return api('/api/setlists', { method: 'POST', body: form });
}

export const deleteOnServer = id => api(`/api/setlists/${encodeURIComponent(id)}`, { method: 'DELETE' });
