# MailCove Architecture

MailCove is a native desktop & mobile mail client with calendar, contacts and an AI copilot, actively used on **macOS** and **Android**, with native builds for **Linux** and **Windows**. It talks to mail servers directly over IMAP, SMTP, CalDAV and CardDAV and keeps a local SQLite copy. Everything runs in one Go process: no Thunderbird, no external browser engine, no local bridge server, no sockets between its parts.

## One process, four layers

```
cmd/mailcove [--mcp]
   │
   ├─ internal/mailengine   IMAP (IDLE) · SMTP · SQLite + FTS5 · Google Calendar/Contacts · Microsoft 365 calendars (Graph) · CalDAV/CardDAV · iCal · S/MIME & OpenPGP · Thunderbird import
   │        │  Engine.Call(method, params)          events.Hub (mail.new, mail.sync, calendar.changed, …)
   │        ▼                                                │
   ├─ internal/backend      typed client: errors with codes, read-only and assistant gates, idempotency keys
   │        │                                                │
   │        ├─ internal/jobs      triage scans, archive & cleanup (Engine.CallHost "host.*")
   │        ├─ internal/copilot   chat agent with mail/calendar/contact/folder tools; only proposes changes
   │        ├─ internal/mcp       local stdio MCP server (`mailcove --mcp`): read-only by default, opt-in drafts/writes
   │        ▼                                                ▼
   └─ internal/nativeui     mygo UI: folders, list, reading pane (Formatted/Text/Source), conversations, compose, calendar, contacts, unified settings
```

| Package | Job |
|---|---|
| `mailengine` | Accounts and sync (IMAP IDLE on INBOX with context socket deadlines, 45 s polling fallback where IDLE is missing, folder sync, one Outbox for undo countdowns, "send later" and offline retries), local store, message actions written back to the server over a small pool of signed-in connections (`imap_pool.go`: at most two idle per account, closed after a minute, checked with NOOP before reuse), the queue of actions not sent yet (`action_queue.go`: table `pending_actions`, one row per mail with its place on the server and the wanted state; a moved mail has a provisional UID from 4,000,000,000 until the server names the real one, and sync leaves mails with a waiting action alone; agents, MCP and permanent deletion skip the queue and wait for the server), sending, calendars (local, Google Calendar, Microsoft Graph, two-way CalDAV, iCal feeds), contacts (local, Google Contacts, two-way CardDAV), filter rules, attachments, Thunderbird profile import (read-only). |
| `backend` | The API the UI, copilot and jobs use. `Engine.Call` takes JSON-shaped parameters, so the method set stays the same one the engine tests exercise. Engine errors arrive as `code: detail` and become `*backend.APIError`; a mutating call that times out becomes `outcome_unknown`; compose carries an idempotency key and returns outbox/security status. |
| `events` | In-process fan-out of engine events. Subscribers get a buffered channel; a slow subscriber drops events instead of blocking the engine. |
| `jobs`, `triage`, `archive` | Triage classification (local rules first, then the model within `ai.maxAiCallsPerScan`), result in `triage-state.json`; archive runs write `.eml` files, maintain `.mailcove-index.json`, check SHA-256 and only then delete. |
| `ai`, `copilot`, `mcp` | Provider registry (API, local servers such as Ollama/llama.cpp/MTPLX, CLIs `claude-cli`/`agy`/`opencode-cli` sandboxed in `<StateDir>/cli-sandbox`), personal custom instructions (`ai.customInstructions`), encrypted/decrypted mail AI hard-block, the in-app copilot agent (`search_messages`, `get_message`, `get_thread`, `search_contacts`, `list_folders`, `list_calendar_events` + proposal-only write tools), and the built-in local stdio MCP server (`mailcove --mcp`, see [MCP.md](MCP.md)). |
| `nativeui` | The app. It touches UI state only on its UI thread (`emitUpdate`); views re-render inside `ui.DynamicOn` keyed on a revision signal that `notifyUI()` bumps, except text inputs (`textInput`/`textArea`/`searchField`), which update their field without a bump so focus survives – UI that depends on typed text follows the field's own signal (`a.strSig(&field)`); network and disk work run in goroutines; HTML WYSIWYG compose with consistent right-side AI Assist dock, inline Quick-Reply with AI chips, Snooze & Waiting-for-Reply, Subscriptions cleanup (`List-Unsubscribe` + SSRF-guarded One-Click POST), tracker-pixel counting, Cron-style calendar with mini-month/calendar sidebar + Live-Meeting toolbar pill + `.ics` Free/Busy conflict badge, 1-click MCP client installer, optional Web Preview via embedded `mygo.WebView`, and full Phone UI parity (`phone.go`). The sidebar defaults to a **compact folder view** (`app.compactFolders`, optional per-account `app.pinnedFolders`). |
| `config`, `secretstore`, `theme` | `config.json`, the API-key env file (`0600`), encrypted secrets (macOS Keychain, Android Keystore, Windows DPAPI, Linux libsecret/AES-256-GCM sealed store), Omarchy live sync and 24 bundled themes (default **Diver** / **Diver Light**). |

## Where data lives

| | macOS | Linux |
|---|---|---|
| `config.json`, `env` (API keys) | `~/Library/Application Support/mailcove/` | `~/.config/mailcove/` (`XDG_CONFIG_HOME`) |
| `mailcove.db` (mail, calendars, contacts) | `~/Library/Application Support/mailcove/` | `~/.local/share/mailcove/` (`XDG_DATA_HOME`) |
| `triage-state.json`, `bar-summary.json`, `cli-sandbox/`, `crashes/` | `~/Library/Caches/mailcove/` | `~/.local/state/mailcove/` (`XDG_STATE_HOME`) |
| Passwords, OAuth tokens, S/MIME & OpenPGP keys | Keychain | `~/.config/mailcove/secrets.seal` (libsecret / AES-256-GCM) |

Config files never hold secrets.

## Sync and the local store

- Mails are stored once per folder copy (`id` = account + folder + UID); search uses an FTS5 index over subject, addresses and text.
- List pages load headers only (`MessageQuery.HeadersOnly`); bodies are read when a mail opens.
- **Originals** (`originals.go`): the complete mail (`raw_eml`, with attachments) is kept for `mailbox.keepOriginalsDays` (default 90, negative = forever); text, HTML and the attachment list stay. So `raw_eml` may be empty for a fetched mail: whoever needs the original calls `getOrFetchStoredMessage`, which fetches it over IMAP (one fetch per mail at a time, refused when the server has another Message-ID under that UID) and reports `original_unavailable: <cause>` when it cannot. Encrypted, signed and starred mails, drafts, trash and junk keep theirs. `runStorageLoop` drops old originals once a day in small batches and then, after five quiet minutes and never while a mail is being sent (`sendMu`), shrinks the file with `VACUUM`; that needs free disk space (`shrinkSpace`), which `StorageStatus` reports to the settings. The search index is checked afterwards (`fts_check` in `kv_meta`). The MCP process never runs this loop; its writes wait up to a minute for the app (`mcpBusyTimeout`). The server's verdict on the sender outlives the original as `mailcove:auth-results` in `headers_json`.
- **Android device data** (`internal/androidpim`, `android_pim.go`): read-only copies of the phone's calendars and contacts, off by default, refreshed while the app is in the foreground and removed when switched off or when the permission is gone.
- Actions (read, star, move, archive, trash) go to the server first and then update the store; the engine publishes `mail.updated` / `mail.moved` / `mail.deleted`, and the UI reloads with a debounce.
- Schema changes are additive and run in `Store.migrate()` on every start (idempotent `CREATE … IF NOT EXISTS` / `ALTER TABLE … ADD COLUMN`, one-off steps guarded by `kv_meta` flags such as `fts_rowid_v1` and `thread_version`). `TestUpgradeFromFixtures` opens databases written by old releases (`internal/mailengine/testdata/dbfixtures`, made with `scripts/make-db-fixture.sh <tag>`) and checks that nothing is lost, a second start changes nothing and the upgraded schema equals a fresh one. The batched FTS rowid migration on ~50k messages (crash mid-way, bounded memory) runs only with `go test -tags slow ./internal/mailengine -run Upgrade`.
- **Integration tests:** `internal/integration` (build tag `integration`) drives the engine and the app's backend client against real servers in containers – GreenMail (IMAP+SMTP), Dovecot 2.4 (IMAP: SPECIAL-USE, IMAP4rev2) and Radicale (CalDAV/CardDAV) from `testdata/integration/compose.yml`, all bound to 127.0.0.1. Scenarios: first sync vs. server state, send and Sent copy, flags/move/trash/empty trash, read-only refusal with the server unchanged, new mail during IDLE (`mail.new`, `TakeNewInboxMail`), UIDVALIDITY reset, connection drops during sync/APPEND/SMTP (a fault-injecting TCP proxy in the test), CalDAV events/series/iMIP replies, CardDAV with offline edits, OpenPGP/S-MIME through the server, self-signed TLS with fingerprint pinning. Endpoints come from `MAILCOVE_IT_*`; each test uses fresh throwaway users, a temp database and in-memory secrets. A build-tag-only hook (`AllowLoopbackDAVForIntegrationTests`) lets DAV use plain http to loopback in these tests only. `scripts/integration-test.sh` runs everything locally; CI runs the *Integration* workflow. Real providers are covered by the manual `docs/PROVIDER-CHECKLIST.md`.

## Conversations

- `resolveThreadID` gives every mail the ID of its conversation's root: the first `References` entry, else `In-Reply-To`, else a stored reply that names this mail. When a new mail links two stored groups, they are merged – so the result does not depend on the order in which mails arrive. Subjects alone never join mails.
- Older databases are regrouped once at start (`kv_meta.thread_version`).
- `messages.conversation` returns a conversation newest first, one entry per Message-ID (the copy outside trash/junk), with a short snippet; list rows carry `threadCount`.
- *Summarize* and *Draft* send up to 20 mails of the conversation in reading order to the model.

## Security

- **Transport:** IMAP and SMTP only over TLS or a required STARTTLS upgrade; plain text only to `localhost`. Login with SASL PLAIN (UTF-8 passwords), falling back to LOGIN.
- **Remote content:** remote images are blocked by default for privacy and counted, not fetched; users can allow images once per email or per trusted sender (`app.allowedImageSenders`), and inline CID images are loaded strictly from local MIME parts.
- **Read-only:** with `mailbox.readOnly` on, `backend` refuses mail actions, drafts, sending and filter rules, and the engine itself (`requireWritable`) refuses outbox flushes, invite replies, invite/ICS imports into remote calendars, folder create/rename/delete, emptying trash/spam, mark-as-spam and CardDAV contact changes; the UI hides these actions and also respects the per-account write list. Only adding the *first* account switches read-only off (onboarding); saving or editing accounts never does. `"mailbox": {"readOnly": true}` in `config.json` (or the settings checkbox) switches it back on.
- **AI & MCP:** mail content is wrapped as untrusted data, and encrypted or locally decrypted S/MIME and OpenPGP emails are never sent to any AI backend (Inspector, Quick-Reply, Compose AI Assist, Copilot context snapshots, or Contact Enrichment). The in-app copilot only proposes drafts, events, mark-read, move/archive, and star actions; they run only after the user clicks *Execute*. The built-in local stdio MCP server (`mailcove --mcp`) is read-only by default, never sends email or permanently deletes messages, and never decrypts S/MIME or OpenPGP messages. Endpoints come only from `config.json`; a key is sent only to its provider, and cloud consent is checked against the endpoint actually called (a remote Ollama or OpenAI-compatible host needs consent too). CLI backends (`claude-cli`, `agy`, `opencode-cli`) run in a dedicated `0700` `<StateDir>/cli-sandbox` directory without unrestricted tool access and with an environment allow-list that passes no provider API keys.
- **Signed mails:** S/MIME and PGP/MIME share one `multipart/signed` splitter (`internal/mimesigned`) that must agree with the renderer's MIME parse; under a valid badge the reader, invite card and attachments come only from the verified part, and an empty or unparseable `From` counts as a signer mismatch.
- **DAV:** every URL that receives CalDAV/CardDAV credentials must lie inside the configured collection (same scheme, host and port, no `..`); item names from invite UIDs are sanitized, creates use `If-None-Match: *`.
- **Web preview:** pages load automatically only for senders authenticated by a trusted signature or by DMARC/aligned DKIM in the receiving server's `Authentication-Results`.
- **Encrypted mails:** Full **S/MIME** (`.p12`/`.pfx` in OS secure store) AND native **OpenPGP** (`internal/pgp`, RFC 3156 PGP/MIME + MIME-decoded Inline PGP, passphrase-protected secret keys in OS secure store, SSRF-/key-binding-guarded WKD & `keys.openpgp.org` lookup) verify signatures, check signer-address mismatches, decrypt on open, and fail closed when signing/encrypting outgoing mail; scans, archive exports, AI backends, and copilot lookups never decrypt. An address keeps every own S/MIME certificate it had (`internal/smime`): each has its key under its own name (`own-certs.json`, secrets `smime:cert:<address>:<fingerprint>`; the single one of versions before 0.11.4 stays at `smime:id:<address>`), nothing is ever replaced. Changes are made to the files as they are on disk, under a file lock, because the MCP server uses them too. Whenever it is needed, the valid one issued last is chosen for signing (and for the copy to oneself), as far as its key usage allows it; all of them decrypt.
- **Update check:** the only network call MailCove makes on its own besides mail/DAV/AI: at most once per 24 h (first a little after start, off the UI thread) an anonymous `GET https://api.github.com/repos/diver80/mailcove/releases/latest` with `User-Agent: MailCove/<version>`, no cookies or IDs, 10 s timeout (`internal/updatecheck`). It only shows a hint; nothing is downloaded or installed. Drafts/prereleases are ignored, `-dev` builds count as their base version, offline and 403/429 rate limits are silent (one log line, no URL/body). State lives in `config.json` (`app.updateCheck`, `app.updateLastCheck`, `app.updateSkipVersion`). Homebrew (Cellar/Caskroom) and system-package (`/usr/bin`, Nix, Snap, Flatpak) installs get a package-manager hint instead of a download link; `-ldflags "-X main.updateCheck=off"` (`UPDATE_CHECK=off ./build.sh`) removes the check for package builds.
- **Diagnostics:** *Copy diagnostics* / *Report a problem …* (`internal/diagnostics`) build a preview text off the UI thread: app/platform facts, per account only the masked provider domain ("custom host" otherwise), auth kind and sync state/error class, the AI backend type, the newest crash log (`<StateDir>/crashes`, truncated) and recent account-log lines. Free text passes a scrubber (the account log's secret pattern plus tokens/keys, e-mail addresses, the account's user names/hosts as literals, home paths → `~`, IP addresses). It is never sent automatically and never put into a URL; the issue form only opens GitHub. A crash log from an earlier run triggers a one-time start-up hint (`app.crashHintSeen`).
- **Attachments:** executables, scripts, installers and active HTML/SVG are only saved to `~/Downloads`, never opened.

## Theme

On Omarchy the app follows `~/.local/state/omarchy/current/theme/colors.toml` live; elsewhere one of 24 bundled palettes (default **Diver** / **Diver Light**) or the system's light/dark mode.

## Bar widget

`omarchy/BarWidget.qml` reads the triage state and shows the mails that need action.
