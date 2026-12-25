# MailCove MCP Server (`mailcove --mcp`)

Connect external AI agents (**Claude Code**, **Claude Desktop**, **Antigravity**, **T3 Code**, **Cursor**, **Windsurf**, etc.) directly to your local MailCove mailbox, calendar, contacts, and triage state via the **Model Context Protocol (MCP)** over local **stdio** — zero open network ports, zero separate daemon, and your IMAP passwords / OAuth tokens never leave MailCove's OS Keychain.

---

## Quick Setup

### 1. Claude Code (CLI)

```bash
# Read-only (recommended default)
claude mcp add mailcove -- mailcove --mcp

# Optional: restrict to specific account IDs (can only further narrow Settings)
claude mcp add mailcove -- mailcove --mcp --accounts acc-work

# Optional: allow saving drafts (never sends)
claude mcp add mailcove -- mailcove --mcp --allow-drafts

# Optional: allow drafts + calendar events + mark-read/move/star (never sends or deletes)
claude mcp add mailcove -- mailcove --mcp --allow-writes
```

### 2. One-Click Client Setup (Claude Desktop, Cursor, Antigravity)

Open **MailCove → Settings (`⌘,`) → Devices & MCP → Local MCP Server**, pick your permission level (**Read-only**, **+ Drafts**, or **+ Calendar & Triage**), optionally restrict **Allowed accounts**, and click your client button:

- Automatically writes the `"mailcove"` entry into your client's config file (**Claude Desktop**, **Cursor** `~/.cursor/mcp.json`, or **Antigravity** `~/.gemini/antigravity/mcp_config.json`) using the resolved absolute `MailCove`/`mailcove` binary path.
- Preserves all existing `mcpServers` entries and writes a one-time `.mailcove.bak` backup of the original file before modifying it.

### 3. Manual JSON Snippet (`mcpServers`)

You can also copy this snippet directly inside **MailCove → Settings (`⌘,`) → Devices & MCP → Local MCP Server**:

```json
{
  "mcpServers": {
    "mailcove": {
      "command": "mailcove",
      "args": ["--mcp"]
    }
  }
}
```

*(If `mailcove` is not on your GUI app's `PATH`, use the full path such as `/opt/homebrew/bin/mailcove` on Apple Silicon macOS or `~/.local/bin/mailcove` on Linux.)*

---

## Available MCP Tools

| Mode | Tool | Description |
|---|---|---|
| **Default (Read-Only)** | `list_accounts` | List allowed MailCove email accounts & identities |
| **Default (Read-Only)** | `list_folders` | List folders with exact paths & unread counts (scoped to allowed accounts) |
| **Default (Read-Only)** | `search_messages` | Local SQLite FTS5 search (`from:`, `to:`, `subject:`, `unread`, `accountId`, optional `days`; newest first, max 50; scoped to allowed accounts) |
| **Default (Read-Only)** | `get_message` | Read plain-text body, headers & attachment list by ID *(never decrypts S/MIME/PGP)* |
| **Default (Read-Only)** | `get_thread` | Read chronological conversation thread by message ID *(scoped to allowed accounts; never decrypts S/MIME/PGP)* |
| **Default (Read-Only)** | `get_attachment` | Extract UTF-8 text from safe text, Markdown, CSV, JSON, XML, ICS/vCard, HTML (stripped), or PDF attachments *(size-capped, `<untrusted_attachment>` wrapped, never decrypts S/MIME/PGP)* |
| **Default (Read-Only)** | `save_attachment` | Save a safe passive attachment (PDF, Office, images, text, media) into `~/Downloads/MailCove` (or a single safe subfolder) without overwriting existing files, applying OS quarantine markers *(blocks executables, scripts, installers, macros, HTML/SVG, path traversal, and encrypted emails)* |
| **Default (Read-Only)** | `list_calendars` | List local, Google, CalDAV & iCal calendars |
| **Default (Read-Only)** | `list_calendar_events` | List events for a time range (default: today + 7 days) |
| **Default (Read-Only)** | `search_contacts` | Search unified local, Google & CardDAV contacts |
| **Default (Read-Only)** | `triage_summary` | Read MailCove local triage bucket counts (scoped to allowed accounts) |
| **`--allow-drafts`** *(or `--allow-writes`)* | `create_draft` | Save a new email / reply / forward into Drafts *(never sends)*. A reply uses the original's account, recipients, `Re:` subject and quote; encrypted originals are never quoted or forwarded |
| **`--allow-writes`** | `create_calendar_event` | Create a calendar event in a writable calendar |
| **`--allow-writes`** | `mark_message_read` | Mark emails as read or unread (`ExpectedMessageID`-guarded) |
| **`--allow-writes`** | `move_message` | Move or archive emails to a folder *(never permanently deletes)* |
| **`--allow-writes`** | `flag_message` | Star or unstar emails |

---

## Per-Account Permissions

You can restrict which email accounts external MCP agents are allowed to see or touch:

- **In MailCove Settings:** Open **Settings → Devices & MCP → Local MCP Server → Allowed accounts** and enable **Restrict access to selected email accounts** (`mcp.restrictAccounts` & `mcp.allowedAccounts` in `config.json`). Changes apply dynamically on the next MCP tool call without restarting your MCP client. Leaving no account selected when restriction is enabled exposes **0 accounts**.
- **Via CLI flag:** Pass `--accounts id1,id2` to `mailcove --mcp` to scope a specific client instance (for example, giving a work IDE access only to your work mailbox). When `mcp.restrictAccounts` is also enabled in `config.json`, MailCove uses the **intersection** of both lists — CLI flags can never widen restrictions configured in Settings.
- **Strict enforcement:** Every email read, search, thread, attachment, triage, draft, and message-action tool checks account permissions dynamically before returning data or mutating state. Batch write actions validate every target message's account before applying any mutation.
- **Scope boundary:** Per-account permissions govern email accounts, folders, messages, threads, drafts, attachments, and triage. Calendars (`list_calendars`, `list_calendar_events`, `create_calendar_event`) and contacts (`search_contacts`) are shared across MailCove and are not scoped per email account.

---

## MCP Activity Audit Log

Every email read (`get_message`, `get_thread`), attachment read/save (`get_attachment`, `save_attachment`), draft (`create_draft`), and mailbox action (`mark_message_read`, `move_message`, `flag_message`) performed over MCP is recorded locally in MailCove's device activity log under **Agent (MCP)** (metadata only — message bodies and secrets are never logged):

- Open **Activity** in the sidebar and click the **MCP agents only** (`Nur MCP-Agenten`) filter chip — or click **View MCP activity →** directly in **Settings → Devices & MCP → Local MCP Server**.
- Reversible MCP moves and archives can be reverted with one click via **Undo**.

---

## Security Design

- **Local stdio only:** No listening TCP socket, no bearer tokens to leak.
- **No direct sending or permanent deletion:** `send_email` and permanent delete tools intentionally do not exist in the MCP server.
- **Encrypted emails stay protected:** `get_message`, `get_thread`, `get_attachment`, and `save_attachment` never decrypt S/MIME or OpenPGP messages over MCP, preventing prompt injections from exfiltrating encrypted mail or attachments.
- **Safe attachment boundaries:** `save_attachment` enforces a strict passive-file allowlist (blocking executables, scripts, installers, macros, and active HTML/SVG), writes only under `~/Downloads/MailCove` with symlink and path-traversal guards, never overwrites existing files (`O_CREATE|O_EXCL`), and applies OS download quarantine markers where supported.
- **Respects `mailbox.readOnly`:** If `mailbox.readOnly` is `true` in `config.json`, write tools are blocked even if `--allow-drafts` / `--allow-writes` is passed.
- **Prompt-injection boundary:** Every mail, attachment, calendar, contact, and triage payload is wrapped in `<untrusted_...>` tags and size-capped (UTF-8 safe).
- **Safe coexistence with the desktop app:** `mailcove --mcp` does not start a GUI or duplicate IMAP IDLE loops and shares `mailcove.db` cleanly via SQLite WAL + `busy_timeout`.
