// Practice a passage: mark start and end of a part of the song, repeat it, and keep it under a name.
import { t } from './i18n.js';
import * as data from './data.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { formatTenths, nextPassageName, passage, passageStep } from './player-core.js';

const NUDGE = 0.5; // seconds

/** Panel for the player. audio: the element, say(text, isError): message on the page. */
export function createLoop(audio, say) {
    let songId = 0, marks = [];          // of all songs, as on the server
    let start = null, end = null;        // seconds; both set = the passage repeats
    let current = null;                  // the saved mark that is playing
    let timer = 0, busy = false;

    const range = h('div', { class: 'np-loopbar', hidden: true }, h('i'));
    const chips = h('div', { class: 'np-marks', role: 'group', 'aria-label': t('Saved passages'), hidden: true });
    const info = h('p', { class: 'hint' });
    const edge = (name, label, title) => {
        const value = h('span', { class: 'np-time' });
        const set = h('button', { type: 'button', class: 'button small', title, onclick: () => { put(name, audio.currentTime); } }, label);
        const nudge = (sign, text, hint) => h('button', { type: 'button', class: 'button small np-nudge', 'aria-label': `${label}: ${hint}`, title: hint, onclick: () => shift(name, sign * NUDGE) }, text);
        const minus = nudge(-1, '−', t('half a second earlier')), plus = nudge(1, '+', t('half a second later'));
        return { value, minus, plus, box: h('div', { class: 'np-edge' }, set, minus, value, plus) };
    };
    const from = edge('start', t('Start here'), t('The passage starts at the current position'));
    const to = edge('end', t('End here'), t('The passage ends at the current position and repeats from now on'));
    const name = h('input', { type: 'text', maxlength: 40, 'aria-label': t('Name of the passage'), autocomplete: 'off' });
    const save = h('button', { type: 'submit', class: 'button small primary' }, t('Save'));
    const off = h('button', { type: 'button', class: 'button small', onclick: () => clear() }, t('Stop repeating'));
    const remove = h('button', { type: 'button', class: 'button small danger', onclick: () => removeMark() }, t('Delete'));
    const form = h('form', { class: 'np-markform', onsubmit: e => { e.preventDefault(); saveMark(); } }, name, save, off, remove);
    const panel = h('div', { class: 'np-loop', hidden: true }, chips, h('div', { class: 'np-edges' }, from.box, to.box), info, form);

    const own = () => marks.filter(m => m.songId === songId);
    const active = () => start !== null && end !== null;

    function draw() {
        const list = own();
        chips.hidden = !list.length;
        chips.replaceChildren(...list.map(m => h('button', {
            type: 'button', class: 'chip small' + (m === current ? ' on' : ''), 'aria-pressed': String(m === current),
            title: `${formatTenths(m.startMs / 1000)} – ${formatTenths(m.endMs / 1000)}`,
            onclick: () => m === current ? clear() : choose(m),
        }, m.name)));
        for (const [e, value] of [[from, start], [to, end]]) {
            e.value.textContent = value === null ? '–' : formatTenths(value);
            e.minus.disabled = e.plus.disabled = value === null;
        }
        info.textContent = active() ? '' : start === null ? t('Tap “Start here” and “End here” while the song plays. The passage then repeats.') : t('Now tap “End here”.');
        info.hidden = active();
        form.hidden = !active();
        name.hidden = save.hidden = !songId; // copy on the device from before there were passages
        remove.hidden = !current;
        const length = audio.duration;
        range.hidden = !active() || !Number.isFinite(length) || length <= 0;
        if (!range.hidden) {
            range.firstChild.style.left = `${start / length * 100}%`;
            range.firstChild.style.width = `${Math.min(1, (end - start) / length) * 100}%`;
        }
    }

    function put(which, time) {
        const next = passage(which === 'start' ? time : start, which === 'end' ? time : end, which, audio.duration);
        if (!next) { say(t('The end of the passage has to be after its start.'), true); return; }
        const begins = !active() && next.end !== null;
        say('', false);
        ({ start, end } = next);
        if (begins && !name.value) name.value = nextPassageName(own(), t('Passage'));
        if (which === 'end' && active()) audio.currentTime = start; // heard right away
        draw();
        watch();
    }
    const shift = (which, by) => {
        const next = passage(which === 'start' ? start + by : start, which === 'end' ? end + by : end, null, audio.duration);
        if (!next) return;
        ({ start, end } = next);
        draw();
        watch();
    };
    function choose(m) {
        current = m;
        start = m.startMs / 1000;
        end = m.endMs / 1000;
        name.value = m.name;
        audio.currentTime = start;
        audio.play().catch(() => { });
        draw();
        watch();
    }
    function clear() {
        start = end = current = null;
        name.value = '';
        clearTimeout(timer);
        draw();
    }

    // timeupdate only comes about four times a second, so the last bit is timed.
    function watch() {
        clearTimeout(timer);
        if (!active() || audio.paused) return;
        const step = passageStep(audio.currentTime, end, audio.playbackRate);
        if (step.jump) audio.currentTime = start;
        else if (step.wait !== null) timer = setTimeout(watch, step.wait);
    }
    audio.addEventListener('timeupdate', watch);
    audio.addEventListener('loadedmetadata', draw);

    /** One change at a time; the server has the passages, the device a copy for playing offline. */
    async function change(fn) {
        if (busy) return;
        busy = true;
        save.disabled = remove.disabled = true;
        const song = songId;
        try {
            const m = await fn();
            marks = await data.practiceMarks();
            if (song === songId) { current = m ? marks.find(x => x.id === m.id) || null : null; }
            say('', false);
        } catch (e) {
            say(e instanceof data.OfflineError ? t('Saving a passage needs a connection to the server.') : e.message, true);
        }
        busy = false;
        save.disabled = remove.disabled = false;
        draw();
    }
    const saveMark = () => change(() => data.savePracticeMark({ id: current?.id || 0, songId, name: name.value.trim() || nextPassageName(own(), t('Passage')),
        startMs: Math.round(start * 1000), endMs: Math.round(end * 1000) }));
    async function removeMark() {
        const m = current;
        if (!m || !await confirmDelete(t('Delete passage?'), t('“{name}” will be deleted.', { name: m.name }))) return;
        await change(async () => { await data.deletePracticeMark(m.id); clear(); return null; });
    }

    data.practiceMarks().then(list => { marks = list; draw(); });
    draw();
    return {
        panel, range,
        /** Another song: its passages, none playing. The same song in another recording goes on repeating. */
        setSong(id, sameSong) {
            songId = id || 0;
            if (sameSong) draw(); else clear();
        },
        /** The recording is over. true = the passage reaches to the end and starts again. */
        ended() {
            if (!active()) return false;
            audio.currentTime = start;
            audio.play().catch(() => { });
            return true;
        },
        stop: () => clearTimeout(timer),
    };
}
