// Print versions of a setlist (#/print/<id>/<profile>) for musicians and technicians:
// Normal, Stage, Mischer (FOH) and Licht, like the "… Version" sheets of the old setlist file.
// One page with a print button; the browser saves it as PDF. Every row is printed, also songs
// that appear twice (the old sheet dropped those through FILTER(UNIQUE(…))).
import { locale, serverError, t, tn } from './i18n.js';
import { sectionText } from './data-texts.js';
import { fullscreenToggle } from './fullscreen.js';
import { TOOLS, homeLink, setTitle } from './nav.js';
import { h } from './dom.js';
import { bandUrl } from './bands.js';
import { serverFetch } from './session.js';
import { guitarColor } from './core.js';
import { getSettings } from './data.js';
import { visibleColumns, columnsToStore } from './columns-core.js';
import { columnPanel } from './column-panel.js';
import { columnWidths } from './column-widths.js';
import { indexRepertoire, analyze, formatDuration, padded, isSong, isMultiVoice, schedule, formatClockTime, NO_SINGER, GUITAR_CHANGE_TITLE, GUITAR_CHANGE_SEC } from './editor-core.js';

// label = name in the column list, where the heading alone is too short.
const col = (title, value, cls = '', label = title) => ({ title, value, cls, label });
const C = {
    nr: col('#', x => x.nr, 'p-num', t('# (number)')),
    title: col(t('Title'), x => x.a.title, 'p-title'),
    singer: col(t('Singer'), x => x.info.label),
    pitch: col(t('Pitch'), x => x.cast?.pitch),
    guitar: col(t('Gtr'), x => x.cast?.guitar, 'p-strong', t('Gtr (guitar tuning)')),
    bass: col(t('Bass'), x => x.cast?.bass),
    key: col(t('Key##heading'), x => x.cast?.key, '', t('Key##column')),
    startNote: col(t('Starting note'), x => x.cast?.startNote),
    solos: col(t('Solos / info'), x => x.a.solos, 'p-wide'),
    dur: col(t('Length##column'), x => x.a.durationSec ? formatDuration(x.a.durationSec) : '', 'p-num'),
    transition: col(t('Trans.'), x => x.info.transitions.some(t => t.state === 'ok') ? '→' : '', 'p-center', t('Transition')),
    year: col(t('Year'), x => x.a.year || '', 'p-num'),
    genre: col(t('Genre'), x => x.a.genre),
    reserve: col(t('Res.'), x => x.info.reserve ? 'R' : '', 'p-center', t('Reserve')),
    bpm: col(t('BPM'), x => x.a.bpm ? Math.round(x.a.bpm) : '', 'p-num'),
    subs: col(t('Substitute'), x => x.info.substitutes.map(s => `${s.name}: ${s.text}`).join(', ')),
    comment: col(t('Comment'), x => x.a.comment, 'p-wide'),
    startBy: col(t('Starts'), x => x.a.startBy, '', t('Starts (who counts in)')),
    light: col(t('Stage lights'), x => x.a.stageLight, 'p-wider'),
    artist: col(t('Artist'), x => x.a.artist),
    songTitle: col(t('Title'), x => x.a.originalTitle || x.a.songTitle || x.a.title, 'p-title'),
};

// Columns to choose from, in the order of the list. GEMA is fixed: Interpret and Titel are what counts there.
const CHOICE = ['nr', 'title', 'artist', 'singer', 'pitch', 'guitar', 'bass', 'key', 'startNote', 'startBy', 'solos', 'light',
    'dur', 'bpm', 'year', 'genre', 'transition', 'reserve', 'subs', 'comment'];

// Column profiles (the standard; a band can choose its own columns per version, see columnPanel): from the print sheets of the
// spreadsheet used before. Groß and Drums print in large type there.
// Differences: "#" in Normal, Mischer, Licht and GEMA; Normal and Mischer
// without Dauer and with black singers; Normal without Aushilfe; Licht without Dauer; Groß with Git
// instead of Tonlage. Mischer: Solos/Infos with "!!!" red with bold white text, as in the sheet.
// size = standard font size in pt (100 %); each version can be made larger or smaller (A−/A+),
// stored for everyone. Stage is for the stage floor, so it starts larger.
export const PROFILES = {
    normal: { name: t('Normal##print'), size: 10, plainSinger: true, columns: ['nr', 'title', 'singer', 'pitch', 'guitar', 'key'] },
    stage: { name: t('Stage'), size: 16, columns: ['title', 'guitar', 'key', 'startBy'] },
    mixer: { name: t('Mixer'), size: 10, landscape: true, legend: true, plainSinger: true, alertSolos: true, wideSolos: true, columns: ['nr', 'title', 'singer', 'guitar', 'solos', 'reserve'] },
    lights: { name: t('Lights'), size: 10, columns: ['nr', 'title', 'reserve', 'light'] },
    large: { name: t('Large'), size: 20, columns: ['title', 'guitar'] },
    drums: { name: t('Drums'), size: 20, columns: ['title', 'bpm'] },
    // GEMA list of works: every work played once (sets and encore, without reserve, fillers and breaks) that is
    // marked as relevant for GEMA, with its original title if there is one.
    gema: { name: t('GEMA'), size: 10, gema: true, columns: ['nr', 'artist', 'songTitle'] },
};
// Printable width of A4 with 10 mm margins, in CSS pixels.
const paperWidth = profile => (profile.landscape ? 277 : 190) * 96 / 25.4;
const SIZE_STEP = 10, SIZE_MIN = 50, SIZE_MAX = 300;

async function api(path, options = {}) {
    const res = await serverFetch(bandUrl(path), {
        ...options, cache: 'no-store',
        headers: options.body !== undefined ? { 'Content-Type': 'application/json' } : {},
        body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    });
    if (!res.ok) throw new Error(serverError(await res.json().catch(() => null), res.status));
    return res.json();
}

// Column changes are sent one after the other; opening a version waits for them, so it never shows an older choice.
let saving = Promise.resolve();
function put(path, body) {
    const sent = saving.then(() => api(path, { method: 'PUT', body }));
    saving = sent.catch(() => {});
    return sent;
}
const saveColumns = (profile, columns) => put('/api/print/columns', { profile, columns });

export function renderPrint(app, id, profileKey) {
    const profile = PROFILES[profileKey] || PROFILES.normal;
    let alive = true;
    app.replaceChildren(h('div', { class: 'print-page' }, h('p', {}, t('Loading …'))));
    const pageStyle = h('style', {}, `@page { size: A4 ${profile.landscape ? 'landscape' : 'portrait'}; margin: 10mm; }`);
    document.head.append(pageStyle);
    document.documentElement.classList.add('printing');

    (async () => {
        try {
            const get = async url => {
                const res = await serverFetch(bandUrl(url), { cache: 'no-store' });
                if (!res.ok) throw new Error(res.status === 404 ? t('Setlist not found.') : serverError(null, res.status));
                return res.json();
            };
            await saving;
            const [repData, sl, settings, sizes, columns, widths, me] = await Promise.all([get('/api/repertoire'), get(`/api/editor/setlists/${id}`), getSettings(),
                api('/api/print/sizes').catch(() => ({})), api('/api/print/columns'), api('/api/print/widths').catch(() => ({})), api('/api/me').catch(() => null)]);
            if (!alive) return;
            const canSave = !!me?.identity?.roles?.some(r => r === 'admin' || r === 'setlist');
            draw(app, indexRepertoire(repData), sl, settings, profileKey in PROFILES ? profileKey : 'normal', profile, sizes, columns, widths, canSave);
        } catch (e) {
            if (alive) app.replaceChildren(h('div', { class: 'print-page' }, h('p', {}, e.message), h('a', { class: 'button', href: TOOLS.setlists.href }, `← ${TOOLS.setlists.name}`), ' ', homeLink()));
        }
    })();
    return () => { alive = false; pageStyle.remove(); document.documentElement.classList.remove('printing'); };
}

// Colors as in the print sheets: title (and singer) in the singer's print color (darker than on
// the stage, for white paper), duet/"Alle" orange; guitar and bass tuning as cell background.
export function printColor(settings, label) {
    if (!label || label === NO_SINGER) return null;
    if (isMultiVoice(label)) return settings?.printMulti || '#ff9900';
    const p = (settings?.persons || []).find(x => x.name && label.startsWith(x.name));
    if (p) return p.printColor || p.color || null;
    const rule = (settings?.singers || []).find(r => r.match && label.startsWith(r.match));
    return rule ? rule.color : null;
}

function draw(app, rep, sl, settings, key, profile, sizes, storedColumns, storedWidths, canSave) {
    const analysis = analyze(sl, rep);
    const timeline = schedule(sl, analysis);
    const clock = off => formatClockTime(timeline.startSec + off);
    let shown = profile.gema ? profile.columns : visibleColumns(storedColumns?.[key], profile.columns, CHOICE);
    setTitle(`${sl.name} (${profile.name})`, t('Print'));

    const cellClass = c => c === C.solos && profile.wideSolos ? 'p-wider' : c.cls;
    const tableRows = columns => {
        let nr = 0;
        const body = [];
        if (profile.gema) {
            const seen = new Set();
            sl.sections.forEach((sec, si) => {
                if (sec.kind !== 'set' && sec.kind !== 'encore') return;
                sec.entries.forEach((e, ei) => {
                    const a = rep.arrangements.get(e.arrangementId);
                    if (!isSong(a) || !a.gemaRelevant || analysis.sections[si].entries[ei].reserve || seen.has(a.songId)) return;
                    seen.add(a.songId);
                    const x = { a, nr: ++nr };
                    body.push(h('tr', {}, columns.map(c => h('td', { class: c.cls }, String(c.value(x) ?? '')))));
                });
            });
        }
        if (!profile.gema) sl.sections.forEach((sec, si) => {
            if (sec.kind === 'excluded') return;
            const info = analysis.sections[si];
            const counted = sec.kind === 'set' || sec.kind === 'encore';
            const time = timeline.sections[si];
            const range = time && timeline.startSec != null ? ` · ${clock(time.startSec)}–${clock(time.endSec)}` : '';
            body.push(h('tr', { class: 'sec' }, h('th', { colspan: columns.length },
                sectionText(sec.name), counted ? h('span', { class: 'sub' }, ` ${tn(info.songs, '{n} song', '{n} songs')} · ${formatDuration(padded(info.durationSec, sl.paddingPct))}${range}`) : null)));
            sec.entries.forEach((e, ei) => {
                const a = rep.arrangements.get(e.arrangementId);
                if (!a) return;
                const x = { a, info: info.entries[ei], cast: info.entries[ei].cast, nr: counted && isSong(a) ? ++nr : '' };
                if (x.info.changeBefore && !x.info.changeSkipped) body.push(h('tr', { class: 'filler' }, columns.map(c => h('td', { class: cellClass(c) },
                    c === C.title ? GUITAR_CHANGE_TITLE[x.info.changeBefore] : c === C.dur ? formatDuration(GUITAR_CHANGE_SEC) : ''))));
                const linked = x.info.linkedFrom || x.info.transitions.some(link => link.state === 'ok');
                body.push(h('tr', { class: (x.info.reserve ? 'reserve ' : '') + (isSong(a) ? '' : 'filler ') + (linked ? 'linked' : '') },
                    columns.map(c => {
                        const v = c.value(x) ?? '';
                        const style = {};
                        if ((c === C.title || (c === C.singer && !profile.plainSinger)) && isSong(a) && !x.info.reserve) {
                            const color = printColor(settings, x.info.label);
                            if (color && color !== '#FFFFFF') style.color = color;
                        }
                        if ((c === C.guitar || c === C.bass) && x.cast) {
                            const bg = guitarColor(settings, c === C.guitar ? x.cast.guitar : x.cast.bass);
                            if (bg) style.background = bg;
                        }
                        if (c === C.singer && x.info.noSinger) style.color = '#E00';
                        const alert = profile.alertSolos && c === C.solos && String(v).includes('!!!');
                        return h('td', { class: cellClass(c) + (alert ? ' p-alert' : ''), style }, String(v));
                    })));
            });
            // Break after the set, so musicians and technicians see when it goes on.
            if (time?.breakSec && timeline.sections.slice(si + 1).some(Boolean)) body.push(h('tr', { class: 'break' }, h('td', { colspan: columns.length },
                t('Break {min} min', { min: Math.round(time.breakSec / 60) }),
                timeline.startSec != null ? ' · ' + t('back at {time}', { time: clock(time.breakEndSec) }) : '')));
        });
        return body;
    };

    const totals = analysis.totals;
    const gig = [sl.gig.date && new Date(sl.gig.date + 'T12:00:00').toLocaleDateString(locale), sl.gig.startTime && t('{time}##clock', { time: sl.gig.startTime }), sl.gig.venue, sl.gig.title].filter(Boolean).join(' · ');
    const legend = profile.legend ? h('div', { class: 'legend' }, t('Singers:'), ' ',
        analysis.perSinger.filter(p => p.present).map(p => h('span', { style: { color: printColor(settings, p.name) || '#000' } }, p.name)),
        h('span', { style: { color: settings?.printMulti || '#ff9900' } }, t('Duet/all'))) : null;

    // Font size of this version: A−/A+ change it for everyone (stored on the server).
    let pct = Number(sizes?.[key]) || 100;
    const sizeValue = h('span', { class: 'value' });
    const table = h('table', { class: 'print-table' });
    // The browser cuts off what does not fit on the paper, so say it before printing.
    const tooWide = h('p', { class: 'print-wide', role: 'status', hidden: true }, t('Too wide for A4: the right side will be cut off in print. Fewer columns or smaller text will help.'));
    const checkWidth = () => {
        table.style.width = '1px'; // the table then takes its smallest possible width
        const need = table.offsetWidth;
        table.style.width = '';
        tooWide.hidden = need <= Math.ceil(paperWidth(profile));
    };
    // Column widths of this version, in percent of the page: stored per band, for everyone. Viewers change them for this printout only.
    let ownWidths = storedWidths?.[key];
    const widthError = h('p', { class: 'print-wide', role: 'alert', hidden: true });
    const widths = columnWidths(table, {
        load: () => ownWidths,
        save: next => {
            ownWidths = next;
            widthError.hidden = true;
            if (canSave) put('/api/print/widths', { profile: key, widths: next }).catch(e => {
                widthError.textContent = t('Column widths not saved: {error}', { error: e.message });
                widthError.hidden = false;
            });
        },
    }, { paper: true, onChange: () => checkWidth() });
    const fillTable = () => {
        const columns = shown.map(k => C[k]);
        table.replaceChildren(
            h('thead', {}, h('tr', {}, columns.map((c, i) => h('th', { class: cellClass(c), 'data-col': shown[i] }, c.title)))),
            h('tbody', {}, tableRows(columns)));
        if (!table.isConnected) return;
        widths.apply();
        checkWidth();
    };
    fillTable();
    const applySize = () => {
        table.style.setProperty('--p-size', `${Math.round(profile.size * pct) / 100}pt`);
        sizeValue.textContent = `${pct} %`;
        if (table.isConnected) checkWidth();
    };
    applySize();
    let saveTimer = 0;
    const resize = delta => {
        pct = Math.min(SIZE_MAX, Math.max(SIZE_MIN, pct + delta));
        applySize();
        if (!canSave) return;
        clearTimeout(saveTimer);
        saveTimer = setTimeout(() => api('/api/print/sizes', { method: 'PUT', body: { profile: key, pct } }).catch(() => {}), 400);
    };
    const sizeTools = h('span', { class: 'print-size', title: canSave ? t('Text size of this print version (is saved)') : t('Text size (for this printout only)') },
        h('button', { type: 'button', class: 'button small', 'aria-label': t('Smaller text'), onclick: () => resize(-SIZE_STEP) }, 'A−'),
        sizeValue,
        h('button', { type: 'button', class: 'button small', 'aria-label': t('Larger text'), onclick: () => resize(SIZE_STEP) }, 'A+'));

    // Columns of this version: stored per band, for everyone. Viewers print with the stored choice.
    const canChoose = canSave && !profile.gema;
    const layout = h('div', { class: 'print-layout' });
    let panel = null;
    const columnsButton = canChoose ? h('button', { type: 'button', class: 'button small', 'aria-expanded': 'false', onclick: () => togglePanel() }, t('Columns')) : null;
    const togglePanel = () => {
        if (panel) {
            panel.element.remove();
            panel = null;
            columnsButton.focus();
        } else {
            const own = panel = columnPanel({
                name: profile.name, label: t('Columns of the print version {name}', { name: profile.name }), hint: t('Applies to all setlists of the band.'),
                available: CHOICE, labelOf: k => C[k].label, standard: profile.columns, columns: shown,
                onClose: togglePanel,
                onChange: columns => {
                    shown = columns;
                    fillTable();
                    own.status.classList.remove('error');
                    own.status.textContent = t('Saving …');
                    saveColumns(key, columnsToStore(columns, profile.columns)).then(
                        () => { if (shown === columns) own.status.textContent = t('Saved'); },
                        e => {
                            if (shown !== columns) return;
                            own.status.classList.add('error');
                            own.status.textContent = t('Not saved: {error}', { error: e.message });
                        });
                },
            });
            layout.append(panel.element);
        }
        columnsButton.setAttribute('aria-expanded', String(!!panel));
    };
    const durationSec = sl.paddingPct ? totals.paddedSec : totals.durationSec;

    layout.append(h('div', { class: 'print-sheet' }, table));
    app.replaceChildren(h('div', { class: 'print-page' + (profile.landscape ? ' landscape' : '') + (key === 'large' || key === 'drums' ? ' grey-heads' : '') },
        h('nav', { class: 'print-tools' },
            homeLink({ small: true }),
            h('a', { class: 'button small', href: `#/editor/${sl.id}` }, t('← Setlist')),
            Object.entries(PROFILES).map(([k, p]) => h('a', { class: 'button small' + (k === key ? ' primary' : ''), href: `#/print/${sl.id}/${k}` }, p.name)),
            sizeTools,
            columnsButton,
            widths.reset,
            fullscreenToggle(),
            h('button', { class: 'button small primary', onclick: () => window.print() }, t('Print / save as PDF'))),
        tooWide,
        widthError,
        h('header', {},
            h('h1', {}, sl.name),
            gig ? h('div', { class: 'meta' }, gig) : null,
            h('div', { class: 'meta' }, t('Length: {time}', { time: formatDuration(durationSec) })),
            legend),
        layout));
    widths.apply(); // needs the table on the page
    checkWidth();
}
