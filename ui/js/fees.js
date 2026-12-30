// Fees of the year (#/fees): what the band was paid for its gigs and who got how much, for the tax return. Only for
// administrators and users with the right to see the terms. The server splits the fee, see internal/editor/fees.go.
// Every change is saved at once.
import { locale, serverError, t, tn } from './i18n.js';
import { h } from './dom.js';
import { confirmDelete } from './confirm.js';
import { columnWidths, deviceWidths } from './column-widths.js';
import { bandUrl, currentBand } from './bands.js';
import { serverFetch } from './session.js';
import { TOOLS, homeLink, setTitle, toolButton, viewButtons } from './nav.js';
import { isoDate } from './core.js';
import { isCancelled } from './gigs-core.js';
import {
    euroText, feeYear, feeYears, feesOfYear, isEntered, isUnpaidGig, membersOf, moneyText, moneyValue, parseMoney, shareOf, substitutePay, toCsv, unpaid, yearTotals,
} from './fees-core.js';

const MAX_STEPS = 100;

async function api(path, options = {}) {
    let res;
    try {
        res = await serverFetch(bandUrl(path), {
            ...options, cache: 'no-store',
            headers: options.body ? { 'Content-Type': 'application/json' } : {},
            body: options.body ? JSON.stringify(options.body) : undefined,
        });
    } catch {
        throw new Error(t('Server not reachable. The fees need a connection.'));
    }
    if (!res.ok) throw new Error(serverError(await res.json().catch(() => null), res.status));
    return res.json();
}

const formatDate = date => date && new Date(date + 'T12:00:00').toLocaleDateString(locale, { day: '2-digit', month: '2-digit', year: 'numeric' });
const titleOf = f => f.title || f.venue || t('Gig without a name');

export function renderFees(app) {
    const today = isoDate(new Date()), thisYear = Number(today.slice(0, 4));
    let alive = true, fees = [], editable = false, selected = null, year = thisYear;
    let queue = Promise.resolve(), waiting = 0, drawing = false;
    const undo = [], redo = []; // own changes on this page: the fee as it was before

    const message = h('div', { class: 'message', hidden: true });
    const show = (text, isError) => {
        message.textContent = text || '';
        message.className = 'message' + (isError ? ' error' : '');
        message.hidden = !text;
    };
    const status = h('span', { class: 'hint sb-stepinfo', role: 'status' });
    const undoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(true) }, t('↶ Undo'));
    const redoBtn = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => stepBack(false) }, t('↷ Redo'));
    const prevYear = h('button', { type: 'button', class: 'button small', title: t('Previous year'), onclick: () => changeYear(-1) }, '‹');
    const nextYear = h('button', { type: 'button', class: 'button small', title: t('Next year'), onclick: () => changeYear(1) }, '›');
    const yearText = h('b', { class: 'gig-year', 'aria-live': 'polite' });
    const personSel = h('select', { 'aria-label': t('Person'), onchange: () => { selected = null; draw(); } });
    const csvBtn = h('button', { type: 'button', class: 'button', title: t('Download the table for a spreadsheet'), onclick: download }, t('CSV'));
    const printBtn = h('button', { type: 'button', class: 'button', onclick: () => print() }, t('Print'));
    const printZero = h('input', { type: 'checkbox' }); // off whenever the page is opened
    const printZeroText = h('span');
    const printZeroBox = h('label', { class: 'check', hidden: true }, printZero, printZeroText);
    const heading = h('h2', { class: 'fee-print-title' });
    const note = h('p', { class: 'fee-note' });
    const thead = h('thead'), tbody = h('tbody'), tfoot = h('tfoot');
    const table = h('table', { class: 'sb-table fee-table' }, thead, tbody, tfoot);
    const people = h('section', { class: 'fee-people' });
    const panel = h('aside', { class: 'sb-panel', hidden: true });
    const body = h('div', { class: 'sb-body' }, h('div', { class: 'sb-main' }, h('div', { class: 'sb-list' }, heading, note, h('div', { class: 'fee-scroll' }, table), people)), panel);
    // The table of one person and the one next to the open form have fewer columns or less room, so their widths are kept apart.
    const widths = columnWidths(table, deviceWidths(() => (personSel.value ? 'fees-person' : 'fees') + (selected ? '-panel' : '')));
    const head = h('div', { class: 'sb-head' }, h('header', { class: 'sb-top' },
        homeLink(), h('h1', {}, TOOLS.fees.name), h('span', { class: 'gig-years' }, prevYear, yearText, nextYear), personSel,
        h('span', { class: 'sb-spacer' }), status, h('span', { class: 'sb-steps' }, undoBtn, redoBtn), widths.reset, printZeroBox, csvBtn, printBtn, viewButtons()));
    const root = h('div', { class: 'songbase gigs fees' }, head, message, body);
    app.replaceChildren(root);
    const resize = new ResizeObserver(() => root.style.setProperty('--head-h', head.offsetHeight + 'px'));
    resize.observe(head);
    setTitle(TOOLS.fees.name);

    // ------------------------------------------------------------ changes

    // Leaving a field with a click saves it. Drawing before the button is up again would take the click away.
    let pressed = false;
    root.addEventListener('pointerdown', e => { pressed = e.pointerType === 'mouse'; });
    const onRelease = () => { pressed = false; };
    document.addEventListener('pointerup', onRelease);
    const released = () => pressed && new Promise(done => document.addEventListener('pointerup', () => setTimeout(done), { once: true }));

    /** Runs a change after the ones before it. job returns the text for the status. */
    function enqueue(job) {
        waiting++;
        status.textContent = t('Saving …##now');
        queue = queue.then(async () => {
            let failed = false;
            try {
                const text = await job();
                if (alive) { show(''); status.textContent = text; }
            } catch (e) {
                failed = true;
                if (alive) { show(e.message, true); status.textContent = t('Not saved'); }
                // Perhaps it was changed elsewhere: go on with what is there now.
                try { fees = await api('/api/fees'); } catch { /* still not reachable */ }
            }
            waiting--;
            await released();
            if (alive) draw(failed);
        });
    }

    const find = id => fees.find(f => f.gigId === id);
    const put = async (id, fee) => { fees[fees.indexOf(find(id))] = await api(`/api/fees/${id}`, { method: 'PUT', body: { ...fee, version: find(id).version } }); };
    const removeFee = async id => { fees[fees.indexOf(find(id))] = await api(`/api/fees/${id}?version=${find(id).version}`, { method: 'DELETE' }); };

    function remember(before) {
        undo.push(before);
        if (undo.length > MAX_STEPS) undo.shift();
        redo.length = 0;
    }

    /** Saves changed fields of the fee as it was saved last. patch: fee → fields */
    const save = (id, patch) => enqueue(async () => {
        const before = find(id);
        await put(id, { ...before, ...patch(before) });
        remember(before);
        // With a new day of payment it may belong to another year.
        if (selected === id) year = feeYear(find(id)) || year;
        return t('“{name}” saved', { name: titleOf(before) });
    });

    async function remove(fee) {
        if (!await confirmDelete(t('Remove fee?'), t('The fee of “{name}” and how it was split are removed. The gig stays.', { name: titleOf(fee) }))) { draw(true); return; } // an emptied amount comes back
        enqueue(async () => {
            const before = find(fee.gigId);
            await removeFee(fee.gigId);
            remember(before);
            return t('Fee of “{name}” removed', { name: titleOf(fee) });
        });
    }

    function stepBack(back) {
        if (!editable) return;
        enqueue(async () => {
            const [from, to] = back ? [undo, redo] : [redo, undo];
            const step = from.at(-1);
            if (!step) return '';
            const now = find(step.gigId);
            if (!now) { from.pop(); throw new Error(t('This gig no longer exists.')); }
            if (isEntered(step)) await put(step.gigId, step);
            else if (isEntered(now)) await removeFee(step.gigId);
            from.pop();
            to.push(now);
            year = feeYear(find(step.gigId)) || year;
            personSel.value = '';
            selected = step.gigId;
            return back ? t('Undone: {step}', { step: titleOf(step) }) : t('Redone: {step}', { step: titleOf(step) });
        });
    }

    // ------------------------------------------------------------ table

    const open = id => { selected = id; draw(); if (id && panel.offsetWidth === root.offsetWidth) scrollTo(0, 0); };

    function changeYear(by) {
        const years = feeYears(fees, thisYear);
        year = Math.min(years.at(-1), Math.max(years[0], year + by));
        open(null);
    }

    const played = f => f.date <= today;
    const num = (cents, cls = '') => h('td', { class: `num ${cls}` }, cents == null ? '' : moneyText(cents));
    const gigCells = f => [h('td', { class: 'gig-date' }, formatDate(f.date)),
        h('td', { class: 'fee-gig' }, h('b', {}, titleOf(f)), f.title && f.venue && h('span', { class: 'hint' }, ` ${f.venue}`),
            f.paidOn && h('div', { class: 'hint' }, t('paid on {date}', { date: formatDate(f.paidOn) })), h('div', { class: 'fee-tags' }, tags(f)))];

    function tags(f) {
        const missing = unpaid(f);
        return [
            isCancelled(f) && h('span', { class: 'tag' }, t('cancelled')),
            !isEntered(f) && (played(f) ? h('span', { class: 'tag warn' }, t('fee missing')) : h('span', { class: 'tag' }, t('still to come'))),
            missing.length > 0 && h('span', { class: 'tag warn' }, t('pay missing for {names}', { names: missing.join(', ') })),
            f.left > 0 && h('span', { class: 'tag bad' }, t('{amount} not shared out', { amount: euroText(f.left) })),
            f.lineupChanged && h('span', { class: 'tag warn' }, t('line-up has changed')),
        ];
    }

    function row(f, cells) {
        return h('tr', {
            class: [f.gigId === selected && 'selected', !isEntered(f) && 'fee-open'].filter(Boolean).join(' ') || null, tabindex: 0, 'data-id': f.gigId,
            onclick: () => open(f.gigId), onkeydown: e => { if (e.key === 'Enter') open(f.gigId); },
        }, gigCells(f), [cells].flat(2));
    }

    function drawTable(list, totals, person) {
        const members = membersOf(list);
        const headCells = columns => h('tr', {}, h('th', { 'data-col': 'date' }, t('Date')), h('th', { 'data-col': 'gig' }, t('Gig##button')),
            columns.map(([key, name]) => h('th', { class: 'num', 'data-col': key }, name)));
        const label = h('td', { colspan: 2 }, t('Total {year}', { year }));
        table.classList.toggle('one', !!person);
        if (person) {
            const p = totals.people.find(x => x.name === person);
            thead.replaceChildren(headCells([['share', t('Share')]]));
            tbody.replaceChildren(...list.filter(f => shareOf(f, person) != null).map(f => row(f, num(shareOf(f, person)))));
            tfoot.replaceChildren(h('tr', {}, label, num(p?.amount ?? 0)));
            return;
        }
        const helpers = list.some(f => f.shares.some(s => s.substitute));
        thead.replaceChildren(headCells([['fee', t('Fee')], ['band', t('Band (partnership)')], ...members.map(name => [`member:${name}`, name]), ...(helpers ? [['substitutes', t('Substitutes')]] : [])]));
        tbody.replaceChildren(...list.map(f => row(f, isEntered(f)
            ? [num(f.amount, 'fee-amount'), num(f.band), members.map(name => num(memberPart(f, name))),
                helpers && h('td', { class: 'num' }, f.shares.filter(s => s.substitute).map(s => h('div', {}, h('span', { class: 'hint' }, s.name + ' '), s.amount == null ? '?' : moneyText(s.amount))))]
            : [h('td', { class: 'hint fee-amount num' }, f.agreed), num(null), members.map(() => num(null)), helpers && num(null)])));
        tfoot.replaceChildren(h('tr', {}, label, num(totals.amount), num(totals.band),
            members.map(name => num(list.reduce((sum, f) => sum + (memberPart(f, name) || 0), 0))), helpers && num(list.filter(isEntered).reduce((sum, f) => sum + substitutePay(f), 0))));
    }

    /** What somebody got as a member of the band; the pay as a substitute has its own column. */
    const memberPart = (f, name) => isEntered(f) ? f.shares.find(s => s.name === name && !s.substitute)?.amount ?? null : null;

    function drawPeople(totals, person) {
        people.hidden = !!person || !totals.gigs;
        const line = (name, gigs, amount, attrs = {}) => h('tr', attrs, h('td', {}, name), h('td', { class: 'num' }, gigs), num(amount));
        people.replaceChildren(h('h2', {}, t('Who got how much in {year}', { year })), h('table', { class: 'sb-table' },
            h('thead', {}, h('tr', {}, h('th', {}, t('Name')), h('th', { class: 'num' }, t('Gigs##tool')), h('th', { class: 'num' }, t('Total')))),
            h('tbody', {}, totals.people.map(p => line([p.name, !p.member && h('span', { class: 'hint' }, ` ${t('Substitute')}`)], p.gigs, p.amount, {
                tabindex: 0, title: t('Show the gigs of {name}', { name: p.name }), onclick: () => choose(p.name), onkeydown: e => { if (e.key === 'Enter') choose(p.name); },
            })), line(t('Band (partnership)'), '', totals.band, { class: 'fee-fixed' }), totals.left > 0 && line(t('Not shared out'), '', totals.left, { class: 'fee-fixed' })),
            h('tfoot', {}, line(t('Fees in total'), totals.gigs, totals.amount))));
    }
    const choose = name => { personSel.value = name; selected = null; draw(); scrollTo(0, 0); };

    // ------------------------------------------------------------ one fee

    /** An input that saves when it is left or with Enter. parse returns undefined for what cannot be saved. */
    function bind(input, key, value, parse, apply) {
        input.dataset.key = key;
        input.value = input.dataset.saved = value;
        let sent = null;
        const commit = () => {
            if (drawing || input.value === input.dataset.saved || input.value === sent) return;
            const parsed = input.validity.badInput ? undefined : parse(input.value);
            if (parsed === undefined) {
                input.classList.add('invalid');
                show(t('This is not an amount or date: {text}', { text: input.value }), true);
                return;
            }
            sent = input.value;
            apply(parsed);
        };
        input.addEventListener('input', () => { sent = null; input.classList.remove('invalid'); });
        input.addEventListener('blur', commit);
        if (input.tagName === 'INPUT') input.addEventListener('keydown', e => {
            if (e.key !== 'Enter') return;
            e.preventDefault(); // otherwise the same key would press a button of the popup that commit may open
            commit();
        });
        return input;
    }
    const moneyInput = (key, cents, apply, attrs = {}) => bind(h('input', { type: 'text', inputmode: 'decimal', autocomplete: 'off', maxlength: 20, class: 'fee-input', ...attrs }),
        key, moneyValue(cents), text => { const x = parseMoney(text); return Number.isNaN(x) ? undefined : x; }, apply);

    function shareRow(fee, s, i) {
        const entered = isEntered(fee);
        const change = fields => save(fee.gigId, f => ({ shares: f.shares.map(x => same(x, s) ? { ...x, ...fields } : x) }));
        const box = !s.substitute && h('input', {
            type: 'checkbox', checked: s.included, 'data-key': `in-${i}`, 'aria-label': t('{name} gets a share', { name: s.name }),
            onchange: e => change({ included: e.target.checked, fixed: false, amount: null }),
        });
        const amount = moneyInput(`share-${i}`, s.amount, value => change(s.substitute ? { amount: value } : { included: true, fixed: value != null, amount: value }), {
            'aria-label': t('Share of {name}', { name: s.name }), placeholder: s.substitute ? t('open') : null,
        });
        return h('div', { class: 'fee-share' + (s.included ? '' : ' out') }, h('label', {}, box, h('span', {}, s.name)),
            entered && !s.substitute && s.fixed && [h('span', { class: 'tag' }, t('by hand')), h('button', {
                type: 'button', class: 'icon', 'data-key': `equal-${i}`, title: t('Back to the equal share'), onclick: () => change({ fixed: false, amount: null }),
            }, '↺')], entered && amount);
    }
    const same = (a, b) => a.personId === b.personId && a.substitute === b.substitute && a.name === b.name;

    function form(fee) {
        const entered = isEntered(fee), id = fee.gigId;
        const field = (label, input, cls = '') => h('label', { class: 'sb-f ' + cls }, h('span', {}, label), input);
        const agreed = parseMoney(fee.agreed);
        const group = substitute => fee.shares.map((s, i) => s.substitute === substitute && shareRow(fee, s, i)).filter(Boolean);
        const members = group(false), helpers = group(true);
        return h('fieldset', { disabled: !editable },
            h('section', {}, h('div', { class: 'sb-fields' },
                field(t('Fee in euros'), moneyInput('amount', entered ? fee.amount : null, value => value == null ? remove(fee) : save(id, () => ({ amount: value })))),
                entered && field(t('Of that for the band (partnership)'), moneyInput('band', fee.band || null, value => save(id, () => ({ band: value || 0 })), { placeholder: '0' })),
                entered && field(t('Paid on (if known)'), bind(h('input', { type: 'date', max: '9999-12-31' }), 'paidOn', fee.paidOn, value => value, value => save(id, () => ({ paidOn: value }))))),
            fee.agreed && h('p', { class: 'hint' }, t('Agreed according to the gig: {fee}', { fee: fee.agreed }), ' ',
                !entered && editable && agreed >= 0 && agreed !== null && h('button', { type: 'button', class: 'button small primary', onclick: () => save(id, () => ({ amount: agreed })) }, t('Take over {amount}', { amount: euroText(agreed) }))),
            entered ? h('p', { class: 'hint' }, t('The fee counts for the year it was paid in, without a date for the year of the gig.'))
                : h('p', { class: 'hint' }, t('Enter the fee first. It is then shared equally among those who are ticked.'))),
            fee.lineupChanged && h('section', {}, h('div', { class: 'message fee-lineup' }, t('The line-up of the gig has changed since the fee was split.'),
                editable && h('div', { class: 'setlist-actions' },
                    h('button', { type: 'button', class: 'button small primary', onclick: () => save(id, () => ({ newLineup: true })) }, t('Split again with the new line-up')),
                    h('button', { type: 'button', class: 'button small', onclick: () => save(id, f => ({ lineup: f.lineupNow })) }, t('Keep the split'))))),
            helpers.length > 0 && h('section', {}, h('h3', {}, t('Substitutes')), helpers),
            h('section', {}, h('h3', {}, t('Band##members')), members,
                entered && editable && h('p', { class: 'hint' }, t('What is left after the band and the substitutes is shared equally. An amount typed in stays fixed, the others share the rest.')),
                fee.left > 0 && h('p', { class: 'tag bad' }, t('{amount} not shared out', { amount: euroText(fee.left) }))),
            entered && h('section', {}, field(t('Note'), bind(h('textarea', { rows: 2, maxlength: 1000 }), 'note', fee.note, value => value, value => save(id, () => ({ note: value }))), 'wide')));
    }

    function drawPanel(failed) {
        const fee = find(selected);
        // The form is rebuilt after each change: keep the focus, the scroll position and what is just being typed.
        const active = panel.contains(document.activeElement) ? document.activeElement : null;
        const at = active?.dataset.key, sameFee = panel.dataset.id === String(fee?.gigId), scroll = panel.scrollTop;
        const typed = !failed && active?.dataset.saved !== undefined && active.value !== active.dataset.saved ? active.value : null;
        panel.hidden = !fee;
        body.classList.toggle('with-panel', !!fee);
        panel.dataset.id = fee?.gigId ?? '';
        if (!fee) { panel.replaceChildren(); return; }
        panel.replaceChildren(
            h('div', { class: 'sb-panel-head' }, h('h2', {}, titleOf(fee), ' ', h('span', { class: 'hint' }, formatDate(fee.date))),
                h('button', { type: 'button', class: 'icon', title: t('Close (Esc)'), onclick: () => open(null) }, '×')),
            h('form', { class: 'sb-form', onsubmit: e => e.preventDefault() }, form(fee)),
            h('div', { class: 'gig-actions' }, toolButton('gigs', `#/gigs/${fee.gigId}`, t('Open gig')),
                editable && isEntered(fee) && h('button', { type: 'button', class: 'button danger', onclick: () => remove(fee) }, t('Remove fee …'))));
        panel.scrollTop = sameFee ? scroll : 0;
        const el = sameFee ? at && panel.querySelector(`[data-key="${at}"]`) : !isEntered(fee) && editable && panel.querySelector('[data-key="amount"]');
        if (!el) return;
        if (sameFee && typed !== null) el.value = typed;
        el.focus({ preventScroll: true });
    }

    // ------------------------------------------------------------ all of it

    function draw(failed) {
        drawing = true;
        try { drawAll(failed); } finally { drawing = false; }
    }

    function drawAll(failed) {
        const years = feeYears(fees, thisYear), list = feesOfYear(fees, year), totals = yearTotals(list);
        yearText.textContent = year;
        prevYear.disabled = year <= years[0];
        nextYear.disabled = year >= years.at(-1);
        undoBtn.hidden = redoBtn.hidden = !editable;
        undoBtn.disabled = !undo.length && !waiting;
        redoBtn.disabled = !redo.length;
        const person = totals.people.some(p => p.name === personSel.value) ? personSel.value : '';
        personSel.replaceChildren(h('option', { value: '' }, t('Whole band')), ...totals.people.map(p => h('option', { value: p.name }, p.name)));
        personSel.value = person;
        heading.textContent = [`${TOOLS.fees.name} ${year}`, currentBand()?.name, person].filter(Boolean).join(' – ');
        const missing = list.filter(f => !isEntered(f) && played(f)).length;
        note.textContent = !list.length ? t('No gigs in {year}.', { year })
            : missing ? tn(missing, 'The fee of {n} gig is still missing. The totals only include the fees entered.', 'The fees of {n} gigs are still missing. The totals only include the fees entered.') : '';
        note.hidden = !note.textContent;
        table.hidden = !list.length;
        const zero = list.filter(isUnpaidGig).length;
        printZeroBox.hidden = !zero;
        printZeroText.textContent = tn(zero, 'Print the gig with a fee of 0', 'Print the {n} gigs with a fee of 0');
        csvBtn.disabled = printBtn.disabled = !totals.gigs;
        const focused = tbody.contains(document.activeElement) && document.activeElement.closest('tr')?.dataset.id;
        drawTable(list, totals, person);
        if (focused) tbody.querySelector(`tr[data-id="${focused}"]`)?.focus({ preventScroll: true });
        drawPeople(totals, person);
        drawPanel(failed);
        widths.apply(); // after the panel, which changes the room for the table
    }

    // On paper the gigs with a fee of 0 are left out, also from the number of gigs. The open form is not touched.
    function onPrint(e) {
        const all = feesOfYear(fees, year);
        if (printZero.checked || !all.some(isUnpaidGig)) return;
        const list = e.type === 'beforeprint' ? all.filter(f => !isUnpaidGig(f)) : all, totals = yearTotals(list);
        drawTable(list, totals, personSel.value);
        drawPeople(totals, personSel.value);
        widths.apply();
    }
    addEventListener('beforeprint', onPrint);
    addEventListener('afterprint', onPrint);

    function download() {
        const list = feesOfYear(fees, year).filter(isEntered), totals = yearTotals(list), person = personSel.value;
        const columns = person ? [[t('Share'), f => shareOf(f, person), totals.people.find(p => p.name === person).amount]]
            : [[t('Fee'), f => f.amount, totals.amount], [t('Band (partnership)'), f => f.band, totals.band],
                ...totals.people.map(p => [p.name, f => shareOf(f, p.name), p.amount]), ...(totals.left ? [[t('Not shared out'), f => f.left, totals.left]] : [])];
        const rows = [[t('Date'), t('Gig##button'), t('Venue'), t('Paid on'), ...columns.map(c => c[0]), ...(person ? [] : [t('Note')])],
            ...list.filter(f => !person || shareOf(f, person) != null).map(f => [formatDate(f.date), titleOf(f), f.venue, formatDate(f.paidOn), ...columns.map(c => c[1](f)), ...(person ? [] : [f.note])]),
            [t('Total {year}', { year }), '', '', '', ...columns.map(c => c[2])]];
        const url = URL.createObjectURL(new Blob([toCsv(rows)], { type: 'text/csv;charset=utf-8' }));
        h('a', { href: url, download: `${[TOOLS.fees.name, year, person].filter(Boolean).join(' ').replace(/[\\/:*?"<>|]/g, '-')}.csv` }).click();
        setTimeout(() => URL.revokeObjectURL(url), 10000);
    }

    function onKey(e) {
        const key = e.key?.toLowerCase();
        if (key === 'escape' && selected && !document.querySelector('dialog[open]')) {
            document.activeElement?.blur(); // saves what is being typed
            open(null);
            return;
        }
        if (!(e.ctrlKey || e.metaKey) || e.altKey || (key !== 'z' && key !== 'y')) return;
        const el = e.target; // while typing, the browser takes back the typing
        if (el.matches?.('input, textarea') && el.dataset.saved !== undefined && el.value !== el.dataset.saved) return;
        e.preventDefault();
        stepBack(!(key === 'y' || e.shiftKey));
    }
    document.addEventListener('keydown', onKey);

    (async () => {
        try {
            const [me, list] = await Promise.all([api('/api/me'), api('/api/fees')]);
            if (!alive) return;
            editable = me.identity.roles.some(r => r === 'admin' || r === 'setlist');
            fees = list;
            draw();
        } catch (e) { if (alive) show(e.message, true); }
    })();
    return () => { alive = false; resize.disconnect(); removeEventListener('beforeprint', onPrint); removeEventListener('afterprint', onPrint); document.removeEventListener('keydown', onKey); document.removeEventListener('pointerup', onRelease); };
}
