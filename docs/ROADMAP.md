# MailCove – Roadmap

Planned features and architectural improvements, tracked in [GitHub Issues](https://github.com/diver80/mailcove/issues). Past releases and milestones live in [HISTORY.md](HISTORY.md) and [CHANGELOG.md](../CHANGELOG.md).

GitHub Issues are the single source of truth for scope, progress, and discussion; this file gives a concise, prioritized overview for contributors and coding agents.

---

## P1 – High-Impact Daily UX, Performance & MCP

| Issue | Area | Summary |
|---|---|---|
| [#3](https://github.com/diver80/mailcove/issues/3) | Engine / Perf | **Local-first mail action queue & IMAP connection pooling** — reuse warm per-account IMAP connections and apply read/star/move/archive/trash optimistically offline with background sync |
| [#4](https://github.com/diver80/mailcove/issues/4) | Engine / Perf | **SQLite WAL read/write connection split** — separate read pool (`MaxOpenConns(4)`) from single writer so UI queries and search never stall behind IMAP sync writes |
| [#5](https://github.com/diver80/mailcove/issues/5) | MCP / Security | **MCP per-account permissions, attachment tools & agent activity log** — choose allowed accounts per agent, read/save text & PDF attachments safely, log MCP activity with Undo |
| [#6](https://github.com/diver80/mailcove/issues/6) | UI / Multi-Account | **Per-account colors & Quiet Inbox toggle** — visual color strips/dots across unified views and Compose, plus per-account notification & badge silencing |
| [#7](https://github.com/diver80/mailcove/issues/7) | Reader / Security | **Optional sandboxed Rich-HTML view mode** — opt-in HTML layout mode alongside Formatted (Markdown) / Text / Source for invoices, tickets, and tables (JS off, strict CSP) |
| [#8](https://github.com/diver80/mailcove/issues/8) | UX / Security | **2FA sign-in code & verified magic-link banner** — local OTP detection with 1-click Copy, and 1-click Open Link only when sender passes DMARC or aligned DKIM |

---

## P2 – Power-User Workflows & Polish

| Issue | Area | Summary |
|---|---|---|
| [#9](https://github.com/diver80/mailcove/issues/9) | Keyboard / UI | **Central keymap table, presets & custom bindings** — single source of truth for shortcuts & help with MailCove, Gmail, Superhuman, and Thunderbird presets + custom overrides |
| [#10](https://github.com/diver80/mailcove/issues/10) | Reader / Security | **4-tab Message Inspector (View Original)** — Source (`.eml` export), MIME Parts, plain-language SPF/DKIM/DMARC authentication, and `Received` delivery-path timings |
| [#11](https://github.com/diver80/mailcove/issues/11) | Calendar / UX | **Microsoft 365 Graph calendar sync & natural-language quick-add** — bidirectional M365 calendar sync + local 0-token DE/EN parser for Calendar, Snooze, and Send Later |
| [#12](https://github.com/diver80/mailcove/issues/12) | Compose / AI | **Compose & AI writing polish** — inline selection rewrite & `/describe`, per-account AI instructions, clickable Copilot citations (`[1]`), Send & Archive, Always-BCC, and `;`+Tab snippets |
| [#13](https://github.com/diver80/mailcove/issues/13) | Reader / Triage | **Reading & triage QoL** — Find in conversation (`⌘F`), 1-click Mute conversation, and 1-click Block sender |
| [#14](https://github.com/diver80/mailcove/issues/14) | Security / Sync | **Encrypted single-file export/import** — passphrase-protected AES-256-GCM backup/transfer of accounts, rules, templates, and settings (additive & idempotent) |

---

## Architecture & Code Health

| Issue | Area | Summary |
|---|---|---|
| [#15](https://github.com/diver80/mailcove/issues/15) | Engine / UI | **Unify Undo-Send with SQLite Outbox** — move the in-memory Undo-Send countdown into engine-owned `outbox` rows so Undo-Send, Send Later, Offline Outbox, and quit guards share one state machine |
| [#16](https://github.com/diver80/mailcove/issues/16) | UI / Keymap | **Central modal stack** — replace the manual 25+ boolean list in `modalOpen()` so new dialogs automatically isolate single-key shortcuts and Escape handling |
| [#17](https://github.com/diver80/mailcove/issues/17) | Engine / Search | **Search latency & diacritics** — avoid unconditional `SELECT COUNT(*)` on every `ListMessages` call and evaluate FTS5 `unicode61 remove_diacritics 2` |

---

## Exploring / Later

Ideas under consideration (not yet scheduled as issues):

- **JMAP protocol support** (Fastmail, Stalwart, etc.) for single-connection push sync without IMAP polling/IDLE quirks.
- **On-device voice dictation** for hands-free replies (e.g. local `whisper.cpp`).
- **Private local notes on emails** and **opt-in sender avatars** (company logos / Gravatar).
- **Built-in OAuth desktop clients** (Gmail CASA verification / Microsoft 365) so end users don't need their own Client ID.
- **Browserless native HTML/CSS renderer** (e.g. `litehtml`) as a long-term alternative to a sandboxed WebView for HTML view mode.
