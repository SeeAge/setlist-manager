// Own account (#/account) and, for admins, the user administration (#/users).
import { locale, serverError, t, tx } from './i18n.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { homeLink, setTitle, viewButtons } from './nav.js';
import { clearDevice } from './data.js';
import { exercises } from './exercises.js';
import { formatBytes } from './player-core.js';
import { fetchSession, knownSession, logout, serverFetch } from './session.js';
import { describeRights, isAdmin, isSubstitute, suggestPassword } from './session-core.js';

const MIN_PASSWORD = 10; // as in internal/accounts

export async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(path, {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable.'));
    }
    if (!res.ok) {
        const message = serverError(await res.json().catch(() => null), res.status);
        throw new Error(message);
    }
    return res.status === 204 ? null : res.json();
}

export function messageBox() {
    const box = h('div', { class: 'message', role: 'status', hidden: true });
    const say = (text, isError = false) => {
        box.replaceChildren(...[].concat(text).map(t => h('div', {}, t)));
        box.className = 'message' + (isError ? ' error' : '');
        box.hidden = !text;
    };
    return [box, say];
}

export const page = (title, ...content) => h('div', { class: 'home' },
    h('header', { class: 'home-header' }, homeLink(), h('h1', {}, title), viewButtons()), ...content);

// ---------------------------------------------------------------- own account

export function renderAccount(app) {
    setTitle(t('My account'));
    const [box, say] = messageBox();
    const who = h('p', {});
    const content = h('div', { hidden: true });
    const input = (autocomplete, attrs = {}) => h('input', { type: 'password', autocomplete, required: true, ...attrs });
    const current = input('current-password'), next = input('new-password', { minlength: MIN_PASSWORD }), again = input('new-password');
    const userName = h('input', { type: 'text', autocomplete: 'username', hidden: true }); // for password managers

    const change = h('form', {
        class: 'ed-new', onsubmit: async e => {
            e.preventDefault();
            if (next.value !== again.value) { say(t('The two new passwords are different.'), true); return; }
            try {
                await api('/api/session/password', { method: 'PUT', body: { current: current.value, password: next.value } });
                change.reset();
                say(t('Password changed. You have to sign in again on other devices.'));
            } catch (err) { say(err.message, true); }
        },
    }, h('h2', {}, t('Change password')), userName,
        h('div', { class: 'ed-fields' }, h('label', {}, t('Current password'), current),
            h('label', {}, t('New password (at least {n} characters)', { n: MIN_PASSWORD }), next), h('label', {}, t('Repeat new password'), again)),
        h('button', { type: 'submit', class: 'button primary' }, t('Change password')));

    const clear = h('input', { type: 'checkbox' });
    const leave = h('section', { class: 'ed-new' }, h('h2', {}, t('Sign out')),
        h('p', {}, h('label', { class: 'check' }, clear, t('Delete setlists, lyrics and MP3s saved offline from this device'))),
        h('button', {
            type: 'button', class: 'button', onclick: async () => {
                try {
                    await logout();
                    if (clear.checked) await clearDevice();
                    location.assign('/');
                } catch { say(t('Signing out needs a connection to the server.'), true); }
            },
        }, t('Sign out')));

    content.append(change, homeAddress(), exercises(api, messageBox), androidApp(say), playerAccess(say), leave);
    app.replaceChildren(page(t('My account'), who, box, content));
    (async () => {
        const info = await fetchSession();
        if (!info) { say(t('Server not reachable.'), true); return; }
        who.textContent = info.loginRequired ? t('Signed in as {name}, username {login}.', { name: info.identity.name || info.identity.user, login: info.identity.user })
            : t('Sign-in is switched off on this server.');
        userName.value = info.identity.user;
        content.hidden = !info.loginRequired;
    })();
}

/** Where the user lives, for the mileage log (#/logbook). */
function homeAddress() {
    const [box, say] = messageBox();
    const address = h('input', { type: 'text', autocomplete: 'street-address', maxlength: 300, placeholder: t('Main Street 1, 12345 Town') });
    const form = h('form', {
        class: 'ed-new', hidden: true, onsubmit: async e => {
            e.preventDefault();
            try {
                await api('/api/session/home', { method: 'PUT', body: { address: address.value } });
                say(address.value.trim() ? t('Home address saved.') : t('Home address removed.'));
            } catch (err) { say(err.message, true); }
        },
    }, h('h2', {}, t('Home address')), box,
    h('p', { class: 'hint' }, tx('Your trips in the {link} start here. In the app only you can see it, administrators cannot. To find the distances, the server sends it to OpenStreetMap, without your name.', { link: h('a', { href: '#/logbook' }, t('mileage log')) })),
    h('div', { class: 'ed-fields wide' }, h('label', {}, t('Address'), address)),
    h('button', { type: 'submit', class: 'button primary' }, t('Save')));
    fetchSession().then(async info => {
        if (!info?.loginRequired || isSubstitute(info.identity)) return;
        try { address.value = (await api('/api/session/home')).address; } catch (e) { say(e.message, true); }
        form.hidden = false;
    });
    return form;
}

/** Download of the Android app; administrators can upload a new version (internal/server/androidapp.go). */
function androidApp(say) {
    const state = h('p', {});
    const download = h('a', { class: 'button primary', href: '/api/android-app/setlist-manager.apk', download: 'setlist-manager.apk', hidden: true }, t('Download the Android app'));
    const picker = h('input', { type: 'file', accept: '.apk,application/vnd.android.package-archive', hidden: true, onchange: () => { const [file] = picker.files; picker.value = ''; if (file) upload(file); } });
    const uploadBtn = h('button', { type: 'button', class: 'button', hidden: true, onclick: () => picker.click() }, t('Upload APK'));
    async function upload(file) {
        uploadBtn.disabled = true;
        say(t('Uploading …'));
        try {
            const res = await serverFetch('/api/android-app', { method: 'PUT', body: file }).catch(() => { throw new Error(t('Server not reachable.')); });
            if (!res.ok) throw new Error(serverError(await res.json().catch(() => null), res.status));
            say(t('Android app uploaded.'));
            await load();
        } catch (e) { say(e.message, true); }
        uploadBtn.disabled = false;
    }
    async function load() {
        const { size, changed, version } = await api('/api/android-app');
        const values = { version, date: new Date(changed * 1000).toLocaleDateString(locale, { dateStyle: 'medium' }), size: formatBytes(size) };
        state.textContent = size ? (version ? t('Version {version} of {date}, {size}', values) : t('Version of {date}, {size}', values))
            : t('The app is not on this server yet. An administrator can upload it here.');
        download.hidden = !size;
        uploadBtn.hidden = !isAdmin(knownSession()?.identity);
    }
    fetchSession().then(info => { if (info?.loginRequired) load().catch(e => say(e.message, true)); });
    return h('section', { class: 'ed-new' }, h('h2', {}, t('Android app')),
        h('p', { class: 'hint' }, t('Plays your setlists on the phone and in Android Auto, with buttons for the recording and for repeating a passage. Open the file on the phone and allow the installation, then sign in with your username and password. The installed app offers new versions by itself.')),
        state, h('div', { class: 'setlist-actions' }, download, uploadBtn, picker));
}

/** Password for player apps such as Tempus, which play the setlists in the car, too (internal/server/player.go). */
function playerAccess(say) {
    const state = h('p', {}), shown = h('div', { hidden: true });
    const row = (label, value) => h('li', {}, `${label}: `, h('code', {}, value));
    const create = h('button', {
        type: 'button', class: 'button', onclick: async () => {
            try {
                const { password } = await api('/api/session/player', { method: 'POST' });
                shown.replaceChildren(h('p', {}, t('Enter this in the player app. The password is only shown now:')),
                    h('ul', {}, row(t('Server'), location.origin), row(t('Username'), knownSession()?.identity.user || ''), row(t('Password'), password)));
                shown.hidden = false;
                say('');
                await load();
            } catch (e) { say(e.message, true); }
        },
    });
    const remove = h('button', {
        type: 'button', class: 'button danger', onclick: async () => {
            try {
                await api('/api/session/player', { method: 'DELETE' });
                shown.hidden = true;
                await load();
            } catch (e) { say(e.message, true); }
        },
    }, t('Remove access'));
    async function load() {
        const { created } = await api('/api/session/player');
        state.textContent = created ? t('A password for player apps was created on {date}.', { date: new Date(created * 1000).toLocaleDateString(locale, { dateStyle: 'medium' }) })
            : t('No player app has access yet.');
        create.textContent = created ? t('Create a new password') : t('Create password');
        remove.hidden = !created;
    }
    fetchSession().then(info => { if (info?.loginRequired) load().catch(e => say(e.message, true)); });
    return h('section', { class: 'ed-new' }, h('h2', {}, t('Player app and Android Auto')),
        h('p', { class: 'hint' }, t('Apps for Subsonic servers, such as Tempus, show your setlists as playlists, also in the car. They need a password of their own, which only opens the recordings. A new one replaces the old one, and changing your own password removes it.')),
        state, shown, h('div', { class: 'setlist-actions' }, create, remove));
}

/** Entries of the overview for the signed-in user: own account and, for admins, bands and users. */
export function accountLinks(onSession = () => { }) {
    const box = h('span', { class: 'account-links' });
    const draw = info => { onSession(info); box.replaceChildren(...[
        isAdmin(info?.identity) && h('a', { class: 'button small', href: '#/bands', title: t('Create, rename, delete bands') }, t('Bands')),
        isAdmin(info?.identity) && h('a', { class: 'button small', href: '#/users' }, t('Users')),
        info?.loginRequired && h('a', { class: 'button small', href: '#/account', title: t('My account: change password, sign out') }, info.identity.name || info.identity.user),
    ].filter(Boolean)); };
    draw(knownSession());
    fetchSession().then(info => { if (info) draw(info); });
    return box;
}

// ---------------------------------------------------------------- user administration

export function renderUsers(app) {
    setTitle(t('Users'));
    const [box, say] = messageBox();
    const list = h('ul', { class: 'setlists' }, h('li', { class: 'hint' }, t('Loading …')));
    const formSlot = h('div', {});
    const add = h('button', { type: 'button', class: 'button primary', hidden: true, onclick: () => openForm(null) }, t('+ User'));
    const note = h('p', { class: 'hint' });
    let state = null;

    const substituteName = u => state.substitutes[u.band]?.find(p => p.id === u.personId)?.name || t('unknown##person');
    const bandName = id => state.bands.find(b => b.id === id)?.name || t('unknown band ({id})', { id });

    async function reload() {
        try { state = await api('/api/users'); } catch (e) {
            list.replaceChildren();
            say(e.message, true);
            return;
        }
        add.hidden = false;
        note.textContent = state.loginRequired
            ? t('Administrators see and edit all bands, everyone else only their own. Changed rights apply at once.')
            : t('Sign-in is switched off on this server: anyone who can reach it may do everything. The users here only apply once a password is set up (SV_AUTH_PASSWORD).');
        list.replaceChildren(...state.users.map(row));
        if (!state.users.length) list.append(h('li', { class: 'hint' }, t('No users yet.')));
    }

    function row(u) {
        const last = u.lastLogin ? t('last signed in {date}', { date: new Date(u.lastLogin * 1000).toLocaleDateString(locale, { dateStyle: 'medium' }) }) : t('never signed in');
        return h('li', {},
            h('div', { class: 'setlist-info' },
                h('span', { class: 'setlist-name' }, u.name, u.id === state.self && t(' (you)'),
                    !u.active && h('span', { class: 'badge badge-csv' }, t('blocked'))),
                h('span', { class: 'setlist-meta' }, [u.login, describeRights(u, bandName, substituteName), last].join(' · '))),
            h('div', { class: 'setlist-actions' },
                h('button', { type: 'button', class: 'button', onclick: () => openForm(u) }, t('Edit')),
                u.id !== state.self && h('button', { type: 'button', class: 'button danger', onclick: () => remove(u) }, t('Delete'))));
    }

    async function remove(u) {
        if (!await confirmDelete(t('Delete user?'), t('“{name}” can no longer sign in. This cannot be undone.', { name: u.name }))) return;
        try {
            await api(`/api/users/${u.id}`, { method: 'DELETE' });
            formSlot.replaceChildren();
            say(t('“{name}” deleted.', { name: u.name }));
        } catch (e) { say(e.message, true); }
        await reload();
    }

    function openForm(u) {
        say('');
        const self = !!u && u.id === state.self;
        const name = h('input', { type: 'text', autocomplete: 'off', maxlength: 60, required: true, value: u?.name || '' });
        const loginName = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', maxlength: 60, required: true, value: u?.login || '' });
        // Readable, because the admin passes it on.
        const password = h('input', { type: 'text', autocomplete: 'off', autocapitalize: 'none', spellcheck: 'false', minlength: MIN_PASSWORD, required: !u, class: 'user-password' });
        const check = (checked, disabled = false) => h('input', { type: 'checkbox', checked, disabled });
        const admin = check(!!u?.admin, self), active = check(u ? u.active : true, self);
        const setlists = check(!!u?.editSetlists), repertoire = check(!!u?.editRepertoire), terms = check(!!u?.seeTerms);
        const known = !u?.band || state.bands.some(b => b.id === u.band);
        const band = h('select', { required: true },
            h('option', { value: '' }, t('please choose')),
            !known && h('option', { value: u.band }, bandName(u.band)),
            state.bands.map(b => h('option', { value: b.id }, b.name)));
        band.value = u?.band || '';
        // Links the account to a substitute of the chosen band (#/people).
        const substitute = h('select');
        const listSubstitutes = () => {
            const linked = band.value === u?.band ? u.personId : 0;
            substitute.replaceChildren(h('option', { value: '' }, t('none – sees the whole band')),
                ...(state.substitutes[band.value] || []).filter(p => p.active || p.id === linked).map(p => h('option', { value: p.id }, p.name)));
            substitute.value = linked || '';
        };
        listSubstitutes();
        const label = (input, text) => h('label', { class: 'check' }, input, text);
        const memberRights = h('div', {},
            h('p', { class: 'user-checks' }, label(setlists, t('Edit setlists')), label(repertoire, t('Edit repertoire, lyrics and sheet music')),
                label(terms, t('See the fees: fee and admission of the gigs, page “Fees”'))),
            h('p', { class: 'hint' }, t('Without a tick: view only, Vocals, Metronome, Keyboard and Practice. Whoever edits setlists also edits the gigs, with the third tick including fee and admission and the page “Fees”.')));
        const substituteHint = h('p', { class: 'hint' }, t('Only sees the setlists this person is entered in as a substitute, view only, and can listen to all audio files of the band.'));
        const limited = h('div', {},
            h('div', { class: 'ed-fields' }, h('label', {}, t('Band'), band), h('label', {}, t('Substitute (from “People”)'), substitute)),
            memberRights, substituteHint);
        const showLimited = () => {
            limited.hidden = admin.checked;
            band.disabled = admin.checked;
            memberRights.hidden = !!substitute.value;
            substituteHint.hidden = !substitute.value;
        };
        admin.addEventListener('change', showLimited);
        substitute.addEventListener('change', showLimited);
        band.addEventListener('change', () => { listSubstitutes(); showLimited(); });
        showLimited();

        const form = h('form', {
            class: 'ed-new', onsubmit: async e => {
                e.preventDefault();
                const body = {
                    login: loginName.value, name: name.value, password: password.value, active: active.checked, admin: admin.checked,
                    band: band.value, editSetlists: setlists.checked, editRepertoire: repertoire.checked, seeTerms: terms.checked, personId: Number(substitute.value),
                };
                try {
                    const saved = await api(u ? `/api/users/${u.id}` : '/api/users', { method: u ? 'PUT' : 'POST', body });
                    formSlot.replaceChildren();
                    say([t('“{name}” saved.', { name: saved.name }), ...(body.password && !self
                        ? [t('To pass on: {url} · Username: {login} · Password: {password}', { url: location.origin, login: saved.login, password: body.password })] : [])]);
                    await reload();
                } catch (err) { say(err.message, true); }
                box.scrollIntoView({ block: 'nearest' });
            },
        }, h('h2', {}, u ? t('Edit {name}', { name: u.name }) : t('New user')),
            h('div', { class: 'ed-fields' }, h('label', {}, t('Name'), name), h('label', {}, t('Username'), loginName),
                h('label', {}, u ? t('New password (empty = unchanged)') : t('Password (at least {n} characters)', { n: MIN_PASSWORD }),
                    h('span', { class: 'user-password-row' }, password, h('button', {
                        type: 'button', class: 'button small',
                        onclick: () => { password.value = suggestPassword(n => crypto.getRandomValues(new Uint8Array(n))); },
                    }, t('Suggest'))))),
            h('p', { class: 'user-checks' }, label(admin, t('Administrator (all bands, all rights)')), label(active, t('may sign in'))),
            limited,
            h('div', { class: 'setlist-actions' }, h('button', { type: 'submit', class: 'button primary' }, t('Save')),
                h('button', { type: 'button', class: 'button', onclick: () => { formSlot.replaceChildren(); say(''); } }, t('Cancel'))));
        formSlot.replaceChildren(form);
        form.scrollIntoView({ block: 'nearest' });
        name.focus();
    }

    app.replaceChildren(page(t('Users'), box, note, formSlot, h('p', {}, add), list));
    reload();
}
