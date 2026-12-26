// Setlist editor logic without DOM: song search, singer variant and the checks of the old
// "Auswahl" sheet. Tested with `node --test jstest`.
import { locale, t, tn } from './i18n.js';
import { songText } from './data-texts.js';

/** Lower case without accents and punctuation, for search ("Livin' on a Prayer" → "livin on a prayer"). */
export function normalize(s) {
    return String(s ?? '')
        .toLowerCase()
        .normalize('NFD').replace(/[\u0300-\u036f]/g, '')
        .replace(/ß/g, 'ss')
        .replace(/[^a-z0-9!]+/g, ' ')
        .trim();
}

/** Lookup tables for a repertoire from GET /api/repertoire. */
export function indexRepertoire(rep) {
    const arrangements = new Map(rep.arrangements.map(a => [a.id, a]));
    const persons = new Map(rep.persons.map(p => [p.id, p]));
    const transitionsFrom = new Map();
    for (const [from, to] of rep.transitions) {
        if (!transitionsFrom.has(from)) transitionsFrom.set(from, []);
        transitionsFrom.get(from).push(to);
    }
    const search = rep.arrangements.map(a => ({
        a,
        title: normalize(a.title),
        artist: normalize(a.artist),
    }));
    const genres = [...new Set(rep.arrangements.map(a => a.genre).filter(Boolean))].sort((x, y) => x.localeCompare(y, locale));
    return { ...rep, arrangements, persons, transitionsFrom, search, genres, list: rep.arrangements };
}

export const isSong = a => a && (a.kind === 'song' || a.kind === 'medley');

/**
 * Songs for the autocomplete. Every word of the query must appear in title or artist
 * (also as part of a word). Title matches come before artist matches, prefix before infix.
 */
export function searchSongs(index, query, { genre = '', singer = 0, limit = 12, includeInactive = false } = {}) {
    const words = normalize(query).split(' ').filter(Boolean);
    const q = words.join(' ');
    const results = [];
    for (const s of index.search) {
        const a = s.a;
        if (!includeInactive && !a.active) continue;
        if (genre && a.genre !== genre && isSong(a)) continue;
        if (singer && !a.casts.some(c => c.singers.includes(singer))) continue;
        let score = 0;
        if (words.length) {
            const hay = s.title + ' | ' + s.artist;
            if (!words.every(w => hay.includes(w))) continue;
            if (s.title.startsWith(q)) score = 0;
            else if ((' ' + s.title).includes(' ' + q)) score = 1;
            else if (words.every(w => (' ' + s.title).includes(' ' + w))) score = 2;
            else if (words.every(w => s.title.includes(w))) score = 3;
            else if (s.artist.startsWith(q)) score = 4;
            else score = 5;
        }
        // Comments/fillers ("!Moderation", "!Pause") only when searched for explicitly:
        // the query starts with "!" or a word of the comment ("mod", "pause"). Never in the unfiltered list.
        if (isSong(a) && q.startsWith('!')) continue; // "!…" searches comments only (not "Wham!")
        if (!isSong(a)) {
            const bare = s.title.replace(/^!+\s*/, '');
            if (!q || !(q.startsWith('!') || bare.startsWith(q) || (' ' + bare).includes(' ' + q))) continue;
        }
        results.push({ a, score });
    }
    results.sort((x, y) => x.score - y.score || x.a.title.localeCompare(y.a.title, locale));
    return limit ? results.slice(0, limit).map(r => r.a) : results.map(r => r.a);
}

/**
 * Singer variant like column C of the sheet: a fixed cast wins; otherwise the first cast
 * (by priority) whose singers are all present. "Alle", "?" and casts without singers always fit.
 * null = no singer present. Same rule as editor.ChooseCast in Go.
 */
export function chooseCast(a, castId, present) {
    if (!a) return null;
    if (castId != null) {
        const fixed = a.casts.find(c => c.id === castId);
        if (fixed) return fixed;
    }
    for (const c of a.casts) {
        if (c.mode !== 'persons') return c;
        if (c.singers.length && c.singers.every(p => present.has(p))) return c;
    }
    return null;
}

/**
 * The text these singers use, as the server chooses it for the stage (LyricsFor): the one chosen for them among several,
 * otherwise the first. id 0 = none in the lyrics editor. open: there are several and nobody has chosen yet.
 */
export function lyricsFor(a, cast) {
    const texts = a.lyricsTexts || [];
    const own = texts.find(l => l.id === cast?.lyricsId);
    return { id: own?.id ?? a.lyricsId, title: own?.title ?? a.lyrics, open: texts.length > 1 && !own && !!cast && cast.mode !== 'none' };
}

/** Labels of casts without names, in the language of the app. */
export const NO_SINGER = t('no singer'), ALL_SINGERS = t('All');

export function castLabel(c, persons) {
    if (!c) return NO_SINGER;
    if (c.mode === 'all') return ALL_SINGERS;
    if (c.mode === 'unknown') return '?';
    if (c.mode === 'none') return '';
    return c.singers.map(p => persons.get(p)?.name ?? '?').join('&');
}

const COUNTED = new Set(['set', 'encore']);

/** Padded duration: the sheet adds a percentage (AB7) to every song. */
export const padded = (sec, pct) => Math.round(sec * (1 + (pct || 0) / 100));

const READINESS_TEXT = { no: t('No'), prep: t('With preparation'), partial: t('Partly') };

/**
 * Substitutes of the setlist who can't, only partly or only with preparation play a song
 * (readiness other than "yes"; no entry counts as fine). A vocal stand-in only matters for songs
 * where the replaced singer sings, or "Alle".
 * "Sings in it" = is in any singer variant of the version.
 */
export function substituteIssues(a, substitutes, persons) {
    if (!isSong(a)) return [];
    const issues = [];
    for (const sub of substitutes) {
        if (sub.role === 'vocal' && sub.replacesPersonId) {
            const sings = a.casts.some(c => c.mode === 'all' || c.singers.includes(sub.replacesPersonId));
            if (!sings) continue;
        }
        const r = a.readiness[String(sub.personId)];
        if (r && r !== 'yes') issues.push({ personId: sub.personId, name: persons.get(sub.personId)?.name ?? '?', readiness: r, text: READINESS_TEXT[r] || r });
    }
    return issues;
}

/**
 * Songs to mark as "Yes" for a substitute after the gig: { open: [{ a, reserve, readiness }], known }.
 * open: every version of the setlist once, in its order, that is not "Yes" yet; reserve = it is only in reserve,
 * so it was possibly not played. known: number of songs with "Yes". Fillers and "Heute nicht" do not count.
 */
export function songsToLearn(sections, arrangements, personId) {
    const songs = new Map();
    for (const sec of sections) {
        if (sec.kind === 'excluded') continue;
        for (const e of sec.entries) {
            const a = arrangements.get(e.arrangementId);
            if (!isSong(a)) continue;
            const reserve = sec.kind === 'reserve' || !!e.isReserve;
            const seen = songs.get(a.id);
            if (seen) seen.reserve &&= reserve;
            else songs.set(a.id, { a, reserve, readiness: a.readiness[String(personId)] || '' });
        }
    }
    const all = [...songs.values()];
    const open = all.filter(s => s.readiness !== 'yes');
    return { open, known: all.length - open.length };
}

/**
 * All live figures of the "Auswahl" sheet for a setlist:
 * - per entry: chosen cast, label, missing singer, duplicate, transition state, substitute warnings
 * - per section: song count and duration
 * - totals without reserve (sets and encore; fillers and pauses count for the duration),
 *   with padding, reserve separately, target duration
 * - songs per singer without reserve: solo 1, duet (cast.duet, "Duett" in the song form) 1/n per singer,
 *   "Alle" 1 for every present singer. Several singers without the duet mark: only voice 1 counts,
 *   the others are background (formerly "Duett" in the title, now a mark at the singers).
 */
export function analyze(setlist, index) {
    const present = new Set(setlist.present);
    const { arrangements, persons } = index;
    const pct = setlist.paddingPct || 0;

    // Positions of every song (by work) for duplicates, of every arrangement for transitions.
    const songCount = new Map();
    const placed = new Map(); // arrangementId -> count outside "Heute nicht"
    for (const sec of setlist.sections) {
        if (sec.kind === 'excluded') continue;
        for (const e of sec.entries) {
            const a = arrangements.get(e.arrangementId);
            if (!a) continue;
            placed.set(a.id, (placed.get(a.id) || 0) + 1);
            if (isSong(a)) songCount.set(a.songId, (songCount.get(a.songId) || 0) + 1);
        }
    }

    const singerIds = index.list.length
        ? [...persons.values()].filter(p => p.isMember && p.isSinger).map(p => p.id) : [];
    const perSinger = new Map(singerIds.map(id => [id, 0]));
    const totals = { songs: 0, durationSec: 0, paddedSec: 0, reserveSongs: 0, reserveSec: 0, targetSec: setlist.gig?.targetDurationSec || 0 };
    const duplicates = new Map(); // songId -> title
    let warnings = 0;

    const sections = setlist.sections.map(sec => {
        const result = { songs: 0, durationSec: 0, entries: [] };
        sec.entries.forEach((e, i) => {
            const a = arrangements.get(e.arrangementId);
            const info = { cast: null, label: '', noSinger: false, duplicate: false, transitions: [], substitutes: [], reserve: false, unknown: !a };
            result.entries.push(info);
            if (!a) { warnings++; return; }
            const cast = chooseCast(a, e.castId, present);
            info.cast = cast;
            info.label = castLabel(cast, persons);
            info.noSinger = isSong(a) && !cast;
            info.reserve = e.isReserve || sec.kind === 'reserve';
            if (sec.kind === 'excluded') return;

            info.duplicate = isSong(a) && songCount.get(a.songId) > 1;
            if (info.duplicate && !duplicates.has(a.songId)) duplicates.set(a.songId, a.songTitle || a.title);

            // Fixed transitions: "to" must follow directly in the same section.
            for (const to of index.transitionsFrom.get(a.id) || []) {
                const next = sec.entries[i + 1];
                const state = next?.arrangementId === to ? 'ok' : placed.has(to) ? 'broken' : 'missing';
                info.transitions.push({ to, title: arrangements.get(to)?.title ?? '?', state });
            }

            // Substitutes who can't (or only with preparation) play this song.
            info.substitutes = substituteIssues(a, setlist.substitutes, persons);

            const counted = COUNTED.has(sec.kind) && !info.reserve;
            if (counted) {
                result.durationSec += a.durationSec;
                totals.durationSec += a.durationSec;
                if (isSong(a)) { result.songs++; totals.songs++; }
                if (isSong(a) && cast) {
                    if (cast.mode === 'all') {
                        for (const id of singerIds) if (present.has(id)) perSinger.set(id, perSinger.get(id) + 1);
                    } else if (cast.mode === 'persons' && cast.singers.length) {
                        if (isDuet(cast)) {
                            for (const id of cast.singers) perSinger.set(id, (perSinger.get(id) || 0) + 1 / cast.singers.length);
                        } else {
                            const lead = cast.singers[0];
                            perSinger.set(lead, (perSinger.get(lead) || 0) + 1);
                        }
                    }
                }
            } else if (info.reserve && sec.kind !== 'excluded') {
                totals.reserveSec += a.durationSec;
                if (isSong(a)) totals.reserveSongs++;
            }
            info.solosWarning = solosWarning(a);
            info.acoustic = !info.solosWarning && solosAcoustic(a);
            if (info.noSinger || info.duplicate || info.solosWarning || info.substitutes.some(s => s.readiness === 'no')
                || info.transitions.some(t => t.state !== 'ok')) warnings++;
        });
        result.entries.forEach((info, i) => {
            if (info.transitions?.some(t => t.state === 'ok') && result.entries[i + 1]) result.entries[i + 1].linkedFrom = true;
        });

        // Guitar changes between songs of a set: computed, not stored, so they
        // follow moves and the automatic cast (Git depends on who is present). Not before the first song
        // of a set (retuned in the break); reserve songs don't count; a "!Gitarrenwechsel" or
        // "!Akustikgitarre" entry placed by hand between the two songs replaces the automatic one.
        if (COUNTED.has(sec.kind)) {
            let prev = null, manual = false;
            sec.entries.forEach((e, i) => {
                const a = arrangements.get(e.arrangementId);
                const info = result.entries[i];
                if (!a || info.reserve) return;
                if (!isSong(a)) { if (CHANGE_FILLER_RE.test(a.title)) manual = true; return; }
                const cur = { guitar: info.cast?.guitar || '', acoustic: solosAcoustic(a) };
                const kind = prev && !manual ? guitarChangeKind(prev, cur) : null;
                if (kind) {
                    info.changeBefore = kind;
                    // Switched off by hand for this song: shown crossed out, not counted.
                    info.changeSkipped = !!e.skipChange;
                    if (!info.changeSkipped) {
                        result.durationSec += GUITAR_CHANGE_SEC;
                        totals.durationSec += GUITAR_CHANGE_SEC;
                    }
                }
                prev = cur;
                manual = false;
            });
        }
        return result;
    });
    totals.paddedSec = padded(totals.durationSec, pct);

    return {
        sections,
        totals,
        perSinger: [...perSinger].map(([id, count]) => ({ id, name: persons.get(id)?.name ?? '?', count, present: present.has(id) })),
        duplicates: [...duplicates.values()],
        warnings,
    };
}

/** "1:23:45" or "4:05". */
export function formatDuration(sec) {
    sec = Math.round(sec || 0);
    const h = Math.floor(sec / 3600), m = Math.floor(sec % 3600 / 60), s = sec % 60;
    return h ? `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}` : `${m}:${String(s).padStart(2, '0')}`;
}

/** "1,5" for counts with duets. */
export const formatCount = n => (Math.round(n * 10) / 10).toLocaleString(locale);

/**
 * Moves one or several entries (positions {section, index}) as a block; to.index counts in the target
 * section before removal. The block keeps the order of the setlist, also when the entries were apart.
 * Returns { sections, section, index, moved, changed }: new sections, where the block starts, the moved entries.
 */
export function moveEntries(sections, positions, to) {
    const from = [...positions].sort((a, b) => a.section - b.section || a.index - b.index);
    const taken = new Set(from.map(p => `${p.section}:${p.index}`));
    const moved = from.map(p => {
        const entry = sections[p.section].entries[p.index];
        // A switched-off guitar change belongs to the two neighbours, so it only moves along with both.
        if (!entry.skipChange || taken.has(`${p.section}:${p.index - 1}`)) return entry;
        const { skipChange, ...rest } = entry;
        return rest;
    });
    const next = sections.map((s, si) => ({ ...s, entries: s.entries.filter((_, i) => !taken.has(`${si}:${i}`)) }));
    const before = from.filter(p => p.section === to.section && p.index < to.index).length;
    const index = Math.max(0, Math.min(to.index - before, next[to.section].entries.length));
    next[to.section].entries.splice(index, 0, ...moved);
    const changed = from.some((p, i) => p.section !== to.section || p.index !== index + i);
    return { sections: next, section: to.section, index, moved, changed };
}

/**
 * Target for moving a block one step up (dir -1) or down (1), past the end of a section into the
 * neighbouring one; null at the top or bottom of the setlist.
 */
export function stepTarget(sections, positions, dir) {
    const sorted = [...positions].sort((a, b) => a.section - b.section || a.index - b.index);
    const { section, index } = dir < 0 ? sorted[0] : sorted.at(-1);
    if (dir < 0) {
        if (index > 0) return { section, index: index - 1 };
        return section > 0 ? { section: section - 1, index: sections[section - 1].entries.length } : null;
    }
    if (index < sections[section].entries.length - 1) return { section, index: index + 2 };
    return section < sections.length - 1 ? { section: section + 1, index: 0 } : null;
}

// ------------------------------------------------ section names
// Default names are stored in German whatever the language of the app is (shown with sectionText in data-texts.js).
const DEFAULT_NAME_RE = /^(Set \d+|Zugabe( \d+)?|Reserve|Heute nicht)$/;

/** True for names the editor gave itself ("Set 2", "Zugabe", …), which may be renamed when the order changes. */
export const isDefaultSectionName = name => !(name || '').trim() || DEFAULT_NAME_RE.test(name.trim());

/**
 * Gives every section with a default name the name that fits its position: sets are numbered
 * "Set 1", "Set 2", … in order, a single encore is "Zugabe", several are "Zugabe 1", "Zugabe 2".
 * Names a user typed are kept, but still count for the position. Changes the array in place.
 */
export function renumberSections(sections) {
    const total = { set: 0, encore: 0 };
    sections.forEach(s => { if (s.kind in total) total[s.kind]++; });
    const seen = { set: 0, encore: 0 };
    for (const s of sections) {
        const n = s.kind in seen ? ++seen[s.kind] : 0;
        if (!isDefaultSectionName(s.name)) continue;
        if (s.kind === 'set') s.name = `Set ${n}`;
        else if (s.kind === 'encore') s.name = total.encore > 1 ? `Zugabe ${n}` : 'Zugabe';
        else if (s.kind === 'reserve') s.name = 'Reserve';
        else if (s.kind === 'excluded') s.name = 'Heute nicht';
    }
    return sections;
}

/**
 * "Heute nicht" is the parking place and always comes last, so a reserve block stays above it
 * Stable, changes the array in place.
 */
export function orderSections(sections) {
    const parked = sections.filter(s => s.kind === 'excluded');
    if (!parked.length) return sections;
    const rest = sections.filter(s => s.kind !== 'excluded');
    sections.splice(0, sections.length, ...rest, ...parked);
    return sections;
}

/** Order (orderSections) and names (renumberSections) after any change to the sections. */
export const tidySections = sections => renumberSections(orderSections(sections));

/** Kind of the section the "+" button at the end of section si adds: another encore after an encore, otherwise a set (also after "Reserve"). */
export const nextSectionKind = (sections, si) => sections[si]?.kind === 'encore' ? 'encore' : 'set';

/**
 * Adds an empty section directly after section si (kind from nextSectionKind) and renumbers the
 * default names, so a set added between "Set 1" and "Set 2" becomes "Set 2" and the old one "Set 3".
 * Changes the array in place and returns the index of the new section.
 */
export function insertSectionAfter(sections, si) {
    const at = Math.max(0, Math.min(si + 1, sections.length));
    const added = { kind: nextSectionKind(sections, si), name: '', entries: [] };
    sections.splice(at, 0, added);
    tidySections(sections);
    return sections.indexOf(added);
}

/** Do the singers of a cast sing it as a duet? Otherwise the first one leads and the others sing backing vocals. */
export const isDuet = cast => !!cast?.duet && cast.mode === 'persons' && cast.singers.length > 1;

/** Duet or "Alle": several voices, shown neutral (sheet: white on black, orange in print). */
export const isMultiVoice = label => label === ALL_SINGERS || (label || '').includes('&');

// ------------------------------------------------ substitutes: first what for, then who
const SUB_INSTRUMENTS = [['guitar', t('Guitar')], ['bass', t('Bass')], ['keys', t('Keys')], ['drums', t('Drums')], ['other', t('Other')]];

/**
 * Choices for "Aushilfe für …" (first the instrument or the singer to replace,
 * then the person): one entry per core singer ("vocal:<id>"), additional vocals, then the instruments.
 */
export function substituteRoleOptions(members) {
    return [...members.map(p => ['vocal:' + p.id, t('Vocals for {name}', { name: p.name })]), ['vocal', t('Vocals (additional)')], ...SUB_INSTRUMENTS];
}

/** "vocal:3" → { role: 'vocal', replacesPersonId: 3 }; "bass" → { role: 'bass', replacesPersonId: null }. */
export function parseSubstituteRole(key) {
    const [role, id] = String(key).split(':');
    return { role, replacesPersonId: role === 'vocal' && id ? Number(id) : null };
}

export const substituteRoleKey = sub => sub.role === 'vocal' && sub.replacesPersonId ? `vocal:${sub.replacesPersonId}` : sub.role;

/**
 * Helpers who can stand in for a role ({role, replacesPersonId}): person roles vocal_f/vocal_m count for
 * vocals, and replacing a singer marked "Gesang (w)" or "(m)" lists only helpers of the same kind.
 * If nobody fits, the list is empty (no substitute = nobody to choose).
 * currentId (an already chosen person) stays in the list.
 */
export function helpersFor(sub, helpers, currentId = null, persons = new Map()) {
    const { role, replacesPersonId } = sub;
    let fits;
    if (role === 'vocal') {
        const replaced = persons.get(replacesPersonId)?.roles || [];
        const kinds = ['vocal_f', 'vocal_m'].filter(r => replaced.includes(r));
        fits = kinds.length === 1 ? p => p.roles.includes(kinds[0]) : p => p.roles.some(r => r.startsWith('vocal'));
    } else {
        fits = p => p.roles.includes(role);
    }
    const result = helpers.filter(fits);
    const current = currentId != null && !result.some(p => p.id === currentId) && helpers.find(p => p.id === currentId);
    return current ? [current, ...result] : result;
}

/** Automatic rows before a song that needs another guitar; both are planned with 60 s. */
export const GUITAR_CHANGE_TITLE = { change: songText('!Gitarrenwechsel'), acoustic: songText('!Akustikgitarre') };
export const GUITAR_CHANGE_SEC = 60;
const CHANGE_FILLER_RE = /gitarrenwechsel|akustikgitarre/i;

/**
 * Change needed between two songs ({guitar, acoustic}): "acoustic" when the acoustic guitar comes in
 * (enough even if the tuning changes too), "change" when the Git column differs, otherwise null.
 * After an acoustic song only a different Git value needs a change.
 */
export function guitarChangeKind(prev, cur) {
    if (cur.acoustic && !prev.acoustic) return 'acoustic';
    const g = x => (x || '').trim().toLowerCase();
    return g(prev.guitar) && g(cur.guitar) && g(prev.guitar) !== g(cur.guitar) ? 'change' : null;
}

/** Solos/Infos with "RAUS" are a warning (red). "!!!" no longer counts in the editor; the Mischer print keeps it. */
export const solosWarning = a => /RAUS/.test(a?.solos || '');

/** Solos/Infos mentioning "Akustik" = acoustic guitar needed (not an acoustic version): cyan note "Akustik" in the editor. */
export const solosAcoustic = a => /akustik/i.test(a?.solos || '');

/**
 * Body for a new setlist based on an older one: same sets with all songs (incl. fixed casts,
 * reserve marks and notes), genre filter, target duration and start time. The padding is left out,
 * so the server applies the configured default (general padding, 7 %).
 * New gig data (date, venue, occasion) comes from the form; the name follows from it on the server.
 * Attendance and substitutes are not copied (new gig, all singers of the band present).
 */
export function setlistFromTemplate(src, gig) {
    return {
        name: '',
        genreFilter: src.genreFilter || '',
        gig: { ...gig, targetDurationSec: src.gig?.targetDurationSec || 0, startTime: src.gig?.startTime || '' },
        sections: src.sections.map(s => ({
            kind: s.kind, name: s.name,
            entries: s.entries.map(e => ({ arrangementId: e.arrangementId, castId: e.castId ?? null, isReserve: !!e.isReserve, note: e.note || '', ...(e.skipChange ? { skipChange: true } : {}) })),
        })),
    };
}

/** "20:00" → seconds since midnight, null if empty or invalid. */
export function parseClock(text) {
    const m = String(text || '').match(/^(\d{1,2}):(\d{2})$/);
    return m ? Number(m[1]) * 3600 + Number(m[2]) * 60 : null;
}

/** Seconds since midnight (may pass midnight) → "HH:MM". */
export function formatClockTime(sec) {
    const s = ((Math.round(sec / 60) * 60) % 86400 + 86400) % 86400;
    return `${String(Math.floor(s / 3600)).padStart(2, '0')}:${String(Math.floor(s % 3600 / 60)).padStart(2, '0')}`;
}

/**
 * Timeline of the evening: sets and encore one after another with padded
 * song durations (without reserve), each followed by its break. Offsets in seconds from the start;
 * startSec is the gig's start time (seconds since midnight) or null. A break after the last
 * timed section does not move the end.
 * targetDiffSec: deviation of totalSec from the target duration, which always includes the breaks
 * null without a target.
 */
export function schedule(setlist, analysis) {
    const pct = setlist.paddingPct || 0;
    let t = 0, breaks = 0, lastTimed = -1;
    const sections = setlist.sections.map((sec, si) => {
        if (sec.kind !== 'set' && sec.kind !== 'encore') return null;
        lastTimed = si;
        const dur = padded(analysis.sections[si].durationSec, pct);
        const breakSec = sec.breakAfterSec || 0;
        const item = { startSec: t, endSec: t + dur, breakSec, breakEndSec: t + dur + breakSec };
        t = item.breakEndSec;
        breaks += breakSec;
        return item;
    });
    const last = lastTimed >= 0 ? sections[lastTimed] : null;
    if (last) breaks -= last.breakSec;
    const totalSec = last ? last.endSec : 0;
    const targetSec = setlist.gig?.targetDurationSec || 0;
    return {
        sections, startSec: parseClock(setlist.gig?.startTime), totalSec, breakSec: breaks,
        targetDiffSec: targetSec ? totalSec - targetSec : null,
    };
}

/**
 * Traffic light for the deviation from the target duration: under 3 minutes
 * plus or minus green, up to 10 minutes yellow, more than 10 minutes red.
 */
export function targetLevel(diffSec) {
    const d = Math.abs(diffSec);
    return d < 180 ? 'good' : d <= 600 ? 'near' : 'off';
}

/**
 * Song count, duration and breaks for the setlist lists ("26 Songs · 1:52 h · 1 Pause (20 min) · gesamt 2:12 h").
 * summary comes from GET /api/editor/setlists; the duration includes the padding, like the editor.
 */
export function listStats(summary) {
    const parts = [tn(summary.songCount, '{n} song', '{n} songs')];
    const hm = sec => { const min = Math.round(sec / 60); return `${Math.floor(min / 60)}:${String(min % 60).padStart(2, '0')}`; };
    if (summary.durationSec) parts.push(t('{time} h', { time: hm(summary.durationSec) }));
    const n = summary.breakCount || 0;
    parts.push(n ? tn(n, '{n} break ({min} min)', '{n} breaks ({min} min)', { min: Math.round((summary.breakSec || 0) / 60) }) : t('no break'));
    if (summary.durationSec) parts.push(t('{time} h in total', { time: hm(summary.durationSec + (summary.breakSec || 0)) }));
    return parts.join(' · ');
}
