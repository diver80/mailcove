# Provider checklist (manual, before a release)

The Docker integration tests (`scripts/integration-test.sh`, CI workflow *Integration*) cover the engine against GreenMail, Dovecot and Radicale. Real providers add OAuth, quotas, throttling, server-side filters and their own folder names, so run this list by hand before a release that touches accounts, sync, sending, calendars, contacts or crypto.

Use **dedicated test accounts only** – never a personal mailbox. Run with a separate profile (for example a fresh user account on the machine, or `XDG_CONFIG_HOME`/`XDG_DATA_HOME` pointing to a temp folder on Linux) so the real `config.json` and database stay untouched. Never paste passwords, tokens or app passwords into issues, logs or chat; *Copy diagnostics* scrubs them, raw logs may not.

## Per mail provider

| Provider | Setup to test |
|---|---|
| Gmail | App password (IMAP/SMTP preset) **and** Google OAuth (XOAUTH2) |
| Outlook.com / Microsoft 365 | Microsoft OAuth (XOAUTH2), personal and work/school account if available |
| iCloud | App-specific password, STARTTLS SMTP (587) |
| Proton Mail Bridge | Local Bridge, self-signed certificate: pin the fingerprint in the account dialog |
| Fastmail (optional) | App password |

For each provider:

1. **Add account** via the preset (or auto-detect). Connection test shows IMAP and SMTP OK; no read-only surprise: adding the *first* account switches read-only off, a further one does not.
2. **First sync:** folder list complete, Sent/Drafts/Trash/Junk/Archive have the right icons (Gmail: `[Gmail]/…`, Outlook: *Sent Items*/*Deleted Items*). Message counts in INBOX match the web mail roughly; umlauts/emoji in subjects and bodies render correctly.
3. **Send** a mail to another test account: arrives once, appears once in Sent (Gmail stores Sent itself – check there is no duplicate). Send with an attachment and a reply (threading in the recipient's web mail).
4. **Flags:** read/unread and star in MailCove show up in the web mail and vice versa (after the next sync or instantly with IDLE).
5. **Move / delete:** move to a folder, trash, delete from trash, *Empty trash*. Check the web mail. Gmail: trash ≠ archive (*All Mail*).
6. **New mail notification:** with MailCove open and idle for a few minutes, send a mail from outside → it appears within seconds and a notification shows (desktop and Android). Repeat after the machine slept / the phone was in Doze.
7. **Offline:** disconnect the network, send a mail → it lands in the Outbox; reconnect → it goes out exactly once.
8. **Read-only:** switch *Settings → read-only* on. Read, star, move, delete, send, save draft, empty trash, folder create/rename/delete are refused; nothing changes in the web mail. Switch it off again.
9. **Old mail:** open a mail older than the limit in *Settings → General → Storage* that has an attachment and an embedded picture: both load from the server, also in a forward. Offline, opening the attachment says that it is on the mail server only.
10. **Crypto (one provider is enough):** S/MIME and OpenPGP signed and signed+encrypted mail to a second test account: verifies (valid badge), decrypts, attachments intact.

## Calendar and contacts

| Server | Calendar | Contacts |
|---|---|---|
| Nextcloud | CalDAV (`https://…/remote.php/dav`) | CardDAV |
| iCloud | CalDAV (`https://caldav.icloud.com`, app password) | CardDAV (`https://contacts.icloud.com`) |
| Google | Google Calendar (OAuth) | Google Contacts (OAuth) |
| Microsoft 365, Outlook.com | Microsoft Graph (OAuth, own app registration) | – |

For each:

1. **Add** the account with the base URL (discovery must find the calendar/address book).
2. **Events:** create, edit (title, time, location), delete; a weekly series, then delete one occurrence and then the series. Check each step in the provider's web UI, and an edit made in the web UI arrives in MailCove after a sync.
3. **Invitation:** invite another test account from a CalDAV/Google calendar → the invitation mail arrives with an invite card; accept it in MailCove → the organizer's event shows *accepted* (MailCove and web UI). Decline from the attendee side once.
4. **Contacts:** create and edit a contact (phone, company); delete one. Edit a contact **offline**, reconnect → the change reaches the server and is not overwritten by the server copy.
5. **Read-only:** RSVP, invite/ICS import into a remote calendar and CardDAV changes are refused.

For Microsoft also: a series with a moved and a deleted occurrence shows the same days as Outlook, an all-day event keeps its day, and a new event with *Add a Teams link* gets one.

## Record the result

Note provider, MailCove version, platform and pass/fail per step in the release issue or PR. File a bug (with *Copy diagnostics*, never raw logs with credentials) for every failure.
