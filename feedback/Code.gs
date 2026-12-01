// Feedback box for remote-cli-harness. The web app shows Index.html and
// appends each submission to a "Feedback" sheet in the spreadsheet this
// script is bound to. Deploy steps are in README.md.

const MESSAGE_LIMIT = 2000;
const CONTACT_LIMIT = 100;
const SENT = 'Sent. Thanks for the feedback.';

function doGet() {
  return render('');
}

function doPost(e) {
  const p = (e && e.parameter) || {};
  const message = String(p.message || '').trim();
  const contact = String(p.contact || '').trim().slice(0, CONTACT_LIMIT);
  let status = SENT;
  // Honeypot: bots fill every field. Drop the row and answer like a success.
  if (p.referral_code) {
    return render(status);
  }
  if (!message || message.length > MESSAGE_LIMIT) {
    status = 'Nothing was sent. Enter a message of up to ' + MESSAGE_LIMIT + ' characters.';
  } else {
    // ponytail: no rate limit. If spam rows pile up, count posts per minute
    // in ScriptProperties under LockService and refuse the excess.
    feedbackSheet().appendRow([new Date(), asText(contact), asText(message)]);
  }
  return render(status);
}

function render(status) {
  const page = HtmlService.createTemplateFromFile('Index');
  page.status = status;
  return page.evaluate()
    .setTitle('remote-cli-harness feedback')
    .addMetaTag('viewport', 'width=device-width, initial-scale=1');
}

function feedbackSheet() {
  const book = SpreadsheetApp.getActiveSpreadsheet();
  const sheet = book.getSheetByName('Feedback') || book.insertSheet('Feedback');
  if (sheet.getLastRow() === 0) {
    sheet.appendRow(['Timestamp', 'Contact', 'Message']);
  }
  return sheet;
}

// Sheets runs a cell that starts with one of these characters as a formula.
// "@" is left alone because Telegram handles start with it.
function asText(value) {
  return /^[=+\-]/.test(value) ? "'" + value : value;
}
