// Service worker: keeps the app itself on the device so it starts without internet.
// The server replaces __APP_VERSION__ with a hash of the app files; a new deployment
// installs a new cache and takes over at once; the page offers to reload (js/update.js).
const VERSION = '__APP_VERSION__';
const APP_CACHE = 'setlist-app-' + VERSION;
const APP_FILES = [
    '/', '/css/app.css', '/js/app.js', '/js/addresses.js', '/js/core.js', '/js/data.js',
    '/js/dom.js', '/js/confirm.js', '/js/i18n.js', '/js/lang/de.js', '/js/data-texts.js', '/js/bands.js', '/js/bands-core.js', '/js/nav.js', '/js/update.js', '/js/session.js', '/js/session-core.js', '/js/users.js', '/js/exercises.js', '/js/band-admin.js', '/js/theme.js', '/js/fullscreen.js', '/js/editor.js', '/js/editor-core.js', '/js/print.js', '/js/columns-core.js', '/js/column-panel.js', '/js/column-widths.js', '/js/column-widths-core.js', '/js/stage-columns.js',
    '/js/songbase.js', '/js/songbase-core.js', '/js/persons.js', '/js/gigs.js', '/js/gigs-core.js', '/js/calendar.js', '/js/calendar-core.js', '/js/logbook.js', '/js/logbook-core.js', '/js/fees.js', '/js/fees-core.js', '/js/audio.js',
    '/js/lyrics-view.js', '/js/lyrics-editor.js', '/js/player.js', '/js/practice-loop.js', '/js/player-core.js',
    '/js/metronome.js', '/js/metronome-core.js', '/js/metronome-sounds.js',
    '/manifest.webmanifest', '/icons/favicon.ico', '/icons/icon-128.png', '/icons/icon-192.png', '/icons/icon-512.png',
];

self.addEventListener('install', event => {
    event.waitUntil(caches.open(APP_CACHE)
        .then(cache => cache.addAll(APP_FILES.map(url => new Request(url, { cache: 'reload' }))))
        .then(() => self.skipWaiting()));
});

self.addEventListener('activate', event => {
    event.waitUntil(caches.keys()
        .then(keys => Promise.all(keys
            .filter(k => k.startsWith('setlist-app-') && k !== APP_CACHE)
            .map(k => caches.delete(k))))
        .then(() => self.clients.claim()));
});

self.addEventListener('fetch', event => {
    const req = event.request;
    const url = new URL(req.url);
    if (req.method !== 'GET' || url.origin !== location.origin || /^\/(bands\/[^/]+\/)?api\//.test(url.pathname)) return;
    if (/^\/(about|privacy)$/.test(url.pathname)) return; // pages of the server, see internal/server/public.go
    // App files: from the cache (fast and offline), network as fallback.
    event.respondWith(caches.open(APP_CACHE).then(async cache => {
        const cached = await cache.match(req.mode === 'navigate' ? '/' : req, { ignoreSearch: true });
        return cached || fetch(req);
    }));
});
