// Setlist-Manager web app: overview of all tools (#/), stage setlists (#/vocals) and stage view (#/vocals/<id>),
// and the same two pages for the drummer with a metronome (#/metronome, #/metronome/<id>) and for the keyboarder
// with sheets (#/keyboard, #/keyboard/<id>) instead of the lyrics.
import './addresses.js'; // first: turns former addresses into the current ones
import { locale, t, tn, tx } from './i18n.js';
import { sectionText, breakText, songText, singerText } from './data-texts.js';
import {
    StageNavigator, hasLyrics, isBreak, parseDuration, singerColor, singerParts, titleParts, duetTitle, guitarColor, formatHours, formatMinutes, formatClock,
    stepZoom, classifyTouch, isDoubleTap, isEditorSetlist, isSong, isMetronomeStop, hasSheet, formatTranspose, isSheetStop, songGaps, shortList, isoDate, sortByGig,
} from './core.js';
import * as data from './data.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { bandUrl, initBands, noBands } from './bands.js';
import { renderEditorList, renderEditor } from './editor.js';
import { listStats } from './editor-core.js';
import { renderPrint } from './print.js';
import { renderSongbase } from './songbase.js';
import { LYRICS, SHEETS, renderTextList, renderTextEditor, renderColorSettings } from './lyrics-editor.js';
import { renderPersons } from './persons.js';
import { renderGigs } from './gigs.js';
import { renderCalendar } from './calendar.js';
import { renderLogbook } from './logbook.js';
import { renderFees } from './fees.js';
import { STATES as GIG_STATES, isCancelled } from './gigs-core.js';
import { renderAudio } from './audio.js';
import { renderLyrics, applyVoiceColors } from './lyrics-view.js';
import { renderPracticeList, renderPlayer } from './player.js';
import { createMetronome, entryConfig } from './metronome.js';
import { formatBpm } from './metronome-core.js';
import { visibleColumns, columnsToStore } from './columns-core.js';
import { columnPanel } from './column-panel.js';
import { STAGE_COLUMNS, STAGE_VIEWS } from './stage-columns.js';
import { serverFetch, substituteView } from './session.js';
import { isAdmin, needsNoBand, openToSubstitutes, seesTerms } from './session-core.js';
import { accountLinks, renderAccount, renderUsers } from './users.js';
import { renderBands } from './band-admin.js';
import { registerServiceWorker } from './update.js';
import { fullscreenToggle } from './fullscreen.js';
import { APP_NAME, TOOLS, appLogo, bandSwitch, gigDate, homeLink, languageSelect, setTitle, viewButtons, toolForHash, toolButton, trackReturn, privacyLink } from './nav.js';

const app = document.getElementById('app');

/** AGPL section 13: everyone who uses the app over the network can get its source. Changed versions link to their own. */
const SOURCE_URL = 'https://github.com/SeeAge/setlist-manager';

let cleanup = null;
let songbase = null;
function route() {
    if (substituteView() && !openToSubstitutes(location.hash)) { location.replace('#/'); return; }
    if (noBands() && !needsNoBand(location.hash)) { location.replace('#/'); return; }
    trackReturn(location.hash);
    const s = location.hash.match(/^#\/songs(?:\/(\w+))?\/?$/);
    // Within the Songbase only the side panel changes; table, search and filters stay.
    if (s && songbase) { songbase.select(s[1]); return; }
    if (cleanup) { cleanup(); cleanup = null; }
    songbase = null;
    const m = location.hash.match(/^#\/(vocals|metronome|keyboard)(?:\/([A-Za-z0-9]+))?/);
    // The stage is black in both themes.
    document.documentElement.classList.toggle('on-stage', !!m?.[2]);
    document.documentElement.dataset.tool = toolForHash(location.hash);
    window.svTheme.apply();
    const e = location.hash.match(/^#\/editor(?:\/(\d+))?/);
    const p = location.hash.match(/^#\/print\/(\d+)(?:\/(\w+))?/);
    const t = location.hash.match(/^#\/lyrics(?:\/(\d+|new|colors))?/);
    const n = location.hash.match(/^#\/sheets(?:\/(\d+|new))?/);
    const u = location.hash.match(/^#\/practice(?:\/([A-Za-z0-9]+))?/);
    if (m?.[2]) renderStage(m[2], m[1]);
    else if (u?.[1]) cleanup = renderPlayer(app, u[1]);
    else if (u) cleanup = renderPracticeList(app);
    else if (m) renderStageList(m[1]);
    else if (t?.[1] === 'colors') cleanup = renderColorSettings(app);
    else if (t?.[1]) cleanup = renderTextEditor(app, LYRICS, t[1]);
    else if (t) cleanup = renderTextList(app, LYRICS);
    else if (n?.[1]) cleanup = renderTextEditor(app, SHEETS, n[1]);
    else if (n) cleanup = renderTextList(app, SHEETS);
    else if (p) cleanup = renderPrint(app, Number(p[1]), p[2] || 'normal');
    else if (s) { songbase = renderSongbase(app, s[1]); cleanup = songbase.cleanup; }
    else if (e?.[1]) cleanup = renderEditor(app, Number(e[1]));
    else if (e) cleanup = renderEditorList(app);
    else if (/^#\/gigs\b/.test(location.hash)) cleanup = renderGigs(app, Number(location.hash.match(/^#\/gigs\/(\d+)/)?.[1]));
    else if (/^#\/calendar\b/.test(location.hash)) cleanup = renderCalendar(app);
    else if (/^#\/logbook\b/.test(location.hash)) cleanup = renderLogbook(app);
    else if (/^#\/fees\b/.test(location.hash)) cleanup = renderFees(app);
    else if (/^#\/people\b/.test(location.hash)) cleanup = renderPersons(app);
    else if (/^#\/audio\b/.test(location.hash)) cleanup = renderAudio(app);
    else if (/^#\/bands\b/.test(location.hash)) renderBands(app);
    else if (/^#\/users\b/.test(location.hash)) renderUsers(app);
    else if (/^#\/account\b/.test(location.hash)) renderAccount(app);
    else renderHome();
}
// The server offers other bands than this device knew: the overview starts anew, a tool in use is left alone.
window.addEventListener('sv-bands-changed', () => { if (/^(#\/?)?$/.test(location.hash)) location.reload(); });
// Where the user came from: the lyrics editor offers to go back there (editor, Songbase).
window.addEventListener('hashchange', e => { window.svPreviousHash = new URL(e.oldURL).hash; route(); });

registerServiceWorker();

// ---------------------------------------------------------------- Overview

/** Release or, for a dev version, the commit; both lead to GitHub. Without internet the one the server had last. */
function versionText(v) {
    if (!v) return [];
    const link = (path, text) => h('a', { href: `${SOURCE_URL}/${path}`, target: '_blank', rel: 'noopener' }, text);
    if (v.release) return [' ', ...tx('Version {version}', { version: link(`releases/tag/${v.release}`, v.release.replace(/^v/, '')) })];
    if (v.commit) return [' ', ...tx('Dev version {commit}', { commit: link(`commit/${v.commit}`, v.commit.slice(0, 7)) })];
    return [' ', t('Dev version')];
}

/** Overview for somebody without a band: there is nothing to show yet. */
function renderNoBands() {
    setTitle();
    const hint = h('p', { class: 'message' });
    const onSession = info => hint.replaceChildren(...isAdmin(info?.identity)
        ? tx('No band is assigned to you. You can assign yourself bands under {link}.', { link: h('a', { href: '#/users' }, t('Users')) })
        : [t('No band is assigned to you. Please ask an administrator.')]);
    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, h('h1', { class: 'app-name' }, appLogo(), APP_NAME), accountLinks(onSession), languageSelect(), viewButtons()),
        hint, h('footer', { class: 'hint' }, privacyLink())));
}

function renderHome() {
    if (noBands()) { renderNoBands(); return; }
    setTitle();
    const substitute = substituteView();
    const status = h('span', { class: 'status' });
    const upcoming = h('ul', { class: 'setlists' }, h('li', { class: 'hint' }, t('Loading …')));
    const tile = (key, text = TOOLS[key].text) => {
        const tool = TOOLS[key];
        return h('a', { class: `tile t-${key}`, href: tool.href },
            h('span', { class: 'tile-icon', 'aria-hidden': 'true' }, tool.icon),
            h('span', { class: 'tile-name' }, tool.name),
            h('span', { class: 'tile-text' }, text));
    };
    const version = h('span', { class: 'app-version' });
    const fees = tile('fees'); // only for those who may see them
    const onSession = info => { fees.hidden = !seesTerms(info?.identity); version.replaceChildren(...versionText(info?.version)); };
    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, h('h1', { class: 'app-name' }, appLogo(), APP_NAME), status, accountLinks(onSession), languageSelect(), viewButtons()),
        bandSwitch(),
        h('h2', {}, t('Gig##overview')),
        h('nav', { class: 'tiles' }, tile('gigs', substitute ? t('The gigs you are entered in as a substitute, with times, venue and line-up.') : undefined), !substitute && tile('calendar'), tile('setlists', substitute ? t('View and print the setlists you are entered in as a substitute.') : undefined), tile('vocals'), tile('metronome'), tile('keyboard'), tile('practice'), !substitute && tile('logbook'), substitute && tile('audio'), fees),
        !substitute && h('h2', {}, t('Maintain the repertoire')),
        !substitute && h('nav', { class: 'tiles' }, tile('repertoire'), tile('audio'), tile('lyrics'), tile('sheets'), tile('people')),
        h('h2', {}, t('Upcoming gigs')),
        upcoming,
        h('footer', { class: 'hint' }, tx('Free software under the {link}.',
            { link: h('a', { href: SOURCE_URL, target: '_blank', rel: 'noopener' }, t('AGPL 3.0, source code on GitHub')) }), version, ' ', privacyLink())));

    (async () => {
        let setlists = null, gigs = [];
        try {
            const [res, gigRes] = await Promise.all(['/api/editor/setlists', '/api/gigs'].map(path => serverFetch(bandUrl(path), { cache: 'no-store' })));
            if (res.ok) setlists = await res.json();
            else if (res.status === 401) return; // on the way to the saved setlists
            if (gigRes.ok) gigs = (await gigRes.json()).gigs;
            status.textContent = t('Server connected');
            status.className = 'status online';
        } catch {
            status.textContent = t('Offline – only Vocals, Metronome and Keyboard with saved setlists');
            status.className = 'status offline';
        }
        if (!setlists) {
            upcoming.replaceChildren(h('li', { class: 'hint' }, tx('Not available without a connection. You will find saved setlists under {vocals}, {metronome} and {keyboard}.', {
                vocals: h('a', { class: 't-vocals', href: TOOLS.vocals.href }, TOOLS.vocals.name),
                metronome: h('a', { class: 't-metronome', href: TOOLS.metronome.href }, TOOLS.metronome.name),
                keyboard: h('a', { class: 't-keyboard', href: TOOLS.keyboard.href }, TOOLS.keyboard.name),
            })));
            return;
        }
        const from = new Date().toISOString().slice(0, 10);
        const setlistOf = new Map(setlists.map(s => [s.id, s]));
        const next = gigs.filter(g => g.date >= from && !isCancelled(g)).slice(0, 3);
        upcoming.replaceChildren(...next.map(g => {
            const s = setlistOf.get(g.setlistId);
            const date = gigDate(g.date);
            return h('li', {},
                h('div', { class: 'setlist-info' },
                    h('a', { class: 'setlist-name', href: s ? `#/editor/${s.id}` : `#/gigs/${g.id}` }, s?.name || g.title || g.venue || t('Gig without a name')),
                    h('span', { class: 'setlist-meta' }, [date, g.startTime, g.venue, g.state !== 'confirmed' && GIG_STATES[g.state], s ? listStats(s) : t('no setlist yet')].filter(Boolean).join(' · '))),
                h('div', { class: 'setlist-actions' },
                    toolButton('gigs', `#/gigs/${g.id}`, t('Gig##button')),
                    s && [toolButton('setlists', `#/editor/${s.id}`, substitute ? t('View') : t('Edit')),
                        toolButton('setlists', `#/print/${s.id}/normal`, t('Print')),
                        toolButton('practice', `#/practice/e${s.id}`, TOOLS.practice.name),
                        toolButton('metronome', `#/metronome/e${s.id}`, TOOLS.metronome.name),
                        toolButton('keyboard', `#/keyboard/e${s.id}`, TOOLS.keyboard.name),
                        toolButton('vocals', `#/vocals/e${s.id}`, TOOLS.vocals.name)]));
        }));
        if (!next.length) upcoming.append(h('li', { class: 'hint' }, substitute ? t('No upcoming gigs with you as a substitute.') : tx('No upcoming gigs. Add new ones under {link}.', {
            link: h('a', { class: 't-gigs', href: TOOLS.gigs.href }, TOOLS.gigs.name),
        })));
    })();
}

// ---------------------------------------------------------------- Missing lyrics, sheets and tempos

const GAPS_NONE = { vocals: t('Lyrics complete'), metronome: t('BPM complete'), keyboard: t('Sheet music complete') };
const GAP_LABEL = { vocals: t('No lyrics'), metronome: t('No BPM'), keyboard: t('No sheet music') };
/** Titles that lack the data of this tool. A tempo the drummer set on this device counts as there. */
const gapsFor = (tool, gaps) => tool === 'keyboard' ? gaps.sheets : tool !== 'metronome' ? gaps.lyrics
    : gaps.bpm.filter(songName => !entryConfig({ songName }).bpm);

/**
 * Line under a setlist: which songs lack data. A copy on the device is what the stage shows, so it counts,
 * with a hint when the server has the missing data by now.
 */
function gapLine(tool, server, copy) {
    const gaps = (copy || server)?.gaps;
    if (!gaps?.songs) return null;
    const titles = gapsFor(tool, gaps);
    if (!titles.length) return h('span', { class: 'setlist-gaps ok' }, `✓ ${GAPS_NONE[tool]}`);
    const onServer = copy && server?.gaps && new Set(gapsFor(tool, server.gaps));
    const added = onServer ? titles.filter(t => !onServer.has(t)).length : 0;
    return h('span', { class: 'setlist-gaps' },
        titles.length === gaps.songs ? t('{gap} for all songs', { gap: GAP_LABEL[tool] })
            : tn(titles.length, '{gap} for {n} song: {titles}', '{gap} for {n} songs: {titles}', { gap: GAP_LABEL[tool], titles: shortList(titles) }),
        added > 0 && t(' – {n} of them already added on the server, please tap “Update offline copy”', { n: added }));
}

// ---------------------------------------------------------------- Stage setlists

/** Setlists for the stage; tool 'metronome' leads to the metronome, 'keyboard' to the sheets instead of the lyrics. */
async function renderStageList(tool) {
    const metro = tool === 'metronome', keys = tool === 'keyboard', substitute = substituteView();
    setTitle(TOOLS[tool].name);
    const status = h('span', { class: 'status' }, t('Loading …'));
    const message = h('div', { class: 'message', hidden: true });
    const list = h('ul', { class: 'setlists' });
    const upload = h('section', { class: 'upload', hidden: true });
    let busy = false;

    const show = (lines, isError) => {
        message.replaceChildren(...[].concat(lines).flatMap((l, i) => i ? [h('br'), l] : [l]));
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = false;
    };
    const missingLines = missing => missing.length ? [t('These lyrics are missing on the server:'), ...missing] : [];

    const fileInput = h('input', { type: 'file', accept: '.csv,text/csv' });
    fileInput.addEventListener('change', async () => {
        const file = fileInput.files[0];
        fileInput.value = '';
        if (!file || busy) return;
        busy = true;
        try {
            const setlist = await data.uploadSetlist(file);
            const result = await data.saveOffline(setlist.id);
            show([t('“{name}” uploaded and saved on this device.', { name: setlist.name }), ...missingLines(result.missing)],
                result.missing.length > 0);
        } catch (e) {
            show(t('Upload failed: {error}', { error: e.message }), true);
        }
        busy = false;
        await reload();
    });
    upload.append(
        h('label', { class: 'button' }, t('Upload setlist (CSV)'), fileInput),
        h('span', { class: 'hint' }, t('CSV export from the setlist spreadsheet')));

    async function action(fn) {
        if (busy) return;
        busy = true;
        try { await fn(); } catch (e) { show(e.message, true); }
        busy = false;
        await reload();
    }

    async function reload() {
        const result = await data.listSetlists();
        status.textContent = result.serverReachable ? t('Server connected') : t('Offline – saved setlists only');
        status.className = 'status ' + (result.serverReachable ? 'online' : 'offline');
        upload.hidden = metro || keys || substitute || !result.serverReachable;
        const serverIds = new Set(result.server.map(s => s.id));
        const offlineIds = new Set(result.offline.filter(s => !keys || s.sheetsSaved).map(s => s.id));
        const copies = new Map(result.offline.filter(s => offlineIds.has(s.id)).map(s => [s.id, s]));
        // An uploaded CSV setlist knows no sheets.
        const all = sortByGig([...result.server, ...result.offline.filter(s => !serverIds.has(s.id))]
            .filter(s => !keys || isEditorSetlist(s.id)), isoDate(new Date()));

        list.replaceChildren(...all.map(s => {
            const onServer = serverIds.has(s.id);
            const offline = offlineIds.has(s.id);
            const uploaded = new Date(s.uploaded).toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' });
            return h('li', {},
                h('div', { class: 'setlist-info' },
                    h('a', { class: 'setlist-name', href: `#/${tool}/${s.id}` }, s.name),
                    h('span', { class: 'setlist-meta' }, [s.date && gigDate(s.date), !keys ? tn(s.songCount, '{n} song', '{n} songs') : s.sheetCount ? tn(s.sheetCount, '{n} song with sheet music', '{n} songs with sheet music') : t('no sheet music yet'),
                        isEditorSetlist(s.id) ? t('changed {date}', { date: uploaded }) : t('uploaded {date}', { date: uploaded })].filter(Boolean).join(' · '),
                        !isEditorSetlist(s.id) && h('span', { class: 'badge badge-csv', title: t('Uploaded from the old setlist spreadsheet, not made in the editor') }, t('CSV import')),
                        offline && h('span', { class: 'badge' }, t('available offline'))),
                    onServer && data.copyOutdated(s, copies.get(s.id)) && h('span', { class: 'setlist-gaps' }, t('Changed since it was saved on this device, please tap “Update offline copy”')),
                    gapLine(tool, onServer ? s : null, copies.get(s.id))),
                h('div', { class: 'setlist-actions' },
                    h('a', { class: 'button primary', href: `#/${tool}/${s.id}` }, TOOLS[tool].name),
                    onServer && h('button', {
                        class: 'button', onclick: () => action(async () => {
                            const r = await data.saveOffline(s.id);
                            if (metro) show(t('“{name}” saved on this device, so the metronome also works without internet.', { name: s.name }));
                            else if (keys) show([tn(r.sheets, '“{name}” saved on this device with {n} sheet.', '“{name}” saved on this device with {n} sheets.', { name: s.name }),
                                ...(r.missingSheets.length ? [t('Not downloaded: {names}', { names: r.missingSheets.join(', ') })] : [])], r.missingSheets.length > 0);
                            else show([t('“{name}” saved on this device with {n} lyrics.', { name: s.name, n: r.saved }), ...missingLines(r.missing)],
                                r.missing.length > 0);
                        }),
                    }, offline ? t('Update offline copy') : t('Save offline')),
                    offline && h('button', { class: 'button', onclick: () => action(() => data.removeOffline(s.id)) },
                        t('Remove from device')),
                    // Only uploaded CSV setlists; those from the editor are deleted under "Setlisten".
                    onServer && !metro && !substitute && !isEditorSetlist(s.id) && h('button', {
                        class: 'button danger', onclick: () => action(async () => {
                            if (!await confirmDelete(t('Delete setlist?'), t('“{name}” is deleted from the server and from this device. This cannot be undone.', { name: s.name }))) return;
                            await data.deleteOnServer(s.id);
                            await data.removeOffline(s.id);
                            show(t('“{name}” deleted.', { name: s.name }), false);
                        }),
                    }, t('Delete'))));
        }));
        if (all.length === 0) list.append(h('li', { class: 'hint' }, substitute ? t('No setlists with you as a substitute yet.') : metro || keys ? t('No setlists yet.') : t('No setlists yet. Upload a CSV.')));
    }

    app.replaceChildren(h('div', { class: 'home' },
        h('header', { class: 'home-header' }, homeLink(), h('h1', {}, TOOLS[tool].name),
            h('a', { class: 'button tool-link t-setlists', href: TOOLS.setlists.href, title: substitute ? null : t('Edit setlists') }, `${TOOLS.setlists.icon} ${TOOLS.setlists.name}`),
            keys && !substitute && h('a', { class: 'button tool-link t-sheets', href: TOOLS.sheets.href, title: t('Edit and import sheet music') }, `${TOOLS.sheets.icon} ${TOOLS.sheets.name}`),
            status, viewButtons()),
        message,
        upload,
        h('section', {}, h('h2', {}, t('Setlists')), list),
        metro ? h('footer', { class: 'hint' },
            t('Tap a song to open the metronome. Swipe left or D/→ = next, swipe right or A/← = back, double tap or Esc = back to the setlist, '),
            t('W/S, ↑/↓ or space = start/stop. '),
            t('For gigs without internet, download the setlist to the device beforehand with “Save offline” (this also covers “Vocals”).')) : h('footer', { class: 'hint' },
            t('Controls on stage: foot switch/keyboard D or → = next, A or ← = back, '),
            t('W/S or ↑/↓ = scroll, Esc = back to the setlist, +/− = larger/smaller text. '),
            keys ? t('On a tablet: swipe left = next, swipe right = back, double tap on the sheet music = back to the setlist. ')
                : t('On a tablet: swipe left = next, swipe right = back, double tap on the lyrics = back to the setlist. '),
            t('For gigs without internet, download the setlist to the device beforehand with “Save offline”.'))));
    await reload();
}

// ---------------------------------------------------------------- Stage

// PageFlip sends W A S D. Arrow keys and PageUp/PageDown work too.
const KEYS = {
    d: 'forward', arrowright: 'forward', pagedown: 'forward',
    a: 'back', arrowleft: 'back', pageup: 'back',
    w: 'up', arrowup: 'up',
    s: 'down', arrowdown: 'down',
    escape: 'close',
    '+': 'bigger', '=': 'bigger', '-': 'smaller',
};

// Text size of setlist and lyrics, separately and per device (a tablet needs more than the PC monitor).
const ZOOM_KEYS = {
    vocals: { list: 'sv-stage-zoom-list', lyrics: 'sv-stage-zoom-lyrics' },
    metronome: { list: 'sv-metronome-zoom-list', lyrics: 'sv-metronome-zoom-song' },
    keyboard: { list: 'sv-keyboard-zoom-list', lyrics: 'sv-keyboard-zoom-sheet' },
};
function loadZoom(key) {
    const v = Number(localStorage.getItem(key));
    return v > 0 ? stepZoom(v, 0) : 1;
}

/**
 * Setlist and song view. tool 'vocals' shows the lyrics of a song, 'metronome' its metronome, 'keyboard' its sheet.
 * at = row to start with, if the setlist has it.
 */
async function renderStage(id, tool, at = null) {
    const metro = tool === 'metronome' ? createMetronome({ onChange: () => drawTempos() }) : null;
    const keys = tool === 'keyboard';
    // Song rows that open something, and where the footswitch stops.
    const opens = metro ? isSong : keys ? hasSheet : hasLyrics;
    const load = metro ? data.getSetlistWithTempo : keys ? data.getSetlistWithSheets : data.getSetlist;
    let left = false;
    cleanup = () => { left = true; metro?.close(); };
    app.replaceChildren(h('div', { class: 'stage' }, h('div', { class: 'stage-message' }, t('Loading setlist …'))));
    const [setlist, settings] = await Promise.all([load(id), data.getSettings()]);
    if (left) return; // another page was opened while loading
    if (!setlist) {
        app.replaceChildren(h('div', { class: 'stage' }, h('div', { class: 'stage-message' },
            t('Setlist not found. Without internet, only setlists saved on this device are available.'),
            h('p', {}, h('a', { class: 'button', href: TOOLS[tool].href }, `← ${TOOLS[tool].name}`), ' ', homeLink()))));
        return;
    }
    setTitle(setlist.name, TOOLS[tool].name);
    // Back to where the stage was opened (a setlist in the editor), else to the stage setlists.
    const prev = window.svPreviousHash || '';
    const back = /^#\/editor\/\d+/.test(prev) ? [prev, TOOLS.setlists.name] : [TOOLS[tool].href, TOOLS[tool].name];
    applyVoiceColors(settings);
    const nav = new StageNavigator(setlist.entries, metro ? isMetronomeStop : keys ? isSheetStop : undefined);
    const startAt = at ? setlist.entries.findIndex(e => e.songName === at.songName && e.singer === at.singer) : -1;
    if (startAt >= 0 && nav.isStop(setlist.entries[startAt])) nav.position = startAt;
    let lyricsOpenedAt = Date.now();
    let lyricsRequest = 0;
    // "← Setliste" (lyrics) and the link out of the stage share the same spot: a double tap must not leave the stage.
    let lyricsClosedAt = 0;

    // Rows of the setlist that are not songs have texts of the app, stored in German (data-texts.js).
    const rowText = e => isBreak(e) ? breakText(e.songName) : e.duet ? duetTitle(e.songName) : songText(e.songName);

    // Every singer in their own color, the "&" between them neutral.
    const singerNames = e => singerParts(settings, e?.singer).map(p => h('span', p.color ? { style: { color: p.color } } : { class: 'singer-and' }, singerText(p.text)));
    // The title of a duet is divided in the colors of its singers, and a mark follows it.
    const duetTag = () => h('span', { class: 'duet-tag' }, t('Duet'));
    const titleText = (e, title) => e?.duet ? titleParts(settings, title, e).map(p => h('span', { style: { color: p.color } }, p.text)) : title;

    // --- Setlist view (MainPage of the MAUI app)
    const listClock = h('span'), listRemaining = h('span', { class: 'bar-remaining' }), listEta = h('span');
    const rows = setlist.entries.map((e, index) => {
        if (e.isHeader) return h('div', { class: 'row header-row' }, sectionText(e.songName));
        if (isBreak(e)) return h('div', { class: 'row break-row', onclick: () => { if (nav.select(index)) update(); } },
            h('span', { class: 'col-song' }, '☕\uFE0E ', breakText(e.songName)));
        return h('div', {
            class: 'row ' + (opens(e) ? 'song' : 'no-lyrics'),
            style: { '--singer': singerColor(settings, e.singer) },
            onclick: () => { if (nav.select(index)) update(); },
        });
    });
    // The columns of the rows: the choice of the band for this view, or the standard.
    const view = STAGE_VIEWS[tool];
    let shown = visibleColumns(settings.columns?.[tool], view.standard, view.available);
    function cell(key, e) {
        const cls = 'col-' + key;
        if (key === 'title') return h('span', { class: 'col-song' },
            h('span', { class: 'song-name' + (e.duet ? ' duet' : '') }, titleText(e, rowText(e)), keys && hasSheet(e) && h('span', { class: 'has-sheet', title: t('with sheet music') }, ' ♩')),
            e.duet && duetTag(),
            h('span', { class: 'gap-tag', hidden: true }, GAP_LABEL[tool]));
        if (key === 'singer') return h('span', { class: `col ${cls}` }, singerNames(e));
        const text = String(STAGE_COLUMNS[key].value(e) ?? '');
        if (key === 'guitar' || key === 'bass') {
            const bg = guitarColor(settings, text);
            return h('span', { class: `col ${cls}`, style: bg ? { background: bg, color: '#000' } : {} }, text);
        }
        if (key === 'transpose') return h('span', { class: `col ${cls}` + (hasSheet(e) && e.transpose !== 0 ? ' on' : ''), title: t('Transpose') }, text);
        return h('span', { class: `col ${cls}` }, text);
    }
    // Headings only for an own choice: the band knows the standard columns, others would be hard to tell apart.
    const headings = h('div', { class: 'row column-row' });
    function drawColumns() {
        const standard = !columnsToStore(shown, view.standard).length;
        listScroll.classList.toggle('standard-columns', standard);
        headings.hidden = standard;
        headings.replaceChildren(...shown.map(k => h('span', { class: k === 'title' ? 'col-song' : `col col-${k}` }, STAGE_COLUMNS[k].title)));
        setlist.entries.forEach((e, i) => { if (!e.isHeader && !isBreak(e)) rows[i].replaceChildren(...shown.map(k => cell(k, e))); });
        if (metro) drawTempos(); else drawGaps();
    }
    // Metronome: tempo per song, marked when the drummer changed it on this device.
    function drawTempos() {
        setlist.entries.forEach((e, i) => {
            if (!isSong(e)) return;
            const { bpm, base } = entryConfig(e);
            const cell = rows[i].querySelector('.col-bpm');
            if (!cell) return; // column hidden
            cell.textContent = formatBpm(bpm);
            cell.classList.toggle('changed', bpm !== base);
            cell.title = bpm !== base ? t('Changed on this device, in the repertoire: {bpm}', { bpm: formatBpm(base) }) : '';
        });
        drawGaps();
    }
    // Songs without lyrics, sheet or tempo: marked in the row and counted in the footer; tapping the count leads to them.
    const allGaps = songGaps(setlist.entries, setlist.missingLyrics);
    let gaps = new Set();
    const lacksData = e => isSong(e) && gaps.has(e.songName);
    let shownGap = -1;
    const gapButton = h('button', { class: 'button gap-button', title: t('Scroll to the next of these songs'), onclick: () => {
        const at = setlist.entries.map((e, i) => lacksData(e) ? i : -1).filter(i => i >= 0);
        shownGap = at.find(i => i > shownGap) ?? at[0];
        scrollToRow(shownGap);
    } });
    function drawGaps() {
        gaps = new Set(gapsFor(tool, allGaps));
        // Nothing there at all (e.g. no sheets yet): the footer says so, a mark in every row would only be noise.
        const all = gaps.size === allGaps.songs;
        rows.forEach((row, i) => {
            const tag = row.querySelector('.gap-tag');
            if (tag) tag.hidden = all || !lacksData(setlist.entries[i]);
        });
        gapButton.hidden = !gaps.size;
        gapButton.disabled = all;
        gapButton.textContent = `${GAP_LABEL[tool]}: ${all ? t('all') : gaps.size}`;
    }
    const listScroll = h('div', { class: 'stage-scroll setlist-list' }, headings, rows);
    drawColumns();
    // The copy on the device counts, so nothing changes by itself during a gig. If the server has another state by now,
    // the footer says so and takes it over on request.
    const updateButton = h('button', { class: 'button gap-button', hidden: true, title: t('The setlist has been changed since it was saved on this device'), onclick: async () => {
        updateButton.disabled = true;
        updateButton.textContent = t('Updating …');
        try { await data.saveOffline(id); }
        catch (e) {
            updateButton.disabled = false;
            updateButton.textContent = t('Not updated: {error}', { error: e.message });
            return;
        }
        if (left) return;
        cleanup();
        renderStage(id, tool, nav.current);
    } }, t('Setlist changed – update'));
    data.addColumnFields(setlist).then(async added => {
        if (added) drawColumns();
        updateButton.hidden = !(await data.setlistOutdated(setlist));
    });

    // Column list next to the setlist, for those who may edit setlists. It applies to this view of the whole band.
    const listBody = h('div', { class: 'list-body' }, listScroll);
    let panel = null;
    const columnsButton = h('button', { class: 'button', hidden: true, 'aria-expanded': 'false', onclick: () => togglePanel() }, t('Columns'));
    data.canEditSetlists().then(may => { columnsButton.hidden = !may; });
    function togglePanel() {
        if (panel) {
            panel.element.remove();
            panel = null;
        } else {
            const own = panel = columnPanel({
                name: TOOLS[tool].name, label: t('Columns in {tool}', { tool: TOOLS[tool].name }), hint: t('Applies to all setlists and devices of the band.'),
                available: view.available, labelOf: k => STAGE_COLUMNS[k].label, standard: view.standard, columns: shown,
                onClose: togglePanel,
                onChange: columns => {
                    shown = columns;
                    drawColumns();
                    own.status.classList.remove('error');
                    own.status.textContent = t('Saving …');
                    data.saveStageColumns(tool, columnsToStore(columns, view.standard)).then(
                        () => { if (shown === columns) own.status.textContent = t('Saved'); },
                        e => {
                            if (shown !== columns) return;
                            own.status.classList.add('error');
                            own.status.textContent = t('Not saved: {error}', { error: e.message });
                        });
                },
            });
            listBody.append(panel.element);
        }
        columnsButton.setAttribute('aria-expanded', String(!!panel));
    }
    const zoom = { list: loadZoom(ZOOM_KEYS[tool].list), lyrics: loadZoom(ZOOM_KEYS[tool].lyrics) };
    const zoomLabel = { list: h('span', { class: 'zoom-value' }), lyrics: h('span', { class: 'zoom-value' }) };
    const zoomControls = kind => h('span', { class: 'stage-zoom' },
        h('button', { class: 'button', title: t('Smaller text (−)'), 'aria-label': t('Smaller text'), onclick: () => setZoom(kind, -1) }, 'A−'),
        zoomLabel[kind],
        h('button', { class: 'button', title: t('Larger text (+)'), 'aria-label': t('Larger text'), onclick: () => setZoom(kind, 1) }, 'A+'));
    const listView = h('div', { class: 'stage-view list-view' },
        h('div', { class: 'stage-bar' }, listClock, listRemaining, listEta, zoomControls('list')),
        listBody,
        h('div', { class: 'stage-footer' },
            h('a', { class: 'button primary', href: back[0], onclick: e => { if (Date.now() - lyricsClosedAt < 600) e.preventDefault(); } }, `← ${back[1]}`),
            homeLink(),
            fullscreenToggle('primary'),
            columnsButton,
            gapButton,
            updateButton,
            h('span', { class: 'stage-status' }, setlist.name)));

    // --- Lyrics view (Lyrics page of the MAUI app)
    const lyrClock = h('span'), lyrRemaining = h('span', { class: 'bar-remaining' }), lyrEta = h('span');
    const nowSong = h('span', { class: 'song' }), nowDuet = duetTag(), nowSinger = h('span', { class: 'singer' });
    const nextSong = h('span', { class: 'song' }), nextDuet = duetTag(), nextSinger = h('span', { class: 'singer' });
    const nextGap = h('span', { class: 'gap-tag', hidden: true }, GAP_LABEL[tool]);
    const lyricsBody = h('div', { class: 'stage-scroll lyrics-body' + (metro ? ' metro-body' : '') });
    const lyricsView = h('div', { class: 'stage-view lyrics-view', hidden: true },
        h('div', { class: 'stage-bar' },
            lyrClock, lyrRemaining, lyrEta, zoomControls('lyrics')),
        h('div', { class: 'lyrics-info', onclick: () => { nav.close(); update(); } },
            h('span', { class: 'label' }, t('Now:')), nowSong, nowDuet, nowSinger),
        lyricsBody,
        // The way back sits at the bottom left, like in the setlist view. The rest of the row leads to the next song.
        h('div', { class: 'lyrics-info next', onclick: () => { nav.forward(); update(); } },
            h('button', { class: 'button primary', title: t('Back to the setlist (Esc)'), 'aria-label': t('Back to the setlist'), onclick: e => { e.stopPropagation(); lyricsClosedAt = Date.now(); nav.close(); update(); } },
                t('← Setlist')),
            h('span', { class: 'label' }, t('Next:')), nextSong, nextDuet, nextGap, nextSinger));

    const stage = h('div', { class: 'stage' }, listView, lyricsView);
    app.replaceChildren(stage);

    function applyZoom() {
        stage.style.setProperty('--zoom-list', zoom.list);
        stage.style.setProperty('--zoom-lyrics', zoom.lyrics);
        for (const kind of ['list', 'lyrics']) zoomLabel[kind].textContent = `${Math.round(zoom[kind] * 100)} %`;
    }
    // Keeps the reading position: the same share of the text stays at the top.
    function setZoom(kind, direction) {
        const el = kind === 'lyrics' ? lyricsBody : listScroll;
        const share = el.scrollHeight ? el.scrollTop / el.scrollHeight : 0;
        zoom[kind] = stepZoom(zoom[kind], direction);
        try { localStorage.setItem(ZOOM_KEYS[tool][kind], String(zoom[kind])); } catch { }
        applyZoom();
        el.scrollTop = share * el.scrollHeight;
    }
    applyZoom();

    function tick() {
        const now = new Date();
        const remaining = nav.remaining;
        const eta = formatClock(new Date(now.getTime() + remaining * 1000), false);
        listClock.textContent = lyrClock.textContent = formatClock(now, true);
        listRemaining.textContent = t('Remaining: {time} h', { time: formatHours(remaining) });
        lyrRemaining.textContent = `${listRemaining.textContent} (${formatMinutes((Date.now() - lyricsOpenedAt) / 1000)})`;
        if (breakLeft) {
            const left = Math.max(0, breakEndsAt - Date.now()) / 1000;
            breakLeft.textContent = left > 0 ? t('{time} left', { time: formatMinutes(left) }) : t('Break is over');
        }
        listEta.textContent = lyrEta.textContent = t('ETA: {time}', { time: eta });
    }

    // Break card: "weiter um 21:45", counted from the moment the break is opened.
    let breakEndsAt = 0, breakLeft = null;
    function showBreak(entry, next) {
        lyricsRequest++;
        lyricsOpenedAt = Date.now();
        breakEndsAt = Date.now() + parseDuration(entry.duration) * 1000;
        breakLeft = h('div', { class: 'break-left' });
        lyricsBody.dataset.file = 'break:' + nav.position;
        lyricsBody.replaceChildren(h('div', { class: 'break-card' },
            h('div', { class: 'break-title' }, t('Break')),
            h('div', { class: 'break-until' }, t('back at {time}', { time: formatClock(new Date(breakEndsAt), false) })),
            breakLeft,
            next ? h('div', { class: 'break-next' }, t('Up next: {title}', { title: rowText(next) })) : null));
        lyricsBody.scrollTop = 0;
    }

    /** Keyboard: semitones to set for the sheet of this song, "0" too, so a value from the song before is reset. */
    function transposeInfo(e, detail) {
        if (!hasSheet(e)) return e?.key ? [h('span', { class: 'transpose none' }, e.key)] : [];
        const n = e.transpose;
        const why = n == null ? !e.sheetKey ? t('The key of the sheet music is missing') : !e.key ? t('The key in the repertoire is missing') : t('Sheet music {sheet}, played {key}', { sheet: e.sheetKey, key: e.key })
            : n === 0 ? e.key : t('Sheet music {sheet} → {key}', { sheet: e.sheetKey, key: e.key });
        return [h('span', { class: 'transpose' + (n === 0 ? '' : ' on'), title: why }, t('Transpose {n}', { n: formatTranspose(n) })),
            detail && h('span', { class: 'transpose-why' }, why)].filter(Boolean);
    }

    let wasOpen = null;
    function update() {
        rows.forEach((r, i) => {
            r.classList.toggle('selected', i === nav.position);
            r.classList.toggle('done', i < nav.position); // already played: dimmed
        });
        if (metro && !(nav.lyricsOpen && isSong(nav.current))) metro.leave();
        listView.hidden = nav.lyricsOpen;
        lyricsView.hidden = !nav.lyricsOpen;
        if (nav.lyricsOpen && panel) togglePanel();
        if (nav.lyricsOpen) {
            const cur = nav.current;
            // Metronome: the following stop with its tempo. Lyrics: the following row, also without lyrics.
            const next = metro ? setlist.entries.slice(nav.position + 1).find(isMetronomeStop) : nav.next;
            // Title like the MAUI app: the lyrics file name ("Titel, Interpret").
            nowSong.replaceChildren(...[titleText(cur, metro || keys ? cur.songName : cur.lyricsFileName || cur.songName)].flat());
            nowSinger.replaceChildren(...singerNames(cur));
            for (const [e, song, tag] of [[cur, nowSong, nowDuet], [next, nextSong, nextDuet]]) {
                song.classList.toggle('duet', !!e?.duet);
                song.parentElement.classList.toggle('duet', !!e?.duet);
                tag.hidden = !e?.duet;
            }
            nowSong.style.color = nowSinger.style.color = singerColor(settings, cur.singer);
            nextSong.replaceChildren(...[next ? titleText(next, rowText(next)) : ''].flat());
            nextGap.hidden = !lacksData(next);
            if (metro) nextSinger.textContent = isSong(next) ? `${formatBpm(entryConfig(next).bpm)} BPM` : '';
            else nextSinger.replaceChildren(...singerNames(next));
            if (keys) {
                nowSinger.append(...transposeInfo(cur, true));
                nextSinger.append(...transposeInfo(next, false));
            }
            nextSong.style.color = nextSinger.style.color = singerColor(settings, next?.singer);
            if (isBreak(cur)) {
                nowSong.textContent = breakText(cur.songName);
                nowSinger.textContent = '';
                nowSong.style.color = '';
                if (wasOpen !== true || lyricsBody.dataset.file !== 'break:' + nav.position) showBreak(cur, next);
            } else {
                breakLeft = null;
                if (metro) showMetronome(cur);
                else {
                    const file = keys ? 'sheet:' + cur.sheetId : cur.lyricsFileName;
                    if (wasOpen !== true || lyricsBody.dataset.file !== file) loadDoc(file, cur);
                }
            }
        } else {
            scrollToRow(nav.position);
        }
        wasOpen = nav.lyricsOpen;
        tick();
    }

    function showMetronome(entry) {
        const key = 'song:' + nav.position;
        if (wasOpen === true && lyricsBody.dataset.file === key) return;
        lyricsOpenedAt = Date.now();
        lyricsBody.dataset.file = key;
        lyricsBody.replaceChildren(metro.el);
        lyricsBody.scrollTop = 0;
        metro.show(entry);
    }

    /** Shows the lyrics or the sheet of a song. */
    async function loadDoc(file, entry) {
        const request = ++lyricsRequest;
        lyricsOpenedAt = Date.now();
        lyricsBody.dataset.file = file;
        lyricsBody.replaceChildren(h('div', { class: 'stage-message' }, keys ? t('Loading sheet music …') : t('Loading lyrics …')));
        lyricsBody.scrollTop = 0;
        const doc = await (keys ? data.getSheet(entry.sheetId) : data.getLyrics(file));
        if (request !== lyricsRequest) return;
        if (doc) {
            // Stored format, cleaned by the server (internal/richtext).
            const page = h('div', { class: 'lyrics-doc' + (keys && entry.sheetWhite ? ' white' : ''), 'data-page': keys && doc.mode });
            renderLyrics(page, doc.html);
            lyricsBody.replaceChildren(page);
        }
        else lyricsBody.replaceChildren(h('div', { class: 'stage-message' }, keys ? t('Sheet music not available: {title}', { title: entry.songName }) : t('Lyrics not available: {title}', { title: file })));
        lyricsBody.scrollTop = 0;
    }

    // Like the MAUI app: keep the current song in the upper part, so more of the remaining list is visible.
    function scrollToRow(index) {
        const row = rows[index];
        if (!row) return;
        requestAnimationFrame(() => listScroll.scrollTo({
            top: Math.max(0, row.offsetTop - listScroll.clientHeight * 0.25), behavior: 'smooth',
        }));
    }

    // MAUI simulated three mouse-wheel notches; here: 40 % of the visible height.
    function scrollStage(direction) {
        const el = nav.lyricsOpen ? lyricsBody : listScroll;
        el.scrollBy({ top: direction * el.clientHeight * 0.4, behavior: 'smooth' });
    }

    function onKey(e) {
        if (e.ctrlKey || e.altKey || e.metaKey) return;
        const key = (e.key || '').toLowerCase();
        const metroOpen = metro && nav.lyricsOpen && isSong(nav.current);
        const action = metroOpen && key === ' ' ? 'up' : KEYS[key];
        if (!action) return;
        // In the column list the arrow keys move a column; the footswitch keeps working and closes the list.
        if (panel && action === 'close') { e.preventDefault(); togglePanel(); return; }
        if (key.startsWith('arrow') && e.target.closest?.('.column-panel')) return;
        e.preventDefault();
        // Nothing to scroll in the metronome: the scroll pedals start and stop it.
        if (metroOpen && (action === 'up' || action === 'down')) { if (!e.repeat) metro.toggle(); return; }
        if (metroOpen && action === 'close' && metro.escape()) return;
        if (action === 'up') return scrollStage(-1);
        if (action === 'down') return scrollStage(1);
        if (action === 'bigger' || action === 'smaller') return setZoom(nav.lyricsOpen ? 'lyrics' : 'list', action === 'bigger' ? 1 : -1);
        if (action === 'forward') nav.forward();
        if (action === 'back') nav.back();
        if (action === 'close') nav.close();
        update();
    }

    // Keep the screen on during the gig.
    let wakeLock = null;
    async function lockScreen() {
        try { if ('wakeLock' in navigator && !wakeLock) wakeLock = await navigator.wakeLock.request('screen'); }
        catch { }
        wakeLock?.addEventListener('release', () => { wakeLock = null; });
    }
    const onVisible = () => { if (document.visibilityState === 'visible') lockScreen(); };

    // Touch without footswitch: swipe left = forward (like D), swipe right = back (like A),
    // double tap on the lyrics = back to the setlist. Vertical movement stays scrolling.
    let touchStart = null, lastTap = null;
    const point = t => ({ x: t.clientX, y: t.clientY, t: Date.now() });
    function onTouchStart(e) {
        touchStart = e.touches.length === 1 && (e.target.closest('.metro-led') || !e.target.closest('button, a, input, .column-panel')) ? point(e.touches[0]) : null;
    }
    function onTouchEnd(e) {
        if (!touchStart || e.touches.length) { touchStart = null; return; }
        const end = point(e.changedTouches[0]);
        const gesture = classifyTouch(touchStart, end);
        touchStart = null;
        if (gesture === 'left' || gesture === 'right') {
            lastTap = null;
            e.preventDefault(); // no click on the row under the finger
            if (gesture === 'left') nav.forward(); else nav.back();
            update();
        } else if (gesture === 'tap' && nav.lyricsOpen && lyricsBody.contains(e.target) && !e.target.closest('button')) {
            if (isDoubleTap(lastTap, end)) {
                lastTap = null;
                e.preventDefault();
                nav.close();
                update();
            } else lastTap = end;
        }
    }
    stage.addEventListener('touchstart', onTouchStart, { passive: true });
    stage.addEventListener('touchend', onTouchEnd);
    stage.addEventListener('touchcancel', () => { touchStart = null; });

    document.addEventListener('keydown', onKey);
    document.addEventListener('visibilitychange', onVisible);
    const timer = setInterval(tick, 500);
    lockScreen();
    update();

    cleanup = () => {
        left = true;
        metro?.close();
        clearInterval(timer);
        document.removeEventListener('keydown', onKey);
        document.removeEventListener('visibilitychange', onVisible);
        wakeLock?.release().catch(() => { });
    };
}

await initBands();
route();
