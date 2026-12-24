// Metronome for the drummer (#/metronome/<id>): sound engine and the panel shown instead of the lyrics.
// The clicks are scheduled ahead on the clock of the sound card (Web Audio), not with timers, so they do not
// drift or jitter when the page is busy; the lights follow the same clock. Needs no files, works offline.
import { t, tn } from './i18n.js';
import {
    BPM_DEFAULT, SIGNATURES, clampBpm, stepBpm, formatBpm, signatureOf, patternsOf, patternOf, nextLevel, levelsFor,
    songConfig, storedConfig, Sequencer, TapTempo,
} from './metronome-core.js';
import { SOUNDS, soundSamples } from './metronome-sounds.js';
import { formatMinutes } from './core.js';
import { h } from './dom.js';
import { bandKey } from './bands.js';

// ---------------------------------------------------------------- Settings on this device

const SONGS_KEY = () => bandKey('sv-metronome-songs'); // per song title: tempo, signature, pattern, accents
const DEVICE_KEY = 'sv-metronome';      // for all songs: sound, volume, autostart, limit

function read(key) {
    try { const v = JSON.parse(localStorage.getItem(key)); return v && typeof v === 'object' ? v : {}; } catch { return {}; }
}
function write(key, value) {
    try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* private mode */ }
}
/** Settings of a setlist entry with the changes made on this device. */
export const entryConfig = entry => songConfig(entry.bpm, read(SONGS_KEY())[entry.songName]);
function saveEntryConfig(entry, cfg) {
    const all = read(SONGS_KEY());
    const value = storedConfig(cfg);
    if (value) all[entry.songName] = value; else delete all[entry.songName];
    write(SONGS_KEY(), all);
}

// ---------------------------------------------------------------- Sound

function renderSound(ctx, set, sound) {
    const samples = soundSamples(ctx.sampleRate, set, sound);
    const buffer = ctx.createBuffer(1, samples.length, ctx.sampleRate);
    buffer.copyToChannel(samples, 0);
    return buffer;
}

const LOOKAHEAD = .15;       // s scheduled ahead while visible
const LOOKAHEAD_HIDDEN = 2;  // browsers slow timers down in the background

class Engine {
    constructor({ config, device, onStop }) {
        Object.assign(this, { config, device, onStop });
        this.ctx = null;
        this.running = false;
        this.token = 0;
        this.beats = [];    // scheduled beats, for the lights
        this.sources = new Set();
        this.buffers = {};
    }

    open() {
        if (!this.ctx) {
            this.ctx = new AudioContext({ latencyHint: 'interactive' });
            this.master = this.ctx.createGain();
            this.master.connect(this.ctx.destination);
            // E.g. a phone call takes the sound away: show "stopped" instead of frozen lights.
            this.ctx.addEventListener('statechange', () => { if (this.running && this.ctx.state !== 'running') this.stop(); });
        }
        this.applyVolume();
    }

    /** Must be called from a tap or key press; the browser blocks sound otherwise. Returns false when blocked. */
    async start() {
        this.stop(true);
        const token = ++this.token;
        this.open();
        if (this.ctx.state !== 'running') {
            await Promise.race([this.ctx.resume().catch(() => { }), new Promise(r => setTimeout(r, 1000))]);
        }
        if (token !== this.token) return true; // stopped or restarted meanwhile
        if (this.ctx.state !== 'running') return false;
        this.running = true;
        this.startedAt = this.ctx.currentTime + .08;
        this.sequencer = new Sequencer(this.startedAt, this.device().limitBars);
        this.endsAt = null;
        this.timer = setInterval(() => this.schedule(), 25);
        this.schedule();
        return true;
    }

    stop(silent = false) {
        this.token++;
        if (!this.running) return;
        this.running = false;
        clearInterval(this.timer);
        for (const s of this.sources) { try { s.stop(); } catch { } }
        this.sources.clear();
        this.beats = [];
        if (!silent) this.onStop();
    }

    /** Two beats of the chosen sound, unless the metronome is running with it anyway. */
    preview() {
        if (this.running || !this.device().sound) return;
        this.open();
        this.ctx.resume().then(() => {
            if (this.running || !this.ctx) return;
            for (const s of this.sources) { try { s.stop(); } catch { } }
            const t = this.ctx.currentTime + .05;
            this.play({ time: t, sound: 'accent' });
            this.play({ time: t + .35, sound: 'normal' });
        }).catch(() => { });
    }

    close() {
        this.stop(true);
        this.ctx?.close().catch(() => { });
        this.ctx = null;
    }

    applyVolume() {
        const d = this.device();
        // Squared: the slider feels even over its whole range.
        if (this.master) this.master.gain.value = d.sound ? (d.volume / 100) ** 2 : 0;
    }

    schedule() {
        if (!this.running) return;
        const now = this.ctx.currentTime;
        if (this.endsAt !== null) { if (now >= this.endsAt) this.stop(); return; }
        const until = now + (document.hidden ? LOOKAHEAD_HIDDEN : LOOKAHEAD);
        while (this.sequencer.time < until) {
            const beat = this.sequencer.next(this.config());
            if (!beat) { this.endsAt = this.sequencer.time; return; }
            this.beats.push(beat);
            for (const c of beat.clicks) this.play(c);
        }
    }

    play({ time, sound }) {
        const set = SOUNDS[this.device().soundSet] ? this.device().soundSet : 'click';
        const key = set + sound;
        this.buffers[key] ||= renderSound(this.ctx, set, sound);
        const source = this.ctx.createBufferSource();
        source.buffer = this.buffers[key];
        source.connect(this.master);
        source.onended = () => this.sources.delete(source);
        this.sources.add(source);
        source.start(Math.max(time, this.ctx.currentTime));
    }

    /** The beat that can be heard right now (with the delay of the headphones), or null. */
    now() {
        if (!this.running) return null;
        const t = this.ctx.currentTime - (this.device().sound ? this.ctx.outputLatency || 0 : 0);
        while (this.beats.length > 1 && this.beats[1].time <= t) this.beats.shift();
        const beat = this.beats[0];
        return beat && beat.time <= t ? { beat, since: t - beat.time, elapsed: t - this.startedAt } : null;
    }
}

// ---------------------------------------------------------------- Panel

const LEVEL_NAMES = { accent: t('accented'), normal: t('normal'), mute: t('silent') };
const LIMITS = [0, 1, 2, 4, 8, 16];

/**
 * Panel for the stage view. show(entry) loads a song, leave() stops when the song is closed,
 * toggle() starts and stops, escape() closes the settings (true if they were open), close() on leaving the page.
 */
export function createMetronome({ onChange = () => { } } = {}) {
    const stored = read(DEVICE_KEY);
    // Version 1 saved "wait for start" along with any other setting while it was the default: use the new default once.
    if (!stored.version) delete stored.autostart;
    const device = { sound: true, soundSet: 'click', volume: 70, autostart: true, limitBars: 0, ...stored, version: 2 };
    if (!SOUNDS[device.soundSet]) device.soundSet = 'click'; // a sound that no longer exists
    let entry = null;
    let cfg = songConfig(null);
    const tapTempo = new TapTempo();
    const engine = new Engine({ config: () => cfg, device: () => device, onStop: () => draw() });

    const leds = h('div', { class: 'metro-leds' });
    const bpmValue = h('span', { class: 'metro-bpm-value' });
    const bpmUnit = h('span', { class: 'metro-unit' });
    const reset = h('button', { type: 'button', class: 'button metro-reset', onclick: () => setBpm(cfg.base) });
    const start = h('button', { type: 'button', class: 'button metro-start', onclick: () => toggle() });
    const tap = h('button', { type: 'button', class: 'button metro-tap', title: t('Tap the tempo in time') }, t('Tap'));
    const meter = h('button', { type: 'button', class: 'button', title: t('Time signature, rhythm, sound'), onclick: () => { settings.hidden = !settings.hidden; draw(); } });
    const mute = h('button', { type: 'button', class: 'button', title: t('Audible click or lights only'), onclick: () => setDevice({ sound: !device.sound }) });
    const counter = h('span', { class: 'metro-counter' });
    const message = h('div', { class: 'metro-message', hidden: true });
    const settings = h('div', { class: 'metro-settings', hidden: true });
    const el = h('div', { class: 'metro' },
        leds, message,
        h('div', { class: 'metro-tempo' },
            stepButton(-1, '−', t('Slower')),
            h('div', { class: 'metro-bpm' }, bpmValue, bpmUnit, reset),
            stepButton(1, '+', t('Faster'))),
        settings,
        h('div', { class: 'metro-controls' }, tap, start, meter, mute, counter));

    // Taps count from the moment the finger is down, not when it is lifted.
    tap.addEventListener('pointerdown', e => {
        const bpm = tapTempo.tap(e.timeStamp);
        if (bpm) setBpm(bpm);
    });

    /** − / +: one step per tap, repeats while held. */
    function stepButton(direction, label, title) {
        let timer = null;
        const step = () => setBpm(cfg.bpm ? stepBpm(cfg.bpm, direction) : BPM_DEFAULT);
        const release = () => { clearTimeout(timer); timer = null; };
        const repeat = () => { step(); timer = setTimeout(repeat, 80); };
        return h('button', {
            type: 'button', class: 'button metro-step', title, 'aria-label': title,
            onpointerdown: e => { if (e.button) return; release(); step(); timer = setTimeout(repeat, 450); },
            onpointerup: release, onpointerleave: release, onpointercancel: release,
            oncontextmenu: e => e.preventDefault(),
            onclick: e => { if (e.detail === 0) step(); }, // keyboard
        }, label);
    }

    function save() { saveEntryConfig(entry, cfg); onChange(); draw(); }
    function setBpm(bpm) { if (entry) { cfg.bpm = clampBpm(bpm); message.hidden = true; save(); } }
    function setSignature(id) {
        cfg.signature = signatureOf(id);
        cfg.pattern = patternOf(cfg.signature, cfg.pattern.id);
        cfg.levels = levelsFor(cfg.signature);
        save();
    }
    function setDevice(change) {
        Object.assign(device, change);
        write(DEVICE_KEY, device);
        engine.applyVolume();
        draw();
    }

    async function toggle() {
        if (!entry) return;
        if (engine.running) { engine.stop(); return; }
        if (!cfg.bpm) { tell(t('No tempo: tap it in with “Tap” or set it with − / +.')); return; }
        message.hidden = true;
        const ok = await engine.start();
        if (!ok) tell(t('The browser has blocked the sound. Tap “Start” again.'));
        draw();
        if (engine.running) animate();
    }
    function tell(text) { message.textContent = text; message.hidden = false; }

    const chips = (label, options, current, onPick) => h('div', { class: 'metro-group' },
        h('span', { class: 'metro-label' }, label),
        options.map(([value, name]) => h('button', {
            type: 'button', class: 'button metro-chip' + (value === current ? ' on' : ''),
            'aria-pressed': String(value === current), onclick: () => onPick(value),
        }, name)));

    const volume = h('input', {
        type: 'range', min: 0, max: 100, step: 5, value: device.volume, 'aria-label': t('Volume'),
        oninput: () => setDevice({ volume: Number(volume.value) }),
        onchange: () => volume.blur(), // the footswitch must not move the slider
    });
    const volumeRow = h('div', { class: 'metro-group' }, h('span', { class: 'metro-label' }, t('Volume')), volume);

    function drawSettings() {
        settings.replaceChildren(
            chips(t('Time signature'), SIGNATURES.map(s => [s.id, s.id]), cfg.signature.id, setSignature),
            chips(t('Rhythm'), patternsOf(cfg.signature).map(p => [p.id, p.name]), cfg.pattern.id,
                id => { cfg.pattern = patternOf(cfg.signature, id); save(); }),
            chips(t('Sound'), Object.entries(SOUNDS).map(([id, s]) => [id, s.name]), device.soundSet, id => { setDevice({ soundSet: id }); engine.preview(); }),
            chips(t('Stop after'), LIMITS.map(n => [n, n === 0 ? t('never') : tn(n, '{n} bar', '{n} bars')]), device.limitBars, n => setDevice({ limitBars: n })),
            chips(t('When opened'), [[false, t('wait for start')], [true, t('start at once')]], device.autostart, v => setDevice({ autostart: v })),
            h('div', { class: 'metro-group' }, h('button', { type: 'button', class: 'button metro-done', onclick: () => { settings.hidden = true; draw(); } }, t('Done'))));
        settings.insertBefore(volumeRow, settings.children[3]);
    }

    function draw() {
        leds.replaceChildren(...cfg.levels.map((level, i) => h('button', {
            type: 'button', class: `metro-led ${level}`,
            title: t('Tap: accented → normal → silent'), 'aria-label': t('Beat {n}: {level}', { n: i + 1, level: LEVEL_NAMES[level] }),
            onclick: () => { cfg.levels[i] = nextLevel(cfg.levels[i]); save(); },
        }, String(i + 1))));
        bpmValue.textContent = formatBpm(cfg.bpm);
        bpmUnit.textContent = cfg.signature.compound ? t('BPM (dotted quarters)') : t('BPM');
        el.classList.toggle('changed', cfg.bpm !== cfg.base);
        // Keeps its place, so the lights do not jump when the tempo is changed.
        reset.style.visibility = cfg.bpm === cfg.base || !cfg.base ? 'hidden' : '';
        reset.textContent = t('↺ Repertoire: {bpm}', { bpm: formatBpm(cfg.base) });
        start.textContent = engine.running ? t('■ Stop') : t('▶\uFE0E Start');
        start.classList.toggle('running', engine.running);
        meter.textContent = `${cfg.signature.id} · ${cfg.pattern.name}`;
        meter.classList.toggle('on', !settings.hidden);
        meter.setAttribute('aria-expanded', String(!settings.hidden));
        mute.textContent = device.sound ? t('Click on') : t('Click off');
        mute.setAttribute('aria-pressed', String(device.sound));
        mute.classList.toggle('off', !device.sound);
        // While the slider is dragged the row must stay in the page.
        if (!settings.hidden && document.activeElement !== volume) drawSettings();
        if (!engine.running) counter.textContent = device.limitBars ? tn(device.limitBars, 'stops after {n} bar', 'stops after {n} bars') : '';
    }

    let frame = 0;
    function animate() {
        cancelAnimationFrame(frame);
        const step = () => {
            const now = engine.now();
            // Lit for half a beat, at most 180 ms, so it still blinks at a high tempo.
            const lit = now && now.beat.level !== 'mute' && now.since < Math.min(.18, now.beat.length / 2) ? now.beat.beat : -1;
            [...leds.children].forEach((led, i) => {
                led.classList.toggle('lit', i === lit);
                led.classList.toggle('current', !!now && i === now.beat.beat);
            });
            if (now) counter.textContent = t('Bar {n} · {time}', { n: now.beat.bar + 1, time: formatMinutes(now.elapsed) });
            if (engine.running) frame = requestAnimationFrame(step);
        };
        step();
    }

    return {
        el, toggle,
        show(next) {
            engine.stop(true);
            entry = next;
            cfg = entryConfig(entry);
            tapTempo.taps = [];
            message.hidden = true;
            settings.hidden = true;
            draw();
            if (!cfg.bpm) tell(t('The repertoire has no tempo: tap it in with “Tap” or set it with − / +.'));
            else if (device.autostart) toggle();
        },
        leave() { entry = null; engine.stop(true); cancelAnimationFrame(frame); },
        escape() {
            if (settings.hidden) return false;
            settings.hidden = true;
            draw();
            return true;
        },
        close() { entry = null; cancelAnimationFrame(frame); engine.close(); },
    };
}
