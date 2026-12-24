// The popup that asks before something is deleted. A <dialog> of the page instead of the browser's confirm():
// it looks like the app, names the button after the action and does not leave full screen.
import { t } from './i18n.js';
import { h } from './dom.js';

/** Asks whether to delete. title: the question, text: what happens. Resolves to true only for "Delete". */
export function confirmDelete(title, text) {
    return new Promise(resolve => {
        let confirmed = false;
        const close = () => dialog.close();
        // tabindex: a click into the popup keeps the focus inside, so its keys never reach the page behind it.
        const dialog = h('dialog', { class: 'au-dialog confirm', role: 'alertdialog', tabindex: -1, 'aria-labelledby': 'confirm-title', 'aria-describedby': 'confirm-text' },
            h('h2', { id: 'confirm-title' }, title),
            h('p', { id: 'confirm-text' }, text),
            h('div', { class: 'au-buttons' },
                h('button', { type: 'button', class: 'button', autofocus: true, onclick: close }, t('Cancel')),
                h('button', { type: 'button', class: 'button danger filled', onclick: () => { confirmed = true; close(); } }, t('Delete'))));
        dialog.addEventListener('keydown', e => e.stopPropagation()); // Esc would also close the song behind it
        dialog.addEventListener('close', () => {
            window.removeEventListener('hashchange', close);
            dialog.remove();
            resolve(confirmed);
        });
        window.addEventListener('hashchange', close); // "back" on the phone leaves the page the question belongs to
        document.body.append(dialog);
        dialog.showModal();
    });
}
