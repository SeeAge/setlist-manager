// Texts of the app that are part of the data: section names, the rows for breaks and guitar changes, "Alle" as
// singer and the names of the lyrics voices. They are stored in German, whatever the language of the app is, so
// existing setlists, copies on the devices and the rules that look for them keep working. Only what is shown (and
// typed) is translated here. Names somebody typed are left as they are.
import { serverText, t } from './i18n.js';

const SECTIONS = {
    'Zugabe': () => t('Encore'),
    'Reserve': () => t('Reserve'),
    'Heute nicht': () => t('Not today'),
};
const VOICES = {
    'Hauptstimme': () => t('Lead voice'),
    'Zweitstimme': () => t('Second voice'),
    'Duett': () => t('Duet'),
    'Alle': () => t('All'),
    'Publikum': () => t('Audience'),
    'Anweisungen': () => t('Instructions'),
    'Mehrstimmig': () => t('Several voices'),
};
const SINGERS = { 'kein Sänger': () => t('no singer'), 'Alle': () => t('All') };
const SONGS = { '!Gitarrenwechsel': () => t('!Guitar change'), '!Akustikgitarre': () => t('!Acoustic guitar') };

const show = (texts, stored) => Object.hasOwn(texts, stored ?? '') ? texts[stored]() : stored ?? '';
const store = (texts, typed) => Object.keys(texts).find(k => texts[k]() === typed) ?? typed;

/** Name of a section as shown: "Zugabe 2" → "Encore 2". */
export function sectionText(name) {
    const m = /^(Set|Zugabe) (\d+)$/.exec(name ?? '');
    if (m) return m[1] === 'Set' ? t('Set {n}', { n: m[2] }) : t('Encore {n}', { n: m[2] });
    return show(SECTIONS, name);
}
/** Name of a section as stored; a default name typed in the language of the app stays a default name. */
export function sectionData(typed) {
    const n = /\d+/.exec(typed)?.[0];
    return (n && [`Set ${n}`, `Zugabe ${n}`].find(name => sectionText(name) === typed)) || store(SECTIONS, typed);
}

/** Label of a lyrics voice as shown and as stored. */
export const voiceText = label => show(VOICES, label);
export const voiceData = typed => store(VOICES, typed);

/** Singer of a row of a stage setlist. */
export const singerText = singer => show(SINGERS, singer);
/** Title of a row of a stage setlist. */
export const songText = title => show(SONGS, title);
/** Break row of a stage setlist: "Pause (20 min)". */
export function breakText(title) {
    const m = /^Pause \((\d+) min\)$/.exec(title ?? '');
    return m ? t('Break ({min} min)', { min: m[1] }) : title ?? '';
}

/** Note of the DOCX import. */
export const noteText = note => note?.message ? serverText(note) : note;
