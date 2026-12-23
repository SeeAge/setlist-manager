// Fullscreen for the whole app. The app is one page (hash routes), so fullscreen survives moving
// between the tools. Only a real page load ends it (other band, "Neu laden"); then the next tap brings
// it back, because browsers allow fullscreen only as the answer to a tap.
import { t } from './i18n.js';
import { h } from './dom.js';

const RESTORE_KEY = 'sv-fullscreen';
// Installed as an app (manifest: display fullscreen) or F11: already fullscreen, but not ours to end.
const alwaysFull = window.matchMedia('(display-mode: fullscreen)');
const isFull = () => !!document.fullscreenElement;

async function enter() {
    try { await document.documentElement.requestFullscreen({ navigationUI: 'hide' }); } catch { /* refused by the browser */ }
}

async function toggle() {
    if (!isFull()) return enter();
    try { await document.exitFullscreen(); } catch { }
}

const SVG = 'http://www.w3.org/2000/svg';
const PATHS = {
    enter: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
    exit: 'M9 4v5H4M20 9h-5V4M15 20v-5h5M4 15h5v5',
};

function show(btn) {
    const full = isFull();
    btn.hidden = !document.fullscreenEnabled || (alwaysFull.matches && !full);
    btn.querySelector('path').setAttribute('d', full ? PATHS.exit : PATHS.enter);
    btn.querySelector('.label').textContent = full ? t('Exit full screen##short') : t('Full screen');
    btn.title = full ? t('Exit full screen') : t('Show the app in full screen, without the browser\'s bars');
    btn.setAttribute('aria-label', full ? t('Exit full screen') : t('Full screen'));
}

/** Button that switches fullscreen on and off. Hidden where the browser cannot do it (e.g. iPhone). */
export function fullscreenToggle(classes = 'small') {
    const svg = document.createElementNS(SVG, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('aria-hidden', 'true');
    svg.append(document.createElementNS(SVG, 'path'));
    const btn = h('button', { type: 'button', class: `button fullscreen-toggle ${classes}`, onclick: toggle }, svg, h('span', { class: 'label' }));
    show(btn);
    return btn;
}

const showAll = () => document.querySelectorAll('.fullscreen-toggle').forEach(show);
document.addEventListener('fullscreenchange', showAll);
alwaysFull.addEventListener('change', showAll);

window.addEventListener('pagehide', () => {
    try { if (isFull()) sessionStorage.setItem(RESTORE_KEY, '1'); } catch { /* private mode */ }
});
try {
    if (sessionStorage.getItem(RESTORE_KEY)) {
        sessionStorage.removeItem(RESTORE_KEY);
        // After the tap has done its own work: a file dialog, for example, needs the tap for itself.
        window.addEventListener('click', () => setTimeout(() => { if (!isFull()) enter(); }), { capture: true, once: true });
    }
} catch { /* private mode */ }
