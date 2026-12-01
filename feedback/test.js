// Run: node test.js  (no Google account needed)
const fs = require('fs');
const vm = require('vm');
const assert = require('assert/strict');

const rows = [];
const sheet = { getLastRow: () => rows.length, appendRow: row => rows.push(row) };
let shownStatus;
const page = () => ({
  status: '',
  evaluate() { shownStatus = this.status; return this; },
  setTitle() { return this; },
  addMetaTag() { return this; },
});
const app = {
  HtmlService: { createTemplateFromFile: page },
  SpreadsheetApp: { getActiveSpreadsheet: () => ({ getSheetByName: () => null, insertSheet: () => sheet }) },
};
vm.createContext(app);
vm.runInContext(fs.readFileSync(`${__dirname}/Code.gs`, 'utf8'), app);
const post = params => app.doPost({ parameter: params });
const SENT = 'Sent. Thanks for the feedback.';

app.doGet();
assert.equal(shownStatus, '', 'first visit shows no status');

post({ message: '  /attach drops after a minute  ', contact: '@somebody' });
assert.equal(rows.length, 2, 'header plus one row');
assert.equal(Object.prototype.toString.call(rows[1][0]), '[object Date]');
assert.equal(rows[1][1], '@somebody');
assert.equal(rows[1][2], '/attach drops after a minute', 'message is trimmed');
assert.equal(shownStatus, SENT);

post({ message: 'buy now', referral_code: 'http://spam.example' });
assert.equal(rows.length, 2, 'honeypot drops the row');
assert.equal(shownStatus, SENT, 'honeypot looks like success');

for (const params of [{}, { message: '   ' }, { message: 'x'.repeat(2001) }]) {
  post(params);
  assert.notEqual(shownStatus, SENT, `${JSON.stringify(params).slice(0, 30)} reports an error`);
}
assert.equal(rows.length, 2, 'invalid posts add no row');
app.doPost();
assert.equal(rows.length, 2, 'missing event adds no row');

post({ message: 'ok', contact: 'c'.repeat(150) });
assert.equal(rows.at(-1)[1].length, 100, 'contact is cut at 100 characters');

for (const cell of ['=IMPORTXML("http://evil.example")', '+1|calc', '-2+3']) {
  post({ message: cell });
  assert.equal(rows.at(-1)[2], `'${cell}`, `${JSON.stringify(cell)} is stored as text`);
}
for (const cell of ['@somebody', 'plain text stays 1+1']) {
  post({ message: cell, contact: cell });
  assert.equal(rows.at(-1)[2], cell);
  assert.equal(rows.at(-1)[1], cell);
}

const html = fs.readFileSync(`${__dirname}/Index.html`, 'utf8');
for (const name of ['message', 'contact', 'referral_code']) {
  assert.match(html, new RegExp(`name="${name}"`), `Index.html posts ${name}`);
}
console.log('ok');
