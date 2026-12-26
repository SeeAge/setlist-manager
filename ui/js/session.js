// Who is signed in, and the login dialog. All requests to the server go through serverFetch: if the
// session is gone, it asks for the password and repeats the request, so nothing typed in gets lost.
import { serverError, t } from './i18n.js';
import { h } from './dom.js';
import { appLogo, languageSelect, privacyLink } from './nav.js';
import { isOpenSetlist, isSubstitute, worksOffline } from './session-core.js';

const USER_KEY = 'sv-user', BANDS_KEY = 'sv-bands';

const load = () => { try { return JSON.parse(localStorage.getItem(USER_KEY)); } catch { return null; } };
const store = info => { try { localStorage.setItem(USER_KEY, JSON.stringify(info)); } catch { /* private mode */ } };

/** Last known answer of GET /api/session ({ identity, loginRequired }), also without internet; null = never signed in. */
export const knownSession = load;

/** Is a substitute signed in? Then the app only offers their part. Also known without internet. */
export const substituteView = () => isSubstitute(load()?.identity);

/** Asks the server who is signed in; null if it is not reachable or nobody is. */
export async function fetchSession() {
    try {
        const res = await serverFetch('/api/session', { cache: 'no-store' });
        if (!res.ok) return null;
        const info = await res.json();
        const before = substituteView();
        store(info);
        // An admin has changed what this account is: the page on the screen offers the wrong things.
        if (substituteView() !== before) location.reload();
        return info;
    } catch { return null; }
}

async function timedFetch(url, options, timeout) {
    if (!timeout) return fetch(url, options);
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeout);
    try { return await fetch(url, { ...options, signal: controller.signal }); }
    finally { clearTimeout(timer); }
}

/** fetch with login. timeout (ms) counts for each attempt, not for typing the password. */
export async function serverFetch(url, options = {}, { timeout = 0 } = {}) {
    const res = await timedFetch(url, options, timeout);
    if (res.status !== 401) return res;
    if (worksOffline(location.hash)) { showBar(); return res; }
    return await login() ? timedFetch(url, options, timeout) : res;
}

let pending = null;
/** Shows the login dialog once for all waiting requests. false = the user goes on without login. */
export function login() {
    pending ??= showLogin().finally(() => { pending = null; });
    return pending;
}

function showLogin() {
    bar.hidden = true;
    const before = load()?.identity?.user;
    const user = h('input', { type: 'text', name: 'username', autocomplete: 'username', autocapitalize: 'none', spellcheck: 'false', required: true, value: before || '' });
    const password = h('input', { type: 'password', name: 'password', autocomplete: 'current-password', required: true });
    const error = h('p', { class: 'login-error', role: 'alert', hidden: true });
    const submit = h('button', { type: 'submit', class: 'button primary' }, t('Sign in'));
    const offline = h('button', { type: 'button', class: 'link' }, t('Go to the saved setlists without signing in'));
    const form = h('form', {}, h('h2', { class: 'app-name' }, appLogo(), 'Setlist-Manager'),
        h('label', {}, t('Username'), user), h('label', {}, t('Password'), password), error, submit, offline,
        !before && languageSelect(), // after a session has ended, a page with unsaved changes may be behind the dialog
        privacyLink());
    const dialog = h('dialog', { class: 'login', 'aria-label': t('Sign in') }, form);

    return new Promise(resolve => {
        const close = result => { dialog.close(); dialog.remove(); resolve(result); };
        dialog.addEventListener('cancel', e => e.preventDefault()); // Esc
        offline.addEventListener('click', () => { location.hash = '#/vocals'; close(false); });
        form.addEventListener('submit', async e => {
            e.preventDefault();
            submit.disabled = true;
            error.hidden = true;
            try {
                const res = await fetch('/api/login', {
                    method: 'POST', cache: 'no-store', headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ login: user.value, password: password.value }),
                });
                const info = await res.json().catch(() => null);
                if (!res.ok) throw new Error(serverError(info, res.status));
                store(info);
                if (info.identity.user === before) { close(true); return; }
                // Somebody else: other bands and rights, so start anew.
                try { localStorage.removeItem(BANDS_KEY); } catch { }
                location.reload();
            } catch (err) {
                error.textContent = err instanceof TypeError ? t('Server not reachable.') : err.message;
                error.hidden = false;
                submit.disabled = false;
                password.select();
            }
        });
        document.body.append(dialog);
        dialog.showModal();
        (before ? password : user).focus();
    });
}

/** Ends the session on this device. */
export async function logout() {
    const res = await fetch('/api/logout', { method: 'POST' });
    if (!res.ok) throw new Error(serverError(null, res.status));
    try { localStorage.removeItem(USER_KEY); localStorage.removeItem(BANDS_KEY); } catch { }
}

// Lists of stage, metronome and practice: they still show what is saved on the device.
const bar = h('div', { class: 'update-bar', role: 'status', hidden: true },
    h('span', {}, t('Not signed in: only setlists saved on this device.')),
    h('button', { class: 'button primary small', onclick: async () => { if (await login()) location.reload(); } }, t('Sign in')));
document.body.append(bar);
let signedOut = false;
function showBar() { signedOut = true; placeBar(); }
function placeBar() { bar.hidden = !signedOut || !worksOffline(location.hash) || isOpenSetlist(location.hash); }
window.addEventListener('hashchange', placeBar);
