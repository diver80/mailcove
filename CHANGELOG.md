# Changelog

## 0.11.8 (2027-01-02)

### Reading mail
- **Original layout in one click:** a button in the mail toolbar (next to ⋯, on the phone at the top) and the key `W` switch between the formatted view and the mail's original layout. The formatted view stays the default.
- **Linked pictures show as pictures:** newsletters used to show only a description or `[image]` for them. They now appear in the size the mail asks for, and a click opens the link. Remote pictures still load only after you allow them.
- A mail made only of linked pictures now offers *Show Images*.
- A signature or quoted reply could show a picture of the mail opened before when both had the same name. Fixed.

### Under the hood
- mygo 1.0.0-beta.20: WebP pictures in their proper colors, stricter limits for pictures, and many fixes for Windows, Linux and Android.

## 0.11.7 (2027-01-01)

### Windows
- **A proper installer:** `mailcove-setup-…` installs MailCove for your user account without administrator rights, with a Start menu entry and without a console window. Uninstalling also removes MailCove from the list of mail apps. The installer is not code-signed, so Windows may ask before the first start. The plain `.exe` files remain available.

### Sync
- A connection that breaks in the middle of a message could make MailCove read the same data twice at once and, in the worst case, crash. It now drops the connection and continues with the next sync.

## 0.11.6 (2026-12-31)

### Android and narrow windows
- **MailCove opens with your mail:** the app starts in *Focus* instead of the list of accounts. Views, folders, AI and tools are in a drawer behind ☰ at the top left, which marks the current view.
- **Back leads to Focus:** from any folder, calendar or contacts, back goes to *Focus*, and only from there out of the app. An open search is closed first.
- Offline, sync-error, outbox and update hints now show above the mails. An empty list can be pulled down to refresh, and an empty *Focus* offers the recent mail.

## 0.11.5 (2026-12-31)

### Email links from the browser
- **MailCove as the default mail app:** Settings → *General* → *Default mail app* shows which app opens email addresses you click in Chrome, Safari, Firefox and other apps, and makes it MailCove with one click (macOS, Linux). On Windows MailCove registers as a mail app and opens the Windows settings, where you confirm it. MailCove never changes this by itself.
- **Android:** MailCove is offered when you tap an email address in another app, and takes over recipients, subject and text.
- An address with a plus sign (`name+shop@example.org`) in the `to`, `cc` or `bcc` part of such a link keeps it.

## 0.11.4 (2026-12-29)

### Encryption
- **A renewed S/MIME certificate no longer replaces the old key:** importing a new `.p12`/`.pfx` for an address deleted the private key of the one before, and mail encrypted for it could not be opened any more. MailCove now keeps earlier certificates for reading and signs with the valid one issued last. If you lost an old key this way, import its `.p12` file again. Settings → *Accounts* → *S/MIME & PGP* lists all of them and deletes them one by one. A certificate that is not valid yet takes over on its first day, and the copy of an encrypted mail for yourself always uses the current one.
- **The same for OpenPGP:** importing or generating a key for an address no longer deletes the earlier secret key, and expired keys keep opening the mail encrypted to them. A key that was already replaced can only be brought back from its file; a key generated in MailCove has none.
- If your certificate authority issues one certificate for signing and another one for encryption, MailCove uses each for its purpose.
- On macOS, a certificate or key that the keychain does not release for deletion stays listed instead of being reported as removed.
- Pairing with another device no longer accepts S/MIME and OpenPGP keys. MailCove never sends any, so they could only come from a manipulated transfer.

### Android
- **Contacts and calendars of the device are easier to switch on:** the contacts view now has a button for them, and the settings page is called *Calendar & Contacts*. Once Android had been told not to allow the access it no longer asked, and *Enable* led nowhere. MailCove now opens the right page in Android's settings and continues by itself when you come back.

## 0.11.3 (2026-12-28)

### Storage
- **Attachments of older emails** ([#65](https://github.com/diver80/mailcove/issues/65)), after a review of the storage limit of 0.11.2:
  - Choosing a shorter time in Settings → *General* → *Storage* asks first, as it removes attachments from the device. The setting now says how large the database is and, when it cannot shrink for lack of free disk space, how much is needed.
  - When an attachment, a picture or the source of an older email cannot be fetched, MailCove says that it is on the mail server only and why it could not be loaded, instead of a technical error. Forwarding such an email without a connection no longer fails with a misleading message.
  - A forward, or a draft you continue, opens with its embedded pictures already in the editor, also in Markdown mode, and is not sent or saved without them. A forward no longer pops up when you went on to another email meanwhile.
  - The database does not shrink while an email, an invitation or a reply to one is being sent, which could leave a delivered email marked as "outcome unknown". Its space is given back more reliably while the MCP server runs, and with the temporary files on another volume less free space is needed.
  - A fetched original is checked to be the same email (Message-ID), and an authentication result of an earlier copy no longer survives.

### Android
- The switch for the device's calendars and contacts says that they can reach the configured AI through the assistant, like other events and contacts, and that events of an account that is also connected directly show twice. When the permission is taken back in Android's settings, the copied entries are removed.

## 0.11.2 (2026-12-28)

### Storage
- **Much smaller database** ([#61](https://github.com/diver80/mailcove/issues/61)): MailCove keeps the complete original of a mail, with its attachments, for 90 days instead of forever. Older mails keep their text for reading and searching, and their attachments and pictures are fetched from the mail server again when needed, so those need a connection. Encrypted, signed and starred mails stay complete. Settings → *General* → *Storage* offers 30 days, 90 days, 1 year or everything. The database file shrinks once, at a quiet moment and only with enough free disk space.

## 0.11.1 (2026-12-28)

### Android
- **Calendars and contacts of the phone** ([#56](https://github.com/diver80/mailcove/pull/56)): MailCove can show the calendars and contacts already on the device (Google, Exchange, DAVx⁵ and others) without signing in again. Read-only, off by default, each with its own switch and Android permission in the settings; switching it off removes the copied entries from MailCove. Events cover the last month and the next year. An account that is also connected to MailCove directly shows its events twice; hide one of the two calendars then.

### Fixes & maintenance
- **Folder names in the sidebar** use its full width and are no longer cut off early ([#58](https://github.com/diver80/mailcove/pull/58)).
- Built with Go 1.27.5 ([#58](https://github.com/diver80/mailcove/pull/58)).

### Website & README
- Captioned walkthroughs in English and German ([#57](https://github.com/diver80/mailcove/pull/57)), and a new tour video and screenshots for 0.11 ([#59](https://github.com/diver80/mailcove/pull/59)).

## 0.11.0 (2026-12-27)

### Reading
- **Optional HTML view** ([#7](https://github.com/diver80/mailcove/issues/7)): *View: HTML (original)* next to Formatted, Text and Source shows a mail in its own layout. It runs in a locked-down web view: no scripts, no direct network access (remote images are fetched by MailCove only when allowed, tracking pixels stay blocked), and links open only when clicked.
- **Sign-in codes and links** ([#8](https://github.com/diver80/mailcove/issues/8)): a one-time code in a new mail shows a banner with *Copy code*, clicking its notification copies it, and the open mail offers it too. *Open link* appears only when the sender is authenticated (DMARC, aligned DKIM or a trusted signature) and the link leads to the sender's own domain. Found on the device, never in encrypted mail; the notification shows neither code nor subject.
- **Hidden from AI and agents:** mails with a one-time code, a sign-in link or a password reset reach AI backends, the assistant and MCP only as sender and date, and their searches do not find them, so nobody who steers an agent can sign in with them. "Open in…" does not hand them to Claude or Antigravity either; copying and sharing still work.
- **Warning before misleading links** ([#24](https://github.com/diver80/mailcove/issues/24)): when a link's text names one site and the link leads to another, MailCove asks first and shows both. It also names the site a click tracker passes on to, when the address says so. The check is local and covers Formatted, Text and HTML view and the web preview.
- **Links without tracking parameters** ([#25](https://github.com/diver80/mailcove/issues/25)): `utm_*`, `fbclid` and other well-known campaign and click IDs are left out when a link of a mail is opened or copied. Sign-in, unsubscribe, invitation and signed links stay byte for byte as they are. Can be switched off in Settings → Web & Images.
- **Sender authentication now works from the mail itself:** the receiving server's `Authentication-Results` is read when it is certainly the server's own (above the first `Received`, or Google's on Gmail accounts). Automatic web previews, which need an authenticated sender, use it too.
- **Archive used codes** ([#27](https://github.com/diver80/mailcove/issues/27)): Settings → *General* → *Reading* can archive a sign-in code mail 10 minutes after you copied its code. Off by default; starred and snoozed mails and those you replied to stay, and Activity offers Undo.
- **Message inspector** ([#10](https://github.com/diver80/mailcove/issues/10)): the source view has four tabs. *Source* as before, now with *Save as .eml*; *Parts* lists the MIME parts with type, size and encoding, to view (HTML as text) or save, never to open; *Authentication* explains what your own mail server found out with SPF, DKIM and DMARC; *Delivery path* shows every server with its delay, what it found out about the one before and what that one called itself, and marks entries that anyone could have made up. Nothing is fetched from the network but the mail itself.

- **Find in the open email** ([#13](https://github.com/diver80/mailcove/issues/13)): `⌘F` / `Ctrl+F` finds text in the open mail, its quoted history and the unfolded mails of its conversation, with the number of matches; `↩` and `⇧↩` step through them. The mail list and its search stay as they are; `/` and `⌘⇧F` still search all mail, and `⌘F` does when no mail is open. On the phone it is in the ⋯ sheet.
- **Mute conversation** ([#13](https://github.com/diver80/mailcove/issues/13), `m`): new replies stay in the inbox, but out of Focus, notifications and the counts of Focus, tray and dock. Starred mails still show in Focus. Muting is kept on this device.
- **Block sender** ([#13](https://github.com/diver80/mailcove/issues/13)): moves new mails of a sender to the trash with the filter rule *Blocked senders*, which Settings → rules shows like any other. Both can be undone.

### Keyboard
- **Choose your shortcuts** ([#9](https://github.com/diver80/mailcove/issues/9)): Settings → *Keyboard* offers presets for people coming from Gmail, Superhuman or Thunderbird, and every action can get a key of its own. A key that is taken or reserved is refused with the reason; one click takes it over. Help, tooltips and the Command Palette always show the keys that are in use. New actions without a key in the MailCove preset: mark as read, mark as unread, and back to the list.

### Notifications
- **Notification actions** ([#52](https://github.com/diver80/mailcove/pull/52)): mail notifications offer *Mark as read*, *Archive* and *Delete* buttons right on the notification, and sign-in code notifications offer *Copy code*, *Mark as read* and *Delete*. Every action runs in the background without opening the main window.
- **Quiet hours** ([#26](https://github.com/diver80/mailcove/issues/26)): Settings → *General* → *Notifications* sets a daily time and weekdays without new-mail notifications, optionally not for every account. Afterwards one notification sums up what is still unread (on the desktop only while MailCove keeps running). Sync, the unread badge and event reminders carry on. Off by default.

### Search
- **Letters like ø, ł, đ, ß and æ** ([#17](https://github.com/diver80/mailcove/issues/17)): "Lodz" finds "Łódź", "Strasse" finds "Straße", and Vietnamese works without its marks. The search index is rebuilt once at the first start; 50,000 mails take a phone about 20 seconds.
- **Faster lists and searches:** folders and searches load a page without counting all matches first.

### Calendar & times
- **Type the time** ([#11](https://github.com/diver80/mailcove/issues/11)): *Snooze* and *Send later* have *Another time…*, which understands "fri 3pm", "morgen 8:30" or "in 2 hours", and the title of a new event offers the day, time and repetition typed into it ("Coffee with Ali tomorrow at 3", "Standup jeden Montag 9:30"). English and German, read on the device without AI.
- **Microsoft 365 and Outlook.com calendars** ([#11](https://github.com/diver80/mailcove/issues/11)): Settings → *Accounts* → *Calendar* syncs them both ways, with your own app registration: events, series, answers to invitations and Teams links. Microsoft tells the attendees of a meeting about every change itself, so MailCove asks before it makes one.
- **Editing a series:** saving a later occurrence no longer moves the start of the whole series there, rules like "every second Monday and Wednesday" survive an edit, and in local and CalDAV calendars deleted occurrences stay deleted when the time changes.

### Accounts & devices
- **Colors per account** ([#6](https://github.com/diver80/mailcove/issues/6)) in the unified lists, the sidebar and Compose, and **Quiet Inbox**: an account that still syncs but sends no notifications and does not count in the badge.
- **Mail actions work offline** ([#3](https://github.com/diver80/mailcove/issues/3)): reading, starring, archiving, moving and trashing show at once and reach the mail server in the background, or as soon as there is a connection again, also after a restart. If the server refuses one, MailCove takes it back and says so. Deleting for good, *Mark all as read* and the first archiving on an account without an archive folder still need a connection.
- **Faster on remote mail servers** ([#3](https://github.com/diver80/mailcove/issues/3)): archiving, starring, deleting and opening mails reuse the connection of the action before instead of signing in again each time. A connection closes after a minute without use.
- **Encrypted backup file** ([#14](https://github.com/diver80/mailcove/issues/14)): Settings → *Devices & MCP* writes accounts, settings, filter rules, signatures, templates and, unless you say no, passwords and API keys into one file, encrypted with your passphrase (Argon2id, AES-256-GCM). Importing it on another device adds only what is missing there; importing it twice changes nothing. Emails, S/MIME and PGP keys, the Google Calendar sign-in, triage jobs and scan settings are not in it.
- **Removing an account** also deletes its OAuth sign-in (Gmail, Microsoft 365) from the system keychain.

### Sending
- **Undo send survives everything** ([#15](https://github.com/diver80/mailcove/issues/15)): a mail sent with the undo countdown waits in the Outbox from the first second, so a crash or Android closing the app cannot lose it. Quitting while a countdown runs asks whether to send now, later or not to quit, and stops the countdown meanwhile. A mail the server rejects comes back into the editor.
- **Send & archive** ([#12](https://github.com/diver80/mailcove/issues/12), `⌘⇧↩`): archives the mail you answer once the answer is really sent, not when you take it back or it waits in the Outbox.
- **Always BCC** ([#12](https://github.com/diver80/mailcove/issues/12)): an account can put addresses, such as a CRM's, into the BCC field of every new mail. You see them there and can remove them.
- **Snippets while typing** ([#12](https://github.com/diver80/mailcove/issues/12)): `;` and the start of a template's name, then `Tab`, inserts the template.

### AI
- **Rewrite right in the text** ([#12](https://github.com/diver80/mailcove/issues/12)): select a passage of the mail you are writing and choose *Shorter*, *Friendlier*, *More formal* or *Fix grammar*. Only that passage goes to the AI; links, pictures and formatting stay. In the HTML editor the buttons sit in the bar over the selection, elsewhere in the AI panel.
- **Write from a line** ([#12](https://github.com/diver80/mailcove/issues/12)): start a new paragraph with `/` and what the mail should say, such as `/accept, Tuesday suits me`, and press `Tab`: the text takes its place. Like all AI help it is off for encrypted mail.
- **Instructions per account** ([#12](https://github.com/diver80/mailcove/issues/12)): an account can have its own style and sign-off for AI drafts, in place of the general instructions.
- **Assistant answers name their mails** ([#12](https://github.com/diver80/mailcove/issues/12)): numbers in an answer open the mail a statement comes from, and the mails are listed below it. The AI only gets numbers for mails it was given, so none of them can lead elsewhere.

### MCP
- **Access per account** ([#5](https://github.com/diver80/mailcove/issues/5)): Settings → *Devices & MCP* and `mailcove --mcp --accounts` choose which accounts agents may see; the flag can only narrow the setting.
- New tools `get_attachment` (text and PDF) and `save_attachment` (passive file types into `~/Downloads/MailCove`); encrypted mails are refused. What agents do is listed in Activity, with a filter of its own.

### Phone
- **Steady start:** one loading screen until the accounts are known, *Try again* only after a failure, folders as soon as they are loaded with placeholders until then.
- Tool rows line up with the mailboxes, Compose gives the subject its own row, attachment and Compose buttons are 44 pt high, and choosing a view closes its sheet.

### Performance
- Searches and folder lists no longer wait for sync writes: separate SQLite read connections beside the single writer ([#4](https://github.com/diver80/mailcove/issues/4)).

### Update check
- **Optional update check (no auto-install, no telemetry):** at most once a day, a little after start, MailCove asks GitHub's public "latest release" endpoint whether a newer stable version exists (anonymous request, `User-Agent: MailCove/<version>`, no cookies or IDs; drafts and prereleases are ignored; offline and rate limits stay silent). A newer version shows an unobtrusive hint above the mail list (phone: home screen) with **What's new** (release notes, safe link handling), **Download** (release page) and **Skip this version**.
- **Settings → General → About MailCove:** *Check for updates* (default on) and **Check now** with the result. Homebrew and system-package installs (e.g. AUR, `/usr/bin/mailcove`) are told to update through their package manager instead of getting a download link. Package builds can drop the check entirely with `UPDATE_CHECK=off ./build.sh` (`-ldflags "-X main.updateCheck=off"`).

### Diagnostics & bug reports
- **Copy diagnostics / Report a problem …** in Settings → General → About MailCove: a preview shows the exact text first (version, OS/arch, platform, mygo version, read-only state, per account only the provider domain or "custom host", auth kind and sync state/error class, AI backend type, the newest crash log and recent account-log lines, truncated). Everything passes a scrubber that removes passwords, tokens, OAuth bearer strings, e-mail addresses, user names, home paths and IP addresses; mail subjects, bodies and addresses are never included. *Report a problem* copies the text and opens GitHub's bug form – the diagnostics are pasted by the user, never put into the URL or sent automatically.
- After an unexpected exit, the next start shows a one-time hint *MailCove quit unexpectedly – copy diagnostics?*.
- New GitHub issue form (`.github/ISSUE_TEMPLATE/bug_report.yml`) with a diagnostics field.

### Fixes & reliability
- **Standard AI after updating from 0.10.23 or older:** the migration to the standard AI (0.10.24) never ran when the config was loaded, so the standard AI silently became `claude-cli` and scheduled triage jobs without a provider of their own ran on the local CLI instead of the classifier's provider. Configs are now migrated on load. **If you updated to 0.10.24–0.10.31 and saved settings since, check Settings → AI → standard AI once.**
- New mail that arrived just before the IDLE watcher started was only shown at the next full sync (up to 15 minutes later); it now appears at once.
- A mail server that drops the connection before its greeting is treated as a temporary network error, so the mail goes to the outbox and is retried instead of failing as "server does not support AUTH".
- Filter rules, events, DAV items and templates created in the same moment could get the same ID on Windows (coarse clock), so the second one failed to save; IDs now carry a random part.
- Thunderbird import on Windows read no local calendars or address books (wrong SQLite file URI).
- The account dialog no longer runs past narrow phone windows.
- Omalauncher widget guide: a ready-made widget that marks mails read with the new notification button ([docs/OMALAUNCHER.md](docs/OMALAUNCHER.md)).

### Testing
- GitHub Actions CI on Linux, macOS, Windows and Android; Docker integration tests against GreenMail, Dovecot and Radicale (sync, send, read-only, IDLE, UIDVALIDITY reset, connection drops, CalDAV/CardDAV, S/MIME/OpenPGP); database and config upgrade tests from releases back to 0.8.0.

### mygo 1.0.0-beta.17
- Upgraded `github.com/egoist/mygo` from `v1.0.0-beta.15` to `v1.0.0-beta.17` (native notification action buttons, faster virtual list reconciliation, sidebar keyboard navigation and theme menu highlight improvements, rich-text/Markdown & macOS main-thread fixes).

## 0.10.31 (2026-12-23)

### mygo 1.0.0-beta.15 & dependencies
- **mygo `v1.0.0-beta.15`** (Gboard suggestion fix on Android, Windows touch, Wayland touchpad scrolling, faster Markdown); the mail-body link handler follows the new `OnLink` contract (`#anchors` scroll, every other link is handled by MailCove and unsafe schemes are dropped).
- **Security updates:** `golang.org/x/net` 0.65 (IDNA CPU exhaustion, GO-2026-7051), OpenTelemetry 1.48 (GO-2026-6974), Ollama client 0.40.25.

### mygo 1.0 migration completed
- All 264 `TODO(mygo 1.0)` migration markers resolved. 18 real stale-UI bugs fixed, among them: desktop calendar search not updating while typing, accounts dialog *Close* and Thunderbird *Rescan*/*Import* not reacting, frozen LAN-QR countdown, web-preview and AI-summary close buttons, activity filter chips, contacts *.vcf* bar / duplicates view / header while typing, assistant model hints, inspector *Add Event* losing attendees. The server-search bar now follows the submitted search.

### Security
- **CalDAV/CardDAV credentials can no longer leave the configured collection:** item URLs derived from invite UIDs or server hrefs must stay under the collection (same scheme/host/port, no `..`), creates use `If-None-Match: *`, discovery children must stay under the home set.
- **Signed mail shows exactly what was verified:** one shared `multipart/signed` splitter for S/MIME and OpenPGP that must agree with the renderer; valid badges only cover the signed part (incl. decrypted sign-then-encrypt mail and invite cards). An empty or unparseable `From` is now a signer mismatch.
- **Read-only mode** now also blocks invite replies (RSVP), invite/ICS imports into remote calendars, folder create/rename/delete, empty trash/spam, mark-as-spam and CardDAV contact changes in the engine; saving or editing an account no longer switches read-only off (only adding the first account does). RSVP buttons are replaced by a hint in read-only mode.
- Folder operations with an unknown account ID fail instead of falling back to the first account.
- Decrypted attachments can no longer be put into an unencrypted mail or draft (engine guard).
- LAN QR transfer never points an existing local API key at an imported endpoint.
- Automatic web preview only loads for senders authenticated by a trusted signature or DMARC/aligned DKIM.

### AI privacy
- Consent is checked against the endpoint actually called (remote Ollama/OpenAI-compatible hosts need consent); quick-rule *Refine with AI* uses the consented backend.
- CLI backends (claude-cli, agy, opencode) get an environment allow-list without provider API keys.
- Triage keeps one card per mail (not per conversation); auto actions skip mails starred during the run; prompt fences are escaped case/whitespace-insensitively; links in AI answers go through MailCove's safe link handler.

### UX
- Confirmations naming what is lost for deleting own S/MIME/PGP keys, discarding outbox mail, removing iCal feeds / CalDAV / CardDAV accounts / filter rules, and *Mark all read* on whole folders (hidden on phone when nothing is unread). Real errors instead of "removed".
- Unsaved-changes guard for contacts (desktop and phone back gesture); 44pt touch targets for contacts, event details, move picker, outbox, series delete and all labelled buttons on phone; localized contact errors; quick-connect reports a failed first sync; shortcuts stay off behind all dialogs; the minute ticker no longer redraws the whole UI.

### Engine performance & reliability
- Folder pages use a `(folder_id, date)` index (synthetic 100k mailbox: 47 ms → 0.75 ms per page); message list pages no longer recount unread mail per folder.
- Calendar views load only the visible window (without raw ICS); flag changes are single targeted UPDATEs, batches in one transaction; the outbox loop reads metadata only.
- Offline CardDAV contact edits are retried instead of being deleted by the next sync; a running CalDAV sync no longer overwrites a concurrent edit.
- Android new-mail notifications survive a UIDVALIDITY reset; an SMTP connection drop during upload is retried instead of "outcome unknown"; the FTS migration runs in batches; archive deletes verify the Message-ID.

### Code
- The six largest files (`state.go`, `direct_ui.go`, `views.go`, `rpc.go`, `store.go`, `engine.go`, up to 5,400 lines) are split into topic files (pure moves, verified declaration-by-declaration); dead code removed (staticcheck U1000 clean).
- `release.sh` checks all six version files, is safe to re-run and gates on `go vet` + `go test -race`.

## 0.10.30 (2026-12-22)

### Fixes
- **Inline images mixed with text display again:** the reading pane's Markdown view only renders pictures in a paragraph of images alone, so an embedded image written into the same paragraph as text (as Thunderbird does: `<p><img><br><br>Text</p>`) showed only an `[image]` placeholder and was never loaded. The reader's HTML-to-Markdown conversion now gives such pictures a paragraph of their own; icon-sized images (≤ 48 px) stay inline, and compose keeps pictures in their line as written.

## 0.10.29 (2026-12-22)

### Unified AI triage & tidier settings
- **One AI triage instead of two systems:** the legacy *triage scan* (rule/AI bucket classification with its own switches) is removed from settings, the desktop menu, phone tools and the command palette and replaced by *Run AI triage now* / *Review suggestions*. Existing `config.json` fields are still read for backward compatibility.
- **Settings restructured:** new *Devices & MCP* tab for Wi-Fi QR transfer and the local MCP server; the *AI* tab (formerly *AI & Sync*) now focuses on default AI (collapsible API keys & CLI options), assistant & writing, and AI triage with expert options behind *Advanced*.

### Inline images
- **Large inline photos display again:** embedded `cid:`/`data:` images from phones (24/48 MP, up to 10 MB) are no longer rejected by the remote-image limits and showed only an `[image]` placeholder; they are decoded once and shrunk to 2560 px for display, keeping EXIF orientation. Remote images keep the 5 MB limit; SVG and oversized canvases are still rejected.
- **WebP inline images** are now decoded, and loading an inline image that needs an IMAP body fetch first gets 45 s instead of 10 s.

### Docs
- Refreshed screenshots, README (EN/DE) and website (`?lang=en`/`?lang=de`) for the unified AI triage, new settings layout, Proton Mail Bridge and TLS pinning.

## 0.10.28 (2026-12-20)

### Security & cryptography hardening
- **CalDAV/CardDAV same-origin & SSRF guard:** DAV discovery, fetch, and write-back requests now enforce same-origin href resolution, block link-local/metadata/CGNAT and non-opted-in loopback IPs, and reject cross-host or scheme-downgrade redirects so Basic auth credentials cannot be leaked to foreign hosts.
- **Stricter S/MIME & PGP/MIME verification:** S/MIME chain verification now requires `ExtKeyUsageEmailProtection` at `time.Now()` and flags missing or mismatched signer email addresses as untrusted (`SignerAddressMismatch`). Both S/MIME and PGP/MIME reject `multipart/signed` messages with extra unsigned parts, and valid S/MIME signed mails render strictly from the verified inner part.
- **Central encrypted-mail AI guard:** `BodyForAI()` and all AI provider paths (`ClassifyWithBase`, `ClassifyLocalWithBase`, `Analyze`) now unconditionally substitute the encrypted placeholder and strip attachments whenever a message is encrypted.

### Engine, SQLite & triage reliability
- **Indexed SQLite FTS5 by `rowid`:** `messages_fts` lookups, updates, deletions, and queries now join on `messages.rowid` (with automatic one-time migration `fts_rowid_v1`), eliminating full-table FTS scans on large mailboxes.
- **Complete `Mailbox.ReadOnly` enforcement:** Read-only mode now also blocks `FlushOutbox` as well as calendar event and contact write operations (`CreateCalendarEvent`, `UpdateCalendarEvent`, `DeleteCalendarEvent`, `ContactUpsert`).
- **Header-only encrypted sync, IDLE backoff & triage consistency:** IMAP header-only sync now fetches and persists `Content-Type` so encrypted inbox emails are detected before body download; IMAP IDLE backoff resets only after a stable session (≥ 30 s); `SaveScanBatch` protects user triage decisions against stale pending snapshots from slow runs; and background scans verify cloud AI consent before calling cloud classifiers.

### UI polish & phone parity
- **Stale account-form callback & TLS trust guards:** switching or resetting the Direct Account form invalidates in-flight test/save callbacks via a sequence counter (`accSeq`), and editing IMAP/SMTP host or port automatically clears any pending TLS certificate trust card.
- **Bulk-apply confirmation, modal shortcuts & 44 pt phone targets:** clicking bulk-apply on multiple triage suggestions now requires a second confirmation click matching keyboard `o`; global shortcuts (`⌘K`, `⌘F`, `⌘J`, `⌘R`, `⌘N`) are blocked while another modal is open; and AI triage review & settings controls use ≥ 44 pt touch targets on phone viewports.

## 0.10.27 (2026-12-20)

### Proton Mail Bridge & per-account TLS certificate pinning
- **Trust self-signed server certificates by SHA-256 fingerprint:** when testing or saving an IMAP/SMTP account fails standard CA verification (such as Proton Mail Bridge or self-hosted mail servers), MailCove now displays the server certificate details (service, host/port, subject, issuer, validity, and SHA-256 fingerprint) and lets you explicitly trust & pin it per account on both desktop and phone ([#2](https://github.com/diver80/mailcove/issues/2)).
- **Strict verification order:** IMAP and SMTP dialers always run standard system-CA verification first and only accept an untrusted certificate if its leaf SHA-256 fingerprint exactly matches one pinned for that account; rotated or substituted certificates are rejected again. Pinned certificates can be viewed and removed under *Advanced settings*.
- **Proton Mail Bridge preset:** added a built-in *Proton Mail Bridge (local)* provider preset (`127.0.0.1:1143` IMAP STARTTLS / `127.0.0.1:1025` SMTP STARTTLS) with auto-detection for `proton.me`, `protonmail.com`, `protonmail.ch`, and `pm.me` plus an inline Bridge password hint.

### Dependencies
- Updated `github.com/egoist/mygo` from `v1.0.0-beta.13` to `v1.0.0-beta.14`.

## 0.10.26 (2026-12-18)

### Navigation & AI triage clarity
- **Grouped AI triage button in the collapsed rail:** when the sidebar is folded away, all virtual AI triage folders collapse into a single **`✦ AI`** popover menu button with a combined count badge (no more duplicate clock/bolt icons). Clicking it lists each non-empty folder with its name and count plus **Overview & history…**.
- **Labeled nav rail & smart-box pill:** the left icon rail (60 px) now shows compact 1-word captions under each icon (*Mail*, *Focus*, *AI*, *Recent*, *Action*, *Snooze*, *Calendar*, *Contacts*, *Activity*) and visually groups the smart boxes inside a subtle rounded pill.
- **Collapsible AI suggestions group:** in the expanded desktop sidebar and on the phone (≥ 44 pt touch target), the virtual AI triage folders under **Focus** sit behind a collapsible **`✦ AI suggestions`** header with a combined count badge when folded, keeping them distinct from real mailbox folders.

## 0.10.25 (2026-12-17)

### AI triage folders under Focus
- **Virtual AI folders per action:** pending AI triage suggestions now appear indented under **Focus** on desktop (and in the icon rail when the sidebar is folded away), on the phone, and in the Command Palette (`⌘K`) — one folder per action (*Trash*, *Archive*, *Mark as read*, *Snooze*, *Important (star)*, *To-do*; empty folders and *Keep* are hidden).
- **Review mail by mail in the normal reader:** each folder lists only inbox emails that still need the action, with an action bar to apply or dismiss all (or checked / filtered) emails and a button back to the overview & undo dialog. Opening any email with a waiting suggestion shows a suggestion card with reason, confidence and protection badge. Press `o` to apply (double-press confirmation for multiple checked emails) and `⇧O` to dismiss; rapid `o` presses queue cleanly while a previous batch is still applying.
- **Database-side ID filter:** `messages.list` now filters directly by message IDs (`byIds` / `orFlagged`), fixing totals, paging and search in **Action / Waiting** as well.

### Fixes & hardening
- **Persistent consent for manual triage runs:** clicking “Check now” now requires lasting cloud-AI consent (no “Just this once” option that previously failed with `ai_consent_missing` inside the background runner). The consent dialog also clarifies that encrypted email bodies and attachments are never sent (AI triage sees sender and subject only).
- **Modal shortcut isolation:** `modalOpen()` now covers the AI triage review dialog, AI consent/setup prompts, folder-delete/empty confirmations and the unsaved-settings prompt, so background single-key shortcuts (`j`, `k`, `d`, `e`, `o`, `⌘Z`, `⌘P`) stay inactive while they are open.
- **Accurate partial undo & message guards:** `undoMoveIMAP` and `UndoMoveResponse` return the exact restored `Message-ID`s so partial restores no longer mark the entire triage run as undone; manual suggestion accepts now pass `ExpectedMessageID`, and snooze undos verify the `Message-ID` before clearing.
- **Panic recovery & batched presence queries:** scheduled triage ticker and job goroutines now recover panics via `internal/safe` (resetting the busy flag and reporting `triage.job.failed`), and `host.triage.present` batches SQLite lookups instead of running N+1 queries.
- **Consistent counts, settings preservation & polish:** banner, sidebar badges and review dialog share the same filtered counts (respecting the active account filter and keeping last known presence on transient errors); manually handled emails drop stale suggestion tags/cards; saving Settings preserves a migrated triage job's custom `Model`/`Endpoint` when its backend is unchanged; review-dialog buttons disable when busy or nothing is checked; phone triage buttons use ≥44 pt touch targets; and English run summaries use “AI triage: ” (and platform-neutral desktop wording).

## 0.10.24 (2026-12-17)

### One standard AI
- **Settings → AI & Sync starts with a “Standard AI”** (provider, model, endpoint, readiness). *AI assistant & writing*, *sorting* (triage scan) and the *scheduled AI triage* use it until you tick *Own AI for …* in their section; changing the standard AI reaches every purpose that has none of its own. Bulk jobs use the standard AI's model too.
- **The AI panel's provider/model switch is for this session only:** the pill says “(session)”, and the panel offers *Save as standard* (or *Save for the assistant* when it has its own provider) and *Reset*.
- **Migration:** the assistant's provider becomes the standard AI. Sorting follows it unless AI sorting was on with a different provider (then it stays as its own); a scheduled triage job without a provider keeps the one it used. New config key `ai.default`.

## 0.10.23 (2026-12-17)

- **AI triage dialog while a run is under way:** instead of “No open suggestions / All done” the dialog shows the run’s progress (“Reading the inboxes…”, “130 emails read · AI checking 50 of 75…”) and says that suggestions appear once it is done; “Check now” turns into a disabled “Running…”. The job reports progress after every AI batch (event `triage.job.progress`).

## 0.10.22 (2026-12-17)

- **Scheduled AI triage: “Check now” in Settings:** the *Scheduled AI triage* section has a button that starts one run right away, independent of the schedule. Unsaved edits are saved first (“Save & check now”), then Settings closes and the review dialog shows the run and its suggestions.
- **Docs:** refreshed screenshots and the feature tour video (now with the scheduled AI triage); the custom AI instructions placeholder uses neutral example names.

## 0.10.21 (2026-12-17)

### Scheduled AI triage
- **A triage job that works through your inboxes on a schedule:** Settings → AI & Sync → *Scheduled AI triage* runs on any cron schedule (default 07:00, 12:00 and 17:00) over the inboxes of all triage accounts and suggests one action per mail: mark read, star, to-do, archive, snooze, trash or keep. Mails go to the AI in batches of 25 to save tokens; clear newsletters and FYIs are handled by local rules first, at 0 tokens.
- **Autonomy per action:** presets *Suggest only*, *Label & mark as read* (the default: star, to-do and read run automatically from 90 % confidence), *Autonomous (no trash)* and *Custom*, plus a minimum confidence, a limit per run and *Autonomous until* (last day off; snoozed mail returns the next morning, afterwards the job only suggests again).
- **Guardrails:** flagged mail gets no suggestion; encrypted mail, invitations, threads you wrote in and known contacts are only ever suggested, never acted on automatically. Encrypted content never reaches the AI. The job only touches inbox mail, never deletes permanently, respects read-only mode and remembers mails whose action you undid. Phones only review; the desktop app runs the schedule.
- **Review dialog grouped by action:** a banner (“AI triage: N suggestions waiting”), the menu, the command palette and the phone tools open a dialog that accepts or dismisses whole groups or single mails and lists recent runs. Suggested actions also appear as tags in the mail list.
- **Activity filter and undo per run:** triage actions are logged with the job name, filterable via *AI triage only*, and each run can be undone in one click.
- **Local AI preferred:** the settings recommend a local model (Ollama, llama.cpp, MTPLX) and show whether the job runs locally or on a cloud service. Cloud providers need a lasting consent for the scheduled job.

### AI consent
- The AI consent dialog now offers **Always allow / Only this time / Cancel**; “Only this time” lasts until the app quits. Background features (scheduled triage) still require a lasting consent.

### Docs
- New *Scheduled AI Triage* section with recommended settings on the website, in the README and in `docs/LOCAL_AI.md`.

### Dependencies
- Added `github.com/robfig/cron/v3` v3.0.1 for cron schedules.

## 0.10.20 (2026-12-16)

A release built from a multi-perspective review (power user, everyday user, security, platforms, reliability).

### Data safety
- **Compose is never wiped by accident:** opening a new mail, reply, forward or draft (or a new event) while one with unsaved edits is open brings it to the front and asks Save as draft / Discard / Keep writing; the new one opens only afterwards.
- **A broken `config.json` no longer costs your accounts:** an unreadable config is kept as a quarantine copy, shown as an error, and never overwritten with defaults. Concurrent saves (app, background sync, MCP) no longer overwrite each other.
- **No double sends:** a mail accepted by the server is never sent again after a quit, crash or timeout; mails whose outcome is unknown wait in the Outbox for a manual Retry/Discard. Large mails get enough time on slow connections, and pending undo-send mails go to the Outbox on quit instead of being lost.
- **Unsaved compose text survives quit and suspend:** drafts are saved when the app quits or goes to the background (encrypted drafts ask before quitting).
- **One MailCove at a time:** starting MailCove again (or opening a `mailto:` or pairing link) hands the request to the running window and quits, before a second instance can touch the mail database.
- **Saved passwords survive a locked keyring (Linux, Windows):** MailCove no longer creates a new master key when the system keyring is locked or unreachable, and never overwrites `master.dpapi`; secrets sealed with an older key are opened and moved to the current one. Linux packages now depend on libsecret's `secret-tool`.
- **Crash protection:** malformed calendar data can no longer crash the app at start, and background jobs recover from unexpected errors instead of taking the app down.

### Calendar & contacts
- **CalDAV edits keep the whole series:** editing or deleting one occurrence only changes that occurrence; time zones, exceptions and other properties are kept, and changes made elsewhere are detected (ETag) instead of overwritten.
- **CardDAV contacts keep their identity:** contacts are matched by their server UID, remote edits arrive, local contacts are never merged into an address book, and removing a CardDAV account only removes its own contacts.
- **Google Calendar recurring exceptions:** moved occurrences no longer show twice, cancelled ones disappear, and edits keep exceptions and the time zone.
- **Recurring invitations:** the invitation card names the repetition ("Weekly on Wed"), shows the next meeting and since when, and checks conflicts against that next meeting without counting the series itself or a forwarded copy.

### Security & privacy
- **Attachments:** only harmless types (PDF, images, text, calendar/contact files, macro-free documents) open directly; everything else is saved and revealed. Downloads carry the system's "from the internet" mark (macOS quarantine, Windows zone), and tricky names like `invoice.exe.` are neutralised. Opened attachments on Android are cleaned up.
- **LAN pairing only adds:** importing a pairing bundle never overwrites existing passwords, keys or AI settings and never enables unrestricted AI CLIs.
- **Encrypted mail stays away from AI:** "Open conversation in…" is unavailable for encrypted mails.
- **No tracking pixels when forwarding:** remote images stay blocked in the compose editor, which also runs under a strict Content Security Policy.
- **Web preview:** automatic previews only load for the real sender and link host of a rule.
- **Private temp folders** for printing and AI CLIs; AI CLIs installed via npm now work when MailCove is started from Finder or the Dock.

### Everyday use
- **Account setup detects your provider:** type your email address and MailCove fills in the servers from its built-in list, the domain's autoconfig file or the Thunderbird provider database (HTTPS only), with tips for Gmail/iCloud app passwords and GMX/WEB.DE IMAP access. New presets: T-Online, Yahoo, Posteo, mailbox.org, freenet.
- **Sign-in is tested before saving:** "Save & Sync" checks the servers first and keeps the form open with a plain explanation and a "Save anyway" option.
- **Clearer errors:** sign-in, TLS, network and sync errors are shown in plain German/English with next steps; the desktop shows a sync-problem banner above the mail list.
- **Safer deletes:** deleting a folder and emptying Trash/Spam ask in a dialog that names the number of mails and that they are deleted permanently; removing an account explains what stays on the server.
- **Thunderbird import:** imported accounts show "Password needed" with an inline password field and a banner in the main view.
- **AI consent and setup:** Settings → AI gets switches for AI features and triage. Before the first use of a cloud AI provider MailCove asks once and names the provider (local models need no consent); a missing CLI, key or endpoint opens a setup hint.
- **Compose checks recipients:** invalid or missing To/Cc/Bcc addresses are named before the mail is sent.
- **Unsaved settings:** closing Settings with changes asks "Save changes?".
- **Readability:** light themes meet WCAG AA contrast, small text is larger, and a new Text size setting (Normal / Large / Extra large) applies on desktop and phone.
- **Friendlier labels** for provider presets, sign-in and encryption options and connection status, in both languages.

### Keyboard & power users
- **One Escape, one step:** Escape in a text field only leaves the field; Enter in search or sending a quick reply hands the keys back to the list.
- **Precise undo:** undoing bulk read/star only reverts the mails that changed; ⌘Z during a running action says it is still running, and ⌘Z first takes back a mail still waiting to be sent. The two-step ⌘↩ send confirmation expires after 4 seconds.
- **Browsing without side effects:** j/k don't mark mails read while mails are checked, and r/a/f wait for a mail that is still loading.
- **More keyboard paths:** ⌘1–⌘7 switch views, b snoozes, g/⇧G jump to a folder/account, ⌘⇧F cycles the search scope, the calendar gets j/k/t/d/w/m, and ↑/↓ pick recipient suggestions – all listed in the help and the command palette, which now acts on the checked mails.
- **Search syntax:** `is:unread`, `is:starred`, `has:attachment`, `before:`/`after:`, `-exclude` and `"exact phrases"`; the Unread / ★ / Attachments chips search the whole mailbox and stay available while searching.
- **Lists keep their place** after actions (no more cut-off at 1000 mails); the move picker skips the current folder, keeps the highlight visible and offers recent targets.
- **Snappier typing:** filter fields no longer redraw the whole window on each keystroke.

### Platforms & phone
- **Writing without WebKitGTK:** if no HTML editor can be created (Linux without WebKitGTK 6.0, phone), compose stays in Markdown and HTML drafts keep their text and images.
- **Phone dialogs make room for the keyboard** and follow the safe area; touch targets are at least 44 pt.
- **Android notifications:** MailCove asks for the permission on Android 13+ and shows its status in Settings.
- **Language on Android and Windows** follows the system's preferred languages.

## 0.10.19 (2026-12-16)

### Changes
- **MyGo 1.0.0-beta.13:** MailCove now builds on MyGo 1.0.0-beta.13 (was beta.10).
- **Escape still leaves text fields:** MyGo now keeps the focus in a text field on Escape, as a browser does; MailCove lets go of it as before, so the single-key shortcuts (`j`, `k`, …) work again right after a search (first Escape clears the search, the second leaves it). Dialogs still close on Escape.
- **macOS 13 or later:** the app now declares macOS 13 (Ventura) as its minimum, the oldest version its Go runtime supports; it already could not run on macOS 12.

## 0.10.18 (2026-12-15)

### Fixes
- **New mail and replies show the editor again:** since 0.10.17 the HTML editor of a new mail, reply or forward could stay black (or fill in only after a long while): the prewarmed compose window drew once before it became the compose window, and its editor moved to the main window, which cannot show it. The prewarmed window now becomes the compose window at once and only shows once it is filled; its editor never leaves it.
- **No more tall empty blocks around images in mails:** an inline image narrowed to the reading pane (e.g. a pasted screenshot) kept its full natural height, leaving a long empty (black) area beside it. Its height now follows its width, on desktop and phone.

## 0.10.17 (2026-12-14)

### Fixes
- **Compose window no longer stays empty:** Reply, Forward and New show the prewarmed compose window only once its text, quote and signature are filled in, and draw it again shortly after, so tiling window managers (AeroSpace) and fullscreen Spaces never keep a blank (black) frame.
- **Markdown replies:** the text area holds only your own text again; the quote appeared there as well when the window was drawn while the reply was being prepared. Markdown typed while a forward's images load is kept.

## 0.10.16 (2026-12-10)

### Writing
- **Markdown with the quote in view:** in Markdown mode a reply or forward splits the text area – your text on top (two thirds), the quote or forwarded mail below, read-only and muted, as it will be sent. Drag the divider to change the split (double-click resets it); the place is remembered. A new mail with just a signature shows it in one line under the text instead.

## 0.10.15 (2026-12-10)

### Writing
- **HTML or Markdown:** the compose window's bottom row switches between the formatted HTML editor and Markdown (desktop). In Markdown you write `**bold**`, `*italic*`, `# headings`, `- lists`, `1. lists`, `> quotes`, `| tables |`, links and code; a single line break stays a line break, as in a mail. The signature, the reply quote and a forwarded mail are kept as they are and sent after your text. Switching converts the text both ways, and new mails start in the mode used last.
- **Preview:** wherever you write in a text area (Markdown, Linux, phone), **Preview** shows the mail as the recipient sees it, with signature and quote.
- **Calmer compose window:** CC and BCC show on demand (**Cc/Bcc** next to To, or as soon as they hold an address); the format bar hides behind **Aa** (remembered), and in the HTML editor selecting text brings up a small bar with bold, italic, code and link.
- Outgoing Markdown from Linux and the phone now also renders headings, numbered lists, quotes, rules, code blocks and ~~strikethrough~~.

## 0.10.14 (2026-12-10)

### Faster Focus triage
- **Phone, mail list:** swiping a row right now stars it (reading already marks it read); pulling it all the way left deletes it at once (the undo button brings it back), a shorter swipe still opens Delete / Archive.
- **Phone, open mail:** ★ sits in the bottom bar next to 🗑 and, like delete, opens the next mail once it starred this one; on a starred mail it takes the star off and stays. The top bar no longer has its own star.
- **Desktop:** `⇧S` stars the open mail and opens the next one, so read (`j`), star (`⇧S`) and delete (`d`) are one key each. **AI summary moved from `⇧S` to `⇧A`.**

### Docs
- README and website: step-by-step Android install and updates with Obtainium.

## 0.10.13 (2026-12-10)

### Android
- **QR transfer with the camera works again:** "Transfer from computer (QR code)" now asks for the camera permission before it opens the camera app; Android blocks the camera app for an app that declares the permission without having it, which is what a fresh install looked like, so MailCove fell back to the photo picker.
- **QR codes on a monitor are read reliably:** a photo of the desktop's code is decoded at several sizes and with both of zxing's binarizers. At full size the screen's pixel grid and the photo's softness hid the code; scaled down it reads.
- **Transfer links open MailCove:** tapping a `mailcove-pair://` link (the copyable pairing code) opens the app, which asks "Transfer accounts from computer?" and names the computer's address before it fetches anything.

## 0.10.12 (2026-12-10)

### Android
- **Release signing key:** the APK and AAB are now signed with MailCove's own release key instead of the build machine's debug key, so updates keep installing over each other for good, e.g. through [Obtainium](https://github.com/ImranR98/Obtainium) pointed at this repository. **One-time step:** Android refuses an update whose key changed – uninstall MailCove on the phone once, install 0.10.12, then transfer the accounts again by QR code from the desktop.

## 0.10.11 (2026-12-10)

### Fixes
- **Recent Mail is back in the icon rail:** while the AI panel folds the folder sidebar away, the rail now offers Recent Mail (all recent mail, unfiltered – where a mail Focus let slip through turns up) next to Focus, Action / Waiting and Snoozed. It has its own stacked-envelopes icon in the sidebar and on the phone too, so it no longer looks like Focus or Mail.

## 0.10.10 (2026-12-09)

### Fixes
- **Android back gesture:** swiping back from an open mail (or any screen past the first) no longer stops a few pixels in with the list peeking out underneath; the system back button works again too. The window's Escape hook claimed Android's back before it reached the screen stack (fixed in `mygo v1.0.0-beta.10`, which MailCove now uses).

## 0.10.9 (2026-12-09)

### Design
- **More room for the mail:** while the AI panel is open in a window narrower than 1680 pt, the folder sidebar folds away and Focus, Action / Waiting and Snoozed move into the icon rail; the rail's sidebar toggle brings the sidebar back for the session (the saved preference stays).
- **One button style:** inline actions (attachments, Show images, Always allow sender, quick-reply Suggestions, AI result actions, Empty Trash/Spam) are borderless soft buttons; toolbar and panel icons are ghost buttons; the list filters are borderless tabs. Borders stay for inputs and cards.
- **AI panel header:** one compact row – ✦ title, the model pill (model name; the tooltip names the backend too), actions and ×. Same in the AI Writing Assistant.
- **`⇧S` summarizes** the open mail with AI (also in ⋯ → AI actions and the shortcuts dialog).
- **Mail context chip:** its × now detaches only the open mail; opening another mail makes that one the context again.
- **Phone:** the open mail has a ✦ button that opens the AI Assistant with the mail as context; the view mode (Formatted / Plain text / Source) moved from above the body into the ⋯ sheet (⋯ replaces ☰), with the same chip back; borderless list filters; no version in the home bar (it is in Settings); room below the last mailbox row for the compose button.

## 0.10.8 (2026-12-09)

### Design
- **Decluttered main window:** a narrow icon rail on the left holds Compose, Mail, Calendar, Contacts and Activity, plus the sidebar toggle and the ☰ menu. The top bar now shows only the MailCove title, the search field (with an embedded `⌘K` badge that opens the Command Palette), the account filter, Refresh and a single **✦ AI** toggle (`⌘J`, filled with the accent color while the panel is open). The version label, the workspace tabs and the separate `⌘K` button are gone; the version is in the ☰ menu and in Help.
- **Reading toolbar:** one row of borderless icon groups (Reply · Reply All · Forward | Archive · Snooze · Move · Trash | Star) with a subtle hover (red for Trash, amber for Star); it no longer wraps when the AI panel is open. The ⋯ menu now holds the view mode (Formatted / Plain text / Source), Translate, Print and the AI actions; the Summarize and AI ▾ buttons are gone. A chip above the body leads back from the text or source view. Phones keep their view switch above the body.
- **AI Assistant panel:** suggestions are a light, borderless list. A context chip above the input shows the open email and follows the selection; its × detaches it (the assistant then works with the whole mailbox & calendar) and "+ Attach current email" brings it back. Provider & model stay folded behind the model pill.
- **Footer:** a status dot with the last sync time ("Synced 18:01"; the full status is its tooltip and spelled out only when something is wrong), sync errors, read-only and the checked count, and a **? Shortcuts** button that opens a compact shortcuts dialog (also `h`). The key legend is gone.

## 0.10.7 (2026-12-09)

### Fixes
- **Buttons that reacted late:** the event dialog's Close and ✕ buttons closed it only after a long delay (Esc worked). The same stale screen hit about 110 other buttons since the mygo 1.0 update – e.g. delete-event confirmation, Compose AI close/dismiss, attachment and image actions, outbox, snooze, settings and phone actions: they changed state but nothing redrew the view until an unrelated update did. All of them now redraw right away, and a test guards every new handler.

## 0.10.6 (2026-12-09)

### Performance
- **Faster Reply / Forward / New:** the compose window opens in about 50 ms instead of ~100 ms (and ~310 ms for the first one after start-up). The desktop keeps a hidden, prewarmed compose window with the editor already loaded and only shows and fills it (macOS, Windows; Linux keeps loading WebKitGTK on first use). Shown windows are still closed natively, so fullscreen Spaces and tiling window managers stay artifact-free.

## 0.10.5 (2026-12-09)

### Fixes
- **Quoted reply history:** the reading view recognizes quoted history from Outlook (header block under a rule, OWA), Gmail, Thunderbird, Apple Mail, Yahoo and Proton, plus plain-text separators, attributions and trailing `>` quotes, and shows it muted and folded behind "Show history" with a one-line summary. Inline or bottom-posted answers and bare forwards stay as they are.
- **Line starts:** no stray space at the start of a line after a line break followed by bold or styled text (e.g. Outlook's "Gesendet:" header lines, signature labels).
- **Outgoing HTML in dark mode:** sent mails no longer force a dark text color or light code/table backgrounds and declare `color-scheme: light dark`, so recipients' clients keep them legible in dark mode.
- **Outgoing font sizes:** sizes from the editor's size menu are sent in px (Normal = 14px) and set per paragraph, so Outlook no longer shows mixed 13.5pt / 10.5pt text.
- **Signature marker:** the signature also carries `class="signature"`, which survives clients that drop `data-*` attributes.

## 0.10.4 (2026-12-09)

### Fixes
- **Phone back swipe:** the phone shell keeps the Router alive across revision bumps and keyboard resizes, so an interrupted predictive-back gesture or slide no longer leaves the mail screen stuck half-way.
- **Phone text selection:** the mail body is selectable again (link taps keep working with mygo 1.0); a long press offers Copy / Select All. In the "Text" view, phones show the mail as a read-only text field for word selection with handles.

### Dependencies
- **MyGo `v1.0.0-beta.9`.**

## 0.10.3 (2026-12-09)

### Fixes
- **Focus while typing:** keystrokes in the HTML editor, editor content sync, draft auto-save ticks and the undo-send countdown no longer rebuild the whole UI, so focus and caret stay where they are while composing (new `App.postUI` + fine-grained signals).
- **Recipient & attendee autocomplete:** contact lookups run debounced off the UI thread; `↩` accepts the first suggestion and clicking a chip returns focus to the input with the caret at the end. Chips are aligned under the input (44pt on phone).
- **Clipboard paste:** pasted files/images snapshot the compose session and are dropped if the draft was closed or replaced meanwhile.

### Features
- **Paste as plain text:** `⌘⇧V` / `⌥⇧⌘V` / `Ctrl+Shift+V` and a new toolbar button; regular paste now drops foreign font size, line height and margins while keeping bold, lists, tables and links.

### Performance & Polish
- **Subscriptions view:** partial index `idx_messages_unsub` replaces a `LIKE` scan over every message's headers.
- **Mail list:** compact folder/account chip (leaf folder, no redundant `INBOX`) leaves room for the preview; sidebar label shortened to "Focus"; singular "1 image not loaded".
- **Phone:** 44pt filter pills, no `⌘↩` hint in the body placeholder.
- **MyGo `v1.0.0-beta.8`:** `Dynamic`/`DynamicOn` keep keyboard focus when remaking children; no "bound twice" panic in `FocusBind`.

## 0.10.2 (2026-12-07)

### Dependencies & UI Polish
- **MyGo `v1.0.0-beta.5`:** upgraded `github.com/egoist/mygo` from `v1.0.0-beta.4` to `v1.0.0-beta.5` (restores smooth mouse-wheel gliding over virtual lists, fixes macOS typing/scrolling frame-rate throttling under low-FPS painters, prevents nil-layer panics on overlay close, fixes muted text contrast in `PopoverMenu`, eliminates duplicate element-size watches, restores Linux hidden-titlebar minimize/maximize, and fixes Android 11 child-process crashes).
- **Reactive theme hygiene:** wrapped view-body theme lookups with `currentTheme(c)` (`ui.Untrack`) to satisfy `mygo@v1.0.0-beta.5 vet` with zero findings.

## 0.10.1 (2026-12-07)

### Fixes
- **iCalendar & Exchange/Teams timezone resolution:** added the complete CLDR Windows→IANA timezone table (~140 Windows timezone names including `AUS Eastern Standard Time` → `Australia/Sydney`), embedded `time/tzdata` for cross-platform accuracy, TZID prefix/offset normalization, and a full RFC 5545 `VTIMEZONE` (`STANDARD`/`DAYLIGHT` + `RRULE`/`RDATE`) fallback parser across `ParseICS` and `METHOD:REPLY` handling. Invitations from non-local or custom timezones now display and import at the exact local time.

### Dependencies
- **MyGo `v1.0.0-beta.4`:** upgraded `github.com/egoist/mygo` from `v1.0.0-beta.2` to `v1.0.0-beta.4` (Linux NVIDIA Wayland/Vulkan startup crash fix, rounded Markdown code spans & table column sizing, improved text wrapping/copying, and faster Vulkan effect pipelines).

## 0.10.0 (2026-12-07)

### Platform & UI Architecture
- **MyGo 1.0 reactive UI migration (`github.com/egoist/mygo v1.0.0-beta.2`):** migrated the entire native desktop and phone UI to MyGo 1.0's retained reactive signal tree, style attributes, keyed virtual lists, reactive `Router`, `CommandPalette`, `Popover`, and `Sidebar` APIs (zero `mygo vet` findings across all 4 platforms).

### Fixes & Daily-Driver Polish
- **Fluid typing in Search, Compose, Attendees & live filters:** unmounted single-key window shortcuts reactively while any text input has focus so macOS IME receives every letter without suppression, preserved text focus & caret selection across reactive refreshes (`bindTextFocus`), and isolated Compose `To`/`CC`/`BCC` and Event Attendee autocomplete suggestions into fine-grained `ui.DynamicOn` regions.
- **Key-anchored scroll stability & immediate delete/mark-read updates:** anchored desktop mail list, phone mail list, and contacts list scroll positions by item key across rebuilds so removing items above or at the top of the viewport never pushes the top visible row off-screen; attached persistent `TrackScroll` state to the mail sidebar and all interactive scroll containers; updated `a.messages` and bulk selection immediately on delete, archive, move, and Focus mark-read with proper `Grow(1)` / `NoShrink(true)` flex layout.

## 0.9.4 (2026-12-06)

### Improvements
- **Calmer visual hierarchy & contrast:** converted competing AI/preview toggles into tinted pills (`togglePillBtn`), fixed dark-on-accent contrast on multi-select checkmarks and the phone Compose FAB, and added a `⌘K` Command Palette button with responsive toolbar sizing on narrower desktop windows.
- **Cleaner mail list & reader:** upgraded desktop and phone mail rows to a 3-tier hierarchy (sender/meta/time, unobstructed subject line, snippet + quiet tags) with a 3 px left accent selection bar, grouped reader AI actions cleanly when wrapping, refined S/MIME & OpenPGP security banners, and aligned sidebar Today cards & footer state persistence.
- **Compose, Contacts, Activity & unified modals:** aligned Compose labels with a framed formatting bar and collapsible path-attachment field, added avatars and a hero header to Contacts, toned down the Activity scope banner, replaced raw ASCII close/chevron buttons with vector icons, and unified modal headers across Settings, Subscriptions, Outbox, Jobs, Calendar, Web Preview, and Attachment Preview.

## 0.9.3 (2026-12-04)

### Improvements
- **Calmer side panels:** the AI Assistant and the AI writing assistant while composing share one look — a header with the active model as a small pill (provider and model settings fold away until you click it), quick prompts and quick actions as a clear list with icons and short hints, and a prominent, accent-tinted input pinned to the bottom so it is no longer overlooked. The web preview uses the same close button.

### Fixes
- **Expired Google sign-in:** when Google no longer accepts the stored sign-in (`invalid_grant`, e.g. a Google Cloud app still in “Testing”, whose sign-ins expire after 7 days), MailCove now explains how to reconnect (Settings → Accounts → Calendar) instead of showing the raw OAuth error.

## 0.9.2 (2026-12-03)

### Fixes
- **Signature links for recipients:** contact lines with several fields (`T … · M …`, `E … · W …`) no longer become one link — previously two phone numbers were glued into one undialable `tel:` link and the website was hidden inside the `mailto:` link. Every field now gets its own label and link (`www.` addresses are linked too).
- **Compact signature:** name, company and contact lines are sent as one block, so text-based readers no longer show one paragraph per line.

### Improvements
- **Signatures in the reading view:** the sender's signature (MailCove, Thunderbird, Gmail, Outlook or a plain-text `-- ` delimiter) is shown smaller and muted with an accent bar — on desktop, phone and in conversations.

## 0.9.1 (2026-12-03)

### Fixes & Usability
- **Link context menu in emails & AI Assistant (`markdown.Options.LinkMenu`):** right-clicking any `http(s)://` link now offers **Copy Link Address**, **Open in Browser**, and **Open in Web Preview** (desktop), while right-clicking `mailto:` links offers **Copy Email Address** (clean recipient address without query parameters) and **Compose Email** alongside standard text edit items.

## 0.9.0 (2026-12-03)

### New Features & Platform Upgrades
- **Command Palette (`⌘K` / `Ctrl+K`):** added a searchable native command palette (`mygo/ui/command`) for instant keyboard access to compose/mail actions, AI tools, marked-mail summaries, workspaces, accounts, mailbox folders, language switching, and themes (while `/` and `⌘F` focus mail search).
- **Android Live QR Scanner:** integrated `mygo/plugins/camera` (`CameraX` + `ZXing` on Android, `AVFoundation` on iOS) for instant live in-app QR scanning during encrypted LAN device transfer, with automatic fallback to the photo/screenshot picker if camera access is unavailable.
- **Strict `json_schema` Structured Output for AI:** upgraded `any-llm-go` to `v0.10.0` (including `anthropic-sdk-go v1.61`, `google.golang.org/genai v1.66`, `ollama v0.32.5`, and redirect-credential protection) and added strict JSON Schema structured outputs for triage classification and Inspector AI modes (`extract_events`, `extract_contacts`, `suggest_filter`, `review_draft`, `quick_replies`, `summarize`), with automatic `json_schema` → `json_object` → plain-text fallback for older or local servers.
- **MyGo `v0.11.1` Upgrade & UI Polish:**
  - Upgraded `mygo` to `v0.11.1`, `modernc.org/sqlite` to `v1.64.0`, `purego` to `v0.11.3`, and `golang.org/x/{net,image,text}` (bringing Metal hidden-window drawable release, faster long-paragraph layout on macOS, macOS WebView drag-and-drop, Android static-frame battery savings, hardware keyboard input, and 16 KB page alignment).
  - Added a live visual file-drop highlight (`FileDragOver()`) in the Compose window, informative tooltips on disabled Read-Only reader toolbar buttons, opaque themed `FlyoutOptions.BackgroundColor` for the menu bar status widget, `ListState.Emphasized` unread-dot contrast on unfocused lists, and `App.WhenReady` crash-log re-arming so packaged builds keep writing to `<StateDir>/crashes/`.

## 0.8.6 (2026-12-02)

### AI Assistant
- **Multi-select mail context in AI Assistant:** all checkbox-marked emails (up to 10 in visible list order) are now automatically included in the AI Assistant context:
  - CLI backends (`agy`, `claude-cli`, `opencode-cli`) and tool-less fallback fetch all marked emails in parallel into the `checked_emails` context block (deduplicated against the currently open email and strictly keeping `Decrypt: false` so encrypted emails never leak plaintext).
  - API/tool-calling backends receive the marked message IDs in the system prompt so they can inspect all marked emails via `get_message`.
  - Added a live context banner (`Context: N marked emails` / `Kontext: N markierte Mails`) above the chat input and a quick-prompt chip (`N Selected` / `N Markierte`) on Desktop and Phone.

## 0.8.5 (2026-12-02)

### Fixes & Usability
- **Fix black screen after sending email on macOS:** cleanly destroy detached Compose and Event windows (and their embedded `WKWebView`) on send/close instead of hiding them via `orderOut:`, and restore main-window focus and Metal surface repaints (including post-transition redraws for macOS fullscreen Spaces and tiling window managers such as AeroSpace).
- **Copy images & emails with embedded images:**
  - Inline images in the mail reading pane now support right-click **Copy Image** (as PNG to the system clipboard for direct paste into Confluence/Slack/Docs), **View Larger** zoom preview, **Save Image…**, and click/tap-to-zoom.
  - Added a **Copy Image** button to the attachment & inline-image preview modal and a right-click context menu on image attachment chips.
  - Added **Copy email with images** (in the desktop `⋯` menu, inline image context menu, and phone action sheet) that resolves `cid:` images into safe `data:image/...;base64` URIs, sanitizes HTML while respecting remote-image privacy settings, and writes both HTML and plain-text clipboard representations.
- **Android AI & Settings improvements:**
  - Hide desktop-only CLI backends (`claude-cli`, `agy`, `opencode-cli`) on Android/iOS and default mobile setups to `gemini-api` (or the first configured API backend).
  - Added an opt-in **Include AI settings & API keys** toggle to encrypted LAN QR device transfers (automatically remapping desktop CLI backends to a configured API backend when importing onto Android).
  - Allow reloading model lists in *Settings → AI & Sync* using freshly typed (unsaved) API keys and custom endpoints before saving.

## 0.8.4 (2026-12-01)

### Renamed to MailCove
- **Rebranded from PostDive to MailCove:** renamed app bundle (`MailCove.app`, identifier `dev.mailcove.app`), CLI (`mailcove`), Go module (`github.com/diver80/mailcove`), MCP server entry (`mailcove --mcp`), AUR package (`mailcove-bin`), Omarchy widget, and documentation.
- **Zero-data-loss migration from PostDive / MailDiver / OmaThunder:**
  - Automatically loads existing `config.json` and API-key `env` from `postdive` / `maildiver` / `omathunder` config directories.
  - Migrates `postdive.db` (and `maildiver.db`) into `mailcove.db` using fast WAL-checkpoint + atomic rename on the same filesystem (falling back to `VACUUM INTO` across filesystems) and carries over sibling `smime/` and `pgp/` disk metadata.
  - Transparently reads existing credentials, OAuth tokens, and S/MIME / OpenPGP keys from legacy macOS Keychain services (`dev.postdive.app`, `dev.maildiver.app`, `dev.omathunder.direct`), Linux `libsecret` / sealed stores, Windows DPAPI stores, and legacy `.postdive-index.json` / `.maildiver-index.json` archive indexes.

## 0.8.3 (2026-12-01)

### Fixes & Polish
- **Cursor visibility & reliable AI Insert in Compose:** enforced high-contrast accent caret inside the HTML WYSIWYG editor (including pasted/quoted markup and clicks near/below the signature), widened native input carets (`CaretWidth(2)`) across Compose, Copilot, Quick-Reply, and Search fields, kept the Compose WebView mounted without reparenting when toggling the right-side AI dock (`⌘J`), persisted editor selection across focus loss, added a DOM fragment fallback when `execCommand('insertHTML')` is ignored, and made AI **Insert / Replace** synchronous.
- **Faster AI & live CLI streaming:** added real streaming support for `claude-cli` (`stream-json` partial deltas) and `agy` CLI, parallelized Copilot/Compose/Inspector context prefetches with in-memory calendar busy hints, moved layout preference writes off the UI thread, and cleaned up Undo-Send / draft auto-save tickers on cancel and close.
- **Weekday on calendar invitations:** invitation banners, `REPLY`/`CANCEL` notices, and forwarded `.ics` headers now show the localized short weekday alongside the date (e.g. `Fr, 27.11.2026 13:00–13:30 (30 Min.)` / `Fri, 2026-11-27 13:00–13:30 (30 min)`).
- **Focus top-mail & auto-mark-read polish:** initialized list selection to `-1` (preventing false row-0 highlights), sorted newly arrived unread mail above an open read Focus ghost, retained the currently open mail under the **Unread** filter until switching away, and aligned `pruneFocusGhost` and keyboard checks (`x` / `Shift+x`) with visible filtered rows.
- **Security, Engine & Cross-Platform Parity:** blocked unencrypted draft auto-save for encrypted/decrypted/reply-encrypted compose sessions; hardened One-Click unsubscribe SSRF validation (CGNAT, RFC-2544, NAT64, zone IDs, trailing-dot local hosts, integer/octal IPv4) without unsafe browser fallback; extracted `List-Unsubscribe-Post` via IMAP/MIME, separated multi-account subscriptions, excluded dot-delimited archive folders, added `idx_messages_thread_date`, included external `CC` recipients in Waiting-for-Reply, guarded expired-snooze wake-up against double-waking with async IMAP `\Seen` clearing; preserved live crash logs of concurrent processes; improved MCP installer (`APPDATA`/`XDG_CONFIG_HOME`, `int64`/`<>&` preservation, broken-symlink guard); fixed plain-text Compose `⌘↩` double-trigger, Free/Busy unloaded-calendar guard, Week-to-Day calendar persistence, and Phone UI parity (filtered `Next` boundary, bulk Unsnooze, filter pills with open empty search, Subscriptions & Follow-up mobile layout).

## 0.8.2 (2026-11-30)

### Fixes
- **Crash when opening the next mail in Focus:** after the open mail had been auto-marked read, clicking the next mail could crash the app (the read mail left the Focus list while the list was still being drawn). Clicks now open the mail after the list is drawn on desktop and phone, and list rows bound-check their index.

### New
- **Crash log:** a fatal error now leaves its message and stack traces in `crashes/crash-<time>-<pid>.log` in the state directory (macOS: `~/Library/Caches/postdive/crashes`). Clean runs leave nothing behind; the newest 10 crash logs are kept.

## 0.8.1 (2026-11-30)

### Fixes
- **Slow start no longer looks like a lost setup:** the account list is applied as soon as the engine answers instead of waiting for all startup loads (events, snooze, waiting-for-reply, …), and the welcome/onboarding card only appears once the engine has reported that no account exists. Until then desktop and phone show a loading state (“Loading your accounts…” / “Loading messages…”); a failed account list shows the error with a **Try again** button. The “Starting mail engine…” screen now shows a spinner too.

## 0.8.0 (2026-11-28)

### Theme & Calm Mail Redesign
- **Diver & Diver Light default themes:** introduced warm dark **Diver** and clean **Diver Light** palettes (expanding bundled palettes from 22 to 24 and updating the cross-platform default from `tokyo-night` to `diver`).
- **Calmer Focus inbox & Quick-Reply:** added circular deterministic sender avatars, filter pills (**All / Unread / ★ / Attachments**) with consistent visible-row selection/Shift-range/keyboard navigation, an inline **Quick-Reply** bar below the reading pane (with on-demand AI reply chips, Undo-Send protection, draft restore on send error, and forgotten-attachment guard), and a **tracking-pixel counter pill** (`blocked N trackers`) alongside per-sender remote-image allowlisting.
- **Snooze, Waiting-for-Reply & Subscriptions cleanup:**
  - **Snooze (`Later Today`, `Tomorrow 08:00`, `Next Week Mon 08:00`):** hides snoozed mail from Focus until due, supports single and bulk snooze (`readOnly`-guarded), and automatically wakes expired snoozed mail back into Focus as unread every minute (`messages.wakeSnoozed`).
  - **Action / Waiting-for-Reply (`Action` view):** zero-token SQLite query listing sent emails awaiting a reply (2–30 days old, excluding self-notes and answered threads) with 1-click Follow-up reply templates.
  - **Subscriptions & Newsletter Cleanup:** scans active inbox headers for `List-Unsubscribe` (excluding Trash/Spam/Sent/Drafts/Archives), supports async bulk archive and RFC 8058 One-Click HTTPS unsubscribe with strict SSRF IP/host/redirect guards.

### Cron-Style Calendar & Consistent Right-Side AI Dock
- **Consistent right-side AI dock:** unified the AI assistant panel on the right edge across both the main workspace (with mail-specific analysis cards hidden on Calendar view while the right-side Copilot dock stays toggleable) and detached Compose/Reply windows (`✨ AI Assist`), with responsive width capping, clean header controls (`✕` / Undo / working spinner), and proper `⌘↩` shortcut isolation inside the AI prompt box.
- **Cron-style Calendar redesign:** refreshed 24h Day & Week grids with clean now-line markers, collapsible **mini-month + multi-account calendar sidebar** with color visibility toggles and week navigation synced to the main cursor, **Live-Meeting toolbar pill** (`now` / `in Xm`) with 1-click Teams/Meet/Zoom join (including a slim bar on Android/phone), and `.ics` invitation **Free/Busy conflict badges** (only shown when the invite falls within the loaded calendar window).

### MCP 1-Click Installer, Mobile Parity & Hardening
- **1-Click MCP client setup:** added asynchronous 1-click installer buttons in **Settings (`⌘,`) → AI & Sync** for **Claude Desktop**, **Cursor**, and **Antigravity**, validating JSON syntax before creating one-time `.postdive.bak` backups and preserving unrelated MCP servers cleanly off the UI thread.
- **Security & privacy enforcement:** hardened `messages.thread` and copilot `get_thread` to redact encrypted and inline-PGP message bodies, updated decrypted-mail security notices to reflect that encrypted emails are never sent to AI providers, prevented One-Click flag mismatches across mixed newsletter issues, and added 40–44pt touch parity + Snooze / Subscriptions / Quick-Reply / bulk-snooze / Live-Meeting bar support on phone layouts.

## 0.7.56 (2026-11-27)

### Invitations & Forwarding
- **Invitation end time & duration:** calendar invitation banners (`renderICSBanner`, desktop and phone) and `REPLY`/`CANCEL` notice banners now display the full local time range and duration (e.g. `2026-11-27 13:00–13:30 (30 min)` / `27.11.2026 13:00–13:30 (30 Min.)`), including cross-day and multi-day all-day ranges.
- **Forwarding calendar invitations:** forwarding an email with an inline `text/calendar` invitation (such as Microsoft Teams / Exchange invites without `Content-Disposition: attachment`) now carries over `invite.ics` as a removable attachment, adds `When:` and `Location:` to the forwarded header, and sends both an RFC 6047 `multipart/alternative` `text/calendar; method=…` part and the `invite.ics` attachment so Outlook, Gmail, Apple Mail, and PostDive recognize the forwarded invite (desktop, phone, and MCP).

### Android / Phone
- **Tappable links in emails:** enabled `ShareSelection` on phone markdown views (`mailbody`, `inspector`, `chat`) so touch hit-testing no longer steals finger taps from inline links onto surrounding selectable paragraphs, and opens tapped URLs asynchronously with an error toast on failure.

## 0.7.55 (2026-11-27)

### Calendar & Invitations (Hotfix)
- **Accepting an invitation never sends new invites to other attendees:** fixed a regression introduced in 0.7.46 where saving an accepted `.ics` invitation into a Google Calendar sent foreign `attendees`/`organizer` to Google (`events.import` failed when the calendar owner was not listed, falling back to `events.insert` and making the user the new organizer for every attendee). `importGoogleEvent` now imports only the private event copy without foreign attendees/organizer and always passes `sendUpdates=none` on any `events.insert` fallback.
- **CalDAV invite import safety:** importing an external invitation into a CalDAV calendar strips foreign `ATTENDEE`/`ORGANIZER` properties before `PUT`, and stored calendar copies no longer emit `RSVP=TRUE`, preventing CalDAV servers from auto-mailing duplicate invitations.

### Repository
- Added `AGENTS.md` (with `@AGENTS.md` in `CLAUDE.md`) documenting contributor/agent invariants, cross-platform rules, and release/handoff workflows.

## 0.7.54 (2026-11-27)

### Security & Privacy
- **S/MIME certificate store hardening:** contact certificates are only auto-cached from trusted, valid signatures matching the `From` address and never silently overwrite an existing certificate with a different fingerprint; expired certificates are skipped when encrypting, and signing chains exclude non-CA certificates.
- **Encrypted mail protection:** decrypted message state (`HasDecrypted`) is preserved across compose backups, undo-send restores, and draft re-opens; failed encrypted/decrypted sends are never silently saved as unencrypted IMAP drafts; encrypted/decrypted content is blocked from AI Inspector, Compose AI Assist, and Copilot context snapshots; Day Briefing no longer attaches an unrelated open mail.
- **iTIP `REPLY` hardening:** attendee status updates now require a sender matching `From`, skip writes in read-only/MCP/Trash/Junk/read-only-calendar contexts, scope `RECURRENCE-ID` replies so single-occurrence replies never overwrite a recurring series, and guard `DTSTAMP` monotonicity.
- **AI CLI & diagnostics hardening:** `agy` runs with `--sandbox` and denied write/swarm tools; CLI backends use a dedicated `0700` sandbox directory instead of `$HOME`, sanitized `TMPDIR`, bounded stdout/stderr buffers, and case-insensitive prompt-fence escaping; AI client timeouts raised to cover 300s local backends; account diagnostic logs redact JSON tokens/passwords and SASL `AUTH` blobs with rune-safe truncation.

### Calendar & Contacts
- **Invitations, `EXDATE` & multi-day/DST layout:** RFC-5322 quoting for display names containing commas, `EXDATE` export & CalDAV single-occurrence delete push, scoped `CANCEL` attendee lists, `ORGANIZER` emission even without attendees, Google `OriginalStartTime` mapping, multi-day/overnight event bucketing across all overlapped local days (`todayEvents` & calendar grids), and DST-safe wall-clock positioning in `layoutDayEvents`.
- **Event reminders:** fixed `lead + within` reminder window and `fillOwnResponseStatus` so declined CalDAV/iCal events no longer fire reminders.
- **Contacts & duplicate merge:** AI contact enrichment now sends all fetched mails including the latest (`mails[0]`), tracks busy state per contact, sanitizes/validates AI-filled fields (rejecting unsafe URL schemes), excludes read-only Google Contacts from local duplicate merges, guards merges against read-only mode, reloads the open editor on merge, extends contact search to second email/phone/mobile, uses random contact IDs, and keeps Outlook quote cleanup safe for multi-quoted names.

### Search, Activity & UI Polish
- **IMAP & FTS5 search:** context cancellation (`watchIMAPCtx`), surfaced timeout errors, `UIDVALIDITY` safety without stale upserts, multi-word IMAP `TEXT` search, skipping `\All` folders with `Message-ID` deduplication; FTS5 splits punctuation tokens (e.g. `123/456`) and supports `from:`, `to:`, `subject:` prefixes.
- **Search, Activity, Phone & Settings:** fixed sidebar `setNav` state cleanup, dedicated `serverSearchSeq`, `isCurrentViewOutbound` during cross-folder search, account-switcher folder reset, phone search parity, `openActivityMail` across desktop/phone/search/account filters, Activity undo tracking & indexed `Message-ID` lookups, `loadSettingsModels` data-race & provider-switch fixes, async `ReadContent` in Compose AI, Teams attendee validation & URL cap, and macOS `open` process reaping.

## 0.7.53 (2026-11-26)

### Search
- **Search has its own sidebar entry:** while results are shown, “Search: …” sits on top of the Mailbox section and is selected. Any other entry ends the search and opens, including the one the search started from (clicking Focus during a search used to do nothing). The ✕ in the search field ends it too and the entry disappears.

## 0.7.52 (2026-11-26)

### AI providers
- **Antigravity CLI (`agy`) replaces the Gemini CLI:** Google replaced the Gemini CLI with `agy`. A configured `gemini-cli` switches to `agy` automatically (with agy's default model). PostDive hands the prompt to agy on stdin and denies every agy tool by name (files, web, commands, MCP), so a crafted mail cannot make it read files or open URLs; as agy has no switch that turns all tools off, it stays behind “Allow unrestricted CLIs”.
- **Shorter provider list:** claude-cli, agy, ollama, openaicompat (MTPLX with Inkling, llama.cpp, LM Studio), claude-api, gemini-api and openai. DeepSeek, Groq, Mistral, Z.ai, llamacpp, llamafile and opencode-cli keep working in existing setups and stay listed while selected.
- **Local OpenAI-compatible servers get the local timeout:** `openaicompat` on a localhost endpoint waits as long as the other local backends (300 s), so MTPLX/Inkling no longer needs the `llamacpp` workaround.
- **CLIs found when started from the Dock:** claude, agy and opencode are also looked up in Homebrew and `~/.local/bin`, which an app started from the Dock or Finder has no PATH to.
- **Current Claude defaults:** claude-api uses Claude Sonnet 5.5 (Haiku 5.5 for sorting) when no model is set.

### Compose
- **AI help takes notes:** the instruction field of the AI Writing Assistant grows with its text (up to 10 lines); Return starts a new line, ⌘↩ generates.

## 0.7.51 (2026-11-26)

*From this release on, the changelog is written in English.*

### Notifications
- **Warning when macOS hides PostDive's notifications:** Settings → General → Notifications now says when macOS blocks them or shows them with the style “None” (no banner, so event reminders go unnoticed), and suggests the style “Alerts”. Buttons open PostDive's page in System Settings → Notifications and the Focus settings; a note explains that a Focus only shows notifications of the apps it allows.

### Android
- **No more “Offline” flash on wake:** Android cuts sleeping apps off the network and reports it as they wake. The offline banner now shows only when the network stays away for more than 3 seconds.
- **“Background check” in the settings:** Settings → General → Notifications shows when Android last woke PostDive to check for mail and how it went, with a hint to set the battery use to “Unrestricted” when it never or rarely runs.

### Compose
- **Visible caret:** The caret in the mail editor uses the accent color; on dark themes the default was barely visible, especially in quoted or pasted text.

### Documentation
- **docs/ in English:** setup guide, milestones and MCP guide are in English now; README and website stay bilingual (DE/EN). The setup guide has a section on macOS notifications and Focus.

## 0.7.50 (2026-11-26)

### Termin-Erinnerungen
- **Standard einstellbar, jetzt 15 Minuten:** Einstellungen → Allgemein → Benachrichtigungen → „Termin-Erinnerung“ (Keine, 5, 10, 15, 30 Minuten, 1 Stunde). Gilt für Termine ohne eigene Erinnerung – Google-Kalender und Kalender-Abos – auf dem Desktop und auf Android, und als Vorgabe für neue Termine. Bisher waren es fest 10 Minuten.
- **Abgesagte Termine erinnern nicht mehr.**

## 0.7.49 (2026-11-26)

### Suche: klar, wo gesucht wird
- **Standard „Überall“:** Die Suche oben durchsucht alle Konten und Ordner – nicht mehr nur den Ordner, der links gerade offen ist.
- **„Suchen in:“** über den Treffern wechselt mit einem Klick zwischen Überall, dem Konto und dem Ordner auf dem Bildschirm; die Wahl bleibt bis zum Neustart.
- **Beschriftung:** Das Suchfeld sagt, wo es sucht („Alle Postfächer durchsuchen“, „In acme suchen“), die Liste zeigt „„angebot“ · überall“ mit der Zahl der Treffer. Trefferzeilen nennen Ordner und – bei mehreren Konten – das Konto.
- **Server-Suche** folgt dem gewählten Bereich: bei „Überall“ alle Ordner aller Konten (ohne Papierkorb und Spam).

### Kalender
- **Einladungen anderer löschen mit Absage:** Beim Löschen einer angenommenen Einladung (auch eines einzelnen Serientermins) schickt PostDive auf Wunsch eine Absage an den Organisator – bei Google-Einladungen über Google, sonst als Kalender-Antwort per Mail. Ohne Haken verschwindet der Termin nur aus dem eigenen Kalender.
- **Aufgeräumte Termindetails:** Doppelte Links (Outlook schreibt jeden Link zweimal) erscheinen nur noch einmal und ohne `<…>`, der Beitrittslink nicht zusätzlich in der Liste, ab fünf Links mit „+N weitere“. Ort, Organisator und Teilnehmer stehen jetzt vor den Links.

## 0.7.48 (2026-11-26)

### Antworten auf verschlüsselte Mails
- **Zitat statt leerer Antwort:** Antworten auf entschlüsselte S/MIME- oder OpenPGP-Mails zitieren den Originaltext jetzt wie gewohnt; bisher fehlte er ganz.
- **Kein versehentlicher Klartext:** Würde eine Antwort oder Weiterleitung mit dem Text einer verschlüsselten Mail unverschlüsselt gesendet, fragt PostDive vorher: „Verschlüsselt senden“, „Unverschlüsselt senden“ oder abbrechen.
- **Entwürfe:** Solche Antworten werden nicht automatisch im Entwürfe-Ordner gespeichert (Entwürfe liegen unverschlüsselt beim Anbieter); beim Speichern von Hand weist PostDive darauf hin.

### Konten
- **Vorlage für 1&1:** `imap.1und1.de` / `smtp.1und1.de` (STARTTLS) stehen jetzt in der Anbieter-Liste.

### Dokumentation
- **Einrichtung auf einen Blick:** [docs/SETUP.md](docs/SETUP.md) beschreibt Mail-Anbieter (IONOS, 1&1, GMX, WEB.DE, STRATO, Gmail, iCloud, Fastmail, Microsoft 365), Google Kalender & Kontakte, Outlook-Kalender als Abo, Teams, Kalender-Abos und CalDAV/CardDAV.

## 0.7.47 (2026-11-26)

### Teams-Besprechungen
- **„In Teams planen“** im Termin-Editor (bei neuen Terminen): öffnet das Teams-Formular „Neue Besprechung“ mit Titel, Zeit, Notizen und den Teilnehmern; gesendet wird in Teams, das die Besprechung mit Beitrittslink anlegt – ohne App-Registrierung bei Microsoft. Teams übernimmt keinen Ort, er steht deshalb in den Notizen.
- **Sich selbst einladen:** Auf Wunsch geht die Einladung auch an die eigene PostDive-Adresse; mit „Zusagen“ landet die Besprechung dann im PostDive-Kalender.

### Dokumentation
- **Meilensteine:** Neue Übersicht [docs/HISTORY.md](docs/HISTORY.md) und ein Abschnitt auf der Webseite – wann welche großen Funktionen dazukamen, Zwischenstände als Fehlerbehebungs-Bereiche.

## 0.7.46 (2026-11-26)

### Termine mit Teilnehmern
- **Einladungen zeigen, wer eingeladen ist:** Die Einladungskarte in der Mail listet die Teilnehmer (ab sieben mit „+N weitere“). Nennt die Einladung niemanden, stehen dort die Empfänger der Mail – als solche gekennzeichnet.
- **Teilnehmer bleiben im Kalender:** Beim Annehmen werden Organisator und Teilnehmer mitgespeichert, auch im lokalen und in CalDAV-Kalendern. Die Termindetails zeigen jede Person mit ihrer Antwort (zugesagt, vielleicht, abgesagt, offen). Google-Kalender werden nach dem Update einmal neu synchronisiert, damit auch dort die Teilnehmer erscheinen.
- **Selbst einladen:** Im Termin-Editor gibt es ein Teilnehmerfeld mit Vorschlägen aus den Kontakten und „Einladung an die Teilnehmer senden“. Google-Kalender verschicken die Einladung selbst (auf Wunsch mit Google-Meet-Link); bei lokalen und CalDAV-Kalendern geht eine Kalender-Einladung (iTIP) über das gewählte Mailkonto raus – mit Kopie in „Gesendet“, im Aktivitäts-Protokoll und offline über den Postausgang.
- **Termin aus Mail:** „Termin übernehmen“ füllt Absender, An und Cc als Teilnehmer vor (ohne die eigenen Adressen); eingeladen wird nur, wenn man es anhakt.
- **Ändern und Löschen:** Änderungen an eigenen Terminen gehen auf Wunsch an alle Teilnehmer, Entfernte bekommen eine Absage; beim Löschen (auch eines einzelnen Serientermins) lässt sich eine Absage senden.
- **Antworten werden eingetragen:** Öffnet man die Antwort eines Teilnehmers, zeigt die Mail „Anna hat zugesagt“ und der Termin übernimmt die Antwort. Abgesagte Termine zeigen einen Hinweis statt der Zusage-Knöpfe.

## 0.7.45 (2026-11-25)

### Aktivität
- **Neuer Bereich „Aktivität“** neben Mail, Kalender und Kontakte: was in PostDive auf diesem Gerät mit Mails passiert ist – gelesen, markiert, verschoben, archiviert, gelöscht, als Spam markiert, gesendet oder geplant, Termin zu- oder abgesagt –, nach Tagen gruppiert und durchsuchbar.
- **Wer es war:** Einträge von Filterregeln tragen den Namen der Regel, Aktionen eines Agenten über MCP sind als „Agent (MCP)“ gekennzeichnet, automatische Aufräum-Jobs als „Automatik“.
- **Öffnen und Rückgängig:** Jeder Eintrag öffnet seine Mail dort, wo sie jetzt liegt (auch im Papierkorb); verschobene, archivierte und gelöschte Mails lassen sich zurückholen. Sammelaktionen erscheinen als eine Zeile.
- **Nur dieses Gerät, nur lokal:** Das Protokoll liegt in der lokalen Datenbank, wird nirgends hochgeladen und nach 90 Tagen gelöscht. Was in anderen Mail-Programmen, im Webmail oder auf anderen Geräten passiert, erscheint nicht. „Gelesen“ ist anfangs ausgeblendet.

## 0.7.44 (2026-11-25)

### Statusleiste
- **Kein grünes „Verbunden“ mehr bei Anmeldefehlern** ([#1](https://github.com/diver80/postdive/issues/1)): Die Statusanzeige unten berücksichtigt jetzt Sync-Fehler der Konten – rot „Anmeldung fehlgeschlagen“ bzw. „Nicht verbunden“, wenn kein Konto synchronisiert, gelb „Teilweise verbunden (1/2)“, wenn nur einige Konten scheitern.

## 0.7.43 (2026-11-25)

### Kontakte
- **Namen ohne Outlook-Anführungszeichen:** Kontakte, deren Name aus einem Outlook-Absender stammt, hießen z. B. `'Burkardt, Heidi'`. Die Anführungszeichen werden beim Start einmalig entfernt und bei neuen Kontakten gar nicht erst gespeichert.
- **Duplikate mit „Nachname; Vorname“** werden wie „Nachname, Vorname“ erkannt.
- **Google-Kontakte: Fehlermeldung nennt die Ursache:** Statt pauschal „Berechtigung fehlt“ sagt PostDive jetzt, ob die People API im Google-Cloud-Projekt nicht aktiviert ist (mit Link zum Aktivieren) oder ob bei der Google-Anmeldung der Kontakte-Zugriff nicht erlaubt wurde.

## 0.7.42 (2026-11-25)

### Kontakte: alle statt 500
- **Kontaktliste ohne 500er-Grenze:** Liste, Suche und Zähler zeigen jetzt alle Kontakte. Die Liste baut nur die sichtbaren Zeilen und bleibt auch bei Tausenden Einträgen flüssig.
- **Thunderbird-Import erkennt vorhandene Kontakte vollständig:** Beim Abgleich wurden nur die ersten 500 Kontakte berücksichtigt; bei größeren Adressbüchern konnten so Duplikate entstehen.

## 0.7.41 (2026-11-25)

### Kalender: Wochenansicht wie die Tagesansicht
- **Zeitleiste statt Stundenkästen:** Termine stehen in der Woche zu ihrer Uhrzeit und sind so hoch, wie sie dauern; überschneidende Termine liegen nebeneinander. Die leeren Stundenblöcke sind weg.
- **Echte Uhrzeiten auch früh und spät:** Termine vor 07:00 und nach 21:00 wurden bisher an den Rand verschoben; jetzt zeigt die Woche 0–24 Uhr und öffnet bei 07:00 (oder beim frühesten Termin der Woche).
- **Rote Jetzt-Linie** in der heutigen Spalte, Klick auf eine freie Stunde legt dort einen Termin an.

### Kontakte
- **Duplikate zusammenführen:** Kontakte mit gleichem Namen (auch „Nachname, Vorname“, mit/ohne Akzent oder Zusatz wie „(extern)“) werden nebeneinander gezeigt; pro Feld wählst du den Wert, der bleibt. Alle E-Mail-Adressen bleiben erhalten (zwei als Felder, weitere in den Notizen), Notizen werden zusammengefasst.
- **Mit KI vervollständigen:** Ergänzt leere Felder eines Kontakts (Telefon, Mobil, Firma, Position, Website, Adresse) aus den Signaturen der letzten Mails dieser Person. Verschlüsselte Mails werden nicht gelesen, nichts wird überschrieben, gespeichert wird erst nach deiner Prüfung.

## 0.7.40 (2026-11-25)

### S/MIME-Signatur
- **Signieren mit SwissSign- und ähnlichen Zertifikaten:** Manche `.p12`-Exporte führen das eigene Zertifikat zusätzlich unter den CA-Zertifikaten. Jede signierte Mail scheiterte dann mit „parent certificate cannot sign this kind of certificate“ – auch mit *Sicherheit: Auto*, sobald für die Absenderadresse ein Zertifikat installiert war. PostDive entfernt das eigene Zertifikat jetzt aus der Kette und sortiert sie vom Aussteller bis zur Wurzel, beim Import und beim Laden – bereits importierte Zertifikate funktionieren ohne Neuimport.

## 0.7.39 (2026-11-25)

### Anmeldung mit Umlauten im Passwort
- **Umlaute in beiden Schreibweisen:** Ein „ü“ kann je nach Tastatur, Eingabemethode oder Passwortmanager als „u“ plus Pünktchen im Passwortfeld landen. Server vergleichen Byte für Byte und lehnten das mit „authentication failed“ ab. Schlägt die Anmeldung fehl, versucht PostDive es jetzt bei IMAP und SMTP einmal mit der zusammengesetzten Form – so wie Apple Mail.
- **Diagnose-Log:** zeigt jetzt zusätzlich `nfc=true/false` (weiterhin ohne Passwort); `nfc=false` bedeutet zerlegte Umlaute.

## 0.7.38 (2026-11-25)

### Einladungen, Gelesen-Status & KI-Hilfe
- **Zusagen gehen immer an den Organisator:** Ließ sich der gewählte Kalender nicht beschreiben (z. B. Google Calendar ohne Client-ID, CalDAV nicht erreichbar), brach *Zusagen* bisher ab – die Einladung stand trotzdem auf „Zugesagt“, aber der Organisator bekam keine Antwort. Jetzt wird die Antwort immer gesendet, der Termin landet ersatzweise in *Persönlich*, und eine Warnung nennt das Kalenderproblem.
- **Klarere Meldung bei fehlender Google-Client-ID:** „Google Calendar nicht konfiguriert“ sagt jetzt, dass die Client-ID fehlt und wo sie eingetragen wird.
- **KI-Hilfe mit `claude-cli` nach gelöschtem Temp-Ordner:** Wurde PostDive aus einer anderen Sitzung (IDE, Agent) gestartet, deren Temp-Ordner inzwischen gelöscht ist, schlug die KI-Hilfe mit „chdir … no such file or directory“ fehl. PostDive ignoriert einen nicht mehr vorhandenen `TMPDIR` jetzt, und KI-CLIs starten nur in existierenden Ordnern.
- **Gelesen-Status springt nicht mehr zurück:** Eine Mail wird lokal sofort als gelesen gespeichert (mit Rücknahme, falls der Server ablehnt); ein gleichzeitiges Neuladen der Liste setzt sie nicht mehr auf ungelesen.
- **Focus und Zähler sofort aktuell:** Gelesene Mails verschwinden beim Weiterblättern oder mit `Esc` aus *Focus (Ungelesen & ★)*; Ordner- und Focus-Zähler stimmen sofort.
- **Ungelesen-Punkt auf markierter Zeile sichtbar:** Der blaue Punkt war auf der blauen Auswahl nicht zu sehen.
- **Tests berühren keine echten Daten mehr:** Unter `go test` nutzt PostDive eigene Ordner für Konfiguration, Datenbank und Logs.

## 0.7.37 (2026-11-25)

### Passwortfreies Konto-Diagnose-Log
- **Automatische Verbindungs- & Auth-Diagnose (`account-diag.log`):** IMAP/SMTP-Verbindungstests, Anmeldeversuche (`PLAIN`, `LOGIN`-Fallback, `XOAUTH2`), Server-Capabilities und Keychain-Zugriffe werden automatisch in `<DataDir>/account-diag.log` protokolliert – garantiert ohne Passwörter oder OAuth-Tokens (nur sichere Metadaten wie Länge, Non-ASCII, Rand-Leerzeichen und Steuerzeichen).
- **1-Klick-Export:** Unter *Einstellungen → Konten* (und im *Konten & Kalender*-Dialog) kopiert der Button **„Diagnose-Log kopieren“** das bereinigte Log direkt in die Zwischenablage.

## 0.7.36 (2026-11-25)

### Kalenderwochen (ISO-KW) in allen Kalenderansichten
- **Monatsansicht:** Neue `KW`-Spalte links (`KW 49`–`KW 53` bzw. `W49`–`W53` auf Englisch) mit Hervorhebung der aktuellen Woche; ein Klick auf eine KW springt direkt in die zugehörige Wochenansicht.
- **Wochen- & Tagesansicht:** KW-Badge oben links in der Wochenansicht sowie `· KW …` / `· W…` im Titel der Tagesansicht.

## 0.7.35 (2026-11-25)

### Klarerer Theme-Kontrast & einheitliche Tab-Leisten
- **Theme-Kontrast über alle 22 Themes verbessert:** `PaletteToUITheme` stellt jetzt automatisch klaren Kontrast zwischen `Surface`, `SurfaceHover` und `Border` sicher (insbesondere für Dark-Themes wie *Tokyo Night*, *Catppuccin Mocha*, *Gruvbox* und *Kanagawa*), sodass Buttons, Eingabefelder, Dropdowns und aktive Segmente deutlich erkennbar bleiben.
- **Einheitliche Pill-Tab-Leisten (`pillTabs`):** Einstellungen, Konten-Untertabs (`E-Mail | Kalender | Regeln | TB-Import | S/MIME & PGP`), Sicherheits-Subtabs (`S/MIME | OpenPGP`) und der Kalender-Ansichts-Umschalter (`Monat | Woche | Tag | Agenda`) teilen jetzt denselben kontrastreichen Stil wie der `Mail | Kalender | Kontakte`-Umschalter oben, inkl. sauberer Trennlinien im Einstellungsdialog.

## 0.7.34 (2026-11-25)

### Saubere Dialoge ohne Doppelrahmen
- **Alle Desktop-Dialoge entschlackt:** `a.modal()` nutzt auf dem Desktop jetzt direkt `ui.DialogBase` ohne die doppelte 20px-Außenkachel von `ui.Modal` und mit einem deutlich dezenteren Schatten – Einstellungen, Termin-Details, Verfassen, Quick-Regel, Archiv, Verschieben & Hilfe wirken dadurch klarer und leichter.

## 0.7.33 (2026-11-25)

### Ruhigere Oberfläche (Apple Mail / Canary-Stil), einfaches Konto-Setup & klar getrennte Bereiche
- **Modus-Umschalter `Mail | Kalender | Kontakte` in der Top-Leiste:** Kalender (inkl. Tages-Badge) und Kontakte sind jetzt klar von den Mail-Ordnern getrennt und öffnen sich über die volle Fensterbreite; ein Klick auf `Mail` kehrt exakt zur letzten Mail-Ansicht zurück. Klicks auf `Heute`-Termine unten in der Mail-Seitenleiste öffnen direkt den Kalender.
- **Einfaches Konto-Setup (4 Felder + klappbare Profi-Optionen):** Beim Hinzufügen/Bearbeiten eines Kontos sind standardmäßig nur noch Anbieter, E-Mail-Adresse, Name und Passwort (mit `👁`-Auge) sichtbar. Server/Ports, Aliase, Signaturen, Sync-Limit und eigene OAuth2-Client-ID liegen sauber eingeklappt unter **„▸ Erweiterte Einstellungen“** (bei „Benutzerdefiniert“ automatisch offen).
- **Klarerer Gmail-Einstieg:** `Gmail (App-Passwort)` steht direkt als empfohlener Standard bereit inkl. Direktlink zu `myaccount.google.com/apppasswords`; OAuth2-Vorlagen sind transparent als `OAuth2 · eigene Client-ID` beschriftet.
- **Aufgeräumtere, luftigere Hauptansicht:** Der KI-Assistent rechts startet standardmäßig eingeklappt (1 Klick auf **`✨ KI`** oder `⌘J`), die Mail-Liste hat mehr Platz (`340px` Standardbreite, luftigere Zeilen, Stern nur bei markierten Mails), doppelte Toolbar-Buttons wurden entfernt und die bisher zweireihige Mail-Aktionsleiste (17 Buttons) auf eine ruhige Zeile (`Antworten/Archiv/Papierkorb/Stern` + **`✨ KI ▾`** + **`⋯`**) verdichtet.

## 0.7.32 (2026-11-25)

### Passwort-Anzeige & Einfüge-Schutz in den Konto-Einstellungen
- **Passwort anzeigen / verbergen (`👁`):** Neben dem IMAP/SMTP-Kontopasswort und dem CalDAV/CardDAV-Passwort gibt es jetzt ein Auge-Icon, um eingegebene oder eingefügte Passwörter direkt auf Tippfehler oder überflüssige Zeichen zu prüfen. Beim Wechseln oder Zurücksetzen des Formulars wird das Passwort automatisch wieder maskiert.
- **Sauberes Einfügen aus Passwortmanagern/Notizen:** Versehentliche Zeilenumbrüche (`\r`/`\n`) werden beim Einfügen automatisch entfernt (Leerzeichen in Passphrasen bleiben unverändert).
- **Leerzeichen-Hinweis:** Beginnt oder endet das Kontopasswort mit einem Leerzeichen, zeigt das Formular direkt einen Hinweis unter dem Feld an.

## 0.7.31 (2026-11-24)

### Umbenennung zu PostDive + Linux / Omarchy (Wayland & Hyprland) Fixes & Polish
- **Neuer Name: PostDive (`postdive`):** Umbenannt von MailDiver zu **PostDive** (`github.com/diver80/postdive`, `dev.postdive.app`, `postdive.db`, `postdive-bin`). Bestehende Konfigurationen, Datenbanken und macOS-Keychain-Einträge von MailDiver/OmaThunder werden automatisch weiter erkannt bzw. übernommen.
- **Kein schwarzes Fenster mehr unter Wayland / Hyprland (Omarchy):** Auf Linux-Wayland-Sessions nutzt PostDive standardmäßig den inkrementellen Cairo-Renderer (`MYGO_GPU=0`), sodass GTK 3's `GtkGLArea`-Wayland-Bug nicht mehr zu einem schwarzen Fenster führt und natives Wayland-Scaling erhalten bleibt. Explizite Overrides (`MYGO_GPU=1` oder `GDK_BACKEND=x11`) werden weiterhin respektiert.
- **Kein `SIGUSR1`/WebKit-Konflikt mehr beim Start:** Auf Linux wird WebKitGTK erst bei Bedarf geladen (beim Öffnen von Compose-Editor oder Web-Vorschau) und `JSC_SIGNAL_FOR_GC=12` voreingestellt – das spart beim Start ca. 75 Bibliotheken und verhindert die `Overriding existing handler for signal 10`-Warnung.
- **Sauberes Fenster-Chrome auf Linux:** Die leere graue GTK-Menüleiste (`Edit  Window`) wird auf Linux per `AutoHideMenuBar` ausgeblendet (weiterhin über `Alt` erreichbar).
- **Plattform-korrekte Tastenkürzel-Labels:** Auf Linux und Windows zeigen alle Hinweise, Tooltips, die Copilot-Eingabe und die Compose-Toolbar jetzt `Ctrl+…` statt `⌘…`.
- **Welcome-Card Layout:** Die Einrichtungs-Buttons auf der Startkarte passen sich jetzt sauber der Kartenbreite an und ragen in schmalen Spalten nicht mehr über den Rand hinaus.
- **Arch/Omarchy Installationsanleitung:** `README.md` verweist jetzt auf das funktionierende `makepkg -si` aus `packaging/aur/postdive-bin`.

## 0.7.30 (2026-11-24)

### MCP-Server: Korrekturen
- **Antwort-Entwürfe sind vollständig:** `create_draft` mit `replyToMessageId` füllt jetzt Empfänger, „Re:“/„Fwd:“-Betreff und das Zitat der Originalmail aus; `replyAll` setzt die übrigen Empfänger in Kopie, `forward` übernimmt Text und Anhänge. Verschlüsselte Originale werden nie zitiert oder weitergeleitet.
- **Richtiges Konto:** Antworten werden im Konto der Originalmail angelegt statt immer im ersten Konto; neu ist der optionale Parameter `accountId`.
- **Sauberes Beenden:** `postdive --mcp` beendet sich jetzt bei SIGTERM und Ctrl-C, nicht erst wenn stdin geschlossen wird.
- **Suche ohne Zeitgrenze:** `search_messages` findet auch Mails, die älter als ein Jahr sind (`days` ist optional); ein `limit` über 50 wird auf 50 gekürzt statt auf 20.

## 0.7.29 (2026-11-24)

### Eingebauter lokaler MCP-Server (`postdive --mcp`) & aktualisierte Dokumentation
- **Lokaler stdio-MCP-Server (`postdive --mcp`):** Externe KI-Agenten (**Claude Code**, **Claude Desktop**, **Cursor**, **Antigravity**, **T3 Code**) können jetzt direkt über lokales stdio auf PostDives Postfach, Kalender, Kontakte und Triage zugreifen – ohne zweites Binary, ohne offene Netzwerk-Ports und ohne Weitergabe von IMAP-Passwörtern oder OAuth-Tokens.
  - **9 Read-Only-Tools standardmäßig:** `list_accounts`, `list_folders`, `search_messages`, `get_message`, `get_thread`, `list_calendars`, `list_calendar_events`, `search_contacts`, `triage_summary`.
  - **Explizite Opt-in-Flags:** `--allow-drafts` (aktiviert `create_draft`, sendet niemals) und `--allow-writes` (zusätzlich `create_calendar_event`, `mark_message_read`, `move_message`, `flag_message` – niemals Senden oder endgültiges Löschen).
  - **Sicherheit:** Verschlüsselte S/MIME- & OpenPGP-Mails werden über MCP niemals entschlüsselt; `mailbox.readOnly` aus `config.json` wird respektiert; alle Daten werden in `<untrusted_...>`-Blöcken gekapselt; sicherer Parallelbetrieb zur laufenden GUI-App über SQLite WAL.
- **1-Klick-MCP-Setup in den Einstellungen:** Unter *Einstellungen → KI & Sync* gibt es jetzt den Abschnitt **Lokaler MCP-Server** mit Modus-Auswahl sowie 1-Klick-Buttons zum Kopieren der JSON-Config und des `claude mcp add`-Befehls.
- **Dokumentation & Website aktualisiert:** Neuer zweisprachiger MCP-Guide ([docs/MCP.md](docs/MCP.md)) sowie aktualisierte [README.md](README.md), [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) und GitHub-Pages-Website ([docs/index.html](docs/index.html)).

## 0.7.28 (2026-11-24)

### KI-Upgrade: Erweiterte Copilot-Tools, Persönliche KI-Hinweise & Header-Regelvorschläge
- **Neue KI-Assistent-Tools (mit Bestätigungskarten für jede Änderung):**
  - Neue Lese-Tools: `search_contacts` (Adressbuch durchsuchen), `get_thread` (komplette Konversation laden) und `list_folders` (Ordnerstruktur & Ungelesen-Zähler).
  - Neue sichere Schreib-Vorschläge: `move_message` (in Ordner verschieben / archivieren – niemals endgültig löschen) und `flag_message` (Stern setzen/entfernen), jeweils erst nach explizitem Klick auf **Ausführen** mit `ExpectedMessageID`-Schutz.
  - Neuer Schnell-Prompt **Follow-ups** im KI-Assistenten (*„Wo fehlt mir noch eine Antwort der letzten 7 Tage?“*).
- **Persönliche KI-Hinweise (`ai.customInstructions`):** Neues Textfeld unter *Einstellungen → KI & Sync* für eigenen Stil, Anrede-Regeln (Du/Sie) und Kontext – wird automatisch bei Entwürfen, Zusammenfassungen, Compose-KI-Hilfe und im KI-Assistenten berücksichtigt.
- **Header-basierte KI-Filtervorschläge:** Der Quick-Regel-Assistent liest jetzt echte RFC-5322-Header (`List-Id`, `Auto-Submitted`, `X-Jira-*`, `X-Mailer`, …) für die KI-Regelanalyse ein, übernimmt vorgeschlagene Header-Bedingungen direkt in das neue Feld **Header enthält** und zeigt sie in der Live-Vorschau an.

## 0.7.27 (2026-11-24)

### Konten, Kalender, Regeln & S/MIME direkt in die Einstellungen integriert
- **Aufgeräumte Toolbar (Desktop & Handy):** Der separate **Konten**-Button in der oberen Desktop-Toolbar (und das zweite Konten-Icon im Handy-Header) wurde entfernt, sodass oben nur noch die täglichen Aktionen bleiben.
- **Ein zentrales Einstellungsfenster (`⌘,`):** **Konten** (inkl. der Unter-Tabs *E-Mail*, *Kalender*, *Regeln*, *TB-Import* und *S/MIME & PGP*) ist jetzt ein eigener Tab direkt in **Einstellungen**. Alle Direkteinstiege (*Konten & Kalender…* und *Filterregeln verwalten…* im ☰ Menü, Sync-Fehler-Banner, Onboarding, Regel-Assistent) springen direkt in den passenden Unter-Tab der Einstellungen.

## 0.7.26 (2026-11-24)

### Quelltext- & Voll-Header-Ansicht im Mail-Reader (+ alle Header für Filterregeln)
- **Neuer Modus „Quelltext“ (`Source`) direkt im Reader:** Direkt neben *Formatiert / Text* (und auch bei reinen Text-Mails neben *Text*) gibt es jetzt **Quelltext** – mit Umschalter zwischen **Header + Quelltext** (kompletter RFC-5322-Rohtext inkl. aller Header, ab 128 KB für flüssige Darstellung sauber gekürzt) und **Nur Header** (alle Header in Originalreihenfolge, RFC-2047-dekodiert), Live-Suchfilter (`X-`, `List-Id`, `Received`, …) und 1-Klick-**Kopieren**-Button (Desktop & Handy).
- **Alle benutzerdefinierten Header in Filterregeln nutzbar:** `Header-Feld`-Filterregeln prüfen jetzt neben den Standard-Headern auch alle übrigen RFC-5322-Header direkt aus `RawEML` (z. B. `X-Jira-FingerPrint`, `Return-Path`, `Delivered-To`, `Authentication-Results`, mehrzeilige `Received`-Header), sodass jeder in der Quelltext-Ansicht gefundene Header direkt als Regel funktioniert.

## 0.7.25 (2026-11-24)

### Atlassian-/Jira-Web-Vorschau öffnet Work Items direkt per Key
- **Direkt zum Work Item statt aufs Board:** Jira-Cloud-Benachrichtigungen führen zuerst den Projekt-Breadcrumb (`/browse/PROJ`, der aufs Kanban-Board umleitet) und erst danach den Work-Item-Link (`/browse/PROJ-123`) auf. `MatchPreviewLink` und `PickPrimaryLink` priorisieren jetzt direkte Work-Item-URLs (mit Key-Match zum Betreff, `/browse/KEY-123`, `/issues/KEY-123`, `selectedIssue=KEY-123`, JSM-Portal-/Request-Links sowie `?focusedCommentId=...`) vor generischen Projekt-/Board-/Startseiten-Links und promoten reine `/browse/PROJ`-Links bei passendem Betreff-Key.
- **Weniger Noise in der Auto-Vorschau:** Jira-/Confluence-Einstellungs- und Profil-Links (`emailPreferences`, `viewmyemailsettings`, `ViewProfile.jspa`, `Manage Notifications`, `/banner/opt-out`) werden als Noise übersprungen.

## 0.7.24 (2026-11-24)

### `.ics`-Einladungen & Anhänge aus verschlüsselten S/MIME-/PGP-Mails + gespeicherte Kalenderansicht
- **Fix: `.ics`-Einladungen in S/MIME- & OpenPGP-verschlüsselten Mails annehmen/importieren:** `ImportMessageICS` und `RespondMessageICS` entschlüsseln die Original-MIME-Nachricht (`RawEML`) jetzt on-the-fly im Speicher (ohne Klartext in SQLite zu speichern), sodass *Zusagen*, *Vielleicht*, *Absagen* und *Nur übernehmen* auch bei verschlüsselten Einladungen zuverlässig funktionieren.
- **Anhänge & Inline-Bilder aus verschlüsselten Mails:** Download, Vorschau, Weiterleiten von Anhängen und Inline-Bilder (`cid:`) greifen jetzt ebenfalls auf den im Speicher entschlüsselten S/MIME-/PGP-Inhalt zu.
- **Kalenderansicht gemerkt & Tagesansicht als Standard:** Die zuletzt gewählte Kalenderansicht (`Monat` / `Woche` / `Tag` / `Agenda`) wird jetzt in `config.json` (`calendarView`) gespeichert und beim Neustart wiederhergestellt; ohne gespeicherte Auswahl startet der Kalender standardmäßig in der **Tagesansicht**.

## 0.7.23 (2026-11-24)

### S/MIME-Entschlüsselung (macOS-Keychain-Chunking) & S/MIME-Bulk-Import für Teams
- **Fix: S/MIME-Entschlüsselung auf macOS bei großen Zertifikatsketten (z. B. SwissSign):** `/usr/bin/security -i` schneidet Eingabezeilen auf macOS still bei 4.096 Bytes ab, wodurch komplette S/MIME-Schlüsselpakete (~13 KB mit Zertifikatskette) beim Speichern im Schlüsselbund abgeschnitten wurden. `keychainStore` ([internal/secretstore/store.go](internal/secretstore/store.go)) speichert große Secrets jetzt automatisch in geprüften Chunks (`≤ 2.800 Bytes`) mit SHA-256-Prüfsumme, erkennt früher abgeschnittene Keychain-Einträge und repariert sie beim ersten Lesen selbstständig aus dem Fallback – ohne erneuten `.p12`-Import.
- **Klarere S/MIME-Fehlermeldungen:** Wenn ein eigenes Zertifikat zwar registriert ist, sein privater Schlüssel aber nicht geladen werden kann, zeigt PostDive jetzt den konkreten Ladefehler statt fälschlich *„kein S/MIME-Zertifikat zum Entschlüsseln installiert“*.
- **Bulk-Import für S/MIME-Empfänger-Zertifikate:** Unter *Konten → S/MIME & PGP* lassen sich jetzt ganze Mitarbeiter-Verzeichnisse auf einmal importieren – per **Dateien wählen…** (Mehrfachauswahl), **Ordner wählen…** (rekursiver Ordner-Scan), Multi-Zertifikat-`.pem`-Dateien, PKCS#7-Bundles (`.p7b`/`.p7c`, inkl. automatischem Überspringen von CA-Zertifikaten) oder `.zip`-Archiven. Die Kontakt-Zertifikatsliste ist ab mehreren Einträgen scrollbar und durchsuchbar.

## 0.7.22 (2026-11-24)

- **„Bei neuer Mail automatisch scannen“ funktioniert wieder:** Neu eingetroffene Inbox-Mails (kein Nachladen älterer Mails) starten wieder einen Triage-Scan, wenn die Einstellung aktiv ist; verschlüsselte Mails werden dabei weiterhin nie entschlüsselt.
- **Handy: Tippen auf eine Benachrichtigung öffnet die Mail:** Neue-Mail-Benachrichtigungen (auch aus dem Hintergrund-Abruf) öffnen direkt die Mail, Sammelbenachrichtigungen die Liste *Fokus* und Termin-Erinnerungen den Kalender; *Zurück* führt wie gewohnt zur Liste und zu den Postfächern.
- **„Verwerfen“ löscht den automatisch gespeicherten Entwurf:** Wird eine neue Mail oder Antwort verworfen, verschwindet auch ihr per Auto-Save angelegter Entwurf aus dem Entwürfe-Ordner (auch wenn das Auto-Save gerade noch lief). Aus *Entwürfe* geöffnete Entwürfe bleiben beim Verwerfen erhalten.
- **Antwort auf eigene gesendete Mails geht an die Empfänger:** *Antworten* auf eine selbst gesendete Mail (Absender ist eine eigene Adresse oder ein Alias) adressiert die ursprünglichen Empfänger statt dich selbst; *Allen antworten* übernimmt An und CC ohne eigene Adressen.
- **Handy: „Senden rückgängig“ und „Rückgängig“ auf jedem Bildschirm:** Die Leisten erscheinen jetzt unter Postfächern, Liste und geöffneter Mail. Geht die App in den Hintergrund, werden wartende Mails sofort gesendet (bei Fehlern als Entwurf gesichert), damit Android sie beim Beenden der App nicht verliert.
- **Eingefügter Text landet an der richtigen Stelle:** KI-*Einfügen*, Vorlagen, **B**/*I*/Liste und *▦ Tabelle* fügen im Text-Editor an der Cursorposition ein, sonst oberhalb von Signatur und zitiertem Original statt darunter.
- **KI-Ergebnisse robuster:** Der Antwortentwurf wird aus dem `draft_reply`-Vorschlag gelesen, egal an welcher Stelle die KI ihn liefert; ein vorgeschlagenes Verschieben erscheint als Button *Verschieben nach …* und wird erst per Klick ausgeführt.
- **KI-Filtervorschläge reparieren bestehende Regeln:** Die KI sieht jetzt, warum vorhandene Regeln eine Mail verpasst haben (Filter-Diagnose). Schlägt sie *ODER ergänzen* oder *Ersetzen* für eine bestehende Regel vor, aktualisiert der Quick-Regel-Assistent genau diese Regel (mit Hinweis und Button *Stattdessen neue Regel*), statt immer eine neue anzulegen. Bedingungen, die nur zusammen gelten (UND), werden nie als ODER angehängt, und die Logik einer bestehenden UND-Regel bleibt unangetastet – sonst würde die Regel weit mehr Mails erfassen, als die Vorschau zeigt.
- **Benachrichtigungen in den Einstellungen:** Der Schalter für System-Benachrichtigungen steht jetzt auch unter *Einstellungen → Allgemein* (auch auf dem Handy) und gilt ebenso für Benachrichtigungen des Hintergrund-Abrufs.
- **Android: Anhänge und `.eml` über den System-Speicherdialog:** Riskante Anhänge, nicht öffnbare Dateien, *Speichern…* in der Anhang-Vorschau und *Als .eml speichern…* fragen nach dem Speicherort, statt Dateien im unerreichbaren App-Cache abzulegen. *Als .eml speichern* erscheint auf dem Handy nur noch im Direktmodus.
- **Handy: Vorherige/nächste Mail:** In der geöffneten Mail blättern ˄ und ˅ in der oberen Leiste durch die Liste (am Ende wird die nächste Seite nachgeladen). Nach *Archivieren*, *Löschen*, *Verschieben* oder *Spam* öffnet sich die nächste Mail statt der Liste – die Liste nur, wenn keine mehr da ist.
- **Handy: KI-Assistent und Tagesbriefing:** Auf der Postfach-Übersicht führen *KI-Assistent* und *Tagesbriefing* zum Assistenten-Chat in Handybreite (mit Anbieter-/Modellwahl, Schnellfragen und Aktionsvorschlägen).
- **Handy: „KI: Kontakte extrahieren“** steht jetzt auch im Menü der geöffneten Mail.
- **Handy: Ordner umbenennen und löschen:** Langes Tippen auf einen eigenen Ordner öffnet *Umbenennen…* (mit Namensdialog) und *Löschen…* (mit Rückfrage).
- **Termin-Erinnerungen pro Termin und im Hintergrund:** Im Terminformular lässt sich die Erinnerung wählen (keine, 5/10/15/30 Minuten, 1 Stunde, 1 Tag vorher; Standard 10 Minuten) – für lokale und CalDAV-Kalender (dort als `VALARM`), Google-Kalender nutzen den Standard. Auf Android erinnert der Hintergrund-Abruf auch bei geschlossener App an anstehende Termine (je Termin nur einmal, mit dem Benachrichtigungs-Schalter).
- **Terminformular mit Datums- und Zeitauswahl:** Beginn und Ende werden per Datums- und Uhrzeitfeld gewählt statt als `JJJJ-MM-TTTHH:MM` getippt; liegt das Ende vor dem Beginn, erscheint ein Hinweis und nichts wird gespeichert. Auf dem Handy ist die Wiederholung eine Auswahlliste (*Jährlich* wird nicht mehr abgeschnitten).
- **Handy: Dialoge in voller Breite:** Dialoge nutzen die ganze Bildschirmbreite. Die Konten-Liste zeigt Name und Adresse in der ersten, Status und Knöpfe in der zweiten Zeile; im Regel-Editor stehen Feld, Bedingung und Wert untereinander.
- **Handy: Zurück-Geste in Kontakten und Mehrfachauswahl:** *Zurück* schließt einen geöffneten Kontakt (zurück zur Kontaktliste) bzw. hebt zuerst die Auswahl markierter Mails auf, statt die Liste zu verlassen.
- **Rechtsklick-Menü in der Mail-Liste (Desktop):** *Antworten*, *Allen antworten*, *Weiterleiten*, *Gelesen/Ungelesen*, *Stern*, *Archivieren*, *Verschieben nach…*, *Als Spam markieren*, *Löschen* und *Quick-Regel…* direkt an der Zeile. Gehört die Zeile zur Mehrfachauswahl, gilt die Aktion für alle markierten Mails, sonst nur für diese Zeile.
- **Mails per Drag & Drop in Ordner verschieben (Desktop):** Eine Zeile – oder die Mehrfachauswahl, wenn die gezogene Zeile markiert ist – auf einen Ordner in der Seitenleiste ziehen verschiebt sie (mit *Rückgängig*); der Zielordner wird beim Darüberziehen hervorgehoben. Verschoben wird nur innerhalb desselben Kontos.
- **Entf und ⌫ löschen wie `d`:** In Liste und geöffneter Mail verschieben die Entf- und Rückschritt-Taste in den Papierkorb, mit derselben Rückfrage bei mehreren Mails und beim endgültigen Löschen – nie, während ein Eingabefeld aktiv ist. Gedrückt gehaltene Tasten zählen nicht als zweiter Druck.
- **Spam für die Mehrfachauswahl:** Die Auswahlleiste (Desktop) und das neue *Mehr*-Menü der Auswahlleiste (Handy) markieren alle gewählten Mails als Spam – je Konto in dessen Spam-Ordner, mit einem gemeinsamen *Rückgängig*.
- **„KI: Auswahl zusammenfassen“:** Fasst die markierten Mails (bis zu 30) als Briefing zusammen; das Ergebnis erscheint oben im Lesebereich bzw. auf dem Handy als Dialog. Verschlüsselte Mails werden dabei nicht entschlüsselt – die KI sieht nur Betreff und Absender, ein Hinweis nennt ihre Anzahl.
- **Vorschauzeile in der Mail-Liste:** Unter Betreff zeigt jede Mail den Anfang ihres Textes (Desktop & Handy), sobald ihr Inhalt geladen ist (die neuesten Posteingangs-Mails lädt die Synchronisation ohnehin vor). Verschlüsselte Mails bekommen nie eine Vorschauzeile. Abschaltbar unter *Einstellungen → Allgemein → Vorschauzeile in der Liste*.
- **Später senden:** Neben *Senden* bietet *Später senden…* „In 1 Stunde“, „Morgen 8:00“, „Montag 8:00“ oder eine frei gewählte Zeit (Datums- und Uhrzeitfeld). Die Mail wartet bis dahin im Postausgang (auch über Neustarts hinweg), wird zur geplanten Zeit gesendet – bei geöffneter App und auf Android im Hintergrund-Abruf – und trägt dann die tatsächliche Sendezeit. Im *Postausgang* stehen geplante Mails mit ihrer Zeit, *Jetzt senden* und *Zurück zu Entwürfen* (inkl. BCC); *Alle jetzt senden* lässt geplante Mails warten.
- **Synchronisierte Mails pro Ordner einstellbar:** Im Kontoformular legt *Mails pro Ordner synchronisieren* fest, wie viele der neuesten Mails jeder Abgleich prüft (50–2000, leer = 500). Der Wert gilt für den Posteingang, andere Ordner höchstens 200; ältere Mails werden nach und nach nachgeladen.
- **Konten pausieren:** Beim Bearbeiten eines Kontos schaltet *Dieses Konto synchronisieren* den Abruf ab. Pausierte Konten stehen in der Kontenliste als *Pausiert*, ihre bereits geladenen Mails bleiben sichtbar, und Antworten aus diesem Konto sind weiter möglich. Speichern schaltet ein pausiertes Konto nicht mehr von selbst wieder ein (nur ein aus Thunderbird importiertes Konto startet mit dem ersten eingegebenen Passwort).
- **Aliase mit eigener Signatur:** Aliase werden zeilenweise mit Name, Adresse und optionaler Signatur bearbeitet (*+ Alias hinzufügen*, Papierkorb zum Entfernen). Die Alias-Signatur ersetzt beim Schreiben von diesem Alias die Konto-Signatur; eine geleerte Signatur bleibt leer.
- **Konten aus der KI-Sortierung nehmen:** Unter *Einstellungen → KI & Sync → Triage-Scan* bestimmt *In KI-Sortierung einbeziehen* je Konto, ob Scans und Archiv-Aufträge es berücksichtigen. Neue Konten sind einbezogen; ein ausgenommenes Konto bleibt ausgenommen, normale Mail-Aktionen (z. B. als gelesen markieren) bleiben erlaubt.
- **Archivieren aus einem bestimmten Ordner:** *Archiv & Aufräumen* bietet neben *Posteingang* und *Alle Ordner* den Bereich *Ordner* mit Ordnerauswahl und *Unterordner einbeziehen* sowie das Feld *Höchstens Mails* (Standard 200, bis 1000).
- **Kalender-Abos und CalDAV/CardDAV pausieren und einfärben:** In den Kalender-Einstellungen hat jedes iCal-Abo, jeder CalDAV-Kalender und jedes CardDAV-Adressbuch einen Schalter *Synchronisieren*; Abos und CalDAV-Kalender bekommen zusätzlich eine Farbauswahl. Pausierte Quellen behalten ihre Termine bzw. Kontakte, werden aber nicht mehr aktualisiert.
- **KI-Antwortentwürfe kennen deine Termine:** *Antwort entwerfen* gibt der KI deine belegten Zeiten der nächsten 14 Tage mit (nur Datum und Uhrzeit – keine Titel, Teilnehmer, Orte oder Beschreibungen; ausgeblendete und abgelehnte Termine bleiben weg), damit vorgeschlagene Termine nicht kollidieren.
- **Aufgeräumt:** Die nie wählbare Archiv-Option „Backup + Lokale Ordner“ und ungenutzte Einstellungen (`syncDays`, `googleCalendar.calendarIds`) sind entfernt; ältere `config.json`-Dateien laden weiterhin.

## 0.7.21 (2026-11-23)

### KI-Hilfe direkt im Antwort- & Verfassen-Fenster (`✨ KI-Hilfe`)
- **Direkter KI-Assistent im separaten Verfassen-/Antwort-Fenster (Desktop & Handy):** Neuer **`✨ KI-Hilfe`**-Button direkt in der Betreff-Zeile öffnet eine kompakte KI-Leiste mit freiem Anweisungsfeld (z. B. *„kurz zusagen, ab 15 Uhr passt“*) und Anzeige des aktiven lokalen/Cloud-Modells.
- **1-Klick-Schnellaktionen:** *Antwort entwerfen* (nutzt bei Reply automatisch Originalmail + gesamten Konversations-Thread), *Verbessern*, *Kürzer*, *Formeller*, *DE ⇄ EN* (Übersetzung inkl. Betreff) und *Prüfen* (Prüfhinweise zu offenen Fragen, Tonfall & vergessenen Anhängen).
- **Saubere Übernahme & 1-Klick-Rückgängig:** *Übernehmen* ersetzt ausschließlich den eigenen Antworttext (Signatur und zitiertes Original bleiben im WYSIWYG- und Text-Editor vollständig erhalten), *Einfügen* ergänzt an der Cursorposition, und *↶ KI-Text rückgängig* stellt den vorherigen Entwurf jederzeit wieder her.

## 0.7.20 (2026-11-23)

### Korrekter `Sent`-Ordner (RFC 6154 Special-Use) & sofortige Anzeige gesendeter Mails
- **RFC-6154-Special-Use hat Vorrang (`FindFolderByType`):** Wenn ein Postfach mehrere gleichartig benannte Ordner besitzt (z. B. altes `Gesendet` neben dem offiziellen Server-Ordner `Sent` bzw. `Gesendete Objekte` mit `\Sent`-Flag), wählt PostDive jetzt zuverlässig den vom IMAP-Server deklarierten Special-Use-Ordner (`\Sent`, `\Drafts`, `\Trash`, `\Junk`, `\Archive`) statt den alphabetisch ersten Namen.
- **Gesendete Mails sofort sichtbar (`appendToSentFolder`):** Nach dem Versand (direkt und aus dem Offline-Postausgang) wird die per `IMAP APPEND` im `Sent`-Ordner abgelegte Kopie direkt im lokalen SQLite-Cache gespeichert, sodass sie ohne Warten auf den nächsten Hintergrund-Sync sofort in *Gesendet* und im Konversations-Thread erscheint.

## 0.7.19 (2026-11-23)

### Zielkalender-Auswahl beim Annehmen von `.ics`-Einladungen (inkl. Google Calendar & CalDAV)
- **Kalender-Auswahl direkt im `.ics`-Einladungsbanner (Desktop & Handy):** Bei mehreren schreibbaren Kalendern zeigt das Einladungsbanner jetzt ein `Kalender:`-Dropdown für *Zusagen*, *Vielleicht* und *Nur übernehmen*.
- **Intelligente Vorauswahl:** PostDive wählt automatisch den passenden schreibbaren Kalender vor (1. Kalender, in dem der Termin bereits liegt, 2. passender Kalender zur Empfänger-Mail/Domain wie `acme.example` → `Alex Muster (Acme GmbH)`, 3. zuletzt gewählter Kalender, 4. erster externer Kalender statt lokalem `Persönlich`).
- **Direkter Sync in Google Calendar & CalDAV:** `ImportICSBytes` und `RespondMessageICS` schreiben Einladungen jetzt direkt in den gewählten Google-Kalender (via `events.import` mit `iCalUID` zur Duplikat-Vermeidung) oder per CalDAV-PUT statt immer nur in den lokalen Kalender `Persönlich`.

## 0.7.18 (2026-11-23)

### Kalender-Tagesansicht (24h-Zeitleiste) mit roter Jetzt-Linie
- **Neue Ansicht `Tag` / `Day` (`Monat | Woche | Tag | Agenda`):** Echte 24-Stunden-Zeitleiste (`00:00–24:00`, `1 px = 1 Min.`) mit proportionalen Terminblöcken, automatischer Nebeneinander-Anordnung bei überschneidenden Terminen, Ganztags-Leiste oben, direktem Klick in freie Stunden zum Anlegen neuer Termine sowie automatischem Scroll zur aktuellen Uhrzeit (heute) bzw. zum ersten Termin.
- **Minutengenaue rote Jetzt-Linie:** Bei Ansicht des heutigen Tages zeigt eine rote horizontale Linie mit Punkt und rotem Uhrzeit-Badge (`HH:MM`) die aktuelle Uhrzeit an und wandert jede Minute live mit (ohne Klicks auf darunterliegende Termine zu blockieren). Auch die Wochenansicht markiert die aktuelle Stunde des heutigen Tages mit einer roten Linie.
- **Schnellwechsel in die Tagesansicht:** Klick auf `+N weitere` im Monatsraster oder auf einen Tageskopf in der Wochenansicht springt direkt in die Tagesansicht des jeweiligen Tages.

## 0.7.17 (2026-11-23)

### Sichtbarer RSVP-Status bei Termineinladungen & keine doppelten Kalendereinträge
- **Status-Anzeige im `.ics`-Einladungsbanner (Desktop & Handy):** Einladungen zeigen jetzt direkt ein farbiges Status-Badge (z. B. `✓ Zugesagt · Alex Muster (Acme GmbH)`, `? Vorläufig`, `✕ Abgesagt`, `Antwort offen` oder `✓ Im Kalender`) sowie einen hervorgehobenen aktiven Antwort-Button.
- **Automatischer Abgleich mit synchronisierten Kalendern:** Der RSVP-Status wird aus Google Calendar (`attendees[].responseStatus`), CalDAV (`PARTSTAT`), direkt in PostDive gegebenen Antworten sowie dem `.ics`-Anhang ermittelt; bei bestehenden Datenbanken wird der Google-Calendar-Sync einmalig zurückgesetzt, um bestehende Einladungs-Antworten nachzuladen.
- **Keine doppelten Termine mehr in `Persönlich`:** Wenn ein Termin bereits in einem synchronisierten externen Kalender (z. B. Google Calendar) vorhanden ist, dupliziert *Zusagen* / *Vielleicht* ihn nicht mehr zusätzlich in den lokalen Kalender `Persönlich`, und der Button *Nur übernehmen* wird ausgeblendet. Bei *Absagen* wird eine eventuell vorhandene lokale Kopie aus `Persönlich` entfernt.

## 0.7.16 (2026-11-23)

### Schneller Pull-to-Refresh & genauer Fokus-Zähler
- **Deutlich schnelleres Aktualisieren (`SyncQuick` + paralleler Multi-Account-Sync):**
  - Pull-to-Refresh und `↻` synchronisieren jetzt zuerst parallel alle Posteingänge (bzw. den gerade geöffneten Ordner + INBOX) ohne redundantes `IMAP LIST` und ohne 20-Mail-Body-Prefetch bei unverändertem Postfach — der Lade-Spinner beendet sich damit nach ~1–2 Sekunden statt 20–45 Sekunden.
  - Sekundärordner & Backfill laufen direkt danach nicht-blockierend im Hintergrund weiter und aktualisieren Badges live.
  - `SyncNow` und `SyncInboxes` synchronisieren mehrere Konten jetzt parallel statt nacheinander.
- **Genauer Fokus-Badge (`focusCount` vs. `unreadCount`):** Der Badge neben **Fokus (Ungelesen & ★)** zeigt jetzt exakt die Anzahl der Mails, die beim Öffnen tatsächlich in Fokus liegen (Ungelesene der letzten 14 Tage + ★-Mails — z. B. `1` bei einer markierten Mail), während Dock-/Tray-Zähler weiterhin nur ungelesene Mails zählen.

## 0.7.15 (2026-11-23)

### Korrekter Fokus-Ungelesen-Zähler (14-Tage-Fenster)
- **Fokus-Badge stimmt jetzt mit Fokus überein ([internal/nativeui/state.go](internal/nativeui/state.go)):** `unreadCount()` zählt wieder gezielt die ungelesenen Mails in **Fokus (Ungelesen & ★)** (letzte 14 Tage, ohne Papierkorb/Spam) und wird auch beim Wechsel in andere Ordner laufend im Hintergrund aktualisiert — statt ältere (> 14 Tage) ungelesene Ordner-Zähler aus `INBOX` & Unterordnern auf den Fokus-Badge zu addieren.

## 0.7.14 (2026-11-23)

### Dezentere Versionsanzeige (Handy & Desktop)
- **Kleine, zurückhaltende Versionsnummer:** Auf dem Handy ([internal/nativeui/phone.go](internal/nativeui/phone.go)) wird die Versionsnummer jetzt nicht mehr im großen 22pt-Fett-Titel gerendert, sondern klein (`10.5pt`) und gedimmt hinter **PostDive** (zugleich entfällt der leere linke Platzhalter auf dem Startbildschirm). Auf dem Desktop ([internal/nativeui/views_chrome.go](internal/nativeui/views_chrome.go)) sowie in Einstellungen und Hilfe ist die Versionsnummer ebenfalls kleiner (`9.5–10.5pt`) und dezenter gestaltet.

## 0.7.13 (2026-11-22)

### UI-Versionsanzeige, Lokale-KI-Doku (MTPLX / Inkling 2 Mini) & Komplett-Review-Fixes
- **Versionsnummer direkt in der UI:** PostDive zeigt jetzt die aktuelle Version (`v0.7.13`) dezent direkt hinter **PostDive** in der Desktop-Toolbar, im Handy-Header, im `☰`-Menü sowie im Einstellungs- und Hilfe-Dialog.
- **Lokale KI mit MTPLX & Inkling 2 Mini dokumentiert (`docs/LOCAL_AI.md`):** Neue deutsch-/englischsprachige Anleitung zu `brew install youssofal/mtplx/mtplx`, `mtplx --version`, `mtplx serve --model Youssofal/Inkling-2-Mini-MTPLX-Optimized-Speed`, PostDive-Konfiguration auf `http://127.0.0.1:8000/v1`, Ollama sowie Hinweis zu `mtplx connect opencode` für OpenCode / T3 Code.
- **Lokale KI & Copilot-Synchronisierung:**
  - *Zusammenfassen / Entwurf / Termin / Kontakte* im Inspector übernehmen jetzt den in der Copilot-Seitenleiste gewählten Provider & das gewählte Modell (`AnalyzeRequest.Backend`/`Model`).
  - Streaming-Chat (`ChatStream`) beherrscht jetzt ebenfalls den automatischen Retry ohne `response_format=json_object` (inkl. `guided decoding`/`llguidance`-Erkennung), und der Copilot fällt automatisch ohne `tools` zurück, wenn ein lokales Modell kein Function-Calling unterstützt.
  - `openaicompat` unterstützt jetzt `OPENAICOMPAT_API_KEY` direkt in den Einstellungen, lokale `openaicompat`-Endpoints werden in der Hilfe korrekt als *Lokal (0 Cloud-Tokens)* erkannt, und die Copilot-Seitenleiste erhält einen `↻`-Button zum Nachladen von Modellen.
  - In den Einstellungen bleiben Endpoints pro Provider erhalten, `ListModelsFor` nutzt gespeicherte API-Keys und zeigt Modell-Ladefehler inline an, und beim Speichern synchronisiert sich die Copilot-Seitenleiste sofort.
- **Mail-Engine, MIME & IMAP-Robustheit:**
  - RFC-2231-Fallback-Parser (`parseLooseMIMEParams`) berücksichtigt jetzt Semikolons in Anführungszeichen, `charset'lang'value`-Präfixe, numerisch sortierte `*0*`/`*1*`-Fortsetzungen und gibt erweiterten Dateinamen Vorrang; auch `ExtractInlineImage(s)` nutzt den toleranten `Content-Type`-Parser.
  - `EmptyTrash` & `EmptySpam` nutzen jetzt den pro-Account-Sync-Lock; `MarkSpam`, Spam-Filterregeln und Host-Archivierung setzen vor dem Verschieben konsistent `\Seen`; Rückgängig (`⌘Z`) stellt bei zuvor ungelesenen Mails im Papierkorb/Spam das `\Unseen`-Flag wieder her (`RestoreUnread`).
  - `watchIMAPCtx` schließt blockierende IMAP-Sockets bei `SetWorkersPaused(true)` sofort, `io.EOF` wird als transienter Netzabbruch erkannt, und `Junk E-Mail` / `Bulk Mail` werden zuverlässig als Spam-Ordner klassifiziert.
  - Büroklammer-Symbol in der Mailliste (Desktop & Handy) für Mails mit Anhängen (`HasAttachments`), scrollbare Anhang-Leiste bei vielen Anhängen, CSV/TSV-Tabellenvorschau & Monospace-Textvorschau in der Anhang-Vorschau.
- **Editor, Mobil-UX & Feinschliff:**
  - WYSIWYG-Editor: `Return`-`<p>`-Normalisierung läuft nach der Browser-Mutation mit exakter Cursor-Positionierung; `Shift+Return` sorgt am Absatzende verlässlich für den Sentinel-`<br>`; Signatur-Schutz beschneidet Markierungen sauber statt den gesamten Mailtext zu leeren (erhält `⌘Z` Undo); Paste-Sanitizer nutzt `DOMParser` ohne spekulative Bild-Requests; `⌘↩` und `⌘S` (Entwurf speichern) funktionieren auch mit aktivem WYSIWYG-Editor; `a`/`Shift+R` (Allen antworten) und `f` (Weiterleiten) als Tastenkürzel ergänzt.
  - Android/Mobil-Lifecycle: Race-freie Worker-Pause/Resume-Serialisierung (`pauseMu` + Timer-Generation), WLAN↔5G-Handoff-Reconnect, thread-sicheres `uiLang()` für WorkManager-Benachrichtigungen, automatisches Zurückspringen aus dem Handy-Reader nach Entfernen einer Mail, *Verschieben*-Button in der Handy-Auswahlleiste und `✕`-Button in der Undo-Leiste.
  - Ungelesen-Zähler & Ordner: Fokus zählt nur noch tatsächlich ungelesene Mails, Papierkorb & Spam zeigen keine Ungelesen-Badges mehr, globale Ungelesen-Zahl kommt aus den Ordnerzählern ohne Papierkorb/Spam/Entwürfe/Gesendet, und *Weitere Ordner* summiert auch eingeklappte Unterordner.

## 0.7.12 (2026-11-22)

### KI-Fallback bei Servern ohne `response_format: json_object` (z. B. MTPLX)
- **Automatischer Retry ohne `response_format` (`internal/ai/anyllm.go`):** Lehnt ein lokaler OpenAI-kompatibler Server (wie `mtplx serve` ohne optionales `llguidance`) `response_format: {"type": "json_object"}` mit `400 Bad Request` ab, wiederholt PostDive die Anfrage automatisch einmal ohne `response_format` und wertet die JSON-Antwort des Modells normal aus.

## 0.7.11 (2026-11-22)

### Gelöschte Mails automatisch als gelesen markieren
- **Kein Ungelesen-Zähler mehr im Papierkorb:** Beim Verschieben von Mails in den Papierkorb (Einzel-Löschen, Mehrfachauswahl/Batch, Wischen auf dem Handy sowie Filterregeln mit Ziel Papierkorb) setzt PostDive jetzt vor dem IMAP-`MOVE`/`COPY` automatisch das `\Seen`-Flag (`Read: true`), sodass gelöschte ungelesene Mails nicht mehr als ungelesen im Papierkorb liegen bleiben.

## 0.7.10 (2026-11-22)

### Fixierte Anhang-Leiste, robusteres MIME-Parsing & Return vs. Shift+Return
- **Fixierte Anhang-Leiste am unteren Rand (wie Thunderbird):** Auf dem Desktop werden Anhänge jetzt außerhalb des Scroll-Bereichs fest am unteren Rand der Leseansicht angezeigt (inkl. Büroklammer-Badge im Mail-Header, Gesamtgröße sowie direktem Vorschau- und Download-Button) — damit verschwinden Anhänge nie mehr unter langen Mails oder Signaturen. Auf dem Handy erscheinen Anhänge direkt über dem Mailtext.
- **Robusteres MIME-Anhang-Parsing & RFC-2231-Ausgabe (`internal/mailengine/mime.go`):** Fallback-Parser für ungewöhnlich formatierte `Content-Disposition`/`Content-Type`-Header (inkl. unquotierte Dateinamen mit Leerzeichen & RFC-2231-`filename*0`/`filename*1`-Fortsetzungen) sowie saubere `mime.FormatMediaType`-Ausgabe bei ausgehenden Anhängen.
- **Klarer Unterschied zwischen `Return` und `Shift+Return` im Editor:** `Return` erzeugt jetzt im WYSIWYG-Editor zuverlässig einen neuen Absatz (`<p>` mit sichtbarem Absatzabstand `0.75em` und sauberem `margin:0 0 10px 0` im ausgehenden HTML), während `Shift+Return` gezielt einen weichen Zeilenumbruch (`<br>` ohne Absatzabstand) einfügt.

## 0.7.9 (2026-11-22)

### Android-Hintergrund-, Standby- & Offline-Sync-Fix (`no such host`)
- **IMAP IDLE bei Hintergrund / Suspend / Offline sauber pausieren (`SetWorkersPaused`):** Auf Android blockiert die System-Firewall (`netd` / App Standby / Doze) Netzwerk & DNS, sobald die App im Hintergrund liegt — bisher liefen die IMAP-IDLE-Worker trotzdem weiter, liefen in `dial tcp: lookup …: no such host`, zeigten einen roten Sync-Fehler-Banner und schliefen bis zu 60 s im Backoff. Jetzt pausiert PostDive alle IDLE- und Perioden-Worker sofort bei `OnSuspend` sowie im Offline-Zustand (und startet beim Headless-WorkManager-Wake keine dauerhaften IDLE-Sockets).
- **Sofortiger Reconnect bei Rückkehr in den Vordergrund & Netzwechsel:** Bei `OnResume` / `OnDidBecomeActive` und `mygo.Network.OnChanged` wartet PostDive kurz (500 ms auf Mobilgeräten), bis Android Netzwerk & DNS wieder freigibt, räumt alte transiente Netz-/DNS-Fehler auf und verbindet IMAP IDLE sofort ohne Backoff neu.
- **Transiente Mobil-DNS-Wiederholung & Offline-Anzeige:** `dialIMAP` wiederholt auf Android/iOS einen einmaligen transienten DNS-/Netz-Fehler nach 1,5 s automatisch (z. B. beim WLAN↔5G-Wechsel), und bei fehlendem Netz zeigt die App einen ruhigen *Offline — warte auf Netzwerkverbindung*-Hinweis statt roter `no such host`-Fehlermeldungen.

## 0.7.8 (2026-11-22)

### „Alle auswählen“ (Mark All), verbesserte Auswahlleiste & Spam leeren
- **Select-All-Checkbox & `⌘A`:** In der Kopfzeile der Mailliste sitzt jetzt linksbündig über den Zeilen-Checkboxen eine 3-Zustands-Auswahlbox (leer / teilweise / alle), mit der alle sichtbaren Mails per 1-Klick oder `⌘A` ausgewählt und wieder abgewählt werden können.
- **Unabgeschnittene Batch-Aktionsleiste:** Die Auswahlleiste bei markierten Mails ist jetzt kompakt zweizeilig aufgebaut (*Zeile 1:* `X / N markiert` + `Alle`/`Keine` + `✕`; *Zeile 2:* Quick-Regel, Gelesen, Stern, Archivieren, Verschieben, Papierkorb inkl. Bestätigungshervorhebung), sodass auch in schmalen Maillisten nichts mehr abgeschnitten wird.
- **„Spam leeren“ (Desktop & Handy):** Im Spam-/Junk-Ordner gibt es analog zu *Papierkorb leeren* jetzt direkt im Header eine 2-Klick-Aktion **Spam leeren** (`EmptySpam`), die den gesamten Spam-Ordner sicher nach Rückbestätigung auf dem IMAP-Server und lokal leert.

## 0.7.7 (2026-11-22)

### Einstellungen in fachliche Tabs gruppiert (Desktop & Handy)
- **5 übersichtliche Bereiche statt langer Scroll-Liste:** Der Einstellungsdialog ([internal/nativeui/settings_view.go](internal/nativeui/settings_view.go)) ist jetzt über eine fixierte Tab-Leiste unter dem Titel in fünf fachliche Tabs gegliedert:
  1. **Allgemein** (*Darstellung & Sprache, Lesen, Archiv*)
  2. **Verfassen** (*Undo-Send, Entwurf Auto-Save, Textbausteine / Vorlagen*)
  3. **Ordner** (*Kompakte Ordneransicht, Postfach-Auswahl, immer sichtbare Ordner & aufgeklappte Unterordner beim Start*)
  4. **Web & Bilder** (*Erlaubte Bild-Absender, Browser-Vorschau Split-Panel & Auto-Link-Regeln*)
  5. **KI & Sync** (*KI-Assistent, Triage-Scan, API-Schlüssel & verschlüsselter LAN-QR-Geräte-Transfer*)
- **Desktop & Mobil:** Auf dem Desktop als kompakte Segmented-Tab-Leiste, auf dem Handy als umbrechende Pill-Tabs; jeder Tab startet sauber am Anfang gescrollt, und bei einem Validierungsfehler im Triage-Bereich springt der Dialog beim Speichern automatisch in den Tab *KI & Sync*.

## 0.7.6 (2026-11-22)

### Kompakte Ordner-Seitenleiste (Desktop & Handy)
- **Weniger genutzte Ordner im „Weitere Ordner“-Block einklappen:** Pro Postfach werden standardmäßig nur **INBOX** (mit Unterordnern) sowie Ordner angezeigt, in die aktive Filterregeln eingehende Mails verschieben oder kopieren. Alle übrigen Ordner (*Archiv, Entwürfe, Gesendet, Papierkorb, Spam, Vorlagen* usw.) liegen platzsparend eingeklappt unter **„Weitere Ordner (N)“** (mit Ungelesen-Zähler ohne Papierkorb/Spam) und lassen sich bei Bedarf per 1-Klick aufklappen — so sind auf Handy und Desktop alle Accounts ohne ständiges Scrollen im Blick.
- **Einstellungen & Handy-Konten:** In den Einstellungen (*Ordner in der Seitenleiste*) lässt sich die kompakte Ansicht ein-/ausschalten sowie pro Postfach manuell festlegen, welche Ordner immer sichtbar bleiben (`app.compactFolders`, `app.pinnedFolders`). Auf dem Handy sind zudem die Konto-Überschriften bei mehreren Konten direkt ein-/ausklappbar.
- **Dokumentation aktualisiert:** Kompakte Ordneransicht sowie natives OpenPGP & Regeleditor in `README.md`, `docs/ARCHITECTURE.md` und `docs/index.html` aufgenommen.

### Star/Unstar View-Refresh-Fix
- **Sofortige Aktualisierung bei Einzel- & Bulk-Star/Unstar (+ Undo):** `PerformMessageAction`, `PerformBatchAction` und `PerformUndo` aktualisieren den Markierungs- und Gelesen-Status jetzt sofort im Speicher, laden eine geöffnete Mail nach Bulk-Aktionen nach, leeren die Mehrfachauswahl nach Bulk-Star/Unstar und entfernen eine gelesene Mail beim Entsternen in **Fokus (Ungelesen & ★)** sofort aus der Fokus-Liste (kein Hängenbleiben über `keepOpenMail`).

## 0.7.5 (2026-11-21)

### Security-Hardening & OpenPGP / S/MIME
- **WKD/VKS SSRF-, Redirect- & Key-Poisoning-Schutz (`internal/pgp`):** Strikte E-Mail-/Domain-Validierung, URL-Escaping, HTTPS-only-Redirects, Blockierung privater/lokaler IPs (`newSafePGPHTTPClient`) sowie Prüfung, dass online geladene Keys keine Privatschlüssel enthalten, weder abgelaufen noch widerrufen sind und exakt zur angefragten E-Mail-Adresse passen.
- **Krypto Fail-Closed (`applyOutgoingSecurity` & `resolveOutgoingCryptoTech`):** Verschlüsselung oder explizites Signieren fällt niemals still auf Klartext oder eine andere Technologie zurück; sinnvolle Auto-Priorisierung anhand eigener Identitäten und Empfänger-Schlüssel.
- **OpenPGP-Compliance & Passphrasen:** Passphrase-Verschlüsselung privater Schlüssel im `secretstore` (inkl. optionalem Passwortfeld bei Schlüsselerzeugung), Key-Expiration-/Revocation-/Subkey-Prüfung, deterministische UserID-Reihenfolge, vollständiges Löschen aller Alias-Keychain-Einträge, `Trusted=false` bei Absender-Mismatch, MIME-dekodiertes Inline-PGP (Base64/Quoted-Printable), Sign-then-Encrypt-Prüfung (inneres `multipart/signed`), Schutz vor HTML-Spoofing bei Inline-PGP und asynchrone Key-/Zertifikatsimporte ohne UI-Blockade.

### Zuverlässigkeit, Filter-Engine & IMAP/SQLite
- **Undo Send & Draft Auto-Save:** Mehrfache gleichzeitige Undo-Send-Queue (kein Überschreiben), automatischer Flush/Draft-Backup beim Beenden der App, Wiederherstellung im Editor (oder Entwurfs-Backup) bei Sendefehlern, Session-Guard (`composeSessionSeq`) gegen Auto-Save-Races, Idle-Auto-Save-Ticker sowie nicht-blockierendes Auslesen des WebView-Editors.
- **Filter-Engine & Regeleditor:** Atomares In-Place-Umbenennen mit Erhalt der Regel-Priorität und Duplikatschutz, SQLite-Transaktionen (`BeginTx`) für `UpsertFilter`/`ReorderFilter`, Live-Filter-Unterstützung für `copyToFolder`, `junk` und Body-/Header-Prefetch bei neuen Mails, paginierter Filterlauf (>500 Mails) mit mehreren Kopierzielen, sicheres `uidExpungeIMAP` ohne blindes Löschen fremder `\Deleted`-Mails, HTML-Body-Fallback, Regex-Cache, `BeginsGrouping`/`EndsGrouping`-Auswertung, per-Account ↑/↓-Sortierung sowie Vorschau-Hinweis bei Body-/Header-/Anhang-Regeln.
- **Anhänge, `.eml` & Preview:** `UIDVALIDITY`- & 50-MB-Größenprüfung beim Body-Abruf/EML-Export, expliziter Fehler statt stiller 32-MB-Kürzung und striktes `partName`-Matching in `ExtractAttachment`, UTF-8-sicheres Kürzen von Dateinamen & Textvorschauen, Request-`seq`-Guard & Texture-Cleanup sowie Fehleranzeige und Mobil-Header-Fix im Vorschau-Modal.

### Compose WYSIWYG Polish
- **Gehärteter Paste-Sanitizer & Clipboard:** Entfernt `on*`-Handler, `javascript:`-URLs, `iframe`/`svg`/`object`/`form` und `data-mdv-*`, bevorzugt strukturierte HTML-Tabellen (Excel/Confluence) vor Begleit-PNGs und erkennt Finder-Datei-Pastes zuverlässig.
- **Editor- & Signatur-Feinschliff:** Bild-Selektion (`selImg`) wird beim Tippen/Cursorwechsel sauber aufgehoben, `⌘A`+Backspace schützt die Signatur, eigene Tabellen-Styles in Signaturen/Forwards bleiben erhalten und helle Dark-Mode-Schriftfarben werden für helle Empfänger-Postfächer bereinigt.

## 0.7.4 (2026-11-21)

### Natives OpenPGP (PGP/MIME & Inline PGP)
- **Neues reines Go-OpenPGP-Paket ([internal/pgp](internal/pgp)):** Komplette OpenPGP-Unterstützung ohne externes `gpg` (RFC 3156 `multipart/signed` & `multipart/encrypted` sowie Inline-PGP & Clearsigned-Nachrichten).
- **Schlüsselverwaltung & OS-Schlüsselbund:** Eigene Schlüssel erzeugen (RSA-3072), `.asc`/`.gpg`-Schlüssel (privat & öffentlich, inkl. Passphrase-Schutz) per Datei oder Textblock importieren, Public Keys per 1-Klick kopieren sowie Empfänger-Keys direkt über **WKD / `keys.openpgp.org`** nachladen. Private Keys liegen ausschließlich im System-Schlüsselbund (`secretstore`).
- **Lesen & Verfassen:** Automatische PGP/MIME- und Inline-PGP-Entschlüsselung & Signaturprüfung (inkl. Absender-Adressabgleich) in der Leseansicht, Compose-Auswahl (`Auto` / `S/MIME` / `OpenPGP`) sowie automatische PGP-Vorauswahl beim Antworten auf PGP-verschlüsselte Mails.

### Regeleditor & Filter-Engine
- **Filter-Matching-Fix (`matchFilterAgainstMessage`):** Übergibt jetzt auch Nachrichtentext (`body`), `cc`/`toOrCc`, Mail-Header (`header`) und Anhänge (`attachment`) an die Filter-Engine.
- **Erweiterter Regeleditor:** Lokalisierte Feld- & Operator-Dropdowns (inkl. `cc`, `toOrCc`, beliebiger Mail-Header, Anhang-Name, `isEmpty`/`isNotEmpty`, Regex `regex`/`notRegex`), Account-Ordner-Picker für *Verschieben* und *Kopieren*, Aktionen für *Als Spam markieren* & *Weitere Regeln stoppen*, Live-Treffervorschau auf geladene Mails, Anzeige erkannter Regelkonflikte (`FindFilterIssues`) sowie ↑/↓-Sortierung der Regel-Priorität.

## 0.7.3 (2026-11-21)

### Verfassen, Anhänge & Konten-Komfort
- **Draft Auto-Save:** Geänderte Entwürfe werden automatisch im konfigurierbaren Intervall (Standard 25 s; 15 s / 25 s / 60 s / Aus) still in den Entwürfe-Ordner gesichert, ohne das Compose-Fenster zu schließen.
- **Senden rückgängig machen (Undo Send):** Konfigurierbare Sendeverzögerung (Standard 5 s; Sofort / 5 s / 10 s / 20 s) mit Countdown-Leiste inkl. *„Senden abbrechen“* (stellt den vollständigen Entwurf wieder im Editor her) und *„Jetzt senden“*.
- **„Anhang vergessen?“-Warnung:** Prüft beim Senden den neu geschriebenen Text (ohne Zitate und Signatur) auf Stichworte wie *Anhang / anbei / attached*, solange keine Datei angehängt ist, und bietet direkt *„Datei wählen…“* oder *„Trotzdem senden“*.
- **Textbausteine / Vorlagen:** Wiederverwendbare Snippets (optional mit Betreff) in den Einstellungen verwalten sowie im Compose-Fenster direkt aus aktuellem Text speichern und am Cursor einfügen.
- **HTML-Signatur & Position:** Optionale eigene HTML-Signatur pro Konto (inkl. Button *„Aus Text erzeugen“* & Sanitizer) sowie Wahl der Signatur-Position bei Antworten (*Über Zitat* vs. *Unter Zitat*).
- **In-App-Anhang-Vorschau & `.eml`-Export:** Bilder, Text-/Code-/CSV-/JSON-/`.ics`-Dateien und eingebettete `.eml`-Nachrichten (`message/rfc822`) direkt in der App ansehen, PDFs schnell öffnen und komplette Mails in Leseansicht (Desktop & Phone) als `.eml` in `~/Downloads` sichern.

## 0.7.2 (2026-11-21)

### Desktop WYSIWYG Compose-Editor
- **Toolbar & Aktive Formatierung:** Optisch abgesetzte Werkzeugleiste mit deutlich erkennbaren Button-Flächen, Hover-/Aktiv-Hervorhebung (`updateFormatStates` + Absatz-Dropdown-Sync), Rückgängig/Wiederholen-Buttons (`↶` / `↷`), Trennlinie (`―`) sowie Vorausfüllung bestehender Link-URLs.
- **Bilder selektieren, skalieren & löschen:** Klick auf eingebettete Bilder im Text markiert diese mit Akzentrahmen, Drag-Handle an der unteren rechten Ecke sowie kontextueller Bild-Leiste (`25%`, `50%`, `75%`, `100%`, `−`/`+`, Pixelgröße, Löschen-Button und `Entf`/`Backspace`). Temporäre Editor-Klassen werden beim Versand sauber bereinigt.
- **Signatur- & Paste-Schutz:** Signaturen (`[data-mdv-sig="1"]`) erhalten im Dark Mode lesbaren `--muted`-Kontrast, sind im Editor gegen versehentliches Überschreiben/Hineinfallen von Bildern geschützt (`contenteditable="false"`, beim Versand entfernt) und eingefügtes HTML übernimmt durch `sanitizePastedHTML` sauber die Editor-Farben statt fremder Hintergrund-/Textfarben.

## 0.7.1 (2026-11-21)

### Zuverlässigkeit, Protokolle & Sicherheit
- **Offline-Postausgang (Outbox) UI & Lifecycle:** Postausgangs-Status (`queued` / `failed` mit Fehlermeldung, Draft-Bereinigung nach Versand, dauerhafte SMTP-Fehlererkennung), Warn-Toast „Offline – in Postausgang eingereiht“ sowie Desktop- & Phone-Postausgangs-Modal mit *Alle jetzt senden* und *Verwerfen*.
- **CalDAV & CardDAV 2-Wege-Sync:** Automatische `/.well-known/{caldav,carddav}` + `PROPFIND`-Sammlungserkennung, CalDAV Event-Writeback (`PUT` / `DELETE`), CardDAV-Adressbücher inkl. Kontakt-`PUT`/`DELETE`, Entfernung remote gelöschter Kontakte sowie UI-Event nach Sync.
- **IMAP-Stabilität:** Socket-Deadlines (`context.AfterFunc`) gegen hängende Verbindungen, Ordner umbenennen & löschen (unter Beachtung von Server-Trennern und Special-Use-Schutz), `OR (Subject, From)` + ASCII-Suchfallback bei `BADCHARSET`, verlässlicher `lastFull`-Retry nach Sync-Fehlern.
- **Verschlüsselte Secrets auf Linux & Windows:** Linux (`secret-tool`/libsecret + AES-256-GCM) und Windows (DPAPI `CryptProtectData` + AES-256-GCM) statt unverschlüsseltem `secrets.json`.
- **S/MIME & OpenPGP-Hinweis:** Signatur-Zertifikat-vs-Absender-Abgleich (`SignerAddressMismatch`), automatische S/MIME-Verschlüsselung beim Antworten falls Empfängerzertifikat vorliegt, Identitätsbereinigung beim Kontolöschen sowie sauberer PGP/MIME Phase-2-Hinweis ohne irreführenden S/MIME-Importdialog.
- **KI, Archiv & Konfig:** `gemini-2.5-flash` Standardmodell, `<postdive_instructions>` Prompt-Wrapper, `.postdive-index.json` (mit Legacy-Fallback).

### Desktop, Compose & Mobile Parität
- **1-Klick Newsletter-Abmeldung:** `List-Unsubscribe` (`https://`, RFC 8058 One-Click POST, `mailto:`) direkt in Desktop- & Phone-Leseansicht.
- **Compose-Feinschliff:** Kontakte-Auswahl (`Kontakte…`) direkt am *An*-Feld, `cid:`-Inline-Bilder in HTML-Weiterleitungen & Entwürfen im WYSIWYG-Editor, Live-Theme-Aktualisierung im offenen Editor, quoted-Komma-Fix in Autocomplete (`"Nachname, Vorname"`).
- **Kalender-Erinnerungen & Layout:** Erinnerungen ignorieren ausgeblendete Kalender; Seitenleiste, Copilot, Benachrichtigungen und Splitter-Breiten bleiben persistent gespeichert.
- **Phone / Android Parität:** Sprache, Design & HTML-Einfärbung in den Phone-Einstellungen, „Auf Server suchen“, „Alle gelesen“, „Papierkorb leeren“, „Neuer Ordner…“, Kalender-Suche & -Filter, Postausgang-Zugriff, Stern/Quick-Rule/Abmelden im Aktionsmenü sowie Outbox-Flush & Kalender-Sync im Android-WorkManager.

## 0.7.0 (2026-11-21)

- **Android & Phone:** Long-Press Mehrfachauswahl (Stern, Gelesen, Archiv, Löschen), Mobile-Fixes für Kontakte, Kalender, Anhänge und Verfassen.
- **Fokus & Markieren:** Ansicht *Fokus (Ungelesen & ★)* hält gesternte Mails oben angeheftet; Stern-Aktionen in Liste, Leiste und Batch-Menü.
- **Desktop HTML-WYSIWYG-Editor:** Rich-Text-Editor mit Copy & Paste von Inline-Bildern (`cid:` `multipart/related`), bearbeitbaren HTML-Tabellen, Drag & Drop sowie Zwischenablage-Anhängen.
- **Lokale KI & Ordner-Persistenz:** Live-Modell-Dropdown in Einstellungen & Copilot (u. a. Ollama mit `inkling-2-mini`), dauerhaft gespeicherte Ordner- & Konto-Klappzustände.

## 0.6.1 (2026-11-21)

- **Keine falschen Sync-Fehler mehr:** Ein manueller Abgleich (Ziehen zum Aktualisieren, Sync-Knopf, erster Abgleich eines neuen Kontos) läuft im Hintergrund zu Ende, auch wenn er länger dauert als die Anzeige wartet; dann erscheint „Synchronisierung läuft im Hintergrund weiter“. Ein abgebrochenes Warten – oder eine von Android beendete Hintergrund-Aufgabe – markiert das Konto nicht mehr mit „context deadline exceeded“.
- **Android:** Die Einstellungen zeigen keinen Thunderbird-Import-Reiter mehr; die Reiter passen in die Bildschirmbreite.

## 0.6.0 (2026-11-20)

### Desktop
- **Tabellen in Mails:** „▦ Tabelle“ im Verfassen-Fenster übernimmt eine kopierte Tabelle (Confluence, Excel, Webseite) mit ihren Links, sonst eine leere Vorlage. Gesendet wird eine echte HTML-Tabelle; Links `[Text](https://…)` werden klickbar. Empfangene Datentabellen erscheinen in der Leseansicht als Tabelle, Layout-Tabellen von Newslettern bleiben Text.
- **Unterhaltung öffnen in…** (Knopf an der Mail): Claude Code oder der Antigravity-Agent starten im Terminal mit der Unterhaltung als Markdown-Datei und fassen sie zusammen; Antigravity (App) öffnet die Datei; für Claude (App) und alles andere liegt sie als Markdown in der Zwischenablage. Älteste Mail zuerst, Zitate früherer Mails weggelassen, verschlüsselte Mails ohne Inhalt. Die Dateien liegen nur für dich lesbar im Zustandsordner und werden nach einem Tag gelöscht. Auf dem Telefon: „Unterhaltung teilen…“.

### Android
- **Telefon-Ansicht:** ein Bildschirm nach dem anderen – Postfächer, Mail-Liste, Mail – mit der Zurück-Geste; Wischen zum Archivieren, Löschen und Gelesen-Markieren; Ziehen zum Aktualisieren; Verfassen im Vollbild. Erscheint auf Android und in Desktop-Fenstern unter 640 px Breite; Dialoge passen sich der Bildschirmbreite an.
- **Konten per QR-Code übernehmen:** „Vom Computer übernehmen (QR-Code)“ öffnet die Kamera des Systems (ohne Kamera-Berechtigung) und liest den Übertragungscode, den der Computer unter *Einstellungen → Geräte-Übertragung* zeigt.
- **Neue Mails im Hintergrund:** Android weckt PostDive etwa alle 15 Minuten (mit Netz); neue Mails im Posteingang erscheinen als Benachrichtigung – jede einmal, und keine, die du in der geöffneten App schon gesehen hast.
- **Passwörter im Android-Keystore:** Zugangsdaten liegen in einer Datei, die mit einem vom Android-Keystore geschützten Schlüssel (AES-256-GCM) verschlüsselt ist; eine unverschlüsselte Datei früherer Builds wird übernommen und gelöscht.
- Links und Anhänge öffnen über das System.

## 0.5.0 (2026-11-20)

### Umbau: PostDive – eigenständig, ohne Thunderbird
OmaThunder heißt jetzt **PostDive** und ist ein eigener Mail-Client: Er spricht IMAP und SMTP direkt und hält eine lokale SQLite-Kopie mit Volltextsuche. Thunderbird wird nicht mehr gebraucht.
- **Entfernt:** Thunderbird-Add-on, Native-Messaging-Host, lokale HTTP-Bridge (`bridge.json`, Token, SSE) und `docs/BRIDGE.md`. Mail-Engine, KI und Oberfläche laufen in einem Prozess (`postdive` / `PostDive.app`) und reden direkt miteinander – schneller und deutlich weniger Code.
- **Konten:** IMAP/SMTP nur über TLS oder erzwungenes STARTTLS, Anmeldung per SASL PLAIN (Umlaute im Passwort funktionieren) mit Rückfall auf LOGIN. Passwörter liegen im macOS-Schlüsselbund bzw. unter Linux in einer nur für dich lesbaren Datei. Neue Mails kommen per IMAP IDLE sofort an, ohne IDLE alle 45 Sekunden.
- **Thunderbird-Import** liest ein Profil nur lesend und übernimmt Konten, Signaturen, Kalender, Kontakte und Filterregeln (ohne Passwörter).
- **Konfiguration:** `bridge.*` entfällt; ältere Dateien laden weiter. Einstellungen liegen unter `~/Library/Application Support/postdive` bzw. `~/.config/postdive`.

### Neu
- **Unterhaltungen, neueste Mail oben:** Eine Mail öffnet sich in ihrer Unterhaltung – neuere Mails darüber, ältere darunter, zugeklappt auf Absender, Datum und Textanfang, bis du sie anklickst. Listenzeilen zeigen, wie viele Mails ihre Unterhaltung hat. Gruppiert wird über `References`/`In-Reply-To`, auch wenn Antworten vor der Mail ankommen, auf die sie antworten; deine gesendeten Antworten gehören dazu, Kopien im Papierkorb nicht. Bestehende Mails werden beim ersten Start einmal neu gruppiert.
- **KI sieht die ganze Unterhaltung:** *Zusammenfassen* und *Entwurf* bekommen bis zu 20 Mails der Unterhaltung in Lesereihenfolge statt nur der geöffneten Mail.
- **Eigene Desktop-Fenster für Verfassen & Termine:** *Neue E-Mail / Antworten / Weiterleiten* und *Neuer Termin / Termin bearbeiten* öffnen sich auf dem Desktop als eigene native Fenster mit gemerkter Position/Größe, damit das Hauptfenster beim Schreiben weiter lesbar bleibt.
- **Kalender-Verbesserungen:** Kontextbezogene Kalendersuche, Mehrfach-Kalenderfilter (persistent), Google-Kalender-OAuth2-PKCE inkl. Cloud-Console-Hilfslinks, aufklappbare Agenda-Termine mit voller Beschreibung & direkten 1-Klick-Beitreten-Buttons (Teams, Meet, Zoom, Webex, Jitsi) sowie Detail-Modal in Monats-/Wochenansicht.
- **Datenschutz & Komfort:** Dauerhafte Absender-Allowlist für externe Bilder (pro Absender im Lesebereich & in den Einstellungen), vollständiger Regel-Editor für bestehende und neue Filterregeln (inkl. 1-Klick-Vorlagen), Start-Ordner-Collapse pro Postfach, globaler Web-Vorschau-Schalter (standardmäßig aus), moderne `multipart/alternative`-HTML-Signaturen mit Rich-Text-Formatierungsleiste (`B`, `I`, `</>`, Liste) sowie klar sichtbare Text-Selektion in allen Themes.
- **S/MIME (Signieren, Prüfen, Verschlüsseln & Entschlüsseln):** `.p12`/`.pfx`-Import (private Schlüssel ausschließlich im OS-Schlüsselbund), Empfänger-Zertifikatsverwaltung (`.cer`/`.pem`/`.crt`), automatische Signaturprüfung & Entschlüsselung beim Lesen sowie Signieren & AES-256-CBC-Verschlüsselung beim Senden.
- **Gmail & Microsoft 365 XOAUTH2 + CalDAV / CardDAV:** SASL `XOAUTH2` für IMAP & SMTP mit Browser-PKCE-Flow und automatischem Token-Refresh; CalDAV-Kalender- und CardDAV-Kontakt-Sync (z. B. Nextcloud, Fastmail, Radicale).
- **Offline-Postausgang & verschlüsselter LAN-QR-Code-Transfer:** Bei Netzwerkausfall werden gesendete Mails in einer lokalen SQLite-Outbox gepuffert und alle 45 s automatisch erneut zugestellt. In den Einstellungen überträgt ein einmaliger, 3 Minuten gültiger AES-256-GCM-QR-Code Konten, Zugangsdaten & Einstellungen direkt im WLAN auf ein weiteres Gerät oder Android.
- **Archiv & Triage-Scan gehärtet:** Archiv-Kandidatensuche nutzt direkte SQL-Datums- und Statusfilter (findet alte Mails auch bei >1.000 Mails im Ordner, ignoriert Mails ohne Datum, schützt vor Symlinks); Triage-Scan sammelt ungelesene Mails zuerst, übergibt `List-Unsubscribe`-Header für 0-Token-Stage-0-Erkennung und hält verschlüsselte S/MIME/PGP-Inhalte strikt von KI-Aufrufen fern.
- **Projektseite (EN & DE):** Zweisprachige GitHub-Pages-Seite unter `docs/index.html`.

### Alltagstauglich
- **Alle Mails erreichbar:** Ordner und Suche reichen bis zur ersten Mail zurück, nicht mehr nur 30 Tage. Die Liste lädt beim Scrollen jeweils 100 weitere Mails nach, und neue Mail setzt sie nicht auf die erste Seite zurück.
- **Ganzes Postfach statt der neuesten 250:** PostDive holt ältere Mails im Hintergrund nach, 1000 pro Ordner und Durchgang, bis das Postfach vollständig ist; auf dem Server gelöschte ältere Mails verschwinden auch lokal. Flags werden für die neuesten 500 Mails bei jedem Abgleich verglichen.
- **Änderungen von anderen Geräten sofort:** gelesen/Stern vom Handy kommen per IDLE an statt nach bis zu 15 Minuten. Server ohne IDLE gleichen alle Ordner regelmäßig ab, nicht nur den Posteingang.
- **„Neue Mail“ nur für neue Mails:** alte Mails, die nach einem Löschen ins Abgleichsfenster rutschen, lösen keine Meldung und keine Filter mehr aus.
- **Nichts geht beim Schreiben verloren:** Esc, ein Klick neben das Fenster oder ✕ schließen eine geänderte Mail nicht mehr, sondern fragen: *Als Entwurf speichern*, *Verwerfen* oder *Weiter schreiben*.
- **Absendername:** Neues Feld *Dein Name* im Konto – er steht als Absender in deinen Mails. Das bisherige Feld heißt jetzt *Kontoname*.
- **Antworten** zitieren die Originalmail („Am … schrieb …:“) unter deinem Text, gehen an die `Reply-To`-Adresse, falls die Mail eine nennt, und machen aus „AW:“ kein „Re: AW:“.
- **Empfänger wie „Müller, Hans <h@x.de>“** (Komma im Namen, ohne Anführungszeichen) werden richtig erkannt; eine ungültige Adresse verhindert das Senden mit Hinweis, statt still wegzufallen.
- **Löschen:** Mails im Papierkorb werden nur nach einem zweiten Druck endgültig gelöscht, und die Meldung sagt „Endgültig gelöscht“. Ohne bekannten Papierkorb wird nichts mehr endgültig gelöscht. Fehlt ein Archiv-Ordner, legt das erste Archivieren ihn an.
- **Fehler sichtbar:** Ein Abgleich-Fehler (falsches Passwort, TLS) steht in der Statusleiste („Sync-Fehler: Konto“, Klick öffnet die Konten); kann die gesendete Mail nicht in *Gesendet* abgelegt werden, sagt die Meldung das.
- **Entwürfe vollständig:** Erneutes Speichern ersetzt den bisherigen Entwurf statt Kopien anzuhäufen; nach dem Senden wird der Entwurf automatisch entfernt; beim Wiederöffnen bleiben BCC und Anhänge erhalten.
- **Weiterleiten mit Anhängen & HTML:** Original-Anhänge werden beim Weiterleiten automatisch übernommen (einzeln abwählbar); bei HTML-Mails bleibt optional die Original-Formatierung als `multipart/alternative` (Text + HTML) erhalten.
- **Bilder im Lesebereich:** Eingebettete Bilder (`cid:` / `data:image/`) erscheinen direkt und ohne Netzwerkanfrage; für externe Bilder gibt es pro Mail den Schalter *Bilder anzeigen* / *Ausblenden* (standardmäßig blockiert).
- **Suche auf dem IMAP-Server:** Über *Auf Server suchen* durchsucht PostDive per IMAP `SEARCH TEXT` auch ältere Mails, deren Text noch nicht lokal geladen ist.
- **Schnelle Sammelaktionen & Rückgängig (`⌘Z`):** Mehrere Mails (Löschen, Archivieren, Verschieben, Gelesen, Stern, Filterlauf) werden pro Konto über eine einzige IMAP-Verbindung gebündelt; rückgängig machbare Aktionen lassen sich per Leiste oder `⌘Z` direkt zurücknehmen.
- **Komfort:** Ungelesen-Zähler pro Ordner in der Seitenleiste, *Alle als gelesen markieren*, `⌘↩` zum Senden im Verfassen-Dialog, *Mail drucken* (`⌘P`), `mailto:`-Links direkt in PostDive öffnen (inkl. macOS URL-Handler) sowie Absender-Aliase pro Konto.
- **Sicherer Datenbank-Speicherort:** `postdive.db` (inkl. lokalem Kalender, Kontakten & Filtern) liegt jetzt im persistenten Datenordner (`~/Library/Application Support/postdive` unter macOS bzw. `~/.local/share/postdive` unter Linux) statt im Caches-Ordner; vorhandene Datenbanken werden beim Start automatisch migriert.

### Schneller
- Mail-Listen laden nur noch Kopfzeilen; Texte werden erst beim Öffnen gelesen.

### Sicherheit
- „Nur lesen“ wird jetzt auch unterhalb der Oberfläche durchgesetzt: Mail-Aktionen, Entwürfe, Senden und Filterregeln werden abgelehnt, auch wenn sie vom Copilot oder einem Job kommen.

## 0.3.1 (2026-11-18)

### Fixes
- **Geöffnete Mails werden als gelesen markiert**, wie in Thunderbird. Einstellbar unter ☰ → *Einstellungen* → *Lesen*: beim Öffnen (Standard), nach 3 Sekunden oder nie. „Als ungelesen markieren“ (`u`) bleibt bestehen, auch wenn die Mail danach neu geladen wird. In der Ansicht *Fokus (Ungelesen)* bleibt die offene Mail an ihrer Stelle, damit `j`/`k` von dort weitergehen. Bei „Nur lesen“ oder nicht freigegebenen Konten bleibt die Mail ungelesen, ohne Fehlermeldung.

## 0.3.0 (2026-11-18)

### Umbau: App statt Kanban-Board
Die OmaThunder-App ist jetzt die Oberfläche; das Thunderbird-Add-on ist nur noch Bridge und Omarchy-Theme, der Hilfsprozess erledigt die automatische Arbeit.
- **Entfernt:** Kanban-Board (Space-Tab), Spaces-Regeln mit Auto-Verschieben, KI-Popup an der Mail und im Schreibfenster, Standalone-KI ohne Hilfsprogramm, Kontextmenüs. Verschieben nach Regeln übernehmen Thunderbird-Filter (*Quick-Regel* in der App). Ein Board in der App ist für nach 1.0 vorgemerkt.
- **Einstellungen aufgeteilt:** In der App (☰ → *Einstellungen*, `⌘,`) liegen KI-Anbieter, Modelle, API-Schlüssel, Triage-Scan- und Archiv-Optionen. Im Add-on bleiben die Rechte (Nur lesen, freigegebene Konten, Bridge, Senden, Module) sowie Theme und Sprache – so kann sich die App ihre Rechte nicht selbst geben.
- **API-Schlüssel** trägst du in der App ein; sie liegen weiter in der `env`-Datei (`0600`) und gelten sofort, ohne Thunderbird-Neustart. In Thunderbird gespeicherte Standalone-Schlüssel werden nicht übernommen.
- **Konfiguration:** `rules`, `mailbox.kanbanAccountIds`, `mailbox.kanbanFolders` und `mailbox.autoMoveOnlyUnread` entfallen; ältere Dateien laden weiter und verlieren diese Schlüssel beim nächsten Speichern. Triage-Scans umfassen die Posteingänge der freigegebenen Konten.
- **Protokoll 4:** Add-on und Hilfsprogramm müssen dieselbe Version haben – nach dem Update die neue `.xpi` installieren.

### Neu
- **Native App `omathunder ui` / `OmaThunder.app`** (eigenes Programm `cmd/omathunder-ui`): Mail-Cockpit, Kalender, Kontakte, Quick-Regeln und KI-Copilot, verbunden über die lokale Bridge. Der Native-Messaging-Host enthält keinen GUI-Code mehr.
- **Lokale Bridge** (HTTP + SSE auf `127.0.0.1`, Token in `bridge.json`): standardmäßig **aus**; einschalten per App-Button, Add-on-Einstellungen oder `omathunder bridge enable`. Der Host öffnet/schließt den Port ohne Thunderbird-Neustart. Doku: `docs/BRIDGE.md`.
- **Kalender-Experiment `omaCalendar`** und Filter-Upsert für Quick-Regeln.
- **App-Layout aufgeräumt:** schlanke Toolbar mit ☰-Menü (Sprache, Design, Meldungen, Seitenleiste, Hilfe), Fußleiste mit Verbindung, Auswahl, Konto, Sync-Zeit und den gerade passenden Tastenkürzeln; Seitenleiste ein-/ausblendbar.
- **Tastatur-Bedienung** wie in Mail-Clients üblich: `j`/`k` nächste/vorige Mail, `shift+j`/`k` scrollen, `x` markieren, `e` archivieren, `d` Papierkorb, `v` verschieben, `s` Stern, `u` gelesen, `r` antworten, `q` Quick-Regel, `esc` zurück, `/` Suche, `c` neue Mail, `n` neuer Termin, `h` Hilfe. Einzeltasten wirken nie in Eingabefeldern oder hinter Dialogen; `d` auf mehrere markierte Mails braucht einen zweiten Druck. Nach Archivieren/Löschen/Verschieben öffnet sich die nächste Mail.
- **Ordnerbaum** in der Seitenleiste: ein Abschnitt pro Konto, Unterordner eingerückt und einklappbar, Symbole für Spezialordner; keine Begrenzung auf 18 Ordner mehr.
- **Kompaktere Mail-Liste:** zwei Zeilen pro Mail (Absender + Zeit, Betreff + kleine Tags); der Ordner-Tag erscheint nur in ordnerübergreifenden Ansichten.
- **Archivieren und „Verschieben nach…“** in App und Bridge (`messages.actions` mit `archive: true`; Ordnerauswahl mit Filter, ↑/↓ und Enter, nur innerhalb des Kontos).
- **Verschlüsselte und signierte Mails:** Der Lesebereich entschlüsselt die geöffnete Mail und sagt es („Verschlüsselt. KI-Aktionen auf diese Mail senden den entschlüsselten Text an den KI-Anbieter.“). Kann Thunderbird sie nicht entschlüsseln, steht der Grund da statt „(Kein Textinhalt)“, mit „In Thunderbird öffnen“. Signierte Mails sind als signiert markiert – die Signatur wird nicht geprüft, „In Thunderbird prüfen“ zeigt, ob sie gültig ist. Durchgestrichener Text bleibt durchgestrichen, ausgelassene Bilder zwischen Wörtern lassen ein Leerzeichen, und Links direkt hintereinander („Manage Notifications · Give feedback“) sind getrennt.
- **Signatur beim Senden:** Der Schreib-Dialog hat „Signatur: Standard / Signieren / Ohne“ (Standard = Einstellung der Identität in Thunderbird); die Erfolgsmeldung nennt, ob signiert/verschlüsselt wurde. Antworten auf verschlüsselte Mails werden immer verschlüsselt; ein stiller Entwurf davon öffnet stattdessen das Thunderbird-Fenster.
- **Triage-Scan und Archiv laufen im Hilfsprozess:** Der Go-Hilfsprozess (läuft, solange Thunderbird läuft) scannt die Posteingänge der freigegebenen Konten – auf Knopfdruck in der App (☰ → *Triage-Scan starten*) oder bei neuer Mail (`mailbox.scanOnNewMail`) – und führt *Archiv & Aufräumen* aus (☰ → *Archiv & Aufräumen…*: Vorschau, Simulieren, Backup, Backup + Lokale Ordner, Backup + Löschen beim Anbieter mit zweitem Klick; gelöscht/verschoben wird nur nach SHA-256-geprüftem Backup). Bridge: `POST /v1/triage/scan`, `/v1/archive/preview`, `/v1/archive/run` und Ereignisse `triage.scan.*`, `archive.*`. Die Add-on-Seite liefert dafür nur noch Mails über eigene Host-Methoden, die Bridge-Clients nicht aufrufen können.
- **Formatierte Mail-Ansicht:** HTML-Mails erscheinen mit Überschriften, Absätzen, Listen, Zitaten, Fettschrift und Links, die ihren Titel statt der Tracking-Adresse zeigen (die Adresse steht im Tooltip). Versteckter Vorschautext, Skripte und Bilder fallen weg; externe Inhalte werden nie geladen, die Zahl ausgelassener Bilder steht über der Mail. Nur-Text-Mails bekommen kurze Links statt langer `[https://…]`-Blöcke und Zitatblöcke. Umschalter „Formatiert / Text“; die KI-Funktionen nutzen weiter die Textfassung.

### Sicherheit
- **Kein Klartext verschlüsselter Mails in automatischen Wegen:** Thunderbird entschlüsselt für Add-ons standardmäßig. Die Bridge entschlüsselt jetzt nur auf ausdrückliche Anforderung (`?decrypt=1`, nur Lesebereich und KI-Aktionen auf die geöffnete Mail). Triage-Scans, der Scan bei neuer Mail und das `get_message`-Werkzeug des Copilots bekommen verschlüsselte Mails ohne Text und Anhänge (die KI sieht „[encrypted email: content not available]“); Thunderbird fragt dabei auch nicht nach Passwort oder PIN.
- Zentrale Policy-Tabelle in `extension/lib/core.js` für alle Bridge-Aufrufe: Lesen optional auf `bridge.accountIds` begrenzt, Schreiben nur mit Read-only aus und freigegebenem Konto, Senden zusätzlich mit `bridge.allowSend`; geprüft wird das Konto der tatsächlich verwendeten Absender-Identität.
- Quick-Regeln überschreiben keine bestehenden Filter mehr, werden hinten angehängt, wenden die Aktion nur auf echte Treffer an, behandeln Freemail-Domains als volle Adressen und verlangen bei breiten Mustern eine zweite Bestätigung. Bridge-Filter können nie löschen.
- Copilot schlägt Entwürfe, Termine und „gelesen“ nur vor; ausgeführt wird erst nach Klick. Mailinhalte gehen als nicht vertrauenswürdige Daten an das Modell, bei CLI-Backends nur per stdin.
- KI-Endpoints kommen nur aus `config.json`; API-Keys gehen nur an den Host des jeweiligen Providers (`openaicompat` nutzt `OPENAICOMPAT_API_KEY`). Unbekannte Backend-Namen werden abgelehnt statt still auf Gemini umzuleiten.
- Mail-Aktionen prüfen `expectedMessageId`; mehrdeutige Message-IDs werden abgelehnt. Senden/Entwürfe sind per `idempotencyKey` gegen Doppelausführung geschützt; Timeouts schreibender Aufrufe melden `outcome_unknown`.

### Fixes
- Löschen/Ändern eines einzelnen Serientermins betrifft nicht mehr die ganze Serie (`recurrenceId` + `scope`).
- Desktop-Mitteilungen bei neuer Mail funktionieren; die App verbindet sich nach einem Thunderbird-Neustart selbst neu.
- Data Races und möglicher Absturz in der App behoben; lange KI-Aufrufe brechen nicht mehr nach 35 s ab.
- `OmaThunder.app` meldet die richtige Version; `bridge.json` wird nur vom eigenen Host gelöscht.
- Ein KI-Stack (Provider-Registry auf any-llm-go) für Klassifikation, Analyse und Chat; robusteres JSON-Parsing.

## 0.2.9 (2026-11-16)

### Features & Improvements
- **Ebene-1-Unterordner im Kanban (Einstellungen + Sidebar + Scan)**:
  - Unter *Konten & Triage* lassen sich pro Konto `Inbox` sowie alle direkten Ebene-1-Unterordner (inkl. *Alle* / *Nur Inbox*) gezielt für das Kanban-Board aktivieren (`mailbox.kanbanFolders`).
  - Aktivierte Ebene-1-Ordner erscheinen verschachtelt mit Open-Count unter dem Konto in der Sidebar: Klick auf das Konto zeigt alle aktivierten Ordner gemeinsam, Klick auf einen Ordner filtert gezielt auf diesen Ordner (inkl. Unterordner).
- **Alle ungelesenen Mails laden & rekursiver Ebene-2-Scan**:
  - Ungelesene Mails in aktivierten Ordnern werden ab sofort vollständig ohne `scanLimit`/`scanDays`-Deckelung geladen (`selectScanMessages`); die Grenzen gelten nur noch für gelesene Mails.
  - Ebene-2+-Unterordner werden rekursiv gescannt und Ordner wie `todo`/`action`, `waiting`/`wartet` sowie `done`/`erledigt` automatisch in die passende Kanban-Spalte einsortiert (`FolderKanbanColumn`), während neutrale Unterordner (z. B. `Reise`) regulär klassifiziert werden. Das Board-Limit wurde auf 800 Karten erweitert.
- **Volle Spalten-Dropzone & Direkt-Multiselect per `Shift+Click`**:
  - Alle 5 Kanban-Spalten füllen die gesamte Board-Höhe und reagieren ohne Flackern über die volle Höhe als Drag-and-Drop-Zielzone.
  - `Shift+Click` (Bereich) und `Cmd/Ctrl+Click` (einzeln) funktionieren direkt auf den Karten ohne Textselektion und ohne die Checkbox treffen zu müssen (die zudem auf `15px` vergrößert wurde).

## 0.2.8 (2026-11-16)

### Features
- **Kanban-Multiselect & Batch-Aktionen**:
  - **Mehrfachauswahl im Board**: Karten lassen sich einzeln über die Karten-Checkbox oder `Cmd/Ctrl + Klick`, als Bereich innerhalb einer Spalte per `Shift + Klick` sowie spaltenweise über die Header-Checkbox auswählen (`Esc` hebt die Auswahl auf).
  - **Multi-Drag & Drop**: Zieht man eine ausgewählte Karte in eine andere Spalte (z. B. *Erledigt*), werden alle ausgewählten Karten gemeinsam per atomarem Batch-RPC (`move_kanban_batch` / `omathunder:moveKanbanBatch`) verschoben.
  - **Batch-Leiste für ausgewählte Karten**: Direkte Spalten-Buttons sowie **`✓ Erledigt & Gelesen`** (verschiebt nach *Erledigt*, markiert in Thunderbird als gelesen und räumt direkt vom Board) und **`✓ Gelesen`** (`omathunder:markCardsRead`).

## 0.2.7 (2026-11-15)

### Fixes & Improvements
- **Seitenleisten-Zähler zählen nur offene Spalten**: *Kanban Board* und die Postfach-Untereinträge zeigen ab sofort ausschließlich offene Karten (`Incoming + Action Needed + Waiting + Invoice / Event`) ohne *Erledigt* (`isOpenKanbanCard`).
- **Gelesene „Erledigt“-Mails automatisch aufräumen**:
  - Scans überspringen bereits gelesene *Erledigt*-Karten und entfernen ehemals ungelesene *Erledigt*-Karten, sobald sie in Thunderbird gelesen wurden (`SaveScanBatch`, `pruneStaleReadDone`). Manuell in offene Spalten gepinnte Karten bleiben erhalten.
  - Der Button **✓ Gelesen / ✓ Read** markiert Mails in Thunderbird als gelesen und räumt gelesene *Erledigt*-Karten über `remove_classifications` direkt vom Board.
- **Live-Aktualisierung des Boards & Auto-Sync-Schalter**:
  - Neue Mails lösen nach kurzem Debounce (3,5 s) automatisch einen gezielten Konto-Scan aus (`scanOnNewMail`, neuerdings standardmäßig aktiv und direkt als **Auto-Sync: AN/AUS**-Schalter in der Kanban-Filterleiste umschaltbar).
  - Gelesen-Markierungen (`onUpdated`) sowie Löschen / Verschieben in Papierkorb oder Junk (`onDeleted`, `onMoved`) aktualisieren das geöffnete Board sofort live über `omathunder:stateChanged` (plus `visibilitychange`-Refresh beim Zurückwechseln).

## 0.2.6 (2026-11-15)

### Features
- **Standalone-Modus (AI & Themes ohne Go-Host)**: Die Thunderbird-Extension funktioniert jetzt direkt ohne installierten Go-Host (Store-taugliche Basis):
  - **KI-Assistent direkt per HTTP/REST**: Zusammenfassen (einzeln & Multi-Mail), Rückfragen, Antwort formulieren, Entwurf verbessern/prüfen/übersetzen, Termine als `.ics` extrahieren und Filterregeln vorschlagen über **Gemini API**, **Anthropic Claude API** oder **lokales Ollama** (`extension/lib/standalone.js`).
  - **Lokale API-Keys in den Einstellungen**: Gemini- und Anthropic-Keys lassen sich direkt in Thunderbird (`storage.local`) unter *KI & Backends* hinterlegen.
  - **Alle 22 Omarchy-Themes live**: Vollständige Theme-Gallery, Popup-Schnellwahl sowie Chrome-/Body-/Compose-Styling laufen auch im Standalone-Modus ohne Host; Kanban-Board, Stage-0-Triage, CLI-Backends und `.eml`-Archiv schalten sich automatisch hinzu, sobald der optionale Go-Host verbunden ist.
- **Kanban-Untereinträge pro Postfach**: In der Seitenleiste erscheinen unter *Kanban-Board* nun eigene Untereinträge pro aktiviertem Kanban-Konto (mit Karten-Zähler) zum gezielten Filtern nach Postfach sowie gezielten Scannen des ausgewählten Kontos.
- **Einklappbarer KI-Drawer im Kanban & Proposal-Filterung**: Der KI-Assistent ist auf das Kanban-Board fokussiert und standardmäßig eingeklappt (öffnet sich beim Klick auf eine Karte oder den Topbar-Button); Proposals werden nach aktivem Board/Konto gefiltert und lassen sich einzeln oder komplett verwerfen (`dismiss_proposals`). Popup-Aktionen erzeugen keine verwaisten Board-Proposals mehr (`ephemeral: true`).
- **Bulk „✓ Gelesen“ in der Erledigt-Spalte**: In der *Erledigt*-Spalte lassen sich alle dort gelisteten Mails per Klick in Thunderbird als gelesen markieren (beachtet den Read-only-Schutz).

## 0.2.5 (2026-11-15)

### Breaking Changes
- **Kunden -> Spaces**: Die bisherige Kunden-Zuordnung (`customer`) wurde generisch in **Spaces** (`space`) umbenannt, damit neben Kunden auch allgemeine Themenbereiche (z. B. *Rechnungen*, *Mobilfunk*, *Stromanbieter*, *Private Postfächer*) sauber abgebildet werden können.
  - Betroffene JSON-Felder in `config.json` und `triage-state.json`: `rules[].customer` → `rules[].space`, `classifications[].customer` → `classifications[].space`.
  - Betroffene Native-Messaging-Methode: `suggest_customer_imports` → `suggest_space_imports`.
  - Bestehende Regeln oder gecachte Klassifikationen mit dem alten Feldnamen müssen ggf. einmalig neu angelegt oder gescannt werden.
- **Optionales Kanban pro Postfach (`mailbox.kanbanAccountIds`)**: Konten für Spaces/Regeln (`mailbox.triageAccountIds`) und Konten für das Kanban-Board (`mailbox.kanbanAccountIds`) werden jetzt getrennt konfiguriert. Nach dem Update muss in den Einstellungen explizit angehakt werden, welche aktivierten Konten zusätzlich im Kanban-Board erscheinen sollen.

### Features
- **Thunderbird-Filter-Engine als Unterbau**: Diagnose von nativen Thunderbird-Filtern (inkl. UND/ODER- und Feld-Checks), 1-Klick-Reparatur, Übernahme bestehender Filter als Space-Overlay und Sync aus OmaThunder-Regeln.
- **Archiv & Cleanup-Modul**: Go-gestützter, deduplizierter und SHA256-verifizierter `.eml`-Export (`YYYY/MM`-Ordnerstruktur für `Incoming` bzw. sortierte Ordner), wahlweise als Dry-Run (`Simulate`), reines Backup, Backup + Verschiebung in *Lokale Ordner* oder Backup + Bereinigung beim Anbieter.
