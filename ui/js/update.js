// Registers the service worker and tells the user when a new version of the app is ready.
// The service worker installs a new deployment in the background and takes over at once
// (skipWaiting + clients.claim), but the page keeps running the old code until it is reloaded.
// So instead of "press Ctrl+F5" the user gets a bar with "Neu laden". Never reloads by itself,
// and stays hidden on the stage, so nothing jumps during a gig.
import { t } from './i18n.js';
import { h } from './dom.js';

const CHECK_EVERY_MS = 30 * 60 * 1000;
const onStage = () => /^#\/(?:buehne|metronom|keyboard)\/[A-Za-z0-9]+/.test(location.hash);

export function registerServiceWorker() {
    if (!('serviceWorker' in navigator)) return;
    // Only an update replaces an existing controller; the very first install does not need a reload.
    let hadController = !!navigator.serviceWorker.controller;
    let ready = false;
    let dismissed = false;

    const bar = h('div', { class: 'update-bar', role: 'status', hidden: true },
        h('span', {}, t('A new version of Setlist-Manager is available.')),
        h('button', { class: 'button primary small', onclick: () => location.reload() }, t('Reload')),
        h('button', { class: 'button small', onclick: () => { dismissed = true; show(); } }, t('Later')));
    document.body.append(bar);
    const show = () => { bar.hidden = !ready || dismissed || onStage(); };
    window.addEventListener('hashchange', show);

    navigator.serviceWorker.addEventListener('controllerchange', () => {
        if (hadController) { ready = true; dismissed = false; show(); }
        hadController = true;
    });

    navigator.serviceWorker.register('/sw.js').then(reg => {
        // The browser only checks on page loads; the app lives on hash routes, so check now and then too.
        const check = () => reg.update().catch(() => { });
        setInterval(check, CHECK_EVERY_MS);
        document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') check(); });
    }).catch(() => { });
}
