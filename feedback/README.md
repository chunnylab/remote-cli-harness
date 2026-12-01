# remote-cli-harness feedback box

A feedback form for [remote-cli-harness](https://github.com/chunnylab/remote-cli-harness). The page is an Apps Script web app, and each submission lands as a row in a Google Sheet. There is no server to run, and the form, the script, and the data stay in one Google account.

## Deploy

About 5 minutes, all in the browser.

1. Create a Google Sheet at [sheets.new](https://sheets.new) and name it `remote-cli-harness feedback`.
2. Open **Extensions > Apps Script**.
3. Replace the contents of `Code.gs` with the [`Code.gs`](Code.gs) file from this folder.
4. Next to **Files**, click **+ > HTML**, name the file `Index`, and replace its contents with [`Index.html`](Index.html).
5. Click **Deploy > New deployment**, then the gear icon, then **Web app**. Set **Execute as** to **Me** and **Who has access** to **Anyone**. Click **Deploy**.
6. Google asks you to authorize the script to edit spreadsheets. Approve it.
7. Copy the **Web app URL**. It ends in `/exec`.

If **Anyone** is missing from the access list, the account is managed by a Google Workspace admin. Use **Anyone with Google account** instead, and visitors will have to sign in.

Check the result: open the URL in a private window, send one message, and look for a new row on the `Feedback` sheet.

Link the URL from the project README, for example as a line that says `Questions or bug reports: <URL>`. GitHub Issues stay open for anyone who prefers them.

## Use the sheet

Each row holds a timestamp, an optional contact, and the message. The first post creates the `Feedback` sheet with its header row.

## Change the form or the script

Edits reach the public URL only after a new version: **Deploy > Manage deployments**, pencil icon, **Version > New version**, **Deploy**.

## Limits

The script drops posts that fill a hidden field, caps the message at 2000 characters, and stores cells that start with `=`, `+`, or `-` as text so Sheets does not run them as formulas. It has no rate limit, so anyone with the URL can add rows. Delete spam rows in the sheet.

## Test the script logic

```bash
node test.js
```

The check stands in for the Apps Script services and runs `doGet` and `doPost` in Node. It does not cover the live deployment, so send one real submission after step 7.
