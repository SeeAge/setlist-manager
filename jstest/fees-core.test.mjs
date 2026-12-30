import './setup-de.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';

const { feeYears, feesOfYear, isUnpaidGig, membersOf, moneyValue, parseMoney, shareOf, toCsv, unpaid, yearTotals } = await import('../ui/js/fees-core.js');

const share = (name, amount, extra = {}) => ({ personId: 1, name, substitute: false, included: amount != null, fixed: false, amount, ...extra });
const fee = extra => ({ gigId: 1, version: 1, date: '2026-05-01', paidOn: '', amount: 0, band: 0, left: 0, shares: [], ...extra });

test('amounts as people write them', () => {
    for (const [text, cents] of [['1200', 120000], ['1.200 €', 120000], ['1,200', 120000], ['1.200,50', 120050], ['1,200.5', 120050], ['99,5', 9950], ['€ 0', 0],
        ['1 200 EUR', 120000], ['1.234.567,89', 123456789], ['800,-', 80000]]) assert.equal(parseMoney(text), cents, text);
    assert.equal(parseMoney(' '), null);
    for (const text of ['800 + drinks', '-5', '1.2.3', '12.34.567', '1,234,56', '10%', '1,2345']) assert.ok(Number.isNaN(parseMoney(text)), text);
    for (const cents of [0, 5, 14286, 120000, 100000050]) assert.equal(parseMoney(moneyValue(cents)), cents);
});

test('a fee counts for the year it was paid in', () => {
    const fees = [fee(), fee({ date: '2026-12-31', paidOn: '2027-01-08' }), fee({ date: '2024-01-01' })];
    assert.deepEqual(feeYears(fees, 2025), [2024, 2025, 2026, 2027]);
    assert.deepEqual(feesOfYear(fees, 2026), [fees[0]]);
    assert.deepEqual(feesOfYear(fees, 2027), [fees[1]]);
});

test('a gig played for nothing is not one whose fee is missing', () => {
    assert.deepEqual([fee(), fee({ version: 0 }), fee({ amount: 100 })].map(isUnpaidGig), [true, false, false]);
});

const year = [
    fee({ amount: 100000, band: 10000, shares: [share('Mia', 37500), share('Ben', 37500), share('Tim', 15000, { substitute: true }), share('Lena', null)] }),
    fee({ amount: 50000, left: 10000, shares: [share('Mia', 40000), share('Tim', null, { substitute: true, included: true })] }),
    fee({ version: 0, shares: [share('Lena', null, { included: true })] }),
];

test('the members have a column before the first fee is entered', () => {
    assert.deepEqual(membersOf(year), ['Ben', 'Lena', 'Mia']);
    assert.deepEqual(membersOf(year.slice(0, 2)), ['Ben', 'Mia']);
});

test('totals of the year', () => {
    const totals = yearTotals(year);
    assert.deepEqual(totals, { gigs: 2, amount: 150000, band: 10000, left: 10000, people: [
        { name: 'Ben', member: true, gigs: 1, amount: 37500 }, { name: 'Mia', member: true, gigs: 2, amount: 77500 }, { name: 'Tim', member: false, gigs: 1, amount: 15000 },
    ] });
    assert.equal(totals.people.reduce((sum, p) => sum + p.amount, totals.band + totals.left), totals.amount);
    assert.deepEqual(year.map(f => shareOf(f, 'Lena')), [null, null, null]);
    assert.deepEqual(year.map(unpaid), [[], ['Tim'], []]);
});

test('CSV: numbers in the language, no formulas', () => {
    assert.equal(toCsv([['Gig', 'Fee'], ['a;"b"', 120050], ['=1+1', 0]]), '\ufeffGig;Fee\r\n"a;""b""";1200,50\r\n\'=1+1;0\r\n');
});
