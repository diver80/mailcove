# MailCove – Roadmap

Planned features and architectural improvements, tracked in [GitHub Issues](https://github.com/diver80/mailcove/issues). Past releases and milestones live in [HISTORY.md](HISTORY.md) and [CHANGELOG.md](../CHANGELOG.md).

GitHub Issues are the single source of truth for scope, progress, and discussion; this file gives a concise, prioritized overview for contributors and coding agents.

---

## P1 – High-Impact Daily UX, Performance & MCP

| Issue | Area | Summary |
|---|---|---|
| [#3](https://github.com/diver80/mailcove/issues/3) | Engine / Perf | **Local-first mail action queue & IMAP connection pooling** — reuse warm per-account IMAP connections and apply read/star/move/archive/trash optimistically offline with background sync |

---

## P2 – Power-User Workflows & Polish

| Issue | Area | Summary |
|---|---|---|
| [#11](https://github.com/diver80/mailcove/issues/11) | Calendar / UX | **Microsoft 365 Graph calendar sync & natural-language quick-add** — bidirectional M365 calendar sync + local 0-token DE/EN parser for Calendar, Snooze, and Send Later |
| [#12](https://github.com/diver80/mailcove/issues/12) | Compose / AI | **Compose & AI writing polish** — inline selection rewrite & `/describe`, per-account AI instructions, clickable Copilot citations (`[1]`), Send & Archive, Always-BCC, and `;`+Tab snippets |
| [#14](https://github.com/diver80/mailcove/issues/14) | Security / Sync | **Encrypted single-file export/import** — passphrase-protected AES-256-GCM backup/transfer of accounts, rules, templates, and settings (additive & idempotent) |

---

## Exploring / Later

Ideas under consideration (not yet scheduled as issues):

- **JMAP protocol support** (Fastmail, Stalwart, etc.) for single-connection push sync without IMAP polling/IDLE quirks.
- **On-device voice dictation** for hands-free replies (e.g. local `whisper.cpp`).
- **Private local notes on emails** and **opt-in sender avatars** (company logos / Gravatar).
- **Built-in OAuth desktop clients** (Gmail CASA verification / Microsoft 365) so end users don't need their own Client ID.
- **Browserless native HTML/CSS renderer** (e.g. `litehtml`) as a long-term alternative to a sandboxed WebView for HTML view mode.
