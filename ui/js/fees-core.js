// Rules of the fees page without the DOM (tested in jstest/fees-core.test.mjs). Amounts are in cents.
import { locale } from './i18n.js';

/**
 * Amount typed in, in cents: "1200", "1.200 €", "1,200.50", "99,5"; '' = null, anything else = NaN. One or two digits
 * after the last separator are cents, three belong to the thousands, so both ways of writing work in every language.
 */
export function parseMoney(text) {
    const s = String(text).replace(/€|EUR/gi, '').replace(/[\s\u00a0\u202f'’]/g, '').replace(/,[-–]+$/, '');
    if (!s) return null;
    const m = s.match(/^(\d+|\d{1,3}(?:([.,])\d{3})(?:\2\d{3})*)(?:([.,])(\d{1,2}))?$/);
    if (!m || (m[2] && m[2] === m[3])) return NaN;
    return Number(m[1].replace(/[.,]/g, '')) * 100 + Number((m[4] || '').padEnd(2, '0'));
}

const number = (cents, options) => (cents / 100).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2, ...options });
export const moneyText = cents => number(cents);
export const euroText = cents => number(cents, { style: 'currency', currency: 'EUR' });
/** For an input: without separators between the thousands. */
export const moneyValue = cents => cents == null ? '' : number(cents, { useGrouping: false, minimumFractionDigits: cents % 100 ? 2 : 0 });

/** Year a fee counts for: when it was paid, otherwise when the gig was. 0 = open. */
export const feeYear = fee => Number((fee.paidOn || fee.date).slice(0, 4));
export const feeYears = (fees, thisYear) => [...new Set([thisYear, ...fees.map(feeYear).filter(Boolean)])].sort((a, b) => a - b);
export const feesOfYear = (fees, year) => fees.filter(f => feeYear(f) === year);
export const isEntered = fee => fee.version > 0;

/** Played for nothing: a fee of 0 is entered. A gig whose fee is still missing is not one of them. */
export const isUnpaidGig = fee => isEntered(fee) && fee.amount === 0;

/** Substitutes who were there but whose pay is not entered yet. */
export const unpaid = fee => isEntered(fee) ? fee.shares.filter(s => s.substitute && s.amount == null).map(s => s.name) : [];
export const substitutePay = fee => fee.shares.reduce((sum, s) => sum + (s.substitute ? s.amount || 0 : 0), 0);
/** What a person gets for a gig, null = nothing. */
export function shareOf(fee, name) {
    const own = isEntered(fee) ? fee.shares.filter(s => s.name === name && s.amount != null) : [];
    return own.length ? own.reduce((sum, s) => sum + s.amount, 0) : null;
}

/** Members of the band with a part in one of the gigs; as long as a fee is not entered, everybody who was there. */
export const membersOf = fees => [...new Set(fees.flatMap(f => f.shares.filter(s => s.included && !s.substitute).map(s => s.name)))].sort((a, b) => a.localeCompare(b));

/**
 * The year in numbers, only from the fees entered: { gigs, amount, band, left, people: [{ name, member, gigs, amount }] }.
 * member: had a part as a member of the band at least once. Members first, each by name.
 */
export function yearTotals(fees) {
    const total = { gigs: 0, amount: 0, band: 0, left: 0 }, people = new Map();
    for (const f of fees.filter(isEntered)) {
        total.gigs++;
        for (const key of ['amount', 'band', 'left']) total[key] += f[key];
        for (const name of new Set(f.shares.filter(s => s.amount != null).map(s => s.name))) {
            const p = people.get(name) || { name, member: false, gigs: 0, amount: 0 };
            p.gigs++;
            p.amount += shareOf(f, name);
            p.member ||= f.shares.some(s => s.name === name && !s.substitute && s.amount != null);
            people.set(name, p);
        }
    }
    return { ...total, people: [...people.values()].sort((a, b) => b.member - a.member || a.name.localeCompare(b.name)) };
}

/** Rows as CSV for a spreadsheet, which expects a semicolon where the comma separates the cents. Numbers are cents. */
export function toCsv(rows) {
    const comma = moneyValue(150).includes(',');
    const cell = value => {
        if (typeof value === 'number') return moneyValue(value);
        // A text must not be taken for a formula.
        const text = String(value ?? '').replace(/^[=+\-@\t]/, "'$&");
        return /[";,\n\r]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text;
    };
    return '\ufeff' + rows.map(row => row.map(cell).join(comma ? ';' : ',')).join('\r\n') + '\r\n';
}
