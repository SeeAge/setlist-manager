// Language of the app. The texts in the code are English; every other language has a catalog in lang/<code>.js
// that maps the English text to its translation. A missing entry falls back to English.
//
//   t('Save')                                         plain text
//   t('Delete {name}', { name })                      with placeholders
//   tn(n, '{n} song', '{n} songs')                    singular/plural; the catalog entry belongs to the last text
//   tx('Add one under {link}.', { link: element })    like t, but returns a list of texts and elements for h()
//   t('Key##heading')                                 "##…" tells apart equal English texts; it is never shown
//
// The language is chosen per device and holds for the whole page load (a change reloads the page), so t() may
// also be used in constants. All catalogs are part of the app files, so every language works offline.
// To add a language: copy lang/de.js, translate it, add it to CATALOGS and to APP_FILES in sw.js.
import de from './lang/de.js';

const ENGLISH = { name: 'English', locale: 'en-GB', texts: {} };
const CATALOGS = { en: ENGLISH, de };
const KEY = 'sv-language';

/** Codes and names of the languages: [['en', 'English'], …]. */
export const LANGUAGES = Object.entries(CATALOGS).map(([code, c]) => [code, c.name]);

/** The first of the preferred languages ("de-AT", "en", …) the app has; English if there is none. */
export function pickLanguage(stored, preferred) {
    if (Object.hasOwn(CATALOGS, stored ?? '')) return stored;
    for (const tag of preferred || []) {
        const code = String(tag).toLowerCase().split('-')[0];
        if (Object.hasOwn(CATALOGS, code)) return code;
    }
    return 'en';
}

const inBrowser = typeof document !== 'undefined';
const preferred = inBrowser ? navigator.languages || [navigator.language] : [];
function stored() {
    if (!inBrowser) return globalThis.svLanguage; // tests
    try { return localStorage.getItem(KEY); } catch { return null; }
}

export const language = pickLanguage(stored(), preferred);
const catalog = CATALOGS[language];
/** For dates, numbers and sorting: the region of the browser if it fits the language ("en-US"). */
export const locale = preferred.find(tag => new RegExp(`^${language}-`, 'i').test(tag)) || catalog.locale;
if (inBrowser) document.documentElement.lang = language;

/** Changes the language of this device and reloads the page. */
export function setLanguage(code) {
    try { localStorage.setItem(KEY, code); } catch { /* private mode: the language of the browser stays */ }
    location.reload();
}

const plural = new Intl.PluralRules(language);
const bare = key => key.replace(/##.*$/s, '');
const fill = (text, params) => text.replace(/\{(\w+)\}/g, (all, name) => name in params ? String(params[name]) : all);

function pluralText(n, one, other) {
    const entry = catalog.texts[other];
    return entry ? entry[plural.select(n)] ?? entry.other : bare(n === 1 ? one : other);
}

/** Text with elements in place of the placeholders, as a list for h(). */
const fillNodes = (text, nodes) => text.split(/(\{\w+\})/).filter(Boolean)
    .map(part => { const name = part.match(/^\{(\w+)\}$/)?.[1]; return name in nodes ? nodes[name] : part; });

export const t = (key, params = {}) => fill(catalog.texts[key] ?? bare(key), params);
export const tn = (n, one, other, params = {}) => fill(pluralText(n, one, other), { n, ...params });
export const tx = (key, nodes) => fillNodes(catalog.texts[key] ?? bare(key), nodes);
export const tnx = (n, one, other, nodes) => fillNodes(pluralText(n, one, other), { n, ...nodes });

/**
 * Text of a message from the server: { message, params }, the English text with its placeholders (internal/msg).
 * A parameter may be such a message itself.
 */
export const serverText = m => t(m.message, Object.fromEntries(Object.entries(m.params || {})
    .map(([k, v]) => [k, v?.message ? serverText(v) : v])));

/** Error text of a failed request. body: the JSON answer { error, details } or null; error is the English text. */
export const serverError = (body, status) => body?.details ? serverText(body.details) : body?.error || t('Error {status}', { status });
