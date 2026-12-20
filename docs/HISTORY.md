# MailCove – Milestones

A rough timeline of when the major features arrived. Smaller steps in between are grouped as a
version range under “Polish & fixes”. Every detail is in the [CHANGELOG](../CHANGELOG.md).

| Version | Date | Milestone |
|---|---|---|
| **0.2.0 – 0.2.4** | Nov 13–15, 2026 | **Started as “OmaThunder”**: a Thunderbird add-on with a Go helper. AI sorting of the inbox, assistant in the compose window, summarize, translate, ask questions about mails, Homebrew install |
| **0.2.5 – 0.2.9** | Nov 15–16 | **Spaces & cleanup**: topic spaces instead of customers, Kanban per mailbox, Thunderbird filters underneath, archive & cleanup with verified `.eml` export |
| **0.3.0** | Nov 18 | **Own app instead of a Kanban board**: native UI with mail cockpit, calendar and contacts; settings move into the app |
| **0.5.0** | Nov 20 | **Standalone, without Thunderbird**: own IMAP/SMTP engine with SQLite and full-text search, conversations, Thunderbird import, S/MIME, Gmail & Microsoft 365 sign-in (OAuth), CalDAV/CardDAV, offline outbox, account transfer by QR code |
| **0.6.0** | Nov 20 | **Android app**: phone layout with swipe gestures, accounts by QR code from the computer, new mail in the background, passwords in the Android Keystore |
| **0.7.1 – 0.7.5** | Nov 21 | **Encryption & writing**: native OpenPGP (no `gpg`), security hardening, WYSIWYG editor with inline images and tables, rule editor |
| 0.7.6 – 0.7.16 | Nov 22–23 | *Polish & fixes*: compact folder bar, settings in tabs, “Select all”, empty spam, Android background sync, focus counters, local AI guide |
| **0.7.17 – 0.7.19** | Nov 23 | **Calendar & invitations**: day view with a 24h timeline, visible response status, target calendar when accepting (Google & CalDAV too) |
| **0.7.21** | Nov 23 | **AI help while writing**: “✨ AI help” right in the reply and compose window |
| 0.7.20 – 0.7.27 | Nov 23–24 | *Polish & fixes*: correct “Sent” folder, S/MIME decryption & team import, invitations from encrypted mails, Jira preview, source & header view, accounts/calendars/rules in the settings |
| **0.7.28** | Nov 24 | **AI assistant with tools**: searches mails, conversations, contacts and events, only proposes actions; personal AI instructions, rule suggestions from mail headers |
| **0.7.29 – 0.7.30** | Nov 24 | **MCP server**: `postdive --mcp` connects Claude Code, Claude Desktop, Cursor & co. locally to mailbox, calendar and contacts; read-only by default |
| **0.7.31** | Nov 24 | **Renamed to PostDive**, plus Linux support for Wayland/Hyprland (Omarchy) |
| **0.7.32 – 0.7.35** | Nov 25 | **UI redesign**: calmer interface in the style of Apple Mail, simple account setup, clearly separated areas, dialogs without double frames, better theme contrast |
| 0.7.36 – 0.7.40 | Nov 25 | *Polish & fixes*: calendar weeks, diagnostic log for sign-in problems (without passwords), umlauts in passwords, S/MIME signatures with intermediate certificates |
| **0.7.41** | Nov 25 | **Tidy contacts**: merge duplicates side by side, complete contact details from mails with AI; week view on the day view's timeline |
| 0.7.42 – 0.7.44 | Nov 25 | *Polish & fixes*: all contacts instead of 500, Outlook quotes in names, clearer Google Contacts errors, status bar shows sync errors ([#1](https://github.com/diver80/postdive/issues/1)) |
| **0.7.45** | Nov 25 | **Activity**: a log of what happened to mails on this device (by you, rules or agents), with a jump to the mail and undo |
| **0.7.46 – 0.7.47** | Nov 26 | **Events with attendees**: attendees in invitations and the calendar, send invitations yourself (Google with a Meet link, otherwise by calendar mail), changes & cancellations to everyone, answers are recorded; “Plan in Teams” opens the Teams form filled in |
| 0.7.48 – 0.7.56 | Nov 26–27 | *Polish & fixes*: [setup guide](SETUP.md), quoted text in replies to encrypted mails, search everywhere with a scope bar, decline invitations when deleting, default event reminder (15 min), macOS notification warning, Antigravity CLI (`agy`) instead of the Gemini CLI, shorter AI provider list, search entry in the sidebar, security/privacy hardening, accepting-invite hotfix, Android tappable mail links, invitation time range/duration & forwarding `.ics` invites |
| **0.8.0** | Nov 28 | **Diver themes, Cron calendar & calm Mail redesign**: new default **Diver** / **Diver Light** palettes (24 total), consistent **right-side AI dock** across main & compose/reply windows, **Quick-Reply** with AI chips, **Snooze** with auto wake-up, **Waiting-for-Reply**, **Subscriptions cleanup** with SSRF-guarded One-Click unsubscribe, **tracker-pixel counter**, **Cron-style calendar** sidebar/live-meeting pill/Free-Busy badges, **1-click MCP client installer**, and full Android/Phone parity |
| 0.8.1 | Nov 30 | *Polish & fixes*: a slow start shows a loading state instead of the welcome screen |
| 0.8.2 | Nov 30 | *Fix*: crash when opening the next mail in Focus; crash log for easier diagnosis |
| 0.8.3 | Dec 1 | *Polish & fixes*: visible Compose/input carets, reliable AI Insert, live CLI streaming (`claude-cli`/`agy`) & faster parallel AI context, weekday on calendar invitations, Focus top-mail auto-mark-read polish, encrypted auto-save & SSRF hardening, multi-account Subscriptions, Phone UI parity |
| **0.8.4** | Dec 1 | **Renamed to MailCove** with transparent config, SQLite DB (fast atomic WAL-checkpoint move + `smime/`/`pgp/` carry-over), Keychain/sealed secret store, and archive-index migration from PostDive |
| 0.8.5 | Dec 2 | *Fixes & usability*: fixed macOS black screen on send/close (fullscreen & tiling WMs), copy single images as PNG & full emails with embedded images, Android AI UX (hide desktop CLIs, optional AI/key LAN QR transfer, unsaved key/endpoint model probe) |
| 0.8.6 | Dec 2 | *AI Assistant*: multi-select mail context (all checkbox-marked emails up to 10 included for CLI & API backends with encrypted-mail protection, live context pill & quick-prompt chip) |
| **0.9.0** | Dec 3 | **Command Palette (`⌘K`), Android Live QR Scanner & `mygo v0.11` / `any-llm-go v0.10`:** searchable `⌘K` command palette (actions, folders, accounts, themes), live in-app camera QR scanner on Android (`plugins/camera`), strict `json_schema` structured AI outputs with automatic fallback, visual Compose file-drop highlight, Read-Only disabled tooltips, themed tray flyout background, and full dependency refresh |
| 0.9.1 | Dec 3 | *Usability*: right-click link context menu in email bodies & AI Assistant (`Copy Link Address`, `Copy Email Address`, `Open in Browser`, `Open in Web Preview`) |
| 0.9.2 | Dec 3 | *Fixes*: one link per signature contact field (no more merged `tel:`/`mailto:` links), compact signature block, muted signature display in the reading view |
| 0.9.3 | Dec 4 | *Polish*: calmer AI side panels with a pinned, prominent input; actionable hint when the Google sign-in expired |
| 0.9.4 | Dec 6 | *UI polish*: tinted AI/preview toggles, 3-tier mail list hierarchy (desktop & phone), checkmark & phone FAB contrast fixes, toolbar `⌘K` shortcut & responsive layout, aligned Compose header, Contacts avatars & hero header, and unified vector modal chrome |
| **0.10.0** | Dec 7 | **MyGo 1.0 reactive UI migration**: migrated the entire desktop & phone UI to `mygo v1.0.0-beta.2` with reactive signals, fluent text input & live autocomplete (unmounting single-key shortcuts while typing), key-anchored list scroll preservation, persistent sidebar/modal scroll tracking, and immediate list updates on delete & mark-read |
| 0.10.1 | Dec 7 | *Fixes & deps*: full CLDR Windows→IANA timezone table (~140 zones) + RFC 5545 `VTIMEZONE` fallback for Exchange/Teams invitations, and `mygo v1.0.0-beta.4` upgrade |
| 0.10.2 | Dec 7 | *Deps & polish*: upgraded to `mygo v1.0.0-beta.5` (smooth virtual-list wheel scrolling, macOS frame-rate & nil-layer fixes, `PopoverMenu` contrast, Linux/Android stability) and zero-finding `mygo vet` theme hygiene |
| 0.10.3 | Dec 9 | *Focus & paste*: no full UI rebuilds while typing (editor, autosave, undo-send), async recipient/attendee autocomplete with Enter-to-accept, paste as plain text (`⌘⇧V`), subscriptions partial index, compact list chips, `mygo v1.0.0-beta.8` |
| 0.10.4 | Dec 9 | *Phone*: stable navigation during back swipes (no Router remake on rebuilds/keyboard), selectable mail text with Copy / Select All and word selection in the Text view, `mygo v1.0.0-beta.9` |
| 0.10.5 | Dec 9 | *Reader*: quoted reply history (Outlook, Gmail, Thunderbird, Apple Mail, plain text) shown muted and folded, no stray line-start spaces; *Compose*: dark-mode friendly outgoing HTML (no fixed text color, `color-scheme`), px font sizes per paragraph, `class="signature"` |
| 0.10.6 | Dec 9 | *Performance*: Reply/Forward/New open in a prewarmed, hidden compose window with the editor already loaded (~50 ms instead of ~100–310 ms) |
| 0.10.7 | Dec 9 | *Fix*: buttons that changed state without redrawing (event dialog Close, delete confirmation, Compose AI and ~110 more) redraw right away; call-graph test guards new handlers |
| 0.10.8 | Dec 9 | *Design*: decluttered main window – icon rail (Compose, Mail, Calendar, Contacts, Activity), slim top bar with search + `⌘K` badge and one ✦ AI toggle, single-row borderless reading toolbar with view mode / Translate / Print / AI actions in ⋯, AI panel mail context chip, minimal footer with sync time and a shortcuts dialog |
| 0.10.9 | Dec 9 | *Design polish*: the folder sidebar folds into the icon rail while the AI panel is open in narrow windows, one soft/ghost button style, compact AI panel header, `⇧S` summarizes, per-mail context chip; *Phone*: ✦ AI button on open mails, view mode in the ⋯ sheet, borderless filters |
| 0.10.10 | Dec 9 | *Fix*: Android back swipe (and back button) no longer stops part-way with the list peeking out; `mygo v1.0.0-beta.10` |
| 0.10.11 | Dec 10 | *Fix*: Recent Mail back in the icon rail while the AI panel folds the sidebar, with its own stacked-envelopes icon |
| 0.10.12 | Dec 10 | *Android*: APKs signed with MailCove's own release key (one-time reinstall), so updates via Obtainium keep working |
| 0.10.13 | Dec 10 | *Android*: QR transfer asks for the camera permission, decodes photos of a monitor reliably, and `mailcove-pair://` links open the app (after a confirmation) |
| 0.10.14 | Dec 10 | *Focus triage*: phone swipe right stars, full swipe left deletes, ★ in the mail bar opens the next mail; desktop `⇧S` stars and opens the next mail (AI summary now `⇧A`); Obtainium install guide in README and site |
| 0.10.15 | Dec 10 | *Writing*: HTML/Markdown switch in the compose window (signature and quote kept), Markdown preview, CC/BCC on demand, format bar behind Aa, floating bar on selected text |
| 0.10.16 | Dec 10 | *Writing*: Markdown mode splits replies and forwards – text on top, the kept quote below (draggable, remembered) |
| 0.10.17 | Dec 14 | *Fixes*: compose window no longer stays black on Reply/Forward/New; Markdown replies keep the quote out of the text area |
| 0.10.18 | Dec 15 | *Fixes*: compose editor no longer stays black on New/Reply/Forward; inline mail images without tall empty blocks |
| 0.10.19 | Dec 16 | *Changes*: MyGo 1.0.0-beta.13; Escape still leaves text fields; macOS 13+ minimum |
| 0.10.20 | Dec 16 | *Review release*: no lost compose/config/double sends, single instance, keyring safety, CalDAV/CardDAV/Google series fixes, recurring invitations, attachment & LAN-pairing hardening, provider auto-detection, clearer errors, AI consent, text size, keyboard/undo/search improvements, phone keyboard-aware dialogs |
| 0.10.21 | Dec 17 | *Scheduled AI triage*: cron job over all triage inboxes, suggestions per mail (read/star/to-do/archive/snooze/trash), autonomy presets with guardrails, grouped review dialog, activity filter & undo per run, local AI preferred; consent dialog with “Only this time” |
| 0.10.22 | Dec 17 | *Triage*: “Check now” in the scheduled AI triage settings starts a run right away; refreshed screenshots & tour video |
| 0.10.23 | Dec 17 | *Fix*: AI triage dialog shows the running job's progress instead of “All done” |
| 0.10.24 | Dec 17 | *AI settings*: one standard AI for assistant, sorting & scheduled triage with optional per-purpose overrides; AI panel switch is session-only with “Save as standard” |
| 0.10.25 | Dec 17 | *AI triage folders*: virtual per-action folders under Focus (`o`/`⇧O` with queueing, icon rail & `⌘K`, DB ID filter); fixes for persistent triage consent, modal shortcut isolation, partial undo tracking, panic recovery, batched presence queries & phone touch targets |
| 0.10.26 | Dec 18 | *Navigation*: single `✦ AI` popover group & compact icon captions in the collapsed nav rail; smart-box pill grouping; collapsible `✦ AI suggestions` header under Focus on desktop & phone |
| 0.10.27 | Dec 20 | *TLS & Proton Bridge*: per-account SHA-256 TLS certificate pinning with inline trust card on desktop & phone ([#2](https://github.com/diver80/mailcove/issues/2)), built-in Proton Mail Bridge preset (`127.0.0.1:1143`/`1025` STARTTLS); `mygo v1.0.0-beta.14` |
| 0.10.28 | Dec 20 | *Security, engine & UI hardening*: DAV same-origin/SSRF guard, strict S/MIME EKU & `multipart/signed` checks, central encrypted-mail AI block, FTS5 `rowid` migration, complete `ReadOnly` enforcement, header-only `Content-Type` & IDLE backoff, triage merge/consent fixes, stale account-form/TLS guards, bulk-apply confirmation, modal shortcut isolation & 44 pt phone targets |
